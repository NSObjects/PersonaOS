package usecase

import (
	"context"
	"encoding/json"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/promptcompiler"
	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
)

// Initial structured text budget, not a provider token limit. Tool schemas,
// model output and subsequent tool results are outside this character estimate.
const structuredPromptInputRunes = 12000

// compileChatPrompt keeps legacy instruction order and history watermarks.
// The catalog publication gate remains closed until structured runtime acceptance.
func compileChatPrompt(ctx context.Context, in ChatInput, active domain.PublishedDeviceConfig, recalled string, knowledge bool) (promptcompiler.CompileResult, error) {
	input := promptcompiler.CompileInput{
		Character:          active.Character,
		PublishedVersion:   active.Version,
		Spoken:             in.spoken,
		ControlInstruction: replyControlInstruction(ctx, in),
		Memory:             recalled,
		DeviceActions:      deviceActionHistoryInstruction(ctx),
		Perception:         perceptionInstruction(in.Perception),
		History:            trimRecentHistory(in.History),
		CurrentMessage:     in.Message,
		InputBudgetRunes:   structuredPromptInputRunes,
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
		stage.finish(promptDiagnosticDetail(result, active.Character.Profile != nil), nil)
	}
	return result, nil
}

// Serialize an explicit allowlist: never serialize CompileResult itself.
func promptDiagnosticDetail(result promptcompiler.CompileResult, structured bool) string {
	diagnostic := struct {
		Structured        bool                             `json:"structured"`
		BudgetRunes       int                              `json:"budget_runes,omitempty"`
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
		diagnostic.BudgetRunes = structuredPromptInputRunes
	}
	raw, err := json.Marshal(diagnostic)
	if err != nil {
		return "prompt diagnostics unavailable"
	}
	return string(raw)
}
