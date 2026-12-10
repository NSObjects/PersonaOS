package devicehttp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/NSObjects/go-speech/audio"
	"github.com/NSObjects/go-speech/audio/codec/opus"
	"github.com/gorilla/websocket"

	agent "github.com/NSObjects/PersonaOS/internal/modules/agentdemo/usecase"
	"github.com/NSObjects/PersonaOS/internal/modules/device/protocol/xiaozhi"
)

const simulatedReply = "测试回复"

func TestDeviceVoiceReplyAndNextListen(t *testing.T) {
	inputs := make(chan agent.ChatInput, 2)
	reply := testReply
	conn := deviceTestConn(t, simulateRecognition, func(ctx context.Context, in agent.ChatInput, emit func(audio.Chunk) error) (agent.ChatOutput, error) {
		inputs <- in
		return reply(ctx, in, emit)
	})
	sid := readFirmwareHello(t, conn)
	for turn := range 2 {
		sendTestUtterance(t, conn, sid)
		assertReplyEvent(t, conn, sid, sttMessage, "")
		assertReplyEvent(t, conn, sid, ttsMessage, deviceStartState)
		for range 2 {
			assertTestPacket(t, conn)
		}
		assertReplyEvent(t, conn, sid, ttsMessage, deviceStopState)
		in := <-inputs
		if in.SessionID != sid || in.DeviceTypeID != 2 || in.Remember {
			t.Fatalf("unexpected device context: %+v", in)
		}
		assertDeviceHistory(t, in.History, turn)
	}
}

func TestDeviceVoiceReplyDrainsAudioBeyondPlaybackQueue(t *testing.T) {
	const frames = playbackQueue + playbackPrime + 2
	frameBytes := xiaozhi.PlaybackRate * xiaozhi.PlaybackFrameDuration * 2 / 1000
	conn := deviceTestConn(t, simulateRecognition, func(_ context.Context, in agent.ChatInput, emit func(audio.Chunk) error) (agent.ChatOutput, error) {
		format := audio.Format{Encoding: audio.EncodingPCM16LE, SampleRate: xiaozhi.PlaybackRate, Channels: 1}
		if err := emit(audio.Chunk{Data: make([]byte, frames*frameBytes+2), Format: format}); err != nil {
			return agent.ChatOutput{}, err
		}
		return agent.ChatOutput{DeviceTypeID: in.DeviceTypeID, Reply: simulatedReply}, nil
	})
	sid := readFirmwareHello(t, conn)
	sendTestUtterance(t, conn, sid)
	assertReplyEvent(t, conn, sid, sttMessage, "")
	assertReplyEvent(t, conn, sid, ttsMessage, deviceStartState)
	for range frames + 1 {
		assertTestPacket(t, conn)
	}
	assertReplyEvent(t, conn, sid, ttsMessage, deviceStopState)
}

func assertReplyEvent(t *testing.T, conn *websocket.Conn, sid, kind, state string) {
	t.Helper()
	messageType, data, err := conn.ReadMessage()
	if err != nil {
		t.Fatal(err)
	}
	var msg deviceEvent
	if messageType != websocket.TextMessage || json.Unmarshal(data, &msg) != nil ||
		msg.SessionID != sid || msg.Type != kind || msg.State != state {
		t.Fatalf("unexpected device event: %s", data)
	}
}

func testReply(ctx context.Context, in agent.ChatInput, emit func(audio.Chunk) error) (agent.ChatOutput, error) {
	if err := ctx.Err(); err != nil {
		return agent.ChatOutput{}, err
	}
	const sampleBytes = 2
	frame := make([]byte, xiaozhi.PlaybackRate*xiaozhi.PlaybackFrameDuration*sampleBytes/1000)
	format := audio.Format{Encoding: audio.EncodingPCM16LE, SampleRate: xiaozhi.PlaybackRate, Channels: 1}
	for range 2 {
		if err := emit(audio.Chunk{Data: frame, Format: format}); err != nil {
			return agent.ChatOutput{}, err
		}
	}
	return agent.ChatOutput{DeviceTypeID: in.DeviceTypeID, Reply: simulatedReply}, nil
}

