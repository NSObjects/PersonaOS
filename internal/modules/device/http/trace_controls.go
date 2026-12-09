package devicehttp

import (
	"time"

	catalog "github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
	"github.com/NSObjects/PersonaOS/internal/modules/device/protocol/xiaozhi"
)

const maxTraceControls = 16

type deviceTraceKey struct {
	deviceID  int64
	sessionID string
	turn      uint64
}

// DeviceActionTrace is the legacy action-only projection of Controls.
// Acceptance is not proof of physical completion.
type DeviceActionTrace struct {
	RPCID           uint32                  `json:"rpc_id"`
	Reference       string                  `json:"reference"`
	Status          xiaozhi.MCPActionStatus `json:"status"`
	FirstObservedAt time.Time               `json:"first_observed_at"`
	UpdatedAt       time.Time               `json:"updated_at"`
}

// DeviceControlTrace records an actual authorized transport attempt. Only
// actions have RPC IDs and asynchronous acknowledgements; expressions can
// report sent or unknown, never acceptance or rendering completion.
type DeviceControlTrace struct {
	Kind            catalog.DeviceSkillKind `json:"kind"`
	RPCID           uint32                  `json:"rpc_id,omitempty"`
	Reference       string                  `json:"reference"`
	Status          string                  `json:"status"`
	FirstObservedAt time.Time               `json:"first_observed_at"`
	UpdatedAt       time.Time               `json:"updated_at"`
}

const (
	controlSent     = string(xiaozhi.MCPActionSent)
	controlAccepted = string(xiaozhi.MCPActionAccepted)
	controlRejected = string(xiaozhi.MCPActionRejected)
	controlUnknown  = string(xiaozhi.MCPActionUnknown)
)

// beginControls registers only actual running turns. Completed traces remain
// in the bounded retention store; evicted traces are never recreated.
func (s *deviceTraceStore) beginControls(key deviceTraceKey) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active == nil {
		s.active = make(map[deviceTraceKey][]DeviceControlTrace)
	}
	s.active[key] = nil
}

func (s *deviceTraceStore) recordAction(deviceID int64, sessionID string, receipt xiaozhi.MCPActionReceipt, now time.Time) {
	s.recordControl(deviceTraceKey{deviceID: deviceID, sessionID: sessionID, turn: receipt.Turn}, DeviceControlTrace{
		Kind: catalog.DeviceSkillAction, RPCID: receipt.ID, Reference: receipt.Reference, Status: string(receipt.Status),
	}, now)
}

func (s *deviceTraceStore) recordControl(key deviceTraceKey, receipt DeviceControlTrace, now time.Time) {
	if !validControlTrace(receipt) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if controls, ok := s.active[key]; ok {
		s.active[key] = upsertControlTrace(controls, receipt, now)
		return
	}
	for i := range s.recent {
		trace := &s.recent[i]
		if trace.DeviceID == key.deviceID && trace.SessionID == key.sessionID && trace.Turn == key.turn {
			trace.Controls = upsertControlTrace(trace.Controls, receipt, now)
			return
		}
	}
}

func validControlTrace(receipt DeviceControlTrace) bool {
	kind, _, ok := catalog.ParseDeviceSkillReference(receipt.Reference)
	if !ok || kind != receipt.Kind {
		return false
	}
	switch kind {
	case catalog.DeviceSkillAction:
		return receipt.RPCID != 0 && (receipt.Status == controlSent || receipt.Status == controlAccepted ||
			receipt.Status == controlRejected || receipt.Status == controlUnknown)
	case catalog.DeviceSkillExpression:
		return receipt.RPCID == 0 && (receipt.Status == controlSent || receipt.Status == controlUnknown)
	default:
		return false
	}
}

func upsertControlTrace(controls []DeviceControlTrace, receipt DeviceControlTrace, now time.Time) []DeviceControlTrace {
	for i := range controls {
		item := &controls[i]
		if item.Kind != receipt.Kind || item.RPCID != receipt.RPCID {
			continue
		}
		// An action ACK may arrive before the dispatch worker records sent.
		// Expressions have no ACK and one attempt per turn; their first
		// transport observation is final. Neither can replace its reference.
		if item.Kind == catalog.DeviceSkillAction && item.Reference == receipt.Reference && item.Status == controlSent && receipt.Status != controlSent {
			item.Status = receipt.Status
			item.UpdatedAt = maxTime(item.UpdatedAt, now)
		}
		return controls
	}
	if len(controls) >= maxTraceControls {
		return controls
	}
	receipt.FirstObservedAt, receipt.UpdatedAt = now, now
	return append(controls, receipt)
}

// actionTraceProjection preserves existing API consumers without a second
// independently mutable store. The canonical trace is Controls.
func actionTraceProjection(controls []DeviceControlTrace) []DeviceActionTrace {
	var actions []DeviceActionTrace
	for _, item := range controls {
		if item.Kind == catalog.DeviceSkillAction {
			actions = append(actions, DeviceActionTrace{
				RPCID: item.RPCID, Reference: item.Reference, Status: xiaozhi.MCPActionStatus(item.Status),
				FirstObservedAt: item.FirstObservedAt, UpdatedAt: item.UpdatedAt,
			})
		}
	}
	return actions
}

func maxTime(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}
