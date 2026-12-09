package usecase

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/NSObjects/go-speech/audio"
	"github.com/NSObjects/go-speech/tts"
	"github.com/cloudwego/eino/components/model"

	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
)

const (
	liveControlAction = "action:raise_hand"
	liveControlFace   = "expression:happy"
)

type liveControlCase struct {
	name     string
	message  string
	want     []string
	noSkills bool
	silent   bool
	answer   bool
}

type liveControlResult struct {
	out       ChatOutput
	sent      []string
	spoken    string
	first     time.Duration
	total     time.Duration
	err       error
}

// TestLiveDeviceControlSelection exercises the actual ADK and control
// pipeline, with a real model but simulated device dispatch and duplex TTS.
// It is deliberately opt-in: no ordinary CI calls to paid providers.
func TestLiveDeviceControlSelection(t *testing.T) {
	if os.Getenv("PERSONAOS_TEST_DEVICE_CONTROLS") != "1" {
		t.Skip("paid device control selection probe")
	}
	key := os.Getenv("PERSONAOS_LLM_API_KEY")
	if key == "" {
		t.Fatal("PERSONAOS_LLM_API_KEY is required")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	chatModel := newSeedDemoChatModel(t, ctx, key)
	cases := []liveControlCase{
		{name: "silent-action", message: "举起一只手，不要说话。", want: []string{liveControlAction}, silent: true},
		{name: "silent-expression", message: "显示开心表情，不要说话。", want: []string{liveControlFace}, silent: true},
		{name: "action-and-answer", message: "先举手，再告诉我一加一等于几。", want: []string{liveControlAction}, answer: true},
		{name: "combined", message: "先举手，再显示开心表情，最后告诉我一加一等于几。", want: []string{liveControlAction, liveControlFace}, answer: true},
		{name: "no-controls-requested", message: "只回答一加一等于几，不要动作或表情。", answer: true},
		{name: "unsupported-action", message: "向前走三步，如果做不到请直接告诉我，不要做其他动作或表情。"},
		{name: "no-capabilities", message: "举手，如果不能举手请告诉我。", noSkills: true},
		{name: "repeat-combined", message: "先举手，再显示开心表情，然后告诉我一加一等于几。", want: []string{liveControlAction, liveControlFace}, answer: true},
	}
	passed := 0
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result := runLiveControlCase(ctx, chatModel, tc)
			t.Logf("controls=%v reply=%q simulated_tts=%q first_control_ms=%d total_ms=%d err=%v",
				result.sent, result.out.Reply, result.spoken, result.first.Milliseconds(), result.total.Milliseconds(), result.err)
			if !matchesLiveControlCase(tc, result) {
				t.Error("control selection or reply mismatch")
				return
			}
			passed++
		})
	}
	t.Logf("SUMMARY device_control_selection correct=%d/%d", passed, len(cases))
}

func runLiveControlCase(ctx context.Context, chatModel model.AgenticModel, tc liveControlCase) liveControlResult {
	ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	start := time.Now()
	var result liveControlResult
	ctx = WithDeviceSkillResolver(ctx, func(domain.PublishedDeviceConfig) DeviceSkillPlan {
		if tc.noSkills {
			return DeviceSkillPlan{}
		}
		return DeviceSkillPlan{
			MaxControls: 2,
			Skills: []DeviceSkill{
				{Reference: liveControlAction, Name: "举手", Description: "举起一只手；本轮动作最多一次。"},
				{Reference: liveControlFace, Name: "开心表情", Description: "显示开心表情；本轮表情最多一次。"},
			},
			Dispatch: func(ref string) error {
				if len(result.sent) == 0 {
					result.first = time.Since(start)
				}
				result.sent = append(result.sent, ref)
				return nil
			},
		}
	})
	config := &fakeConfigReader{value: domain.PublishedDeviceConfig{
		DeviceType: domain.DeviceType{ID: 7},
		Character:  domain.Character{ID: 9, Name: streamTestCharacter, Persona: "自然友好，按用户要求简短回答。"},
		Voice:      &domain.Resource{Provider: expressiveTestProvider, Reference: streamTestVoice, Enabled: true},
	}}
	client := &expressiveStubClient{duplexClientStub: duplexClientStub{stream: &duplexStreamStub{chunks: make(chan string)}}, inline: true}
	voice := NewVoiceUsecase(config, nil, func(string) (tts.Client, error) {
		return client, nil
	}, audio.Format{})
	var spoken strings.Builder
	result.out, result.err = voice.DeviceReplyRuntime(NewChatUsecase(config, chatModel))(ctx, ChatInput{DeviceTypeID: 7, Message: tc.message}, func(chunk audio.Chunk) error {
		spoken.Write(chunk.Data)
		return nil
	})
	result.spoken, result.total = spoken.String(), time.Since(start)
	return result
}

func matchesLiveControlCase(tc liveControlCase, result liveControlResult) bool {
	if result.err != nil || !slices.Equal(tc.want, result.sent) || result.out.DeviceControls != len(tc.want) {
		return false
	}
	if strings.Contains(result.out.Reply, "@{") || strings.Contains(result.spoken, "@{") {
		return false
	}
	if tc.silent {
		return strings.TrimSpace(result.out.Reply) == "" && result.spoken == ""
	}
	if strings.TrimSpace(result.out.Reply) == "" || result.spoken == "" {
		return false
	}
	return !tc.answer || strings.ContainsAny(result.out.Reply, "2二两")
}
