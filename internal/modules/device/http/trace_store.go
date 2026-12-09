package devicehttp

import (
	"slices"
	"sync"
	"time"

	agent "github.com/NSObjects/PersonaOS/internal/modules/agentdemo/usecase"
	"github.com/NSObjects/PersonaOS/internal/modules/device/protocol/xiaozhi"
)

const (
	maxStoredDeviceTraces = 64
	maxTracesPerDevice    = 8
)

// DeviceTrace is a bounded, redacted completed device turn.
type DeviceTrace struct {
	RequestID       string                `json:"request_id"`
	SessionID       string                `json:"session_id"`
	DeviceID        int64                 `json:"device_id"`
	DeviceTypeID    int64                 `json:"device_type_id"`
	Turn            uint64                `json:"turn"`
	Mode            xiaozhi.ListeningMode `json:"mode"`
	Stage           string                `json:"stage"`
	StartedAt       time.Time             `json:"started_at"`
	DurationMS      int64                 `json:"duration_ms"`
	FirstDownlinkMS int64                 `json:"first_downlink_ms"`
	DownlinkPackets int                   `json:"downlink_packets"`
	DownlinkStarves int                   `json:"downlink_starves"`
	// DownlinkStarveMaxMS is the longest provider gap between downlink packets.
	// Gaps approaching the firmware buffer (about 1200ms) are audible stutter.
	DownlinkStarveMaxMS int64                   `json:"downlink_starve_max_ms"`
	DroppedEvents       int                     `json:"dropped_events"`
	Events              []agent.ExecutionEvent  `json:"events"`
	Failure             *agent.ExecutionFailure `json:"failure,omitempty"`
	Controls            []DeviceControlTrace    `json:"controls,omitempty"`
	Actions             []DeviceActionTrace     `json:"actions,omitempty"`
}

type deviceTraceStore struct {
	mu     sync.Mutex
	recent []DeviceTrace
	active map[deviceTraceKey][]DeviceControlTrace
}

// add takes ownership of an immutable completed trace.
func (s *deviceTraceStore) add(trace DeviceTrace) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := deviceTraceKey{deviceID: trace.DeviceID, sessionID: trace.SessionID, turn: trace.Turn}
	trace.Controls = s.active[key]
	trace.Actions = nil // Derived only at the read boundary.
	delete(s.active, key)
	s.recent = append(s.recent, trace)
	count := 0
	for i := len(s.recent) - 1; i >= 0; i-- {
		if s.recent[i].DeviceID != trace.DeviceID {
			continue
		}
		count++
		if count > maxTracesPerDevice {
			s.recent = slices.Delete(s.recent, i, i+1)
		}
	}
	if len(s.recent) > maxStoredDeviceTraces {
		s.recent = slices.Delete(s.recent, 0, len(s.recent)-maxStoredDeviceTraces)
	}
}

func (s *deviceTraceStore) list(id int64) []DeviceTrace {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]DeviceTrace, 0, maxTracesPerDevice)
	for i := len(s.recent) - 1; i >= 0; i-- {
		if s.recent[i].DeviceID == id {
			trace := s.recent[i]
			trace.Controls = slices.Clone(trace.Controls)
			trace.Actions = actionTraceProjection(trace.Controls)
			out = append(out, trace)
		}
	}
	return out
}
