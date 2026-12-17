package devicehttp

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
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
		t.Fatal("public WS enabled camera negotiation")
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
	return openVisionWireFixtureWithReply(t, testReply)
}

func openVisionWireFixtureWithReply(t *testing.T, reply deviceReply) *visionWireFixture {
	t.Helper()
	return dialVisionFixture(t, reply, "wss")
}

func dialVisionFixture(t *testing.T, reply deviceReply, scheme string) *visionWireFixture {
	t.Helper()
	token, hash, err := domain.NewCredential()
	if err != nil {
		t.Fatal(err)
	}
	device := domain.Instance{ID: 1, MAC: uploadTestMAC, DeviceTypeID: 2, Enabled: true, TokenHash: hash}
	e := echo.New()
	f := &visionWireFixture{headers: make(http.Header), server: httptest.NewUnstartedServer(e)}
	socketURL := scheme + "://" + f.server.Listener.Addr().String() + deviceSocketPath
	initial := visionPublishedFixture(2, 1, false)
	f.snapshot.Store(&initial)
	f.h = NewSocket(func(_ context.Context, mac, secret string) (domain.Instance, error) {
		if mac != device.MAC || secret != token {
			return domain.Instance{}, apperr.NewUnauthorized()
		}
		return device, nil
	}, func(context.Context, int64) error { return nil }).
		WithRecognition(simulateRecognition).WithReply(reply).
		WithVisionConfig(func(context.Context, int64) (catalog.PublishedDeviceConfig, error) {
			return *f.snapshot.Load(), nil
		}, socketURL)
	RegisterSocket(e.Group("/api"), f.h)
	dialer := websocket.Dialer{HandshakeTimeout: 3 * time.Second}
	if scheme == "ws" {
		f.server.Start()
	} else {
		f.server.StartTLS()
		dialer.TLSClientConfig = f.tlsConfig()
	}
	t.Cleanup(f.server.Close)
	f.headers.Set(xiaozhi.DeviceIDHeader, device.MAC)
	f.headers.Set(xiaozhi.ClientIDHeader, "vision-wire-fixture")
	f.headers.Set("Protocol-Version", "1")
	f.headers.Set("Authorization", "Bearer "+token)
	conn, resp, err := dialer.DialContext(t.Context(), socketURL, f.headers)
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
		msg.UploadURL != f.server.URL+uploadTestPath {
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
	f := dialVisionFixture(t, testReply, "ws")
	hello := readSessionTestHello(t, f.conn, &xiaozhi.HelloFeatures{DeviceSessionV2: true, VisionJPEG: true})
	if hello.Features == nil || !hello.Features.VisionJPEG {
		t.Fatal("vision support was not negotiated")
	}
	id := hello.SessionID
	f.expectConfig(t, id, 1, false)
	f.apply(2, true)
	f.expectConfig(t, id, 2, true)
	// Send an actual raw JPEG over HTTP while the voice session stays idle.
	f.uploadJPEG(t, id, "1", registryJPEG(t))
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

func (f *visionWireFixture) uploadJPEG(t *testing.T, id, sequence string, jpeg []byte) {
	t.Helper()
	r, err := http.NewRequestWithContext(t.Context(), http.MethodPost, f.server.URL+uploadTestPath, bytes.NewReader(jpeg))
	if err != nil {
		t.Fatal(err)
	}
	r.Header = f.headers.Clone()
	r.Header.Set("Content-Type", "image/jpeg")
	r.Header.Set(visionSessionHeader, id)
	r.Header.Set(visionRevisionHeader, "2")
	r.Header.Set(visionSequenceHeader, sequence)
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
}

func TestVisionWireRemainsActiveAcrossConversations(t *testing.T) {
	f := openVisionWireFixture(t)
	hello := readSessionTestHello(t, f.conn, &xiaozhi.HelloFeatures{DeviceSessionV2: true, VisionJPEG: true})
	id := hello.SessionID
	f.expectConfig(t, id, 1, false)
	f.apply(2, true)
	f.expectConfig(t, id, 2, true)

	frame := registryJPEG(t)
	f.uploadJPEG(t, id, "1", frame)
	var previousConversation string
	for round := range 2 {
		start := xiaozhi.SessionControl{
			Type: xiaozhi.SessionConversation, State: xiaozhi.SessionStart, SessionID: id,
			RequestID: fmt.Sprintf("start-%d", round),
		}
		ack := assertNegotiatedControl(t, f.conn, start, xiaozhi.SessionStarted)
		if ack.ConversationID == "" || ack.ConversationID == id || ack.ConversationID == previousConversation {
			t.Fatalf("round %d got conversation %q, want new voice scope", round, ack.ConversationID)
		}
		previousConversation = ack.ConversationID
		assertNegotiatedVoiceReply(t, f.conn, id)
		end := xiaozhi.SessionControl{
			Type: xiaozhi.SessionConversation, State: xiaozhi.SessionEnd, SessionID: id,
			RequestID: fmt.Sprintf("end-%d", round), ConversationID: ack.ConversationID,
		}
		assertNegotiatedControl(t, f.conn, end, xiaozhi.SessionEnded)

		status, jpeg, err := f.h.ReadVision(t.Context(), 1, true)
		if err != nil || !status.Frame.Fresh || !bytes.Equal(jpeg, frame) {
			t.Fatalf("round %d after end got status=%+v bytes=%d err=%v, want prior JPEG", round, status, len(jpeg), err)
		}
	}
	f.uploadJPEG(t, id, "2", frame)
	status, _, err := f.h.ReadVision(t.Context(), 1, false)
	if err != nil || status.Frame.Accepted != 2 {
		t.Fatalf("got accepted=%d err=%v, want two frames in the same device session", status.Frame.Accepted, err)
	}
}

// Trust only this loopback server. Exercise the actual upload origin and port.
func (f *visionWireFixture) tlsConfig() *tls.Config {
	roots := x509.NewCertPool()
	roots.AddCert(f.server.Certificate())
	return &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
}

func expectUploadStatus(t *testing.T, r *bufio.Reader, want int) {
	t.Helper()
	resp, err := http.ReadResponse(r, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := resp.Body.Close(); err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != want {
		t.Fatalf("got upload status %d, want %d", resp.StatusCode, want)
	}
}

func TestVisionUploadDoesNotBlockVoiceOrRevocation(t *testing.T) {
	f := openVisionWireFixture(t)
	hello := readSessionTestHello(t, f.conn, &xiaozhi.HelloFeatures{DeviceSessionV2: true, VisionJPEG: true})
	id := hello.SessionID
	f.expectConfig(t, id, 1, false)
	f.apply(2, true)
	f.expectConfig(t, id, 2, true)

	// The provisional response proves that the upload slot is held and the
	// handler is awaiting JPEG bytes. Leave that connection idle during voice.
	dialer := tls.Dialer{Config: f.tlsConfig()}
	addr := strings.TrimPrefix(f.server.URL, "https://")
	conn, err := dialer.DialContext(t.Context(), "tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := conn.Close(); err != nil {
			t.Error(err)
		}
	}()
	if err := conn.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	jpeg := registryJPEG(t)
	headers := f.headers.Clone()
	headers.Set(visionSessionHeader, id)
	headers.Set(visionRevisionHeader, "2")
	headers.Set(visionSequenceHeader, "1")
	headers.Set("Expect", "100-continue")
	headers.Set("Content-Type", "image/jpeg")
	if _, err := fmt.Fprintf(conn, "POST %s HTTP/1.1\r\nHost: %s\r\nContent-Length: %d\r\n", uploadTestPath, addr, len(jpeg)); err != nil {
		t.Fatal(err)
	}
	if err := headers.Write(conn); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write([]byte("\r\n")); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(conn)
	expectUploadStatus(t, reader, http.StatusContinue)
	assertNegotiatedSession(t, f.conn, id)
	f.apply(3, false)
	f.expectConfig(t, id, 3, false)
	if _, err := conn.Write(jpeg); err != nil {
		t.Fatal(err)
	}
	expectUploadStatus(t, reader, http.StatusConflict)
	status, data, err := f.h.ReadVision(t.Context(), 1, true)
	if err != nil || status.Enabled || len(data) != 0 {
		t.Fatalf("got enabled=%v bytes=%d err=%v, want no frame after disable", status.Enabled, len(data), err)
	}
}
