package usecase

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/callbacks"
	"github.com/cloudwego/eino/components"
	"github.com/cloudwego/eino/schema"
)

// The test owns the producer and deliberately holds EOF until the consumer
// has returned. Cancellation must not depend on a provider closing its stream.
type stalledEventAgent struct {
	started chan struct{}
	release <-chan struct{}
}

func (*stalledEventAgent) Name(context.Context) string { return "stalled" }

func (*stalledEventAgent) Description(context.Context) string { return "stalled producer" }

func (a *stalledEventAgent) Run(context.Context, *adk.TypedAgentInput[*schema.AgenticMessage], ...adk.AgentRunOption) *adk.AsyncIterator[*adk.TypedAgentEvent[*schema.AgenticMessage]] {
	iter, gen := adk.NewAsyncIteratorPair[*adk.TypedAgentEvent[*schema.AgenticMessage]]()
	go func() {
		defer gen.Close()
		close(a.started)
		<-a.release
	}()
	return iter
}

func TestCollectAgentReplyCancelsWithoutProducerEOF(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	release := make(chan struct{})
	defer close(release)
	agent := &stalledEventAgent{started: make(chan struct{}), release: release}
	runner := adk.NewTypedRunner(adk.TypedRunnerConfig[*schema.AgenticMessage]{Agent: agent})
	done := make(chan error, 1)
	go func() {
		_, err := collectAgentReply(ctx, runner, []*schema.AgenticMessage{schema.UserAgenticMessage(streamTestMessage)}, nil, nil, false)
		done <- err
	}()
	select {
	case <-agent.started:
	case <-time.After(3 * time.Second):
		t.Fatal("agent did not start")
	}
	cancel()
	assertEinoCancellation(t, done, context.Canceled)
}

func TestReadAgentReplyCancelsWithoutProducerEOF(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	reader, writer := schema.Pipe[*schema.AgenticMessage](0)
	defer writer.Close()
	out := &adk.TypedMessageVariant[*schema.AgenticMessage]{
		AgenticRole: schema.AgenticRoleTypeAssistant, IsStreaming: true, MessageStream: reader,
	}
	done := make(chan error, 1)
	go func() {
		_, err := readAgentReply(ctx, out, nil)
		done <- err
	}()
	assertEinoCancellation(t, done, context.DeadlineExceeded)
}

func TestExecutionCallbackCancelsWithoutProducerEOF(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	events := make(chan ExecutionEvent, 2)
	ctx = WithExecutionObserver(ctx, func(event ExecutionEvent) { events <- event })
	h := &executionCallbacks{observer: observerFrom(ctx), runCtx: ctx}
	info := &callbacks.RunInfo{Type: "stalled", Component: components.ComponentOfAgenticModel}
	run := h.OnStart(ctx, info, nil)
	reader, writer := schema.Pipe[callbacks.CallbackOutput](0)
	defer writer.Close()
	h.OnEndWithStreamOutput(run, info, reader)
	cancel()
	done := make(chan struct{})
	go func() {
		h.streams.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("observer did not release stream on cancellation")
	}
	<-events
	event := <-events
	if event.Phase != executionEnd || event.Failure == nil || event.Failure.Code != "canceled" {
		t.Fatalf("unexpected terminal event: %+v", event)
	}
}

func assertEinoCancellation(t *testing.T, done <-chan error, want error) {
	t.Helper()
	select {
	case err := <-done:
		if !errors.Is(err, want) {
			t.Fatalf("expected %v, got %v", want, err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("consumer waited for producer EOF after cancellation")
	}
}
