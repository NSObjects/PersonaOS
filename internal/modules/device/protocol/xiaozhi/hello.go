// Package xiaozhi implements the device wire contract independently of the Agent.
package xiaozhi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	catalog "github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
	"github.com/NSObjects/PersonaOS/internal/modules/device/domain"
)

// V1 wire parameters for the supported firmware.
const (
	Version       = 1
	Transport     = "websocket"
	Encoding      = "opus"
	InputRate     = 16000
	FrameDuration = 60
	MaxHelloBytes = 4096
)

const (
	// DeviceIDHeader carries the hardware MAC on OTA and WebSocket requests.
	DeviceIDHeader = "Device-Id"
	// ClientIDHeader carries the UUID saved by the firmware.
	ClientIDHeader = "Client-Id"
)

// ErrInvalidHello indicates malformed or incompatible audio negotiation.
var ErrInvalidHello = errors.New("invalid xiaozhi hello")

// ErrUnsupportedVersion indicates a protocol version other than V1.
var ErrUnsupportedVersion = errors.New("unsupported xiaozhi protocol version")

// Credentials are taken from the firmware's HTTP upgrade request, never a login cookie.
type Credentials struct {
	MAC      string
	Token    string
	ClientID string
}

// ParseCredentials validates the identity headers before WebSocket upgrade.
func ParseCredentials(h http.Header) (Credentials, error) {
	credentials, err := ParseDeviceCredentials(h)
	if err != nil {
		return Credentials{}, err
	}
	if h.Get("Protocol-Version") != "1" {
		return Credentials{}, ErrUnsupportedVersion
	}
	return credentials, nil
}

// ParseDeviceCredentials validates the shared hardware identity without
// requiring the WebSocket-specific protocol version header.
func ParseDeviceCredentials(h http.Header) (Credentials, error) {
	mac, err := domain.NormalizeMAC(h.Get(DeviceIDHeader))
	if err != nil {
		return Credentials{}, domain.ErrUnauthorized
	}
	parts := strings.Fields(h.Get("Authorization"))
	client := strings.TrimSpace(h.Get(ClientIDHeader))
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || len(parts[1]) != 43 || client == "" || len(client) > 128 {
		return Credentials{}, domain.ErrUnauthorized
	}
	return Credentials{MAC: mac, Token: parts[1], ClientID: client}, nil
}

// AudioParams describes the actual stream format, not a container.
type AudioParams struct {
	Format        string `json:"format"`
	SampleRate    int    `json:"sample_rate"`
	Channels      int    `json:"channels"`
	FrameDuration int    `json:"frame_duration"`
}

// HelloFeatures holds advertised native firmware capabilities.
type HelloFeatures struct {
	MCP             bool `json:"mcp"`
	DeviceSessionV2 bool `json:"device_session_v2,omitempty"`
	VisionJPEG      bool `json:"vision_jpeg,omitempty"`
}

// Hello is the shared initial message; unknown optional capabilities are tolerated.
type Hello struct {
	Type        string         `json:"type"`
	Version     int            `json:"version,omitempty"`
	Transport   string         `json:"transport"`
	SessionID   string         `json:"session_id,omitempty"`
	Audio       AudioParams    `json:"audio_params"`
	Features    *HelloFeatures `json:"features,omitempty"`
	Expressions []string       `json:"expressions,omitempty"`
}

// ParseHello validates the pinned firmware's v1, mono 16kHz, 60ms uplink.
func ParseHello(data []byte) (Hello, error) {
	var wire struct {
		Hello
		Expressions json.RawMessage `json:"expressions"`
	}
	if len(data) == 0 || len(data) > MaxHelloBytes || json.Unmarshal(data, &wire) != nil {
		return Hello{}, ErrInvalidHello
	}
	msg := wire.Hello
	if msg.Version != Version {
		return Hello{}, ErrUnsupportedVersion
	}
	if msg.Type != "hello" || msg.Transport != Transport || msg.SessionID != "" ||
		msg.Audio != (AudioParams{Format: Encoding, SampleRate: InputRate, Channels: 1, FrameDuration: FrameDuration}) {
		return Hello{}, ErrInvalidHello
	}
	// Invalid optional display metadata disables expressions, not voice.
	if json.Unmarshal(wire.Expressions, &msg.Expressions) != nil || !validExpressions(msg.Expressions) {
		msg.Expressions = nil
	}
	return msg, nil
}

func validExpressions(codes []string) bool {
	const maxExpressions = 32
	if len(codes) > maxExpressions {
		return false
	}
	seen := make(map[string]bool, len(codes))
	for _, code := range codes {
		if seen[code] || !catalog.ValidDeviceSkillReference(string(catalog.DeviceSkillExpression)+":"+code) {
			return false
		}
		seen[code] = true
	}
	return true
}

// ServerHello announces the actual output format, selected by the server.
func ServerHello(sessionID string, rate, duration int) (Hello, error) {
	if sessionID == "" || (rate != 16000 && rate != 24000 && rate != 48000) ||
		(duration != 20 && duration != 40 && duration != 60) {
		return Hello{}, ErrInvalidHello
	}
	return Hello{
		Type:      "hello",
		Version:   Version,
		Transport: Transport,
		SessionID: sessionID,
		Audio:     AudioParams{Format: Encoding, SampleRate: rate, Channels: 1, FrameDuration: duration},
	}, nil
}

// NegotiateSessionFeatures selects only implemented, mutually supported V2
// capabilities. Legacy clients receive no feature block. Vision depends on
// V2 and a ready server-side camera data plane, independent of policy.
func NegotiateSessionFeatures(client *HelloFeatures, ready, visionReady bool) *HelloFeatures {
	if !ready || client == nil || !client.DeviceSessionV2 {
		return nil
	}
	return &HelloFeatures{MCP: client.MCP, DeviceSessionV2: true, VisionJPEG: visionReady && client.VisionJPEG}
}
