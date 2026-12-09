package boot

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/cloudwego/eino/schema"

	agentdemo "github.com/NSObjects/PersonaOS/internal/modules/agentdemo/usecase"
	"github.com/NSObjects/PersonaOS/internal/modules/providerconfig"
)

const (
	bootFixtureAPIKey     = "fixture-key"
	probeLLMAPIKeyEnv     = "PERSONAOS_LLM_API_KEY"
	probeLLMModelEnv      = "PERSONAOS_LLM_MODEL"
	probeLLMBaseURLEnv    = "PERSONAOS_LLM_BASE_URL"
	probeResponsesPath    = "/responses"
	responseReasoningNone = "none"
	responseReasoningOff  = `{"reasoning":{"effort":"none"}}`
)

func TestConfiguredChatModelSendsVendorOptions(t *testing.T) {
	const modelName = "test-model"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		reasoning, ok := body["reasoning"].(map[string]any)
		if !ok || r.URL.Path != probeResponsesPath || reasoning["effort"] != responseReasoningNone || body["stream"] != true ||
			body["model"] != modelName || body["store"] != false || body["previous_response_id"] != nil ||
			body["conversation"] != nil || body["messages"] != nil || body["input"] == nil {
			t.Errorf("unexpected Responses request: %v", body)
		}
		writeProbeChunks(t, w,
			`{"type":"response.output_text.delta","output_index":0,"content_index":0,"item_id":"msg_1","delta":"hello"}`,
			`{"type":"response.completed","response":{"id":"resp_1","status":"completed","output":[]}}`,
		)
	}))
	defer server.Close()
	env := map[string]string{
		probeLLMAPIKeyEnv:                "test-key",
		probeLLMModelEnv:                 modelName,
		probeLLMBaseURLEnv:               server.URL,
		providerconfig.EnvLLMExtraFields: responseReasoningOff,
	}
	ctx := context.Background()
	mdl, extra, err := configuredChatModel(ctx, func(key string) string { return env[key] })
	if err != nil {
		t.Fatal(err)
	}
	reasoning, ok := extra["reasoning"].(map[string]any)
	if !ok || reasoning["effort"] != responseReasoningNone {
		t.Fatalf("model options not preserved: %v", extra)
	}
	stream, err := mdl.Stream(ctx, []*schema.AgenticMessage{schema.UserAgenticMessage("hi")})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	msg, err := stream.Recv()
	if err != nil || msg == nil || len(msg.ContentBlocks) != 1 ||
		msg.ContentBlocks[0].AssistantGenText == nil || msg.ContentBlocks[0].AssistantGenText.Text != "hello" {
		t.Fatalf("stream message=%v err=%v", msg, err)
	}
	for {
		_, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestConfiguredDeviceChatModelUsesReplyCancellation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("X-Stainless-Timeout"); got != "" {
			t.Errorf("SDK request timeout = %q, want no fixed device deadline", got)
		}
		writeProbeChunks(t, w,
			`{"type":"response.output_text.delta","output_index":0,"content_index":0,"item_id":"msg_1","delta":"hello"}`,
			`{"type":"response.completed","response":{"id":"resp_1","status":"completed","output":[]}}`,
		)
	}))
	t.Cleanup(server.Close)
	env := map[string]string{
		probeLLMAPIKeyEnv:  "test-key",
		probeLLMModelEnv:   "test-model",
		probeLLMBaseURLEnv: server.URL,
	}
	ctx := agentdemo.WithDeviceReplyProgress(t.Context(), nil)
	mdl, _, err := configuredChatModel(ctx, func(key string) string { return env[key] })
	if err != nil {
		t.Fatal(err)
	}
	stream, err := mdl.Stream(ctx, []*schema.AgenticMessage{schema.UserAgenticMessage("hi")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stream.Close)
	if msg, err := stream.Recv(); msg == nil || err != nil {
		t.Fatalf("first model chunk = %v with error %v, want a successful chunk", msg, err)
	}
}
