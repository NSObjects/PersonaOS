package boot

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	agentdemo "github.com/NSObjects/PersonaOS/internal/modules/agentdemo/usecase"
	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
	"github.com/NSObjects/PersonaOS/internal/modules/providerconfig"
)

const (
	probeToolName      = "query_demo_badge"
	probeToolResult    = "BT-7391"
	probeCallID        = "call_demo_badge"
	probeUserRole      = "user"
	probeAssistantRole = "assistant"
)

type toolProbeConfig struct{ structured bool }

func (c toolProbeConfig) Get(ctx context.Context, id int64) (domain.PublishedDeviceConfig, error) {
	active := domain.PublishedDeviceConfig{
		Character: domain.Character{ID: 1, Name: "测试角色", Persona: "自然回答"},
		Tools: []domain.Resource{{
			Kind: domain.ResourceTool, Code: probeToolName, Description: "查询徽章编号",
			Provider: domain.HTTPToolProvider, Reference: "badge", Enabled: true,
			ToolConfig: `{"method":"GET","input_schema":{"type":"object","properties":{}}}`,
		}},
	}
	if c.structured {
		structured, err := (structuredProbeConfig{}).Get(ctx, id)
		if err != nil {
			return domain.PublishedDeviceConfig{}, err
		}
		active.Character = structured.Character
	}
	return active, nil
}

type toolProbeRequest struct {
	Reasoning struct {
		Effort string `json:"effort"`
	} `json:"reasoning"`
	Store      *bool           `json:"store"`
	Stream     bool            `json:"stream"`
	ToolChoice json.RawMessage `json:"tool_choice"`
	Tools      []struct {
		Type       string `json:"type"`
		Name       string `json:"name"`
		Parameters struct {
			Type                 string                     `json:"type"`
			Properties           map[string]json.RawMessage `json:"properties"`
			AdditionalProperties *bool                      `json:"additionalProperties"`
		} `json:"parameters"`
	} `json:"tools"`
	Input []struct {
		Type    string          `json:"type"`
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
		CallID  string          `json:"call_id"`
		Output  json.RawMessage `json:"output"`
	} `json:"input"`
}

func writeProbeChunks(t *testing.T, w http.ResponseWriter, chunks ...string) {
	t.Helper()
	w.Header().Set("Content-Type", "text/event-stream")
	for _, chunk := range chunks {
		if _, err := fmt.Fprintf(w, "data: %s\n\n", chunk); err != nil {
			t.Error(err)
			return
		}
	}
}

func probeModelHandler(t *testing.T, calls *atomic.Int32) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		var body toolProbeRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if r.URL.Path != probeResponsesPath || body.Reasoning.Effort != responseReasoningNone || body.Store == nil || *body.Store || !body.Stream {
			t.Error("expected stateless streamed Responses request with reasoning disabled")
		}
		switch calls.Add(1) {
		case 1:
			assertProbeToolSchema(t, body)
			assertProbeHistory(t, body)
			writeProbeChunks(t, w,
				`{"type":"response.output_item.added","output_index":0,"item":{"type":"function_call","id":"fc_1","call_id":"`+probeCallID+`","name":"`+probeToolName+`","arguments":"","status":"in_progress"}}`,
				`{"type":"response.function_call_arguments.delta","output_index":0,"item_id":"fc_1","delta":"{}"}`,
				`{"type":"response.output_item.done","output_index":0,"item":{"type":"function_call","id":"fc_1","call_id":"`+probeCallID+`","name":"`+probeToolName+`","arguments":"{}","status":"completed"}}`,
				`{"type":"response.completed","response":{"id":"resp_1","status":"completed","output":[]}}`,
			)
		case 2:
			assertProbeResult(t, body)
			writeProbeChunks(t, w,
				`{"type":"response.output_text.delta","output_index":0,"content_index":0,"item_id":"msg_1","delta":"`+probeToolResult+`"}`,
				`{"type":"response.completed","response":{"id":"resp_2","status":"completed","output":[]}}`,
			)
		default:
			t.Error("unexpected additional model invocation")
			w.WriteHeader(http.StatusBadRequest)
		}
	}
}

func assertProbeToolSchema(t *testing.T, body toolProbeRequest) {
	t.Helper()
	if len(body.Tools) != 1 || body.Tools[0].Name != probeToolName || body.Tools[0].Type != "function" {
		t.Errorf("unexpected tools: %+v", body.Tools)
		return
	}
	params := body.Tools[0].Parameters
	if params.Type != "object" || params.Properties == nil || len(params.Properties) != 0 ||
		params.AdditionalProperties == nil || *params.AdditionalProperties || string(body.ToolChoice) != `"auto"` {
		t.Errorf("unexpected tool schema or choice: %+v %s", params, body.ToolChoice)
	}
}

