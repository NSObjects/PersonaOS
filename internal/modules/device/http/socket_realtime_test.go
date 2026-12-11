package devicehttp

import (
	"bytes"
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/NSObjects/go-speech/audio"
	"github.com/NSObjects/go-speech/speecherr"

	"github.com/gorilla/websocket"

	agent "github.com/NSObjects/PersonaOS/internal/modules/agentdemo/usecase"
	"github.com/NSObjects/PersonaOS/internal/modules/device/protocol/xiaozhi"
)

func TestRealtimeStopThenRestartFencesOldCapture(t *testing.T) {
	for _, mode := range []xiaozhi.ListeningMode{xiaozhi.ModeRealtime, xiaozhi.ModeManual} {
		t.Run(string(mode), func(t *testing.T) {
			testRealtimeRestart(t, mode)
		})
	}
}

func testRealtimeRestart(t *testing.T, mode xiaozhi.ListeningMode) {
	t.Helper()
	started := make(chan struct{})
	canceled := make(chan struct{})
	release := make(chan struct{})
	releaseOld := sync.OnceFunc(func() { close(release) })
	var captures atomic.Int32
	conn := deviceTestConn(t, func(ctx context.Context, source agent.OpusPageSource, signals agent.RecognitionSignals) (agent.SpeechRecognition, error) {
		if captures.Add(1) != 1 {
			return simulateRecognition(ctx, source, signals)
		}
		close(started)
		<-ctx.Done()
		close(canceled)
		<-release
		return agent.SpeechRecognition{Text: "obsolete recognition"}, nil
	}, testReply)
	t.Cleanup(releaseOld)
	sid := readFirmwareHello(t, conn)
	sendCaptureControl(t, conn, sid, deviceStartState, xiaozhi.ModeRealtime)
	sendRealtimePacket(t, conn)
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("first recognition did not start")
	}
	sendCaptureControl(t, conn, sid, deviceStopState, "")
	sendCaptureControl(t, conn, sid, deviceStartState, mode)
	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Fatal("restart did not cancel previous capture")
	}
	sendRealtimePacket(t, conn)
	if mode == xiaozhi.ModeManual {
		sendCaptureControl(t, conn, sid, deviceStopState, "")
	}
	releaseOld()
	var event deviceEvent
	if err := conn.ReadJSON(&event); err != nil {
		t.Fatal(err)
	}
	if event.Type != sttMessage || event.Text != simulatedTranscript || event.SessionID != sid {
		t.Fatalf("stale recognition crossed restart: %+v", event)
	}
	assertReplyEvent(t, conn, sid, ttsMessage, deviceStartState)
	assertTestPacket(t, conn)
	assertTestPacket(t, conn)
	assertReplyEvent(t, conn, sid, ttsMessage, deviceStopState)
	if captures.Load() != 2 {
		t.Fatalf("captures=%d, want two", captures.Load())
	}
}

func TestRealtimeWakeDeliversReply(t *testing.T) {
	conn := deviceTestConn(t, simulateRecognition, testReply)
	sid := readFirmwareHello(t, conn)
	sendCaptureControl(t, conn, sid, "detect", "")
	sendCaptureControl(t, conn, sid, deviceStartState, xiaozhi.ModeRealtime)
	for range 2 {
		sendRealtimePacket(t, conn)
		assertReplyEvent(t, conn, sid, sttMessage, "")
		assertReplyEvent(t, conn, sid, ttsMessage, deviceStartState)
		assertTestPacket(t, conn)
		assertTestPacket(t, conn)
		assertReplyEvent(t, conn, sid, ttsMessage, deviceStopState)
	}
}

