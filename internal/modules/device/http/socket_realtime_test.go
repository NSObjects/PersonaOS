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

func TestRealtimeVadDuringPlaybackDoesNotInterrupt(t *testing.T) {
	interrupted := make(chan error, 1)
	histories := make(chan []agent.Message, 2)
	conn := deviceTestConn(t, vadEchoRealtime(), heldRealtimeReply(interrupted, histories))
	sid := readFirmwareHello(t, conn)
	sendCaptureControl(t, conn, sid, deviceStartState, xiaozhi.ModeRealtime)
	sendRealtimePacket(t, conn)
	assertReplyEvent(t, conn, sid, sttMessage, "")
	assertReplyEvent(t, conn, sid, ttsMessage, deviceStartState)
	assertTestPacket(t, conn)

	// The second packet fires only VAD speech while the reply is still
	// audible: speaker echo is the likely cause, so the playback must keep
	// going without an interrupt or an early tts/stop.
	sendRealtimePacket(t, conn)
	select {
	case err := <-interrupted:
		t.Fatalf("echo VAD interrupted playback: got %v, want no interrupt", err)
	case <-time.After(300 * time.Millisecond):
	}
	if err := conn.SetReadDeadline(time.Now().Add(200 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := conn.ReadMessage(); err == nil {
		t.Fatal("unexpected device event during echo-gated playback")
	}
	if err := conn.SetReadDeadline(time.Time{}); err != nil {
		t.Fatal(err)
	}
}

// vadEchoRealtime completes the first capture normally; the second fires only
// VAD speech without text, simulating the speaker echo a microphone picks up
// while the device is still playing.
func vadEchoRealtime() deviceRecognizer {
	var captures atomic.Int32
	return func(ctx context.Context, source agent.OpusPageSource, signals agent.RecognitionSignals) (agent.SpeechRecognition, error) {
		err := source(ctx, func(page []byte) error {
			if !bytes.HasSuffix(page, []byte{0x18, 1, 2}) {
				return nil
			}
			if captures.Add(1) == 2 {
				signals.Speech()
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
			signals.Speech()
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
			if got := rt.acceptSpeech(tt.text); got != tt.want {
				t.Fatalf("accept speech = %t, want %t", got, tt.want)
			}
		})
	}
	echo.end()
	if got := rt.acceptSpeech("天气很好"); got {
		t.Fatalf("accept speech immediately after playback = %t, want false", got)
	}
	echo.until = time.Unix(0, 0)
	if got := rt.acceptSpeech("天气很好"); !got {
		t.Fatalf("accept speech after echo window = %t, want true", got)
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
