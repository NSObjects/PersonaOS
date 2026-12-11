package xiaozhi

import (
	"context"
	"errors"
	"sync"
)

// ErrTurnUnavailable indicates a closed connection or an already active turn.
var ErrTurnUnavailable = errors.New("device turn unavailable")

// Turn is a connection-local execution lease, not an administrator session.
// Its context is canceled before the lease is released on abort or disconnect.
type Turn struct {
	number uint64
	ctx    context.Context
	cancel context.CancelFunc
}

// Number is a server-side generation; it is not added to firmware messages.
func (t *Turn) Number() uint64 { return t.number }

// Context is used by downstream ASR, Agent and TTS work for this turn.
func (t *Turn) Context() context.Context { return t.ctx }

// Turns owns one active execution lease per hardware connection.
// The zero value is ready to use. Conversation history stays in the Agent layer.
type Turns struct {
	mu     sync.Mutex
	next   uint64
	active *Turn
	closed bool
}

// Begin reserves the next turn; concurrent starts do not replace an active turn.
func (s *Turns) Begin(ctx context.Context) (*Turn, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.active != nil || ctx == nil || ctx.Err() != nil {
		return nil, ErrTurnUnavailable
	}
	s.next++
	turnCtx, cancel := context.WithCancel(ctx)
	s.active = &Turn{number: s.next, ctx: turnCtx, cancel: cancel}
	return s.active, nil
}

// Finish releases only the specified active lease; late completion cannot
// release a newer turn.
func (s *Turns) Finish(turn *Turn) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if turn == nil || s.active != turn {
		return false
	}
	s.release()
	return true
}

// Abort cancels and invalidates the current lease and returns its number, or zero.
func (s *Turns) Abort() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active == nil {
		return 0
	}
	number := s.active.number
	s.release()
	return number
}

// Close prevents further turns and cancels any active work.
func (s *Turns) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	s.release()
}

func (s *Turns) release() {
	if s.active != nil {
		s.active.cancel()
		s.active = nil
	}
}

// Emit serializes a bounded transport write with turn cancellation. The
// callback must enforce a short write deadline and must not reenter Turns.
// A late producer cannot send audio after Abort or Finish has returned.
func (s *Turns) Emit(turn *Turn, write func() error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if turn == nil || s.active != turn || turn.ctx.Err() != nil || write == nil {
		return context.Canceled
	}
	return write()
}

// HasActive reports whether a reply still owns the connection.
func (s *Turns) HasActive() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.active != nil
}

// IsActive reports whether a read-loop capture still owns the current turn.
func (s *Turns) IsActive(turn *Turn) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return turn != nil && s.active == turn && turn.ctx.Err() == nil
}

// FinishWith writes the terminal event and releases its generation under the
// same lock. A new listen/start cannot race the completion of the old turn.
func (s *Turns) FinishWith(turn *Turn, write func() error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if turn == nil || s.active != turn || turn.ctx.Err() != nil || write == nil {
		return context.Canceled
	}
	defer s.release()
	return write()
}

// LastNumber returns the most recently allocated turn generation, including
// completed or aborted turns. A conversation boundary can use it as a floor.
func (s *Turns) LastNumber() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.next
}
