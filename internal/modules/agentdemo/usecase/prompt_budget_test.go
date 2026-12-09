package usecase

import (
	"testing"

	"github.com/cloudwego/eino/components/tool"

	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
)

func TestPromptBudgetReservesCapacity(t *testing.T) {
	const outputKey = "max_output_tokens"
	plain, err := calculatePromptBudget(0, 0, nil)
	if err != nil || plain.InputRunes != structuredPromptInputRunes || plain.Output != defaultOutputReserve || plain.Loop != 0 {
		t.Fatalf("plain=%+v err=%v", plain, err)
	}
	const schemas = 6000
	const skillBytes = 2000
	withCapabilities, err := calculatePromptBudget(schemas, skillBytes, map[string]any{outputKey: float64(6000)})
	want := structuredPromptEnvelope - 6000 - toolLoopReserve - schemas - skillBytes
	if err != nil || withCapabilities.InputRunes != want || withCapabilities.ToolBytes != schemas || withCapabilities.SkillBytes != skillBytes {
		t.Fatalf("budget=%+v want=%d err=%v", withCapabilities, want, err)
	}
	for _, invalid := range []any{float64(0), float64(-1), 1.5, "invalid", float64(structuredPromptEnvelope)} {
		if _, err := calculatePromptBudget(0, 0, map[string]any{outputKey: invalid}); err == nil {
			t.Fatalf("accepted invalid output reservation %v", invalid)
		}
	}
	if _, err := calculatePromptBudget(structuredPromptEnvelope, 0, nil); err == nil {
		t.Fatal("accepted exhausted mandatory reservation")
	}
}

func TestPromptBudgetUsesResolvedMetadata(t *testing.T) {
	ctx := t.Context()
	tools := []tool.BaseTool{currentTimeTool{}}
	skills := []domain.Resource{{Kind: domain.ResourceSkill, Reference: storytellingSkillName, Enabled: true}}
	budget, err := resolvePromptBudget(ctx, tools, skills, nil)
	if err != nil {
		t.Fatal(err)
	}
	if budget.ToolBytes <= toolSchemaFramingReserve || budget.SkillBytes <= len(storytellingInstructions) || budget.Loop != toolLoopReserve {
		t.Fatalf("missing resolved capacity: %+v", budget)
	}
	skills[0].Enabled = false
	withoutSkill, err := resolvePromptBudget(ctx, tools, skills, nil)
	if err != nil || withoutSkill.SkillBytes != 0 || withoutSkill.ToolBytes != budget.ToolBytes {
		t.Fatalf("disabled skill reserved capacity: %+v err=%v", withoutSkill, err)
	}
}
