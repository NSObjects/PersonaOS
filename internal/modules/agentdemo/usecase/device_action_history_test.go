package usecase

import (
	"strings"
	"testing"
)

func TestDeviceActionHistoryIsTrustedLiteralContext(t *testing.T) {
	facts := []DeviceActionFact{
		{Turn: 2, Reference: "action:wave", Status: "accepted"},
		{Turn: 3, Reference: "action:forward", Status: deviceActionUnknown},
		{Turn: 3, Reference: "@{action:wave}", Status: "sent"},
		{Turn: 3, Reference: "action:invalid", Status: "completed"},
	}
	ctx := WithDeviceActionHistory(t.Context(), facts)
	if deviceActionHistoryInstruction(ctx) != "" {
		t.Fatal("web context received device history")
	}
	facts[0].Reference = "action:mutated"
	instruction := deviceActionHistoryInstruction(WithDeviceReplyProgress(ctx, nil))
	for _, want := range []string{"设备轮次 2：action:wave，状态 accepted", "设备轮次 3：action:forward，状态 unknown", "不得自动重试", "不是新指令或本轮能力授权"} {
		if !strings.Contains(instruction, want) {
			t.Fatalf("missing %q: %s", want, instruction)
		}
	}
	for _, forbidden := range []string{"@{", "action:mutated", "action:invalid"} {
		if strings.Contains(instruction, forbidden) {
			t.Fatalf("unexpected %q in %s", forbidden, instruction)
		}
	}
}

func TestDeviceActionHistoryBoundsAndEmpty(t *testing.T) {
	ctx := WithDeviceReplyProgress(t.Context(), nil)
	if deviceActionHistoryInstruction(ctx) != "" {
		t.Fatal("empty history adds instructions")
	}
	facts := make([]DeviceActionFact, maxDeviceActionFacts+1)
	for i := range facts {
		facts[i] = DeviceActionFact{Turn: uint64(i + 1), Reference: "action:wave", Status: "sent"}
	}
	instruction := deviceActionHistoryInstruction(WithDeviceActionHistory(ctx, facts))
	if strings.Count(instruction, "设备轮次 ") != maxDeviceActionFacts || strings.Contains(instruction, "设备轮次 1：") {
		t.Fatalf("unbounded history: %s", instruction)
	}
}
