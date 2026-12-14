package devicehttp

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"github.com/rs/zerolog/log"

	agent "github.com/NSObjects/PersonaOS/internal/modules/agentdemo/usecase"
	"github.com/NSObjects/PersonaOS/internal/modules/device/protocol/xiaozhi"
	"github.com/NSObjects/PersonaOS/internal/modules/device/vision"
)

const (
	maxCapturePackets       = 250 // 15 seconds of 60ms packets.
	deviceSocketIdleTimeout = 120 * time.Second
	maxCaptureWorkers       = 2
)

type deviceRecognizer func(context.Context, agent.OpusPageSource, agent.RecognitionSignals) (agent.SpeechRecognition, error)

type captureInput struct {
	turn      *xiaozhi.Turn
	packets   chan []byte
	final     chan struct{}
	finalOnce sync.Once
	count     int
	ended     bool
}

func newCaptureInput() *captureInput {
	// The device starts sending immediately. Keep up to one bounded turn
	// while the recognizer establishes its upstream connection.
	return &captureInput{packets: make(chan []byte, maxCapturePackets), final: make(chan struct{})}
}

// endpoint stops accepting additional audio after the provider's first accepted
// final segment. The sender owns EOS; the reader still owns queue closure.
func (c *captureInput) endpoint() {
	c.finalOnce.Do(func() { close(c.final) })
}

func (c *captureInput) end() {
	if !c.ended {
		close(c.packets)
		c.ended = true
	}
}

// Only the socket reader calls enqueue and end. The queue holds the entire
// permitted capture, so sending cannot delay control messages like abort.
func (c *captureInput) enqueue(packet []byte) {
	if c.ended {
		return
	}
	select {
	case <-c.final:
		c.end()
		return
	default:
	}
	c.packets <- packet
	c.count++
	if c.count == maxCapturePackets {
		c.end()
	}
}

func (c *captureInput) sendPages(ctx context.Context, send func([]byte) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	mux, err := xiaozhi.NewCapture(0)
	if err != nil {
		return err
	}
	head, err := mux.Headers()
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := send(head); err != nil {
		return err
	}
	if err := c.sendPackets(ctx, mux, send); err != nil {
		return err
	}
	end, err := mux.Finish()
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return send(end)
}

func (c *captureInput) sendPackets(ctx context.Context, mux *xiaozhi.Capture, send func([]byte) error) error {
	for {
		// Prioritize cancellation and provider endpoint over buffered packets.
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-c.final:
			return nil
		default:
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-c.final:
			return nil
		case packet, ok := <-c.packets:
			if !ok {
				return nil
			}
			// Cancellation can race a ready packet in the select above.
			if err := ctx.Err(); err != nil {
				return err
			}
			select {
			case <-c.final:
				return nil
			default:
			}
			page, err := mux.Packet(packet)
			if err != nil {
				return err
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := send(page); err != nil {
				return err
			}
		}
	}
}

type deviceCaptureSession struct {
	conn         *websocket.Conn
	sessionID    string
	deviceID     int64
	deviceTypeID int64
	recognize    deviceRecognizer
	reply        deviceReply
	warmup       func(context.Context, int64) func()
	authorize    func(context.Context) error
	traces       *deviceTraceStore
	logVoiceText bool
	onDisconnect func()
	conversation *agent.DeviceConversation
	turns        xiaozhi.Turns
	// Discovery is owned exclusively by the connection reader.
	mcpEnabled   bool
	mcp          *xiaozhi.MCPDiscovery
	mcpDirectory atomic.Pointer[mcpDirectory]
	mcpActions   xiaozhi.MCPActions
	actionMu     sync.Mutex
	actionWindow deviceActionWindow
	// Immutable hello capabilities; expressionTurn is protected by Turns.Emit.
	expressions    []string
	expressionTurn uint64
	// writeMu serializes all websocket writes so events, audio frames and
	// close frames never interleave on the device socket.
	writeMu sync.Mutex
	workers sync.WaitGroup
	slots   chan struct{}
	// active and realtimeEnabled are owned by the socket reader.
	active          *captureInput
	realtimeEnabled bool
	realtime        realtimeInput
	// Non-nil only for a negotiated V2 session; owned by the socket reader.
	heartbeat *sessionHeartbeat
	// Immutable after session setup; delivery status is independently locked.
	visionSync *vision.ConfigSync
	readView   agent.ViewReader
	// V2 conversation lifecycle is reader-owned. Realtime workers use the
	// captured parent context and pin the Agent conversation at turn admission.
	conversationState  *xiaozhi.ConversationState
	voiceCtx           context.Context
	voiceCancel        context.CancelFunc
	actionHistoryAfter atomic.Uint64
}

