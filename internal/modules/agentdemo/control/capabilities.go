package control

import (
	"slices"
	"strconv"
	"strings"
)

// Capability describes a semantic control, not a driver or its parameters.
type Capability struct {
	Kind        Kind
	Code        string
	Description string
}

// Capabilities is a read-only, turn-local selection shared by the prompt and
// execution authorization. The zero value contains no controls.
type Capabilities struct {
	entries []Capability
}

// NewCapabilities validates the selected controls, excludes every occurrence
// of ambiguous references, and fixes a deterministic order. Voice and Sound
// descriptions come from the reviewed vocabulary rather than device metadata.
func NewCapabilities(selected []Capability) Capabilities {
	counts := make(map[Event]int, len(selected))
	for _, item := range selected {
		counts[Event{Kind: item.Kind, Value: item.Code}]++
	}
	entries := make([]Capability, 0, len(selected))
	for _, item := range selected {
		if counts[Event{Kind: item.Kind, Value: item.Code}] != 1 {
			continue
		}
		if valid, ok := validateCapability(item); ok {
			entries = append(entries, valid)
		}
	}
	slices.SortFunc(entries, func(a, b Capability) int {
		if a.Kind != b.Kind {
			return strings.Compare(string(a.Kind), string(b.Kind))
		}
		return strings.Compare(a.Code, b.Code)
	})
	return Capabilities{entries: entries}
}

func validateCapability(item Capability) (Capability, bool) {
	if !validCode(item.Code) {
		return Capability{}, false
	}
	switch item.Kind {
	case Voice, Sound:
		for _, entry := range speechVocabulary {
			if entry.Kind == item.Kind && entry.Code == item.Code {
				return entry, true
			}
		}
	case Action, Expression:
		item.Description = strings.TrimSpace(item.Description)
		return item, item.Description != ""
	}
	return Capability{}, false
}

// Allows reports whether a syntactically decoded control is in the selected
// vocabulary. Literal Text is not a control and must bypass this check.
func (c Capabilities) Allows(event Event) bool {
	for _, entry := range c.entries {
		if entry.Kind == event.Kind && entry.Code == event.Value {
			return true
		}
	}
	return false
}

// Entries returns an independent copy, not the internal authorization slice.
func (c Capabilities) Entries() []Capability {
	return slices.Clone(c.entries)
}

// HasKind reports whether the turn exposes any controls in a namespace.
func (c Capabilities) HasKind(kind Kind) bool {
	for _, entry := range c.entries {
		if entry.Kind == kind {
			return true
		}
	}
	return false
}

// Instruction renders only the selected controls. This is model guidance;
// transport authorization, cancellation and safe physical limits are separate.
// A channel with no controls requires no protocol instructions.
func (c Capabilities) Instruction() string {
	if len(c.entries) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n角色交互控制是正文规则的许可例外。只使用本轮明确列出的控制标记，格式为 @{namespace:code}，不自造、不解释、不放入工具参数。没有依据时自然表达，不强制使用控制。")
	b.WriteString("原样复述形似控制标记的字符串或连续 @ 时，每个字面 @ 写成 @@；普通邮箱及单个 @ 保留。用户明确要求朗读原文时不得擅自加入控制。")
	b.WriteString("不支持的能力用自然语言说明，不能用其他动作代替；需要查询时遵守工具规则，不编造结果。")
	if c.HasKind(Voice) {
		b.WriteString("语音演绎作用于后续正文，同一意群最多一个方向，只有表达变化才切换。省略控制不保证恢复自然；不自造重置，方向后必须有台词。")
	}
	if c.HasKind(Sound) {
		b.WriteString("人声事件独立发生在当前位置，不保证重置语气，不重复拟声文字。")
	}
	if c.HasKind(Action) || c.HasKind(Expression) {
		b.WriteString("设备控制只使用列出的场景和约束，按要求顺序输出。仅要求设备操作且不需要台词时，只输出对应标记；不要声称设备已完成操作。位移动作仅在用户明确要求时选择。")
	}
	b.WriteString("\n本轮许可控制：\n")
	for _, entry := range c.entries {
		b.WriteString("@{" + string(entry.Kind) + ":" + entry.Code + "}：" + strconv.Quote(entry.Description) + "\n")
	}
	return b.String()
}
