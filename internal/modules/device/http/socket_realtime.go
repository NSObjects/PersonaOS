package devicehttp

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/NSObjects/go-speech/speecherr"
	"github.com/gorilla/websocket"
	"github.com/rs/zerolog/log"

	agent "github.com/NSObjects/PersonaOS/internal/modules/agentdemo/usecase"
	"github.com/NSObjects/PersonaOS/internal/modules/device/protocol/xiaozhi"
)

const (
	realtimeCaptureTimeout = 20 * time.Second
	realtimeASRRetryDelay  = time.Second
	realtimeASRMaxFailures = 3
	realtimeIdleCaptures   = 4           // At most one minute of silent microphone audio.
	realtimeEchoTail       = time.Second // The ASR final can arrive after playback and endpointing.
)

var errRealtimeCaptureElapsed = errors.New("realtime capture window elapsed")

// The socket reader feeds microphone packets independently of the current
// reply. The lock fences late ASR callbacks after a wake, abort or disconnect.
type realtimeInput struct {
	mu      sync.Mutex
	current *realtimeCapture
	slots   chan struct{}
	empty   int
	// A temporary upstream failure drops the failed capture, not the socket.
	failures    int
	retryAt     time.Time
	playback    atomic.Pointer[realtimePlayback]
	nextCapture uint64 // Guarded by mu; never reused within the connection.
}

