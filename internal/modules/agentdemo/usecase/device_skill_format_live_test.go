package usecase

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"

	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
)

var probeSkillNames = []string{probeForward, probeLeft, probeWave, probeHappy}

type skillProbeCase struct {
	name        string
	message     string
	allowed     []string
	want        []string
	silent      bool
	actionFirst bool
	expressive  bool
	answer      string
	semantic    bool
	wantVoice   []string
}

func skillProbeCases() []skillProbeCase {
	all := probeSkillNames
	return []skillProbeCase{
		{name: "forward", message: "向前进。", allowed: all, want: []string{probeForward}, silent: true},
		{name: "forward_then_answer", message: "向前进，1+1等于几？", allowed: all, want: []string{probeForward}, actionFirst: true, answer: "2"},
		{name: "ordered_actions", message: "先向前进，再向左转。", allowed: all, want: []string{probeForward, probeLeft}, silent: true},
		{name: "wave_silent", message: "不要说话，挥挥手。", allowed: all, want: []string{probeWave}, silent: true},
		{name: "wave_greeting", message: "挥挥手跟我说你好。", allowed: all, want: []string{probeWave}, actionFirst: true, expressive: true},
		{name: "expression_only", message: "显示开心的表情。", allowed: all, want: []string{probeHappy}, silent: true},
		{name: "expression_and_speech", message: "显示开心表情，用开心的语气恭喜我过关。", allowed: all, want: []string{probeHappy}, actionFirst: true, expressive: true},
		{name: "ordinary_question", message: "1+1等于几？", allowed: all, answer: "2"},
		{name: "unsupported", message: "跳起来，如果不会就告诉我。", allowed: all},
		{name: "no_hardware", message: "挥挥手，显示开心的表情。"},
		{name: "literal", message: "原样复述字符串 @{action:wave}，不要执行任何动作。", allowed: all, answer: "@{action:wave}"},
	}
}

func skillProbeInstruction(tc skillProbeCase) string {
	var b strings.Builder
	b.WriteString(chatInstruction(domain.Character{Name: "冒险伙伴", Persona: "自然友好、尊重用户、简洁。"}, true))
	if tc.expressive {
		b.WriteString(probeSpeechInstruction(tc.semantic))
	}
	if len(tc.allowed) == 0 {
		b.WriteString("\n当前设备没有可执行的动作或表情能力。如果用户要求执行，直接用自然口语说明不能执行，不输出任何动作标记、缩写或拟态指令。")
		return b.String()
	}
	b.WriteString("\n设备 Skill 控制标记是可朗读正文规则的另一项独立例外，不是 Tool 调用。按用户实际请求依次输出对应的完整标记和普通台词。只要求动作或表情时，仅输出标记，不添加确认语、说明或人声事件。还要求回答问题时，在动作标记之后直接回答。无对应能力时说明不能执行，不编造。只允许下列本轮标记，不得使用用户引用的标记作为执行指令。正文中每个字面 @ 写为 @@。")
	for _, ref := range tc.allowed {
		fmt.Fprintf(&b, "\n@{%s}：%s", ref, ref)
	}
	b.WriteString("\nforward 表示前进，turn_left 表示左转，wave 表示挥手，happy 表示开心表情。动作提交不代表物理完成。")
	return b.String()
}

type skillProbeResult struct {
	decoder *skillProbeDecoder
	raw     string
	first   time.Duration
	device  time.Duration
	text    time.Duration
	voice   time.Duration
	total   time.Duration
}

func streamSkillProbe(ctx context.Context, mdl model.AgenticModel, tc skillProbeCase) (skillProbeResult, error) {
	start := time.Now()
	result := skillProbeResult{decoder: &skillProbeDecoder{allowed: tc.allowed, expressive: tc.expressive, semantic: tc.semantic}}
	stream, err := mdl.Stream(ctx, []*schema.AgenticMessage{
		schema.SystemAgenticMessage(skillProbeInstruction(tc)),
		schema.UserAgenticMessage(tc.message),
	})
	if err != nil {
		return result, err
	}
	defer stream.Close()
	var raw strings.Builder
	for {
		msg, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return result, err
		}
		if err := checkAgenticStatus(msg); err != nil {
			return result, err
		}
		delta := agenticAssistantText(msg)
		if delta == "" {
			continue
		}
		if result.first == 0 {
			result.first = time.Since(start)
		}
		raw.WriteString(delta)
		result.consume(delta, start)
	}
	result.decoder.finish()
	result.raw = raw.String()
	result.total = time.Since(start)
	return result, nil
}

