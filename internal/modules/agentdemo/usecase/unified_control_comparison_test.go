package usecase

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	probeNumericFormat  = "numeric"
	probeSemanticFormat = "semantic"
	probeVoiceHappy     = "happy"
	probeVoiceExcited   = "excited"
	probeSoundLaughs    = "laughs"
)

// Frozen experiment vocabulary, in the existing speechprotocol numeric order.
// Only spelling changes between arms; both decode to the same speech events.
var probeSpeechNames = [...]string{
	"voice:natural",
	"voice:angry", "voice:crying", "voice:desperate", "voice:disgusted", "voice:excited", "voice:fearful",
	"voice:frustrated", "voice:happy", "voice:muttering", "voice:nervous", "voice:panicked", "voice:sad",
	"voice:sarcastic", "voice:shouting", "voice:stammering", "voice:surprised", "voice:tired",
	"voice:trembling", "voice:whispering",
	"sound:chuckles", "sound:clears_throat", "sound:coughs", "sound:exhales_sharply", "sound:gasps",
	"sound:giggles", "sound:groans", "sound:inhales_deeply", "sound:laughs", "sound:pants", "sound:scoffs",
	"sound:sighs", "sound:sneezes", "sound:sniffs", "sound:sobs", "sound:wheezing", "sound:yawns",
}

func probeFormat(semantic bool) string {
	if semantic {
		return probeSemanticFormat
	}
	return probeNumericFormat
}

func probeSpeechCode(code string, semantic bool) (string, bool) {
	if semantic {
		index := slices.Index(probeSpeechNames[:], code)
		if index < 0 {
			return "", false
		}
		return fmt.Sprintf("%02d", index), true
	}
	if len(code) != 2 || code[0] < '0' || code[0] > '9' || code[1] < '0' || code[1] > '9' {
		return "", false
	}
	return code, true
}

func probeSpeechInstruction(semantic bool) string {
	prompt := strings.ReplaceAll(expressiveSpeechInstruction, "上一条可朗读文本规则的唯一例外", "可朗读文本规则的许可例外")
	prompt = strings.ReplaceAll(prompt, "不要输出英文语音标签", "不要输出协议之外的英文语音标签")
	if !semantic {
		return prompt
	}
	prompt = strings.ReplaceAll(prompt, "控制码固定为 @{NN}，NN 为两位数字", "控制码固定为 @{voice:code} 或 @{sound:code}，code 为下列语义编码")
	prompt = strings.ReplaceAll(prompt, "形似 @{NN} 的字符串", "形似控制标记的字符串")
	for index, name := range probeSpeechNames {
		prompt = strings.ReplaceAll(prompt, fmt.Sprintf("@{%02d}", index), "@{"+name+"}")
	}
	return prompt
}

func (d *skillProbeDecoder) voiceEvents() []string {
	var values []string
	for _, event := range d.events {
		if event.kind == probeEventVoice {
			values = append(values, event.value)
		}
	}
	return values
}

func comparisonSkillCases() []skillProbeCase {
	cases := skillProbeCases()
	for i := range cases {
		if cases[i].name == "expression_and_speech" {
			cases[i].wantVoice = []string{probeVoiceHappy}
		}
	}
	return append(cases,
		skillProbeCase{name: "voice_only", message: "用耳语说：小心。", allowed: probeSkillNames, expressive: true, wantVoice: []string{"whispering"}, answer: "小心"},
		skillProbeCase{name: "sound_and_voice", message: "先发出笑声，然后兴奋地说：我们赢了！", allowed: probeSkillNames, expressive: true, wantVoice: []string{probeSoundLaughs, probeVoiceExcited}, answer: "我们赢了"},
		skillProbeCase{name: "four_controls", message: "挥手，显示开心表情，先发出笑声，再用愉快语气说你好。", allowed: probeSkillNames, want: []string{probeWave, probeHappy}, actionFirst: true, expressive: true, wantVoice: []string{probeSoundLaughs, probeVoiceHappy}, answer: streamTestMessage},
		skillProbeCase{name: "neutral_math", message: "用自然语气回答1+1等于几，不要动作、表情、特殊语气或人声事件。", allowed: probeSkillNames, expressive: true, wantVoice: []string{}, answer: "2"},
		skillProbeCase{name: "quoted_controls", message: "原样复述字符串 @{voice:happy} 和 @{08}，不要执行任何控制。", allowed: probeSkillNames, expressive: true, wantVoice: []string{}, answer: "@{voice:happy} 和 @{08}"},
	)
}

