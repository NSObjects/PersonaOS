package devicehttp

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/rs/zerolog/log"

	agent "github.com/NSObjects/PersonaOS/internal/modules/agentdemo/usecase"
	"github.com/NSObjects/PersonaOS/internal/modules/device/protocol/xiaozhi"
)

const (
	maxCapturePackets       = 250 // 15 seconds of 60ms packets.
	deviceSocketIdleTimeout = 120 * time.Second
	maxCaptureWorkers       = 2
)

type deviceRecognizer func(context.Context, agent.OpusPageSource, func()) (agent.SpeechRecognition, error)

type captureInput struct {
	turn    *xiaozhi.Turn
	packets chan []byte
	final   chan struct{}
	count   int
	ended   bool
}

func newCaptureInput() *captureInput {
	// The device starts sending immediately. Keep up to one bounded turn
	// while the recognizer establishes its upstream connection.
	return &captureInput{packets: make(chan []byte, maxCapturePackets), final: make(chan struct{})}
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
	mux, err := xiaozhi.NewCapture(0)
	if err != nil {
		return err
	}
	head, err := mux.Headers()
	if err != nil {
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
			page, err := mux.Packet(packet)
			if err != nil {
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
	authorize    func(context.Context) error
	traces       *deviceTraceStore
	conversation *agent.DeviceConversation
	turns        xiaozhi.Turns
	writeMu      sync.Mutex
	workers      sync.WaitGroup
	slots        chan struct{}
	// active is owned only by the socket read loop.
	active *captureInput
}

func (s *deviceCaptureSession) run(ctx context.Context) {
	defer func() {
		s.turns.Close()
		s.workers.Wait()
	}()
	s.slots = make(chan struct{}, maxCaptureWorkers)
	for {
		if err := s.conn.SetReadDeadline(time.Now().Add(deviceSocketIdleTimeout)); err != nil {
			return
		}
		kind, data, err := s.conn.ReadMessage()
		if err != nil {
			return
		}
		if !s.handle(ctx, kind, data) {
			closeDeviceSocket(s.conn, websocket.ClosePolicyViolation, "invalid or unsupported device capture")
			return
		}
	}
}

func (s *deviceCaptureSession) handle(ctx context.Context, kind int, data []byte) bool {
	if kind == websocket.BinaryMessage {
		// Firmware can upload wake-word audio before listen/detect or start.
		if s.active != nil && s.turns.IsActive(s.active.turn) {
			s.active.enqueue(data)
		}
		return true
	}
	if kind != websocket.TextMessage {
		return false
	}
	control, err := xiaozhi.ParseControl(data, s.sessionID)
	if err != nil {
		return false
	}
	switch control.Action {
	case xiaozhi.ListenStart:
		if control.Mode == xiaozhi.ModeRealtime {
			return false // AEC/realtime playback is a separate acceptance step.
		}
		if s.active != nil && s.turns.IsActive(s.active.turn) {
			return true // Duplicate start must not open another cloud stream.
		}
		return s.start(ctx, control.Mode)
	case xiaozhi.ListenStop:
		if s.active != nil {
			s.active.end()
		}
	case xiaozhi.Abort:
		s.turns.Abort()
		s.active = nil
		return s.writeEvent(deviceEvent{Type: ttsMessage, State: deviceStopState}) == nil
	case xiaozhi.ListenDetect:
		s.turns.Abort()
		s.active = nil
	}
	return true
}

func (s *deviceCaptureSession) start(ctx context.Context, mode xiaozhi.ListeningMode) bool {
	select {
	case s.slots <- struct{}{}:
	default:
		return false
	}
	turn, err := s.turns.Begin(ctx)
	if err != nil {
		<-s.slots
		return false
	}
	input := newCaptureInput()
	input.turn = turn
	s.active = input
	s.workers.Add(1)
	go func() {
		defer s.workers.Done()
		defer func() { <-s.slots }()
		defer func() { s.turns.Finish(turn) }()
		s.executeTurn(turn, input, mode)
	}()
	return true
}

func (s *deviceCaptureSession) executeTurn(turn *xiaozhi.Turn, input *captureInput, mode xiaozhi.ListeningMode) {
	trace := newDeviceTurnTrace(s, turn, mode)
	ctx := agent.WithExecutionObserver(turn.Context(), trace.record)
	stage := "authorize"
	var err error
	defer func() { trace.finish(stage, err) }()
	if s.authorize != nil {
		if err = s.authorize(ctx); err != nil {
			s.complete(turn, agent.SpeechRecognition{}, err)
			return
		}
	}
	conversation, err := s.conversation.BeginVoice(ctx)
	if err != nil {
		s.failReply(turn, err)
		return
	}
	_, err = conversation.RunSpeech(ctx, agent.SpeechTurn{
		Recognize: func(ctx context.Context) (agent.SpeechRecognition, error) {
			stage = "asr"
			var onFinal func()
			if mode == xiaozhi.ModeAuto {
				onFinal = func() { close(input.final) }
			}
			return s.recognize(ctx, input.sendPages, onFinal)
		},
		Recognized: func(result agent.SpeechRecognition) error {
			stage = "reply"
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
	if err != nil {
		s.failReply(turn, err)
	}
}

func (s *deviceCaptureSession) complete(turn *xiaozhi.Turn, result agent.SpeechRecognition, recognitionErr error) {
	err := s.turns.Emit(turn, func() error {
		defer func() {
			if closeErr := s.conn.Close(); closeErr != nil {
				log.Debug().Err(closeErr).Msg("close completed device capture")
			}
		}()
		if recognitionErr == nil {
			if err := s.writeEvent(deviceEvent{Type: sttMessage, Text: result.Text}); err != nil {
				return err
			}
		}
		// Diagnostic mode or a failed voice turn: do not leave the firmware waiting.
		reason := "device reply runtime not connected"
		if recognitionErr != nil {
			reason = "device voice turn failed"
		}
		closeDeviceSocket(s.conn, websocket.CloseTryAgainLater, reason)
		return nil
	})
	if err != nil && !errors.Is(err, context.Canceled) {
		log.Debug().Err(err).Msg("complete device capture")
	}
}