func (s *deviceCaptureSession) run(ctx context.Context) {
	defer func() {
		if s.onDisconnect != nil {
			s.onDisconnect()
		}
		if s.voiceCancel != nil {
			s.voiceCancel()
		}
		s.resetRealtime(false)
		s.turns.Close()
		s.workers.Wait()
		s.closeActions()
	}()
	s.slots = make(chan struct{}, maxCaptureWorkers)
	s.realtime.slots = make(chan struct{}, maxCaptureWorkers)
	if s.mcpEnabled && !s.startMCP() {
		return
	}
	for {
		if err := s.conn.SetReadDeadline(s.readDeadline()); err != nil {
			return
		}
		kind, data, err := s.conn.ReadMessage()
		if err != nil {
			return
		}
		if s.mcpEnabled {
			now := time.Now()
			s.expireMCPDiscovery(now)
			if kind == websocket.TextMessage {
				s.expireActions(now)
			}
		}
		if !s.handle(ctx, kind, data) {
			closeDeviceSocket(s.conn, websocket.ClosePolicyViolation, "invalid or unsupported device capture")
			return
		}
	}
}

func (s *deviceCaptureSession) handle(ctx context.Context, kind int, data []byte) bool {
	if kind == websocket.BinaryMessage {
		return s.handleAudio(ctx, data)
	}
	if kind != websocket.TextMessage {
		return false
	}
	if s.heartbeat != nil {
		if msg, err := xiaozhi.ParseSessionControl(data, s.sessionID); err == nil {
			return s.handleSessionControl(ctx, msg)
		}
	}
	if s.mcp != nil && isMCPMessage(data) {
		return s.handleMCP(data)
	}
	control, err := xiaozhi.ParseControl(data, s.sessionID)
	if err != nil {
		return false
	}
	voiceCtx, active := s.voiceScope(ctx)
	return !active || s.handleControl(voiceCtx, control)
}

func (s *deviceCaptureSession) handleAudio(ctx context.Context, data []byte) bool {
	if len(data) > xiaozhi.MaxHelloBytes {
		return false
	}
	voiceCtx, active := s.voiceScope(ctx)
	if !active {
		return true // Ignore unsolicited audio while the device is idle.
	}
	if s.realtimeEnabled {
		s.captureRealtime(voiceCtx, data)
		return true
	}
	// Firmware can upload wake-word audio before listen/detect or start.
	if s.active != nil && s.turns.IsActive(s.active.turn) {
		s.active.enqueue(data)
	}
	return true
}

func (s *deviceCaptureSession) handleControl(ctx context.Context, control xiaozhi.Control) bool {
	switch control.Action {
	case xiaozhi.ListenStart:
		if control.Mode == xiaozhi.ModeRealtime {
			if !s.realtimeEnabled {
				// A previous realtime stop may still be draining ASR. A new
				// explicit start supersedes that capture and its late result.
				s.resetRealtime(false)
				s.active = nil
				s.realtimeEnabled = true
			}
			return true
		}
		if s.realtimeEnabled || s.active == nil {
			// No half-duplex capture owns the input. Fence any previous
			// realtime capture, including one draining after listen/stop.
			s.resetRealtime(false)
			s.realtimeEnabled = false
		}
		if s.active != nil && s.turns.IsActive(s.active.turn) {
			return true // Duplicate start must not open another cloud stream.
		}
		return s.start(ctx, control.Mode) || (s.conversationState != nil && ctx.Err() != nil)
	case xiaozhi.ListenStop:
		if s.realtimeEnabled {
			s.stopRealtime()
			s.realtimeEnabled = false
		}
		if s.active != nil {
			s.active.end()
		}
	case xiaozhi.Abort:
		log.Info().Int64("device_id", s.deviceID).Str("device_session_id", s.sessionID).Msg("device abort received")
		s.active = nil
		return s.resetRealtime(true)
	case xiaozhi.ListenDetect:
		s.resetRealtime(false)
		s.active = nil
	}
	return true
}

type recognizeTurn func(context.Context) (agent.SpeechRecognition, error)

