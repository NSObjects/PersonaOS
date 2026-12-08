package mysql_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	catalogmysql "github.com/NSObjects/PersonaOS/internal/modules/catalog/adapters/mysql"
	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

// TestResourceStoreMySQLLifecycle exercises real resource uniqueness, persistence and updates.
//
//nolint:funlen // Integration test deliberately covers one complete MySQL resource lifecycle.
func TestResourceStoreMySQLLifecycle(t *testing.T) {
	t.Run("knowledge reference CAS", testKnowledgeReferenceCAS)
	t.Run("knowledge processing archive", testKnowledgeProcessingArchive)
	t.Run("knowledge raw archive", testKnowledgeRawArchive)
	db := integrationDB(t)
	ctx := context.Background()
	store, err := catalogmysql.NewResourceStore(ctx, db)
	if err != nil {
		t.Fatalf("NewResourceStore() error = %v", err)
	}
	code := fmt.Sprintf("d2_%d", time.Now().UnixNano())
	voice, err := store.Create(ctx, domain.Resource{
		Kind: domain.ResourceVoice, Code: code, Name: "Original voice",
		Provider: "aliyun", Reference: "voice-1", Enabled: true,
	})
	if err != nil {
		t.Fatalf("Create(voice) error = %v", err)
	}
	t.Cleanup(func() {
		if err := db.Exec("DELETE FROM capability_resources WHERE id = ?", voice.ID).Error; err != nil {
			t.Errorf("cleanup voice: %v", err)
		}
	})
	if voice.ID <= 0 {
		t.Fatalf("voice.ID = %d, want positive", voice.ID)
	}
	_, err = store.Create(ctx, domain.Resource{
		Kind: domain.ResourceVoice, Code: code, Name: "Duplicate",
		Provider: "aliyun", Reference: "voice-2",
	})
	assertAppError(t, err, apperr.ErrConflict)
	tool, err := store.Create(ctx, domain.Resource{
		Kind: domain.ResourceTool, Code: code, Name: "Same code in other kind",
		Provider: domain.HTTPToolProvider, Reference: "demo_endpoint", Description: "查询资料",
		ToolConfig: `{"method":"GET","input_schema":{"type":"object","properties":{"q":{"type":"string"}}}}`,
	})
	if err != nil {
		t.Fatalf("Create(tool) with reused code error = %v", err)
	}
	t.Cleanup(func() {
		if err := db.Exec("DELETE FROM capability_resources WHERE id = ?", tool.ID).Error; err != nil {
			t.Errorf("cleanup tool: %v", err)
		}
	})
	reopened, err := catalogmysql.NewResourceStore(ctx, db)
	if err != nil {
		t.Fatalf("reopen store error = %v", err)
	}
	storedTool, err := reopened.Find(ctx, tool.ID)
	if err != nil || storedTool.ToolConfig == "" || storedTool.ToolConfig != tool.ToolConfig {
		t.Fatalf("Find(tool) config=%q err=%v", storedTool.ToolConfig, err)
	}
	stored, err := reopened.Find(ctx, voice.ID)
	if err != nil || stored.Reference != "voice-1" {
		t.Fatalf("Find() = %+v, %v, want voice-1", stored, err)
	}
	stored.Name = "Updated voice"
	stored.Enabled = false
	updated, err := reopened.Update(ctx, stored)
	if err != nil || updated.Name != "Updated voice" || updated.Enabled {
		t.Fatalf("Update() = %+v, %v, want disabled updated voice", updated, err)
	}
	voices, err := reopened.List(ctx, domain.ResourceVoice)
	if err != nil {
		t.Fatalf("List(voice) error = %v", err)
	}
	for _, row := range voices {
		if row.ID == tool.ID {
			t.Fatalf("List(voice) includes tool %d", tool.ID)
		}
	}
	if err := reopened.Delete(ctx, voice.ID); err != nil {
		t.Fatalf("Delete(voice) error = %v", err)
	}
	_, err = reopened.Find(ctx, voice.ID)
	assertAppError(t, err, apperr.ErrNotFound)
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	_, err = store.Create(canceled, domain.Resource{
		Kind: domain.ResourceTool, Code: "canceled", Name: "Canceled", Reference: "tools.canceled",
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled Create() error = %v, want context.Canceled", err)
	}
}
