//go:build responses_live

package responses_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cloudwego/eino-ext/components/model/agenticopenai"
	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"
)

const (
	badgeName  = "query_device_badge"
	badgeValue = "RP-7391"
)

// Record only the protocol invariants, never credentials or request contents.
type responsesTransport struct {
	base  http.RoundTripper
	mu    sync.Mutex
	calls int
}

func (r *responsesTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method != http.MethodPost || !strings.HasSuffix(req.URL.Path, "/responses") {
		return nil, fmt.Errorf("unexpected model endpoint: %s", req.URL.Path)
	}
	var body struct {
		Store        *bool           `json:"store"`
		PreviousID   string          `json:"previous_response_id"`
		Conversation json.RawMessage `json:"conversation"`
		Reasoning    struct {
			Effort string `json:"effort"`
		} `json:"reasoning"`
	}
	if req.GetBody == nil {
		return nil, errors.New("missing replayable request body")
	}
	reader, err := req.GetBody()
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	if err := json.NewDecoder(reader).Decode(&body); err != nil {
		return nil, errors.New("invalid Responses request body")
	}
	if body.Store == nil || *body.Store || body.PreviousID != "" || len(body.Conversation) != 0 || body.Reasoning.Effort != "none" {
		return nil, errors.New("expected stateless non-thinking Responses request")
	}
	r.mu.Lock()
	r.calls++
	r.mu.Unlock()
	return r.base.RoundTrip(req)
}

func (r *responsesTransport) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls
}

type badgeTool struct {
	calls atomic.Int32
}

func (b *badgeTool) Info(context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{
		Name:        badgeName,
		Desc:        "查询设备专属徽章的真实编号，用户询问时必须调用。",
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{}),
	}, nil
}

func (b *badgeTool) InvokableRun(_ context.Context, args string, _ ...tool.Option) (string, error) {
	var fields map[string]any
	if err := json.Unmarshal([]byte(args), &fields); err != nil || fields == nil || len(fields) != 0 {
		return "", errors.New("expected empty object arguments")
	}
	b.calls.Add(1)
	return badgeValue, nil
}

func newLiveModel(t *testing.T, ctx context.Context) (model.AgenticModel, *responsesTransport) {
	t.Helper()
	key := os.Getenv("DEEPSEEK_API_KEY")
	if key == "" {
		t.Fatal("missing DeepSeek evaluation credential")
	}
	timeout, retries, store := 40*time.Second, 0, false
	transport := &responsesTransport{base: http.DefaultTransport}
	mdl, err := agenticopenai.NewResponsesModel(ctx, &agenticopenai.ResponsesConfig{
		APIKey:      key,
		BaseURL:     "https://api.deepseek.com",
		Model:       "deepseek-flash",
		Timeout:     &timeout,
		MaxRetries:  &retries,
		Store:       &store,
		HTTPClient:  &http.Client{Transport: transport},
		ExtraFields: map[string]any{"reasoning": map[string]any{"effort": "none"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return mdl, transport
}

func textOf(msg *schema.AgenticMessage) string {
	var text strings.Builder
	if msg == nil {
		return ""
	}
	for _, block := range msg.ContentBlocks {
		if block != nil && block.AssistantGenText != nil {
			text.WriteString(block.AssistantGenText.Text)
		}
	}
	return text.String()
}

func TestNativeResponses(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	mdl, transport := newLiveModel(t, ctx)
	t.Run("generate", func(t *testing.T) {
		start := time.Now()
		msg, err := mdl.Generate(ctx, []*schema.AgenticMessage{
			schema.SystemAgenticMessage("用中文简短回答。"),
			schema.UserAgenticMessage("你好！"),
		})
		if err != nil {
			t.Fatal(err)
		}
		if strings.TrimSpace(textOf(msg)) == "" || transport.count() != 1 {
			t.Fatal("expected one stateless Responses request with a nonempty reply")
		}
		t.Logf("PASS native Responses Generate elapsed_ms=%d", time.Since(start).Milliseconds())
	})
	t.Run("stream_tool_loop", func(t *testing.T) {
		badge := &badgeTool{}
		agent, err := adk.NewTypedChatModelAgent(ctx, &adk.TypedChatModelAgentConfig[*schema.AgenticMessage]{
			Name:          "responses_probe",
			Description:   "PersonaOS native Responses protocol probe",
			Instruction:   "需要查询设备专属徽章编号时先调用工具，再依据结果回答。不要编造。用中文自然简短地回答。",
			Model:         mdl,
			MaxIterations: 4,
			ToolsConfig: adk.ToolsConfig{ToolsNodeConfig: compose.ToolsNodeConfig{
				Tools: []tool.BaseTool{badge},
			}},
		})
		if err != nil {
			t.Fatal(err)
		}
		runner := adk.NewTypedRunner(adk.TypedRunnerConfig[*schema.AgenticMessage]{
			Agent:           agent,
			EnableStreaming: true,
		})
		before := transport.count()
		start := time.Now()
		iter := runner.Query(ctx, "我的设备专属徽章编号是多少？")
		var reply string
		for {
			event, ok := iter.Next()
			if !ok {
				break
			}
			if event.Err != nil {
				t.Fatal(event.Err)
			}
			if event.Output == nil || event.Output.MessageOutput == nil {
				continue
			}
			msg, err := event.Output.MessageOutput.GetMessage()
			if err != nil {
				t.Fatal(err)
			}
			if value := textOf(msg); value != "" {
				reply = value
			}
		}
		calls := transport.count() - before
		if badge.calls.Load() != 1 || calls != 2 || !strings.Contains(reply, badgeValue) {
			t.Fatalf("native tool loop: model_calls=%d tool_calls=%d reply=%q", calls, badge.calls.Load(), reply)
		}
		t.Logf("PASS native Responses streaming ReAct model_calls=%d tool_calls=%d elapsed_ms=%d", calls, badge.calls.Load(), time.Since(start).Milliseconds())
	})
}
