// Package vision owns ephemeral camera frames for one authorized device session.
package vision

import (
	"bytes"
	"errors"
	"sync"
	"time"

	catalog "github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
)

// Frame upload limits apply before decoding.
const (
	MaxFrameBytes = 512 * 1024
	MaxWidth      = 640
	MaxHeight     = 480
)

var (
	// ErrStale identifies a closed session, stale revision or sequence.
	ErrStale = errors.New("stale vision session or frame")
	// ErrDisabled indicates that the current policy forbids capture.
	ErrDisabled = errors.New("vision disabled")
	// ErrBusy indicates that the session already owns an in-flight upload.
	ErrBusy = errors.New("vision upload in progress")
	// ErrNoFrame indicates that no current, fresh image is available.
	ErrNoFrame = errors.New("no fresh vision frame")
	// ErrFrameTooLarge indicates that the JPEG exceeds the byte budget.
	ErrFrameTooLarge = errors.New("vision frame too large")
	// ErrInvalidJPEG indicates an invalid or unsupported JPEG.
	ErrInvalidJPEG = errors.New("invalid vision JPEG")
)

// Frame is a snapshot of a single image. Latest returns an independent copy
// so consumers cannot mutate the stored image. ReceivedAt is server time.
type Frame struct {
	DeviceID   int64
	SessionID  string
	Revision   uint64
	Sequence   uint64
	ReceivedAt time.Time
	Width      int
	Height     int
	JPEG       []byte
}

// Session belongs to one negotiated device connection, never a device ID
// alone. Its owner must close it on connection retirement/revocation and
// synchronize published policy changes with authorization before use.
type Session struct {
	mu        sync.Mutex
	deviceID  int64
	sessionID string
	closed    bool
	revision  uint64
	policy    catalog.VisionConfig
	lastSeq   uint64
	status    FrameStatus
	pending   *Upload
	frame     *Frame
}

// NewSession starts disabled; only an authoritative published policy can
// enable uploads. A retired session must never be reused on reconnect.
func NewSession(deviceID int64, sessionID string) *Session {
	return &Session{deviceID: deviceID, sessionID: sessionID}
}

// Configure installs an authoritative published policy. Repeated delivery of
// the same revision is harmless. A revision change clears the previous image
// but retains the session-wide sequence watermark and in-flight slot.
func (s *Session) Configure(revision uint64, policy catalog.VisionConfig) error {
	normalized, err := policy.Normalize()
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || revision == 0 || revision < s.revision {
		return ErrStale
	}
	if revision == s.revision {
		if normalized != s.policy {
			return ErrStale
		}
		return nil
	}
	s.status = FrameStatus{}
	s.revision = revision
	s.policy = normalized
	s.frame = nil
	return nil
}

// Close revokes the session permanently and immediately drops the image.
func (s *Session) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	s.pending = nil
	s.frame = nil
}

// Upload is an opaque, single-use reservation. The caller must Release it on
// every exit path, including canceled or malformed HTTP bodies.
type Upload struct {
	owner    *Session
	revision uint64
	sequence uint64
}

// BeginUpload reserves the slot before the HTTP handler reads or decodes the
// body. Callers authenticate the device and resolve its live session first.
func (s *Session) BeginUpload(sessionID string, revision, sequence uint64) (*Upload, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkPolicy(sessionID, revision); err != nil {
		return nil, err
	}
	if sequence == 0 || sequence <= s.lastSeq {
		return nil, ErrStale
	}
	if s.pending != nil {
		return nil, ErrBusy
	}
	upload := &Upload{owner: s, revision: revision, sequence: sequence}
	s.pending = upload
	return upload, nil
}

func (s *Session) checkPolicy(sessionID string, revision uint64) error {
	if s.closed || s.deviceID <= 0 || s.sessionID == "" || sessionID != s.sessionID ||
		revision == 0 || revision != s.revision {
		return ErrStale
	}
	if !s.policy.Enabled {
		return ErrDisabled
	}
	return nil
}

// Release frees only this reservation. A late release cannot free a newer one.
func (u *Upload) Release() {
	s := u.owner
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pending == u {
		s.pending = nil
	}
}

