package usecase

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/NSObjects/go-speech/audio"
	"github.com/NSObjects/go-speech/tts"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/control"
	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/voiceconfig"
	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
)

const (
	seedReadbackFirstClause  = "下午2点在公园见面。"
	seedReadbackSecondClause = "请带上雨伞。"
	seedReadbackText         = seedReadbackFirstClause + seedReadbackSecondClause
)

type seedReadbackModel struct {
	fakeChatModel
}

func (*seedReadbackModel) Stream(context.Context, []*schema.AgenticMessage, ...model.Option) (*schema.StreamReader[*schema.AgenticMessage], error) {
	// A scripted reply guarantees that every voice receives the same sentences
	// and valid controls, including a control split across model chunks.
	marker := control.FormatMarker(control.Event{Kind: control.Voice, Value: expressiveHappyCode})
	return schema.StreamReaderFromArray([]*schema.AgenticMessage{
		testAssistantMessage(marker[:3], nil),
		testAssistantMessage(marker[3:]+seedReadbackFirstClause, nil),
		testAssistantMessage(control.FormatMarker(control.Event{Kind: control.Voice, Value: expressiveExcitedCode})+seedReadbackSecondClause, nil),
	}), nil
}

func TestSeedSpeechReadbackLive(t *testing.T) {
	if os.Getenv("PERSONAOS_TEST_SEED_READBACK") != "1" {
		t.Skip("paid Seed synthesis and independent ASR readback")
	}
	dir := os.Getenv("PERSONAOS_SEED_ARTIFACT_DIR")
	for _, key := range []string{"VOLCENGINE_API_KEY", "DASHSCOPE_API_KEY", "VOLCENGINE_TTS_VOICE", "PERSONAOS_SEED_ARTIFACT_DIR"} {
		if strings.TrimSpace(os.Getenv(key)) == "" {
			t.Errorf("NOT VALIDATED: missing %s", key)
		}
	}
	if t.Failed() {
		return
	}
	dir = filepath.Join(dir, "readback")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	getASRConfig := func(key string) string {
		if key == "PERSONAOS_ASR_PROVIDER" {
			return "aliyun"
		}
		return os.Getenv(key)
	}
	recognizer, err := voiceconfig.NewASR(getASRConfig)
	if err != nil {
		t.Fatal(err)
	}
	if closer, ok := recognizer.(io.Closer); ok {
		t.Cleanup(func() {
			if err := closer.Close(); err != nil {
				t.Error(err)
			}
		})
	}
	asrVoice := NewVoiceUsecase(nil, recognizer, nil, voiceconfig.InputFormat(getASRConfig))
	for _, test := range []struct{ name, provider, voiceID string }{
		{"official", seedLiveProvider, os.Getenv("VOLCENGINE_TTS_VOICE")},
		{"clone", domain.Seed3CloneProvider, os.Getenv("VOLCENGINE_TTS_CLONE_VOICE")},
	} {
		t.Run(test.name, func(t *testing.T) {
			if strings.TrimSpace(test.voiceID) == "" {
				t.Skip("NOT VALIDATED: VOLCENGINE_TTS_CLONE_VOICE does not specify an existing authorized clone")
			}
			if test.provider == domain.Seed3CloneProvider && test.voiceID == os.Getenv("VOLCENGINE_TTS_VOICE") {
				t.Fatal("clone and official voice IDs must be distinct")
			}
			runSeedReadback(t, asrVoice, dir, test.name, test.provider, test.voiceID)
		})
	}
}

