package devicehttp

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/NSObjects/go-speech/audio"
	"github.com/NSObjects/go-speech/audio/codec/opus"
	"github.com/gorilla/websocket"

	agent "github.com/NSObjects/PersonaOS/internal/modules/agentdemo/usecase"
	"github.com/NSObjects/PersonaOS/internal/modules/device/protocol/xiaozhi"
)

func TestDeviceVoiceReplyAndNextListen(t *testing.T) {
	packet := []byte{0x98, 1, 2}
	conn := deviceTestConn(t, simulateRecognition, testReply(packet))
	sid := readFirmwareHello(t, conn)
	for range 2 {
		if err := conn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
			t.Fatal(err)
		}
		sendCaptureControl(t, conn, sid, deviceStartState, xiaozhi.ModeManual)
		if err := conn.WriteMessage(websocket.BinaryMessage, []byte{0x18, 1, 2}); err != nil {
			t.Fatal(err)
		}
		sendCaptureControl(t, conn, sid, deviceStopState, "")
		assertReplyEvent(t, conn, sid, sttMessage, "")
		assertReplyEvent(t, conn, sid, ttsMessage, deviceStartState)
		for range 2 {
			kind, data, err := conn.ReadMessage()
			if err != nil || kind != websocket.BinaryMessage || !bytes.Equal(data, packet) {
				t.Fatalf("raw playback frame = %x, %v", data, err)
			}
		}
		assertReplyEvent(t, conn, sid, ttsMessage, deviceStopState)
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
		return agent.ChatOutput{DeviceTypeID: in.DeviceTypeID, Reply: "测试回复"}, nil
	}
}
