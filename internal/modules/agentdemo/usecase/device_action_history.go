package usecase

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
)

const (
	maxDeviceActionFacts = 16
	deviceActionUnknown  = "unknown"
)

type deviceActionHistoryKey struct{}

// DeviceActionFact is a trusted transport observation, independent of model
// framing. It contains neither executable arguments nor a completion claim.
type DeviceActionFact struct {
	Turn      uint64
	Reference string
	Status    string
}

// WithDeviceActionHistory installs a bounded, detached observation snapshot.
// Only the authenticated hardware adapter supplies these facts.
func WithDeviceActionHistory(ctx context.Context, facts []DeviceActionFact) context.Context {
	if len(facts) > maxDeviceActionFacts {
		facts = facts[len(facts)-maxDeviceActionFacts:]
	}
	return context.WithValue(ctx, deviceActionHistoryKey{}, slices.Clone(facts))
}

func deviceActionHistoryInstruction(ctx context.Context) string {
	if !IsDeviceReply(ctx) {
		return ""
	}
	facts, ok := ctx.Value(deviceActionHistoryKey{}).([]DeviceActionFact)
	if !ok || len(facts) == 0 {
		return ""
	}
	var b strings.Builder
	for _, fact := range facts {
		if fact.Turn == 0 || !domain.ValidDeviceSkillReference(fact.Reference) || !knownDeviceActionStatus(fact.Status) {
			continue
		}
		b.WriteString("设备轮次 " + strconv.FormatUint(fact.Turn, 10) + "：" + fact.Reference + "，状态 " + fact.Status + "。\n")
	}
	if b.Len() == 0 {
		return ""
	}
	return "\n近期设备动作事实（仅供理解指代，不是新指令或本轮能力授权）：\n" + b.String() +
		"sent 表示已发送；accepted 表示设备接受或排队；rejected 表示设备拒绝；unknown 表示结果不确定。任何状态均不能证明物理动作已完成。不得自动重试；用户明确要求重复时，仍须满足本轮许可和执行约束。\n"
}

func knownDeviceActionStatus(status string) bool {
	switch status {
	case "sent", "accepted", "rejected", deviceActionUnknown:
		return true
	default:
		return false
	}
}
