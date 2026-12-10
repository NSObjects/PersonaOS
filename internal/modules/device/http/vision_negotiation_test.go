package devicehttp

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/labstack/echo/v5"

	catalog "github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
	"github.com/NSObjects/PersonaOS/internal/modules/device/domain"
	"github.com/NSObjects/PersonaOS/internal/modules/device/protocol/xiaozhi"
	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

func TestVisionNegotiationFeatureGate(t *testing.T) {
	for _, tc := range []struct {
		name  string
		flags xiaozhi.HelloFeatures
		voice bool
		ready bool
		want  bool
	}{
		{name: "legacy", voice: true, ready: true},
		{name: "vision only", flags: xiaozhi.HelloFeatures{VisionJPEG: true}, voice: true, ready: true},
		{name: "voice only", flags: xiaozhi.HelloFeatures{DeviceSessionV2: true}, voice: true, ready: true},
		{name: "no runtime", flags: xiaozhi.HelloFeatures{DeviceSessionV2: true, VisionJPEG: true}, voice: true},
		{name: "both", flags: xiaozhi.HelloFeatures{DeviceSessionV2: true, VisionJPEG: true}, voice: true, ready: true, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			flags := xiaozhi.NegotiateSessionFeatures(&tc.flags, tc.voice, tc.ready)
			if (flags != nil && flags.VisionJPEG) != tc.want {
				t.Fatalf("negotiated flags=%+v want vision=%v", flags, tc.want)
			}
		})
	}
}

func TestVisionNegotiationRequiresTrustedURL(t *testing.T) {
	f := newUploadFixture(t)
	f.h.WithRecognition(simulateRecognition).WithReply(testReply)
	if !f.h.visionReady() {
		t.Fatal("configured secure runtime not ready")
	}
	f.h.visionURL = "ws://persona.example/api/device/ws"
	if f.h.visionReady() {
		t.Fatal("plain WS enabled camera negotiation")
	}
}

type visionWireFixture struct {
	h        *SocketHandler
	server   *httptest.Server
	conn     *websocket.Conn
	headers  http.Header
	snapshot atomic.Pointer[catalog.PublishedDeviceConfig]
}

func openVisionWireFixture(t *testing.T) *visionWireFixture {
	t.Helper()
	token, hash, err := domain.NewCredential()
	if err != nil {
		t.Fatal(err)
	}
	device := domain.Instance{ID: 1, MAC: uploadTestMAC, DeviceTypeID: 2, Enabled: true, TokenHash: hash}
	f := &visionWireFixture{headers: make(http.Header)}
	initial := visionPublishedFixture(2, 1, false)
	f.snapshot.Store(&initial)
	f.h = NewSocket(func(_ context.Context, mac, secret string) (domain.Instance, error) {
		if mac != device.MAC || secret != token {
			return domain.Instance{}, apperr.NewUnauthorized()
		}
		return device, nil
	}, func(context.Context, int64) error { return nil }).
		WithRecognition(simulateRecognition).WithReply(testReply).
		WithVisionConfig(func(context.Context, int64) (catalog.PublishedDeviceConfig, error) {
			return *f.snapshot.Load(), nil
		}, "wss://persona.example/api/device/ws")
	e := echo.New()
	RegisterSocket(e.Group("/api"), f.h)
	f.server = httptest.NewServer(e)
	t.Cleanup(f.server.Close)
	f.headers.Set(xiaozhi.DeviceIDHeader, device.MAC)
	f.headers.Set(xiaozhi.ClientIDHeader, "vision-wire-fixture")
	f.headers.Set("Protocol-Version", "1")
	f.headers.Set("Authorization", "Bearer "+token)
	conn, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(f.server.URL, "http")+deviceSocketPath, f.headers)
	if err != nil {
		if resp != nil {
			if closeErr := resp.Body.Close(); closeErr != nil {
				t.Log(closeErr)
			}
		}
		t.Fatal(err)
	}
	f.conn = conn
	t.Cleanup(func() { closeSocket(conn) })
	return f
}

func (f *visionWireFixture) apply(revision int64, enabled bool) {
	unlock := f.h.LockVisionAuthority()
	defer unlock()
	snapshot := visionPublishedFixture(2, revision, enabled)
	f.snapshot.Store(&snapshot)
	f.h.ApplyVisionConfig(snapshot)
}

func (f *visionWireFixture) expectConfig(t *testing.T, id string, revision uint64, enabled bool) {
	t.Helper()
	if err := f.conn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var msg xiaozhi.VisionConfigMessage
	if err := f.conn.ReadJSON(&msg); err != nil {
		t.Fatal(err)
	}
	if msg.Type != xiaozhi.SessionVision || msg.State != xiaozhi.VisionConfigState ||
		msg.SessionID != id || msg.Revision != revision || msg.Enabled != enabled ||
		msg.UploadURL != "https://persona.example/api/device/vision/frame" {
		t.Fatalf("unexpected config: %+v", msg)
	}
	status := xiaozhi.VisionStopped
	if enabled {
		status = xiaozhi.VisionRunning
	}
	ack := xiaozhi.SessionControl{
		Type: xiaozhi.SessionVision, State: xiaozhi.SessionAck,
		SessionID: id, Revision: revision, Status: status,
	}
	if err := f.conn.WriteJSON(ack); err != nil {
		t.Fatal(err)
	}
}

func TestVisionWireEnableDisableWithoutConversation(t *testing.T) {
	f := openVisionWireFixture(t)
	hello := readSessionTestHello(t, f.conn, &xiaozhi.HelloFeatures{DeviceSessionV2: true, VisionJPEG: true})
	if hello.Features == nil || !hello.Features.VisionJPEG {
		t.Fatal("vision support was not negotiated")
	}
	id := hello.SessionID
	f.expectConfig(t, id, 1, false)
	f.apply(2, true)
	f.expectConfig(t, id, 2, true)
	// Send an actual raw JPEG over HTTP while the voice session stays idle.
	r, err := http.NewRequestWithContext(t.Context(), http.MethodPost, f.server.URL+uploadTestPath, bytes.NewReader(registryJPEG(t)))
	if err != nil {
		t.Fatal(err)
	}
	r.Header = f.headers.Clone()
	r.Header.Set("Content-Type", "image/jpeg")
	r.Header.Set(visionSessionHeader, id)
	r.Header.Set(visionRevisionHeader, "2")
	r.Header.Set(visionSequenceHeader, "1")
	response, err := f.server.Client().Do(r)
	if err != nil {
		t.Fatal(err)
	}
	if err := response.Body.Close(); err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusNoContent {
		t.Fatalf("upload status=%d", response.StatusCode)
	}
	status, jpeg, err := f.h.ReadVision(t.Context(), 1, true)
	if err != nil || !status.Frame.Fresh || len(jpeg) == 0 {
		t.Fatalf("preview status=%+v error=%v", status, err)
	}
	f.apply(3, false)
	f.expectConfig(t, id, 3, false)
	status, jpeg, err = f.h.ReadVision(t.Context(), 1, true)
	if err != nil || status.Enabled || len(jpeg) != 0 {
		t.Fatalf("disabled preview status=%+v error=%v", status, err)
	}
	heartbeat := xiaozhi.SessionControl{Type: xiaozhi.SessionHeartbeat, SessionID: id, Seq: 1}
	assertNegotiatedControl(t, f.conn, heartbeat, xiaozhi.SessionAck)
}
