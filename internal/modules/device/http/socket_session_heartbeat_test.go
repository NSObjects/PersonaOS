package devicehttp

import (
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/NSObjects/PersonaOS/internal/modules/device/protocol/xiaozhi"
)

func TestSessionHeartbeatDeadline(t *testing.T) {
	start := time.Unix(0, 0)
	h := newSessionHeartbeat(start)
	if want := start.Add(xiaozhi.SessionHeartbeatTimeout); !h.deadline.Equal(want) {
		t.Fatalf("deadline = %v, want %v", h.deadline, want)
	}
	first := start.Add(xiaozhi.SessionHeartbeatInterval)
	if !h.accept(first, 1) {
		t.Fatal("first heartbeat rejected")
	}
	deadline := h.deadline
	if h.accept(first.Add(time.Second), 1) || h.accept(first.Add(time.Second), 0) {
		t.Fatal("replayed heartbeat accepted")
	}
	if !h.deadline.Equal(deadline) {
		t.Fatal("replayed heartbeat renewed deadline")
	}
	if h.accept(deadline, 2) || !h.deadline.Equal(deadline) {
		t.Fatal("expired session resurrected")
	}
}

func TestSessionHeartbeatDoesNotDependOnVoice(t *testing.T) {
	const sessionID = "heartbeat-session"
	conn := openHeartbeatSocket(t, sessionID, newSessionHeartbeat(time.Now()))
	msg := xiaozhi.SessionControl{Type: xiaozhi.SessionHeartbeat, SessionID: sessionID, Seq: 1}
	if err := conn.WriteJSON(msg); err != nil {
		t.Fatal(err)
	}
	var ack xiaozhi.SessionControl
	if err := conn.ReadJSON(&ack); err != nil {
		t.Fatal(err)
	}
	expected := msg
	expected.State = xiaozhi.SessionAck
	if ack != expected {
		t.Fatalf("ack = %+v, want %+v", ack, expected)
	}
	// Even without a conversation, the reader must answer heartbeat and
	// reject a replay rather than silently extending the lease.
	if err := conn.WriteJSON(msg); err != nil {
		t.Fatal(err)
	}
	if _, _, err := conn.ReadMessage(); !websocket.IsCloseError(err, websocket.ClosePolicyViolation) {
		t.Fatalf("expected replay rejection, got %v", err)
	}
}

func TestSessionHeartbeatExpiredConnection(t *testing.T) {
	h := newSessionHeartbeat(time.Now().Add(-xiaozhi.SessionHeartbeatTimeout))
	conn := openHeartbeatSocket(t, "expired-session", h)
	_, _, err := conn.ReadMessage()
	var networkError net.Error
	if err == nil || (errors.As(err, &networkError) && networkError.Timeout()) {
		t.Fatalf("server did not close expired session: %v", err)
	}
}

func openHeartbeatSocket(t *testing.T, sessionID string, heartbeat *sessionHeartbeat) *websocket.Conn {
	t.Helper()
	return openSessionTestSocket(t, sessionID, func(s *deviceCaptureSession) {
		s.heartbeat = heartbeat
	})
}

func openSessionTestSocket(t *testing.T, sessionID string, configure func(*deviceCaptureSession)) *websocket.Conn {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upgrader := websocket.Upgrader{}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer closeSocket(conn)
		s := deviceCaptureSession{conn: conn, sessionID: sessionID, deviceTypeID: 2}
		configure(&s)
		s.run(r.Context())
	}))
	t.Cleanup(server.Close)
	conn, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		if resp != nil {
			if closeErr := resp.Body.Close(); closeErr != nil {
				t.Logf("close failed upgrade response: %v", closeErr)
			}
		}
		t.Fatal(err)
	}
	t.Cleanup(func() { closeSocket(conn) })
	if err := conn.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	return conn
}
