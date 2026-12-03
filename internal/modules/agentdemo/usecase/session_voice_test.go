package usecase

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestSpeechTurnRecordsASRAndReplyInSameSession(t *testing.T) {
	registry := NewConversationSessions()
	ctx := conversationTestContext()
	in := ChatInput{SessionID: uuid.NewString(), DeviceTypeID: 9}
	turn, err := registry.BeginVoice(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := registry.BeginVoice(ctx, in); err == nil {
		t.Fatal("concurrent capture accepted")
	}
	out, err := turn.RunSpeech(ctx, SpeechTurn{
		Recognize: func(ctx context.Context) (SpeechRecognition, error) {
			stage := startExecutionStage(ctx, "asr", "capture fixture", "")
			stage.finish(streamTestMessage, nil)
			return SpeechRecognition{Text: streamTestMessage}, nil
		},
		Reply: func(ctx context.Context, in ChatInput) (ChatOutput, error) {
			if in.Message != streamTestMessage || len(in.History) != 0 {
				t.Fatalf("invalid recognized input: %+v", in)
			}
			stage := startExecutionStage(ctx, executionModel, "reply fixture", "")
			stage.finish(sessionTestReply, nil)
			return ChatOutput{Reply: sessionTestReply}, nil
		},
	})
	if err != nil || out.Reply != sessionTestReply {
		t.Fatalf("speech reply=%v err=%v", out, err)
	}
	batch, err := registry.Read(ctx, in.SessionID, 0)
	if err != nil || len(batch.Events) != 7 {
		t.Fatalf("unexpected speech events: %+v %v", batch, err)
	}
	if batch.Events[0].Type != sessionTurnStart || batch.Events[3].Type != sessionTurnInput ||
		batch.Events[3].Message != streamTestMessage || batch.Events[6].Type != sessionTurnDone {
		t.Fatalf("invalid speech lifecycle: %+v", batch)
	}
	for _, event := range batch.Events {
		if event.Turn != 1 {
			t.Fatal("ASR and reply did not share a turn")
		}
	}
}

func TestSpeechTurnCanInterruptDuringASR(t *testing.T) {
	registry := NewConversationSessions()
	ctx, cancel := context.WithTimeout(conversationTestContext(), 3*time.Second)
	defer cancel()
	in := ChatInput{SessionID: uuid.NewString(), DeviceTypeID: 9}
	turn, err := registry.BeginVoice(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	started, finished := make(chan struct{}), make(chan error, 1)
	go func() {
		_, err := turn.RunSpeech(ctx, SpeechTurn{
			Recognize: func(ctx context.Context) (SpeechRecognition, error) {
				close(started)
				<-ctx.Done()
				// Simulate a provider whose final transcript arrives as
				// the capture is being canceled.
				return SpeechRecognition{Text: streamTestMessage}, nil
			},
			Recognized: func(SpeechRecognition) error {
				t.Error("late transcript was delivered after interruption")
				return nil
			},
			Reply: func(context.Context, ChatInput) (ChatOutput, error) {
				t.Error("canceled recognition reached Agent")
				return ChatOutput{}, nil
			},
		})
		finished <- err
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := registry.Interrupt(ctx, in.SessionID); err != nil {
		t.Fatal(err)
	}
	if err := <-finished; !errors.Is(err, context.Canceled) {
		t.Fatalf("capture cancellation=%v", err)
	}
	batch, err := registry.Read(ctx, in.SessionID, 0)
	if err != nil || len(batch.Events) != 2 || batch.Events[1].Type != sessionTurnError {
		t.Fatalf("canceled capture published stale input: %+v, %v", batch, err)
	}
	next, err := registry.BeginVoice(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	_, err = next.RunSpeech(ctx, SpeechTurn{
		Recognize: func(context.Context) (SpeechRecognition, error) {
			return SpeechRecognition{Text: streamTestMessage}, nil
		},
		Reply: func(_ context.Context, in ChatInput) (ChatOutput, error) {
			if len(in.History) != 0 {
				t.Error("canceled capture polluted history")
			}
			return ChatOutput{Reply: sessionTestReply}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestSpeechTurnCancellationDuringTranscriptDeliverySkipsReply(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	conversation := NewDeviceConversation(uuid.NewString(), 9)
	turn, err := conversation.BeginVoice(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, err = turn.RunSpeech(ctx, SpeechTurn{
		Recognize: func(context.Context) (SpeechRecognition, error) {
			return SpeechRecognition{Text: streamTestMessage}, nil
		},
		Recognized: func(SpeechRecognition) error {
			cancel()
			return nil
		},
		Reply: func(context.Context, ChatInput) (ChatOutput, error) {
			t.Error("canceled transcript delivery reached Agent")
			return ChatOutput{}, nil
		},
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("voice turn cancellation: %v", err)
	}
	if len(conversation.session.history) != 0 {
		t.Fatal("canceled voice turn polluted history")
	}
}
