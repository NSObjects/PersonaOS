package boot

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	agentdemo "github.com/NSObjects/PersonaOS/internal/modules/agentdemo/usecase"
	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
)

const (
	structuredIdentity = "structured-identity"
	structuredExample  = "structured-example"
	structuredLegacy   = "obsolete-persona"
	structuredRequest  = "current-question"
	structuredEmotion  = "calm"
)

type structuredProbeConfig struct{}

func (structuredProbeConfig) Get(context.Context, int64) (domain.PublishedDeviceConfig, error) {
	return domain.PublishedDeviceConfig{
		Character: domain.Character{
			ID:       1,
			Code:     "keeper",
			Name:     "守护者",
			Persona:  structuredLegacy,
			Revision: 3,
			Profile: &domain.CharacterProfile{
				SchemaVersion: domain.CharacterProfileSchemaVersion,
				Identity:      structuredIdentity,
				Examples: []domain.DialogueExample{{
					ID:      "example_1",
					Enabled: true,
					Messages: []domain.ExampleMessage{
						{Role: probeUserRole, Content: "example-question"},
						{Role: probeAssistantRole, Content: structuredExample},
					},
				}},
			},
		},
		Version: 7,
	}, nil
}

func TestStructuredProfileResponsesRequest(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		assertStructuredRequest(t, r)
		writeProbeChunks(t, w,
			`{"type":"response.output_text.delta","output_index":0,"content_index":0,"item_id":"msg_1","delta":"hello"}`,
			`{"type":"response.completed","response":{"id":"resp_1","status":"completed","output":[]}}`,
		)
	}))
	t.Cleanup(server.Close)
	env := map[string]string{
		probeLLMAPIKeyEnv:  bootFixtureAPIKey,
		probeLLMModelEnv:   "fixture-model",
		probeLLMBaseURLEnv: server.URL,
	}
	ctx := agentdemo.WithReplyObserver(t.Context(), func(string) {})
	mdl, _, err := configuredChatModel(ctx, func(key string) string { return env[key] })
	if err != nil {
		t.Fatal(err)
	}
	out, err := agentdemo.NewChatUsecase(structuredProbeConfig{}, mdl).Chat(ctx, agentdemo.ChatInput{
		DeviceTypeID: 1,
		Message:      structuredRequest,
		Perception:   []agentdemo.SpeechPerception{{Emotion: structuredEmotion}},
		History: []agentdemo.Message{
			{Role: probeUserRole, Content: "previous-question"},
			{Role: probeAssistantRole, Content: "previous-answer"},
		},
	})
	if err != nil || out.Reply != "hello" || calls.Load() != 1 {
		t.Fatalf("reply=%q calls=%d err=%v", out.Reply, calls.Load(), err)
	}
}

func assertStructuredRequest(t *testing.T, r *http.Request) {
	t.Helper()
	var body struct {
		toolProbeRequest
		Instructions string `json:"instructions"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		t.Error(err)
		return
	}
	if r.URL.Path != probeResponsesPath || !body.Stream || len(body.Tools) != 0 || body.Store == nil || *body.Store {
		t.Error("unexpected structured Responses request")
	}
	assertStructuredMessages(t, body.toolProbeRequest, body.Instructions)
}

func assertStructuredMessages(t *testing.T, body toolProbeRequest, system string) {
	t.Helper()
	var roles, texts []string
	for _, item := range body.Input {
		if item.Role == probeUserRole || item.Role == probeAssistantRole {
			roles = append(roles, item.Role)
			texts = append(texts, string(item.Content))
		} else {
			system += string(item.Content)
		}
	}
	if !strings.Contains(system, structuredIdentity) || !strings.Contains(system, structuredExample) ||
		strings.Contains(system, structuredLegacy) || strings.Contains(system, structuredEmotion) {
		t.Error("incorrect structured system instructions")
	}
	if strings.Join(roles, ",") != "user,assistant,user,user" || len(texts) != 4 {
		t.Errorf("unexpected native roles: %v", roles)
		return
	}
	for i, marker := range []string{"previous-question", "previous-answer", structuredEmotion, structuredRequest} {
		if !strings.Contains(texts[i], marker) || strings.Contains(texts[i], structuredExample) {
			t.Errorf("unexpected message at index %d", i)
		}
	}
}
