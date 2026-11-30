package usecase

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/cloudwego/eino-ext/components/model/agenticopenai"
	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"

	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
)

// TestVoiceFirstSentenceLive compares the exact production voice instruction
// with and without the candidate suffix. The prompts are synthetic; this is
// a paid diagnostic, not a latency gate or a tool-selection benchmark.
func TestVoiceFirstSentenceLive(t *testing.T) {
	if os.Getenv("PERSONAOS_TEST_VOICE_PROMPT") != "1" {
		t.Skip("set PERSONAOS_TEST_VOICE_PROMPT=1 to run the paid comparison")
	}
	key := os.Getenv("DEEPSEEK_API_KEY")
	if key == "" {
		t.Fatal("missing DeepSeek evaluation credential")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	timeout, retries, store := 30*time.Second, 0, false
	mdl, err := agenticopenai.NewResponsesModel(ctx, &agenticopenai.ResponsesConfig{
		APIKey:      key,
		BaseURL:     "https://api.deepseek.com",
		Model:       "deepseek-flash",
		Timeout:     &timeout,
		MaxRetries:  &retries,
		Store:       &store,
		ExtraFields: map[string]any{"reasoning": map[string]any{"effort": "none"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	candidate := chatInstruction(domain.Character{
		Name: "小伙伴", Persona: "友善、活泼，说话自然，有同理心。",
	}, true)
	baseline := strings.TrimSuffix(candidate, voiceFirstSentenceGuidance)
	if baseline == candidate {
		t.Fatal("candidate suffix missing")
	}
	for _, prompt := range []string{"你好！", "我今天工作很累，怎么办？", "为什么月亮会有圆有缺？"} {
		for sample := range 2 {
			for _, useCandidate := range []bool{sample%2 == 1, sample%2 == 0} {
				instruction := baseline
				if useCandidate {
					instruction = candidate
				}
				probeVoiceFirstSentence(t, ctx, mdl, instruction, prompt, sample+1, useCandidate)
			}
		}
	}
}

func probeVoiceFirstSentence(t *testing.T, parent context.Context, mdl model.AgenticModel, instruction, prompt string, sample int, candidate bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(parent, 25*time.Second)
	defer cancel()
	start := time.Now()
	stream, err := mdl.Stream(ctx, []*schema.AgenticMessage{
		schema.SystemAgenticMessage(instruction),
		schema.UserAgenticMessage(prompt),
	})
	if err != nil {
		t.Fatal(err)
	}
	var firstText, firstSentence time.Duration
	var firstRunes int
	var prefix strings.Builder
	reply, err := readAgentStream(&adk.TypedMessageVariant[*schema.AgenticMessage]{
		AgenticRole: schema.AgenticRoleTypeAssistant, IsStreaming: true, MessageStream: stream,
	}, func(delta string) error {
		if firstText == 0 && strings.TrimSpace(delta) != "" {
			firstText = time.Since(start)
		}
		if firstSentence == 0 {
			prefix.WriteString(delta)
			if i := strings.IndexAny(prefix.String(), "。！？.!?"); i >= 0 {
				firstSentence = time.Since(start)
				firstRunes = utf8.RuneCountInString(strings.TrimSpace(prefix.String()[:i])) + 1
			}
		}
		return nil
	}, false)
	if err != nil || strings.TrimSpace(reply) == "" {
		t.Fatalf("empty or failed model output: %v", err)
	}
	t.Logf("VOICE_PROMPT sample=%d candidate=%t prompt=%q first_text_ms=%d first_sentence_ms=%d first_sentence_runes=%d total_ms=%d reply=%q",
		sample, candidate, prompt, firstText.Milliseconds(), firstSentence.Milliseconds(), firstRunes, time.Since(start).Milliseconds(), reply)
}
