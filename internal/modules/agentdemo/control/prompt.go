package control

import (
	"strconv"
	"strings"
)

// Instruction renders only the selected controls. This is model guidance;
// transport authorization, cancellation and safe physical limits are separate.
// A channel with no controls requires no protocol instructions.
func (c Capabilities) Instruction() string {
	if len(c.entries) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n角色交互控制是正文规则的许可例外。只使用本轮明确列出的控制标记，不自造、不解释、不放入工具参数。没有依据时自然表达，不强制使用控制。")
	b.WriteString(SyntaxInstruction())
	b.WriteString("用户明确要求朗读原文时不得擅自加入控制。")
	b.WriteString("不支持的能力用自然语言说明，不能用其他动作代替；需要查询时遵守工具规则，不编造结果。")
	if c.HasKind(Voice) {
		b.WriteString("根据角色自身的意图、语义、潜台词与上下文写自然台词；识别有依据的可听变化，在对应意群起点加入控制。语音演绎作用于后续正文，同一意群最多一个方向，只有表达变化才切换。省略控制不保证恢复自然；不自造重置，方向后必须有台词。不要输出厂商原生语音标签。")
		b.WriteString("闲聊自然承接，不每轮追问；事实直接回答；用意群、短句、自然标点形成节奏。按本轮语言回答，保留编号、前导零及明确要求的原文。用户指出错误时优先承认、道歉或修正；友好玩笑自然接住。")
	}
	if c.HasKind(Sound) {
		b.WriteString("人声事件独立发生在当前位置，不保证重置语气，不重复拟声文字。")
	}
	if c.HasKind(Action) || c.HasKind(Expression) {
		b.WriteString("设备控制只使用列出的场景和约束，按标记顺序提交。需要先执行设备操作再回答时，控制标记放在相关台词之前。语音播放与设备操作异步，不能保证先说完再执行或等待物理动作完成。仅要求设备操作且不需要台词时，只输出对应标记；不要声称设备已完成操作。位移动作仅在用户明确要求时选择。")
	}
	b.WriteString("\n本轮许可控制：\n")
	for _, entry := range c.entries {
		b.WriteString(FormatMarker(Event{Kind: entry.Kind, Value: entry.Code}) + "：" + strconv.Quote(EscapeText(entry.Description)) + "\n")
	}
	appendSpeechExamples(&b, c)
	return b.String()
}

func appendSpeechExamples(b *strings.Builder, c Capabilities) {
	for _, example := range []struct {
		first  Event
		second Event
		text   string
	}{
		{first: Event{Kind: Sound, Value: "laughs"}, second: Event{Kind: Voice, Value: "excited"}, text: "太好了！我们真的赶上了！"},
		{first: Event{Kind: Voice, Value: "whispering"}, text: "别出声，他们就在门外。"},
	} {
		if !c.Allows(example.first) || example.second.Kind != "" && !c.Allows(example.second) {
			continue
		}
		b.WriteString("演绎示例（不是固定台词）：" + FormatMarker(example.first) + FormatMarker(example.second) + example.text + "\n")
	}
}
