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

	"github.com/NSObjects/PersonaOS/internal/modules/providerconfig"
)

const (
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
		if !ok || r.URL.Path != "/responses" || reasoning["effort"] != responseReasoningNone || body["stream"] != true ||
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
		"PERSONAOS_LLM_API_KEY":          "test-key",
		"PERSONAOS_LLM_MODEL":            modelName,
		"PERSONAOS_LLM_BASE_URL":         server.URL,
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
