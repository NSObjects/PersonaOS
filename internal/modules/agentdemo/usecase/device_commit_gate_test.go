package usecase

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/schema"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/control"
)

const (
	gateTestCode   = "test_gesture"
	gateTestPrefix = "先说明。"
	gateTestSuffix = "接下来回答。"
)

func gateTestEvent() control.Event {
	return control.Event{Kind: control.Action, Value: gateTestCode}
}

func gateTestOutput(delivered *[]control.Event) *controlReplyOutput {
	return &controlReplyOutput{
		capabilities: control.NewCapabilities([]control.Capability{{Kind: control.Action, Code: gateTestCode, Description: "测试手势"}}),
		deferDevice:  true,
		emit: func(event control.Event) error {
			*delivered = append(*delivered, event)
			return nil
		},
		finish: func() error { return nil },
	}
}

func TestDeviceCommitGatePreservesOrder(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		gate := deviceCommitGate{enabled: enabled}
		var delivered []control.Event
		deliver := func(event control.Event) error {
			delivered = append(delivered, event)
			return nil
		}
		want := []control.Event{
			{Kind: control.Text, Value: gateTestPrefix},
			gateTestEvent(),
			{Kind: control.Text, Value: gateTestSuffix},
		}
		for _, event := range want {
			if err := gate.write(t.Context(), event, deliver); err != nil {
				t.Fatal(err)
			}
		}
		before := want
		if enabled {
			before = want[:1]
		}
		if !slices.Equal(delivered, before) {
			t.Fatalf("enabled=%t before finish=%v want=%v", enabled, delivered, before)
		}
		if err := gate.finish(t.Context(), false, deliver); err != nil || !slices.Equal(delivered, want) {
			t.Fatalf("enabled=%t delivered=%v err=%v", enabled, delivered, err)
		}
		if err := gate.finish(t.Context(), false, deliver); err != nil || !slices.Equal(delivered, want) {
			t.Fatalf("duplicate commit: delivered=%v err=%v", delivered, err)
		}
	}
}

func TestControlledReplyDiscardsDeviceSuffixOnLateToolCall(t *testing.T) {
	for _, correcting := range []bool{false, true} {
		var delivered []control.Event
		output := gateTestOutput(&delivered)
		marker := control.FormatMarker(gateTestEvent())
		call := schema.FunctionToolCall{CallID: "gate-tool", Name: weatherToolName, Arguments: httpFixtureCityArgs}
		message := &adk.TypedMessageVariant[*schema.AgenticMessage]{
			AgenticRole: schema.AgenticRoleTypeAssistant,
			IsStreaming: true,
			MessageStream: schema.StreamReaderFromArray([]*schema.AgenticMessage{
				testAssistantMessage(gateTestPrefix+marker[:3], nil),
				testAssistantMessage(marker[3:]+gateTestSuffix, nil),
				testAssistantMessage("", []schema.FunctionToolCall{call}),
			}),
		}
		var preview strings.Builder
		reply, err := output.read(t.Context(), message, func(delta string) error {
			preview.WriteString(delta)
			return nil
		}, correcting)
		want := gateTestPrefix
		var events []control.Event
		if correcting {
			want = ""
		} else {
			events = []control.Event{{Kind: control.Text, Value: want}}
		}
		if err != nil || reply != want || preview.String() != want || !slices.Equal(delivered, events) {
			t.Fatalf("correcting=%t reply=%q preview=%q events=%v err=%v", correcting, reply, preview.String(), delivered, err)
		}
	}
}

func TestControlledReplyCommitsFinalDeviceSuffix(t *testing.T) {
	var delivered []control.Event
	output := gateTestOutput(&delivered)
	message := &adk.TypedMessageVariant[*schema.AgenticMessage]{
		AgenticRole: schema.AgenticRoleTypeAssistant,
		IsStreaming: true,
		MessageStream: schema.StreamReaderFromArray([]*schema.AgenticMessage{
			testAssistantMessage(gateTestPrefix, nil),
			testAssistantMessage(control.FormatMarker(gateTestEvent())+gateTestSuffix, nil),
		}),
	}
	reply, err := output.read(t.Context(), message, nil, false)
	want := []control.Event{{Kind: control.Text, Value: gateTestPrefix}, gateTestEvent(), {Kind: control.Text, Value: gateTestSuffix}}
	if err != nil || reply != gateTestPrefix+gateTestSuffix || !slices.Equal(delivered, want) {
		t.Fatalf("reply=%q events=%v err=%v", reply, delivered, err)
	}
}

