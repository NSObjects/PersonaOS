package xiaozhi

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"sync"
	"time"
)

const (
	firstMCPCallRPCID = 1 << 20
	maxMCPPending     = 16
	mcpCallTimeout    = 5 * time.Second
)

// ErrMCPCallUnavailable indicates invalid call state or exhausted connection capacity.
var ErrMCPCallUnavailable = errors.New("MCP tool call unavailable")

// ErrMCPCallTimeout indicates that a native MCP tool did not answer in time.
var ErrMCPCallTimeout = errors.New("MCP tool call timed out")

type pendingMCPCall struct {
	deadline time.Time
	result   chan MCPResponse
}

// MCPCalls correlates connection-local Agent tool calls with native MCP
// responses. Its zero value is ready to use and it must not be shared between
// device connections.
type MCPCalls struct {
	mu      sync.Mutex
	lastID  uint32
	pending map[uint32]pendingMCPCall
}

// Call sends one model-selected MCP tool call under the owning device turn and
// waits for the matching response. The caller is responsible for tool
// authorization through the discovered connection-local directory.
func (a *MCPCalls) Call(ctx context.Context, turns *Turns, turn *Turn, session, tool string, args json.RawMessage, now time.Time, write func(MCPRequest) error) (MCPResponse, error) {
	if ctx == nil || turns == nil || turn == nil || session == "" || write == nil {
		return MCPResponse{}, ErrMCPCallUnavailable
	}
	result := make(chan MCPResponse, 1)
	var id uint32
	err := turns.Emit(turn, func() error {
		req, callID, err := a.reserve(tool, args, now, result)
		if err != nil {
			return err
		}
		id = callID
		req.SessionID = session
		if err := write(req); err != nil {
			a.cancel(id)
			return err
		}
		return nil
	})
	if err != nil {
		return MCPResponse{}, err
	}
	deadline := now.Add(mcpCallTimeout)
	timer := time.NewTimer(max(time.Until(deadline), 0))
	defer timer.Stop()
	select {
	case reply := <-result:
		return reply, nil
	case <-ctx.Done():
		a.cancel(id)
		return MCPResponse{}, ctx.Err()
	case <-timer.C:
		a.cancel(id)
		return MCPResponse{}, ErrMCPCallTimeout
	}
}

func (a *MCPCalls) reserve(tool string, args json.RawMessage, now time.Time, result chan MCPResponse) (MCPRequest, uint32, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.pending == nil {
		a.pending = make(map[uint32]pendingMCPCall)
	}
	if len(a.pending) >= maxMCPPending || a.lastID == math.MaxUint32 {
		return MCPRequest{}, 0, ErrMCPCallUnavailable
	}
	id := max(a.lastID+1, firstMCPCallRPCID)
	request, err := MCPCall("pending", id, tool, args)
	if err != nil {
		return MCPRequest{}, 0, err
	}
	a.lastID = id
	a.pending[id] = pendingMCPCall{deadline: now.Add(mcpCallTimeout), result: result}
	return request, id, nil
}

func (a *MCPCalls) cancel(id uint32) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.pending, id)
}

// Resolve delivers a validated response to exactly one waiting Agent call.
func (a *MCPCalls) Resolve(reply MCPResponse, now time.Time) (MCPResponse, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	pending, ok := a.pending[reply.ID]
	if !ok {
		return MCPResponse{}, false
	}
	delete(a.pending, reply.ID)
	if !now.Before(pending.deadline) {
		return MCPResponse{}, false
	}
	select {
	case pending.result <- reply:
	default:
	}
	return reply, true
}

// Expire removes calls that can no longer be delivered. No retry is attempted.
func (a *MCPCalls) Expire(now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for id, pending := range a.pending {
		if !now.Before(pending.deadline) {
			delete(a.pending, id)
		}
	}
}

// Drain abandons all outstanding calls when a connection closes.
func (a *MCPCalls) Drain() {
	a.mu.Lock()
	defer a.mu.Unlock()
	clear(a.pending)
}
