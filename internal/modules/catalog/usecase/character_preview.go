package usecase

import (
	"unicode/utf8"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/promptcompiler"
	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

// CharacterPreview contains only the authored static definition and its
// diagnostics. It deliberately excludes runtime capabilities and user context.
type CharacterPreview struct {
	Instruction   string                           `json:"instruction"`
	ExampleBudget int                              `json:"example_budget"`
	Blocks        []promptcompiler.BlockDiagnostic `json:"blocks"`
	Examples      []promptcompiler.ExampleDecision `json:"examples"`
}

// PreviewCharacter compiles an unsaved definition without a store or model.
func PreviewCharacter(in CharacterInput) (CharacterPreview, error) {
	return PreviewCharacterForMessage(in, "")
}

// PreviewCharacterForMessage matches only the supplied synthetic turn.
func PreviewCharacterForMessage(in CharacterInput, sample string) (CharacterPreview, error) {
	if !utf8.ValidString(sample) || utf8.RuneCountInString(sample) > 4000 {
		return CharacterPreview{}, apperr.NewBadRequest("invalid preview sample")
	}
	result, err := promptcompiler.CompileCharacterForMessage(domain.Character{
		Code: in.Code, Name: in.Name, Persona: in.Persona, Description: in.Description, Profile: in.Profile,
	}, domain.MaxCharacterExampleRunes, sample)
	if err != nil {
		return CharacterPreview{}, apperr.WrapBadRequest(err, "invalid character preview")
	}
	return CharacterPreview{
		Instruction: result.Instruction, ExampleBudget: domain.MaxCharacterExampleRunes,
		Blocks: result.Blocks, Examples: result.Examples,
	}, nil
}
