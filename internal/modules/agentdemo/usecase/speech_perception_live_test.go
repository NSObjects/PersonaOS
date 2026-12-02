package usecase

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/NSObjects/go-speech/tts"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/voiceconfig"
	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
)

// TestSpeechPerceptionABLive exercises the real recognizer, model, and TTS
// with synthetic speech. The paired recordings are retained for listening.
func TestSpeechPerceptionABLive(t *testing.T) {
	if os.Getenv("PERSONAOS_TEST_PERCEPTION_AB") != "1" {
		t.Skip("paid ASR perception A/B acceptance")
	}
	for _, key := range []string{"VOLCENGINE_API_KEY", "VOLCENGINE_TTS_VOICE", "PERSONAOS_LLM_API_KEY", "PERSONAOS_PERCEPTION_ARTIFACT_DIR"} {
		if strings.TrimSpace(os.Getenv(key)) == "" {
			t.Errorf("NOT VALIDATED: missing %s", key)
		}
	}
	if t.Failed() {
		return
	}
	dir := os.Getenv("PERSONAOS_PERCEPTION_ARTIFACT_DIR")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PERSONAOS_ASR_PROVIDER", seedLiveProvider)
	recognizer, err := voiceconfig.NewASRFromEnv()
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
	voiceID := os.Getenv("VOLCENGINE_TTS_VOICE")
	client := newSeedLiveClient(t, seedLiveProvider)
	config := &fakeConfigReader{value: domain.PublishedDeviceConfig{
		Character: domain.Character{ID: 9, Name: "林灯", Persona: "你是耐心又务实的见习守灯人。自然接住对方的话，再给一个具体的小办法。闲聊时用一到两句简短的中文。"},
		Voice:     &domain.Resource{Provider: seedLiveProvider, Reference: voiceID, Enabled: true},
	}}
	voice := NewVoiceUsecase(config, recognizer, func(string) (tts.Client, error) {
		return client, nil
	}, voiceconfig.ASRInputFormat())
	chat := NewChatUsecase(config, newSeedDemoChatModel(t, t.Context(), os.Getenv("PERSONAOS_LLM_API_KEY")))
	for _, sample := range []struct{ name, input string }{
		{"celebration", "[happy]太好了，今天的比赛我终于赢了！"},
		{"disappointment", "[sad]今天的比赛没过，我想先歇一会儿。"},
		{"ordinary", "你好，今天想聊聊窗边的花。"},
	} {
		t.Run(sample.name, func(t *testing.T) {
			runPerceptionPair(t, chat, voice, client, dir, voiceID, sample.name, sample.input)
		})
	}
}

func runPerceptionPair(t *testing.T, chat *ChatUsecase, voice *VoiceUsecase, client *seedLiveClient, dir, voiceID, name, input string) {
	t.Helper()
	sample := synthesizeSeedSample(t, client, voiceID, input, tts.TextInlineTag)
	if err := os.WriteFile(filepath.Join(dir, name+"_input.ogg"), sample.data, 0o600); err != nil {
		t.Fatal(err)
	}
	asr, err := voice.RecognizeDetailed(t.Context(), sample.data, "audio/ogg")
	if err != nil {
		t.Fatalf("Volcengine ASR: %v", err)
	}
	if len(asr.Perception) == 0 {
		t.Fatal("Volcengine ASR returned no perception for the A/B sample")
	}
	for _, condition := range []struct {
		name string
		data []SpeechPerception
	}{
		{"without_perception", nil},
		{"with_perception", asr.Perception},
	} {
		t.Run(condition.name, func(t *testing.T) {
			acceptPerceptionReply(t, chat, voice, dir, name+"_"+condition.name, asr.Text, condition.data)
		})
	}
	if name == "ordinary" {
		t.Run("mismatched_estimate", func(t *testing.T) {
			acceptPerceptionReply(t, chat, voice, dir, name+"_mismatch", asr.Text, []SpeechPerception{{Emotion: "sad"}})
		})
	}
}

func acceptPerceptionReply(t *testing.T, chat *ChatUsecase, voice *VoiceUsecase, dir, name, text string, perception []SpeechPerception) {
	t.Helper()
	a := seedLiveAudio{start: time.Now()}
	var trace []ExecutionEvent
	ctx := WithExecutionObserver(t.Context(), func(event ExecutionEvent) { trace = append(trace, event) })
	out, err := voice.StreamReply(ctx, chat, ChatInput{DeviceTypeID: 7, Message: text, Perception: perception}, a.emit)
	if err != nil {
		t.Fatal(err)
	}
	modelCalls, request, submitted := perceptionReplyDetails(trace)
	if modelCalls != 1 || !strings.Contains(request, "Expressive: true") || submitted == "" {
		t.Fatalf("got %d model requests, TTS request %q, submitted %q; want one model request and expressive TTS", modelCalls, request, submitted)
	}
	if strings.Contains(out.Reply, "@{") || strings.Contains(out.Reply, "speech_rate") || strings.Contains(out.Reply, "volume_db") {
		t.Errorf("raw controls or metadata leaked into reply %q", out.Reply)
	}
	a.save(t, dir, name, text, out.Reply, submitted)
	raw, err := json.Marshal(map[string]any{"perception": perception, "request": request, "model_calls": modelCalls})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name+"_request.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Logf("PERCEPTION_AB %s %s", name, raw)
}

func perceptionReplyDetails(trace []ExecutionEvent) (modelCalls int, request, submitted string) {
	for _, event := range trace {
		switch {
		case event.Kind == executionModel && event.Phase == executionStart:
			modelCalls++
		case event.Name == "TTS submitted text" && event.Phase == executionStart:
			request = event.Input
		case event.Name == "TTS submitted text" && event.Phase == executionEnd:
			submitted = event.Output
		}
	}
	return modelCalls, request, submitted
}
