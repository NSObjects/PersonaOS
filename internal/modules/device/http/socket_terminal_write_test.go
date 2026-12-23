package devicehttp

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

const traceSessionA = "trace-session-a"

// Inject a failure at the real Gorilla WebSocket's underlying net.Conn,
// after a successful upgrade. The write deadline cannot mask the fault.
type terminalWriteFaultConn struct {
	net.Conn
	writeErr     error
	failedWrites int
	closes       int
}

func (c *terminalWriteFaultConn) Write(p []byte) (int, error) {
	if c.writeErr != nil {
		c.failedWrites++
		return 0, c.writeErr
	}
	return c.Conn.Write(p)
}

func (c *terminalWriteFaultConn) Close() error {
	c.closes++
	return c.Conn.Close()
}

func terminalWriteFaultSocket(t *testing.T) (*websocket.Conn, *websocket.Conn, *terminalWriteFaultConn) {
	t.Helper()
	peers := make(chan *websocket.Conn, 1)
	upgrader := websocket.Upgrader{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		peer, err := upgrader.Upgrade(w, r, nil)
		if err == nil {
			peers <- peer
		}
	}))
	t.Cleanup(server.Close)
	fault := &terminalWriteFaultConn{}
	dialer := websocket.Dialer{
		HandshakeTimeout: 2 * time.Second,
		NetDialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			conn, err := (&net.Dialer{}).DialContext(ctx, network, addr)
			if err != nil {
				return nil, err
			}
			fault.Conn = conn
			return fault, nil
		},
	}
	conn, response, err := dialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		if response != nil {
			if closeErr := response.Body.Close(); closeErr != nil {
				t.Logf("close failed upgrade body: %v", closeErr)
			}
		}
		t.Fatal(err)
	}
	t.Cleanup(func() { closeSocket(conn) })
	select {
	case peer := <-peers:
		t.Cleanup(func() { closeSocket(peer) })
		return conn, peer, fault
	case <-time.After(time.Second):
		t.Fatal("websocket peer did not upgrade")
		return nil, nil, nil
	}
}

func TestTerminalReplyWriteFailureClosesSocket(t *testing.T) {
	for _, tc := range []struct {
		name   string
		failed bool
	}{
		{name: "successful_reply"},
		{name: "failed_reply", failed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testTerminalReplyWriteFailure(t, tc.failed)
		})
	}
}

func testTerminalReplyWriteFailure(t *testing.T, failed bool) {
	t.Helper()
	conn, peer, fault := terminalWriteFaultSocket(t)
	s := &deviceCaptureSession{conn: conn, sessionID: traceSessionA}
	defer s.turns.Close()
	old, err := s.turns.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	s.turns.Abort()
	current, err := s.turns.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	fault.writeErr = errors.New("injected terminal write failure")

	// Neither a stale success nor a stale failure may attempt a write
	// or close the connection that belongs to the current generation.
	if err := s.deliverReply(old); !errors.Is(err, context.Canceled) {
		t.Fatalf("stale terminal result: %v", err)
	}
	s.failReply(old, fault.writeErr)
	if fault.failedWrites != 0 || fault.closes != 0 || !s.turns.IsActive(current) {
		t.Fatal("stale reply touched the current connection")
	}

	if failed {
		s.failReply(current, fault.writeErr)
	} else if err := s.deliverReply(current); !errors.Is(err, fault.writeErr) {
		t.Fatalf("terminal write error lost: %v", err)
	}
	if fault.failedWrites != 1 || fault.closes != 1 || s.turns.HasActive() ||
		!errors.Is(current.Context().Err(), context.Canceled) {
		t.Fatalf("terminal failure: writes=%d closes=%d active=%t", fault.failedWrites, fault.closes, s.turns.HasActive())
	}
	// A control close frame alone is insufficient. Verify the underlying
	// connection really closed and the peer is not left waiting.
	if err := peer.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	_, _, err = peer.ReadMessage()
	var timeout net.Error
	if err == nil || (errors.As(err, &timeout) && timeout.Timeout()) {
		t.Fatalf("peer did not observe socket closure: %v", err)
	}
}
