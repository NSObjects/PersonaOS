package usecase

import (
	"context"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/NSObjects/go-speech/audio"
	"github.com/NSObjects/go-speech/tts"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/control"
	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
)

const (
	runtimeGestureRef = "action:wave"
	runtimeWaveCode   = "wave"
	runtimeWaveName   = "挥手"
	duplicateRef      = "action:duplicate"
	duplicateName     = "重复"
)

type deviceControlTestModel struct {
	fakeChatModel
	raw string
}

func (m *deviceControlTestModel) Stream(_ context.Context, messages []*schema.AgenticMessage, _ ...model.Option) (*schema.StreamReader[*schema.AgenticMessage], error) {
	m.last = messages
	return schema.StreamReaderFromArray([]*schema.AgenticMessage{testAssistantMessage(m.raw, nil)}), nil
}

func TestDeviceControlReplyWithoutOrWithSpeech(t *testing.T) {
	for _, expressive := range []bool{false, true} {
		for _, silent := range []bool{false, true} {
			testDeviceControlReply(t, expressive, silent, false)
		}
	}
}

func testDeviceControlReply(t *testing.T, expressive, silent, unknown bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var sent atomic.Int32
	ctx = WithDeviceActionHistory(ctx, []DeviceActionFact{{Turn: 1, Reference: runtimeGestureRef, Status: "accepted"}})
	ctx = WithDeviceSkillResolver(ctx, func(active domain.PublishedDeviceConfig) DeviceSkillPlan {
		if active.DeviceType.ID != 7 {
			t.Errorf("unexpected snapshot: %v", active.DeviceType.ID)
		}
		return DeviceSkillPlan{
			MaxControls: 1,
			Skills:      []DeviceSkill{{Reference: runtimeGestureRef, Name: runtimeWaveName}},
			Dispatch: func(ref string) error {
				if ref != runtimeGestureRef {
					t.Errorf("unexpected reference: %q", ref)
				}
				sent.Add(1)
				return nil
			},
		}
	})
	provider := streamTestProvider
	if expressive {
		provider = expressiveTestProvider
	}
	config := &fakeConfigReader{value: domain.PublishedDeviceConfig{
		DeviceType: domain.DeviceType{ID: 7},
		Character:  domain.Character{ID: 9, Name: streamTestCharacter, Persona: streamTestPersona},
		Voice:      &domain.Resource{Provider: provider, Reference: streamTestVoice, Enabled: true},
	}}
	action := control.Event{Kind: control.Action, Value: runtimeWaveCode}
	marker := control.FormatMarker(action)
	raw, wantText, wantAudio := marker, "", ""
	if !silent {
		wantText, wantAudio = streamTestMessage, streamTestMessage
		if expressive {
			raw += control.FormatMarker(control.Event{Kind: control.Voice, Value: expressiveHappyCode})
			wantAudio = "[happy]" + wantAudio
		}
		raw += wantText
	}
	if unknown {
		raw = control.FormatMarker(control.Event{Kind: control.Action, Value: "unknown_gesture"})
	}
	m := &deviceControlTestModel{raw: raw}
	opened := make(chan time.Time, 1)
	client := &expressiveStubClient{duplexClientStub: duplexClientStub{stream: &duplexStreamStub{chunks: make(chan string)}, deadline: opened}, inline: expressive}
	voice := NewVoiceUsecase(config, nil, func(string) (tts.Client, error) {
		return client, nil
	}, audio.Format{})
	var spoken strings.Builder
	out, err := voice.DeviceReplyRuntime(NewChatUsecase(config, m))(ctx, ChatInput{DeviceTypeID: 7, Message: streamTestMessage}, func(chunk audio.Chunk) error {
		if sent.Load() != 1 {
			t.Errorf("audio arrived before device submission")
		}
		spoken.Write(chunk.Data)
		return nil
	})
	assertDeviceControlReply(t, unknown, silent, out, err, sent.Load(), len(opened), spoken.String(), wantText, wantAudio)
	assertDeviceControlInstruction(t, testMessageText(m.last[0]), marker)
}

