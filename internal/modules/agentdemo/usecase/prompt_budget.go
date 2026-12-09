package usecase

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"

	"github.com/cloudwego/eino/components/tool"

	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
)

const (
	structuredPromptInputRunes = 12000
	structuredPromptEnvelope   = 24000
	defaultOutputReserve      = 4096
	toolLoopReserve           = 4096
	toolSchemaFramingReserve  = 128
	skillFramingReserve       = 1024
)

// promptBudget is a conservative, model-independent accounting policy, not a
// token limit. Schema and skill bytes are charged as units; prompt text is
// charged in runes. Actual provider token usage remains authoritative.
type promptBudget struct {
	InputRunes   int `json:"input_runes"`
	ToolBytes    int `json:"tool_bytes"`
	SkillBytes   int `json:"skill_bytes"`
	Output       int `json:"output_units"`
	Loop         int `json:"loop_units"`
	Envelope     int `json:"envelope_units"`
}

func resolvePromptBudget(ctx context.Context, tools []tool.BaseTool, skills []domain.Resource, options map[string]any) (promptBudget, error) {
	toolBytes, err := estimateToolBytes(ctx, tools)
	if err != nil {
		return promptBudget{}, err
	}
	skillBytes := 0
	for _, entry := range resolveDemoSkills(skills).skills {
		skillBytes += len(entry.Name) + len(entry.Description) + len(entry.Content) + skillFramingReserve
	}
	return calculatePromptBudget(toolBytes, skillBytes, options)
}

func estimateToolBytes(ctx context.Context, tools []tool.BaseTool) (int, error) {
	total := 0
	for _, entry := range tools {
		info, err := entry.Info(ctx)
		if err != nil {
			return 0, fmt.Errorf("read tool metadata for prompt budget: %w", err)
		}
		if info == nil {
			return 0, errors.New("missing resolved tool metadata")
		}
		total += len(info.Name) + len(info.Desc) + toolSchemaFramingReserve
		if info.ParamsOneOf != nil {
			parameters, err := info.ParamsOneOf.ToJSONSchema()
			if err != nil {
				return 0, fmt.Errorf("estimate tool parameter schema: %w", err)
			}
			raw, err := json.Marshal(parameters)
			if err != nil {
				return 0, fmt.Errorf("encode tool parameter schema: %w", err)
			}
			total += len(raw)
		}
	}
	return total, nil
}

func calculatePromptBudget(toolBytes, skillBytes int, options map[string]any) (promptBudget, error) {
	budget := promptBudget{
		ToolBytes:  toolBytes,
		SkillBytes: skillBytes,
		Output:     defaultOutputReserve,
		Envelope:   structuredPromptEnvelope,
	}
	// ExtraFields is parsed by encoding/json in provider configuration. Respect
	// larger configured output ceilings; never shrink the default reservation.
	if value, ok := options["max_output_tokens"]; ok {
		number, valid := value.(float64)
		if !valid || math.IsNaN(number) || number <= 0 || number != math.Trunc(number) || number >= structuredPromptEnvelope {
			return promptBudget{}, errors.New("structured prompt output reservation is invalid or exceeds envelope")
		}
		budget.Output = max(budget.Output, int(number))
	}
	if toolBytes > 0 || skillBytes > 0 {
		budget.Loop = toolLoopReserve
	}
	budget.InputRunes = min(structuredPromptInputRunes, budget.Envelope-budget.Output-budget.Loop-toolBytes-skillBytes)
	if budget.InputRunes <= 0 {
		return promptBudget{}, errors.New("structured prompt budget exhausted by reserved capacity")
	}
	return budget, nil
}
