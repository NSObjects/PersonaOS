package xiaozhi

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
)

// MaxMCPBytes includes the firmware's 8000-byte RPC payload budget plus the
// enclosing WebSocket session/type fields. It does not replace MaxHelloBytes.
const MaxMCPBytes = 16 * 1024

const (
	mcpMessageType = "mcp"
	mcpJSONRPC     = "2.0"
	mcpLegacy      = "2024-11-05"
)

// ErrInvalidMCP identifies invalid or mismatched native MCP messages.
var ErrInvalidMCP = errors.New("invalid xiaozhi MCP message")

// ErrInvalidMCPPayload identifies an invalid RPC inside a bounded, matching
// session envelope. The transport may discard it without closing voice.
var ErrInvalidMCPPayload = fmt.Errorf("%w: invalid response payload", ErrInvalidMCP)

var mcpToolNamePattern = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,128}$`)

type mcpRequestPayload struct {
	Version string `json:"jsonrpc"`
	ID      uint32 `json:"id,omitempty"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

// MCPRequest is a native xiaozhi JSON-RPC request, not an Agent tool.
type MCPRequest struct {
	SessionID string            `json:"session_id"`
	Type      string            `json:"type"`
	Payload   mcpRequestPayload `json:"payload"`
}

func newMCPRequest(sessionID string, id uint32, method string, params any) MCPRequest {
	return MCPRequest{
		SessionID: sessionID, Type: mcpMessageType,
		Payload: mcpRequestPayload{Version: mcpJSONRPC, ID: id, Method: method, Params: params},
	}
}

// MCPInitialize starts the firmware's supported legacy MCP negotiation. No
// vision configuration, credentials or model-provided metadata is forwarded.
func MCPInitialize(sessionID string, id uint32) (MCPRequest, error) {
	if sessionID == "" || id == 0 {
		return MCPRequest{}, ErrInvalidMCP
	}
	params := struct {
		ProtocolVersion string            `json:"protocolVersion"`
		Capabilities    map[string]any    `json:"capabilities"`
		ClientInfo      map[string]string `json:"clientInfo"`
	}{mcpLegacy, map[string]any{}, map[string]string{"name": "PersonaOS", "version": "1"}}
	return newMCPRequest(sessionID, id, "initialize", params), nil
}

// MCPInitialized is the notification sent after successful negotiation.
func MCPInitialized(sessionID string) (MCPRequest, error) {
	if sessionID == "" {
		return MCPRequest{}, ErrInvalidMCP
	}
	return newMCPRequest(sessionID, 0, "notifications/initialized", nil), nil
}

// MCPListTools requests one public tool directory page. Cursor is opaque to
// the caller; repeated cursors and total page limits belong to discovery.
func MCPListTools(sessionID string, id uint32, cursor string) (MCPRequest, error) {
	if sessionID == "" || id == 0 || len(cursor) > 128 {
		return MCPRequest{}, ErrInvalidMCP
	}
	params := struct {
		Cursor        string `json:"cursor,omitempty"`
		WithUserTools bool   `json:"withUserTools"`
	}{Cursor: cursor}
	return newMCPRequest(sessionID, id, "tools/list", params), nil
}

// MCPCall encodes a call selected and authorized by the device adapter.
// A syntactically valid tool name is not authorization to execute it.
func MCPCall(sessionID string, id uint32, name string, args json.RawMessage) (MCPRequest, error) {
	if sessionID == "" || id == 0 || !mcpToolNamePattern.MatchString(name) ||
		len(args) > MaxHelloBytes || !mcpObject(args) {
		return MCPRequest{}, ErrInvalidMCP
	}
	params := struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}{name, bytes.Clone(args)}
	return newMCPRequest(sessionID, id, "tools/call", params), nil
}

func mcpObject(raw json.RawMessage) bool {
	raw = bytes.TrimSpace(raw)
	return len(raw) > 0 && raw[0] == '{' && json.Valid(raw)
}

// MCPError is the firmware's explicit JSON-RPC failure response.
type MCPError struct {
	Code    *int   `json:"code"`
	Message string `json:"message"`
}