func assertDeviceControlReply(t *testing.T, unknown, silent bool, out ChatOutput, err error, sent int32, opens int, spoken, wantText, wantAudio string) {
	t.Helper()
	if unknown {
		if err == nil || sent != 0 || opens != 0 || spoken != "" {
			t.Fatalf("unknown control: out=%+v audio=%q sent=%d opens=%d err=%v", out, spoken, sent, opens, err)
		}
		return
	}
	if err != nil || out.Reply != wantText || out.DeviceControls != 1 || sent != 1 || spoken != wantAudio {
		t.Fatalf("silent=%t out=%+v audio=%q sent=%d err=%v", silent, out, spoken, sent, err)
	}
	if (opens == 0) != silent {
		t.Fatalf("silent=%t opens=%d unexpected TTS lifecycle", silent, opens)
	}
}

func TestDeviceControlReplyRejectsUnknownOnly(t *testing.T) {
	for _, expressive := range []bool{false, true} {
		testDeviceControlReply(t, expressive, true, true)
	}
}

func TestDeviceControlTurnRejectsUnavailableAndCanceledEvents(t *testing.T) {
	var sent int
	resolve := func(domain.PublishedDeviceConfig) DeviceSkillPlan {
		return DeviceSkillPlan{
			MaxControls: 2,
			Skills: []DeviceSkill{
				{Reference: runtimeGestureRef, Name: runtimeWaveName},
				{Reference: duplicateRef, Name: duplicateName},
				{Reference: duplicateRef, Name: duplicateName},
				{Reference: "system:unknown", Name: "非法"},
			},
			Dispatch: func(string) error { sent++; return nil },
		}
	}
	ctx := WithDeviceSkillResolver(t.Context(), resolve)
	if newDeviceControlTurn(ctx, domain.PublishedDeviceConfig{}) != nil {
		t.Fatal("web context exposed hardware controls")
	}
	ctx = WithDeviceReplyProgress(ctx, nil)
	turn := newDeviceControlTurn(ctx, domain.PublishedDeviceConfig{})
	if turn == nil || len(turn.capabilities.Entries()) != 1 {
		t.Fatalf("unexpected capabilities: %+v", turn)
	}
	if err := turn.submit(ctx, control.Event{Kind: control.Action, Value: "duplicate"}); err == nil || sent != 0 {
		t.Fatalf("ambiguous reference submitted: %d %v", sent, err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	event := control.Event{Kind: control.Action, Value: runtimeWaveCode}
	if err := turn.submit(canceled, event); err == nil || sent != 0 {
		t.Fatalf("canceled event submitted: %d %v", sent, err)
	}
	for range turn.limit {
		if err := turn.submit(ctx, event); err != nil {
			t.Fatal(err)
		}
	}
	if err := turn.submit(ctx, event); err == nil || sent != turn.limit {
		t.Fatalf("turn limit not enforced: %d %v", sent, err)
	}
}

func assertDeviceControlInstruction(t *testing.T, instruction, marker string) {
	t.Helper()
	for _, want := range []string{marker, "本轮设备控制最多 1 次", "设备轮次 1：" + runtimeGestureRef + "，状态 accepted"} {
		if !strings.Contains(instruction, want) {
			t.Fatalf("missing instruction %q", want)
		}
	}
}

func TestDeviceControlTurnRequiresPositiveBudget(t *testing.T) {
	ctx := WithDeviceReplyProgress(t.Context(), nil)
	ctx = WithDeviceSkillResolver(ctx, func(domain.PublishedDeviceConfig) DeviceSkillPlan {
		return DeviceSkillPlan{
			Skills:   []DeviceSkill{{Reference: runtimeGestureRef, Name: runtimeWaveName}},
			Dispatch: func(string) error { t.Fatal("zero-budget dispatch"); return nil },
		}
	})
	if newDeviceControlTurn(ctx, domain.PublishedDeviceConfig{}) != nil {
		t.Fatal("zero-budget device plan was enabled")
	}
}

func TestVoiceWithoutControlsDropsUnapprovedMarkers(t *testing.T) {
	for _, device := range []bool{false, true} {
		testVoiceWithoutControls(t, device)
	}
}

func testVoiceWithoutControls(t *testing.T, device bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	config := &fakeConfigReader{value: domain.PublishedDeviceConfig{
		Character: domain.Character{ID: 9, Name: streamTestCharacter, Persona: streamTestPersona},
		Voice:     &domain.Resource{Provider: streamTestProvider, Reference: streamTestVoice, Enabled: true},
	}}
	marker := control.FormatMarker(control.Event{Kind: control.Action, Value: runtimeWaveCode})
	voice := NewVoiceUsecase(config, nil, func(string) (tts.Client, error) {
		return &duplexClientStub{stream: &duplexStreamStub{chunks: make(chan string)}}, nil
	}, audio.Format{})
	chat := NewChatUsecase(config, &deviceControlTestModel{raw: marker + streamTestMessage})
	run := voice.ReplyRuntime(chat)
	if device {
		run = voice.DeviceReplyRuntime(chat)
	}
	var spoken strings.Builder
	out, err := run(ctx, ChatInput{DeviceTypeID: 7, Message: streamTestMessage}, func(chunk audio.Chunk) error {
		spoken.Write(chunk.Data)
		return nil
	})
	if err != nil || out.Reply != streamTestMessage || spoken.String() != streamTestMessage || out.DeviceControls != 0 {
		t.Fatalf("device=%t out=%+v spoken=%q err=%v", device, out, spoken.String(), err)
	}
}

func TestCombinedCharacterControlsPreserveSpeechAndDispatchOrder(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	expressionRef := string(control.Expression) + ":" + expressiveHappyCode
	var submitted []string
	ctx = WithDeviceSkillResolver(ctx, func(domain.PublishedDeviceConfig) DeviceSkillPlan {
		return DeviceSkillPlan{
			MaxControls: 2,
			Skills: []DeviceSkill{
				{Reference: runtimeGestureRef, Name: runtimeWaveName},
				{Reference: expressionRef, Name: expressiveHappyCode},
			},
			Dispatch: func(ref string) error {
				submitted = append(submitted, ref)
				return nil
			},
		}
	})
	config := &fakeConfigReader{value: domain.PublishedDeviceConfig{
		DeviceType: domain.DeviceType{ID: 7},
		Character:  domain.Character{ID: 9, Name: streamTestCharacter, Persona: streamTestPersona},
		Voice:      &domain.Resource{Provider: expressiveTestProvider, Reference: streamTestVoice, Enabled: true},
	}}
	raw := control.FormatMarker(control.Event{Kind: control.Action, Value: runtimeWaveCode}) +
		control.FormatMarker(control.Event{Kind: control.Expression, Value: expressiveHappyCode}) +
		control.FormatMarker(control.Event{Kind: control.Sound, Value: expressiveLaughsCode}) +
		control.FormatMarker(control.Event{Kind: control.Voice, Value: expressiveHappyCode}) + streamTestMessage
	client := &expressiveStubClient{duplexClientStub: duplexClientStub{stream: &duplexStreamStub{chunks: make(chan string)}}, inline: true}
	voice := NewVoiceUsecase(config, nil, func(string) (tts.Client, error) { return client, nil }, audio.Format{})
	var spoken strings.Builder
	out, err := voice.DeviceReplyRuntime(NewChatUsecase(config, &deviceControlTestModel{raw: raw}))(ctx, ChatInput{DeviceTypeID: 7, Message: streamTestMessage}, func(chunk audio.Chunk) error {
		spoken.Write(chunk.Data)
		return nil
	})
	if err != nil || out.Reply != streamTestMessage || out.DeviceControls != 2 ||
		spoken.String() != "[laughs][happy]"+streamTestMessage ||
		!slices.Equal(submitted, []string{runtimeGestureRef, expressionRef}) {
		t.Fatalf("out=%+v spoken=%q controls=%v err=%v", out, spoken.String(), submitted, err)
	}
}
