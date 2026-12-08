package xiaozhi

import (
	"encoding/json"
	"errors"
	"math"
	"sync"
	"time"
)

const (
	// Discovery uses IDs 1 through 17. Action IDs never overlap that range
	// and are never reused during the connection's lifetime.
	firstActionRPCID = 1 << 20
	maxActionPending = 16
	actionAckTimeout = 5 * time.Second
)

// ErrMCPActionUnavailable indicates invalid configuration or exhausted
// connection-local action capacity. It does not imply a device moved.
var ErrMCPActionUnavailable = errors.New("MCP action unavailable")

// MCPActionStatus describes a command submission, not motion completion.
type MCPActionStatus string

const (
	// MCPActionSent means the transport write succeeded, not device acceptance.
	MCPActionSent MCPActionStatus = "sent"
	// MCPActionAccepted means the firmware reported acceptance or queuing.
	MCPActionAccepted MCPActionStatus = "accepted"
	// MCPActionRejected means the firmware returned a negative result.
	MCPActionRejected MCPActionStatus = "rejected"
	// MCPActionUnknown means the write or response was ambiguous. Never retry automatically.
	MCPActionUnknown MCPActionStatus = "unknown"
)

// MCPActionReceipt is scoped to its original connection and turn. A late
// result may be logged for that turn but cannot modify a later Agent reply.
type MCPActionReceipt struct {
	ID        uint32
	Turn      uint64
	Reference string
	Status    MCPActionStatus
}

type pendingMCPAction struct {
	receipt  MCPActionReceipt
	deadline time.Time
}

// MCPActions tracks bounded asynchronous action submissions for one socket.
// Its zero value is usable. The caller owns authorization, the socket write
// mutex, and lifecycle; do not share it across device connections.
type MCPActions struct {
	mu      sync.Mutex
	lastID  uint32
	pending map[uint32]pendingMCPAction
	recent  []MCPActionReceipt
}

// Dispatch sends one already-authorized fixed binding under the existing turn
// fence. It waits only for a bounded transport write, never for an ACK. A
// failed write is ambiguous and must not be retried. The caller must not pass
// a raw model-produced method or arguments here.
func (a *MCPActions) Dispatch(turns *Turns, turn *Turn, session, reference, tool string, args json.RawMessage, now time.Time, write func(MCPRequest) error) (MCPActionReceipt, error) {
	if turns == nil || turn == nil || reference == "" || write == nil {
		return MCPActionReceipt{}, ErrMCPActionUnavailable
	}
	var receipt MCPActionReceipt
	err := turns.Emit(turn, func() error {
		req, record, err := a.reserve(turn.Number(), session, reference, tool, args, now)
		if err != nil {
			return err
		}
		receipt = record
		writeErr := write(req)
		if writeErr != nil {
			receipt.Status = MCPActionUnknown
		}
		a.completeSubmission(receipt, writeErr != nil)
		return writeErr
	})
	return receipt, err
}

func (a *MCPActions) reserve(turn uint64, session, reference, tool string, args json.RawMessage, now time.Time) (MCPRequest, MCPActionReceipt, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.pending == nil {
		a.pending = make(map[uint32]pendingMCPAction)
	}
	// The caller sweeps with Expire and publishes the returned receipts.
	// Never silently discard an expired action here; capacity remains bounded.
	if len(a.pending) >= maxActionPending || a.lastID == math.MaxUint32 {
		return MCPRequest{}, MCPActionReceipt{}, ErrMCPActionUnavailable
	}
	id := max(a.lastID+1, firstActionRPCID)
	request, err := MCPCall(session, id, tool, args)
	if err != nil {
		return MCPRequest{}, MCPActionReceipt{}, err
	}
	receipt := MCPActionReceipt{ID: id, Turn: turn, Reference: reference, Status: MCPActionSent}
	a.lastID = id
	a.pending[id] = pendingMCPAction{receipt: receipt, deadline: now.Add(actionAckTimeout)}
	return request, receipt, nil
}

func (a *MCPActions) completeSubmission(receipt MCPActionReceipt, failed bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if failed {
		delete(a.pending, receipt.ID)
	}
	a.rememberReceipt(receipt)
}

// Resolve consumes a matching response once. The caller must first validate
// the outer session envelope with ParseMCPResponse. Unknown/discovery IDs
// and duplicate responses are ignored. A late response is unknown, not success.
func (a *MCPActions) Resolve(reply MCPResponse, now time.Time) (MCPActionReceipt, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	pending, ok := a.pending[reply.ID]
	if !ok {
		return MCPActionReceipt{}, false
	}
	delete(a.pending, reply.ID)
	receipt := pending.receipt
	receipt.Status = MCPActionUnknown
	if now.Before(pending.deadline) {
		if accepted, err := reply.ActionAccepted(); err == nil {
			receipt.Status = MCPActionRejected
			if accepted {
				receipt.Status = MCPActionAccepted
			}
		}
	}
	a.rememberReceipt(receipt)
	return receipt, true
}

// Expire returns unanswered actions as unknown; no retransmission occurs.
// Invoke at ordinary connection activity boundaries; no timers or workers.
func (a *MCPActions) Expire(now time.Time) []MCPActionReceipt {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.expire(now)
}

func (a *MCPActions) expire(now time.Time) []MCPActionReceipt {
	var expired []MCPActionReceipt
	for id, pending := range a.pending {
		if !now.Before(pending.deadline) {
			receipt := pending.receipt
			receipt.Status = MCPActionUnknown
			a.rememberReceipt(receipt)
			expired = append(expired, receipt)
			delete(a.pending, id)
		}
	}
	return expired
}

// Drain returns all unresolved actions as unknown when the connection closes.
// Call only after all transport writers have stopped.
func (a *MCPActions) Drain() []MCPActionReceipt {
	a.mu.Lock()
	defer a.mu.Unlock()
	receipts := make([]MCPActionReceipt, 0, len(a.pending))
	for _, pending := range a.pending {
		receipt := pending.receipt
		receipt.Status = MCPActionUnknown
		a.rememberReceipt(receipt)
		receipts = append(receipts, receipt)
	}
	clear(a.pending)
	return receipts
}