func runSeedReadback(t *testing.T, asrVoice *VoiceUsecase, dir, name, provider, voiceID string) {
	t.Helper()
	const deviceID = 7
	client := newSeedLiveClient(t, provider)
	config := &fakeConfigReader{value: domain.PublishedDeviceConfig{
		Character: domain.Character{ID: 9, Name: "探险伙伴", Persona: "豪爽自信"},
		Voice:     &domain.Resource{Provider: provider, Reference: voiceID, Enabled: true},
	}}
	voice := NewVoiceUsecase(config, nil, func(string) (tts.Client, error) {
		return client, nil
	}, audio.Format{})
	t.Run("full_text", func(t *testing.T) {
		out, err := voice.Synthesize(t.Context(), deviceID, seedReadbackText, true)
		if err != nil {
			t.Fatal(err)
		}
		assertSeedReadback(t, asrVoice, dir, name+"_full_text", out.Data)
	})
	t.Run("duplex", func(t *testing.T) {
		chat := NewChatUsecase(config, &seedReadbackModel{})
		a := seedLiveAudio{start: time.Now()}
		out, err := voice.StreamReply(t.Context(), chat, ChatInput{DeviceTypeID: deviceID, Message: "请告诉我见面的安排。"}, a.emit)
		if err != nil {
			t.Fatal(err)
		}
		if out.Reply != seedReadbackText {
			t.Errorf("dialog text got %q, want %q", out.Reply, seedReadbackText)
		}
		if client.stream == nil || client.request.TextFormat != tts.TextInlineTag {
			t.Fatal("expected expressive Seed duplex stream")
		}
		want := "[happy]" + seedReadbackFirstClause + "[excited]" + seedReadbackSecondClause
		if got := client.stream.submitted.String(); got != want {
			t.Errorf("submitted Seed text got %q, want %q", got, want)
		}
		assertSeedReadback(t, asrVoice, dir, name+"_duplex", a.data)
	})
}

func assertSeedReadback(t *testing.T, asrVoice *VoiceUsecase, dir, name string, data []byte) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name+".ogg"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := asrVoice.Recognize(t.Context(), data, "audio/ogg")
	if err != nil {
		t.Fatalf("independent Aliyun ASR readback: %v", err)
	}
	if !matchesSeedReadback(seedReadbackText, got) {
		t.Fatalf("ASR text got %q, want %q", got, seedReadbackText)
	}
	t.Logf("Aliyun ASR readback %s: %q", name, got)
}

// Match every spoken character in order. Only harmless presentation
// differences for the fixture's time expression are ignored.
func matchesSeedReadback(expected, recognized string) bool {
	want := normalizeSeedReadback(expected)
	return want != "" && normalizeSeedReadback(recognized) == want
}

func normalizeSeedReadback(text string) string {
	text = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || unicode.IsPunct(r) {
			return -1
		}
		return r
	}, text)
	return strings.NewReplacer("2点", "二点", "２点", "二点", "两点", "二点").Replace(text)
}

func TestMatchesSeedReadback(t *testing.T) {
	for _, test := range []struct {
		name string
		got  string
		want bool
	}{
		{"punctuation and Arabic numeral", "下午 2 点在公园见面, 请带上雨伞", true},
		{"Chinese numeral", "下午两点在公园见面。请带上雨伞。", true},
		{"fullwidth numeral", "下午２点在公园见面。请带上雨伞。", true},
		{"wrong number", "下午3点在公园见面。请带上雨伞。", false},
		{"missing word", "下午2点在公园见面。请带雨伞。", false},
		{"missing clause", seedReadbackFirstClause, false},
		{"repeated clause", seedReadbackText + seedReadbackSecondClause, false},
		{"spoken tag", "happy " + seedReadbackText, false},
		{"spoken tag letters", "H.A.P.P.Y. " + seedReadbackText, false},
		{"leaked framed code", control.FormatMarker(control.Event{Kind: control.Voice, Value: expressiveHappyCode}) + seedReadbackText, false},
		{"empty recognition", "", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := matchesSeedReadback(seedReadbackText, test.got); got != test.want {
				t.Fatalf("matchesSeedReadback(%q, %q) got %t, want %t", seedReadbackText, test.got, got, test.want)
			}
		})
	}
}
