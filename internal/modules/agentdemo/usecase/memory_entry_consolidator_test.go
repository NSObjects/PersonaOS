package usecase

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/memory"
)

const (
	entryFixtureOld  = "曾经喜欢拼图"
	entryFixtureNew  = "现在喜欢木工"
	entryFixtureGoal = "计划制作书架"
)

type entryConsolidationStub struct {
	*consolidationStoreStub
	candidates []memory.Entry
	items      []memory.EntryMutation
	reads      int
	readErr    error
}

func (s *entryConsolidationStub) ListRecentEntries(_ context.Context, _ memory.Scope, limit int) ([]memory.Entry, error) {
	s.reads++
	if limit != consolidationCandidateLimit {
		return nil, errors.New("unexpected candidate limit")
	}
	return s.candidates, s.readErr
}

func (s *entryConsolidationStub) PublishMemoryEntries(ctx context.Context, scope memory.Scope, version uint64, next memory.CoreMemory, items []memory.EntryMutation) error {
	if err := s.PublishCore(ctx, scope, version, next); err != nil {
		return err
	}
	s.items = items
	return nil
}

func entryConsolidationFixture() *entryConsolidationStub {
	store := &entryConsolidationStub{
		consolidationStoreStub: consolidationFixture(),
		candidates:             []memory.Entry{{ID: 91, Revision: 4, Kind: memory.EntryPreference, Content: entryFixtureOld}},
	}
	store.batch.Exchanges[0].User = entryFixtureNew + "，" + entryFixtureGoal
	return store
}

func TestConsolidationPublishesEntriesAndCoreInOneModelCall(t *testing.T) {
	store := entryConsolidationFixture()
	extractor := &consolidationModelStub{result: `{"action":"update","stable":"现在喜欢木工","dynamic":"计划制作书架","entries":[{"kind":"preference","content":"现在喜欢木工","source_index":1,"quote":"现在喜欢木工","target_index":1},{"kind":"goal","content":"计划制作书架","source_index":1,"quote":"计划制作书架","target_index":0}]}`}
	done, err := NewMemoryConsolidator(store).Consolidate(t.Context(), memory.Scope{OwnerID: 1, CharacterID: 2}, extractor, true)
	if err != nil || !done || extractor.calls != 1 || store.reads != 1 || len(store.items) != 2 {
		t.Fatalf("entry publication: done=%t calls=%d reads=%d items=%+v err=%v", done, extractor.calls, store.reads, store.items, err)
	}
	assertEntryConsolidationInput(t, extractor)
	first, second := store.items[0], store.items[1]
	if first.ID != 91 || first.Revision != 4 || first.Evidence.MessageID != 11 || second.ID != 0 || second.Revision != 0 {
		t.Fatalf("entry indices were not resolved: %+v", store.items)
	}
	if store.next.Stable != entryFixtureNew || store.next.Dynamic != entryFixtureGoal {
		t.Fatalf("core publication: %+v", store.next)
	}
}

func assertEntryConsolidationInput(t *testing.T, extractor *consolidationModelStub) {
	t.Helper()
	input := testMessageText(extractor.last[1])
	for _, marker := range []string{`"source_index":1`, `"existing_entries":[{"index":1`, entryFixtureOld, entryFixtureNew} {
		if !strings.Contains(input, marker) {
			t.Fatalf("missing entry context %q", marker)
		}
	}
	instruction := testMessageText(extractor.last[0])
	for _, rule := range []string{"content 只写更正后当前有效的事实", "只保留在 quote 证据中", "不写进更新后的 stable/dynamic 或 content"} {
		if !strings.Contains(instruction, rule) {
			t.Errorf("consolidation instruction missing %q", rule)
		}
	}
	if strings.Contains(input, `"id":91`) || strings.Contains(input, `"revision":4`) {
		t.Fatal("database identifiers leaked into consolidation input")
	}
}

func TestConsolidationRejectsInvalidEntryWithoutPublishingCore(t *testing.T) {
	for _, raw := range []string{
		`{"action":"noop","entries":[{"kind":"goal","content":"测试目标","source_index":1,"quote":"计划制作书架"}]}`,
		`{"action":"update","stable":"","dynamic":"","entries":[{"kind":"goal","content":"测试目标","source_index":2,"quote":"计划制作书架"}]}`,
		`{"action":"update","stable":"","dynamic":"","entries":[{"kind":"goal","content":"测试目标","source_index":1,"quote":"助手提供的事实"}]}`,
		`{"action":"update","stable":"","dynamic":"","entries":[{"kind":"goal","content":"测试目标","source_index":1,"quote":"计划制作书架","target_index":9}]}`,
		`{"action":"update","stable":"","dynamic":"","entries":[{"kind":"goal","content":"联系 12345678","source_index":1,"quote":"计划制作书架"}]}`,
	} {
		store := entryConsolidationFixture()
		extractor := &consolidationModelStub{result: raw}
		c := NewMemoryConsolidator(store)
		done, err := c.Consolidate(t.Context(), memory.Scope{}, extractor, true)
		if err == nil || done || len(store.committed) != 0 || len(store.items) != 0 {
			t.Fatalf("invalid result published: %s err=%v", raw, err)
		}
		done, err = c.Consolidate(t.Context(), memory.Scope{}, extractor, true)
		if err != nil || done || extractor.calls != 1 {
			t.Fatalf("invalid batch retried: %v", err)
		}
	}
}

func TestConsolidationCandidateReadFailureDoesNotRetry(t *testing.T) {
	store := entryConsolidationFixture()
	store.readErr = errors.New("candidate store unavailable")
	extractor := &consolidationModelStub{}
	c := NewMemoryConsolidator(store)
	done, err := c.Consolidate(t.Context(), memory.Scope{}, extractor, true)
	if !errors.Is(err, store.readErr) || done || extractor.calls != 0 || len(store.claimed) != 1 {
		t.Fatalf("candidate read failure: %v", err)
	}
	done, err = c.Consolidate(t.Context(), memory.Scope{}, extractor, true)
	if err != nil || done || store.reads != 1 {
		t.Fatalf("failed candidate batch retried: %v", err)
	}
}

func TestDuplicateEntriesAreNotCreated(t *testing.T) {
	candidate := memory.Entry{ID: 1, Kind: memory.EntryPreference, Content: entryFixtureOld}
	duplicate := memory.EntryMutation{Kind: candidate.Kind, Content: candidate.Content}
	fresh := memory.EntryMutation{Kind: memory.EntryGoal, Content: entryFixtureGoal}
	got := suppressDuplicateEntries([]memory.EntryMutation{duplicate, fresh, fresh}, []memory.Entry{candidate})
	if len(got) != 1 || got[0] != fresh {
		t.Fatalf("duplicate filtering: %+v", got)
	}
}
