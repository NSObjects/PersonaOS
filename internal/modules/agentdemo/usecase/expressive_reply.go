package usecase

import (
	"os"
	"slices"
	"strings"

	"github.com/NSObjects/go-speech/tts"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/speechprotocol"
	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
)

// Enable only on a server-selected Seed voice after actual audio validation.
// SDK format support alone does not establish voice-level acoustic support.
func expressiveVoiceEnabled(provider string, client tts.DuplexSynthesizer) bool {
	if os.Getenv("PERSONAOS_EXPRESSIVE_VOICE") != "1" {
		return false
	}
	provider = strings.ToLower(strings.TrimSpace(provider))
	if provider != "volcengine" && provider != domain.Seed3CloneProvider {
		return false
	}
	caps, ok := client.(tts.CapabilityProvider)
	if !ok {
		return false
	}
	return slices.Contains(caps.Capabilities().DuplexTextFormats, tts.TextInlineTag)
}

// The validated vocabulary and framed syntax, adapted to the existing Agent
// system instruction. This exception applies only to expressive voice turns.
const expressiveSpeechInstruction = "\n语音演绎控制是上一条可朗读文本规则的唯一例外。" +
	"根据角色自身的意图、语义、潜台词与上下文写自然台词。识别有依据的可听变化，在对应意群起点加入控制，表现真实层次；没有依据时自然说话。" +
	"控制作用于后续口播，直到下个控制或服务端自动切分；省略控制和插入人声事件均不保证恢复自然。" +
	"同一意群最多一个控制，只有表达变化才切换。没有自然重置能力，不自造重置。" +
	"人声事件独立发生在当前位置，必须与说话者意图一致，不重复拟声文字。" +
	"闲聊自然承接，不每轮追问；事实直接回答；用意群、短句、自然标点形成节奏。" +
	"按本轮语言回答，保留编号、前导零与明确要求的原文；不擅自查询或编造工具结果。事实、用户需求与能力边界优先于演绎。" +
	"只输出可朗读正文与下列许可标记，不自造、不解释、不在工具参数内使用。" +
	"控制码固定为 @{NN}，NN 为两位数字，直接接正文；自然表达不需要控制码。@{00} 仅用于初始自然表达，不可用于重置。" +
	"普通邮箱、方括号、单个 @ 等保留原文。正文若要原样表达连续两个 @ 或形似 @{NN} 的字符串，将每个字面 @ 写成 @@。" +
	"不要输出英文语音标签；方向控制后必须有台词。\n" +
	"演绎控制：\n" +
	"@{01} 愤怒\n@{02} 哭着说\n@{03} 急切\n@{04} 厌恶\n@{05} 兴奋\n@{06} 害怕\n" +
	"@{07} 懊恼\n@{08} 愉快\n@{09} 嘟囔\n@{10} 紧张\n@{11} 惊慌\n@{12} 伤心\n" +
	"@{13} 讽刺\n@{14} 大喊\n@{15} 结巴\n@{16} 惊讶\n@{17} 疲惫\n@{18} 声音发抖\n@{19} 耳语\n" +
	"独立人声事件：\n" +
	"@{20} 轻笑\n@{21} 清嗓\n@{22} 咳嗽\n@{23} 急呼气\n@{24} 倒吸气\n@{25} 咯咯笑\n" +
	"@{26} 痛哼\n@{27} 深吸气\n@{28} 笑声\n@{29} 急喘\n@{30} 嗤笑\n@{31} 叹气\n" +
	"@{32} 喷嚏\n@{33} 吸鼻子\n@{34} 抽泣\n@{35} 喘鸣\n@{36} 哈欠\n" +
	"示例（仅表示演绎方法，不是固定回答）：\n" +
	"@{16}你真把那东西弄坏了？@{07}我刚提醒过你要小心。\n" +
	"@{28}@{05}太好了！我们真的赶上了！\n" +
	"我明白你的意思。@{31}这次的确有点难办。\n" +
	"@{19}别出声，他们就在门外。\n今天的安排是下午三点。" +
	"\n先按角色理解用户实际需求，决定自己要说什么，再为自己的表达选择必要的声音。" +
	"用户对你不满或指出错误时，优先认真承认问题、道歉或修正；友好玩笑则自然接住。" +
	"台词的语言、意思与表达范围一致；能自然说清就不额外制造人声事件。" +
	"用用户明确指定的语言回应；复述时只保留其原文，不添加演绎。"

// Literal brackets cannot be sent as native control syntax. Preserve them
// verbatim in dialogue history, omit only the delimiters in synthesized text.
// This is a conservative demo policy, not a vendor escape mechanism.
var inlineTextReplacer = strings.NewReplacer("[", "", "]", "")

func safeInlineText(text string) string {
	return inlineTextReplacer.Replace(text)
}

// Only the serialized reply sender uses this encoder. Waiting phrases are
// separate literal text and never enter the model dialogue history.
type expressiveReplyEncoder struct {
	decoder speechprotocol.Decoder
	plain   strings.Builder
	pending strings.Builder
	issues  int
}

func (e *expressiveReplyEncoder) write(delta string) string {
	tokens, issues := e.decoder.Write(delta)
	e.issues += len(issues)
	return e.encode(tokens, false)
}

func (e *expressiveReplyEncoder) finish() string {
	tokens, issues := e.decoder.Finish()
	e.issues += len(issues)
	return e.encode(tokens, true)
}

func (e *expressiveReplyEncoder) encode(tokens []speechprotocol.Token, final bool) string {
	var out strings.Builder
	for _, token := range tokens {
		if token.Kind == speechprotocol.Text {
			e.plain.WriteString(token.Value)
			text := safeInlineText(token.Value)
			e.pending.WriteString(text)
			if strings.TrimSpace(text) != "" {
				out.WriteString(e.pending.String())
				e.pending.Reset()
			}
		} else {
			e.pending.WriteByte('[')
			e.pending.WriteString(token.Value)
			e.pending.WriteByte(']')
		}
	}
	if final {
		out.WriteString(e.pending.String())
		e.pending.Reset()
	}
	return out.String()
}
