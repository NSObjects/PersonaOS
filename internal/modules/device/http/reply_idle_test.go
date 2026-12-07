package devicehttp

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func TestReplyIdleAllowsOngoingProgressAndCancelsAfterSilence(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, progress, stop := watchReplyIdle(t.Context(), deviceReplyIdle)
		defer stop()
		start := time.Now()
		for range 10 {
			<-time.After(deviceReplyIdle / 2)
			if err := context.Cause(ctx); err != nil {
				t.Fatalf("after %s with progress, cause = %v, want nil", time.Since(start), err)
			}
			progress()
		}
		last := time.Now()
		<-ctx.Done()
		if elapsed := time.Since(last); elapsed != deviceReplyIdle {
			t.Fatalf("idle cancellation took %s, want %s", elapsed, deviceReplyIdle)
		}
		if cause := context.Cause(ctx); !errors.Is(cause, context.DeadlineExceeded) {
			t.Fatalf("idle cancellation cause = %v, want deadline exceeded", cause)
		}
	})
}

func TestReplyIdleStopsWhenTurnIsCanceled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		parent, cancel := context.WithCancel(t.Context())
		defer cancel()
		ctx, progress, stop := watchReplyIdle(parent, deviceReplyIdle)
		defer stop()
		progress()
		cancel()
		<-ctx.Done()
		if cause := context.Cause(ctx); !errors.Is(cause, context.Canceled) {
			t.Fatalf("turn cancellation cause = %v, want canceled", cause)
		}
	})
}
