package usecase

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/NSObjects/go-speech/audio"
	"github.com/NSObjects/go-speech/tts"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"

	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
)

const (
	runtimeForwardRef    = "action:forward"
	runtimeForwardMarker = "@{action:forward}"
	runtimeAnswer        = "一加一等于二。"
)

type skillStreamModel struct {
	fakeChatModel
	parts []string
	calls int
}

func (m *skillStreamModel) Stream(_ context.Context, messages []*schema.AgenticMessage, _ ...model.Option) (*schema.StreamReader[*schema.AgenticMessage], error) {
	m.last = messages
	m.calls++
	parts := make([]*schema.AgenticMessage, 0, len(m.parts))
	for _, part := range m.parts {
		parts = append(parts, testAssistantMessage(part, nil))
	}
	return schema.StreamReaderFromArray(parts), nil
}

func TestDeviceSkillVoiceRuntime(t *testing.T) {
	for _, tc := range []struct {
		name     string
		parts    []string
		reply    string
		commands bool
		count    int
		open     bool
		fail     bool
	}{
		{name: "silent", parts: []string{"@{action:for", "ward}"}, commands: true, count: 1},
		{name: "mixed", parts: []string{runtimeForwardMarker, runtimeAnswer}, reply: runtimeAnswer, commands: true, count: 1, open: true},
		{name: "unavailable", parts: []string{"@{action:forward}不能执行。"}, reply: "不能执行。", open: true},
		{name: "unknown", parts: []string{"@{action:other}"}, commands: true, fail: true},
		{name: "empty", parts: []string{""}, commands: true, fail: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkDeviceSkillVoice(t, tc.parts, tc.reply, tc.commands, tc.count, tc.open, tc.fail)
		})
	}
}

func checkDeviceSkillVoice(t *testing.T, parts []string, want string, commands bool, count int, open, fail bool) {
	t.Helper()
	cfg := &fakeConfigReader{value: domain.PublishedDeviceConfig{
		Character: domain.Character{ID: 9, Name: streamTestCharacter, Persona: streamTestPersona},
		Voice:     &domain.Resource{Provider: streamTestProvider, Reference: streamTestVoice, Enabled: true},
	}}
	chatModel := &skillStreamModel{parts: parts}
	chat := NewChatUsecase(cfg, chatModel)
	opened := make(chan time.Time, 1)
	voice := NewVoiceUsecase(cfg, nil, func(string) (tts.Client, error) {
		return &duplexClientStub{stream: &duplexStreamStub{chunks: make(chan string)}, deadline: opened}, nil
	}, audio.Format{})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var actions []string
	ctx = WithDeviceSkillResolver(ctx, func(domain.PublishedDeviceConfig) DeviceSkillPlan {
		if !commands {
			return DeviceSkillPlan{}
		}
		return DeviceSkillPlan{
			Skills: []DeviceSkill{{Reference: runtimeForwardRef, Name: "前进"}},
			Dispatch: func(ref string) error {
				actions = append(actions, ref)
				return nil
			},
		}
	})
	var spoken strings.Builder
	out, err := voice.DeviceReplyRuntime(chat)(ctx, ChatInput{DeviceTypeID: 7, Message: streamTestMessage}, func(chunk audio.Chunk) error {
		spoken.Write(chunk.Data)
		return nil
	})
	if (err != nil) != fail || out.Reply != want || out.DeviceActions != count || spoken.String() != want || len(actions) != count || (len(opened) != 0) != open {
		t.Fatalf("out=%+v err=%v spoken=%q actions=%v open=%d", out, err, spoken.String(), actions, len(opened))
	}
	if chatModel.calls != 1 || len(chatModel.last) == 0 {
		t.Fatalf("model calls=%d", chatModel.calls)
	}
	prompt := testMessageText(chatModel.last[0])
	if strings.Contains(prompt, runtimeForwardMarker) != commands {
		t.Fatal("prompt did not match current hardware capabilities")
	}
}

func TestDeviceSkillStreamPreservesSpeechControls(t *testing.T) {
	var order []string
	ctx := WithDeviceSkillResolver(t.Context(), func(domain.PublishedDeviceConfig) DeviceSkillPlan {
		return DeviceSkillPlan{
			Skills: []DeviceSkill{{Reference: runtimeForwardRef}},
			Dispatch: func(ref string) error {
				order = append(order, ref)
				return nil
			},
		}
	})
	turn := newDeviceSkillTurn(ctx, domain.PublishedDeviceConfig{})
	turn.decoder.PreserveSpeech = true
	emit := turn.wrap(ctx, func(text string) error {
		order = append(order, text)
		return nil
	})
	if err := emit(runtimeForwardMarker + "@{08}你好"); err != nil {
		t.Fatal(err)
	}
	reply, err := turn.finish(ctx, "")
	if err != nil || reply != "@{08}你好" || len(order) != 3 || order[0] != runtimeForwardRef {
		t.Fatalf("reply=%q order=%v err=%v", reply, order, err)
	}
}
