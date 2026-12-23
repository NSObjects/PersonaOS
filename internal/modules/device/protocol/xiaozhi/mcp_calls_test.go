package xiaozhi

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func beginMCPCallTurn(t *testing.T, turns *Turns) *Turn {
	t.Helper()
	turn, err := turns.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return turn
}

func TestMCPCallsCallCorrelatesNativeResult(t *testing.T) {
	var calls MCPCalls
	var turns Turns
	t.Cleanup(turns.Close)
	turn := beginMCPCallTurn(t, &turns)
	requests := make(chan MCPRequest, 1)
	result := make(chan struct {
		reply MCPResponse
		err   error
	}, 1)
	go func() {
		reply, err := calls.Call(context.Background(), &turns, turn, mcpTestSession, mcpTestActionTool,
			json.RawMessage(`{"action":"walk"}`), time.Now(), func(request MCPRequest) error {
				requests <- request
				return nil
			})
		result <- struct {
			reply MCPResponse
			err   error
		}{reply, err}
	}()
	request := <-requests
	if request.Payload.Method != "tools/call" || request.Payload.ID < firstMCPCallRPCID {
		t.Fatalf("request=%+v", request)
	}
	reply := MCPResponse{ID: request.Payload.ID, Result: json.RawMessage(`{"content":[{"type":"text","text":"done"}],"isError":false}`)}
	if got, matched := calls.Resolve(reply, time.Now()); !matched || got.ID != reply.ID {
		t.Fatalf("resolved=%+v matched=%t", got, matched)
	}
	if _, matched := calls.Resolve(reply, time.Now()); matched {
		t.Fatal("duplicate response matched")
	}
	got := <-result
	if got.err != nil || string(got.reply.Result) != string(reply.Result) {
		t.Fatalf("result=%+v", got)
	}
}

func TestMCPCallsRejectCanceledTurn(t *testing.T) {
	var calls MCPCalls
	var turns Turns
	turn := beginMCPCallTurn(t, &turns)
	turns.Abort()
	_, err := calls.Call(context.Background(), &turns, turn, mcpTestSession, mcpTestActionTool,
		json.RawMessage(`{}`), time.Now(), func(MCPRequest) error {
			t.Fatal("stale turn wrote a command")
			return nil
		})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled call error=%v", err)
	}
}

func TestMCPCallsWriteFailureDoesNotRemainPending(t *testing.T) {
	var calls MCPCalls
	var turns Turns
	t.Cleanup(turns.Close)
	turn := beginMCPCallTurn(t, &turns)
	cause := errors.New("write interrupted")
	_, err := calls.Call(context.Background(), &turns, turn, mcpTestSession, mcpTestActionTool,
		json.RawMessage(`{}`), time.Now(), func(MCPRequest) error { return cause })
	if !errors.Is(err, cause) {
		t.Fatalf("write error=%v", err)
	}
	if _, matched := calls.Resolve(MCPResponse{ID: firstMCPCallRPCID}, time.Now()); matched {
		t.Fatal("failed write left a pending call")
	}
}

func TestMCPCallsExpireAndDrainPendingCalls(t *testing.T) {
	var calls MCPCalls
	var turns Turns
	t.Cleanup(turns.Close)
	turn := beginMCPCallTurn(t, &turns)
	now := time.Now().Add(-mcpCallTimeout)
	_, err := calls.Call(context.Background(), &turns, turn, mcpTestSession, mcpTestActionTool,
		json.RawMessage(`{}`), now, func(MCPRequest) error { return nil })
	if !errors.Is(err, ErrMCPCallTimeout) {
		t.Fatalf("timeout error=%v", err)
	}
	calls.Expire(time.Now())
	calls.Drain()
}
