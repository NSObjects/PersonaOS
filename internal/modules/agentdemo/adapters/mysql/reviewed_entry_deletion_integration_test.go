package mysql_test

import (
	"testing"

	memorymysql "github.com/NSObjects/PersonaOS/internal/modules/agentdemo/adapters/mysql"
	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/memory"
)

const (
	reviewedDeletedContent  = "喜欢陶艺"
	reviewedRetainedContent = "准备旅行"
)

func reviewedDeletionFixture(t *testing.T, store *memorymysql.Store, scope memory.Scope) []memory.Entry {
	t.Helper()
	version, id := claimEntrySource(t, store, scope, reviewedDeletedContent+"，"+reviewedRetainedContent)
	items := []memory.EntryMutation{
		{Kind: memory.EntryPreference, Content: reviewedDeletedContent, Evidence: memory.EntryEvidence{MessageID: id, Quote: reviewedDeletedContent}},
		{Kind: memory.EntryGoal, Content: reviewedRetainedContent, Evidence: memory.EntryEvidence{MessageID: id, Quote: reviewedRetainedContent}},
	}
	if err := store.PublishMemoryEntries(t.Context(), scope, version, memory.CoreMemory{
		Stable: reviewedDeletedContent, Dynamic: reviewedRetainedContent,
	}, items); err != nil {
		t.Fatal(err)
	}
	return entryPage(t, store, scope, 2)
}

func testReviewedEntryDeletionMySQL(t *testing.T, store *memorymysql.Store, scope, other memory.Scope) {
	t.Helper()
	entries := reviewedDeletionFixture(t, store, scope)
	oldClaim, _ := claimEntrySource(t, store, scope, "仍在讨论旧偏好")
	state, err := store.ReadCoreState(t.Context(), scope)
	if err != nil || state.Version != oldClaim {
		t.Fatalf("review state=%+v err=%v", state, err)
	}
	in := memory.ReviewedEntryDeletion{
		EntryID: entries[0].ID, EntryRevision: entries[0].Revision, CoreVersion: state.Version,
		RetainedCore: memory.CoreMemory{Dynamic: reviewedRetainedContent},
	}
	assertRejectedReviewedDeletion(t, store, scope, other, in)
	if err := store.AppendPending(t.Context(), memory.Exchange{
		Scope: scope, SessionID: pendingFixtureSessionID,
		User: "继续旧话题", Assistant: "知道了",
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteReviewedEntry(t.Context(), scope, in); err != nil {
		t.Fatal(err)
	}
	assertReviewedDeletionResult(t, store, scope, entries[1], in)
}

func assertRejectedReviewedDeletion(t *testing.T, store *memorymysql.Store, scope, other memory.Scope, in memory.ReviewedEntryDeletion) {
	t.Helper()
	stale := in
	stale.CoreVersion++
	if err := store.DeleteReviewedEntry(t.Context(), scope, stale); err == nil {
		t.Fatal("stale summary revision accepted")
	}
	stale = in
	stale.EntryRevision++
	if err := store.DeleteReviewedEntry(t.Context(), scope, stale); err == nil {
		t.Fatal("stale entry revision accepted")
	}
	if err := store.DeleteReviewedEntry(t.Context(), other, in); err == nil {
		t.Fatal("cross-scope deletion accepted")
	}
	entryPage(t, store, scope, 2)
	assertPublishedCoreMySQL(t, store, scope, memory.CoreMemory{Stable: reviewedDeletedContent, Dynamic: reviewedRetainedContent})
}

func assertReviewedDeletionResult(t *testing.T, store *memorymysql.Store, scope memory.Scope, retained memory.Entry, in memory.ReviewedEntryDeletion) {
	t.Helper()
	entries := entryPage(t, store, scope, 1)
	if entries[0].ID != retained.ID || entries[0].Content != retained.Content || entries[0].Revision != retained.Revision {
		t.Fatalf("unrelated entry changed: %+v", entries)
	}
	assertPublishedCoreMySQL(t, store, scope, in.RetainedCore)
	state, err := store.ReadCoreState(t.Context(), scope)
	if err != nil || state.Version != in.CoreVersion+1 {
		t.Fatalf("review version=%+v err=%v", state, err)
	}
	batch, err := store.ReadPending(t.Context(), scope, 1)
	if err != nil || len(batch.Exchanges) != 0 {
		t.Fatalf("old pending remained: %+v err=%v", batch, err)
	}
	if err := store.PublishCore(t.Context(), scope, in.CoreVersion, memory.CoreMemory{Stable: reviewedDeletedContent}); err == nil {
		t.Fatal("pre-deletion consolidation restored core")
	}
}
