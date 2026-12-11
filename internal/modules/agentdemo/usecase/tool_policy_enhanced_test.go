package usecase

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"
)

const enhancedBudgetToolName = "enhanced_budget_probe"

func TestEnhancedToolSharesOrdinaryBudget(t *testing.T) {
	ctx := t.Context()
	middleware := newDemoToolsConfig(nil).ToolCallMiddlewares[0]
	ordinary := middleware.Invokable(func(context.Context, *compose.ToolInput) (*compose.ToolOutput, error) {
		return &compose.ToolOutput{Result: httpFixtureReply}, nil
	})
	input := &compose.ToolInput{Name: enhancedBudgetToolName, Arguments: emptyToolArguments}
	for range maxTurnToolExecutions - 1 {
		if _, err := ordinary(ctx, input); err != nil {
			t.Fatal(err)
		}
	}
	var calls int
	enhanced := middleware.EnhancedInvokable(func(context.Context, *compose.ToolInput) (*compose.EnhancedInvokableToolOutput, error) {
		calls++
		return &compose.EnhancedInvokableToolOutput{Result: &schema.ToolResult{}}, nil
	})
	if _, err := enhanced(ctx, input); err != nil {
		t.Fatal(err)
	}
	blocked, err := enhanced(ctx, input)
	if err != nil || blocked == nil || blocked.Result == nil || len(blocked.Result.Parts) != 1 ||
		blocked.Result.Parts[0].Text != toolBudgetFeedback || calls != 1 {
		t.Fatal("enhanced tool exceeded shared budget")
	}
	plain, err := ordinary(ctx, input)
	if err != nil || plain == nil || plain.Result != toolBudgetFeedback {
		t.Fatal("enhanced call did not consume ordinary budget")
	}
}

func TestEnhancedToolCancellationFencesLateResult(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	middleware := newDemoToolsConfig(nil).ToolCallMiddlewares[0]
	calls := 0
	run := middleware.EnhancedInvokable(func(context.Context, *compose.ToolInput) (*compose.EnhancedInvokableToolOutput, error) {
		calls++
		cancel()
		return &compose.EnhancedInvokableToolOutput{Result: &schema.ToolResult{}}, nil
	})
	input := &compose.ToolInput{Name: enhancedBudgetToolName}
	for range 2 {
		out, err := run(ctx, input)
		if out != nil || !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled enhanced result was exposed: %v", err)
		}
	}
	if calls != 1 {
		t.Fatalf("canceled tool executed %d times", calls)
	}
}

type enhancedBudgetProbe struct {
	calls atomic.Int32
}

func (*enhancedBudgetProbe) Info(context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{
		Name:        enhancedBudgetToolName,
		Desc:        "Synthetic enhanced tool budget probe",
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{}),
	}, nil
}

func (p *enhancedBudgetProbe) InvokableRun(context.Context, *schema.ToolArgument, ...tool.Option) (*schema.ToolResult, error) {
	p.calls.Add(1)
	return &schema.ToolResult{Parts: []schema.ToolOutputPart{{Type: schema.ToolPartTypeText, Text: httpFixtureReply}}}, nil
}

func TestEnhancedToolBudgetWithEino(t *testing.T) {
	probe := &enhancedBudgetProbe{}
	node, err := compose.NewAgenticToolsNode(t.Context(), ptrToolsConfig(newDemoToolsConfig([]tool.BaseTool{probe})))
	if err != nil {
		t.Fatal(err)
	}
	call := schema.FunctionToolCall{CallID: "enhanced-call", Name: enhancedBudgetToolName, Arguments: emptyToolArguments}
	for range maxTurnToolExecutions {
		results, err := node.Invoke(t.Context(), testAssistantMessage("", []schema.FunctionToolCall{call}))
		if err != nil || len(results) != 1 || testMessageText(results[0]) != httpFixtureReply {
			t.Fatalf("unexpected enhanced invocation: %v", err)
		}
	}
	call.CallID = "blocked-stream-call"
	stream, err := node.Stream(t.Context(), testAssistantMessage("", []schema.FunctionToolCall{call}))
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	chunk, err := stream.Recv()
	if err != nil || len(chunk) != 1 || testMessageText(chunk[0]) != toolBudgetFeedback ||
		firstToolResult(chunk[0]) == nil || firstToolResult(chunk[0]).CallID != call.CallID ||
		probe.calls.Load() != maxTurnToolExecutions {
		t.Fatalf("enhanced stream bypassed budget: calls=%d err=%v", probe.calls.Load(), err)
	}
}