func assertDeviceHistory(t *testing.T, history []agent.Message, turn int) {
	t.Helper()
	if len(history) != turn*2 {
		t.Fatalf("history length %d, want %d", len(history), turn*2)
	}
	if turn > 0 && (history[0].Role != "user" || history[0].Content != simulatedTranscript ||
		history[1].Role != "assistant" || history[1].Content != simulatedReply) {
		t.Fatalf("unexpected history: %+v", history)
	}
}

func TestDeviceReplyErrorWaitsForQueuedAudio(t *testing.T) {
	conn := deviceTestConn(t, simulateRecognition, func(ctx context.Context, in agent.ChatInput, emit func(audio.Chunk) error) (agent.ChatOutput, error) {
		_, err := testReply(ctx, in, emit)
		if err != nil {
			return agent.ChatOutput{}, err
		}
		return agent.ChatOutput{}, errors.New("provider failed after audio")
	})
	sid := readFirmwareHello(t, conn)
	sendTestUtterance(t, conn, sid)
	assertReplyEvent(t, conn, sid, sttMessage, "")
	assertReplyEvent(t, conn, sid, ttsMessage, deviceStartState)
	assertTestPacket(t, conn)
	assertTestPacket(t, conn)
	lastPacketAt := time.Now()
	// A failed reply ends the turn with tts/stop after the queued playback
	// drains, and keeps the connection so the conversation can continue.
	assertReplyEvent(t, conn, sid, ttsMessage, deviceStopState)
	if elapsed := time.Since(lastPacketAt); elapsed < playbackTail/2 {
		t.Fatalf("failed reply ended %s after last packet, want at least %s for queued playback", elapsed, playbackTail/2)
	}
	sendTestUtterance(t, conn, sid)
	assertReplyEvent(t, conn, sid, sttMessage, "")
	assertReplyEvent(t, conn, sid, ttsMessage, deviceStartState)
	assertTestPacket(t, conn)
	assertTestPacket(t, conn)
	assertReplyEvent(t, conn, sid, ttsMessage, deviceStopState)
}