// Commit validates and copies the JPEG outside the session lock, then checks
// the reservation and policy again before publishing. The caller must not
// concurrently mutate data while Commit reads it. receivedAt is server time.
func (u *Upload) Commit(data []byte, receivedAt time.Time) error {
	return u.CommitGuarded(data, receivedAt, nil)
}

// CommitGuarded validates and copies the JPEG before entering the caller's
// authority guard. The guard must invoke commit synchronously at most once
// while its authorization remains valid; it must not retain the callback.
// The local revision and reservation fence still applies.
func (u *Upload) CommitGuarded(data []byte, receivedAt time.Time, guard func(commit func() error) error) error {
	defer u.Release()
	width, height, err := validateJPEG(data)
	if err != nil {
		return err
	}
	s := u.owner
	frame := &Frame{
		DeviceID: s.deviceID, SessionID: s.sessionID, Revision: u.revision,
		Sequence: u.sequence, ReceivedAt: receivedAt, Width: width, Height: height,
		JPEG: bytes.Clone(data),
	}
	commit := func() error { return u.commitFrame(frame) }
	if guard != nil {
		return guard(commit)
	}
	return commit()
}

func (u *Upload) commitFrame(frame *Frame) error {
	s := u.owner
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pending != u || frame.ReceivedAt.IsZero() || u.sequence <= s.lastSeq {
		return ErrStale
	}
	if err := s.checkPolicy(s.sessionID, u.revision); err != nil {
		return err
	}
	s.lastSeq = u.sequence
	s.status.Accepted++
	s.status.Sequence = frame.Sequence
	s.status.ReceivedAt = frame.ReceivedAt
	s.status.Width = frame.Width
	s.status.Height = frame.Height
	s.status.Bytes = len(frame.JPEG)
	s.frame = frame
	return nil
}

// Latest checks the current policy and TTL on every read. The returned image
// is detached; an eventual model invocation still needs its own turn fence.
func (s *Session) Latest(sessionID string, revision uint64, now time.Time) (Frame, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkPolicy(sessionID, revision); err != nil {
		return Frame{}, err
	}
	s.prune(now)
	if s.frame == nil {
		return Frame{}, ErrNoFrame
	}
	frame := *s.frame
	frame.JPEG = bytes.Clone(frame.JPEG)
	return frame, nil
}

// Prune releases an expired frame without resetting replay protection. The
// connection runtime should call this periodically even without image readers.
func (s *Session) Prune(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prune(now)
}

func (s *Session) prune(now time.Time) {
	if s.frame == nil {
		return
	}
	ttl := FrameTTL(s.policy.EffectiveIntervalMS())
	if !now.Before(s.frame.ReceivedAt.Add(ttl)) {
		s.frame = nil
	}
}

// FrameStatus contains metadata only, never image bytes.
type FrameStatus struct {
	Rejected   uint64    `json:"rejected"`
	LastError  int       `json:"last_error,omitempty"`
	Accepted   uint64    `json:"accepted"`
	Fresh      bool      `json:"fresh"`
	Sequence   uint64    `json:"sequence,omitempty"`
	ReceivedAt time.Time `json:"received_at,omitzero"`
	Width      int       `json:"width,omitempty"`
	Height     int       `json:"height,omitempty"`
	Bytes      int       `json:"bytes,omitempty"`
}

// Inspect returns current-revision metadata without cloning JPEG data.
func (s *Session) Inspect(sessionID string, revision uint64, now time.Time) (FrameStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkPolicy(sessionID, revision); err != nil {
		return FrameStatus{}, err
	}
	s.prune(now)
	status := s.status
	status.Fresh = s.frame != nil
	return status, nil
}

// FrameTTL applies equally to the latest upload and a turn's pinned copy.
func FrameTTL(intervalMS int) time.Duration {
	return max(3*time.Second, 2*time.Duration(intervalMS)*time.Millisecond+time.Second)
}

// RecordRejection counts authenticated attempts on this revision only. Store
// the HTTP status, never a provider error, credential or device-supplied text.
func (s *Session) RecordRejection(revision uint64, status int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed && revision == s.revision {
		s.status.Rejected++
		s.status.LastError = status
	}
}
