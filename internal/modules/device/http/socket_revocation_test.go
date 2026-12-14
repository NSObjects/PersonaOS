package devicehttp

import (
	"context"
	"crypto/sha256"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/require"

	agent "github.com/NSObjects/PersonaOS/internal/modules/agentdemo/usecase"
	"github.com/NSObjects/PersonaOS/internal/modules/audit/oprec"
	auditusecase "github.com/NSObjects/PersonaOS/internal/modules/audit/usecase"
	"github.com/NSObjects/PersonaOS/internal/modules/device/domain"
	"github.com/NSObjects/PersonaOS/internal/modules/device/protocol/xiaozhi"
	"github.com/NSObjects/PersonaOS/internal/modules/device/usecase"
	"github.com/NSObjects/PersonaOS/internal/platform/requestctx"
	"github.com/NSObjects/PersonaOS/internal/platform/server/middlewares"
)

func TestDeviceRevocationCancelsSessionAndRequiresNewCredential(t *testing.T) {
	token, hash, err := domain.NewCredential()
	require.NoError(t, err)
	device := domain.Instance{ID: captureTestDeviceID, MAC: testOTAMAC, DeviceTypeID: 2, Enabled: true, TokenHash: hash}
	store := &revocationSocketStore{}
	store.device = device
	uc := usecase.New(store, func(context.Context, int64) error { return nil })
	recognize, started, stopped := revocationTestRecognition()
	handler := NewSocket(uc.Authenticate, func(context.Context, int64) error { return nil }).
		WithRecognition(recognize).WithReply(testReply)
	managed := New(uc, oprec.New(revocationAudit{})).WithDisconnect(handler.Disconnect).WithAuthorityLock(handler.LockVisionAuthority)
	e := echo.New()
	e.HTTPErrorHandler = middlewares.ErrorHandlerWithRecorder(nil)
	RegisterSocket(e.Group("/api"), handler)
	Register(e.Group("/api"), managed)
	server := httptest.NewServer(e)
	t.Cleanup(server.Close)
	headers := make(http.Header)
	headers.Set(deviceIDHeader, device.MAC)
	headers.Set("Client-Id", "capture-test")
	headers.Set("Protocol-Version", "1")
	headers.Set("Authorization", "Bearer "+token)
	features := &xiaozhi.HelloFeatures{DeviceSessionV2: true}
	conn := dialTestDevice(t, server.URL, headers)
	hello := readSessionTestHello(t, conn, features)
	assertNegotiatedControl(t, conn, xiaozhi.SessionControl{
		Type: xiaozhi.SessionConversation, State: xiaozhi.SessionStart, SessionID: hello.SessionID, RequestID: "before-revoke",
	}, xiaozhi.SessionStarted)
	sendCaptureControl(t, conn, hello.SessionID, deviceStartState, xiaozhi.ModeManual)
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("recognition did not start")
	}
	revoke := httptest.NewRequestWithContext(requestctx.WithUserID(t.Context(), 1), http.MethodDelete, "/api/device-instances/"+strconv.FormatInt(device.ID, 10), nil)
	response := httptest.NewRecorder()
	e.ServeHTTP(response, revoke)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	assertRevokedSocketClosed(t, conn, stopped)
	assertRejectedDeviceCredential(t, server.URL, headers)
	require.Eventually(t, func() bool {
		handler.connections.mu.Lock()
		defer handler.connections.mu.Unlock()
		return handler.connections.active[device.ID] == nil
	}, 3*time.Second, 10*time.Millisecond)
	reissued, err := managed.reissue(t.Context(), device.ID, device.DeviceTypeID)
	require.NoError(t, err)
	assertRejectedDeviceCredential(t, server.URL, headers)
	headers.Set("Authorization", "Bearer "+reissued.Token)
	reconnected := dialTestDevice(t, server.URL, headers)
	next := readSessionTestHello(t, reconnected, features)
	require.NotEqual(t, hello.SessionID, next.SessionID)
	assertIdleSessionCanReply(t, reconnected, next.SessionID)
}

// The first recognition waits for cancellation so the test can revoke an active
// session. Subsequent recognitions can verify new-session audio delivery.
func revocationTestRecognition() (deviceRecognizer, <-chan struct{}, <-chan error) {
	var first atomic.Bool
	started := make(chan struct{})
	stopped := make(chan error, 1)
	return func(ctx context.Context, source agent.OpusPageSource, signals agent.RecognitionSignals) (agent.SpeechRecognition, error) {
		if first.Swap(true) {
			return simulateRecognition(ctx, source, signals)
		}
		close(started)
		<-ctx.Done()
		stopped <- ctx.Err()
		return agent.SpeechRecognition{}, ctx.Err()
	}, started, stopped
}

func assertRevokedSocketClosed(t *testing.T, conn *websocket.Conn, stopped <-chan error) {
	t.Helper()
	select {
	case err := <-stopped:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(3 * time.Second):
		t.Fatal("recognition did not stop after revocation")
	}
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(3*time.Second)))
	_, _, err := conn.ReadMessage()
	require.Error(t, err)
	var networkError net.Error
	if errors.As(err, &networkError) {
		require.False(t, networkError.Timeout(), "socket was still open after revocation")
	}
}

func assertRejectedDeviceCredential(t *testing.T, url string, headers http.Header) {
	t.Helper()
	conn, response, err := websocket.DefaultDialer.DialContext(t.Context(), "ws"+strings.TrimPrefix(url, "http")+deviceSocketPath, headers)
	if conn != nil {
		require.NoError(t, conn.Close())
	}
	require.ErrorIs(t, err, websocket.ErrBadHandshake)
	require.NotNil(t, response)
	defer func() { require.NoError(t, response.Body.Close()) }()
	require.Equal(t, http.StatusUnauthorized, response.StatusCode)
}

type revocationAudit struct{}

func (revocationAudit) RecordOperation(context.Context, auditusecase.OperationInput) (auditusecase.OperationLog, error) {
	return auditusecase.OperationLog{}, nil
}

type revocationSocketStore struct {
	testOTAStore
}

func (s *revocationSocketStore) Revoke(_ context.Context, id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.device.ID != id {
		return domain.ErrUnauthorized
	}
	s.device.Enabled = false
	s.device.TokenHash = [sha256.Size]byte{}
	return nil
}

func (s *revocationSocketStore) Reissue(_ context.Context, id, deviceTypeID int64, hash [sha256.Size]byte) (domain.Instance, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.device.ID != id || s.device.Enabled {
		return domain.Instance{}, domain.ErrUnauthorized
	}
	s.device.Enabled = true
	s.device.DeviceTypeID = deviceTypeID
	s.device.TokenHash = hash
	return s.device, nil
}
