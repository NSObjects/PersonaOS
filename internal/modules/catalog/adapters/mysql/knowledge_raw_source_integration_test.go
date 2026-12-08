package mysql_test

import (
	"bytes"
	"context"
	"testing"

	"github.com/google/uuid"

	catalogmysql "github.com/NSObjects/PersonaOS/internal/modules/catalog/adapters/mysql"
	"github.com/NSObjects/PersonaOS/internal/modules/catalog/knowledgeprocessing"
	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

func testKnowledgeRawArchive(t *testing.T) {
	db := integrationDB(t)
	ctx := context.Background()
	store, err := catalogmysql.NewResourceStore(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	version, legacy := uuid.NewString(), uuid.NewString()
	t.Cleanup(func() {
		if err := db.Exec("DELETE FROM knowledge_sources WHERE version IN ?", []string{version, legacy}).Error; err != nil {
			t.Error(err)
		}
	})
	const filename = "document.pdf"
	data := []byte{0x25, 0x50, 0x44, 0x46, 0, 0xff, 0x80, 0x0a}
	profile := knowledgeprocessing.DefaultProfile()
	if err := store.SaveKnowledgeSourceBytes(ctx, version, filename, data, profile); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveKnowledgeSourceBytes(ctx, version, filename, []byte{1}, profile); err == nil {
		t.Fatal("immutable raw revision overwritten")
	}
	name, got, saved, err := store.LoadKnowledgeSourceBytes(ctx, version)
	if err != nil || name != filename || !bytes.Equal(got, data) || saved == nil || *saved != profile {
		t.Fatalf("binary archive name=%s bytes=%x profile=%v err=%v", name, got, saved, err)
	}
	_, _, err = store.LoadKnowledgeSource(ctx, version)
	assertAppError(t, err, apperr.ErrBadRequest)
	_, _, _, err = store.LoadKnowledgeSourceWithProcessing(ctx, version)
	assertAppError(t, err, apperr.ErrBadRequest)
	const text = "旧文本资料"
	if err := store.SaveKnowledgeSource(ctx, legacy, "legacy.txt", text); err != nil {
		t.Fatal(err)
	}
	_, got, saved, err = store.LoadKnowledgeSourceBytes(ctx, legacy)
	if err != nil || !bytes.Equal(got, []byte(text)) || saved != nil {
		t.Fatalf("legacy bytes=%q profile=%v err=%v", got, saved, err)
	}
	err = store.SaveKnowledgeSourceBytes(ctx, uuid.NewString(), filename, nil, profile)
	assertAppError(t, err, apperr.ErrBadRequest)
}