// MCPResponse carries one validated response ID. The connection owner must
// match that ID to an outstanding request before acting on its result.
type MCPResponse struct {
	ID     uint32          `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *MCPError       `json:"error"`
}

// ParseMCPResponse rejects cross-session, unsolicited request-shaped and
// malformed envelopes. Correlation is owned by the connection-local call tracker.
func ParseMCPResponse(data []byte, sessionID string) (MCPResponse, error) {
	var envelope struct {
		SessionID string          `json:"session_id"`
		Type      string          `json:"type"`
		Payload   json.RawMessage `json:"payload"`
	}
	if sessionID == "" || len(data) == 0 || len(data) > MaxMCPBytes ||
		json.Unmarshal(data, &envelope) != nil || envelope.SessionID != sessionID ||
		envelope.Type != mcpMessageType {
		return MCPResponse{}, ErrInvalidMCP
	}
	var payload struct {
		MCPResponse
		Version string          `json:"jsonrpc"`
		Method  json.RawMessage `json:"method"`
	}
	if json.Unmarshal(envelope.Payload, &payload) != nil || payload.Version != mcpJSONRPC ||
		len(payload.Method) != 0 || payload.ID == 0 {
		return MCPResponse{}, ErrInvalidMCPPayload
	}
	reply := payload.MCPResponse
	if reply.Error != nil {
		if len(reply.Result) != 0 || reply.Error.Code == nil || reply.Error.Message == "" {
			return MCPResponse{}, ErrInvalidMCPPayload
		}
	} else if !mcpObject(reply.Result) {
		return MCPResponse{}, ErrInvalidMCPPayload
	}
	return reply, nil
}

// MCPTool describes a discovered tool and its firmware-provided input schema.
// The schema is passed through to the connection-local Agent tool after it has
// been validated by the MCP boundary.
type MCPTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"inputSchema"`
}

// MCPToolPage is a single tools/list result.
type MCPToolPage struct {
	Tools      []MCPTool `json:"tools"`
	NextCursor string    `json:"nextCursor"`
}

// ToolPage validates a successful directory response. The caller must bound
// pagination before exposing the complete directory to the device Agent.
func (r MCPResponse) ToolPage() (MCPToolPage, error) {
	var page MCPToolPage
	if r.Error != nil || json.Unmarshal(r.Result, &page) != nil || page.Tools == nil ||
		len(page.Tools) > 128 || len(page.NextCursor) > 128 {
		return MCPToolPage{}, ErrInvalidMCP
	}
	seen := make(map[string]bool, len(page.Tools))
	for _, entry := range page.Tools {
		if !mcpToolNamePattern.MatchString(entry.Name) || len(entry.Description) > MaxMCPBytes ||
			!mcpObject(entry.InputSchema) || seen[entry.Name] {
			return MCPToolPage{}, ErrInvalidMCP
		}
		seen[entry.Name] = true
	}
	return page, nil
}

// ToolResult returns the device's native result as a JSON string suitable for
// an Agent tool message. MCP errors are returned as data so the Agent can
// decide how to explain a device-side failure.
func (r MCPResponse) ToolResult() (string, error) {
	if r.Error != nil {
		data, err := json.Marshal(struct {
			Error *MCPError `json:"error"`
		}{Error: r.Error})
		return string(data), err
	}
	if !json.Valid(r.Result) {
		return "", ErrInvalidMCPPayload
	}
	return string(r.Result), nil
}

// CheckInitialize verifies the legacy protocol version and tools capability.
func (r MCPResponse) CheckInitialize() error {
	var result struct {
		ProtocolVersion string `json:"protocolVersion"`
		Capabilities    struct {
			Tools json.RawMessage `json:"tools"`
		} `json:"capabilities"`
	}
	if r.Error != nil || json.Unmarshal(r.Result, &result) != nil ||
		result.ProtocolVersion != mcpLegacy || !mcpObject(result.Capabilities.Tools) {
		return ErrInvalidMCP
	}
	return nil
}
