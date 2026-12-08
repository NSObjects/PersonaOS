package xiaozhi

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

const actionTrackerRef = "action:forward"

func beginActionTurn(t *testing.T, turns *Turns) *Turn {
	t.Helper()
	turn, err := turns.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return turn
}

func trackTestAction(t *testing.T, actions *MCPActions, turns *Turns, turn *Turn, now time.Time) MCPActionReceipt {
	t.Helper()
	var request MCPRequest
	receipt, err := actions.Dispatch(turns, turn, mcpTestSession, actionTrackerRef, mcpTestActionTool,
		json.RawMessage(`{"action":"walk","direction":1,"steps":1}`), now, func(req MCPRequest) error {
			request = req
			return nil
		})
	if err != nil || receipt.Status != MCPActionSent || receipt.ID != request.Payload.ID || receipt.Turn != turn.Number() {
		t.Fatalf("dispatch receipt=%+v request=%+v err=%v", receipt, request, err)
	}
	return receipt
}

func TestMCPActionsCorrelateOnceAcrossTurns(t *testing.T) {
	var actions MCPActions
	var turns Turns
	t.Cleanup(turns.Close)
	now := time.Now()
	first := beginActionTurn(t, &turns)
	sent := trackTestAction(t, &actions, &turns, first, now)
	if !turns.Finish(first) {
		t.Fatal("finish failed")
	}
	second := beginActionTurn(t, &turns)
	next := trackTestAction(t, &actions, &turns, second, now)
	if sent.ID < firstActionRPCID || next.ID <= sent.ID {
		t.Fatalf("IDs overlap or repeat: %d %d", sent.ID, next.ID)
	}
	reply := MCPResponse{ID: sent.ID, Result: json.RawMessage(`{"content":[{"type":"text","text":"true"}],"isError":false}`)}
	if got, ok := actions.Resolve(reply, now); !ok || got.Status != MCPActionAccepted || got.Turn != first.Number() {
		t.Fatalf("late result=%+v matched=%t", got, ok)
	}
	if _, ok := actions.Resolve(reply, now); ok {
		t.Fatal("duplicate response matched")
	}
	reply.ID = next.ID
	reply.Result = json.RawMessage(`{"content":[{"type":"text","text":"false"}],"isError":false}`)
	if got, ok := actions.Resolve(reply, now); !ok || got.Status != MCPActionRejected || got.Turn != second.Number() {
		t.Fatalf("second result=%+v matched=%t", got, ok)
	}
}

func TestMCPActionsRejectCanceledTurn(t *testing.T) {
	var actions MCPActions
	var turns Turns
	turn := beginActionTurn(t, &turns)
	turns.Abort()
	_, err := actions.Dispatch(&turns, turn, mcpTestSession, actionTrackerRef, mcpTestActionTool,
		json.RawMessage(`{}`), time.Now(), func(MCPRequest) error {
			t.Fatal("stale turn wrote a command")
			return nil
		})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled dispatch error=%v", err)
	}
}

func TestMCPActionsWriteFailureIsAmbiguous(t *testing.T) {
	var actions MCPActions
	var turns Turns
	t.Cleanup(turns.Close)
	turn := beginActionTurn(t, &turns)
	now := time.Now()
	cause := errors.New("write interrupted")
	writes := 0
	got, err := actions.Dispatch(&turns, turn, mcpTestSession, actionTrackerRef, mcpTestActionTool,
		json.RawMessage(`{}`), now, func(MCPRequest) error {
			writes++
			return cause
		})
	if writes != 1 || !errors.Is(err, cause) || got.Status != MCPActionUnknown {
		t.Fatalf("write result=%+v calls=%d err=%v", got, writes, err)
	}
	if _, ok := actions.Resolve(MCPResponse{ID: got.ID}, now); ok {
		t.Fatal("failed write left a matching pending entry")
	}
}

func TestMCPActionsBoundPendingAndExpire(t *testing.T) {
	var actions MCPActions
	var turns Turns
	t.Cleanup(turns.Close)
	turn := beginActionTurn(t, &turns)
	now := time.Now()
	for range maxActionPending {
		trackTestAction(t, &actions, &turns, turn, now)
	}
	_, err := actions.Dispatch(&turns, turn, mcpTestSession, actionTrackerRef, mcpTestActionTool,
		json.RawMessage(`{}`), now, func(MCPRequest) error {
			t.Fatal("full pending directory sent another action")
			return nil
		})
	if !errors.Is(err, ErrMCPActionUnavailable) {
		t.Fatalf("capacity error=%v", err)
	}
	expired := actions.Expire(now.Add(actionAckTimeout))
	if len(expired) != maxActionPending {
		t.Fatalf("expired=%d", len(expired))
	}
	for _, receipt := range expired {
		if receipt.Status != MCPActionUnknown {
			t.Fatalf("timeout receipt=%+v", receipt)
		}
	}
	sent := trackTestAction(t, &actions, &turns, turn, now.Add(actionAckTimeout))
	if sent.ID < firstActionRPCID+maxActionPending {
		t.Fatal("expired ID was reused")
	}
}