func assertProbeHistory(t *testing.T, body toolProbeRequest) {
	t.Helper()
	expected := []struct {
		role string
		text string
	}{
		{probeUserRole, "徽章编号是什么？"},
		{probeAssistantRole, "我没有查询徽章编号的工具。"},
		{probeUserRole, "那现在呢？"},
	}
	index := 0
	for _, item := range body.Input {
		if item.Role != probeUserRole && item.Role != probeAssistantRole {
			continue
		}
		if index >= len(expected) || item.Role != expected[index].role ||
			!strings.Contains(string(item.Content), expected[index].text) {
			t.Fatalf("unexpected Responses history at index %d: %+v", index, item)
		}
		index++
	}
	if index != len(expected) {
		t.Fatalf("Responses history incomplete: %+v", body.Input)
	}
}

func assertProbeResult(t *testing.T, body toolProbeRequest) {
	t.Helper()
	for _, item := range body.Input {
		if item.Type == "function_call_output" && item.CallID == probeCallID && strings.Contains(string(item.Output), probeToolResult) {
			return
		}
	}
	t.Errorf("missing correlated function_call_output: %+v", body.Input)
}

func TestNonThinkingStreamToolCalling(t *testing.T) {
	t.Run("legacy", func(t *testing.T) { testNonThinkingStreamToolCalling(t, false) })
	t.Run("structured", func(t *testing.T) { testNonThinkingStreamToolCalling(t, true) })
}

func testNonThinkingStreamToolCalling(t *testing.T, structured bool) {
	t.Helper()
	var modelCalls, toolCalls atomic.Int32
	modelServer := httptest.NewServer(probeModelHandler(t, &modelCalls))
	defer modelServer.Close()
	toolServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		toolCalls.Add(1)
		if _, err := fmt.Fprint(w, probeToolResult); err != nil {
			t.Error(err)
		}
	}))
	defer toolServer.Close()
	env := map[string]string{
		probeLLMAPIKeyEnv:                bootFixtureAPIKey,
		probeLLMModelEnv:                 "fixture-model",
		probeLLMBaseURLEnv:               modelServer.URL,
		providerconfig.EnvLLMExtraFields: responseReasoningOff,
	}
	chat := agentdemo.NewChatUsecase(toolProbeConfig{structured: structured}, nil).
		WithRuntimeResolver(func(ctx context.Context) (agentdemo.ChatRuntime, error) {
			chatModel, extra, err := configuredChatModel(ctx, func(key string) string { return env[key] })
			return agentdemo.ChatRuntime{
				Model: chatModel, ModelOptions: extra,
				Tools: agentdemo.NewToolRegistry(map[string]string{"badge": toolServer.URL}),
			}, err
		})
	// Production resolves the snapshot before the session attaches its observer.
	ctx := context.Background()
	chat, err := chat.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var events []agentdemo.ExecutionEvent
	ctx = agentdemo.WithExecutionObserver(ctx, func(event agentdemo.ExecutionEvent) {
		mu.Lock()
		defer mu.Unlock()
		events = append(events, event)
	})
	ctx = agentdemo.WithReplyObserver(ctx, func(string) {})
	reply, err := chat.Chat(ctx, agentdemo.ChatInput{
		DeviceTypeID: 1, Message: "那现在呢？",
		History: []agentdemo.Message{
			{Role: probeUserRole, Content: "徽章编号是什么？"},
			{Role: probeAssistantRole, Content: "我没有查询徽章编号的工具。"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if reply.Reply != probeToolResult || modelCalls.Load() != 2 || toolCalls.Load() != 1 {
		t.Fatalf("reply=%q model calls=%d tool calls=%d", reply.Reply, modelCalls.Load(), toolCalls.Load())
	}
	mu.Lock()
	defer mu.Unlock()
	assertProbeTrace(t, events)
}

func assertProbeTrace(t *testing.T, events []agentdemo.ExecutionEvent) {
	t.Helper()
	var toolEnd, toolFinish, stop bool
	modelStarts := 0
	for _, event := range events {
		if event.Kind == "model" && event.Phase == "start" {
			modelStarts++
			if !strings.Contains(event.Input, "Configured reasoning.effort: none") || !strings.Contains(event.Input, probeToolName) {
				t.Errorf("missing pinned model configuration: %q", event.Input)
			}
		}
		if event.Kind == "tool" && event.Name == probeToolName && event.Phase == "end" {
			toolEnd = event.Error == "" && event.Output == probeToolResult
		}
		if event.Kind == "model" && event.Phase == "end" {
			toolFinish = toolFinish || event.FinishReason == "tool_calls"
			stop = stop || event.FinishReason == "stop"
		}
	}
	if modelStarts != 2 || !toolEnd || !toolFinish || !stop {
		t.Fatalf("missing diagnostics: %+v", events)
	}
}
