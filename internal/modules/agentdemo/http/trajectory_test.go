package agentdemohttp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"testing"

	"github.com/NSObjects/go-speech/audio"
	"github.com/google/uuid"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/usecase"
	"github.com/NSObjects/PersonaOS/internal/platform/requestctx"
)

func TestTrajectoryWritesAudioAndTerminalFrame(t *testing.T) {
	w := httptest.NewRecorder()
	err := writeTrajectory(context.Background(), w, func(_ context.Context, emit func(audio.Chunk) error) (usecase.ChatOutput, error) {
		err := emit(audio.Chunk{Format: audio.Format{Encoding: audio.EncodingOpus}, Data: []byte(socketTestOggMagic)})
		return usecase.ChatOutput{Reply: "hello"}, err
	})
	if err != nil || !w.Flushed || w.Header().Get("Content-Type") != voiceStreamMIME {
		t.Fatalf("headers=%v flushed=%t error=%v", w.Header(), w.Flushed, err)
	}
	decoder := json.NewDecoder(w.Body)
	var first, last trajectoryFrame
	if err := decoder.Decode(&first); err != nil || first.Type != streamEventAudio || string(first.Audio) != socketTestOggMagic {
		t.Fatalf("first=%+v error=%v, want audio", first, err)
	}
	if err := decoder.Decode(&last); err != nil || last.Type != streamEventDone || last.Reply == nil || last.Reply.Reply != "hello" {
		t.Fatalf("last=%+v error=%v, want terminal reply", last, err)
	}
}

func TestTrajectoryTerminalDeliveryFailureReachesTurn(t *testing.T) {
	cause := errors.New("terminal transport write failed")
	var deliveryErr error
	err := runTrajectoryFrames(t.Context(), func(frame trajectoryFrame) error {
		if frame.Type == streamEventDone {
			return cause
		}
		return nil
	}, func(_ context.Context, _ func(audio.Chunk) error, _ func(trajectoryFrame) error, deliver func(usecase.ChatOutput) error) (usecase.ChatOutput, error) {
		out := usecase.ChatOutput{Reply: "hello"}
		deliveryErr = deliver(out)
		return out, deliveryErr
	})
	if !errors.Is(err, cause) || !errors.Is(deliveryErr, cause) {
		t.Fatalf("terminal write=%v turn=%v", err, deliveryErr)
	}
}

func TestDeliveredTrajectoryCommitsHistoryOnlyAfterTerminalWrite(t *testing.T) {
	const firstReply = "first delivered reply"
	for _, failure := range []error{nil, errors.New("terminal frame rejected")} {
		registry := usecase.NewConversationSessions()
		ctx := requestctx.WithRoleID(requestctx.WithUserID(t.Context(), 3), 8)
		in := usecase.ChatInput{DeviceTypeID: 9, SessionID: uuid.NewString(), Message: "first question"}
		turn, err := registry.Begin(ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		terminalWrites := 0
		err = runTrajectoryFrames(ctx, func(frame trajectoryFrame) error {
			if frame.Type == streamEventDone {
				terminalWrites++
				if frame.Reply == nil || frame.Reply.Reply != firstReply {
					t.Fatalf("incorrect terminal reply: %+v", frame)
				}
				return failure
			}
			return nil
		}, func(runCtx context.Context, _ func(audio.Chunk) error, _ func(trajectoryFrame) error, deliver func(usecase.ChatOutput) error) (usecase.ChatOutput, error) {
			return runDeliveredSession(runCtx, turn, func(context.Context, usecase.ChatInput) (usecase.ChatOutput, error) {
				return usecase.ChatOutput{Reply: firstReply}, nil
			}, deliver)
		})
		if !errors.Is(err, failure) || terminalWrites != 1 {
			t.Fatalf("delivery err=%v writes=%d", err, terminalWrites)
		}
		assertDeliveredSessionHistory(t, ctx, registry, in, failure == nil, firstReply)
	}
}

func assertDeliveredSessionHistory(t *testing.T, ctx context.Context, registry *usecase.ConversationSessions, in usecase.ChatInput, delivered bool, reply string) {
	t.Helper()
	batch, err := registry.Read(ctx, in.SessionID, 0)
	if err != nil || len(batch.Events) == 0 {
		t.Fatalf("read session: %+v err=%v", batch, err)
	}
	last := batch.Events[len(batch.Events)-1]
	if (last.Reply != nil) != delivered {
		t.Fatalf("incorrect terminal event: %+v", last)
	}
	next, err := registry.Begin(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	_, err = next.Run(ctx, func(_ context.Context, input usecase.ChatInput) (usecase.ChatOutput, error) {
		if delivered {
			if len(input.History) != 2 || input.History[0].Content != in.Message || input.History[1].Content != reply {
				t.Fatalf("delivered exchange missing: %+v", input.History)
			}
		} else if len(input.History) != 0 {
			t.Fatalf("undelivered exchange retained: %+v", input.History)
		}
		return usecase.ChatOutput{Reply: "next reply"}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
