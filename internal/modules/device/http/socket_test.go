package devicehttp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/labstack/echo/v5"

	"github.com/NSObjects/PersonaOS/internal/modules/device/domain"
	"github.com/NSObjects/PersonaOS/internal/modules/device/protocol/xiaozhi"
	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

const (
	deviceSocketPath = "/api/device/ws"
	deviceIDHeader   = "Device-Id"
)

func TestDeviceSocketHandshake(t *testing.T) {
	token, hash, err := domain.NewCredential()
	if err != nil {
		t.Fatal(err)
	}
	device := domain.Instance{ID: 1, MAC: "aa:bb:cc:dd:ee:ff", DeviceTypeID: 42, Enabled: true, TokenHash: hash}
	handler := NewSocket(func(_ context.Context, mac, secret string) (domain.Instance, error) {
		if mac != device.MAC {
			return domain.Instance{}, apperr.NewUnauthorized()
		}
		if _, err := device.Authenticate(secret); err != nil {
			return domain.Instance{}, apperr.NewUnauthorized()
		}
		return device, nil
	}, func(_ context.Context, id int64) error {
		if id != device.DeviceTypeID {
			return apperr.NewBadRequest("invalid binding")
		}
		return nil
	})
	e := echo.New()
	RegisterSocket(e.Group("/api"), handler)
	server := httptest.NewServer(e)
	defer server.Close()
	address := "ws" + strings.TrimPrefix(server.URL, "http") + deviceSocketPath
	headers := make(http.Header)
	headers.Set(deviceIDHeader, device.MAC)
	headers.Set("Client-Id", "hardware-test")
	headers.Set("Protocol-Version", "1")
	dialer := websocket.Dialer{HandshakeTimeout: 2 * time.Second}
	assertRejectedUpgrade(t, &dialer, address, headers)
	headers.Set("Authorization", "Bearer "+token)
	headers.Set("Origin", server.URL)
	assertRejectedUpgrade(t, &dialer, address, headers)
	headers.Del("Origin")
	conn, resp, err := dialer.Dial(address, headers)
	if err != nil {
		if resp != nil {
			if closeErr := resp.Body.Close(); closeErr != nil {
				t.Logf("close rejected upgrade response: %v", closeErr)
			}
		}
		t.Fatal(err)
	}
	defer func() {
		if err := conn.Close(); err != nil {
			t.Logf("close device connection: %v", err)
		}
	}()
	verifyFirmwareHello(t, conn)
}

func assertRejectedUpgrade(t *testing.T, dialer *websocket.Dialer, address string, headers http.Header) {
	t.Helper()
	conn, resp, err := dialer.Dial(address, headers)
	if conn != nil {
		if closeErr := conn.Close(); closeErr != nil {
			t.Logf("close unexpected upgrade connection: %v", closeErr)
		}
	}
	if resp != nil && err != nil {
		if closeErr := resp.Body.Close(); closeErr != nil {
			t.Logf("close rejected upgrade response: %v", closeErr)
		}
	}
	if err == nil || resp == nil || resp.StatusCode == http.StatusSwitchingProtocols {
		t.Fatal("unauthenticated or browser upgrade accepted")
	}
}

func verifyFirmwareHello(t *testing.T, conn *websocket.Conn) {
	t.Helper()
	readFirmwareHello(t, conn)
	if _, _, err := conn.ReadMessage(); !websocket.IsCloseError(err, websocket.CloseTryAgainLater) {
		t.Fatalf("expected explicit unfinished-runtime close, got %v", err)
	}
}

func readFirmwareHello(t *testing.T, conn *websocket.Conn) string {
	t.Helper()
	return readFirmwareHelloWithSkills(t, conn, nil)
}

func readFirmwareHelloWithSkills(t *testing.T, conn *websocket.Conn, skills []string) string {
	t.Helper()
	if err := conn.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	hello := xiaozhi.Hello{
		Type:         "hello",
		Version:      xiaozhi.Version,
		Transport:    xiaozhi.Transport,
		Audio:        xiaozhi.AudioParams{Format: xiaozhi.Encoding, SampleRate: xiaozhi.InputRate, Channels: 1, FrameDuration: xiaozhi.FrameDuration},
		DeviceSkills: skills,
	}
	if err := conn.WriteJSON(hello); err != nil {
		t.Fatal(err)
	}
	var reply xiaozhi.Hello
	if err := conn.ReadJSON(&reply); err != nil {
		t.Fatal(err)
	}
	if reply.SessionID == "" || reply.Transport != xiaozhi.Transport || reply.Audio.SampleRate != xiaozhi.PlaybackRate || reply.Audio.FrameDuration != xiaozhi.PlaybackFrameDuration {
		t.Fatalf("invalid server hello: %+v", reply)
	}
	if !slices.Equal(reply.DeviceSkills, skills) {
		t.Fatalf("negotiated device skills = %v, want %v", reply.DeviceSkills, skills)
	}
	return reply.SessionID
}
