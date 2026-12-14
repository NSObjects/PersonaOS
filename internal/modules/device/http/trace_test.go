package devicehttp

import (
	"testing"
	"time"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/control"
	agent "github.com/NSObjects/PersonaOS/internal/modules/agentdemo/usecase"
)

const traceVisionSuccess = "ok"

func TestDeviceTraceRecordsDownlinkTiming(t *testing.T) {
	start := time.Unix(0, 0)
	trace := &deviceTurnTrace{start: start}
	firstSend := start.Add(100 * time.Millisecond)
	trace.packet(firstSend, time.Time{}, 0, time.Millisecond)
	trace.packet(firstSend.Add(20*time.Millisecond), firstSend.Add(40*time.Millisecond), 2*time.Millisecond, time.Millisecond)
	trace.packet(firstSend.Add(75*time.Millisecond), firstSend.Add(60*time.Millisecond), 40*time.Millisecond, 3*time.Millisecond)
	if trace.packets != 3 || trace.firstPacket != 100*time.Millisecond {
		t.Fatalf("packets and first send = (%d, %s), want (3, 100ms)", trace.packets, trace.firstPacket)
	}
	if trace.maxPacketGap != 55*time.Millisecond || trace.estimatedGap != 15*time.Millisecond {
		t.Fatalf("maximum packet gap and estimated underrun = (%s, %s), want (55ms, 15ms)", trace.maxPacketGap, trace.estimatedGap)
	}
	if trace.maxSourceWait != 40*time.Millisecond || trace.maxSocketWrite != 3*time.Millisecond {
		t.Fatalf("maximum source wait and socket write = (%s, %s), want (40ms, 3ms)", trace.maxSourceWait, trace.maxSocketWrite)
	}
}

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

func TestDeviceTracePreservesOnlySafeControlDecision(t *testing.T) {
	trace := &deviceTurnTrace{}
	decision := &agent.DeviceControlDecision{Kind: control.Action, Reference: traceActionRef, Outcome: agent.DeviceControlDuplicateIgnored}
	trace.record(agent.ExecutionEvent{Input: "private candidate", Output: "private text", ControlDecision: decision})
	decision.Outcome = agent.DeviceControlUnauthorized
	trace.record(agent.ExecutionEvent{ControlDecision: decision})
	got := trace.events[0]
	if got.Input != "" || got.Output != "" || got.ControlDecision == nil ||
		got.ControlDecision.Outcome != agent.DeviceControlDuplicateIgnored || got.ControlDecision.Reference != traceActionRef {
		t.Fatalf("safe decision lost or mutated: %+v", got)
	}
	if trace.events[1].ControlDecision != nil {
		t.Fatal("unauthorized reference leaked")
	}
}

func TestCameraTraceMetadata(t *testing.T) {
	trace := &deviceTurnTrace{}
	v := &agent.ViewMetrics{Provider: agent.VisionOpenAI, Outcome: traceVisionSuccess, CacheHit: true, Width: 16, Height: 16, Bytes: 500, AgeMS: 250}
	trace.record(agent.ExecutionEvent{Vision: v, Output: "private image"})
	v.Provider = "https://example.invalid/private"
	trace.record(agent.ExecutionEvent{Vision: v})
	if trace.events[1].Vision != nil {
		t.Fatal("got raw provider in trace, want rejected metadata")
	}
	v.Provider = agent.VisionOpenAI
	v.Outcome = "private payload"
	trace.record(agent.ExecutionEvent{Vision: v})
	got := trace.events[0]
	if got.Output != "" || got.Vision == nil || got.Vision.Bytes != 500 || got.Vision.Outcome != traceVisionSuccess || trace.events[2].Vision != nil {
		t.Fatal("got incomplete or unredacted vision trace, want copied metadata only")
	}
}
