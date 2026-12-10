package devicehttp

import (
	"time"

	"github.com/NSObjects/PersonaOS/internal/modules/device/protocol/xiaozhi"
)

// sessionHeartbeat tracks the device's liveness independently of voice.
// Only the connection reader mutates it; workers only check whether it exists.
type sessionHeartbeat struct {
	deadline time.Time
	lastSeq  uint64
}

func newSessionHeartbeat(now time.Time) *sessionHeartbeat {
	return &sessionHeartbeat{deadline: now.Add(xiaozhi.SessionHeartbeatTimeout)}
}

// accept rejects expired or replayed heartbeats without renewing the lease.
func (h *sessionHeartbeat) accept(now time.Time, seq uint64) bool {
	if !now.Before(h.deadline) || seq <= h.lastSeq {
		return false
	}
	h.lastSeq = seq
	h.deadline = now.Add(xiaozhi.SessionHeartbeatTimeout)
	return true
}

func (s *deviceCaptureSession) readDeadline() time.Time {
	if s.heartbeat != nil {
		return s.heartbeat.deadline
	}
	return time.Now().Add(deviceSocketIdleTimeout)
}

// handleHeartbeat is called only after validating the negotiated session ID
// and the inbound control shape. It never creates a turn or calls a provider.
func (s *deviceCaptureSession) handleHeartbeat(msg xiaozhi.SessionControl) bool {
	if !s.heartbeat.accept(time.Now(), msg.Seq) {
		return false
	}
	msg.State = xiaozhi.SessionAck
	return s.writeJSON(msg) == nil
}
