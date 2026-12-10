package devicehttp

import (
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/NSObjects/PersonaOS/internal/modules/device/protocol/xiaozhi"
)

func TestDeviceSessionHelloNegotiation(t *testing.T) {
	for _, tc := range []struct {
		name  string
		flags *xiaozhi.HelloFeatures
		ready bool
		want  bool
	}{
		{name: "legacy", ready: true},
		{name: "vision only", flags: &xiaozhi.HelloFeatures{VisionJPEG: true}, ready: true},
		{name: "not ready", flags: &xiaozhi.HelloFeatures{DeviceSessionV2: true}},
		{name: "V2", flags: &xiaozhi.HelloFeatures{DeviceSessionV2: true}, ready: true, want: true},
		{name: "V2 with vision", flags: &xiaozhi.HelloFeatures{DeviceSessionV2: true, VisionJPEG: true}, ready: true, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var reply deviceReply
			if tc.ready {
				reply = testReply
			}
			conn := deviceTestConn(t, simulateRecognition, reply)
			hello := readSessionTestHello(t, conn, tc.flags)
			got := hello.Features != nil && hello.Features.DeviceSessionV2
			if got != tc.want || (hello.Features != nil && hello.Features.VisionJPEG) {
				t.Fatalf("negotiated features = %+v, V2 want %v, vision must remain disabled", hello.Features, tc.want)
			}
			if tc.want {
				assertNegotiatedSession(t, conn, hello.SessionID)
			} else {
				sendTestUtterance(t, conn, hello.SessionID)
				assertReplyEvent(t, conn, hello.SessionID, sttMessage, "")
			}
		})
	}
}

func readSessionTestHello(t *testing.T, conn *websocket.Conn, features *xiaozhi.HelloFeatures) xiaozhi.Hello {
	t.Helper()
	if err := conn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	hello := xiaozhi.Hello{
		Type: testHelloType, Version: xiaozhi.Version, Transport: xiaozhi.Transport,
		Audio: xiaozhi.AudioParams{
			Format: xiaozhi.Encoding, SampleRate: xiaozhi.InputRate, Channels: 1, FrameDuration: xiaozhi.FrameDuration,
		},
		Features: features,
	}
	if err := conn.WriteJSON(hello); err != nil {
		t.Fatal(err)
	}
	var result xiaozhi.Hello
	if err := conn.ReadJSON(&result); err != nil {
		t.Fatal(err)
	}
	if result.SessionID == "" || result.Version != xiaozhi.Version {
		t.Fatalf("invalid hello: %+v", result)
	}
	return result
}

func assertNegotiatedSession(t *testing.T, conn *websocket.Conn, id string) {
	t.Helper()
	sendTestUtterance(t, conn, id) // No conversation yet: must not start ASR.
	heartbeat := xiaozhi.SessionControl{Type: xiaozhi.SessionHeartbeat, SessionID: id, Seq: 1}
	assertNegotiatedControl(t, conn, heartbeat, xiaozhi.SessionAck)
	start := xiaozhi.SessionControl{
		Type: xiaozhi.SessionConversation, State: xiaozhi.SessionStart, SessionID: id, RequestID: "start",
	}
	ack := assertNegotiatedControl(t, conn, start, xiaozhi.SessionStarted)
	if ack.ConversationID == "" || ack.ConversationID == id {
		t.Fatal("conversation not independent of the device session")
	}
	sendTestUtterance(t, conn, id)
	assertReplyEvent(t, conn, id, sttMessage, "")
	assertReplyEvent(t, conn, id, ttsMessage, deviceStartState)
	for range 2 {
		assertTestPacket(t, conn)
	}
	assertReplyEvent(t, conn, id, ttsMessage, deviceStopState)
	end := xiaozhi.SessionControl{
		Type: xiaozhi.SessionConversation, State: xiaozhi.SessionEnd, SessionID: id,
		RequestID: "end", ConversationID: ack.ConversationID,
	}
	assertNegotiatedControl(t, conn, end, xiaozhi.SessionEnded)
	heartbeat.Seq++
	assertNegotiatedControl(t, conn, heartbeat, xiaozhi.SessionAck)
}

func assertNegotiatedControl(t *testing.T, conn *websocket.Conn, msg xiaozhi.SessionControl, want string) xiaozhi.SessionControl {
	t.Helper()
	if err := conn.WriteJSON(msg); err != nil {
		t.Fatal(err)
	}
	var ack xiaozhi.SessionControl
	if err := conn.ReadJSON(&ack); err != nil {
		t.Fatal(err)
	}
	if ack.Type != msg.Type || ack.State != want || ack.SessionID != msg.SessionID ||
		ack.RequestID != msg.RequestID || ack.Seq != msg.Seq ||
		(msg.ConversationID != "" && ack.ConversationID != msg.ConversationID) {
		t.Fatalf("unexpected ACK %+v, request %+v", ack, msg)
	}
	return ack
}
