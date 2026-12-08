package devicehttp

import (
	"testing"
	"time"

	"github.com/NSObjects/PersonaOS/internal/modules/device/protocol/xiaozhi"
)

const (
	traceActionRef = "action:wave"
	traceSessionA  = "device-session-a"
	traceSessionB  = "device-session-b"
)

func TestDeviceActionTraceLateACKUpdatesOriginalTurn(t *testing.T) {
	var store deviceTraceStore
	now := time.Unix(100, 0)
	key := deviceTraceKey{deviceID: 1, sessionID: traceSessionA, turn: 1}
	store.beginActions(key)
	receipt := xiaozhi.MCPActionReceipt{ID: 1 << 20, Turn: 1, Reference: traceActionRef, Status: xiaozhi.MCPActionSent}
	store.recordAction(1, traceSessionA, receipt, now)
	store.add(DeviceTrace{DeviceID: 1, SessionID: traceSessionA, Turn: 1})
	before := store.list(1)
	store.beginActions(deviceTraceKey{deviceID: 1, sessionID: traceSessionA, turn: 2})
	store.add(DeviceTrace{DeviceID: 1, SessionID: traceSessionA, Turn: 2})
	store.add(DeviceTrace{DeviceID: 1, SessionID: traceSessionB, Turn: 1})
	receipt.Status = xiaozhi.MCPActionAccepted
	ackAt := now.Add(time.Second)
	store.recordAction(1, traceSessionA, receipt, ackAt)
	got := store.list(1)
	if len(got) != 3 || len(got[0].Actions) != 0 || len(got[1].Actions) != 0 || len(got[2].Actions) != 1 {
		t.Fatalf("late ACK reached the wrong turn: %+v", got)
	}
	action := got[2].Actions[0]
	if action.RPCID != receipt.ID || action.Status != receipt.Status || action.FirstObservedAt != now || action.UpdatedAt != ackAt {
		t.Fatalf("wrong receipt: %+v", action)
	}
	if before[0].Actions[0].Status != xiaozhi.MCPActionSent {
		t.Fatal("previously returned snapshot was mutated")
	}
}

func TestDeviceActionTraceDoesNotRegressTerminalState(t *testing.T) {
	for _, terminal := range []xiaozhi.MCPActionStatus{
		xiaozhi.MCPActionAccepted, xiaozhi.MCPActionRejected, xiaozhi.MCPActionUnknown,
	} {
		var store deviceTraceStore
		now := time.Unix(100, 0)
		store.beginActions(deviceTraceKey{deviceID: 1, sessionID: traceSessionA, turn: 1})
		receipt := xiaozhi.MCPActionReceipt{ID: 1, Turn: 1, Reference: traceActionRef, Status: terminal}
		store.recordAction(1, traceSessionA, receipt, now)
		receipt.Status = xiaozhi.MCPActionSent
		store.recordAction(1, traceSessionA, receipt, now.Add(time.Millisecond))
		store.add(DeviceTrace{DeviceID: 1, SessionID: traceSessionA, Turn: 1})
		got := store.list(1)[0].Actions
		if len(got) != 1 || got[0].Status != terminal || got[0].UpdatedAt != now {
			t.Fatalf("terminal=%s got=%v", terminal, got)
		}
	}
}

func TestDeviceActionTraceBoundsAndDoesNotRestoreEvictedTurn(t *testing.T) {
	var store deviceTraceStore
	now := time.Unix(100, 0)
	store.beginActions(deviceTraceKey{deviceID: 1, sessionID: traceSessionA, turn: 1})
	receipt := xiaozhi.MCPActionReceipt{Turn: 1, Reference: traceActionRef, Status: xiaozhi.MCPActionSent}
	for i := range maxTraceActions + 2 {
		receipt.ID = uint32(i + 1)
		store.recordAction(1, traceSessionA, receipt, now)
	}
	store.add(DeviceTrace{DeviceID: 1, SessionID: traceSessionA, Turn: 1})
	if len(store.list(1)[0].Actions) != maxTraceActions || len(store.active) != 0 {
		t.Fatal("action retention or active lifecycle not bounded")
	}
	for turn := uint64(2); turn <= maxTracesPerDevice+1; turn++ {
		store.add(DeviceTrace{DeviceID: 1, SessionID: traceSessionA, Turn: turn})
	}
	store.recordAction(1, traceSessionA, receipt, now)
	if len(store.list(1)) != maxTracesPerDevice || len(store.active) != 0 {
		t.Fatal("late receipt recreated an evicted turn")
	}
}
