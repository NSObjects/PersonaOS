package devicehttp

import (
	"errors"
	"net"
	"os"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"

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

// Opt in to measure the real deadlines using the authenticated socket route.
func TestDeviceSessionIdleBeyondLegacyTimeout(t *testing.T) {
	if os.Getenv("PERSONAOS_TEST_DEVICE_IDLE") != "1" {
		t.Skip("set PERSONAOS_TEST_DEVICE_IDLE=1 to run the two-minute socket test")
	}
	conn := deviceTestConn(t, simulateRecognition, testReply)
	hello := readSessionTestHello(t, conn, &xiaozhi.HelloFeatures{DeviceSessionV2: true})
	if hello.Features == nil || !hello.Features.DeviceSessionV2 {
		t.Fatal("expected Device Session V2")
	}

	start := time.Now()
	tick := time.NewTicker(xiaozhi.SessionHeartbeatInterval)
	defer tick.Stop()
	end := time.NewTimer(deviceSocketIdleTimeout + time.Second)
	defer end.Stop()
	heartbeat := xiaozhi.SessionControl{Type: xiaozhi.SessionHeartbeat, SessionID: hello.SessionID}
	for {
		select {
		case <-t.Context().Done():
			t.Fatal(t.Context().Err())
		case <-tick.C:
			sendIdleHeartbeat(t, conn, &heartbeat)
		case <-end.C:
			sendIdleHeartbeat(t, conn, &heartbeat)
			t.Logf("idle for %s with %d ACKs on the original session", time.Since(start).Round(time.Millisecond), heartbeat.Seq)
			assertIdleSessionCanReply(t, conn, hello.SessionID)
			return
		}
	}
}

func TestDeviceSessionHeartbeatTimeoutAllowsReconnect(t *testing.T) {
	if os.Getenv("PERSONAOS_TEST_DEVICE_IDLE") != "1" {
		t.Skip("set PERSONAOS_TEST_DEVICE_IDLE=1 to measure the real heartbeat timeout")
	}
	dial, handler := newTestDeviceDialer(t, simulateRecognition, testReply)
	features := &xiaozhi.HelloFeatures{DeviceSessionV2: true}
	conn := dial()
	hello := readSessionTestHello(t, conn, features)
	require.NotNil(t, hello.Features)
	require.True(t, hello.Features.DeviceSessionV2)
	heartbeat := xiaozhi.SessionControl{Type: xiaozhi.SessionHeartbeat, SessionID: hello.SessionID}
	start := time.Now()
	sendIdleHeartbeat(t, conn, &heartbeat)
	require.NoError(t, conn.SetReadDeadline(start.Add(xiaozhi.SessionHeartbeatTimeout+10*time.Second)))
	_, _, err := conn.ReadMessage()
	elapsed := time.Since(start)
	var networkError net.Error
	if err == nil || (errors.As(err, &networkError) && networkError.Timeout()) || elapsed < xiaozhi.SessionHeartbeatTimeout {
		t.Fatalf("server heartbeat closure = %v after %s, want closure after %s", err, elapsed, xiaozhi.SessionHeartbeatTimeout)
	}
	t.Logf("server closed the idle connection %s after its last heartbeat", elapsed.Round(time.Millisecond))

	// TCP can close just before the handler's deferred release runs.
	require.Eventually(t, func() bool {
		handler.connections.mu.Lock()
		defer handler.connections.mu.Unlock()
		return handler.connections.active[captureTestDeviceID] == nil
	}, 2*time.Second, 10*time.Millisecond, "old device slot was not released")

	next := dial()
	nextHello := readSessionTestHello(t, next, features)
	require.NotEqual(t, hello.SessionID, nextHello.SessionID)
	require.NotNil(t, nextHello.Features)
	require.True(t, nextHello.Features.DeviceSessionV2)
	assertIdleSessionCanReply(t, next, nextHello.SessionID)
}

func sendIdleHeartbeat(t *testing.T, conn *websocket.Conn, heartbeat *xiaozhi.SessionControl) {
	t.Helper()
	if err := conn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	heartbeat.Seq++
	assertNegotiatedControl(t, conn, *heartbeat, xiaozhi.SessionAck)
}

func assertIdleSessionCanReply(t *testing.T, conn *websocket.Conn, id string) {
	t.Helper()
	start := xiaozhi.SessionControl{
		Type: xiaozhi.SessionConversation, State: xiaozhi.SessionStart, SessionID: id, RequestID: "after-idle",
	}
	assertNegotiatedControl(t, conn, start, xiaozhi.SessionStarted)
	sendTestUtterance(t, conn, id)
	assertReplyEvent(t, conn, id, sttMessage, "")
	assertReplyEvent(t, conn, id, ttsMessage, deviceStartState)
	for range 2 {
		assertTestPacket(t, conn)
	}
	assertReplyEvent(t, conn, id, ttsMessage, deviceStopState)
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
	assertNegotiatedVoiceReply(t, conn, id)
	end := xiaozhi.SessionControl{
		Type: xiaozhi.SessionConversation, State: xiaozhi.SessionEnd, SessionID: id,
		RequestID: "end", ConversationID: ack.ConversationID,
	}
	assertNegotiatedControl(t, conn, end, xiaozhi.SessionEnded)
	heartbeat.Seq++
	assertNegotiatedControl(t, conn, heartbeat, xiaozhi.SessionAck)
}

func assertNegotiatedVoiceReply(t *testing.T, conn *websocket.Conn, id string) {
	t.Helper()
	sendTestUtterance(t, conn, id)
	assertReplyEvent(t, conn, id, sttMessage, "")
	assertReplyEvent(t, conn, id, ttsMessage, deviceStartState)
	for range 2 {
		assertTestPacket(t, conn)
	}
	assertReplyEvent(t, conn, id, ttsMessage, deviceStopState)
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
