package devicehttp

import (
	"testing"

	agent "github.com/NSObjects/PersonaOS/internal/modules/agentdemo/usecase"
)

func TestDeviceTraceRedactsAndBoundsExecutionDetails(t *testing.T) {
	trace := &deviceTurnTrace{}
	failure := &agent.ExecutionFailure{Code: "internal", Message: "private response"}
	for range maxDeviceTraceEvents + 1 {
		trace.record(agent.ExecutionEvent{Input: "private input", Output: "private output", Error: "raw error", Failure: failure})
	}
	if len(trace.events) != maxDeviceTraceEvents || trace.dropped != 1 {
		t.Fatalf("trace events=%d dropped=%d", len(trace.events), trace.dropped)
	}
	got := trace.events[0]
	if got.Input != "" || got.Output != "" || got.Error != failure.Code || got.Failure.Message != "" || failure.Message == "" {
		t.Fatal("trace detail redaction or copy failed")
	}
	trace.closed = true
	trace.record(agent.ExecutionEvent{})
	if trace.dropped != 1 {
		t.Fatal("closed trace accepted late event")
	}
}