func TestMCPActionsDrainMarksOutstandingUnknown(t *testing.T) {
	var actions MCPActions
	var turns Turns
	t.Cleanup(turns.Close)
	turn := beginActionTurn(t, &turns)
	sent := trackTestAction(t, &actions, &turns, turn, time.Now())
	receipts := actions.Drain()
	if len(receipts) != 1 || receipts[0].ID != sent.ID || receipts[0].Turn != sent.Turn || receipts[0].Status != MCPActionUnknown {
		t.Fatalf("drained receipts=%+v", receipts)
	}
	if len(actions.Drain()) != 0 {
		t.Fatal("drained action remained pending")
	}
}

func TestMCPActionsNeverSilentlyDiscardExpiredReceipt(t *testing.T) {
	var actions MCPActions
	var turns Turns
	t.Cleanup(turns.Close)
	turn := beginActionTurn(t, &turns)
	now := time.Now()
	first := trackTestAction(t, &actions, &turns, turn, now)
	trackTestAction(t, &actions, &turns, turn, now.Add(actionAckTimeout))
	// A new submission cannot silently consume the original timeout receipt.
	expired := actions.Expire(now.Add(actionAckTimeout))
	if len(expired) != 1 || expired[0].ID != first.ID || expired[0].Status != MCPActionUnknown {
		t.Fatalf("missing timeout receipt: %v", expired)
	}
}

func TestMCPRecentActionsPreserveInterruptedTurnAndLateACK(t *testing.T) {
	var actions MCPActions
	var turns Turns
	t.Cleanup(turns.Close)
	now := time.Now()
	first := beginActionTurn(t, &turns)
	sent := trackTestAction(t, &actions, &turns, first, now)
	turns.Abort()
	second := beginActionTurn(t, &turns)
	before := actions.RecentBefore(second.Number())
	if len(before) != 1 || before[0] != sent {
		t.Fatalf("missing interrupted action: %v", before)
	}
	reply := MCPResponse{ID: sent.ID, Result: json.RawMessage(`{"content":[{"type":"text","text":"true"}],"isError":false}`)}
	if _, ok := actions.Resolve(reply, now); !ok {
		t.Fatal("late ACK missing")
	}
	got := actions.RecentBefore(second.Number())
	if len(got) != 1 || got[0].Status != MCPActionAccepted || before[0].Status != MCPActionSent {
		t.Fatalf("history snapshot=%v current=%v", before, got)
	}
	if len(actions.RecentBefore(first.Number())) != 0 || len(actions.RecentBefore(first.Number()+maxRecentActionTurns+1)) != 0 {
		t.Fatal("current or stale action leaked into history")
	}
}

func TestMCPRecentActionsBoundAndTerminalOrder(t *testing.T) {
	var actions MCPActions
	for i := range maxRecentActionReceipts + 2 {
		receipt := MCPActionReceipt{ID: uint32(i + 1), Turn: 1, Reference: actionTrackerRef, Status: MCPActionAccepted}
		actions.completeSubmission(receipt, false)
		receipt.Status = MCPActionSent
		actions.completeSubmission(receipt, false)
	}
	got := actions.RecentBefore(2)
	if len(got) != maxRecentActionReceipts || got[0].ID != 3 {
		t.Fatalf("unbounded recent actions: %v", got)
	}
	for _, receipt := range got {
		if receipt.Status != MCPActionAccepted {
			t.Fatalf("terminal receipt regressed: %v", receipt)
		}
	}
}

func TestMCPRecentActionsRetainUnknownOnTimeoutAndWriteFailure(t *testing.T) {
	var actions MCPActions
	var turns Turns
	t.Cleanup(turns.Close)
	now := time.Now()
	turn := beginActionTurn(t, &turns)
	first := trackTestAction(t, &actions, &turns, turn, now)
	_, err := actions.Dispatch(&turns, turn, mcpTestSession, actionTrackerRef, mcpTestActionTool,
		json.RawMessage(`{}`), now, func(MCPRequest) error {
			return errors.New("ambiguous write")
		})
	if err == nil {
		t.Fatal("expected write error")
	}
	if expired := actions.Expire(now.Add(actionAckTimeout)); len(expired) != 1 || expired[0].ID != first.ID {
		t.Fatalf("unexpected expiry: %v", expired)
	}
	got := actions.RecentBefore(turn.Number() + 1)
	if len(got) != 2 {
		t.Fatalf("missing observed outcomes: %v", got)
	}
	for _, receipt := range got {
		if receipt.Status != MCPActionUnknown {
			t.Fatalf("ambiguous outcome became success: %v", receipt)
		}
	}
}
