package devicehttp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/labstack/echo/v5"

	"github.com/NSObjects/PersonaOS/internal/modules/device/domain"
	"github.com/NSObjects/PersonaOS/internal/modules/device/protocol/xiaozhi"
	"github.com/NSObjects/PersonaOS/internal/modules/device/usecase"
	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
	"github.com/NSObjects/PersonaOS/internal/platform/server/middlewares"
)

const (
	testOTACode   = "fixture-pairing-code"
	testOTAMAC    = "02:12:34:56:78:90"
	testOTAClient = "11111111-2222-4333-8444-555555555555"
	testOTAType   = 17
)

func TestOTAAutomaticallyPairsFirmware(t *testing.T) {
	store := &testOTAStore{}
	server := testOTAServer(store, func(context.Context, int64) error { return nil })
	first := readOTAWebSocket(t, postOTA(server, testOTACode, testOTAMAC, testOTAClient))
	retry := readOTAWebSocket(t, postOTA(server, testOTACode, testOTAMAC, testOTAClient))
	if first != retry || first.URL != "wss://persona.example/api/device/ws" || first.Version != xiaozhi.Version {
		t.Fatalf("OTA retry matches initial configuration: got %t, URL %q, version %d", first == retry, first.URL, first.Version)
	}
	dev, err := usecase.New(store, nil).Authenticate(t.Context(), testOTAMAC, first.Token)
	if err != nil || dev.DeviceTypeID != testOTAType {
		t.Fatalf("bound device type: got %d with %v, want %d", dev.DeviceTypeID, err, testOTAType)
	}
}

