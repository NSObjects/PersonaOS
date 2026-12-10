package agentdemohttp

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"sync/atomic"
	"time"

	"github.com/NSObjects/go-speech/audio"
	"github.com/labstack/echo/v5"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/usecase"
)

const streamReplyPreview = "reply_preview"

type trajectoryFrame struct {
	Type  string                    `json:"type"`
	Event *usecase.ExecutionEvent   `json:"event,omitempty"`
	MIME  string                    `json:"mime,omitempty"`
	Text  string                    `json:"text,omitempty"`
	Audio []byte                    `json:"audio,omitempty"`
	Reply *usecase.ChatOutput       `json:"reply,omitempty"`
	Error *usecase.ExecutionFailure `json:"error,omitempty"`
	ack   chan error
}

type trajectoryResult struct {
	out usecase.ChatOutput
	err error
}

func (h *Handler) streamTrajectory(c *echo.Context, in usecase.ChatInput) error {
	voice := c.QueryParam("voice") == "1"
	turn, err := h.sessions.Begin(c.Request().Context(), in)
	if err != nil {
		return err
	}
	return writeDeliveredTrajectory(c.Request().Context(), c.Response(), func(ctx context.Context, emit func(audio.Chunk) error, _ func(trajectoryFrame) error, deliver func(usecase.ChatOutput) error) (usecase.ChatOutput, error) {
		return runDeliveredSession(ctx, turn, func(runCtx context.Context, input usecase.ChatInput) (usecase.ChatOutput, error) {
			if voice {
				return h.voice.StreamReply(runCtx, h.chat, input, emit)
			}
			return h.chat.Chat(runCtx, input)
		}, deliver)
	})
}

// runDeliveredSession shares the terminal acknowledgement used by the live
// voice transport. Do not commit server-owned history before the final frame.
func runDeliveredSession(ctx context.Context, turn *usecase.ConversationTurn, run func(context.Context, usecase.ChatInput) (usecase.ChatOutput, error), deliver func(usecase.ChatOutput) error) (usecase.ChatOutput, error) {
	var result usecase.ChatOutput
	return turn.RunWithDelivery(ctx, func(runCtx context.Context, in usecase.ChatInput) (usecase.ChatOutput, error) {
		var err error
		result, err = run(runCtx, in)
		return result, err
	}, func() error {
		return deliver(result)
	})
}

func writeTrajectory(ctx context.Context, w http.ResponseWriter, run func(context.Context, func(audio.Chunk) error) (usecase.ChatOutput, error)) error {
	return writeDeliveredTrajectory(ctx, w, func(ctx context.Context, audio func(audio.Chunk) error, _ func(trajectoryFrame) error, _ func(usecase.ChatOutput) error) (usecase.ChatOutput, error) {
		return run(ctx, audio)
	})
}

func writeDeliveredTrajectory(ctx context.Context, w http.ResponseWriter, run func(context.Context, func(audio.Chunk) error, func(trajectoryFrame) error, func(usecase.ChatOutput) error) (usecase.ChatOutput, error)) error {
	w.Header().Set("Content-Type", voiceStreamMIME)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	encoder := json.NewEncoder(w)
	controller := http.NewResponseController(w)
	write := func(frame trajectoryFrame) error {
		if err := encoder.Encode(frame); err != nil {
			return err
		}
		return controller.Flush()
	}
	return runTrajectoryFrames(ctx, write, run)
}

func runTrajectoryFrames(ctx context.Context, write func(trajectoryFrame) error, run func(context.Context, func(audio.Chunk) error, func(trajectoryFrame) error, func(usecase.ChatOutput) error) (usecase.ChatOutput, error)) error {
	ctx, cancel := context.WithCancel(ctx)
	frames := make(chan trajectoryFrame, 128)
	var dropped atomic.Bool
	ctx = observeTrajectory(ctx, frames, &dropped)
	done := make(chan trajectoryResult, 1)
	finished := make(chan struct{})
	writerDone := make(chan struct{})
	defer func() {
		close(writerDone)
		cancel()
		<-finished
	}()
	emit := func(frame trajectoryFrame) error {
		select {
		case frames <- frame:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	deliver := func(out usecase.ChatOutput) error {
		ack := make(chan error, 1)
		if err := emit(trajectoryFrame{Type: streamEventDone, Reply: &out, ack: ack}); err != nil {
			return err
		}
		select {
		case err := <-ack:
			return err
		case <-writerDone:
			// A completed write wins over a concurrent peer disconnect.
			select {
			case err := <-ack:
				return err
			default:
				return context.Canceled
			}
		}
	}
	go func() {
		defer close(finished)
		out, err := run(ctx, func(chunk audio.Chunk) error {
			return emit(trajectoryFrame{Type: streamEventAudio, MIME: usecase.AudioMIME(chunk.Format), Audio: slices.Clone(chunk.Data)})
		}, emit, deliver)
		done <- trajectoryResult{out: out, err: err}
	}()
	return pumpTrajectory(ctx, frames, done, write, &dropped)
}

func pumpTrajectory(ctx context.Context, frames <-chan trajectoryFrame, done <-chan trajectoryResult, write func(trajectoryFrame) error, dropped *atomic.Bool) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case frame := <-frames:
			if frame.ack != nil {
				err := writeTerminalTrajectory(write, frame, dropped.Load())
				frame.ack <- err
				if err != nil {
					return err
				}
				// The worker is now only committing its terminal session state.
				return (<-done).err
			}
			if err := write(frame); err != nil {
				return err
			}
		case result := <-done:
			return finishTrajectory(frames, write, result, dropped.Load())
		}
	}
}

func writeTerminalTrajectory(write func(trajectoryFrame) error, frame trajectoryFrame, dropped bool) error {
	if dropped {
		if err := write(trajectoryFrame{Type: "trace_gap"}); err != nil {
			return err
		}
	}
	return write(frame)
}

func observeTrajectory(ctx context.Context, frames chan<- trajectoryFrame, dropped *atomic.Bool) context.Context {
	ctx = usecase.WithExecutionObserver(ctx, func(event usecase.ExecutionEvent) {
		select {
		case frames <- trajectoryFrame{Type: "trace", Event: &event}:
		default:
			dropped.Store(true)
		}
	})
	return usecase.WithReplyObserver(ctx, func(preview string) {
		select {
		case frames <- trajectoryFrame{Type: streamReplyPreview, Text: preview}:
		default:
			dropped.Store(true)
		}
	})
}

func finishTrajectory(frames <-chan trajectoryFrame, write func(trajectoryFrame) error, result trajectoryResult, dropped bool) error {
	for {
		select {
		case frame := <-frames:
			if err := write(frame); err != nil {
				return err
			}
		default:
			if dropped {
				if err := write(trajectoryFrame{Type: "trace_gap"}); err != nil {
					return err
				}
			}
			if result.err != nil {
				failure := usecase.DescribeExecutionFailure(result.err, "", "turn")
				usecase.LogExecutionFailure(failure, result.err)
				return write(trajectoryFrame{Type: streamEventError, Error: failure, Event: &usecase.ExecutionEvent{
					Kind: "turn", Name: "Turn failure", Phase: "end", TimeMS: time.Now().UnixMilli(),
					Error: failure.Message, Failure: failure,
				}})
			}
			return write(trajectoryFrame{Type: streamEventDone, Reply: &result.out})
		}
	}
}
