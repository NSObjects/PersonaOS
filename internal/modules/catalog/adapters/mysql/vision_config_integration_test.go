package mysql_test

import (
	"fmt"
	"testing"
	"time"

	catalogmysql "github.com/NSObjects/PersonaOS/internal/modules/catalog/adapters/mysql"
	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
	"github.com/NSObjects/PersonaOS/internal/modules/catalog/usecase"
	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

func TestVisionDraftPublicationMySQL(t *testing.T) {
	db := integrationDB(t)
	ctx := t.Context()
	catalog, err := catalogmysql.NewStore(ctx, db)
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
	code := fmt.Sprintf("vision_%d", time.Now().UnixNano())
	character, err := uc.CreateCharacter(ctx, usecase.CharacterInput{Code: code, Name: "Vision fixture", Persona: "Friendly"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Exec("DELETE FROM characters WHERE id = ?", character.ID).Error; err != nil {
			t.Errorf("cleanup vision character: %v", err)
		}
	})
	device, err := uc.CreateDeviceType(ctx, usecase.DeviceTypeInput{Code: code, Name: "Camera", CharacterID: character.ID, HasCamera: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Exec("DELETE FROM device_types WHERE id = ?", device.ID).Error; err != nil {
			t.Errorf("cleanup vision device: %v", err)
		}
	})
	checkVisionDraftPublication(t, drafts, active, device.ID)
	checkVisionCameraRemoval(t, uc, drafts, active, device)
}

func checkVisionDraftPublication(t *testing.T, drafts *catalogmysql.CapabilityDraftStore, active *catalogmysql.ActiveConfigStore, id int64) {
	t.Helper()
	ctx := t.Context()
	selection := domain.DeviceTypeCapabilities{DeviceTypeID: id}
	first, err := active.Apply(ctx, id, 99)
	if err != nil || first.Capabilities.Vision.Enabled {
		t.Fatalf("default active: %+v, %v", first.Capabilities.Vision, err)
	}
	selection.Vision.Enabled = true
	saved, err := drafts.Save(ctx, selection, false)
	if err != nil || !saved.Vision.Enabled || saved.Vision.IntervalMS != domain.DefaultVisionIntervalMS {
		t.Fatalf("saved vision: %+v, %v", saved.Vision, err)
	}
	selection.Vision = domain.VisionConfig{}
	saved, err = drafts.Save(ctx, selection, true)
	if err != nil || !saved.Vision.Enabled {
		t.Fatalf("resource-only save lost vision: %+v, %v", saved.Vision, err)
	}
	invalid := selection
	invalid.ToolIDs = []int64{999999999}
	_, err = drafts.Save(ctx, invalid, false)
	assertAppError(t, err, apperr.ErrBadRequest)
	stored, err := drafts.Find(ctx, id)
	if err != nil || !stored.Vision.Enabled {
		t.Fatalf("failed resource save changed vision: %+v, %v", stored.Vision, err)
	}
	unchanged, err := active.FindActive(ctx, id)
	if err != nil || unchanged.Version != first.Version || unchanged.Capabilities.Vision.Enabled {
		t.Fatalf("draft leaked to active: %+v, %v", unchanged.Capabilities.Vision, err)
	}
	second, err := active.Apply(ctx, id, 99)
	if err != nil || second.Version != first.Version+1 || second.Capabilities.Vision != stored.Vision {
		t.Fatalf("vision publish: %+v, %v", second.Capabilities.Vision, err)
	}
}

func checkVisionCameraRemoval(t *testing.T, uc *usecase.Usecase, drafts *catalogmysql.CapabilityDraftStore, active *catalogmysql.ActiveConfigStore, device domain.DeviceType) {
	t.Helper()
	ctx := t.Context()
	previous, err := active.FindActive(ctx, device.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := uc.UpdateDeviceType(ctx, device.ID, usecase.DeviceTypeInput{
		Name: device.Name, CharacterID: device.CharacterID,
	}); err != nil {
		t.Fatal(err)
	}
	_, err = active.Apply(ctx, device.ID, 99)
	assertAppError(t, err, apperr.ErrBadRequest)
	stored, err := active.FindActive(ctx, device.ID)
	if err != nil || stored.Version != previous.Version || !stored.Capabilities.Vision.Enabled {
		t.Fatalf("invalid publish changed active revision: %+v, %v", stored.Capabilities.Vision, err)
	}
	if _, err := drafts.Save(ctx, domain.DeviceTypeCapabilities{DeviceTypeID: device.ID}, false); err != nil {
		t.Fatal(err)
	}
	disabled, err := active.Apply(ctx, device.ID, 99)
	if err != nil || disabled.Capabilities.Vision.Enabled || disabled.Version != previous.Version+1 {
		t.Fatalf("disable publish: %+v, %v", disabled.Capabilities.Vision, err)
	}
}
