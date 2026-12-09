package mysql_test

import (
	"context"
	"testing"

	memorymysql "github.com/NSObjects/PersonaOS/internal/modules/agentdemo/adapters/mysql"
	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/memory"
)

const (
	entryPreferencePottery  = "喜欢陶艺"
	entryPreferencePainting = "喜欢绘画"
)

func claimEntrySource(t *testing.T, store *memorymysql.Store, scope memory.Scope, text string) (uint64, int64) {
	t.Helper()
	ctx := t.Context()
	if err := store.AppendPending(ctx, memory.Exchange{Scope: scope, SessionID: pendingFixtureSessionID, User: text, Assistant: "明白"}); err != nil {
		t.Fatal(err)
	}
	batch := readPendingBatch(t, store, scope, 1)
	id := batch.Exchanges[0].ID
	if err := store.ClaimPending(ctx, scope, batch.Core.Version, []int64{id}); err != nil {
		t.Fatal(err)
	}
	return batch.Core.Version + 1, id
}

func entryPage(t *testing.T, store *memorymysql.Store, scope memory.Scope, count int) []memory.Entry {
	t.Helper()
	entries, err := store.ListEntries(t.Context(), scope, 0, memory.MaxEntryPageSize)
	if err != nil || len(entries) != count {
		t.Fatalf("entries=%+v count=%d err=%v", entries, count, err)
	}
	return entries
}

func testMemoryEntriesMySQL(t *testing.T, store *memorymysql.Store, scope, other memory.Scope) {
	t.Helper()
	ctx := context.Background()
	version, id := claimEntrySource(t, store, scope, "我喜欢陶艺")
	mutation := memory.EntryMutation{
		Kind: memory.EntryPreference, Content: entryPreferencePottery,
		Evidence: memory.EntryEvidence{MessageID: id, Quote: entryPreferencePottery},
	}
	next := memory.CoreMemory{Stable: entryPreferencePottery}
	assertInvalidEntryBatch(t, store, scope, version, mutation, next)
	if err := store.PublishMemoryEntries(ctx, scope, version, next, []memory.EntryMutation{mutation}); err != nil {
		t.Fatal(err)
	}
	first := entryPage(t, store, scope, 1)[0]
	assertPublishedCoreMySQL(t, store, scope, next)
	if first.ID <= 0 || first.Revision != 1 || first.Evidence != mutation.Evidence || first.SourceAt.IsZero() {
		t.Fatalf("invalid entry: %+v", first)
	}
	entryPage(t, store, other, 0)
	assertEntryReplacementMySQL(t, store, scope, first)
	assertEntrySearchMySQL(t, store, scope, other)
	assertEntryClearMySQL(t, store, scope)
}

func assertInvalidEntryBatch(t *testing.T, store *memorymysql.Store, scope memory.Scope, version uint64, good memory.EntryMutation, next memory.CoreMemory) {
	t.Helper()
	bad := good
	bad.Evidence.Quote = "编造的依据"
	if err := store.PublishMemoryEntries(t.Context(), scope, version, next, []memory.EntryMutation{good, bad}); err == nil {
		t.Fatal("invented evidence accepted")
	}
	entryPage(t, store, scope, 0)
	assertPublishedCoreMySQL(t, store, scope, memory.CoreMemory{})
	bad = good
	bad.Evidence.MessageID++
	if err := store.PublishMemoryEntries(t.Context(), scope, version, next, []memory.EntryMutation{bad}); err == nil {
		t.Fatal("unclaimed evidence accepted")
	}
}

func assertEntryReplacementMySQL(t *testing.T, store *memorymysql.Store, scope memory.Scope, old memory.Entry) {
	t.Helper()
	version, id := claimEntrySource(t, store, scope, "我改成喜欢绘画了")
	item := memory.EntryMutation{
		ID: old.ID, Revision: old.Revision, Kind: memory.EntryPreference,
		Content: entryPreferencePainting, Evidence: memory.EntryEvidence{MessageID: id, Quote: entryPreferencePainting},
	}
	next := memory.CoreMemory{Stable: entryPreferencePainting}
	stale := item
	stale.Revision++
	if err := store.PublishMemoryEntries(t.Context(), scope, version, next, []memory.EntryMutation{stale}); err == nil {
		t.Fatal("stale revision accepted")
	}
	if err := store.PublishMemoryEntries(t.Context(), scope, version, next, []memory.EntryMutation{item}); err != nil {
		t.Fatal(err)
	}
	got := entryPage(t, store, scope, 1)[0]
	if got.ID != old.ID || got.Revision != 2 || got.Content != item.Content || !got.CreatedAt.Equal(old.CreatedAt) {
		t.Fatalf("entry replacement: %+v", got)
	}
	assertPublishedCoreMySQL(t, store, scope, next)
}

func assertEntryClearMySQL(t *testing.T, store *memorymysql.Store, scope memory.Scope) {
	t.Helper()
	version, id := claimEntrySource(t, store, scope, "我准备旅行")
	if err := store.ClearMemory(t.Context(), scope); err != nil {
		t.Fatal(err)
	}
	entryPage(t, store, scope, 0)
	item := memory.EntryMutation{
		Kind: memory.EntryGoal, Content: "准备旅行",
		Evidence: memory.EntryEvidence{MessageID: id, Quote: "准备旅行"},
	}
	if err := store.PublishMemoryEntries(t.Context(), scope, version, memory.CoreMemory{}, []memory.EntryMutation{item}); err == nil {
		t.Fatal("pre-clear claim restored entries")
	}
}
