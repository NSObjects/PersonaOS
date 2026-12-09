package usecase

import (
	"context"
	"errors"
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
	runtimeLowerRef   = "action:lower_hand"
	runtimeLowerCode  = "lower_hand"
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
	testCharacterModes(t, testDeviceControlReplyModes)
}

func testDeviceControlReplyModes(t *testing.T, structured bool) {
	t.Helper()
	for _, expressive := range []bool{false, true} {
		for _, silent := range []bool{false, true} {
			testDeviceControlReply(t, expressive, silent, false, false, structured)
			testDeviceControlReply(t, expressive, silent, false, true, structured)
		}
	}
}

func testDeviceControlReply(t *testing.T, expressive, silent, unknown, duplicate, structured bool) {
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
			Skills: []DeviceSkill{{Reference: runtimeGestureRef, Name: runtimeWaveName}},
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
		Character:  runtimeTestCharacter(domain.Character{ID: 9, Name: streamTestCharacter, Persona: streamTestPersona}, structured),
		Voice:      &domain.Resource{Provider: provider, Reference: streamTestVoice, Enabled: true},
	}}
	raw, marker, wantText, wantAudio := deviceControlTestOutput(expressive, silent, unknown, duplicate)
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
	assertDeviceControlInstruction(t, m.last, marker, structured)
}

func deviceControlTestOutput(expressive, silent, unknown, duplicate bool) (string, string, string, string) {
	action := control.Event{Kind: control.Action, Value: runtimeWaveCode}
	marker := control.FormatMarker(action)
	raw, wantText, wantAudio := marker, "", ""
	if duplicate {
		raw += marker
	}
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
	return raw, marker, wantText, wantAudio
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
	testCharacterModes(t, testDeviceControlReplyRejectsUnknown)
}

func testDeviceControlReplyRejectsUnknown(t *testing.T, structured bool) {
	t.Helper()
	for _, expressive := range []bool{false, true} {
		testDeviceControlReply(t, expressive, true, true, false, structured)
	}
}