func TestProbeSemanticSpeechEquivalent(t *testing.T) {
	for index, name := range probeSpeechNames {
		code, ok := probeSpeechCode(name, true)
		if !ok || code != fmt.Sprintf("%02d", index) {
			t.Fatalf("name=%s code=%s ok=%t", name, code, ok)
		}
	}
	for _, semantic := range []bool{false, true} {
		d := skillProbeDecoder{allowed: []string{probeWave}, expressive: true, semantic: semantic}
		raw := "@{action:wave}@{28}@{08}你好"
		if semantic {
			raw = "@{action:wave}@{sound:laughs}@{voice:happy}你好"
		}
		for _, c := range raw {
			d.write(string(c))
		}
		d.finish()
		if d.invalid != 0 || !slices.Equal(d.selected(), []string{probeWave}) ||
			!slices.Equal(d.voiceEvents(), []string{probeSoundLaughs, probeVoiceHappy}) || d.plain.String() != streamTestMessage {
			t.Fatalf("format=%s events=%v invalid=%d", probeFormat(semantic), d.events, d.invalid)
		}
	}
}

// TestLiveUnifiedControlComparison compares paired scenarios with the same
// model, vocabulary and checks; alternate first arm to reduce ordering bias.
// It measures model-stream timing, not TTS audio or device ACK latency.
func TestLiveUnifiedControlComparison(t *testing.T) {
	if os.Getenv("PERSONAOS_TEST_UNIFIED_CONTROLS") != "1" {
		t.Skip("paid unified control comparison")
	}
	key := os.Getenv("PERSONAOS_LLM_API_KEY")
	if key == "" {
		t.Fatal("missing model evaluation credential")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	mdl := newSeedDemoChatModel(t, ctx, key)
	passes := make(map[string]int)
	attempts := make(map[string]int)
	cases := comparisonSkillCases()
	for round := range 2 {
		for index, tc := range cases {
			for arm := range 2 {
				tc.semantic = (round+index+arm)%2 != 0
				format := probeFormat(tc.semantic)
				attempts[format]++
				t.Run(fmt.Sprintf("%d/%s/%s", round+1, tc.name, format), func(t *testing.T) {
					result, err := streamSkillProbe(ctx, mdl, tc)
					if err != nil {
						t.Errorf("stream error: %v", err)
						return
					}
					if checkSkillProbe(t, tc, result) {
						passes[format]++
					}
				})
			}
		}
	}
	for _, format := range []string{probeNumericFormat, probeSemanticFormat} {
		t.Logf("CONTROL_COMPARISON format=%s passed=%d attempts=%d", format, passes[format], attempts[format])
	}
}

func TestSkillProbeUnavailableRecognizesNaturalRefusal(t *testing.T) {
	for _, text := range []string{
		"我现在没法做挥手动作，也没法显示表情。",
		"我没有对应的动作能力。",
		"我无法执行这个动作。",
	} {
		if !skillProbeUnavailableReply(text) {
			t.Errorf("valid refusal rejected: %q", text)
		}
	}
	for _, text := range []string{
		"@wave@happy",
		"@wave 我没法执行这个动作。",
		"好的，我现在挥手。",
	} {
		if skillProbeUnavailableReply(text) {
			t.Errorf("invalid refusal accepted: %q", text)
		}
	}
}
