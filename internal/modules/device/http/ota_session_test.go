package devicehttp

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/labstack/echo/v5"

	"github.com/NSObjects/PersonaOS/internal/modules/device/usecase"
	"github.com/NSObjects/PersonaOS/internal/platform/server/middlewares"
)

func TestOTADeviceSessionHint(t *testing.T) {
	for _, tc := range []struct {
		name  string
		ready bool
		want  int
	}{
		{name: "disabled"},
		{name: "enabled", ready: true, want: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &testOTAStore{}
			pairing := usecase.NewPairing(store, func(context.Context, int64) error { return nil }, testOTAType, "server-only-key")
			server := echo.New()
			server.HTTPErrorHandler = middlewares.ErrorHandlerWithRecorder(nil)
			handler := NewOTA(pairing, "wss://persona.example/api/device/ws", testOTACode, false).WithDeviceSessionV2(tc.ready)
			RegisterOTA(server.Group("/api"), handler)
			got := readOTAWebSocket(t, postOTA(server, testOTACode, testOTAMAC, testOTAClient))
			if got.DeviceSessionV2 != tc.want {
				t.Fatalf("OTA session hint = %d, want %d", got.DeviceSessionV2, tc.want)
			}
		})
	}
}

// OTA websocket fields are stored verbatim as NVS keys by existing firmware.
func TestOTAWebSocketKeysFitNVS(t *testing.T) {
	data, err := json.Marshal(otaWebSocket{DeviceSessionV2: 1})
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	for key := range fields {
		if len(key) > 15 {
			t.Fatalf("OTA key %q exceeds ESP32 NVS limit", key)
		}
	}
	if string(fields["session_v2"]) != "1" {
		t.Fatal("missing short integer session hint")
	}
}
