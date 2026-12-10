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
	// vadGated counts VAD speech events suppressed by the echo window. It is
	// reported once per capture so a quiet log still distinguishes "echo never
	// tripped VAD" from "the gate kept suppressing it".
	vadGated atomic.Int64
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
	if text == "" {
		return false
	}
	if strings.Contains(p.text, text) {
		return false
	}
	// AEC on the firmware removes most speaker echo but leaks fragments that
	// ASR misrecognizes with substitutions, insertions or deletions, so the
	// exact substring match fails. Echo keeps the character order of what
	// was just played: score the ordered common subsequence against the
	// recent tail and reject speech that mostly follows it.
	tail := playbackEchoTailRunes(p.text)
	if orderedOverlap(text, tail) >= realtimeEchoOrderThreshold {
		return false
	}
	return true
}

// realtimeEchoOrderThreshold is the ordered-overlap fraction above which
// recognized speech is treated as leaked echo. Replaced characters drop out
// of the common subsequence while the rest stay ordered, so echo variants
// score around 0.8 while unrelated interjections score below 0.6.
const realtimeEchoOrderThreshold = 0.75

// orderedOverlap returns the fraction of want's runes that form a common
// subsequence with source, in order. It tolerates substitutions, insertions
// and deletions inside the match.
func orderedOverlap(want, source string) float64 {
	w := []rune(want)
	s := []rune(source)
	if len(w) == 0 {
		return 0
	}
	prev := make([]int, len(s)+1)
	cur := make([]int, len(s)+1)
	for i := 1; i <= len(w); i++ {
		for j := 1; j <= len(s); j++ {
			cur[j] = prev[j-1]
			if w[i-1] == s[j-1] {
				cur[j]++
			}
			if prev[j] > cur[j] {
				cur[j] = prev[j]
			}
			if cur[j-1] > cur[j] {
				cur[j] = cur[j-1]
			}
		}
		prev, cur = cur, prev
	}
	return float64(prev[len(s)]) / float64(len(w))
}

// playbackEchoTailRunes returns the most recently spoken part of the playback
// text. Echo arrives while its source audio is playing or just finished, so
// only the tail can contain it in order.
func playbackEchoTailRunes(text string) string {
	runes := []rune(text)
	const tailRunes = 150
	if len(runes) <= tailRunes {
		return text
	}
	return string(runes[len(runes)-tailRunes:])
}

// playbackActive reports whether synthesized audio is playing or the echo
// tail has not elapsed. VAD speech inside this window is more likely the
// device speaker being picked up by its own microphone than a real user,
// so reply interrupts must wait for confirmed non-echo text.
func (rt *realtimeInput) playbackActive() bool {
	p := rt.playback.Load()
	if p == nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.until.IsZero() || time.Now().Before(p.until)
}