// The reply worker appends synthesized text while the ASR receiver compares
// candidates. Each playback owns its text so late workers cannot replace it.
type realtimePlayback struct {
	turn  uint64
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

// decideSpeech compares the ASR candidate with one snapshot of submitted TTS text.
// Its score describes text overlap and cannot identify the acoustic source.
func (rt *realtimeInput) decideSpeech(text string, includeText bool) realtimeSpeechDecision {
	text = normalizePlaybackText(text)
	decision := realtimeSpeechDecision{runes: utf8.RuneCountInString(text), accepted: true, reason: "no_playback"}
	p := rt.playback.Load()
	if p == nil {
		return decision
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.until.IsZero() && time.Now().After(p.until) {
		decision.reason = "echo_window_elapsed"
		return decision
	}
	decision.playbackTurn = p.turn
	if includeText {
		decision.playbackTail = playbackEchoTailRunes(p.text)
	}
	if text == "" {
		decision.accepted, decision.reason = false, "empty_candidate"
		return decision
	}
	if strings.Contains(p.text, text) {
		decision.accepted, decision.reason, decision.overlap = false, "playback_substring", 1
		return decision
	}
	// Use a bounded tail for the ordered match. This is submitted TTS text,
	// not confirmed audible audio; keep the existing heuristic until AEC
	// and interruption are validated on the actual device.
	decision.overlap = orderedOverlap(text, playbackEchoTailRunes(p.text))
	decision.accepted = decision.overlap < realtimeEchoOrderThreshold
	decision.reason = "below_overlap_threshold"
	if !decision.accepted {
		decision.reason = "ordered_playback_overlap"
	}
	return decision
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

// playbackEchoTailRunes bounds the approximate ordered-match search to the
// most recently submitted text. Submitted text can be ahead of actual playback.
func playbackEchoTailRunes(text string) string {
	runes := []rune(text)
	const tailRunes = 150
	if len(runes) <= tailRunes {
		return text
	}
	return string(runes[len(runes)-tailRunes:])
}

type realtimeCapture struct {
	number         uint64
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
		if time.Now().Before(rt.retryAt) {
			return // Drop audio during bounded upstream retry backoff.
		}
		select {
		case rt.slots <- struct{}{}:
		default:
			return
		}
		captureCtx, cancel := context.WithTimeoutCause(ctx, realtimeCaptureTimeout, errRealtimeCaptureElapsed)
		rt.nextCapture++
		current := &realtimeCapture{number: rt.nextCapture, input: newCaptureInput(), cancel: cancel}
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
	rt.clearFailures()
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
	var firstSpeech, echo sync.Once
	stopWarmup := func() {}
	defer func() { stopWarmup() }()
	result, err := s.recognize(ctx, current.input.sendPages, agent.RecognitionSignals{
		Accept: func(text string) bool {
			if ctx.Err() != nil {
				return false
			}
			decision := s.realtime.decideSpeech(text, s.logVoiceText)
			if decision.accepted {
				// Accept is called for ASR partial/final text before Speech.
				// This heuristic can accept an interjection, not prove acoustic origin.
				firstSpeech.Do(func() {
					s.interruptRealtimeReply(current, decision, text)
					if s.warmup != nil {
						stopWarmup = s.warmup(ctx, s.deviceTypeID)
					}
				})
				return true
			}
			echo.Do(func() {
				s.realtimeDecisionLog(current, decision, text).Msg("realtime recognition rejected by playback text heuristic")
			})
			return false
		},
		Final: current.input.endpoint,
	})
	// A provider may return a successful final after its capture deadline.
	// Do not promote a result from an expired or canceled capture.
	if errors.Is(context.Cause(ctx), errRealtimeCaptureElapsed) {
		err = errRealtimeCaptureElapsed
	} else if err == nil {
		err = ctx.Err()
	}
	s.finishRealtimeCapture(parent, current, result, err)
}

func (s *deviceCaptureSession) interruptRealtimeReply(current *realtimeCapture, decision realtimeSpeechDecision, text string) {
	rt := &s.realtime
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.current != current {
		return
	}
	aborted := s.turns.Abort()
	event := s.realtimeDecisionLog(current, decision, text)
	if aborted == 0 {
		event.Msg("realtime recognition accepted")
		return
	}
	event.Uint64("interrupted_turn", aborted).Msg("realtime reply interrupted by speech")
	if err := s.writeEvent(deviceEvent{Type: ttsMessage, State: deviceStopState}); err != nil {
		log.Debug().Err(err).Msg("stop realtime device playback")
		closeSocket(s.conn)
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
		rt.clearFailures()
		rt.empty++
		if rt.empty >= realtimeIdleCaptures && !s.turns.HasActive() {
			s.requestRealtimeEnd(current, xiaozhi.ConversationReasonIdle, websocket.CloseNormalClosure, "device realtime capture idle")
		}
		return
	case err != nil:
		log.Warn().Int64("device_id", s.deviceID).Str("device_session_id", s.sessionID).Uint64("capture_id", current.number).
			Interface("execution_failure", agent.DescribeExecutionFailure(err, "", "asr")).Msg("device realtime recognition failed")
		if rt.retryRecognition(err, time.Now()) {
			return // The next eligible microphone packet opens a fresh stream.
		}
		s.requestRealtimeEnd(current, xiaozhi.ConversationReasonRecognition, websocket.CloseTryAgainLater, "device realtime recognition failed")
		return
	}

	rt.empty = 0
	rt.clearFailures()
	// The recognizer normally signals speech before returning a final result.
	// Recheck under the same lock before starting the new generation.
	if aborted := s.turns.Abort(); aborted != 0 {
		s.realtimeCaptureLog(current).Uint64("interrupted_turn", aborted).Msg("realtime reply interrupted by recognition final")
		if err := s.writeEvent(deviceEvent{Type: ttsMessage, State: deviceStopState}); err != nil {
			closeSocket(s.conn)
			return
		}
	}
	turn := s.startTurn(ctx, xiaozhi.ModeRealtime, nil, func(context.Context) (agent.SpeechRecognition, error) {
		return result, nil
	})
	if turn == nil {
		s.realtimeCaptureLog(current).Msg("realtime recognition final could not start reply")
		s.requestRealtimeEnd(current, xiaozhi.ConversationReasonBusy, websocket.CloseTryAgainLater, "device realtime reply busy")
		return
	}
	s.voiceLogText(s.realtimeCaptureLog(current).Uint64("turn", turn.Number()).
		Int("recognized_runes", utf8.RuneCountInString(result.Text)), "transcript_preview", result.Text).
		Msg("realtime recognition final started reply")
}

// retryRecognition is called under realtime.mu. Retry only classified transient
// upstream failures, not invalid configuration, credentials or protocol errors.
// The third consecutive failure retains the existing end/close behavior.
func (rt *realtimeInput) retryRecognition(err error, now time.Time) bool {
	var remote *speecherr.Error
	if errors.As(err, &remote) {
		switch remote.Code {
		case speecherr.CodeTimeout, speecherr.CodeUnavailable, speecherr.CodeRateLimited:
		default:
			return false
		}
	} else if !errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	rt.failures++
	if rt.failures >= realtimeASRMaxFailures {
		return false
	}
	rt.empty = 0
	rt.retryAt = now.Add(realtimeASRRetryDelay)
	return true
}

func (rt *realtimeInput) clearFailures() {
	rt.failures = 0
	rt.retryAt = time.Time{}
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
