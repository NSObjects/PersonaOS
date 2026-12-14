package vision

import (
	"errors"
	"sync"
	"time"

	catalog "github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
	"github.com/NSObjects/PersonaOS/internal/modules/device/protocol/xiaozhi"
)

// Configuration delivery waits three seconds per attempt, including the
// initial send. A late ACK for the current revision can still confirm it.
const (
	ConfigAckTimeout  = 3 * time.Second
	MaxConfigAttempts = 3
)

// ErrInvalidSyncConfig indicates invalid trusted connection or policy data.
var ErrInvalidSyncConfig = errors.New("invalid vision sync configuration")

// ErrStaleSyncConfig indicates a stale or conflicting desired revision.
var ErrStaleSyncConfig = errors.New("stale vision sync configuration")

// SyncStatus describes delivery of the desired policy, not image freshness.
type SyncStatus string

// Configuration synchronization states.
const (
	SyncUnconfigured SyncStatus = "unconfigured"
	SyncPending      SyncStatus = "pending"
	SyncRunning      SyncStatus = "running"
	SyncStopped      SyncStatus = "stopped"
	SyncError        SyncStatus = "error"
	SyncUnconfirmed  SyncStatus = "unconfirmed"
)

// SyncSnapshot is detached from the mutable synchronization state.
type SyncSnapshot struct {
	Config   xiaozhi.VisionConfigMessage
	Status   SyncStatus
	Attempts int
	Reason   string
}

// ConfigSync tracks one negotiated session's desired policy and ACKs.
// Authorization and frame invalidation are owned by the connection runtime,
// not by the ACK. One sender should call Next and perform network writes;
// no lock is held across a write.
type ConfigSync struct {
	mu       sync.Mutex
	id       string
	url      string
	snapshot SyncSnapshot
	deadline time.Time
}

// NewConfigSync uses the deployment's trusted WebSocket URL, never a request
// Host header or an upload URL supplied by the firmware.
func NewConfigSync(sessionID, websocketURL string) (*ConfigSync, error) {
	if sessionID == "" {
		return nil, ErrInvalidSyncConfig
	}
	uploadURL, err := UploadURL(websocketURL)
	if err != nil {
		return nil, err
	}
	return &ConfigSync{
		id: sessionID, url: uploadURL,
		snapshot: SyncSnapshot{Status: SyncUnconfigured},
	}, nil
}

// Update replaces the desired configuration only on a newer published
// revision. Retrying publication of the same revision must not reset ACKs.
func (s *ConfigSync) Update(revision uint64, policy catalog.VisionConfig) error {
	normalized, err := policy.Normalize()
	if err != nil || revision == 0 {
		return ErrInvalidSyncConfig
	}
	config := xiaozhi.VisionConfigMessage{
		Type: xiaozhi.SessionVision, State: xiaozhi.VisionConfigState,
		SessionID: s.id, Revision: revision, Enabled: normalized.Enabled,
		IntervalMS: normalized.EffectiveIntervalMS(), UploadURL: s.url,
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if revision < s.snapshot.Config.Revision {
		return ErrStaleSyncConfig
	}
	if revision == s.snapshot.Config.Revision {
		if config != s.snapshot.Config {
			return ErrStaleSyncConfig
		}
		return nil
	}
	s.snapshot = SyncSnapshot{Config: config, Status: SyncPending}
	s.deadline = time.Time{}
	return nil
}

// Next reserves one send attempt when due. The caller owns the write result
// and must not close the voice socket merely because configuration is
// unconfirmed. Tick after the final deadline to expose SyncUnconfirmed.
func (s *ConfigSync) Next(now time.Time) (xiaozhi.VisionConfigMessage, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.snapshot.Status != SyncPending || now.Before(s.deadline) {
		return xiaozhi.VisionConfigMessage{}, false
	}
	if s.snapshot.Attempts >= MaxConfigAttempts {
		s.snapshot.Status = SyncUnconfirmed
		return xiaozhi.VisionConfigMessage{}, false
	}
	s.snapshot.Attempts++
	s.deadline = now.Add(ConfigAckTimeout)
	return s.snapshot.Config, true
}

// Ack accepts only an acknowledgement of the current attempted revision,
// with a result consistent with desired enablement. Older, future, foreign
// and conflicting ACKs do not change state. Capture can fail after startup.
// Only a newer desired revision can recover from a terminal error.
func (s *ConfigSync) Ack(msg xiaozhi.SessionControl) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.matchesAck(msg) {
		return false
	}
	status := s.ackStatus(msg.Status)
	if status == SyncUnconfigured {
		return false
	}
	switch s.snapshot.Status {
	case SyncPending, SyncUnconfirmed, SyncRunning:
		s.snapshot.Status = status
		s.snapshot.Reason = msg.Reason
		return true
	default:
		return s.snapshot.Status == status
	}
}

func (s *ConfigSync) matchesAck(msg xiaozhi.SessionControl) bool {
	return msg.Type == xiaozhi.SessionVision && msg.State == xiaozhi.SessionAck &&
		msg.SessionID == s.id && msg.Revision == s.snapshot.Config.Revision &&
		s.snapshot.Attempts > 0 && msg.Seq == 0 && msg.RequestID == "" &&
		msg.ConversationID == "" && len(msg.Reason) <= xiaozhi.VisionReasonLimit
}

func (s *ConfigSync) ackStatus(status string) SyncStatus {
	switch {
	case status == xiaozhi.VisionError:
		return SyncError
	case status == xiaozhi.VisionRunning && s.snapshot.Config.Enabled:
		return SyncRunning
	case status == xiaozhi.VisionStopped && !s.snapshot.Config.Enabled:
		return SyncStopped
	default:
		return SyncUnconfigured
	}
}

// Snapshot reports the latest desired revision and delivery state. Running
// does not imply a fresh frame; frame status is evaluated independently.
func (s *ConfigSync) Snapshot() SyncSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snapshot
}