func TestDeviceControlTurnRejectsUnavailableAndCanceledEvents(t *testing.T) {
	var sent int
	resolve := func(domain.PublishedDeviceConfig) DeviceSkillPlan {
		return DeviceSkillPlan{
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
	if err := turn.submit(ctx, event); err != nil {
		t.Fatal(err)
	}
	if err := turn.submit(ctx, event); err != nil || sent != 1 || turn.count() != 1 {
		t.Fatalf("duplicate was not idempotent: %d %v", sent, err)
	}
	if err := turn.submit(canceled, event); err == nil || sent != 1 {
		t.Fatalf("canceled duplicate was accepted: %d %v", sent, err)
	}
}

func assertDeviceControlInstruction(t *testing.T, messages []*schema.AgenticMessage, marker string, structured bool) {
	t.Helper()
	instruction := testMessageText(messages[0])
	for _, want := range []string{marker, "本轮动作最多一次"} {
		if !strings.Contains(instruction, want) {
			t.Fatalf("missing instruction %q", want)
		}
	}
	fact := "设备轮次 1：" + runtimeGestureRef + "，状态 accepted"
	if !structured {
		if !strings.Contains(instruction, fact) {
			t.Fatal("missing legacy action history")
		}
		return
	}
	if strings.Contains(instruction, fact) {
		t.Fatal("structured action fact was injected into system instructions")
	}
	for _, message := range messages[1:] {
		if message.Role == schema.AgenticRoleTypeUser && strings.Contains(testMessageText(message), fact) {
			return
		}
	}
	t.Fatal("missing structured action history")
}

func TestDeviceControlTurnRequiresDispatch(t *testing.T) {
	ctx := WithDeviceReplyProgress(t.Context(), nil)
	ctx = WithDeviceSkillResolver(ctx, func(domain.PublishedDeviceConfig) DeviceSkillPlan {
		return DeviceSkillPlan{
			Skills: []DeviceSkill{{Reference: runtimeGestureRef, Name: runtimeWaveName}},
		}
	})
	if newDeviceControlTurn(ctx, domain.PublishedDeviceConfig{}) != nil {
		t.Fatal("device plan without dispatcher was enabled")
	}
}

func TestVoiceWithoutControlsRejectsUnapprovedHardwareMarkers(t *testing.T) {
	testCharacterModes(t, testVoiceWithoutControlsModes)
}

func testVoiceWithoutControlsModes(t *testing.T, structured bool) {
	t.Helper()
	for _, device := range []bool{false, true} {
		testVoiceWithoutControls(t, device, structured)
	}
}

func testVoiceWithoutControls(t *testing.T, device, structured bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	config := &fakeConfigReader{value: domain.PublishedDeviceConfig{
		Character: runtimeTestCharacter(domain.Character{ID: 9, Name: streamTestCharacter, Persona: streamTestPersona}, structured),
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
	if device {
		if err == nil || spoken.Len() != 0 || out.DeviceControls != 0 {
			t.Fatalf("unapproved device command leaked speech: out=%+v spoken=%q err=%v", out, spoken.String(), err)
		}
		return
	}
	if err != nil || out.Reply != streamTestMessage || spoken.String() != streamTestMessage || out.DeviceControls != 0 {
		t.Fatalf("device=%t out=%+v spoken=%q err=%v", device, out, spoken.String(), err)
	}
}

func TestCombinedCharacterControlsPreserveSpeechAndDispatchOrder(t *testing.T) {
	testCharacterModes(t, testCombinedCharacterControls)
}

func testCombinedCharacterControls(t *testing.T, structured bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	expressionRef := string(control.Expression) + ":" + expressiveHappyCode
	var submitted []string
	ctx = WithDeviceSkillResolver(ctx, func(domain.PublishedDeviceConfig) DeviceSkillPlan {
		return DeviceSkillPlan{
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
		Character:  runtimeTestCharacter(domain.Character{ID: 9, Name: streamTestCharacter, Persona: streamTestPersona}, structured),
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

func TestDeviceControlPerKindAttempts(t *testing.T) {
	expressionRef := string(control.Expression) + ":" + expressiveHappyCode
	var submitted []string
	ctx := WithDeviceReplyProgress(t.Context(), nil)
	ctx = WithDeviceSkillResolver(ctx, func(domain.PublishedDeviceConfig) DeviceSkillPlan {
		return DeviceSkillPlan{
			Skills: []DeviceSkill{
				{Reference: runtimeGestureRef, Name: runtimeWaveName},
				{Reference: runtimeLowerRef, Name: "放手"},
				{Reference: expressionRef, Name: expressiveHappyCode},
			},
			Dispatch: func(ref string) error {
				submitted = append(submitted, ref)
				return nil
			},
		}
	})
	turn := newDeviceControlTurn(ctx, domain.PublishedDeviceConfig{})
	action := control.Event{Kind: control.Action, Value: runtimeWaveCode}
	expression := control.Event{Kind: control.Expression, Value: expressiveHappyCode}
	for _, event := range []control.Event{action, action, expression, expression} {
		if err := turn.submit(ctx, event); err != nil {
			t.Fatal(err)
		}
	}
	if err := turn.submit(ctx, control.Event{Kind: control.Action, Value: runtimeLowerCode}); err == nil {
		t.Fatal("conflicting action was allowed")
	}
	if !slices.Equal(submitted, []string{runtimeGestureRef, expressionRef}) || turn.count() != 2 {
		t.Fatalf("submissions=%v count=%d", submitted, turn.count())
	}
}

func TestDeviceControlAmbiguousWriteCannotRetry(t *testing.T) {
	var attempts int
	failure := errors.New("ambiguous transport write")
	ctx := WithDeviceReplyProgress(t.Context(), nil)
	ctx = WithDeviceSkillResolver(ctx, func(domain.PublishedDeviceConfig) DeviceSkillPlan {
		return DeviceSkillPlan{
			Skills: []DeviceSkill{{Reference: runtimeGestureRef, Name: runtimeWaveName}},
			Dispatch: func(string) error {
				attempts++
				return failure
			},
		}
	})
	turn := newDeviceControlTurn(ctx, domain.PublishedDeviceConfig{})
	event := control.Event{Kind: control.Action, Value: runtimeWaveCode}
	if err := turn.submit(ctx, event); !errors.Is(err, failure) {
		t.Fatalf("transport failure lost: %v", err)
	}
	if err := turn.submit(ctx, event); err == nil || attempts != 1 || turn.count() != 0 {
		t.Fatalf("ambiguous write retried: attempts=%d count=%d err=%v", attempts, turn.count(), err)
	}
}

func TestDeviceControlAndSpeechSubmissionOrder(t *testing.T) {
	for _, expressive := range []bool{false, true} {
		testControlAndSpeechSubmissionOrder(t, expressive)
	}
}

func testControlAndSpeechSubmissionOrder(t *testing.T, expressive bool) {
	t.Helper()
	ctx := WithDeviceReplyProgress(t.Context(), nil)
	var before, after strings.Builder
	var submitted int
	ctx = WithDeviceSkillResolver(ctx, func(domain.PublishedDeviceConfig) DeviceSkillPlan {
		return DeviceSkillPlan{
			Skills: []DeviceSkill{{Reference: runtimeGestureRef, Name: runtimeWaveName}},
			Dispatch: func(ref string) error {
				if ref != runtimeGestureRef || before.String() != gateTestPrefix {
					t.Errorf("control submitted at unexpected text boundary: %q %q", ref, before.String())
				}
				submitted++
				return nil
			},
		}
	})
	active := domain.PublishedDeviceConfig{
		DeviceType: domain.DeviceType{ID: 7},
		Character:  domain.Character{ID: 9, Name: streamTestCharacter, Persona: streamTestPersona},
	}
	config := &fakeConfigReader{value: active}
	marker := control.FormatMarker(control.Event{Kind: control.Action, Value: runtimeWaveCode})
	chat := NewChatUsecase(config, &deviceControlTestModel{raw: gateTestPrefix + marker + gateTestSuffix})
	in := ChatInput{DeviceTypeID: 7, Message: streamTestMessage, spoken: true, expressive: expressive}
	in.deviceControls = newDeviceControlTurn(ctx, active)
	result := runSpeechReply(ctx, chat, in, active, func(text string, _ bool) error {
		if submitted == 0 {
			before.WriteString(text)
		} else {
			after.WriteString(text)
		}
		return nil
	}, time.Now())
	if result.err != nil || result.deviceControls != 1 || submitted != 1 ||
		result.reply != gateTestPrefix+gateTestSuffix || before.String() != gateTestPrefix || after.String() != gateTestSuffix {
		t.Fatalf("expressive=%t reply=%q before=%q after=%q submitted=%d err=%v", expressive, result.reply, before.String(), after.String(), submitted, result.err)
	}
}

func TestDeviceControlDecisionsAreNotTransportReceipts(t *testing.T) {
	var decisions []DeviceControlDecision
	dispatchErr := errors.New("transport failed")
	ctx := WithExecutionObserver(WithDeviceReplyProgress(t.Context(), nil), func(event ExecutionEvent) {
		if event.ControlDecision != nil {
			decisions = append(decisions, *event.ControlDecision)
		}
	})
	expressionRef := string(control.Expression) + ":" + expressiveHappyCode
	ctx = WithDeviceSkillResolver(ctx, func(domain.PublishedDeviceConfig) DeviceSkillPlan {
		return DeviceSkillPlan{
			Skills: []DeviceSkill{
				{Reference: runtimeGestureRef, Name: runtimeWaveName},
				{Reference: runtimeLowerRef, Name: "放手"},
				{Reference: expressionRef, Name: expressiveHappyCode},
			},
			Dispatch: func(ref string) error {
				if ref == expressionRef {
					return dispatchErr
				}
				return nil
			},
		}
	})
	turn := newDeviceControlTurn(ctx, domain.PublishedDeviceConfig{})
	action := control.Event{Kind: control.Action, Value: runtimeWaveCode}
	for i, event := range []control.Event{
		action, action,
		{Kind: control.Action, Value: runtimeLowerCode},
		{Kind: control.Expression, Value: expressiveHappyCode},
		{Kind: control.Action, Value: "not_authorized"},
	} {
		err := turn.submit(ctx, event)
		if (err == nil) != (i < 2) {
			t.Fatalf("submission %d: unexpected error %v", i, err)
		}
		if event.Kind == control.Expression && !errors.Is(err, dispatchErr) {
			t.Fatalf("dispatch error lost: %v", err)
		}
	}
	want := []DeviceControlDecision{
		{Kind: control.Action, Reference: runtimeGestureRef, Outcome: DeviceControlSubmitted},
		{Kind: control.Action, Reference: runtimeGestureRef, Outcome: DeviceControlDuplicateIgnored},
		{Kind: control.Action, Reference: runtimeLowerRef, Outcome: DeviceControlBudgetExceeded},
		{Kind: control.Expression, Reference: expressionRef, Outcome: DeviceControlDispatchFailed},
		{Kind: control.Action, Outcome: DeviceControlUnauthorized},
	}
	if !slices.Equal(decisions, want) || turn.count() != 1 {
		t.Fatalf("decisions=%+v count=%d", decisions, turn.count())
	}
}
