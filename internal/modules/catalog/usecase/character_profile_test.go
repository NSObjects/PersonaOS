package usecase_test

import (
	"testing"

	"github.com/NSObjects/PersonaOS/internal/modules/catalog/adapters/memory"
	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
	"github.com/NSObjects/PersonaOS/internal/modules/catalog/usecase"
	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

const (
	profileRoleCode = "profile_role"
	profileRoleName = "守护者"
	profileIdentity = "灯塔管理员"
)

func roleProfile() *domain.CharacterProfile {
	return &domain.CharacterProfile{
		SchemaVersion: domain.CharacterProfileSchemaVersion,
		Identity:      profileIdentity,
	}
}

func TestCreateStructuredCharacter(t *testing.T) {
	uc := usecase.New(memory.New())
	input := usecase.CharacterInput{Code: profileRoleCode, Name: profileRoleName, Profile: roleProfile()}
	created, err := uc.CreateCharacter(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	if created.Revision != 1 || created.Persona != "" || created.Profile == nil {
		t.Fatalf("unexpected character: %+v", created)
	}
	input.Profile.Identity = "modified input"
	current, err := uc.FindCharacter(t.Context(), created.ID)
	if err != nil || current.Profile == nil || current.Profile.Identity != profileIdentity {
		t.Fatalf("character was not isolated: %+v, %v", current, err)
	}
	input.Code = "invalid_profile"
	input.Profile.SchemaVersion++
	_, err = uc.CreateCharacter(t.Context(), input)
	requireCode(t, err, apperr.ErrBadRequest)
}

func TestMigrateLegacyCharacterRequiresRevision(t *testing.T) {
	uc := usecase.New(memory.New())
	ctx := t.Context()
	created, err := uc.CreateCharacter(ctx, usecase.CharacterInput{Code: profileRoleCode, Name: profileRoleName, Persona: "legacy-reference"})
	if err != nil {
		t.Fatal(err)
	}
	in := usecase.CharacterInput{Name: profileRoleName, Profile: roleProfile()}
	_, err = uc.UpdateCharacter(ctx, created.ID, in)
	requireCode(t, err, apperr.ErrBadRequest)
	in.ExpectedRevision = created.Revision
	migrated, err := uc.UpdateCharacter(ctx, created.ID, in)
	if err != nil {
		t.Fatal(err)
	}
	if migrated.Revision != created.Revision+1 || migrated.Persona != created.Persona || migrated.Profile == nil {
		t.Fatalf("invalid migration: %+v", migrated)
	}
	_, err = uc.UpdateCharacter(ctx, created.ID, in)
	requireCode(t, err, apperr.ErrConflict)
	in.ExpectedRevision = migrated.Revision
	in.Persona = "replacement"
	in.Profile.Identity = "新身份"
	updated, err := uc.UpdateCharacter(ctx, created.ID, in)
	if err != nil || updated.Profile == nil || updated.Profile.Identity != in.Profile.Identity ||
		updated.Persona != created.Persona || updated.Revision != migrated.Revision+1 {
		t.Fatalf("incorrect update: %+v, %v", updated, err)
	}
	in.Profile = nil
	in.ExpectedRevision = updated.Revision
	_, err = uc.UpdateCharacter(ctx, created.ID, in)
	requireCode(t, err, apperr.ErrConflict)
}
