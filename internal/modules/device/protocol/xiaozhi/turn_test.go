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
	turns.Abort()
	turns.Abort()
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
