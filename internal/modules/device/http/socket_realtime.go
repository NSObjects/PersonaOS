package devicehttp

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/gorilla/websocket"
	"github.com/rs/zerolog/log"

	agent "github.com/NSObjects/PersonaOS/internal/modules/agentdemo/usecase"
	"github.com/NSObjects/PersonaOS/internal/modules/device/protocol/xiaozhi"
)

const (
	realtimeCaptureTimeout = 20 * time.Second
	realtimeIdleCaptures   = 4           // At most one minute of silent microphone audio.
	realtimeEchoTail       = time.Second // The ASR final can arrive after playback and endpointing.
)

var errRealtimeCaptureElapsed = errors.New("realtime capture window elapsed")

// The socket reader feeds microphone packets independently of the current
// reply. The lock fences late ASR callbacks after a wake, abort or disconnect.
type realtimeInput struct {
	mu       sync.Mutex
	current  *realtimeCapture
	slots    chan struct{}
	empty    int
	playback atomic.Pointer[realtimePlayback]
}

// The reply worker appends synthesized text while the ASR receiver compares
// candidates. Each playback owns its text so late workers cannot replace it.
type realtimePlayback struct {
	mu    sync.Mutex
	text  string
	until time.Time
}

func normalizePlaybackText(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, text)
}

func (p *realtimePlayback) appendText(text string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.text += normalizePlaybackText(text)
}

func (p *realtimePlayback) end() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.until = time.Now().Add(realtimeEchoTail)
}

func (rt *realtimeInput) acceptSpeech(text string) bool {
	p := rt.playback.Load()
	if p == nil {
		return true
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.until.IsZero() && time.Now().After(p.until) {
		return true
	}
	text = normalizePlaybackText(text)
	return text != "" && !strings.Contains(p.text, text)
}

type realtimeCapture struct {
	input  *captureInput
	cancel context.CancelFunc
}

func (s *deviceCaptureSession) captureRealtime(ctx context.Context, packet []byte) {
	rt := &s.realtime
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.current == nil {
		select {
		case rt.slots <- struct{}{}:
		default:
			return
		}
		captureCtx, cancel := context.WithTimeoutCause(ctx, realtimeCaptureTimeout, errRealtimeCaptureElapsed)
		current := &realtimeCapture{input: newCaptureInput(), cancel: cancel}
		rt.current = current
		s.workers.Add(1)
		go s.runRealtimeCapture(ctx, captureCtx, current)
	}
	rt.current.input.enqueue(packet)
}

// stopRealtime finishes a requested input without dropping its recognized text.
func (s *deviceCaptureSession) stopRealtime() {
	s.realtime.mu.Lock()
	defer s.realtime.mu.Unlock()
	if current := s.realtime.current; current != nil {
		current.input.end()
	}
}

// resetRealtime invalidates pending recognition and stops any current reply.
func (s *deviceCaptureSession) resetRealtime(notify bool) bool {
	rt := &s.realtime
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.current != nil {
		rt.current.cancel()
		rt.current = nil
	}
	rt.empty = 0
	rt.playback.Store(nil)
	s.turns.Abort()
	return !notify || s.writeEvent(deviceEvent{Type: ttsMessage, State: deviceStopState}) == nil
}

func (s *deviceCaptureSession) runRealtimeCapture(parent, ctx context.Context, current *realtimeCapture) {
	defer s.workers.Done()
	defer func() { <-s.realtime.slots }()
	defer current.cancel()

	if s.authorize != nil {
		if err := s.authorize(ctx); err != nil {
			s.finishRealtimeCapture(parent, current, agent.SpeechRecognition{}, err)
			return
		}
	}
	var firstSpeech, final, echo sync.Once
	result, err := s.recognize(ctx, current.input.sendPages, agent.RecognitionSignals{
		Accept: func(text string) bool {
			if s.realtime.acceptSpeech(text) {
				return true
			}
			echo.Do(func() {
				log.Info().Int64("device_id", s.deviceID).Str("device_session_id", s.sessionID).Msg("realtime playback echo filtered")
			})
			return false
		},
		Speech: func() {
			firstSpeech.Do(func() { s.interruptRealtimeReply(current) })
		},
		Final: func() { final.Do(func() { close(current.input.final) }) },
	})
	if err != nil && errors.Is(context.Cause(ctx), errRealtimeCaptureElapsed) {
		err = errRealtimeCaptureElapsed
	}
	s.finishRealtimeCapture(parent, current, result, err)
}

func (s *deviceCaptureSession) interruptRealtimeReply(current *realtimeCapture) {
	rt := &s.realtime
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.current == current && s.turns.Abort() {
		log.Info().Int64("device_id", s.deviceID).Str("device_session_id", s.sessionID).Msg("realtime reply interrupted by speech")
		if err := s.writeEvent(deviceEvent{Type: ttsMessage, State: deviceStopState}); err != nil {
			log.Debug().Err(err).Msg("stop realtime device playback")
			closeSocket(s.conn)
		}
	}
}

func (s *deviceCaptureSession) finishRealtimeCapture(ctx context.Context, current *realtimeCapture, result agent.SpeechRecognition, err error) {
	rt := &s.realtime
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.current != current {
		return
	}
	rt.current = nil
	switch {
	case errors.Is(err, context.Canceled) || ctx.Err() != nil:
		return
	case agent.IsNoSpeech(err), agent.IsDeviceCaptureIdle(err), errors.Is(err, errRealtimeCaptureElapsed):
		rt.empty++
		if rt.empty >= realtimeIdleCaptures && !s.turns.HasActive() {
			closeDeviceSocket(s.conn, websocket.CloseNormalClosure, "device realtime capture idle")
			closeSocket(s.conn)
		}
		return
	case err != nil:
		log.Warn().Int64("device_id", s.deviceID).
			Interface("execution_failure", agent.DescribeExecutionFailure(err, "", "asr")).Msg("device realtime recognition failed")
		closeDeviceSocket(s.conn, websocket.CloseTryAgainLater, "device realtime recognition failed")
		closeSocket(s.conn)
		return
	}

	rt.empty = 0
	// The recognizer normally signals speech before returning a final result.
	// Recheck under the same lock before starting the new generation.
	if s.turns.Abort() {
		log.Info().Int64("device_id", s.deviceID).Str("device_session_id", s.sessionID).Msg("realtime reply interrupted by recognition final")
		if err := s.writeEvent(deviceEvent{Type: ttsMessage, State: deviceStopState}); err != nil {
			closeSocket(s.conn)
			return
		}
	}
	if !s.startTurn(ctx, xiaozhi.ModeRealtime, nil, func(context.Context) (agent.SpeechRecognition, error) {
		return result, nil
	}) {
		closeDeviceSocket(s.conn, websocket.CloseTryAgainLater, "device realtime reply busy")
		closeSocket(s.conn)
	}
}