// playbackTextOverlap reports the normalized length of recognized speech and
// the fraction of its runes that also occur in the playback text. Echo
// misrecognitions keep a high overlap even when the exact substring match
// fails, so this diagnostic separates "user paraphrasing playback" from "the
// microphone heard the speaker".
func (rt *realtimeInput) playbackTextOverlap(text string) (int, float64) {
	runes := []rune(normalizePlaybackText(text))
	p := rt.playback.Load()
	if p == nil || len(runes) == 0 {
		return len(runes), 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.text == "" {
		return len(runes), 0
	}
	seen := make(map[rune]struct{}, len(p.text))
	for _, r := range p.text {
		seen[r] = struct{}{}
	}
	matched := 0
	for _, r := range runes {
		if _, ok := seen[r]; ok {
			matched++
		}
	}
	return len(runes), float64(matched) / float64(len(runes))
}

type realtimeCapture struct {
	input          *captureInput
	cancel         context.CancelFunc
	conversationID string
	endVoice       context.CancelFunc
}

func (s *deviceCaptureSession) captureRealtime(ctx context.Context, packet []byte) {
	rt := &s.realtime
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if ctx.Err() != nil {
		return
	}
	if rt.current == nil {
		select {
		case rt.slots <- struct{}{}:
		default:
			return
		}
		captureCtx, cancel := context.WithTimeoutCause(ctx, realtimeCaptureTimeout, errRealtimeCaptureElapsed)
		current := &realtimeCapture{input: newCaptureInput(), cancel: cancel}
		if s.conversationState != nil {
			current.conversationID = s.conversationState.Current()
			current.endVoice = s.voiceCancel
		}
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
	// Invalidate the generation first, so a late playback publisher cannot
	// repopulate the echo state after it has been cleared.
	s.turns.Abort()
	rt.playback.Store(nil)
	return !notify || s.writeEvent(deviceEvent{Type: ttsMessage, State: deviceStopState}) == nil
}

func (s *deviceCaptureSession) runRealtimeCapture(parent, ctx context.Context, current *realtimeCapture) {
	defer s.workers.Done()
	defer func() { <-s.realtime.slots }()
	defer current.cancel()

	if s.authorize != nil {
		if err := s.authorize(ctx); err != nil {
			s.failRealtimeAuthorization(parent, current)
			return
		}
	}
	var firstSpeech, final, echo, warmup sync.Once
	stopWarmup := func() {}
	defer func() { stopWarmup() }()
	result, err := s.recognize(ctx, current.input.sendPages, agent.RecognitionSignals{
		Accept: func(text string) bool {
			if ctx.Err() != nil {
				return false
			}
			runes, overlap := s.realtime.playbackTextOverlap(text)
			if s.realtime.acceptSpeech(text) {
				// Confirmed non-echo speech while a reply may still be audible:
				// a real interjection. Interrupt now that text has ruled out
				// the speaker echo that tripped VAD.
				firstSpeech.Do(func() { s.interruptRealtimeReply(current, runes, overlap) })
				warmup.Do(func() {
					if s.warmup != nil {
						stopWarmup = s.warmup(ctx, s.deviceTypeID)
					}
				})
				return true
			}
			echo.Do(func() {
				log.Info().Int64("device_id", s.deviceID).Str("device_session_id", s.sessionID).
					Int("runes", runes).Float64("playback_overlap", overlap).
					Msg("realtime playback echo filtered")
			})
			return false
		},
		Speech: func() {
			if ctx.Err() != nil {
				return
			}
			// Speaker echo trips VAD before ASR can reject it as playback
			// text. Skip the interrupt while the reply is audible or within
			// the echo tail; the once must stay unconsumed for real speech
			// after the window. In-playback interjections still take effect
			// through the recognized-text path instead of aborting audio.
			if s.realtime.playbackActive() {
				s.realtime.vadGated.Add(1)
				return
			}
			firstSpeech.Do(func() { s.interruptRealtimeReply(current, 0, 0) })
		},
		Final: func() { final.Do(func() { close(current.input.final) }) },
	})
	if err != nil && errors.Is(context.Cause(ctx), errRealtimeCaptureElapsed) {
		err = errRealtimeCaptureElapsed
	}
	s.finishRealtimeCapture(parent, current, result, err)
}

func (s *deviceCaptureSession) interruptRealtimeReply(current *realtimeCapture, runes int, overlap float64) {
	rt := &s.realtime
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.current == current && s.turns.Abort() {
		log.Info().Int64("device_id", s.deviceID).Str("device_session_id", s.sessionID).
			Int("recognized_runes", runes).Float64("playback_overlap", overlap).
			Msg("realtime reply interrupted by speech")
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
	if gated := rt.vadGated.Swap(0); gated > 0 {
		log.Info().Int64("device_id", s.deviceID).Str("device_session_id", s.sessionID).
			Int64("vad_gated", gated).Msg("realtime echo VAD gated during playback")
	}
	switch {
	case errors.Is(err, context.Canceled) || ctx.Err() != nil:
		return
	case agent.IsNoSpeech(err), agent.IsDeviceCaptureIdle(err), errors.Is(err, errRealtimeCaptureElapsed):
		rt.empty++
		if rt.empty >= realtimeIdleCaptures && !s.turns.HasActive() {
			s.requestRealtimeEnd(current, xiaozhi.ConversationReasonIdle, websocket.CloseNormalClosure, "device realtime capture idle")
		}
		return
	case err != nil:
		log.Warn().Int64("device_id", s.deviceID).
			Interface("execution_failure", agent.DescribeExecutionFailure(err, "", "asr")).Msg("device realtime recognition failed")
		s.requestRealtimeEnd(current, xiaozhi.ConversationReasonRecognition, websocket.CloseTryAgainLater, "device realtime recognition failed")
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
		s.requestRealtimeEnd(current, xiaozhi.ConversationReasonBusy, websocket.CloseTryAgainLater, "device realtime reply busy")
	}
}

// failRealtimeAuthorization never converts invalid credentials into a
// recoverable voice error. A canceled or replaced capture cannot close a
// later conversation.
func (s *deviceCaptureSession) failRealtimeAuthorization(ctx context.Context, current *realtimeCapture) {
	rt := &s.realtime
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.current != current || ctx.Err() != nil {
		return
	}
	rt.current = nil
	closeDeviceSocket(s.conn, websocket.CloseTryAgainLater, "device authorization failed")
	closeSocket(s.conn)
}

// requestRealtimeEnd requires realtime.mu and a current capture's pinned
// voice scope. V2 stops accepting audio immediately, fences output, and asks
// firmware to finish the explicit end handshake. The reader remains the sole
// owner of wire conversation state. Legacy clients retain close semantics.
func (s *deviceCaptureSession) requestRealtimeEnd(current *realtimeCapture, reason string, legacyCode int, legacyReason string) {
	if current.endVoice == nil {
		closeDeviceSocket(s.conn, legacyCode, legacyReason)
		closeSocket(s.conn)
		return
	}
	current.endVoice()
	s.turns.Abort()
	s.realtime.playback.Store(nil)
	msg := xiaozhi.SessionControl{
		Type: xiaozhi.SessionConversation, State: xiaozhi.SessionEndRequested,
		SessionID: s.sessionID, ConversationID: current.conversationID, Reason: reason,
	}
	if err := s.writeJSON(msg); err != nil {
		closeSocket(s.conn)
	}
}
