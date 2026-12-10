package mysql_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/promptcompiler"
	catalogmysql "github.com/NSObjects/PersonaOS/internal/modules/catalog/adapters/mysql"
	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
	"github.com/NSObjects/PersonaOS/internal/modules/catalog/usecase"
	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

// TestActiveConfigDemoMySQL verifies the only confirmed configuration changes
// on explicit Apply, and that a failed Apply never replaces a good snapshot.
//
//nolint:funlen,gocyclo // One integration scenario intentionally covers success, isolation and rollback.
func TestActiveConfigDemoMySQL(t *testing.T) {
	db := integrationDB(t)
	ctx := context.Background()
	catalog, err := catalogmysql.NewStore(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	resources, err := catalogmysql.NewResourceStore(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	drafts, err := catalogmysql.NewCapabilityDraftStore(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	active, err := catalogmysql.NewActiveConfigStore(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	uc := usecase.New(catalog)
	nonce := fmt.Sprintf("demo_%d", time.Now().UnixNano())
	character, err := uc.CreateCharacter(ctx, usecase.CharacterInput{
		Code: nonce, Name: "Reusable", Persona: "Original",
	})
	if err != nil {
		t.Fatal(err)
	}
	device, err := uc.CreateDeviceType(ctx, usecase.DeviceTypeInput{
		Code: nonce, Name: "Dynamic model", CharacterID: character.ID, HasSpeaker: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	voice, err := resources.Create(ctx, domain.Resource{
		Kind: domain.ResourceVoice, Code: nonce, Name: "Voice",
		Provider: "aliyun", Reference: "voice.demo", Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, query := range []string{
			"DELETE FROM device_type_active_configs WHERE device_type_id = ?",
			"DELETE FROM device_type_capability_drafts WHERE device_type_id = ?",
		} {
			if err := db.Exec(query, device.ID).Error; err != nil {
				t.Errorf("cleanup config: %v", err)
			}
		}
		if err := db.Exec("DELETE FROM device_types WHERE id = ?", device.ID).Error; err != nil {
			t.Errorf("cleanup device type: %v", err)
		}
		if err := db.Exec("DELETE FROM characters WHERE id = ?", character.ID).Error; err != nil {
			t.Errorf("cleanup character: %v", err)
		}
		if err := db.Exec("DELETE FROM capability_resources WHERE id = ?", voice.ID).Error; err != nil {
			t.Errorf("cleanup voice: %v", err)
		}
	})
	_, err = active.FindActive(ctx, device.ID)
	assertAppError(t, err, apperr.ErrNotFound)
	if _, err := drafts.Save(ctx, domain.DeviceTypeCapabilities{
		DeviceTypeID: device.ID, VoiceID: voice.ID,
	}, false); err != nil {
		t.Fatal(err)
	}
	first, err := active.Apply(ctx, device.ID, 99)
	if err != nil || first.Version != 1 || first.Voice == nil || first.Voice.ID != voice.ID {
		t.Fatalf("first Apply() = %+v, %v", first, err)
	}
	if _, err := uc.UpdateCharacter(ctx, character.ID, usecase.CharacterInput{
		Name: "Reusable", Persona: "New persona",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := drafts.Save(ctx, domain.DeviceTypeCapabilities{DeviceTypeID: device.ID}, false); err != nil {
		t.Fatal(err)
	}
	unchanged, err := active.FindActive(ctx, device.ID)
	if err != nil || unchanged.Version != 1 || unchanged.Character.Persona != "Original" ||
		unchanged.Voice == nil || unchanged.Voice.ID != voice.ID {
		t.Fatalf("draft mutated active config: %+v, %v", unchanged, err)
	}
	if _, err := drafts.Save(ctx, domain.DeviceTypeCapabilities{
		DeviceTypeID: device.ID, VoiceID: voice.ID,
	}, false); err != nil {
		t.Fatal(err)
	}
	voice.Enabled = false
	if _, err := resources.Update(ctx, voice); err != nil {
		t.Fatal(err)
	}
	_, err = active.Apply(ctx, device.ID, 99)
	assertAppError(t, err, apperr.ErrBadRequest)
	unchanged, err = active.FindActive(ctx, device.ID)
	if err != nil || unchanged.Version != 1 || unchanged.Voice == nil {
		t.Fatalf("failed Apply() changed active snapshot: %+v, %v", unchanged, err)
	}
	if _, err := drafts.Save(ctx, domain.DeviceTypeCapabilities{DeviceTypeID: device.ID}, false); err != nil {
		t.Fatal(err)
	}
	second, err := active.Apply(ctx, device.ID, 99)
	if err != nil || second.Version != 2 || second.Voice != nil || second.Character.Persona != "New persona" {
		t.Fatalf("second Apply() = %+v, %v", second, err)
	}
	reopened, err := catalogmysql.NewActiveConfigStore(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	stored, err := reopened.FindActive(ctx, device.ID)
	if err != nil || stored.Version != 2 || stored.Character.Persona != "New persona" {
		t.Fatalf("reopened FindActive() = %+v, %v", stored, err)
	}
	assertDeviceSkillPublishRollback(t, resources, drafts, active, stored, nonce)
	// Failed capability publications leave the draft unchanged. Clear it
	// before testing an independent character migration.
	if _, err := drafts.Save(ctx, domain.DeviceTypeCapabilities{DeviceTypeID: device.ID}, false); err != nil {
		t.Fatal(err)
	}
	checkStructuredPublication(t, ctx, uc, reopened, stored)
}

func checkStructuredPublication(t *testing.T, ctx context.Context, uc *usecase.Usecase, active *catalogmysql.ActiveConfigStore, legacy domain.PublishedDeviceConfig) {
	t.Helper()
	profile := &domain.CharacterProfile{
		SchemaVersion: domain.CharacterProfileSchemaVersion,
		Identity:      "Structured keeper",
		Examples: []domain.DialogueExample{{
			ID: "example_1", Enabled: true,
			Messages: []domain.ExampleMessage{
				{Role: "user", Content: "Who are you?"},
				{Role: "assistant", Content: "I guard the lighthouse."},
			},
		}},
	}
	draft, err := uc.UpdateCharacter(ctx, legacy.Character.ID, usecase.CharacterInput{
		Name: legacy.Character.Name, Profile: profile, ExpectedRevision: legacy.Character.Revision,
	})
	if err != nil {
		t.Fatal(err)
	}
	unchanged, err := active.FindActive(ctx, legacy.DeviceType.ID)
	if err != nil || unchanged.Version != legacy.Version || unchanged.Character.Profile != nil {
		t.Fatalf("draft replaced legacy active configuration: %+v, %v", unchanged, err)
	}
	published, err := active.Apply(ctx, legacy.DeviceType.ID, 99)
	if err != nil || published.Version != legacy.Version+1 || published.Character.Revision != draft.Revision || published.Character.Profile == nil {
		t.Fatalf("structured Apply() = %+v, %v", published, err)
	}
	profile.Identity = "Edited keeper"
	profile.Examples[0].Messages[1].Content = "Edited answer"
	if _, err := uc.UpdateCharacter(ctx, draft.ID, usecase.CharacterInput{
		Name: draft.Name, Profile: profile, ExpectedRevision: draft.Revision,
	}); err != nil {
		t.Fatal(err)
	}
	assertPublishedProfile(t, ctx, active, published, "Structured keeper", "I guard the lighthouse.")
	next, err := active.Apply(ctx, legacy.DeviceType.ID, 99)
	if err != nil || next.Version != published.Version+1 || next.Character.Revision != draft.Revision+1 {
		t.Fatalf("reapply structured configuration: %+v, %v", next, err)
	}
	assertPublishedProfile(t, ctx, active, next, profile.Identity, profile.Examples[0].Messages[1].Content)
}

func assertPublishedProfile(t *testing.T, ctx context.Context, active *catalogmysql.ActiveConfigStore, expected domain.PublishedDeviceConfig, identity, example string) {
	t.Helper()
	stored, err := active.FindActive(ctx, expected.DeviceType.ID)
	if err != nil || stored.Version != expected.Version || stored.Character.Revision != expected.Character.Revision || stored.Character.Profile == nil {
		t.Fatalf("stored structured configuration: %+v, %v", stored, err)
	}
	compiled, err := promptcompiler.CompileCharacter(stored.Character, domain.MaxCharacterExampleRunes)
	if err != nil || !strings.Contains(compiled.Instruction, identity) || !strings.Contains(compiled.Instruction, example) ||
		strings.Contains(compiled.Instruction, stored.Character.Persona) {
		t.Fatalf("published profile did not compile correctly: %v", err)
	}
}

// Exercise the real Apply transaction with catalog-valid but unpublishable
// device selections. Keep the previously applied revision unchanged.
func assertDeviceSkillPublishRollback(t *testing.T, resources *catalogmysql.ResourceStore, drafts *catalogmysql.CapabilityDraftStore, active *catalogmysql.ActiveConfigStore, previous domain.PublishedDeviceConfig, nonce string) {
	t.Helper()
	ctx := t.Context()
	deviceID := previous.DeviceType.ID
	var ids []int64
	t.Cleanup(func() {
		// t.Context is canceled before cleanup runs.
		cleanupCtx := context.Background()
		if _, err := drafts.Save(cleanupCtx, domain.DeviceTypeCapabilities{DeviceTypeID: deviceID}, false); err != nil {
			t.Errorf("clear device skill draft: %v", err)
		}
		for _, id := range ids {
			if err := resources.Delete(cleanupCtx, id); err != nil {
				t.Errorf("cleanup device skill: %v", err)
			}
		}
	})
	create := func(suffix, reference string) int64 {
		t.Helper()
		resource, err := resources.Create(ctx, domain.Resource{
			Kind: domain.ResourceSkill, Code: nonce + suffix, Name: "Device skill",
			Provider: domain.DeviceSkillProvider, Reference: reference, Enabled: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, resource.ID)
		return resource.ID
	}
	action := create("_action", "action:raise_hand")
	const expression = "expression:happy"
	first := create("_expression_a", expression)
	second := create("_expression_b", expression)
	for _, tc := range []struct {
		skills []int64
		reason string
		id     int64
	}{
		{[]int64{action}, "unbound device action", action},
		{[]int64{first, second}, "duplicate device skill reference", second},
	} {
		if _, err := drafts.Save(ctx, domain.DeviceTypeCapabilities{DeviceTypeID: deviceID, SkillIDs: tc.skills}, false); err != nil {
			t.Fatal(err)
		}
		_, err := active.Apply(ctx, deviceID, previous.PublishedBy)
		assertAppError(t, err, apperr.ErrBadRequest)
		if !strings.Contains(err.Error(), tc.reason) || !strings.Contains(err.Error(), fmt.Sprintf("resource %d", tc.id)) {
			t.Fatalf("missing actionable publication error: %v", err)
		}
		unchanged, err := active.FindActive(ctx, deviceID)
		if err != nil || unchanged.Version != previous.Version || unchanged.Character.Persona != previous.Character.Persona || len(unchanged.Skills) != len(previous.Skills) {
			t.Fatalf("failed device skill Apply changed active snapshot: %+v, %v", unchanged, err)
		}
	}
}
