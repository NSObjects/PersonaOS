package usecase

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cloudwego/eino-ext/components/model/agenticopenai"
	"github.com/cloudwego/eino/schema"

	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
)

const (
	searchSelectionReasoningKey    = "reasoning"
	searchSelectionReasoningEffort = "effort"
	searchSelectionReasoningNone   = "none"
)

// TestLiveGeneralSearchFallback uses the production prompt, registry and
// streamed ADK loop with a real model and deterministic search results.
func TestLiveGeneralSearchFallback(t *testing.T) {
	if os.Getenv("PERSONAOS_TEST_SEARCH_SELECTION") != "1" {
		t.Skip("paid model selection probe")
	}
	key := os.Getenv("PERSONAOS_LLM_API_KEY")
	if key == "" {
		t.Fatal("PERSONAOS_LLM_API_KEY is required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	timeout, retries, store := 40*time.Second, 0, false
	chatModel, err := agenticopenai.NewResponsesModel(ctx, &agenticopenai.ResponsesConfig{
		APIKey: key, Model: "deepseek-flash", BaseURL: "https://api.deepseek.com",
		Timeout: &timeout, MaxRetries: &retries, Store: &store,
		ExtraFields: map[string]any{searchSelectionReasoningKey: map[string]any{searchSelectionReasoningEffort: searchSelectionReasoningNone}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	server := newSearchSelectionServer(t, &calls)
	defer server.Close()

	registry := NewToolRegistry(nil)
	registry.builtins[webSearchToolName] = &webSearchTool{
		client: server.Client(), endpoint: server.URL, key: "test-only",
	}
	active := domain.PublishedDeviceConfig{
		Character: domain.Character{ID: 9, Name: "测试伙伴", Persona: "自然友好，简短回答。"},
		Tools: []domain.Resource{
			{Kind: domain.ResourceTool, Reference: webSearchToolName, Enabled: true},
		},
	}
	chat := NewChatUsecase(&fakeConfigReader{value: active}, chatModel).WithToolRegistry(registry)
	for _, tc := range []struct {
		name    string
		message string
		history []Message
	}{
		{name: "direct", message: "长沙现在多少度？"},
		{name: "context", message: "那现在多少度？", history: []Message{
			{Role: string(schema.AgenticRoleTypeUser), Content: "长沙今天天气怎么样？"},
			{Role: string(schema.AgenticRoleTypeAssistant), Content: "我没有专用天气查询工具。"},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := calls.Load()
			reply, _, err := chat.runChat(ctx, ChatInput{
				DeviceTypeID: 1, Message: tc.message, History: tc.history, spoken: true,
			}, active, func(string) error { return nil })
			if err != nil || calls.Load()-before != 1 || !searchSelectionTemperatureMatches(reply) {
				t.Fatalf("search fallback: calls=%d reply=%q err=%v", calls.Load()-before, reply, err)
			}
			t.Logf("PASS: general search fallback (%s), reply=%q", tc.name, reply)
		})
	}
}

func newSearchSelectionServer(t *testing.T, calls *atomic.Int32) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var request struct {
			Query string `json:"query"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		query := strings.ToLower(request.Query)
		if !strings.Contains(query, "长沙") && !strings.Contains(query, "changsha") {
			t.Errorf("search lost the city: %q", request.Query)
		}
		w.Header().Set("Content-Type", "application/json")
		if _, err := w.Write([]byte(`{"results":[{"title":"长沙今日天气","url":"https://example.org/weather","summary":"长沙当前气温17摄氏度，天气晴朗。"}]}`)); err != nil {
			t.Error(err)
		}
	}))
	return server
}

func searchSelectionTemperatureMatches(reply string) bool {
	return strings.Contains(reply, "17度") || strings.Contains(reply, "17摄氏度") ||
		strings.Contains(reply, "十七度") || strings.Contains(reply, "十七摄氏度") ||
		strings.Contains(reply, "17°C") || strings.Contains(reply, "17℃")
}
