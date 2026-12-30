package mysql_test

import (
	"testing"

	memorymysql "github.com/NSObjects/PersonaOS/internal/modules/agentdemo/adapters/mysql"
	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/memory"
)

const recallPaintingKeyword = "绘画"

func assertEntrySearchMySQL(t *testing.T, store *memorymysql.Store, scope, other memory.Scope) {
	t.Helper()
	hits, err := store.SearchEntries(t.Context(), scope, []string{recallPaintingKeyword, "not-present"}, 1)
	if err != nil || len(hits) != 1 || hits[0].Content != entryPreferencePainting {
		t.Fatalf("recall result=%+v err=%v", hits, err)
	}
	hits, err = store.SearchEntries(t.Context(), scope, []string{"喜欢的绘画"}, 1)
	if err != nil || len(hits) != 1 || hits[0].Content != entryPreferencePainting {
		t.Fatalf("normalized recall result=%+v err=%v", hits, err)
	}
	for _, target := range []struct {
		scope   memory.Scope
		keyword string
	}{
		{scope: other, keyword: recallPaintingKeyword},
		{scope: scope, keyword: "陶艺"},
		{scope: scope, keyword: "的"},
		{scope: scope, keyword: "%"},
		{scope: scope, keyword: "' OR 1=1 --"},
	} {
		hits, err := store.SearchEntries(t.Context(), target.scope, []string{target.keyword}, 1)
		if err != nil || len(hits) != 0 {
			t.Fatalf("unexpected recall result=%+v err=%v", hits, err)
		}
	}
	if _, err := store.SearchEntries(t.Context(), scope, []string{recallPaintingKeyword}, memory.MaxRecallEntries+1); err == nil {
		t.Fatal("unbounded recall accepted")
	}
}
