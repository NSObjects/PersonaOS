package mysql_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	catalogmysql "github.com/NSObjects/PersonaOS/internal/modules/catalog/adapters/mysql"
	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

func TestKnowledgeReferenceCAS(t *testing.T) {
	db := integrationDB(t)
	ctx := context.Background()
	store, err := catalogmysql.NewResourceStore(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	const initial = "kb-original"
	const next = "kb-next"
	row, err := store.Create(ctx, domain.Resource{
		Kind: domain.ResourceKnowledgeBase, Code: fmt.Sprintf("kb_%d", time.Now().UnixNano()),
		Name: "Manual", Provider: "redis", Reference: initial,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Delete(ctx, row.ID); err != nil {
			t.Error(err)
		}
	})
	if err := store.UpdateKnowledgeReference(ctx, row.ID, initial, next); err != nil {
		t.Fatal(err)
	}
	err = store.UpdateKnowledgeReference(ctx, row.ID, initial, "kb-stale")
	assertAppError(t, err, apperr.ErrConflict)
	_, err = store.UpdateKnowledgeResource(ctx, row, initial)
	assertAppError(t, err, apperr.ErrConflict)
	current, err := store.Find(ctx, row.ID)
	if err != nil || current.Reference != next || current.Name != row.Name {
		t.Fatalf("current=%+v err=%v", current, err)
	}
}
