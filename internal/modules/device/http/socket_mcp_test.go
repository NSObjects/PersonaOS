package devicehttp

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/NSObjects/PersonaOS/internal/modules/device/protocol/xiaozhi"
)

type mcpTestRequest struct {
	SessionID string `json:"session_id"`
	Type      string `json:"type"`
	Payload   struct {
		ID     uint32 `json:"id"`
		Method string `json:"method"`
		Params struct {
			Cursor    string          `json:"cursor"`
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		} `json:"params"`
	} `json:"payload"`
}

func readMCPTestRequest(t *testing.T, conn *websocket.Conn, sid, method string, id uint32) mcpTestRequest {
	t.Helper()
	var req mcpTestRequest
	if err := conn.ReadJSON(&req); err != nil {
		t.Fatal(err)
	}
	if req.SessionID != sid || req.Type != "mcp" || req.Payload.Method != method || req.Payload.ID != id {
		t.Fatalf("request=%+v want method=%s id=%d", req, method, id)
	}
	return req
}

func writeMCPTestResponse(t *testing.T, conn *websocket.Conn, sid, payload string) {
	t.Helper()
	err := conn.WriteJSON(struct {
		SessionID string          `json:"session_id"`
		Type      string          `json:"type"`
		Payload   json.RawMessage `json:"payload"`
	}{sid, "mcp", json.RawMessage(payload)})
	if err != nil {
		t.Fatal(err)
	}
}

func TestDeviceNativeMCPDiscoveryAndVoice(t *testing.T) {
	conn := captureTestConn(t, simulateRecognition)
	sid := readFirmwareHelloWithMCP(t, conn)
	initializeMCPTestDevice(t, conn, sid)
	writeMCPTestResponse(t, conn, sid, `{"jsonrpc":"2.0","id":2,"result":{"tools":[{"name":"self.otto.action","description":"`+strings.Repeat("x", 5000)+`","inputSchema":{"type":"object"}}],"nextCursor":"next"}}`)
	next := readMCPTestRequest(t, conn, sid, "tools/list", 3)
	if next.Payload.Params.Cursor != "next" {
		t.Fatalf("cursor=%q", next.Payload.Params.Cursor)
	}
	// The last directory response has not arrived: voice must still work.
	sendCaptureControl(t, conn, sid, deviceStartState, xiaozhi.ModeManual)
	if err := conn.WriteMessage(websocket.BinaryMessage, []byte{0x18, 1, 2}); err != nil {
		t.Fatal(err)
	}
	sendCaptureControl(t, conn, sid, deviceStopState, "")
	var reply deviceEvent
	if err := conn.ReadJSON(&reply); err != nil || reply.Type != sttMessage || reply.Text != simulatedTranscript {
		t.Fatalf("voice reply=%+v err=%v", reply, err)
	}
	assertReplyEvent(t, conn, sid, ttsMessage, deviceStopState)
	writeMCPTestResponse(t, conn, sid, `{"jsonrpc":"2.0","id":3,"result":{"tools":[]}}`)
}

func readFirmwareHelloWithMCP(t *testing.T, conn *websocket.Conn) string {
	t.Helper()
	if err := conn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	hello := xiaozhi.Hello{
		Type:      testHelloType,
		Version:   xiaozhi.Version,
		Transport: xiaozhi.Transport,
		Audio:     xiaozhi.AudioParams{Format: xiaozhi.Encoding, SampleRate: xiaozhi.InputRate, Channels: 1, FrameDuration: xiaozhi.FrameDuration},
		Features:  &xiaozhi.HelloFeatures{MCP: true},
	}
	if err := conn.WriteJSON(hello); err != nil {
		t.Fatal(err)
	}
	var reply xiaozhi.Hello
	if err := conn.ReadJSON(&reply); err != nil || reply.SessionID == "" {
		t.Fatalf("hello=%+v err=%v", reply, err)
	}
	return reply.SessionID
}

func initializeMCPTestDevice(t *testing.T, conn *websocket.Conn, sid string) {
	t.Helper()
	readMCPTestRequest(t, conn, sid, "initialize", 1)
	writeMCPTestResponse(t, conn, sid, `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2024-11-05","capabilities":{"tools":{}}}}`)
	readMCPTestRequest(t, conn, sid, "notifications/initialized", 0)
	readMCPTestRequest(t, conn, sid, "tools/list", 2)
}

func TestMalformedMCPPayloadDoesNotDisconnectVoice(t *testing.T) {
	conn := captureTestConn(t, simulateRecognition)
	sid := readFirmwareHelloWithMCP(t, conn)
	readMCPTestRequest(t, conn, sid, "initialize", 1)
	// A malformed response cannot advance negotiation.
	writeMCPTestResponse(t, conn, sid, `{"jsonrpc":"2.0","id":1,"result":null}`)
	sendTestUtterance(t, conn, sid)
	assertReplyEvent(t, conn, sid, sttMessage, "")
	assertReplyEvent(t, conn, sid, ttsMessage, deviceStopState)
	// The valid matching response still completes the outstanding request.
	writeMCPTestResponse(t, conn, sid, `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2024-11-05","capabilities":{"tools":{}}}}`)
	readMCPTestRequest(t, conn, sid, "notifications/initialized", 0)
	readMCPTestRequest(t, conn, sid, "tools/list", 2)
	writeMCPTestResponse(t, conn, sid, `{"jsonrpc":"2.0","id":2,"result":{"tools":[]}}`)
	sendTestUtterance(t, conn, sid)
	assertReplyEvent(t, conn, sid, sttMessage, "")
	assertReplyEvent(t, conn, sid, ttsMessage, deviceStopState)
}

func TestCrossSessionMCPResponseStillClosesConnection(t *testing.T) {
	conn := captureTestConn(t, simulateRecognition)
	sid := readFirmwareHelloWithMCP(t, conn)
	readMCPTestRequest(t, conn, sid, "initialize", 1)
	writeMCPTestResponse(t, conn, sid+"-other", `{"jsonrpc":"2.0","id":1,"result":{}}`)
	if _, _, err := conn.ReadMessage(); !websocket.IsCloseError(err, websocket.ClosePolicyViolation) {
		t.Fatalf("cross-session response: got %v, want policy violation", err)
	}
}
