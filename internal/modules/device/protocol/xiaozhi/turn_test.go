package xiaozhi

import (
	"context"
	"errors"
	"testing"
)

func TestTurnCancellationAndGeneration(t *testing.T) {
	var turns Turns
	t.Cleanup(turns.Close)
	first, err := turns.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := turns.Begin(context.Background()); !errors.Is(err, ErrTurnUnavailable) {
		t.Fatal("second active turn accepted")
	}
	if got := turns.Abort(); got != first.Number() {
		t.Fatalf("aborted turn = %d, want %d", got, first.Number())
	}
	if got := turns.Abort(); got != 0 {
		t.Fatalf("aborted idle turn = %d, want 0", got)
	}
	if !errors.Is(first.Context().Err(), context.Canceled) {
		t.Fatal("abort did not cancel active work")
	}
	second, err := turns.Begin(context.Background())
	if err != nil || second.Number() <= first.Number() {
		t.Fatalf("new generation: %v", err)
	}
	if turns.Finish(first) {
		t.Fatal("late completion released the newer turn")
	}
	if err := turns.Emit(first, func() error {
		t.Fatal("stale turn emitted")
		return nil
	}); !errors.Is(err, context.Canceled) {
		t.Fatalf("stale write: %v", err)
	}
	if err := turns.Emit(second, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	turns.Close()
	if !errors.Is(second.Context().Err(), context.Canceled) {
		t.Fatal("disconnect did not cancel active work")
	}
	if _, err := turns.Begin(context.Background()); !errors.Is(err, ErrTurnUnavailable) {
		t.Fatal("closed connection accepted a turn")
	}
}

func TestTurnFinishAndParentCancellation(t *testing.T) {
	var turns Turns
	t.Cleanup(turns.Close)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	turn, err := turns.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := turns.Emit(turn, func() error {
		t.Fatal("canceled context emitted")
		return nil
	}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled write: %v", err)
	}
	if !turns.Finish(turn) || turns.Finish(turn) {
		t.Fatal("finish is not generation scoped")
	}
}

func TestFinishWithFailureAndStaleCompletion(t *testing.T) {
	var turns Turns
	first, err := turns.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	writeErr := errors.New("terminal write failed")
	if err := turns.FinishWith(first, func() error { return writeErr }); !errors.Is(err, writeErr) {
		t.Fatalf("terminal write error lost: %v", err)
	}
	if turns.HasActive() || !errors.Is(first.Context().Err(), context.Canceled) {
		t.Fatal("failed terminal write retained the old lease")
	}
	next, err := turns.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer turns.Close()
	if err := turns.FinishWith(first, func() error {
		t.Fatal("stale terminal callback ran")
		return nil
	}); !errors.Is(err, context.Canceled) || !turns.IsActive(next) {
		t.Fatalf("stale finish affected next turn: %v", err)
	}
}