func TestRealtimeSpeechInterruptsPlaybackBeforeFinal(t *testing.T) {
	allowFinal := make(chan struct{})
	interrupted := make(chan error, 1)
	histories := make(chan []agent.Message, 2)
	conn := deviceTestConn(t, delayedRealtimeFinal(allowFinal), heldRealtimeReply(interrupted, histories))
	sid := readFirmwareHello(t, conn)
	sendCaptureControl(t, conn, sid, deviceStartState, xiaozhi.ModeRealtime)
	sendRealtimePacket(t, conn)
	assertReplyEvent(t, conn, sid, sttMessage, "")
	assertReplyEvent(t, conn, sid, ttsMessage, deviceStartState)
	assertTestPacket(t, conn)

	// No second listen/start or abort is sent. The mic keeps streaming while
	// the firmware is Speaking, and the ASR partial interrupts the reply.
	sendRealtimePacket(t, conn)
	assertReplyEvent(t, conn, sid, ttsMessage, deviceStopState)
	select {
	case err := <-interrupted:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("old playback error: got %v, want context cancellation", err)
		}
	case <-time.After(time.Second):
		t.Fatal("old playback did not stop")
	}
	close(allowFinal)
	assertReplyEvent(t, conn, sid, sttMessage, "")
	assertReplyEvent(t, conn, sid, ttsMessage, deviceStartState)
	assertTestPacket(t, conn)
	assertTestPacket(t, conn)
	assertReplyEvent(t, conn, sid, ttsMessage, deviceStopState)
	for range 2 {
		assertDeviceHistory(t, <-histories, 0)
	}
}

