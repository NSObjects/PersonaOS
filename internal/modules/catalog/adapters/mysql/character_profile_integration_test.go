package mysql_test

import (
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"

	catalogmemory "github.com/NSObjects/PersonaOS/internal/modules/catalog/adapters/memory"
	catalogmysql "github.com/NSObjects/PersonaOS/internal/modules/catalog/adapters/mysql"
	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
	"github.com/NSObjects/PersonaOS/internal/modules/catalog/usecase"
	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

func TestCharacterProfileMemoryStorage(t *testing.T) {
	checkCharacterProfileStorage(t, catalogmemory.New())
}

func TestCharacterProfileMySQLStorage(t *testing.T) {
	store, err := catalogmysql.NewStore(context.Background(), integrationDB(t))
	if err != nil {
		t.Fatal(err)
	}
	checkCharacterProfileStorage(t, store)
}

func checkCharacterProfileStorage(t *testing.T, store usecase.Store) {
	t.Helper()
	ctx := context.Background()
	legacy, err := store.CreateCharacter(ctx, domain.Character{
		Code: fmt.Sprintf("profile_%d", time.Now().UnixNano()), Name: "Keeper", Persona: "Legacy",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.DeleteCharacter(ctx, legacy.ID); err != nil {
			t.Errorf("cleanup character: %v", err)
		}
	})
	if legacy.Revision != 1 || legacy.Profile != nil {
		t.Fatalf("legacy character = %+v", legacy)
	}
	updated := legacy
	profile := domain.CharacterProfile{
		SchemaVersion: domain.CharacterProfileSchemaVersion,
		Identity:      "灯塔守护者",
		Greetings:     []string{"你好"},
	}
	updated.Profile = &profile
	saved, err := store.UpdateCharacter(ctx, updated)
	if err != nil || saved.Revision != 2 || !reflect.DeepEqual(saved.Profile, &profile) {
		t.Fatalf("profile update = %+v, %v", saved, err)
	}
	profile.Greetings[0] = ""
	saved.Profile.Identity = ""
	stored, err := store.FindCharacter(ctx, legacy.ID)
	if err != nil || stored.Profile == nil || stored.Profile.Greetings[0] == "" || stored.Profile.Identity == "" {
		t.Fatalf("profile was mutated: %+v, %v", stored, err)
	}
	_, err = store.UpdateCharacter(ctx, legacy)
	assertAppError(t, err, apperr.ErrConflict)
	stored.Profile = nil
	_, err = store.UpdateCharacter(ctx, stored)
	assertAppError(t, err, apperr.ErrConflict)
	_, err = usecase.New(store).UpdateCharacter(ctx, legacy.ID, usecase.CharacterInput{Name: legacy.Name, Persona: legacy.Persona})
	assertAppError(t, err, apperr.ErrConflict)
	got, err := store.FindCharacter(ctx, legacy.ID)
	if err != nil || got.Revision != 2 || got.Profile == nil {
		t.Fatalf("failed writes mutated stored profile: %+v, %v", got, err)
	}
}
