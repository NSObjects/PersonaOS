package usecase

import (
	"context"
	"strings"
	"time"
)

type replyObserverKey struct{}

type spokenTextObserverKey struct{}

type speechStartKey struct{}

// WithSpeechStart registers an optional transport hook before the first TTS text submission.
// A failed hook prevents text submission. It must not start synthesis itself.
func WithSpeechStart(ctx context.Context, start func() error) context.Context {
	return context.WithValue(ctx, speechStartKey{}, start)
}

// NotifySpeechStart prepares the transport for speech, when configured.
func NotifySpeechStart(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if start, ok := ctx.Value(speechStartKey{}).(func() error); ok && start != nil {
		return start()
	}
	return nil
}

// WithSpokenTextObserver reports each text fragment sent to the speech synthesizer.
func WithSpokenTextObserver(ctx context.Context, emit func(string)) context.Context {
	return context.WithValue(ctx, spokenTextObserverKey{}, emit)
}

func spokenTextObserverFrom(ctx context.Context) func(string) {
	emit, ok := ctx.Value(spokenTextObserverKey{}).(func(string))
	if !ok {
		return nil
	}
	return emit
}

// WithReplyObserver receives bounded cumulative previews of assistant text.
// The terminal ChatOutput remains authoritative, including after dropped frames.
func WithReplyObserver(ctx context.Context, emit func(string)) context.Context {
	return context.WithValue(ctx, replyObserverKey{}, emit)
}

func replyObserverFrom(ctx context.Context) func(string) {
	emit, ok := ctx.Value(replyObserverKey{}).(func(string))
	if !ok {
		return nil
	}
	return emit
}

// observeReplyText enables streaming for text-only sessions and tees voice
// increments without changing the text delivered to synthesis.
func observeReplyText(ctx context.Context, next func(string) error) func(string) error {
	emit := replyObserverFrom(ctx)
	if emit == nil {
		return next
	}
	var preview strings.Builder
	var last time.Time
	return func(delta string) error {
		if preview.Len() < 16384 {
			preview.WriteString(boundedDetail(delta))
			now := time.Now()
			if strings.TrimSpace(preview.String()) != "" && (last.IsZero() || now.Sub(last) >= 50*time.Millisecond) {
				emit(boundedDetail(preview.String()))
				last = now
			}
		}
		if next != nil {
			return next(delta)
		}
		return nil
	}
}
