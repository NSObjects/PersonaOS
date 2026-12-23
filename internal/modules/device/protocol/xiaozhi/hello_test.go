package xiaozhi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/NSObjects/PersonaOS/internal/modules/device/domain"
)

const firmwareHello = `{"type":"hello","version":1,"transport":"websocket","features":{"mcp":true,"aec":false},"audio_params":{"format":"opus","sample_rate":16000,"channels":1,"frame_duration":60}}`

func TestFirmwareHello(t *testing.T) {
	msg, err := ParseHello([]byte(firmwareHello))
	if err != nil || msg.Audio.FrameDuration != 60 || msg.Features == nil || !msg.Features.MCP {
		t.Fatalf("hello = %+v, %v", msg, err)
	}
	for _, input := range []string{
		strings.Replace(firmwareHello, `"version":1`, `"version":2`, 1),
		strings.Replace(firmwareHello, `"sample_rate":16000`, `"sample_rate":24000`, 1),
		strings.Replace(firmwareHello, `"format":"opus"`, `"format":"ogg"`, 1),
		strings.Replace(firmwareHello, `"frame_duration":60`, `"frame_duration":20`, 1),
		firmwareHello + "{}",
	} {
		if _, err := ParseHello([]byte(input)); err == nil {
			t.Fatalf("accepted invalid hello: %s", input)
		}
	}
	reply, err := ServerHello("server-session", 24000, 60)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(reply)
	if err != nil || !strings.Contains(string(data), `"session_id":"server-session"`) || !strings.Contains(string(data), `"sample_rate":24000`) {
		t.Fatalf("server hello = %s, %v", data, err)
	}
}

func TestFirmwareCredentials(t *testing.T) {
	h := make(http.Header)
	h.Set("Device-Id", "AA:BB:CC:DD:EE:FF")
	h.Set("Client-Id", "firmware-uuid")
	h.Set("Protocol-Version", "1")
	token, _, err := domain.NewCredential()
	if err != nil {
		t.Fatal(err)
	}
	h.Set("Authorization", "Bearer "+token)
	got, err := ParseCredentials(h)
	if err != nil || got.MAC != "aa:bb:cc:dd:ee:ff" || got.Token != token {
		t.Fatal("valid firmware identity rejected")
	}
	h.Set("Protocol-Version", "3")
	if _, err := ParseCredentials(h); !errors.Is(err, ErrUnsupportedVersion) {
		t.Fatalf("unsupported version = %v", err)
	}
	h.Set("Protocol-Version", "1")
	h.Del("Authorization")
	if _, err := ParseCredentials(h); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("missing token = %v", err)
	}
}