func TestOTAProvidesUnixTimeInMilliseconds(t *testing.T) {
	server := testOTAServer(&testOTAStore{}, func(context.Context, int64) error { return nil })
	before := time.Now().UnixMilli()
	rec := postOTA(server, testOTACode, testOTAMAC, testOTAClient)
	after := time.Now().UnixMilli()
	var reply struct {
		ServerTime struct {
			Timestamp      int64 `json:"timestamp"`
			TimezoneOffset int   `json:"timezone_offset"`
		} `json:"server_time"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusOK || reply.ServerTime.Timestamp < before || reply.ServerTime.Timestamp > after || reply.ServerTime.TimezoneOffset != 0 {
		t.Fatalf("got HTTP %d and clock %+v, want HTTP 200 and UTC milliseconds in [%d, %d]", rec.Code, reply.ServerTime, before, after)
	}
}

func TestOTARejectsUnauthorizedPairing(t *testing.T) {
	tests := []struct {
		name, code, client string
		existing           func(*testOTAStore)
		status             int
	}{
		{name: "missing code", client: testOTAClient, status: http.StatusUnauthorized},
		{name: "wrong code", code: "wrong", client: testOTAClient, status: http.StatusUnauthorized},
		{name: "invalid UUID", code: testOTACode, client: "not-a-uuid", status: http.StatusBadRequest},
		{name: "revoked instance", code: testOTACode, client: testOTAClient, existing: func(s *testOTAStore) {
			s.device.Enabled = false
		}, status: http.StatusUnauthorized},
		{
			name: "different firmware identity", code: testOTACode, client: "21111111-2222-4333-8444-555555555555",
			existing: func(*testOTAStore) {}, status: http.StatusUnauthorized,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			store := &testOTAStore{}
			server := testOTAServer(store, func(context.Context, int64) error { return nil })
			if tc.existing != nil {
				readOTAWebSocket(t, postOTA(server, testOTACode, testOTAMAC, testOTAClient))
				tc.existing(store)
			}
			count := store.creates
			rec := postOTA(server, tc.code, testOTAMAC, tc.client)
			if rec.Code != tc.status || store.creates != count {
				t.Fatalf("got HTTP %d and %d creates, want HTTP %d and %d creates", rec.Code, store.creates, tc.status, count)
			}
		})
	}
}

func TestOTADefaultTypeMustBeApplied(t *testing.T) {
	store := &testOTAStore{}
	server := testOTAServer(store, func(context.Context, int64) error {
		return apperr.NewNotFound("active device config")
	})
	rec := postOTA(server, testOTACode, testOTAMAC, testOTAClient)
	if rec.Code != http.StatusNotFound || store.creates != 0 {
		t.Fatalf("got HTTP %d and %d creates, want HTTP 404 and no created device", rec.Code, store.creates)
	}
}

func TestOTAConcurrentFirstRequests(t *testing.T) {
	store := &testOTAStore{}
	ready := make(chan struct{}, 2)
	release := make(chan struct{})
	server := testOTAServer(store, func(context.Context, int64) error {
		select {
		case <-release:
			return nil
		default:
			ready <- struct{}{}
			<-release
			return nil
		}
	})
	responses := make(chan *httptest.ResponseRecorder, 2)
	for range 2 {
		go func() { responses <- postOTA(server, testOTACode, testOTAMAC, testOTAClient) }()
	}
	// Both callers observe a missing row before the first one can insert it.
	deadline := time.After(3 * time.Second)
	for range 2 {
		select {
		case <-ready:
		case <-deadline:
			close(release)
			t.Fatal("timed out waiting for both requests")
		}
	}
	close(release)
	first := readOTAWebSocket(t, <-responses)
	second := readOTAWebSocket(t, <-responses)
	if first != second || store.creates != 1 {
		t.Fatalf("matching configurations and creates: got %t and %d, want true and 1", first == second, store.creates)
	}
}

func testOTAServer(store *testOTAStore, check usecase.TypeValidator) *echo.Echo {
	server := echo.New()
	server.HTTPErrorHandler = middlewares.ErrorHandlerWithRecorder(nil)
	pairing := usecase.NewPairing(store, check, testOTAType, "server-only-key")
	RegisterOTA(server.Group("/api"), NewOTA(pairing, "wss://persona.example/api/device/ws", testOTACode, false))
	return server
}

func postOTA(server *echo.Echo, code, mac, client string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/device/ota?code="+code, nil)
	req.Header.Set(xiaozhi.DeviceIDHeader, mac)
	req.Header.Set(xiaozhi.ClientIDHeader, client)
	rec := httptest.NewRecorder()
	server.ServeHTTP(rec, req)
	return rec
}

func readOTAWebSocket(t *testing.T, rec *httptest.ResponseRecorder) otaWebSocket {
	t.Helper()
	if rec.Code != http.StatusOK || rec.Header().Get(echo.HeaderCacheControl) != cacheControlNoStore {
		t.Fatalf("got HTTP %d and cache control %q, want HTTP 200 and %s", rec.Code, rec.Header().Get(echo.HeaderCacheControl), cacheControlNoStore)
	}
	var reply otaResponse
	decoder := json.NewDecoder(rec.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&reply); err != nil || reply.WebSocket.Token == "" {
		t.Fatalf("expected a token in the firmware response, decode error: %v", err)
	}
	return reply.WebSocket
}

type testOTAStore struct {
	usecase.Store
	mu      sync.Mutex
	device  domain.Instance
	creates int
}

func (s *testOTAStore) FindByMAC(_ context.Context, mac string) (domain.Instance, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.device.MAC != mac {
		return domain.Instance{}, domain.ErrUnauthorized
	}
	return s.device, nil
}

func (s *testOTAStore) Create(_ context.Context, device domain.Instance) (domain.Instance, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.creates != 0 {
		return domain.Instance{}, apperr.NewConflict("device MAC already registered")
	}
	device.ID = 1
	s.device = device
	s.creates++
	return device, nil
}

func TestCodeFreeOTAAcceptsDirectLocalFirmware(t *testing.T) {
	for _, tc := range []struct {
		name, peer, header, value string
		status                    int
	}{
		{name: "private LAN", peer: "192.168.1.22:40000", status: http.StatusOK},
		{name: "loopback", peer: "127.0.0.1:40000", status: http.StatusOK},
		{name: "outside LAN", peer: "203.0.113.22:40000", status: http.StatusUnauthorized},
		{name: "proxy", peer: "127.0.0.1:40000", header: "X-Forwarded-For", value: "192.168.1.22", status: http.StatusUnauthorized},
		{name: "browser", peer: "192.168.1.22:40000", header: "Origin", value: "https://example.org", status: http.StatusUnauthorized},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &testOTAStore{}
			pairing := usecase.NewPairing(store, func(context.Context, int64) error { return nil }, testOTAType, "server-only-key")
			server := echo.New()
			server.HTTPErrorHandler = middlewares.ErrorHandlerWithRecorder(nil)
			RegisterOTA(server.Group("/api"), NewOTA(pairing, "ws://192.168.1.10:19323/api/device/ws", "", true))
			req := httptest.NewRequest(http.MethodPost, "/api/device/ota", nil)
			req.RemoteAddr = tc.peer
			if tc.header != "" {
				req.Header.Set(tc.header, tc.value)
			}
			req.Header.Set(xiaozhi.DeviceIDHeader, testOTAMAC)
			req.Header.Set(xiaozhi.ClientIDHeader, testOTAClient)
			rec := httptest.NewRecorder()
			server.ServeHTTP(rec, req)
			if rec.Code != tc.status {
				t.Fatalf("got HTTP %d, want %d", rec.Code, tc.status)
			}
			if tc.status == http.StatusOK {
				readOTAWebSocket(t, rec)
			} else if store.creates != 0 {
				t.Fatalf("unauthorized device inserts: got %d, want 0", store.creates)
			}
		})
	}
}