func (s *deviceCaptureSession) start(ctx context.Context, mode xiaozhi.ListeningMode) bool {
	input := newCaptureInput()
	return s.startTurn(ctx, mode, input, func(ctx context.Context) (agent.SpeechRecognition, error) {
		signals := agent.RecognitionSignals{}
		if mode == xiaozhi.ModeAuto {
			signals.Final = input.endpoint
		}
		return s.recognize(ctx, input.sendPages, signals)
	}) != nil
}

func (s *deviceCaptureSession) startTurn(ctx context.Context, mode xiaozhi.ListeningMode, input *captureInput, recognize recognizeTurn) *xiaozhi.Turn {
	// Pin the exact Agent context before a worker can block in authorization.
	// Realtime calls this under realtime.mu; other callers are the reader.
	conversation := s.conversation
	if conversation == nil {
		return nil
	}
	select {
	case s.slots <- struct{}{}:
	default:
		return nil
	}
	turn, err := s.turns.Begin(ctx)
	if err != nil {
		<-s.slots
		return nil
	}
	if input != nil {
		input.turn = turn
		s.active = input
	}
	s.workers.Add(1)
	go func() {
		defer s.workers.Done()
		defer func() { <-s.slots }()
		defer func() { s.turns.Finish(turn) }()
		s.executeTurn(turn, mode, conversation, recognize)
	}()
	return turn
}

func (s *deviceCaptureSession) executeTurn(turn *xiaozhi.Turn, mode xiaozhi.ListeningMode, pinned *agent.DeviceConversation, recognize recognizeTurn) {
	trace := newDeviceTurnTrace(s, turn, mode)
	ctx := agent.WithExecutionObserver(turn.Context(), trace.record)
	stage := "authorize"
	var err error
	defer func() { trace.finish(stage, err) }()
	if s.authorize != nil {
		if err = s.authorize(ctx); err != nil {
			s.complete(turn)
			return
		}
	}
	// Capture and TTS connection warmup do not consume Agent history. Start
	// them under the transport lease while any canceled reply is cleaning up.
	if mode != xiaozhi.ModeRealtime && s.warmup != nil {
		stop := s.warmup(ctx, s.deviceTypeID)
		defer stop()
	}
	stage = "asr"
	result, err := recognize(ctx)
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		s.failReply(turn, err)
		return
	}
	stage = "reply"
	err = s.runRecognizedReply(ctx, turn, pinned, result, trace)
	if err != nil {
		s.failReply(turn, err)
	}
}

// Reserve authoritative history only after recognition. RunSpeech still owns
// input validation, history commit and terminal delivery; ASR is not rerun.
func (s *deviceCaptureSession) runRecognizedReply(ctx context.Context, turn *xiaozhi.Turn, pinned *agent.DeviceConversation, result agent.SpeechRecognition, trace *deviceTurnTrace) error {
	conversation, err := pinned.BeginVoice(ctx)
	if err != nil {
		return err
	}
	out, err := conversation.RunSpeech(ctx, agent.SpeechTurn{
		Recognize: func(context.Context) (agent.SpeechRecognition, error) {
			return result, nil
		},
		Recognized: func(result agent.SpeechRecognition) error {
			return s.sendEvent(turn, deviceEvent{Type: sttMessage, Text: result.Text})
		},
		Reply: func(ctx context.Context, in agent.ChatInput) (agent.ChatOutput, error) {
			if s.reply == nil {
				return agent.ChatOutput{}, errors.New("device reply runtime not connected")
			}
			return s.streamDeviceReply(ctx, turn, in, trace)
		},
		Deliver: func(agent.ChatOutput) error { return s.deliverReply(turn) },
	})
	if err == nil && s.logVoiceText {
		s.voiceLogText(log.Info().Int64("device_id", s.deviceID).Str("device_session_id", s.sessionID).
			Uint64("turn", turn.Number()), "reply_preview", out.Reply).Msg("device voice reply delivered")
	}
	return err
}

// complete tears down the connection after an authorization failure: the
// credentials no longer identify a usable device, so the session cannot
// continue safely. Other turn failures use failReply and keep the socket.
func (s *deviceCaptureSession) complete(turn *xiaozhi.Turn) {
	err := s.turns.Emit(turn, func() error {
		defer func() {
			if closeErr := s.conn.Close(); closeErr != nil {
				log.Debug().Err(closeErr).Msg("close completed device capture")
			}
		}()
		closeDeviceSocket(s.conn, websocket.CloseTryAgainLater, "device authorization failed")
		return nil
	})
	if err != nil && !errors.Is(err, context.Canceled) {
		log.Debug().Err(err).Msg("complete device capture")
	}
}
