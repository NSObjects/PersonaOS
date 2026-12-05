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

func TestDevicePlaybackClockMaintainsBoundedLead(t *testing.T) {
	start := time.Unix(0, 0)
	end := start
	for range playbackBuffer {
		end = playbackEndAfterPacket(end, start)
	}
	for frame := 1; frame <= 30; frame++ {
		want := start.Add(time.Duration(frame) * playbackFrame)
		deadline := nextPlaybackDeadline(end)
		if !deadline.Equal(want) {
			t.Fatalf("frame %d deadline: got %v, want %v", frame, deadline, want)
		}
		// A small write delay consumes buffer instead of moving later deadlines.
		end = playbackEndAfterPacket(end, deadline.Add(3*time.Millisecond))
	}
}

func TestDevicePlaybackClockRecoversLeadAfterStarvation(t *testing.T) {
	start := time.Unix(0, 0)
	end := start.Add(playbackBuffer * playbackFrame)
	resume := end.Add(500 * time.Millisecond)
	for frame := 1; frame <= playbackBuffer; frame++ {
		if deadline := nextPlaybackDeadline(end); deadline.After(resume) {
			t.Fatalf("recovery frame %d blocked until %v, want immediate send at %v", frame, deadline, resume)
		}
		end = playbackEndAfterPacket(end, resume)
	}
	if got, want := end.Sub(resume), playbackBuffer*playbackFrame; got != want {
		t.Fatalf("restored audio lead = %s, want %s", got, want)
	}
	if got, want := nextPlaybackDeadline(end), resume.Add(playbackFrame); !got.Equal(want) {
		t.Fatalf("next deadline = %v, want %v", got, want)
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
