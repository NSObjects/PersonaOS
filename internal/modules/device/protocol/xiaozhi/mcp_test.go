package xiaozhi

import (
	"encoding/json"
	"strings"
	"testing"
)

const (
	mcpTestSession    = "mcp-session"
	mcpTestActionTool = "self.otto.action"
)

func TestNativeMCPRequests(t *testing.T) {
	init, err := MCPInitialize(mcpTestSession, 1)
	assertMCPRequest(t, init, err, `{"session_id":"mcp-session","type":"mcp","payload":{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"PersonaOS","version":"1"}}}}`)
	notice, err := MCPInitialized(mcpTestSession)
	assertMCPRequest(t, notice, err, `{"session_id":"mcp-session","type":"mcp","payload":{"jsonrpc":"2.0","method":"notifications/initialized"}}`)
	list, err := MCPListTools(mcpTestSession, 2, "")
	assertMCPRequest(t, list, err, `{"session_id":"mcp-session","type":"mcp","payload":{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{"withUserTools":false}}}`)
	next, err := MCPListTools(mcpTestSession, 3, mcpTestActionTool)
	assertMCPRequest(t, next, err, `{"session_id":"mcp-session","type":"mcp","payload":{"jsonrpc":"2.0","id":3,"method":"tools/list","params":{"cursor":"self.otto.action","withUserTools":false}}}`)
	args := json.RawMessage(`{"action":"walk","direction":1,"steps":1}`)
	call, err := MCPCall(mcpTestSession, 4, mcpTestActionTool, args)
	args[0] = '[' // The transport owns a copy of the validated arguments.
	assertMCPRequest(t, call, err, `{"session_id":"mcp-session","type":"mcp","payload":{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"self.otto.action","arguments":{"action":"walk","direction":1,"steps":1}}}}`)
}

func assertMCPRequest(t *testing.T, request MCPRequest, err error, want string) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(request)
	if err != nil || string(data) != want {
		t.Fatalf("request=%s want=%s err=%v", data, want, err)
	}
}

func TestNativeMCPRequestValidation(t *testing.T) {
	if _, err := MCPInitialize("", 1); err == nil {
		t.Fatal("empty session accepted")
	}
	if _, err := MCPInitialized(""); err == nil {
		t.Fatal("empty notification session accepted")
	}
	if _, err := MCPListTools(mcpTestSession, 0, ""); err == nil {
		t.Fatal("zero request ID accepted")
	}
	if _, err := MCPListTools(mcpTestSession, 1, strings.Repeat("x", 129)); err == nil {
		t.Fatal("oversized cursor accepted")
	}
	for _, args := range []string{`null`, `[]`, `{}{}`, `{"x":`, `{"x":"` + strings.Repeat("x", MaxHelloBytes) + `"}`} {
		if _, err := MCPCall(mcpTestSession, 1, mcpTestActionTool, json.RawMessage(args)); err == nil {
			t.Fatalf("invalid arguments accepted: %s", args)
		}
	}
	if _, err := MCPCall(mcpTestSession, 1, "invalid name", json.RawMessage(`{}`)); err == nil {
		t.Fatal("invalid tool name accepted")
	}
}

func mcpFixture(payload string) []byte {
	return []byte(`{"session_id":"mcp-session","type":"mcp","payload":` + payload + `}`)
}

func parseMCPFixture(t *testing.T, payload string) MCPResponse {
	t.Helper()
	reply, err := ParseMCPResponse(mcpFixture(payload), mcpTestSession)
	if err != nil {
		t.Fatal(err)
	}
	return reply
}

func TestNativeMCPDiscovery(t *testing.T) {
	init := parseMCPFixture(t, `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2024-11-05","capabilities":{"tools":{}},"serverInfo":{"name":"board","version":"1"}}}`)
	if init.ID != 1 || init.CheckInitialize() != nil {
		t.Fatalf("initialize=%+v", init)
	}
	// Firmware directory pages can exceed the existing hello read limit.
	payload := `{"jsonrpc":"2.0","id":2,"result":{"tools":[{"name":"self.otto.action","description":"` + strings.Repeat("x", 5000) +
		`","inputSchema":{"type":"object","properties":{"action":{"type":"string"}}}}],"nextCursor":"self.otto.stop"}}`
	reply := parseMCPFixture(t, payload)
	page, err := reply.ToolPage()
	if err != nil || len(page.Tools) != 1 || page.Tools[0].Name != mcpTestActionTool || page.NextCursor != "self.otto.stop" {
		t.Fatalf("page=%+v err=%v", page, err)
	}
	for _, result := range []string{
		`{}`,
		`{"tools":null}`,
		`{"tools":[{"name":"x","inputSchema":[]}]}`,
		`{"tools":[{"name":"x","inputSchema":{}},{"name":"x","inputSchema":{}}]}`,
	} {
		reply := MCPResponse{Result: json.RawMessage(result)}
		if _, err := reply.ToolPage(); err == nil {
			t.Fatalf("invalid directory accepted: %s", result)
		}
	}
}

func TestNativeMCPResponseValidation(t *testing.T) {
	valid := mcpFixture(`{"jsonrpc":"2.0","id":1,"result":{}}`)
	if _, err := ParseMCPResponse(valid, "other"); err == nil {
		t.Fatal("cross-session response accepted")
	}
	for _, payload := range []string{
		`{"jsonrpc":"2.0","id":0,"result":{}}`,
		`{"jsonrpc":"2.0","id":"1","result":{}}`,
		`{"jsonrpc":"1.0","id":1,"result":{}}`,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","result":{}}`,
		`{"jsonrpc":"2.0","id":1,"result":null}`,
		`{"jsonrpc":"2.0","id":1,"result":{},"error":{"code":-1,"message":"error"}}`,
		`{"jsonrpc":"2.0","id":1,"error":{"message":"error"}}`,
		`{"jsonrpc":"2.0","id":1,"result":{"x":"` + strings.Repeat("x", MaxMCPBytes) + `"}}`,
	} {
		if _, err := ParseMCPResponse(mcpFixture(payload), mcpTestSession); err == nil {
			t.Fatalf("invalid response accepted: %.100s", payload)
		}
	}
}

func TestNativeMCPActionAcceptance(t *testing.T) {
	for _, tc := range []struct {
		name    string
		payload string
		want    bool
		invalid bool
	}{
		{name: "queued", payload: `{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"true"}],"isError":false}}`, want: true},
		{name: "firmware_error_text", payload: `{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"错误：此动作需要手部舵机支持"}],"isError":false}}`},
		{name: "false_value", payload: `{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"false"}],"isError":false}}`},
		{name: "rpc_error", payload: `{"jsonrpc":"2.0","id":1,"error":{"code":-32602,"message":"Unknown tool"}}`},
		{name: "tool_error", payload: `{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"true"}],"isError":true}}`},
		{name: "invalid_result", payload: `{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"true"}]}}`, invalid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reply := parseMCPFixture(t, tc.payload)
			accepted, err := reply.ActionAccepted()
			if accepted != tc.want || (err != nil) != tc.invalid {
				t.Fatalf("accepted=%t want=%t err=%v", accepted, tc.want, err)
			}
		})
	}
}
