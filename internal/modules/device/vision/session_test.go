package vision

import (
	"bytes"
	"errors"
	"image"
	"image/jpeg"
	"sync"
	"testing"
	"time"

	catalog "github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
)

const testSessionID = "vision-session"

func jpegFixture(t *testing.T, width, height int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, width, height)), nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func enableSession(t *testing.T, s *Session, revision uint64, interval int) {
	t.Helper()
	if err := s.Configure(revision, catalog.VisionConfig{Enabled: true, IntervalMS: interval}); err != nil {
		t.Fatal(err)
	}
}

func beginFrame(t *testing.T, s *Session, revision, seq uint64) *Upload {
	t.Helper()
	u, err := s.BeginUpload(testSessionID, revision, seq)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(u.Release)
	return u
}

func TestLatestFrameOwnershipAndTTL(t *testing.T) {
	s := NewSession(7, testSessionID)
	enableSession(t, s, 1, 1000)
	now := time.Unix(1000, 0)
	data := jpegFixture(t, 320, 240)
	want := bytes.Clone(data)
	if err := beginFrame(t, s, 1, 1).Commit(data, now); err != nil {
		t.Fatal(err)
	}
	data[0] = 0
	frame, err := s.Latest(testSessionID, 1, now)
	if err != nil || frame.DeviceID != 7 || frame.SessionID != testSessionID ||
		frame.Sequence != 1 || frame.Revision != 1 || frame.Width != 320 ||
		frame.Height != 240 || !frame.ReceivedAt.Equal(now) || !bytes.Equal(frame.JPEG, want) {
		t.Fatalf("unexpected frame metadata or bytes: %v", err)
	}
	frame.JPEG[0] = 0
	again, err := s.Latest(testSessionID, 1, now.Add(2999*time.Millisecond))
	if err != nil || !bytes.Equal(again.JPEG, want) {
		t.Fatalf("snapshot changed: %v", err)
	}
	s.Prune(now.Add(3 * time.Second))
	if _, err := s.Latest(testSessionID, 1, now.Add(3*time.Second)); !errors.Is(err, ErrNoFrame) {
		t.Fatalf("expired frame = %v", err)
	}
	if _, err := s.BeginUpload(testSessionID, 1, 1); !errors.Is(err, ErrStale) {
		t.Fatalf("expired frame sequence replay = %v", err)
	}
}

func TestSessionRevisionAndCloseFence(t *testing.T) {
	s := NewSession(7, testSessionID)
	enableSession(t, s, 1, 1000)
	old := beginFrame(t, s, 1, 1)
	if err := s.Configure(2, catalog.VisionConfig{}); err != nil {
		t.Fatal(err)
	}
	if err := old.Commit(jpegFixture(t, 320, 240), time.Now()); !errors.Is(err, ErrStale) {
		t.Fatalf("old upload committed: %v", err)
	}
	if _, err := s.BeginUpload(testSessionID, 2, 2); !errors.Is(err, ErrDisabled) {
		t.Fatalf("disabled upload = %v", err)
	}
	enableSession(t, s, 3, 5000)
	current := beginFrame(t, s, 3, 2)
	s.Close()
	s.mu.Lock()
	pending := s.pending
	s.mu.Unlock()
	if pending != nil {
		t.Fatal("closed session retained an in-flight upload")
	}
	if err := current.Commit(jpegFixture(t, 320, 240), time.Now()); !errors.Is(err, ErrStale) {
		t.Fatalf("closed upload committed: %v", err)
	}
	if err := s.Configure(4, catalog.VisionConfig{Enabled: true}); !errors.Is(err, ErrStale) {
		t.Fatalf("closed session reenabled: %v", err)
	}
}

func TestSessionRejectsStaleConfigurationAndPreservesSequence(t *testing.T) {
	s := NewSession(7, testSessionID)
	enableSession(t, s, 2, 5000)
	data := jpegFixture(t, 480, 640)
	now := time.Unix(1000, 0)
	if err := beginFrame(t, s, 2, 5).Commit(data, now); err != nil {
		t.Fatal(err)
	}
	enableSession(t, s, 2, 5000)
	if _, err := s.Latest(testSessionID, 2, now.Add(10*time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := s.Configure(1, catalog.VisionConfig{}); !errors.Is(err, ErrStale) {
		t.Fatalf("old policy = %v", err)
	}
	if err := s.Configure(2, catalog.VisionConfig{}); !errors.Is(err, ErrStale) {
		t.Fatalf("conflicting same revision = %v", err)
	}
	enableSession(t, s, 3, 1000)
	if _, err := s.Latest(testSessionID, 3, now); !errors.Is(err, ErrNoFrame) {
		t.Fatalf("old revision frame still visible: %v", err)
	}
	if _, err := s.BeginUpload(testSessionID, 3, 5); !errors.Is(err, ErrStale) {
		t.Fatalf("sequence reset on revision: %v", err)
	}
	if _, err := s.BeginUpload("foreign", 3, 6); !errors.Is(err, ErrStale) {
		t.Fatalf("foreign session = %v", err)
	}
}

func TestSessionSingleInflightUpload(t *testing.T) {
	s := NewSession(7, testSessionID)
	enableSession(t, s, 1, 1000)
	first := beginFrame(t, s, 1, 1)
	var workers sync.WaitGroup
	for range 20 {
		workers.Go(func() {
			if _, err := s.BeginUpload(testSessionID, 1, 2); !errors.Is(err, ErrBusy) {
				t.Errorf("concurrent upload = %v", err)
			}
		})
	}
	workers.Wait()
	first.Release()
	second := beginFrame(t, s, 1, 2)
	first.Release()
	if _, err := s.BeginUpload(testSessionID, 1, 3); !errors.Is(err, ErrBusy) {
		t.Fatalf("stale release cleared new reservation: %v", err)
	}
	if err := second.Commit(jpegFixture(t, 320, 240), time.Now()); err != nil {
		t.Fatal(err)
	}
}

func TestInvalidJPEGDoesNotReplaceFrame(t *testing.T) {
	s := NewSession(7, testSessionID)
	enableSession(t, s, 1, 1000)
	now := time.Now()
	valid := jpegFixture(t, 320, 240)
	if err := beginFrame(t, s, 1, 1).Commit(valid, now); err != nil {
		t.Fatal(err)
	}
	for _, data := range [][]byte{
		[]byte("invalid"),
		valid[:len(valid)-2],
		jpegFixture(t, 641, 480),
		jpegFixture(t, 640, 481),
	} {
		if err := beginFrame(t, s, 1, 2).Commit(data, now); !errors.Is(err, ErrInvalidJPEG) {
			t.Fatalf("invalid JPEG accepted: %v", err)
		}
	}
	if err := beginFrame(t, s, 1, 2).Commit(make([]byte, MaxFrameBytes+1), now); !errors.Is(err, ErrFrameTooLarge) {
		t.Fatalf("oversized frame = %v", err)
	}
	got, err := s.Latest(testSessionID, 1, now)
	if err != nil || got.Sequence != 1 {
		t.Fatalf("invalid upload replaced prior frame: %v", err)
	}
}
