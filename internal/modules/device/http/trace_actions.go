package devicehttp

import (
	"time"

	catalog "github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
	"github.com/NSObjects/PersonaOS/internal/modules/device/protocol/xiaozhi"
)

const maxTraceActions = 16

type deviceTraceKey struct {
	deviceID  int64
	sessionID string
	turn      uint64
}

// DeviceActionTrace contains only the authorized resource reference and
// transport receipt. Acceptance is not proof of physical completion.
type DeviceActionTrace struct {
	RPCID           uint32                  `json:"rpc_id"`
	Reference       string                  `json:"reference"`
	Status          xiaozhi.MCPActionStatus `json:"status"`
	FirstObservedAt time.Time               `json:"first_observed_at"`
	UpdatedAt       time.Time               `json:"updated_at"`
}

// beginActions registers only actual running turns. Completed traces remain
// in the existing bounded retention store; evicted traces are never recreated.
func (s *deviceTraceStore) beginActions(key deviceTraceKey) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active == nil {
		s.active = make(map[deviceTraceKey][]DeviceActionTrace)
	}
	s.active[key] = nil
}

func (s *deviceTraceStore) recordAction(deviceID int64, sessionID string, receipt xiaozhi.MCPActionReceipt, now time.Time) {
	if receipt.ID == 0 || !catalog.ValidDeviceSkillReference(receipt.Reference) || !validActionTraceStatus(receipt.Status) {
		return
	}
	key := deviceTraceKey{deviceID: deviceID, sessionID: sessionID, turn: receipt.Turn}
	s.mu.Lock()
	defer s.mu.Unlock()
	if actions, ok := s.active[key]; ok {
		s.active[key] = upsertActionTrace(actions, receipt, now)
		return
	}
	for i := range s.recent {
		trace := &s.recent[i]
		if trace.DeviceID == deviceID && trace.SessionID == sessionID && trace.Turn == receipt.Turn {
			trace.Actions = upsertActionTrace(trace.Actions, receipt, now)
			return
		}
	}
}

func validActionTraceStatus(status xiaozhi.MCPActionStatus) bool {
	switch status {
	case xiaozhi.MCPActionSent, xiaozhi.MCPActionAccepted, xiaozhi.MCPActionRejected, xiaozhi.MCPActionUnknown:
		return true
	default:
		return false
	}
}

func upsertActionTrace(actions []DeviceActionTrace, receipt xiaozhi.MCPActionReceipt, now time.Time) []DeviceActionTrace {
	for i := range actions {
		action := &actions[i]
		if action.RPCID != receipt.ID {
			continue
		}
		// ACK can arrive before the dispatch goroutine records sent. Never
		// regress a terminal result, or replace the reference for an RPC ID.
		if action.Reference == receipt.Reference && action.Status == xiaozhi.MCPActionSent && receipt.Status != xiaozhi.MCPActionSent {
			action.Status = receipt.Status
			action.UpdatedAt = maxTime(action.UpdatedAt, now)
		}
		return actions
	}
	if len(actions) >= maxTraceActions {
		return actions
	}
	return append(actions, DeviceActionTrace{
		RPCID: receipt.ID, Reference: receipt.Reference, Status: receipt.Status,
		FirstObservedAt: now, UpdatedAt: now,
	})
}

func maxTime(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}
