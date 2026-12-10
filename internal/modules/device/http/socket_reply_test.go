package devicehttp

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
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
	const frames = playbackQueue + playbackBuffer + 2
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

func TestDeviceASRStartsBeforeCanceledReplyCleanup(t *testing.T) {
	var captures, replies atomic.Int32
	secondRecognized := make(chan struct{})
	oldCanceled := make(chan struct{})
	release := make(chan struct{})
	releaseOld := sync.OnceFunc(func() { close(release) })
	inputs := make(chan agent.ChatInput, 2)
	conn := deviceTestConn(t, func(ctx context.Context, source agent.OpusPageSource, signals agent.RecognitionSignals) (agent.SpeechRecognition, error) {
		result, err := simulateRecognition(ctx, source, signals)
		if captures.Add(1) == 2 && err == nil {
			close(secondRecognized)
		}
		return result, err
	}, func(ctx context.Context, in agent.ChatInput, emit func(audio.Chunk) error) (agent.ChatOutput, error) {
		inputs <- in
		if replies.Add(1) == 1 {
			if err := agent.NotifySpeechStart(ctx); err != nil {
				return agent.ChatOutput{}, err
			}
			<-ctx.Done()
			close(oldCanceled)
			<-release
			return agent.ChatOutput{Reply: "canceled reply"}, nil
		}
		return testReply(ctx, in, emit)
	})
	t.Cleanup(releaseOld)
	sid := readFirmwareHello(t, conn)
	sendTestUtterance(t, conn, sid)
	assertReplyEvent(t, conn, sid, sttMessage, "")
	assertReplyEvent(t, conn, sid, ttsMessage, deviceStartState)
	assertDeviceHistory(t, (<-inputs).History, 0)
	if err := conn.WriteJSON(map[string]string{"session_id": sid, "type": "abort"}); err != nil {
		t.Fatal(err)
	}
	assertReplyEvent(t, conn, sid, ttsMessage, deviceStopState)
	select {
	case <-oldCanceled:
	case <-time.After(time.Second):
		t.Fatal("old reply did not observe cancellation")
	}
	sendTestUtterance(t, conn, sid)
	select {
	case <-secondRecognized:
	case <-time.After(time.Second):
		t.Fatal("new ASR waited for old Agent cleanup")
	}
	select {
	case <-inputs:
		t.Fatal("new reply entered Agent before old turn cleanup")
	default:
	}
	releaseOld()
	assertReplyEvent(t, conn, sid, sttMessage, "")
	assertReplyEvent(t, conn, sid, ttsMessage, deviceStartState)
	assertTestPacket(t, conn)
	assertTestPacket(t, conn)
	assertReplyEvent(t, conn, sid, ttsMessage, deviceStopState)
	assertDeviceHistory(t, (<-inputs).History, 0)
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

func TestDevicePlaybackLeadFitsFirmwareBuffer(t *testing.T) {
	if playbackBuffer < 1 || playbackBuffer > 20 {
		t.Fatalf("estimated buffer %d frames exceeds supported bounds", playbackBuffer)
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

func TestDevicePlaybackClockMaintainsBoundedLead(t *testing.T) {
	start := time.Unix(0, 0)
	var end time.Time
	for range playbackBuffer {
		end = playbackEndAfterPacket(end, start)
	}
	for frame := 1; frame <= 30; frame++ {
		want := start.Add(time.Duration(frame) * playbackFrame)
		deadline := nextPlaybackDeadline(end)
		if !deadline.Equal(want) {
			t.Fatalf("frame %d deadline: got %v, want %v", frame, deadline, want)
		}
		sentAt := deadline.Add(3 * time.Millisecond)
		end = playbackEndAfterPacket(end, sentAt)
		if end.Sub(sentAt) > playbackBuffer*playbackFrame {
			t.Fatalf("estimated lead exceeds buffer: %s", end.Sub(sentAt))
		}
	}
}

func TestDevicePlaybackClockRecoversBoundedLeadAfterStarvation(t *testing.T) {
	start := time.Unix(0, 0)
	end := start.Add(playbackBuffer * playbackFrame)
	resume := end.Add(500 * time.Millisecond)
	for frame := 1; frame <= playbackBuffer; frame++ {
		if deadline := nextPlaybackDeadline(end); deadline.After(resume) {
			t.Fatalf("recovery frame %d must be eligible immediately: %v", frame, deadline)
		}
		end = playbackEndAfterPacket(end, resume)
	}
	if got, want := end.Sub(resume), playbackBuffer*playbackFrame; got != want {
		t.Fatalf("restored lead = %s, want %s", got, want)
	}
	if got, want := nextPlaybackDeadline(end), resume.Add(playbackFrame); !got.Equal(want) {
		t.Fatalf("next send = %v, want %v", got, want)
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