func TestDeviceCommitGateCancellationAndFailure(t *testing.T) {
	for _, canceled := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		gate := deviceCommitGate{enabled: true}
		stop := errors.New("submission failed")
		var delivered []control.Event
		deliver := func(event control.Event) error {
			delivered = append(delivered, event)
			return stop
		}
		for _, event := range []control.Event{gateTestEvent(), {Kind: control.Text, Value: gateTestSuffix}} {
			if err := gate.write(ctx, event, deliver); err != nil {
				cancel()
				t.Fatal(err)
			}
		}
		if canceled {
			cancel()
			stop = context.Canceled
		}
		err := gate.finish(ctx, false, deliver)
		cancel()
		wantCount := 1
		if canceled {
			wantCount = 0
		}
		if !errors.Is(err, stop) || len(delivered) != wantCount || len(gate.pending) != 0 {
			t.Fatalf("canceled=%t events=%v err=%v", canceled, delivered, err)
		}
	}
}

func TestDeviceCommitGateBoundsPendingSuffix(t *testing.T) {
	for _, overflow := range []control.Event{
		{Kind: control.Text, Value: strings.Repeat("x", maxDeferredControlBytes)},
		gateTestEvent(),
	} {
		gate := deviceCommitGate{enabled: true}
		deliver := func(event control.Event) error {
			t.Fatalf("unexpected commit: %v", event)
			return nil
		}
		count := 1
		if overflow.Kind == control.Action {
			count = maxDeferredControlEvents
		}
		for range count {
			if err := gate.write(t.Context(), gateTestEvent(), deliver); err != nil {
				t.Fatal(err)
			}
		}
		if err := gate.write(t.Context(), overflow, deliver); err == nil || len(gate.pending) != 0 {
			t.Fatalf("overflow kind=%s pending=%d err=%v", overflow.Kind, len(gate.pending), err)
		}
	}
}

func TestUnapprovedDeviceSuffixIsRejectedOnlyWhenCommitted(t *testing.T) {
	for _, toolCalling := range []bool{false, true} {
		var decisions []DeviceControlDecision
		ctx := WithExecutionObserver(WithDeviceReplyProgress(t.Context(), nil), func(event ExecutionEvent) {
			if event.ControlDecision != nil {
				decisions = append(decisions, *event.ControlDecision)
			}
		})
		var delivered []control.Event
		output := gateTestOutput(&delivered)
		marker := control.FormatMarker(control.Event{Kind: control.Action, Value: "not_authorized"})
		messages := []*schema.AgenticMessage{testAssistantMessage(marker+gateTestSuffix, nil)}
		if toolCalling {
			call := schema.FunctionToolCall{CallID: "gate-tool", Name: weatherToolName, Arguments: httpFixtureCityArgs}
			messages = append(messages, testAssistantMessage("", []schema.FunctionToolCall{call}))
		}
		message := &adk.TypedMessageVariant[*schema.AgenticMessage]{
			AgenticRole:   schema.AgenticRoleTypeAssistant,
			IsStreaming:   true,
			MessageStream: schema.StreamReaderFromArray(messages),
		}
		reply, err := output.read(ctx, message, nil, false)
		if (err == nil) != toolCalling || reply != "" || len(delivered) != 0 {
			t.Fatalf("toolCalling=%t reply=%q events=%v err=%v", toolCalling, reply, delivered, err)
		}
		var want []DeviceControlDecision
		if !toolCalling {
			want = []DeviceControlDecision{{Kind: control.Action, Outcome: DeviceControlUnauthorized}}
		}
		if !slices.Equal(decisions, want) {
			t.Fatalf("toolCalling=%t decisions=%v", toolCalling, decisions)
		}
	}
}
