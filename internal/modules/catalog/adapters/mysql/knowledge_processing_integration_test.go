package mysql_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	catalogmysql "github.com/NSObjects/PersonaOS/internal/modules/catalog/adapters/mysql"
	"github.com/NSObjects/PersonaOS/internal/modules/catalog/knowledgeprocessing"
)

func testKnowledgeProcessingArchive(t *testing.T) {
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
	const filename = "guide.txt"
	const content = "archived instructions"
	profile := knowledgeprocessing.DefaultProfile()
	profile.Config.ChunkRunes = 128
	if err := store.SaveKnowledgeSourceWithProcessing(ctx, version, filename, content, profile); err != nil {
		t.Fatal(err)
	}
	name, text, saved, err := store.LoadKnowledgeSourceWithProcessing(ctx, version)
	if err != nil || name != filename || text != content || saved == nil || *saved != profile {
		t.Fatalf("archive name=%s text=%s profile=%+v err=%v", name, text, saved, err)
	}
	if err := store.SaveKnowledgeSource(ctx, legacy, filename, content); err != nil {
		t.Fatal(err)
	}
	_, _, saved, err = store.LoadKnowledgeSourceWithProcessing(ctx, legacy)
	if err != nil || saved != nil {
		t.Fatalf("legacy profile=%v err=%v", saved, err)
	}
}
