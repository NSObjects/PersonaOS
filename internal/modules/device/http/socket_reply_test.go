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
	packet := []byte{0x98, 1, 2}
	inputs := make(chan agent.ChatInput, 2)
	reply := testReply(packet)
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
			assertTestPacket(t, conn, packet)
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

func testReply(packet []byte) deviceReply {
	return func(ctx context.Context, in agent.ChatInput, emit func(audio.Chunk) error) (agent.ChatOutput, error) {
		if err := ctx.Err(); err != nil {
			return agent.ChatOutput{}, err
		}
		mux, err := opus.NewOggMuxer(opus.OggConfig{Channels: 1, InputSampleRate: 48000})
		if err != nil {
			return agent.ChatOutput{}, err
		}
		format := audio.Format{Encoding: audio.EncodingOpus, SampleRate: 48000, Channels: 1}
		send := func(data []byte, err error) error {
			if err != nil {
				return err
			}
			return emit(audio.Chunk{Data: data, Format: format})
		}
		if err := send(mux.Headers()); err != nil {
			return agent.ChatOutput{}, err
		}
		for range 2 {
			if err := send(mux.WritePacket(packet)); err != nil {
				return agent.ChatOutput{}, err
			}
		}
		if err := send(mux.Close()); err != nil {
			return agent.ChatOutput{}, err
		}
		return agent.ChatOutput{DeviceTypeID: in.DeviceTypeID, Reply: simulatedReply}, nil
	}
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
	packet := []byte{0x98, 1, 2}
	reply := testReply(packet)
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
			if chunks == 3 {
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
	assertTestPacket(t, conn, packet)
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
	assertTestPacket(t, conn, packet)
	assertTestPacket(t, conn, packet)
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

func assertTestPacket(t *testing.T, conn *websocket.Conn, packet []byte) {
	t.Helper()
	kind, data, err := conn.ReadMessage()
	if err != nil || kind != websocket.BinaryMessage || !bytes.Equal(data, packet) {
		t.Fatalf("raw playback frame = %x, %v", data, err)
	}
}