func TestDeviceAbortPreventsStalePlaybackAndHistory(t *testing.T) {
	reply := testReply
	var attempts atomic.Int32
	canceled := make(chan error, 1)
	inputs := make(chan agent.ChatInput, 2)
	conn := deviceTestConn(t, simulateRecognition, func(ctx context.Context, in agent.ChatInput, emit func(audio.Chunk) error) (agent.ChatOutput, error) {
		inputs <- in
		if attempts.Add(1) != 1 {
			return reply(ctx, in, emit)
		}
		chunks := 0
		out, err := reply(ctx, in, func(chunk audio.Chunk) error {
			chunks++
			// After headers and the first packet, keep the provider alive
			// until abort, then deliberately try to emit its next packet.
			if chunks == 2 {
				<-ctx.Done()
			}
			return emit(chunk)
		})
		canceled <- err
		return out, err
	})
	sid := readFirmwareHello(t, conn)
	sendTestUtterance(t, conn, sid)
	assertReplyEvent(t, conn, sid, sttMessage, "")
	assertReplyEvent(t, conn, sid, ttsMessage, deviceStartState)
	assertTestPacket(t, conn)
	if err := conn.WriteJSON(map[string]string{"session_id": sid, "type": "abort"}); err != nil {
		t.Fatal(err)
	}
	assertReplyEvent(t, conn, sid, ttsMessage, deviceStopState)
	select {
	case err := <-canceled:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("old reply cancellation = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("old reply did not cancel")
	}
	assertDeviceHistory(t, (<-inputs).History, 0)
	sendTestUtterance(t, conn, sid)
	assertReplyEvent(t, conn, sid, sttMessage, "")
	assertReplyEvent(t, conn, sid, ttsMessage, deviceStartState)
	assertTestPacket(t, conn)
	assertTestPacket(t, conn)
	assertReplyEvent(t, conn, sid, ttsMessage, deviceStopState)
	assertDeviceHistory(t, (<-inputs).History, 0)
}

func sendTestUtterance(t *testing.T, conn *websocket.Conn, sid string) {
	t.Helper()
	if err := conn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	sendCaptureControl(t, conn, sid, deviceStartState, xiaozhi.ModeManual)
	if err := conn.WriteMessage(websocket.BinaryMessage, []byte{0x18, 1, 2}); err != nil {
		t.Fatal(err)
	}
	sendCaptureControl(t, conn, sid, deviceStopState, "")
}

func assertTestPacket(t *testing.T, conn *websocket.Conn) {
	t.Helper()
	kind, data, err := conn.ReadMessage()
	if err != nil || kind != websocket.BinaryMessage {
		t.Fatalf("playback message: got kind %d and error %v, want binary Opus", kind, err)
	}
	duration, err := opus.PacketDuration(data)
	if err != nil || duration != xiaozhi.PlaybackFrameDuration*time.Millisecond {
		t.Fatalf("Opus packet duration: got %s and error %v, want %dms", duration, err, xiaozhi.PlaybackFrameDuration)
	}
}

func TestDeviceStartsSpeechBeforeFirstAudio(t *testing.T) {
	release := make(chan struct{})
	conn := deviceTestConn(t, simulateRecognition, func(ctx context.Context, in agent.ChatInput, emit func(audio.Chunk) error) (agent.ChatOutput, error) {
		if err := agent.NotifySpeechStart(ctx); err != nil {
			return agent.ChatOutput{}, err
		}
		select {
		case <-ctx.Done():
			return agent.ChatOutput{}, ctx.Err()
		case <-release:
			return testReply(ctx, in, emit)
		}
	})
	sid := readFirmwareHello(t, conn)
	sendTestUtterance(t, conn, sid)
	assertReplyEvent(t, conn, sid, sttMessage, "")
	// The provider cannot emit audio until the client has seen Start.
	assertReplyEvent(t, conn, sid, ttsMessage, deviceStartState)
	close(release)
	assertTestPacket(t, conn)
	assertTestPacket(t, conn)
	assertReplyEvent(t, conn, sid, ttsMessage, deviceStopState)
}

func TestDeviceSendsFirstPacketWithoutWaitingForSecond(t *testing.T) {
	release := make(chan struct{})
	conn := deviceTestConn(t, simulateRecognition, func(ctx context.Context, in agent.ChatInput, emit func(audio.Chunk) error) (agent.ChatOutput, error) {
		format := audio.Format{Encoding: audio.EncodingPCM16LE, SampleRate: xiaozhi.PlaybackRate, Channels: 1}
		frame := make([]byte, fixtureFrameBytes)
		if err := emit(audio.Chunk{Format: format, Data: frame}); err != nil {
			return agent.ChatOutput{}, err
		}
		select {
		case <-ctx.Done():
			return agent.ChatOutput{}, ctx.Err()
		case <-release:
			return testReply(ctx, in, emit)
		}
	})
	sid := readFirmwareHello(t, conn)
	sendTestUtterance(t, conn, sid)
	assertReplyEvent(t, conn, sid, sttMessage, "")
	assertReplyEvent(t, conn, sid, ttsMessage, deviceStartState)
	assertTestPacket(t, conn)
	close(release)
	assertTestPacket(t, conn)
	assertTestPacket(t, conn)
	assertReplyEvent(t, conn, sid, ttsMessage, deviceStopState)
}

func TestDeviceAbortAfterEarlyStartBeforeAudio(t *testing.T) {
	var attempts atomic.Int32
	conn := deviceTestConn(t, simulateRecognition, func(ctx context.Context, in agent.ChatInput, emit func(audio.Chunk) error) (agent.ChatOutput, error) {
		if attempts.Add(1) != 1 {
			return testReply(ctx, in, emit)
		}
		if err := agent.NotifySpeechStart(ctx); err != nil {
			return agent.ChatOutput{}, err
		}
		<-ctx.Done()
		return agent.ChatOutput{}, ctx.Err()
	})
	sid := readFirmwareHello(t, conn)
	sendTestUtterance(t, conn, sid)
	assertReplyEvent(t, conn, sid, sttMessage, "")
	assertReplyEvent(t, conn, sid, ttsMessage, deviceStartState)
	if err := conn.WriteJSON(map[string]string{"session_id": sid, "type": "abort"}); err != nil {
		t.Fatal(err)
	}
	assertReplyEvent(t, conn, sid, ttsMessage, deviceStopState)
	sendTestUtterance(t, conn, sid)
	assertReplyEvent(t, conn, sid, sttMessage, "")
	assertReplyEvent(t, conn, sid, ttsMessage, deviceStartState)
	assertTestPacket(t, conn)
	assertTestPacket(t, conn)
	assertReplyEvent(t, conn, sid, ttsMessage, deviceStopState)
}

func TestDevicePlaybackTargetLeadFitsFirmwareBuffer(t *testing.T) {
	// The firmware decode queue holds 1200/60 = 20 frames. The target lead
	// plus one burst frame must stay below it or PushPacketToDecodeQueue
	// silently drops packets.
	if playbackTargetLead+playbackFrame > 20*playbackFrame {
		t.Fatalf("target lead %s exceeds the firmware decode queue", playbackTargetLead)
	}
	if playbackFillFrame >= playbackFrame {
		t.Fatalf("fill step %s must be faster than playout %s", playbackFillFrame, playbackFrame)
	}
}

func TestDevicePlaybackIntervalFillsBelowTargetLead(t *testing.T) {
	if got := playbackInterval(playbackTargetLead - playbackFrame); got != playbackFillFrame {
		t.Fatalf("interval below target lead: got %s, want %s", got, playbackFillFrame)
	}
	if got := playbackInterval(playbackTargetLead); got != playbackFrame {
		t.Fatalf("interval at target lead: got %s, want %s", got, playbackFrame)
	}
	if got := playbackInterval(playbackTargetLead + 5*playbackFrame); got != playbackFrame {
		t.Fatalf("interval above target lead: got %s, want %s", got, playbackFrame)
	}
	if got := playbackInterval(-time.Second); got != playbackFillFrame {
		t.Fatalf("interval after starvation: got %s, want %s", got, playbackFillFrame)
	}
}

func TestDevicePlaybackTailCoversFirmwareDrainWindow(t *testing.T) {
	const (
		queuedFrames   = 2
		decodingFrames = 1
		outputFrames   = 1
	)
	want := (queuedFrames + decodingFrames + outputFrames) * playbackFrame
	if playbackTail < want {
		t.Fatalf("playback tail = %s, want at least %s for firmware drain", playbackTail, want)
	}
	if playbackTail-want < 2*playbackFrame {
		t.Fatalf("playback tail margin = %s, want at least %s", playbackTail-want, 2*playbackFrame)
	}
}

func TestDevicePlaybackClockDoesNotAccumulateWriteDelay(t *testing.T) {
	start := time.Unix(0, 0)
	deadline := start
	for frame := 1; frame <= 30; frame++ {
		// The provider and write path reach the scheduler a few milliseconds
		// after each target. That delay must not move later frame deadlines.
		want := start.Add(time.Duration(frame) * playbackFrame)
		deadline = nextPlaybackDeadline(deadline, want.Add(3*time.Millisecond), playbackFrame)
		if !deadline.Equal(want) {
			t.Fatalf("frame %d deadline: got %v, want %v", frame, deadline, want)
		}
	}
	now := deadline.Add(500 * time.Millisecond)
	if got := nextPlaybackDeadline(deadline, now, playbackFrame); !got.Equal(now) {
		t.Fatalf("deadline after provider pause: got %v, want to restart at %v", got, now)
	}
}

func TestDevicePlaybackDoesNotWaitForSecondPrime(t *testing.T) {
	packets := make(chan []byte, 1)
	packets <- []byte{1}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	prime, err := primeDevicePlayback(ctx, packets)
	if err != nil || len(prime) != 1 || !bytes.Equal(prime[0], []byte{1}) {
		t.Fatalf("single available packet: prime=%v err=%v", prime, err)
	}
}

func TestDevicePlaybackPrimesBoundedPackets(t *testing.T) {
	packets := make(chan []byte, playbackPrime+1)
	for i := range playbackPrime + 1 {
		packets <- []byte{byte(i)}
	}
	prime, err := primeDevicePlayback(t.Context(), packets)
	if err != nil || len(prime) != playbackPrime || len(packets) != 1 {
		t.Fatalf("priming got %d initial and %d waiting packets with error %v, want %d initial and one waiting",
			len(prime), len(packets), err, playbackPrime)
	}
	for i, packet := range prime {
		if !bytes.Equal(packet, []byte{byte(i)}) {
			t.Fatalf("primed packet %d: got %x, want %x", i, packet, []byte{byte(i)})
		}
	}
}

func TestDevicePlaybackFillsTargetLead(t *testing.T) {
	// The provider delivers 12 frames instantly. The sender must stream them
	// faster than the 1x playout clock so jitter drains the firmware buffer
	// instead of the codec queue.
	frames := playbackTargetLead/playbackFrame + 2
	conn := deviceTestConn(t, simulateRecognition, func(ctx context.Context, in agent.ChatInput, emit func(audio.Chunk) error) (agent.ChatOutput, error) {
		if err := ctx.Err(); err != nil {
			return agent.ChatOutput{}, err
		}
		const sampleBytes = 2
		frame := make([]byte, xiaozhi.PlaybackRate*xiaozhi.PlaybackFrameDuration*sampleBytes/1000)
		format := audio.Format{Encoding: audio.EncodingPCM16LE, SampleRate: xiaozhi.PlaybackRate, Channels: 1}
		for range frames {
			if err := emit(audio.Chunk{Data: frame, Format: format}); err != nil {
				return agent.ChatOutput{}, err
			}
		}
		return agent.ChatOutput{DeviceTypeID: in.DeviceTypeID, Reply: simulatedReply}, nil
	})
	sid := readFirmwareHello(t, conn)
	sendTestUtterance(t, conn, sid)
	assertReplyEvent(t, conn, sid, sttMessage, "")
	assertReplyEvent(t, conn, sid, ttsMessage, deviceStartState)
	firstAt := time.Now()
	for range frames {
		assertTestPacket(t, conn)
	}
	if elapsed := time.Since(firstAt); elapsed >= time.Duration(frames)*playbackFrame-playbackFrame {
		t.Fatalf("%d frames streamed in %s, want faster than 1x playout %s",
			frames, elapsed, time.Duration(frames)*playbackFrame)
	}
	// Sending early must not end the turn early: tts/stop waits for the real
	// playout end plus the firmware drain window.
	assertReplyEvent(t, conn, sid, ttsMessage, deviceStopState)
	if elapsed := time.Since(firstAt); elapsed < time.Duration(frames)*playbackFrame-playbackFrame {
		t.Fatalf("tts stop after %s, want at least the playout duration %s",
			elapsed, time.Duration(frames)*playbackFrame-playbackFrame)
	}
}

func TestDeviceTurnTraceCountsStarvation(t *testing.T) {
	trace := &deviceTurnTrace{}
	trace.starve(playbackStarveGap)
	trace.starve(5 * playbackFrame)
	trace.starve(3 * playbackFrame)
	if trace.starves != 2 || trace.starveMax != 5*playbackFrame {
		t.Fatalf("starvation: got %d gaps with max %s, want 2 gaps with max %s",
			trace.starves, trace.starveMax, 5*playbackFrame)
	}
}

// No connection is installed: a stale generation must be rejected before
// touching the network or changing the active lease.
func TestStaleReplyCannotRenewReadDeadline(t *testing.T) {
	s := &deviceCaptureSession{}
	old, err := s.turns.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	s.turns.Abort()
	next, err := s.turns.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer s.turns.Close()
	if err := s.refreshReplyReadDeadline(old); !errors.Is(err, context.Canceled) || !s.turns.IsActive(next) {
		t.Fatalf("stale deadline renewal affected current turn: %v", err)
	}
}
