package usecase

import (
	"testing"

	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
)

func testCharacterModes(t *testing.T, run func(*testing.T, bool)) {
	t.Helper()
	t.Run("legacy", func(t *testing.T) { run(t, false) })
	t.Run("structured", func(t *testing.T) { run(t, true) })
}

func runtimeTestCharacter(character domain.Character, structured bool) domain.Character {
	if structured {
		character.Code = "runtime_role"
		character.Profile = &domain.CharacterProfile{
			SchemaVersion: domain.CharacterProfileSchemaVersion,
			Identity:      character.Persona,
		}
	}
	return character
}
