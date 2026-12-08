package xiaozhi

import (
	"cmp"
	"slices"
)

const (
	maxRecentActionReceipts = 16
	maxRecentActionTurns    = 3
)

// rememberReceipt requires a.mu. A fast ACK can precede completion of the
// transport write. Preserve the first terminal observation and order by RPC
// ID, not arrival order. This is short-lived connection context, not a log.
func (a *MCPActions) rememberReceipt(receipt MCPActionReceipt) {
	i, found := slices.BinarySearchFunc(a.recent, receipt.ID, func(item MCPActionReceipt, id uint32) int {
		return cmp.Compare(item.ID, id)
	})
	if found {
		if a.recent[i].Status == MCPActionSent {
			a.recent[i].Status = receipt.Status
		}
		return
	}
	if len(a.recent) >= maxRecentActionReceipts && i == 0 {
		return
	}
	a.recent = slices.Insert(a.recent, i, receipt)
	if len(a.recent) > maxRecentActionReceipts {
		a.recent = slices.Delete(a.recent, 0, len(a.recent)-maxRecentActionReceipts)
	}
}

// RecentBefore returns a detached snapshot of submissions in the preceding
// few transport turns, including those whose dialogue was interrupted.
// The caller sweeps timeouts before taking the snapshot. Nothing is retried.
func (a *MCPActions) RecentBefore(turn uint64) []MCPActionReceipt {
	a.mu.Lock()
	defer a.mu.Unlock()
	var recent []MCPActionReceipt
	for _, receipt := range a.recent {
		if receipt.Turn < turn && turn-receipt.Turn <= maxRecentActionTurns {
			recent = append(recent, receipt)
		}
	}
	return recent
}
