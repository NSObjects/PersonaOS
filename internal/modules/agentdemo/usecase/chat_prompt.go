package usecase

import (
	"context"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/promptcompiler"
	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

// compileChatPrompt keeps the legacy runtime on the existing history window and
// instruction order. Structured mode remains gated until provider budget and
// native message semantics have been validated end to end.
func compileChatPrompt(ctx context.Context, in ChatInput, active domain.PublishedDeviceConfig, recalled string, knowledge bool) (promptcompiler.CompileResult, error) {
	if active.Character.Profile != nil {
		return promptcompiler.CompileResult{}, apperr.NewBadRequest("structured character runtime is not enabled")
	}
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
	}
	if knowledge {
		input.KnowledgeInstruction = knowledgeInstruction
	}
	return promptcompiler.Compile(input)
}
