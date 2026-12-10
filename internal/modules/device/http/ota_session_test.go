package devicehttp

import (
	"context"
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
