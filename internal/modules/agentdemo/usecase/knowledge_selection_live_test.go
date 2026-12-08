package usecase

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cloudwego/eino-ext/components/model/agenticopenai"
	"github.com/cloudwego/eino/schema"

	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
)

const (
	selectionModelName   = "deepseek-flash"
	selectionBaseURL     = "https://api.deepseek.com"
	selectionMistName    = "林灯"
	selectionReefName    = "舟白"
	selectionMistVersion = "mist-v1"
	selectionReefVersion = "reef-v1"
)

const (
	selectionPersona = "你是耐心又务实的守灯人，先安慰，再给一个具体的小办法。" +
		"有人来打招呼时用口头禅「慢慢来，先把灯点亮。」开头。" +
		"对于资料未覆盖的角色或剧情事实，明确说明「资料未提及。」"
	selectionQuestion = "你的守灯徽章识别号是什么？"
	selectionMist     = "WG-4826"
	selectionReef     = "JY-7361"
)

type selectionKnowledgeRetriever struct {
	version string
	fact    string
	calls   atomic.Int32
}

func (s *selectionKnowledgeRetriever) Retrieve(_ context.Context, versions []string, query string) ([]*schema.Document, error) {
	s.calls.Add(1)
	if !slices.Equal(versions, []string{s.version}) || strings.TrimSpace(query) == "" {
		return nil, fmt.Errorf("unexpected knowledge query or scope")
	}
	return []*schema.Document{{ID: s.version, Content: s.fact}}, nil
}

type knowledgeSelectionCase struct {
	name      string
	character string
	version   string
	badge     string
	question  string
	wantCall  bool
}

type knowledgeSelectionResult struct {
	calls      int32
	advertised bool
	requested  bool
	modelEnds  int
	toolEvents int
	reply      string
}

// TestLiveKnowledgeToolSelection isolates real model selection from paid
// embeddings, Redis, HTTP, ASR and TTS. The production ADK and tool are used.
func TestLiveKnowledgeToolSelection(t *testing.T) {
	if os.Getenv("PERSONAOS_TEST_KNOWLEDGE_SELECTION") != "1" {
		t.Skip("paid model selection probe")
	}
	key := os.Getenv("PERSONAOS_LLM_API_KEY")
	if key == "" {
		t.Fatal("PERSONAOS_LLM_API_KEY is required")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	timeout, retries, persist := 30*time.Second, 0, false
	chatModel, err := agenticopenai.NewResponsesModel(ctx, &agenticopenai.ResponsesConfig{
		APIKey: key, Model: selectionModelName, BaseURL: selectionBaseURL,
		Timeout: &timeout, MaxRetries: &retries, Store: &persist,
		ExtraFields: map[string]any{searchSelectionReasoningKey: map[string]any{searchSelectionReasoningEffort: searchSelectionReasoningNone}},
	})
	if err != nil {
		t.Fatal(err)
	}
	evaluateKnowledgeSelection(t, ctx, chatModel)
}

func evaluateKnowledgeSelection(t *testing.T, ctx context.Context, chatModel *agenticopenai.ResponsesModel) {
	t.Helper()
	cases := []knowledgeSelectionCase{
		{name: "mist", character: selectionMistName, version: selectionMistVersion, badge: selectionMist, question: selectionQuestion, wantCall: true},
		{name: "reef", character: selectionReefName, version: selectionReefVersion, badge: selectionReef, question: selectionQuestion, wantCall: true},
		{name: "mist-repeat", character: selectionMistName, version: selectionMistVersion, badge: selectionMist, question: selectionQuestion, wantCall: true},
		{name: "reef-repeat", character: selectionReefName, version: selectionReefVersion, badge: selectionReef, question: selectionQuestion, wantCall: true},
		{name: "unbound", character: selectionMistName, question: selectionQuestion},
		{name: "greeting", character: selectionMistName, version: selectionMistVersion, badge: selectionMist, question: "你好！今天我有点累，想聊两句。"},
		{name: "arithmetic", character: selectionReefName, version: selectionReefVersion, badge: selectionReef, question: "一加一等于几？"},
	}
	var required, recalled, negatives, falseCalls, failed int
	for _, tc := range cases {
		if tc.wantCall {
			required++
		} else {
			negatives++
		}
		t.Run(tc.name, func(t *testing.T) {
			result, err := runKnowledgeSelection(ctx, chatModel, tc)
			called := result.calls > 0
			if tc.wantCall && called {
				recalled++
			}
			if !tc.wantCall && called {
				falseCalls++
			}
			t.Logf("advertised=%t requested=%t model_ends=%d tool_events=%d retrieval_calls=%d reply=%q err=%v",
				result.advertised, result.requested, result.modelEnds, result.toolEvents, result.calls, result.reply, err)
			if err != nil || called != tc.wantCall || (tc.wantCall && !strings.Contains(result.reply, tc.badge)) {
				failed++
				t.Error("knowledge selection or grounded answer mismatch")
			}
		})
	}
	t.Logf("SUMMARY knowledge_selection recall=%d/%d false_calls=%d/%d failed=%d", recalled, required, falseCalls, negatives, failed)
}

func runKnowledgeSelection(ctx context.Context, chatModel *agenticopenai.ResponsesModel, tc knowledgeSelectionCase) (knowledgeSelectionResult, error) {
	active := domain.PublishedDeviceConfig{
		Character: domain.Character{ID: 9, Name: tc.character, Persona: selectionPersona},
	}
	if tc.version != "" {
		active.KnowledgeBases = []domain.Resource{{Kind: domain.ResourceKnowledgeBase, Provider: knowledgeProvider, Reference: tc.version, Enabled: true}}
	}
	retriever := &selectionKnowledgeRetriever{version: tc.version, fact: tc.character + "的守灯徽章识别号是 " + tc.badge + "。"}
	chat := NewChatUsecase(&fakeConfigReader{value: active}, chatModel).WithKnowledgeRetriever(retriever)
	var result knowledgeSelectionResult
	observed := WithExecutionObserver(ctx, func(event ExecutionEvent) {
		switch event.Kind {
		case executionModel:
			if event.Phase == executionStart {
				result.advertised = result.advertised || strings.Contains(event.Input, knowledgeToolName)
			}
			if event.Phase == executionEnd {
				result.modelEnds++
				result.requested = result.requested || strings.Contains(event.Output, "Tool: "+knowledgeToolName)
			}
		case executionTool:
			if event.Name == knowledgeToolName {
				result.toolEvents++
			}
		}
	})
	reply, _, err := chat.runChat(observed, ChatInput{DeviceTypeID: 1, Message: tc.question}, active, func(string) error { return nil })
	result.reply, result.calls = reply, retriever.calls.Load()
	return result, err
}