func TestRealtimeRejectedTextDoesNotInterrupt(t *testing.T) {
	interrupted := make(chan error, 1)
	histories := make(chan []agent.Message, 2)
	conn := deviceTestConn(t, rejectedTextRealtime(), heldRealtimeReply(interrupted, histories))
	sid := readFirmwareHello(t, conn)
	sendCaptureControl(t, conn, sid, deviceStartState, xiaozhi.ModeRealtime)
	sendRealtimePacket(t, conn)
	assertReplyEvent(t, conn, sid, sttMessage, "")
	assertReplyEvent(t, conn, sid, ttsMessage, deviceStartState)
	assertTestPacket(t, conn)

	// The second capture has a candidate rejected by the playback filter.
	// The active reply must not be interrupted by an unaccepted candidate.
	sendRealtimePacket(t, conn)
	select {
	case err := <-interrupted:
		t.Fatalf("rejected text interrupted playback: got %v, want no interrupt", err)
	case <-time.After(300 * time.Millisecond):
	}
	if err := conn.SetReadDeadline(time.Now().Add(200 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := conn.ReadMessage(); err == nil {
		t.Fatal("unexpected device event after rejected recognition")
	}
	if err := conn.SetReadDeadline(time.Time{}); err != nil {
		t.Fatal(err)
	}
}

// rejectedTextRealtime completes the first capture normally. The second
// presents punctuation-only ASR text, which the active playback filter rejects.
func rejectedTextRealtime() deviceRecognizer {
	var captures atomic.Int32
	return func(ctx context.Context, source agent.OpusPageSource, signals agent.RecognitionSignals) (agent.SpeechRecognition, error) {
		err := source(ctx, func(page []byte) error {
			if !bytes.HasSuffix(page, []byte{0x18, 1, 2}) {
				return nil
			}
			if captures.Add(1) == 2 {
				if signals.Accept("...") {
					return errors.New("punctuation-only candidate was accepted")
				}
				return nil
			}
			if !signals.Accept(simulatedTranscript) {
				return errors.New("realtime test speech was discarded")
			}
			signals.Final()
			return nil
		})
		return agent.SpeechRecognition{Text: simulatedTranscript}, err
	}
}

func delayedRealtimeFinal(allowFinal <-chan struct{}) deviceRecognizer {
	var captures atomic.Int32
	return func(ctx context.Context, source agent.OpusPageSource, signals agent.RecognitionSignals) (agent.SpeechRecognition, error) {
		number := captures.Add(1)
		err := source(ctx, func(page []byte) error {
			if !bytes.HasSuffix(page, []byte{0x18, 1, 2}) {
				return nil
			}
			if !signals.Accept(simulatedTranscript) {
				return errors.New("realtime test speech was discarded")
			}
			if number == 2 {
				select {
				case <-allowFinal:
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			signals.Final()
			return nil
		})
		return agent.SpeechRecognition{Text: simulatedTranscript}, err
	}
}

func TestRealtimePlaybackEchoFilter(t *testing.T) {
	var rt realtimeInput
	echo := &realtimePlayback{}
	echo.appendText("你好，今")
	echo.appendText("天天气很好。PersonaOS")
	rt.playback.Store(echo)
	for _, tt := range []struct {
		text string
		want bool
	}{
		{"你好！今天", false},
		{"personaos", false},
		{"停一下，我有问题", true},
		{"今天天气怎么样", true},
		// ASR misrecognizes leaked echo with substitutions, insertions or
		// deletions: the exact substring fails but the recognized order still
		// follows the recently played text, so the ordered overlap rejects it.
		{"今天天很", false},
		{"今天天汽很好", false},
	} {
		t.Run(tt.text, func(t *testing.T) {
			if got := rt.decideSpeech(tt.text, false).accepted; got != tt.want {
				t.Fatalf("accept speech = %t, want %t", got, tt.want)
			}
		})
	}
	echo.end()
	if got := rt.decideSpeech("天气很好", false).accepted; got {
		t.Fatalf("accept speech immediately after playback = %t, want false", got)
	}
	echo.until = time.Unix(0, 0)
	if got := rt.decideSpeech("天气很好", false).accepted; !got {
		t.Fatalf("accept speech after echo window = %t, want true", got)
	}
}

func TestRealtimeEchoDecisionReportsActualScore(t *testing.T) {
	var rt realtimeInput
	echo := &realtimePlayback{turn: 7}
	echo.appendText("甲乙丙丁")
	rt.playback.Store(echo)
	for _, tt := range []struct {
		text     string
		accepted bool
		runes    int
		score    float64
		reason   string
	}{
		{"甲乙", false, 2, 1, "playback_substring"},
		{"甲乙丙戊", false, 4, 0.75, "ordered_playback_overlap"},
		{"丁丙乙甲", true, 4, 0.25, "below_overlap_threshold"},
		{"...", false, 0, 0, "empty_candidate"},
	} {
		t.Run(tt.reason, func(t *testing.T) {
			want := realtimeSpeechDecision{
				accepted: tt.accepted, runes: tt.runes, overlap: tt.score,
				reason: tt.reason, playbackTurn: 7, playbackTail: "甲乙丙丁",
			}
			if got := rt.decideSpeech(tt.text, true); got != want {
				t.Fatalf("candidate %q: got %+v, want %+v", tt.text, got, want)
			}
		})
	}
	echo.until = time.Unix(0, 0)
	want := realtimeSpeechDecision{accepted: true, runes: 2, reason: "echo_window_elapsed"}
	if got := rt.decideSpeech("甲乙", true); got != want {
		t.Fatalf("expired playback: got %+v, want %+v", got, want)
	}
}

func TestRealtimeCaptureWindowDoesNotAbortActiveReply(t *testing.T) {
	for name, captureErr := range map[string]error{
		"local window":       errRealtimeCaptureElapsed,
		"provider input gap": &speecherr.Error{Provider: "volcengine", Code: speecherr.CodeTimeout, RemoteCode: "45000081"},
	} {
		t.Run(name, func(t *testing.T) {
			current := &realtimeCapture{}
			s := &deviceCaptureSession{realtime: realtimeInput{current: current}}
			turn, err := s.turns.Begin(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { s.turns.Finish(turn) })
			s.finishRealtimeCapture(t.Context(), current, agent.SpeechRecognition{}, captureErr)
			if s.realtime.current != nil || s.realtime.empty != 1 || !s.turns.IsActive(turn) {
				t.Fatalf("capture = %p, idle windows = %d, active reply = %t, want nil, 1, true", s.realtime.current, s.realtime.empty, s.turns.IsActive(turn))
			}
		})
	}
}

func heldRealtimeReply(interrupted chan<- error, histories chan<- []agent.Message) deviceReply {
	reply := testReply
	var replies atomic.Int32
	return func(ctx context.Context, in agent.ChatInput, emit func(audio.Chunk) error) (agent.ChatOutput, error) {
		histories <- in.History
		if replies.Add(1) != 1 {
			return reply(ctx, in, emit)
		}
		chunks := 0
		out, err := reply(ctx, in, func(chunk audio.Chunk) error {
			chunks++
			if chunks == 2 {
				<-ctx.Done()
			}
			return emit(chunk)
		})
		interrupted <- err
		return out, err
	}
}

func sendRealtimePacket(t *testing.T, conn *websocket.Conn) {
	t.Helper()
	if err := conn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := conn.WriteMessage(websocket.BinaryMessage, []byte{0x18, 1, 2}); err != nil {
		t.Fatal(err)
	}
}

func TestCanceledPlaybackCannotRestoreEchoState(t *testing.T) {
	s := &deviceCaptureSession{}
	first, err := s.turns.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	old := &realtimePlayback{}
	if err := s.publishPlayback(first, old); err != nil {
		t.Fatal(err)
	}
	s.resetRealtime(false)
	if s.realtime.playback.Load() != nil {
		t.Fatal("reset retained old echo")
	}
	if err := s.publishPlayback(first, old); !errors.Is(err, context.Canceled) || s.realtime.playback.Load() != nil {
		t.Fatalf("stale playback restored after reset: %v", err)
	}
	second, err := s.turns.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer s.turns.Close()
	next := &realtimePlayback{}
	if err := s.publishPlayback(second, next); err != nil {
		t.Fatal(err)
	}
	if err := s.publishPlayback(first, old); !errors.Is(err, context.Canceled) || s.realtime.playback.Load() != next {
		t.Fatalf("old playback overwrote new generation: %v", err)
	}
}

func TestRealtimeTransientASRFailureKeepsActiveReply(t *testing.T) {
	current := &realtimeCapture{}
	s := &deviceCaptureSession{realtime: realtimeInput{current: current}}
	turn, err := s.turns.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer s.turns.Finish(turn)
	s.finishRealtimeCapture(t.Context(), current, agent.SpeechRecognition{}, &speecherr.Error{Code: speecherr.CodeUnavailable})
	if s.realtime.current != nil || s.realtime.failures != 1 || s.realtime.retryAt.IsZero() || !s.turns.IsActive(turn) {
		t.Fatal("temporary ASR failure did not preserve the active reply and schedule recovery")
	}
	// Packets during the backoff must not open another upstream stream.
	s.captureRealtime(t.Context(), []byte{0x18, 1, 2})
	if s.realtime.current != nil {
		t.Fatal("capture started during backoff")
	}
}

func TestRealtimeASRRetryBudget(t *testing.T) {
	now := time.Now()
	for _, code := range []speecherr.Code{speecherr.CodeTimeout, speecherr.CodeUnavailable, speecherr.CodeRateLimited} {
		var rt realtimeInput
		err := &speecherr.Error{Code: code}
		for attempt := 1; attempt <= realtimeASRMaxFailures; attempt++ {
			if got, want := rt.retryRecognition(err, now), attempt < realtimeASRMaxFailures; got != want {
				t.Fatalf("code=%s attempt=%d retry=%t want=%t", code, attempt, got, want)
			}
		}
		rt.clearFailures()
		if rt.failures != 0 || !rt.retryAt.IsZero() || !rt.retryRecognition(err, now) {
			t.Fatalf("code=%s retry budget did not reset", code)
		}
	}
	for _, err := range []error{
		&speecherr.Error{Code: speecherr.CodeUnauthorized},
		&speecherr.Error{Code: speecherr.CodeInvalidArgument},
		&speecherr.Error{Code: speecherr.CodeProtocol},
		errors.New("unknown failure"),
	} {
		var rt realtimeInput
		if rt.retryRecognition(err, now) || rt.failures != 0 {
			t.Fatalf("unclassified or permanent failure retried: %v", err)
		}
	}
}

func TestRealtimeExpiredCaptureRejectsLateSuccessfulRecognition(t *testing.T) {
	current := &realtimeCapture{input: newCaptureInput(), cancel: func() {}}
	s := &deviceCaptureSession{
		realtime: realtimeInput{current: current, slots: make(chan struct{}, 1)},
		recognize: func(context.Context, agent.OpusPageSource, agent.RecognitionSignals) (agent.SpeechRecognition, error) {
			return agent.SpeechRecognition{Text: "late recognition"}, nil
		},
	}
	turn, err := s.turns.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer s.turns.Finish(turn)
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	cancel(errRealtimeCaptureElapsed)
	s.realtime.slots <- struct{}{}
	s.workers.Add(1)
	s.runRealtimeCapture(t.Context(), ctx, current)
	if s.realtime.current != nil || s.realtime.empty != 1 || !s.turns.IsActive(turn) {
		t.Fatal("expired ASR result affected the active reply")
	}
}
