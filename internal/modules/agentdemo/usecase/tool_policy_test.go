package usecase

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"

	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
)

const policyEmptyArgs = emptyToolArguments

func policyCall(id, args string) schema.FunctionToolCall {
	return schema.FunctionToolCall{
		CallID: id, Name: httpFixtureToolName, Arguments: args,
	}
}

func TestTurnToolPolicyWithEino(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusServiceUnavailable} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			verifyTurnToolPolicy(t, status)
		})
	}
}

func verifyTurnToolPolicy(t *testing.T, status int) {
	t.Helper()
	ctx := context.Background()
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(status)
		if _, err := fmt.Fprint(w, httpFixtureReply); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	tools := []tool.BaseTool{testHTTPFailureTool(t, server.URL, server.Client())}
	node, err := compose.NewAgenticToolsNode(ctx, ptrToolsConfig(newDemoToolsConfig(tools)))
	if err != nil {
		t.Fatal(err)
	}
	first := policyCall("first", httpFixtureCityArgs)
	second := policyCall("second", `{ "city" : "上海" }`)
	msg := testAssistantMessage("", []schema.FunctionToolCall{first, second})
	results, err := node.Invoke(ctx, msg)
	expected := httpFixtureReply
	if status != http.StatusOK {
		expected = networkFailure
	}
	if err != nil || len(results) != 2 || calls.Load() != 1 {
		t.Fatalf("results=%v calls=%d err=%v", results, calls.Load(), err)
	}
	for i, result := range results {
		if testMessageText(result) != expected || firstToolResult(result) == nil || firstToolResult(result).CallID != []schema.FunctionToolCall{first, second}[i].CallID {
			t.Fatalf("unexpected tool result: %+v", result)
		}
	}
	verifyPolicyStreamReuse(t, node, first, expected, &calls)

	other, err := node.Invoke(ctx, testAssistantMessage("", []schema.FunctionToolCall{policyCall("other", `{"city":"北京"}`)}))
	wantCalls := int32(2)
	if status != http.StatusOK {
		wantCalls = 1
	}
	if err != nil || len(other) != 1 || testMessageText(other[0]) != expected || calls.Load() != wantCalls {
		t.Fatalf("distinct query calls=%d results=%v err=%v", calls.Load(), other, err)
	}
	fresh, err := compose.NewAgenticToolsNode(ctx, ptrToolsConfig(newDemoToolsConfig(tools)))
	if err != nil {
		t.Fatal(err)
	}
	_, err = fresh.Invoke(ctx, testAssistantMessage("", []schema.FunctionToolCall{first}))
	if err != nil || calls.Load() != wantCalls+1 {
		t.Fatalf("new turn calls=%d err=%v", calls.Load(), err)
	}
}

func verifyPolicyStreamReuse(t *testing.T, node *compose.AgenticToolsNode, first schema.FunctionToolCall, expected string, calls *atomic.Int32) {
	t.Helper()
	ctx := context.Background()
	stream, err := node.Stream(ctx, testAssistantMessage("", []schema.FunctionToolCall{policyCall("third", first.Arguments)}))
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	chunk, err := stream.Recv()
	if err != nil || len(chunk) != 1 || testMessageText(chunk[0]) != expected || firstToolResult(chunk[0]) == nil || firstToolResult(chunk[0]).CallID != "third" || calls.Load() != 1 {
		t.Fatalf("stream=%v calls=%d err=%v", chunk, calls.Load(), err)
	}
}

func ptrToolsConfig(cfg compose.ToolsNodeConfig) *compose.ToolsNodeConfig {
	return &cfg
}

