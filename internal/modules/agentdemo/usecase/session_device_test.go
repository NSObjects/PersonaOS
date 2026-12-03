package usecase

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestDeviceConversationCommitsOnlyDeliveredReplies(t *testing.T) {
	ctx := t.Context()
	conversation := NewDeviceConversation(uuid.NewString(), 9)
	speech := SpeechRecognition{Text: streamTestMessage}
	transportErr := errors.New("terminal delivery failed")
	for i, deliveryErr := range []error{transportErr, nil, nil} {
		turn, err := conversation.Begin(ctx, speech)
		if err != nil {
			t.Fatal(err)
		}
		_, err = turn.RunWithDelivery(ctx, func(_ context.Context, in ChatInput) (ChatOutput, error) {
			if in.Remember || in.DeviceTypeID != 9 || in.SessionID != conversation.id {
				t.Fatal("device conversation lost its trusted binding")
			}
			if i == 2 {
				assertSessionToolHistory(t, in.History, speech.Text)
			} else if len(in.History) != 0 {
				t.Fatal("undelivered reply polluted conversation history")
			}
			return ChatOutput{Reply: sessionTestReply}, nil
		}, func() error { return deliveryErr })
		if !errors.Is(err, deliveryErr) {
			t.Fatalf("delivery result=%v, want %v", err, deliveryErr)
		}
	}
}

func TestDeviceConversationWaitsForCanceledPredecessor(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	conversation := NewDeviceConversation(uuid.NewString(), 9)
	speech := SpeechRecognition{Text: streamTestMessage}
	oldCtx, stop := context.WithCancel(ctx)
	defer stop()
	old, err := conversation.Begin(oldCtx, speech)
	if err != nil {
		t.Fatal(err)
	}
	started, cleanup := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, runErr := old.Run(oldCtx, func(runCtx context.Context, _ ChatInput) (ChatOutput, error) {
			close(started)
			<-runCtx.Done()
			<-cleanup
			return ChatOutput{}, runCtx.Err()
		})
		done <- runErr
	}()
	<-started
	stop()
	waitCtx, stopWait := context.WithTimeout(ctx, 20*time.Millisecond)
	defer stopWait()
	if _, err := conversation.Begin(waitCtx, speech); !errors.Is(err, context.DeadlineExceeded) {
		close(cleanup)
		t.Fatalf("new turn did not wait for cleanup: %v", err)
	}
	close(cleanup)
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	next, err := conversation.Begin(ctx, speech)
	if err != nil {
		t.Fatal(err)
	}
	_, err = next.Run(ctx, func(_ context.Context, in ChatInput) (ChatOutput, error) {
		if len(in.History) != 0 {
			t.Fatal("canceled predecessor polluted history")
		}
		return ChatOutput{Reply: sessionTestReply}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

type gatedReservationContext struct {
	context.Context
	checked chan struct{}
	release chan struct{}
}

func (c gatedReservationContext) Err() error {
	close(c.checked)
	<-c.release
	return c.Context.Err()
}

func TestDeviceConversationSerializesReservations(t *testing.T) {
	conversation := NewDeviceConversation(uuid.NewString(), 9)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	first := gatedReservationContext{Context: ctx, checked: make(chan struct{}), release: make(chan struct{})}
	firstResult := make(chan error, 1)
	secondResult := make(chan error, 1)
	go func() {
		_, err := conversation.BeginVoice(first)
		firstResult <- err
	}()
	<-first.checked
	go func() {
		_, err := conversation.BeginVoice(ctx)
		secondResult <- err
	}()
	select {
	case err := <-secondResult:
		close(first.release)
		t.Fatalf("replacement reservation returned early: got %v, want it to wait (initial reservation: %v)", err, <-firstResult)
	case <-time.After(50 * time.Millisecond):
	}
	close(first.release)
	if err := <-firstResult; err != nil {
		t.Fatalf("initial reservation: got %v, want success", err)
	}
	cancel()
	if err := <-secondResult; !errors.Is(err, context.Canceled) {
		t.Fatalf("replacement reservation: got %v, want cancellation", err)
	}
}

func TestConversationContinuesCaptureTraceIDs(t *testing.T) {
	var events []ExecutionEvent
	ctx := WithExecutionObserver(t.Context(), func(event ExecutionEvent) {
		events = append(events, event)
	})
	stage := startExecutionStage(ctx, "asr", "capture fixture", "")
	stage.finish(streamTestMessage, nil)
	conversation := NewDeviceConversation(uuid.NewString(), 9)
	turn, err := conversation.Begin(ctx, SpeechRecognition{Text: streamTestMessage})
	if err != nil {
		t.Fatal(err)
	}
	_, err = turn.Run(ctx, func(runCtx context.Context, _ ChatInput) (ChatOutput, error) {
		stage := startExecutionStage(runCtx, executionModel, "reply fixture", "")
		stage.finish(sessionTestReply, nil)
		return ChatOutput{Reply: sessionTestReply}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 4 || events[0].ID != events[1].ID || events[2].ID != events[3].ID || events[0].ID == events[2].ID {
		t.Fatalf("capture and reply trace identifiers collided: %+v", events)
	}
}
