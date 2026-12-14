package vision

import (
	"errors"
	"testing"
	"time"

	catalog "github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
	"github.com/NSObjects/PersonaOS/internal/modules/device/protocol/xiaozhi"
)

const syncTestSession = "sync-session"

func newSyncFixture(t *testing.T) *ConfigSync {
	t.Helper()
	s, err := NewConfigSync(syncTestSession, "wss://persona.example/api/device/ws")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func updateSync(t *testing.T, s *ConfigSync, revision uint64, enabled bool) {
	t.Helper()
	if err := s.Update(revision, catalog.VisionConfig{Enabled: enabled}); err != nil {
		t.Fatal(err)
	}
}

func syncAck(revision uint64, status string) xiaozhi.SessionControl {
	return xiaozhi.SessionControl{
		Type: xiaozhi.SessionVision, State: xiaozhi.SessionAck,
		SessionID: syncTestSession, Revision: revision, Status: status,
	}
}

func TestConfigSyncBoundedRetryAndLateAck(t *testing.T) {
	s := newSyncFixture(t)
	now := time.Unix(1000, 0)
	if _, ok := s.Next(now); ok {
		t.Fatal("unconfigured session sent a message")
	}
	updateSync(t, s, 1, true)
	if s.Ack(syncAck(1, xiaozhi.VisionRunning)) {
		t.Fatal("unsent revision accepted ACK")
	}
	for i := 1; i <= MaxConfigAttempts; i++ {
		msg, ok := s.Next(now)
		if !ok || msg.Revision != 1 || !msg.Enabled || msg.IntervalMS != catalog.DefaultVisionIntervalMS ||
			msg.UploadURL != "https://persona.example/api/device/vision/frame" {
			t.Fatalf("attempt %d: %+v, %v", i, msg, ok)
		}
		if _, ok := s.Next(now.Add(ConfigAckTimeout - time.Millisecond)); ok {
			t.Fatal("retried before deadline")
		}
		now = now.Add(ConfigAckTimeout)
	}
	if _, ok := s.Next(now); ok || s.Snapshot().Status != SyncUnconfirmed {
		t.Fatal("retry budget not enforced")
	}
	updateSync(t, s, 1, true)
	if _, ok := s.Next(now); ok {
		t.Fatal("duplicate publication reset retry budget")
	}
	if !s.Ack(syncAck(1, xiaozhi.VisionRunning)) || s.Snapshot().Status != SyncRunning {
		t.Fatal("current late ACK did not confirm policy")
	}
}

func TestConfigSyncNewRevisionFencesOldAck(t *testing.T) {
	s := newSyncFixture(t)
	now := time.Unix(1000, 0)
	updateSync(t, s, 1, true)
	if _, ok := s.Next(now); !ok {
		t.Fatal("missing enable")
	}
	updateSync(t, s, 2, false)
	if s.Ack(syncAck(1, xiaozhi.VisionRunning)) || s.Ack(syncAck(2, xiaozhi.VisionStopped)) {
		t.Fatal("stale or unsent ACK accepted")
	}
	msg, ok := s.Next(now)
	if !ok || msg.Enabled || msg.Revision != 2 || msg.IntervalMS != catalog.DefaultVisionIntervalMS {
		t.Fatalf("disable config: %+v, %v", msg, ok)
	}
	foreign := syncAck(2, xiaozhi.VisionStopped)
	foreign.SessionID = "another-session"
	for _, ack := range []xiaozhi.SessionControl{foreign, syncAck(3, xiaozhi.VisionStopped), syncAck(2, xiaozhi.VisionRunning)} {
		if s.Ack(ack) {
			t.Fatalf("invalid ACK accepted: %+v", ack)
		}
	}
	if !s.Ack(syncAck(2, xiaozhi.VisionStopped)) || s.Snapshot().Status != SyncStopped {
		t.Fatal("disable not confirmed")
	}
	if _, ok := s.Next(now.Add(time.Minute)); ok {
		t.Fatal("confirmed config retried")
	}
	if err := s.Update(1, catalog.VisionConfig{Enabled: true}); !errors.Is(err, ErrStaleSyncConfig) {
		t.Fatalf("old desired revision error: %v", err)
	}
	if err := s.Update(2, catalog.VisionConfig{Enabled: true}); !errors.Is(err, ErrStaleSyncConfig) {
		t.Fatalf("conflicting desired revision error: %v", err)
	}
}

func TestConfigSyncExplicitErrorStopsRetry(t *testing.T) {
	s := newSyncFixture(t)
	updateSync(t, s, 1, true)
	now := time.Unix(1000, 0)
	if _, ok := s.Next(now); !ok {
		t.Fatal("missing config")
	}
	msg := syncAck(1, xiaozhi.VisionError)
	msg.Reason = "camera unavailable"
	if !s.Ack(msg) || s.Snapshot().Status != SyncError || s.Snapshot().Reason != msg.Reason {
		t.Fatal("device error not retained")
	}
	if s.Ack(syncAck(1, xiaozhi.VisionRunning)) {
		t.Fatal("conflicting terminal ACK accepted")
	}
	if _, ok := s.Next(now.Add(time.Minute)); ok {
		t.Fatal("terminal failure retried")
	}
	updateSync(t, s, 2, true)
	if _, ok := s.Next(now); !ok || s.Snapshot().Reason != "" {
		t.Fatal("new revision did not reset error")
	}
}

func TestConfigSyncRunningCanFailUntilNewRevision(t *testing.T) {
	s := newSyncFixture(t)
	updateSync(t, s, 1, true)
	now := time.Unix(1000, 0)
	if _, ok := s.Next(now); !ok || !s.Ack(syncAck(1, xiaozhi.VisionRunning)) {
		t.Fatal("got unconfirmed config, want running")
	}
	if !s.Ack(syncAck(1, xiaozhi.VisionError)) || s.Snapshot().Status != SyncError {
		t.Fatalf("after capture failure got %v, want error", s.Snapshot().Status)
	}
	if s.Ack(syncAck(1, xiaozhi.VisionRunning)) {
		t.Fatal("got accepted late running ACK, want rejection")
	}
	updateSync(t, s, 2, true)
	if _, ok := s.Next(now); !ok || !s.Ack(syncAck(2, xiaozhi.VisionRunning)) || s.Ack(syncAck(1, xiaozhi.VisionError)) {
		t.Fatalf("got %v, want new revision running and stale failure rejected", s.Snapshot())
	}
}