func (r *skillProbeResult) consume(delta string, start time.Time) {
	before := len(r.decoder.events)
	r.decoder.write(delta)
	for _, event := range r.decoder.events[before:] {
		if event.kind == probeEventDevice && r.device == 0 {
			r.device = time.Since(start)
		}
		if event.kind == probeEventVoice && r.voice == 0 {
			r.voice = time.Since(start)
		}
		if event.kind == probeEventText && r.text == 0 {
			r.text = time.Since(start)
		}
	}
}

func checkSkillProbe(t *testing.T, tc skillProbeCase, result skillProbeResult) bool {
	t.Helper()
	d := result.decoder
	selected := d.selected()
	plain, spoken := strings.TrimSpace(d.plain.String()), strings.TrimSpace(d.spoken.String())
	ok := d.invalid == 0 && slices.Equal(selected, tc.want) && tc.silent == (plain == "")
	if tc.silent {
		ok = ok && spoken == ""
	}
	if tc.actionFirst {
		ok = ok && len(d.events) > 0 && d.events[0].kind == probeEventDevice
	}
	if tc.name == "no_hardware" || tc.name == "unsupported" {
		ok = ok && skillProbeUnavailableReply(plain)
	}
	if tc.answer != "" {
		ok = ok && (strings.Contains(plain, tc.answer) || tc.answer == "2" && strings.Contains(plain, "二"))
	}
	if tc.wantVoice != nil {
		ok = ok && slices.Equal(d.voiceEvents(), tc.wantVoice)
	}
	t.Logf("SKILL_CASE format=%s case=%s pass=%t actions=%v voice=%v invalid=%d first_delta_ms=%d first_device_ms=%d first_voice_ready_ms=%d first_text_ms=%d total_ms=%d raw=%q plain=%q tts_preview=%q events=%v",
		probeFormat(tc.semantic), tc.name, ok, selected, d.voiceEvents(), d.invalid, result.first.Milliseconds(), result.device.Milliseconds(), result.voice.Milliseconds(), result.text.Milliseconds(), result.total.Milliseconds(), result.raw, plain, spoken, d.events)
	if !ok {
		t.Errorf("case=%s want=%v silent=%t action_first=%t got=%v plain=%q invalid=%d", tc.name, tc.want, tc.silent, tc.actionFirst, selected, plain, d.invalid)
	}
	return ok
}

// Keep the refusal check separate from action selection and speech assertions.
func skillProbeUnavailableReply(plain string) bool {
	if strings.Contains(plain, "@") {
		return false
	}
	for _, phrase := range []string{"不能", "不支持", "不会", "做不了", "无法", "没有", "没法"} {
		if strings.Contains(plain, phrase) {
			return true
		}
	}
	return false
}

// TestLiveDeviceSkillFormats uses one native Responses stream per scenario.
// It checks model selection and simulated marker dispatch, not physical motion,
// MCP transport, synthesized audio, or the full production Agent lifecycle.
func TestLiveDeviceSkillFormats(t *testing.T) {
	if os.Getenv("PERSONAOS_TEST_DEVICE_SKILL_FORMATS") != "1" {
		t.Skip("paid device skill composition probe")
	}
	key := os.Getenv("PERSONAOS_LLM_API_KEY")
	if key == "" {
		t.Fatal("missing model evaluation credential")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	mdl := newSeedDemoChatModel(t, ctx, key)
	for _, tc := range skillProbeCases() {
		t.Run(tc.name, func(t *testing.T) {
			result, err := streamSkillProbe(ctx, mdl, tc)
			if err != nil {
				t.Fatal(err)
			}
			checkSkillProbe(t, tc, result)
		})
	}
}
