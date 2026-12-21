package usecase

import (
	"context"
	"encoding/json"

	"github.com/cloudwego/eino/components/tool"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/contextregistry"
	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/promptcompiler"
	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
)

// compileRuntimePrompt accounts for resolved capabilities without invoking a tool.
func (u *ChatUsecase) compileRuntimePrompt(ctx context.Context, in ChatInput, active domain.PublishedDeviceConfig, recalled string, knowledge bool, tools []tool.BaseTool) (promptcompiler.CompileResult, error) {
	var budget promptBudget
	if active.Character.Profile != nil {
		var err error
		budget, err = resolvePromptBudget(ctx, tools, active.Skills, u.modelOptions)
		if err != nil {
			return promptcompiler.CompileResult{}, err
		}
	}
	return compileChatPrompt(ctx, in, active, recalled, knowledge, budget)
}

// compileChatPrompt keeps legacy instruction order and history watermarks.
// Runtime context is collected only from the already resolved turn inputs.
func compileChatPrompt(ctx context.Context, in ChatInput, active domain.PublishedDeviceConfig, recalled string, knowledge bool, budget promptBudget) (promptcompiler.CompileResult, error) {
	if err := ctx.Err(); err != nil {
		return promptcompiler.CompileResult{}, err
	}
	input := promptcompiler.CompileInput{
		Character:          active.Character,
		PublishedVersion:   active.Version,
		Spoken:             in.spoken,
		Vision:             in.currentView != nil,
		ControlInstruction: replyControlInstruction(ctx, in),
		Context:            runtimeContextSnapshot(ctx, in, recalled),
		History:            trimRecentHistory(in.History),
		CurrentMessage:     in.Message,
		InputBudgetRunes:   budget.InputRunes,
	}
	if knowledge {
		input.KnowledgeInstruction = knowledgeInstruction
	}
	stage := startExecutionStage(ctx, "prompt", "Prompt Compiler", "")
	result, err := promptcompiler.Compile(input)
	if err != nil {
		stage.finish("", err)
		return result, err
	}
	if stage.observer != nil {
		// Device traces redact prompt details. Preserve whether this turn had
		// the camera tool even when the model chose to answer without it.
		stage.event.VisionToolEnabled = input.Vision
		stage.finish(promptDiagnosticDetail(result, active.Character.Profile != nil, budget), nil)
	}
	return result, nil
}

// runtimeContextSnapshot does not perform retrieval or store data across turns.
// Memory and device observations are authorized by their existing producers.
func runtimeContextSnapshot(ctx context.Context, in ChatInput, recalled string) contextregistry.Snapshot {
	return contextregistry.NewSnapshot(recalled, deviceActionHistoryInstruction(ctx), perceptionInstruction(in.Perception))
}

// Serialize an explicit allowlist: never serialize CompileResult itself.
func promptDiagnosticDetail(result promptcompiler.CompileResult, structured bool, budget promptBudget) string {
	diagnostic := struct {
		Structured        bool                             `json:"structured"`
		BudgetRunes       int                              `json:"budget_runes,omitempty"`
		Reserve           *promptBudget                    `json:"reserve,omitempty"`
		InputRunes        int                              `json:"input_runes"`
		CharacterRevision int64                            `json:"character_revision"`
		PublishedVersion  int64                            `json:"published_version"`
		Blocks            []promptcompiler.BlockDiagnostic `json:"blocks"`
		Examples          []promptcompiler.ExampleDecision `json:"examples,omitempty"`
		OmittedBlocks     []string                         `json:"omitted_blocks,omitempty"`
		HistoryOmitted    int                              `json:"history_omitted"`
	}{
		Structured:        structured,
		InputRunes:        result.InputRunes,
		CharacterRevision: result.CharacterRevision,
		PublishedVersion:  result.PublishedVersion,
		Blocks:            result.Blocks,
		Examples:          result.Examples,
		OmittedBlocks:     result.OmittedBlocks,
		HistoryOmitted:    result.HistoryOmitted,
	}
	if structured {
		diagnostic.BudgetRunes = budget.InputRunes
		diagnostic.Reserve = &budget
	}
	raw, err := json.Marshal(diagnostic)
	if err != nil {
		return "prompt diagnostics unavailable"
	}
	return string(raw)
}