func TestTurnToolPolicyBudgetAndCancellation(t *testing.T) {
	ctx := context.Background()
	cfg := newDemoToolsConfig(nil)
	var calls int
	run := cfg.ToolCallMiddlewares[0].Invokable(func(_ context.Context, _ *compose.ToolInput) (*compose.ToolOutput, error) {
		calls++
		return &compose.ToolOutput{Result: httpFixtureReply}, nil
	})
	// Non-read-only tools must not reuse successful responses.
	input := &compose.ToolInput{Name: "write_tool", Arguments: policyEmptyArgs}
	for range maxTurnToolExecutions {
		got, err := run(ctx, input)
		if err != nil || got.Result != httpFixtureReply {
			t.Fatalf("result=%v err=%v", got, err)
		}
	}
	got, err := run(ctx, input)
	if err != nil || got.Result != toolBudgetFeedback || calls != maxTurnToolExecutions {
		t.Fatalf("budget result=%v calls=%d err=%v", got, calls, err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	_, err = run(canceled, input)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation error=%v", err)
	}
	feedback, err := cfg.UnknownToolsHandler(ctx, "missing", policyEmptyArgs)
	if err != nil || feedback != unknownToolFeedback {
		t.Fatalf("unknown tool result=%q err=%v", feedback, err)
	}
}

func TestTurnToolPolicyNormalizesOnlyEmptyReadOnlyHTTPArguments(t *testing.T) {
	ctx := context.Background()
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.RawQuery != "" {
			t.Errorf("unexpected query: %s", r.URL.RawQuery)
		}
		if _, err := fmt.Fprint(w, httpFixtureReply); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	entry, err := newHTTPTool(domain.Resource{
		Code: httpFixtureToolName, Description: httpFixtureDescription, ToolConfig: httpFixtureNoArgsConfig,
	}, server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	node, err := compose.NewAgenticToolsNode(ctx, ptrToolsConfig(newDemoToolsConfig([]tool.BaseTool{entry})))
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range []string{`{ "arguments": {} }`, `{"{}":{}}`, `{"empty":{}}`, `{"params":{}}`, policyEmptyArgs, ""} {
		results, err := node.Invoke(ctx, testAssistantMessage("", []schema.FunctionToolCall{policyCall("empty", args)}))
		if err != nil || len(results) != 1 || testMessageText(results[0]) != httpFixtureReply || calls.Load() != 1 {
			t.Fatalf("args=%q results=%v calls=%d err=%v", args, results, calls.Load(), err)
		}
	}
	for _, args := range []string{`{"arguments":{"city":"上海"}}`, `{"{}":null}`, `{"arguments":{},"other":{}}`, `{"arguments":{},"arguments":{}}`, `{"empty":{"nested":{}}}`, `{"empty":[]}`, httpFixtureCityArgs} {
		results, err := node.Invoke(ctx, testAssistantMessage("", []schema.FunctionToolCall{policyCall("invalid", args)}))
		if err != nil || len(results) != 1 || testMessageText(results[0]) != httpToolArgumentFeedback || calls.Load() != 1 {
			t.Fatalf("invalid args=%q results=%v calls=%d err=%v", args, results, calls.Load(), err)
		}
	}
}

func TestTurnToolPolicyDoesNotNormalizeParameterizedOrWriteTools(t *testing.T) {
	ctx := context.Background()
	for _, config := range []string{httpFixtureConfig, `{"method":"POST","input_schema":{"type":"object","properties":{}}}`} {
		entry, err := newHTTPTool(domain.Resource{
			Code: httpFixtureToolName, Description: httpFixtureDescription, ToolConfig: config,
		}, "http://127.0.0.1", http.DefaultClient)
		if err != nil {
			t.Fatal(err)
		}
		cfg := newDemoToolsConfig([]tool.BaseTool{entry})
		const malformed = `{ "{}": {} }`
		run := cfg.ToolCallMiddlewares[0].Invokable(func(_ context.Context, input *compose.ToolInput) (*compose.ToolOutput, error) {
			if input.Arguments != malformed {
				t.Errorf("unexpected normalized arguments: %q", input.Arguments)
			}
			return &compose.ToolOutput{Result: httpToolArgumentFeedback}, nil
		})
		if _, err := run(ctx, &compose.ToolInput{Name: httpFixtureToolName, Arguments: malformed}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestTurnNetworkFailurePolicyDoesNotDisableOtherToolsOrCorrections(t *testing.T) {
	for _, tc := range []struct {
		name    string
		failure string
	}{
		{weatherToolName, weatherFailure},
		{webSearchToolName, webSearchFailure},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			calls := 0
			run := newDemoToolsConfig(nil).ToolCallMiddlewares[0].Invokable(func(_ context.Context, input *compose.ToolInput) (*compose.ToolOutput, error) {
				calls++
				if input.Name != tc.name {
					return &compose.ToolOutput{Result: httpFixtureReply}, nil
				}
				switch calls {
				case 1:
					return &compose.ToolOutput{Result: httpToolArgumentFeedback}, nil
				case 2:
					return &compose.ToolOutput{Result: httpFixtureReply}, nil
				default:
					return &compose.ToolOutput{Result: tc.failure}, nil
				}
			})
			for i, want := range []string{httpToolArgumentFeedback, httpFixtureReply, tc.failure, tc.failure} {
				out, err := run(ctx, &compose.ToolInput{Name: tc.name, Arguments: fmt.Sprintf(`{"query":"%d"}`, i)})
				if err != nil || out == nil || out.Result != want {
					t.Fatalf("call %d: result=%v err=%v", i, out, err)
				}
			}
			if calls != 3 {
				t.Fatalf("provider calls=%d", calls)
			}
			out, err := run(ctx, &compose.ToolInput{Name: currentTimeToolName, Arguments: policyEmptyArgs})
			if err != nil || out == nil || out.Result != httpFixtureReply || calls != 4 {
				t.Fatalf("independent tool: result=%v calls=%d err=%v", out, calls, err)
			}
		})
	}
}

func TestTurnNetworkFailurePolicyDoesNotRepeatFailedPOST(t *testing.T) {
	entry, err := newHTTPTool(domain.Resource{
		Code: httpFixtureToolName, Description: httpFixtureDescription,
		ToolConfig: `{"method":"POST","input_schema":{"type":"object","properties":{}}}`,
	}, "http://127.0.0.1", http.DefaultClient)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	run := newDemoToolsConfig([]tool.BaseTool{entry}).ToolCallMiddlewares[0].Invokable(func(context.Context, *compose.ToolInput) (*compose.ToolOutput, error) {
		calls++
		return &compose.ToolOutput{Result: networkFailure}, nil
	})
	for range 2 {
		out, err := run(t.Context(), &compose.ToolInput{Name: httpFixtureToolName, Arguments: policyEmptyArgs})
		if err != nil || out == nil || out.Result != networkFailure {
			t.Fatalf("failed POST result=%v err=%v", out, err)
		}
	}
	if calls != 1 {
		t.Fatalf("failed POST repeated: %d", calls)
	}
}
