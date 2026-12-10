package usecase

import (
	"context"

	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"
)

// wrapEnhanced shares admission with ordinary tools. Unlike the string-only
// reuse cache, it must not retain images or bypass per-call authorization.
// The specific multimodal tool owns any authorized, turn-local frame reuse.
func (p *turnToolPolicy) wrapEnhanced(next compose.EnhancedInvokableToolEndpoint) compose.EnhancedInvokableToolEndpoint {
	return func(ctx context.Context, input *compose.ToolInput) (*compose.EnhancedInvokableToolOutput, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !p.admitEnhanced() {
			stage := startExecutionStage(ctx, "tool_policy", input.Name, "execution budget exhausted")
			stage.finish(toolBudgetFeedback, nil)
			return &compose.EnhancedInvokableToolOutput{Result: &schema.ToolResult{
				Parts: []schema.ToolOutputPart{{Type: schema.ToolPartTypeText, Text: toolBudgetFeedback}},
			}}, nil
		}
		output, err := next(ctx, input)
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		return output, err
	}
}

func (p *turnToolPolicy) admitEnhanced() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.executed >= maxTurnToolExecutions {
		return false
	}
	p.executed++
	return true
}
