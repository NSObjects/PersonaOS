package devicehttp

import (
	"context"
	"fmt"
	"sync"
	"time"
)

var errDeviceReplyIdle = fmt.Errorf("device reply made no progress: %w", context.DeadlineExceeded)

// watchReplyIdle cancels the provider stream after a gap in model, TTS or
// downlink progress. The reply owns the timer and joins it via stop.
func watchReplyIdle(ctx context.Context, idle time.Duration) (streamCtx context.Context, progress, stop func()) {
	streamCtx, cancel := context.WithCancelCause(ctx)
	deadline := time.Now().Add(idle)
	var mu sync.Mutex
	timer := time.NewTimer(idle)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer timer.Stop()
		for {
			select {
			case <-streamCtx.Done():
				return
			case <-timer.C:
				mu.Lock()
				remaining := time.Until(deadline)
				if remaining <= 0 {
					cancel(errDeviceReplyIdle)
					mu.Unlock()
					return
				}
				mu.Unlock()
				timer.Reset(remaining)
			}
		}
	}()
	return streamCtx, func() {
			mu.Lock()
			deadline = time.Now().Add(idle)
			mu.Unlock()
		}, func() {
			cancel(nil)
			<-done
		}
}
