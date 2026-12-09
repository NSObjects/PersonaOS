package usecase

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/NSObjects/go-speech/audio"
	"github.com/NSObjects/go-speech/tts"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/control"
	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
)

const (
	unavailableSpeech = "speech setup unavailable"
	factoryErrorMode  = "factory_error"
)

func TestSilentControlDoesNotRequireSpeechPreparation(t *testing.T) {
	for _, mode := range []string{"missing_voice", "disabled_voice", "missing_factory", factoryErrorMode, "no_duplex", "snapshot_error"} {
		t.Run(mode, func(t *testing.T) {
			testControlOnlyReply(t, mode, false)
			testControlOnlyReply(t, mode, true)
		})
	}
}

func testControlOnlyReply(t *testing.T, mode string, spoken bool) {
	t.Helper()
	failure := errors.New(unavailableSpeech)
	voice, config := unavailableVoiceFixture(mode, failure)
	var submitted int
	ctx := WithDeviceSkillResolver(t.Context(), func(domain.PublishedDeviceConfig) DeviceSkillPlan {
		return DeviceSkillPlan{
			Skills: []DeviceSkill{{Reference: runtimeGestureRef, Name: runtimeWaveName}},
			Dispatch: func(string) error {
				submitted++
				return nil
			},
		}
	})
	raw := control.FormatMarker(control.Event{Kind: control.Action, Value: runtimeWaveCode})
	if spoken {
		raw += streamTestMessage
	}
	model := &deviceControlTestModel{raw: raw}
	out, err := voice.DeviceReplyRuntime(NewChatUsecase(config, model))(ctx, ChatInput{DeviceTypeID: 7, Message: streamTestMessage}, func(audio.Chunk) error {
		t.Error("unexpected synthesized audio")
		return nil
	})
	if submitted != 1 {
		t.Fatalf("control submitted %d times: %v", submitted, err)
	}
	if spoken {
		if err == nil || out.DeviceControls != 0 {
			t.Fatalf("missing speech reported as delivered: %+v %v", out, err)
		}
		return
	}
	if err != nil || out.DeviceControls != 1 || strings.TrimSpace(out.Reply) != "" {
		t.Fatalf("silent control failed: %+v %v", out, err)
	}
}

type nonDuplexFixture struct {
	tts.Client
}

func unavailableVoiceFixture(mode string, failure error) (*VoiceUsecase, *fakeConfigReader) {
	config := &fakeConfigReader{value: domain.PublishedDeviceConfig{
		DeviceType: domain.DeviceType{ID: 7},
		Character:  domain.Character{ID: 9, Name: streamTestCharacter, Persona: streamTestPersona},
		Voice:      &domain.Resource{Provider: streamTestProvider, Reference: streamTestVoice, Enabled: true},
	}}
	var factory VoiceSynthFactory
	switch mode {
	case "missing_voice":
		config.value.Voice = nil
	case "disabled_voice":
		config.value.Voice.Enabled = false
	case factoryErrorMode:
		factory = func(string) (tts.Client, error) { return nil, failure }
	case "no_duplex":
		factory = func(string) (tts.Client, error) { return &nonDuplexFixture{}, nil }
	}
	voice := NewVoiceUsecase(config, nil, factory, audio.Format{})
	if mode == "snapshot_error" {
		voice.WithRuntimeResolver(func(context.Context) (VoiceRuntime, error) {
			return VoiceRuntime{}, failure
		})
	}
	return voice, config
}

func TestUnavailableSpeechWithoutControlsDoesNotRunModel(t *testing.T) {
	failure := errors.New(unavailableSpeech)
	voice, config := unavailableVoiceFixture(factoryErrorMode, failure)
	for _, device := range []bool{false, true} {
		model := &deviceControlTestModel{raw: streamTestMessage}
		chat := NewChatUsecase(config, model)
		run := voice.ReplyRuntime(chat)
		if device {
			run = voice.DeviceReplyRuntime(chat)
		}
		_, err := run(t.Context(), ChatInput{DeviceTypeID: 7, Message: streamTestMessage}, func(audio.Chunk) error {
			t.Error("unexpected synthesized audio")
			return nil
		})
		if !errors.Is(err, failure) || len(model.last) != 0 {
			t.Fatalf("device=%t model called or error lost: %v", device, err)
		}
	}
}

func TestSpeechPreparationReleasesFailedSnapshot(t *testing.T) {
	failure := errors.New(unavailableSpeech)
	voice, config := unavailableVoiceFixture(factoryErrorMode, failure)
	var released int
	voice.WithRuntimeResolver(func(context.Context) (VoiceRuntime, error) {
		return VoiceRuntime{
			Factory: func(string) (tts.Client, error) { return nil, failure },
			Release: func() { released++ },
		}, nil
	})
	_, release, err := voice.prepareReplySpeech(t.Context(), config.value)
	release()
	if !errors.Is(err, failure) || released != 1 {
		t.Fatalf("failed preparation released %d generations: %v", released, err)
	}
}
