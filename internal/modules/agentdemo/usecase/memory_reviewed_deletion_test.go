package usecase

import (
	"context"
	"errors"
	"testing"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/memory"
	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
	"github.com/NSObjects/PersonaOS/internal/platform/requestctx"
)

type reviewedDeletionStore struct {
	*coreCacheStoreStub
	version   uint64
	operation memory.ReviewedEntryDeletion
	scope     memory.Scope
	err       error
}

func (s *reviewedDeletionStore) ReadCoreState(_ context.Context, scope memory.Scope) (memory.CoreState, error) {
	return memory.CoreState{CoreMemory: s.values[scope], Version: s.version}, nil
}

func (s *reviewedDeletionStore) DeleteReviewedEntry(_ context.Context, scope memory.Scope, op memory.ReviewedEntryDeletion) error {
	if s.err != nil {
		return s.err
	}
	s.scope, s.operation = scope, op
	s.values[scope] = op.RetainedCore
	s.version++
	return nil
}

func reviewedDeletionInput() ReviewedMemoryDeletion {
	stable, dynamic := "保留阅读偏好", ""
	return ReviewedMemoryDeletion{
		EntryRevision: 1, CoreVersion: 9, Stable: &stable, Dynamic: &dynamic,
		Reviewed: true, DiscardPending: true,
	}
}

func TestReviewedDeletionRequiresExplicitSummaryAndConsent(t *testing.T) {
	for _, change := range []func(*ReviewedMemoryDeletion){
		func(in *ReviewedMemoryDeletion) { in.Stable = nil },
		func(in *ReviewedMemoryDeletion) { in.Dynamic = nil },
		func(in *ReviewedMemoryDeletion) { in.Reviewed = false },
		func(in *ReviewedMemoryDeletion) { in.DiscardPending = false },
		func(in *ReviewedMemoryDeletion) { in.CoreVersion = 0 },
		func(in *ReviewedMemoryDeletion) { in.EntryRevision = 0 },
	} {
		in := reviewedDeletionInput()
		change(&in)
		if _, err := in.operation(11); err == nil {
			t.Fatal("unreviewed deletion accepted")
		}
	}
	if _, err := reviewedDeletionInput().operation(11); err != nil {
		t.Fatal(err)
	}
}

func TestReviewedDeletionInvalidatesOnlyAfterCommit(t *testing.T) {
	base, _ := coreCacheFixture()
	scope := memory.Scope{OwnerID: 56, CharacterID: 8}
	old := memory.CoreMemory{Stable: "旧记忆仍在"}
	base.values[scope] = old
	store := &reviewedDeletionStore{coreCacheStoreStub: base, version: 9}
	cache := NewCachedMemoryStore(store)
	service := NewMemoryService(cache)
	cfg := &fakeConfigReader{value: domain.PublishedDeviceConfig{Character: domain.Character{ID: scope.CharacterID}}}
	u := NewChatUsecase(cfg, nil).WithMemory(service)
	ctx := requestctx.WithUserID(t.Context(), scope.OwnerID)
	snapshot, err := u.InspectMemory(ctx, 1)
	if err != nil || snapshot.CoreVersion == nil || *snapshot.CoreVersion != 9 || snapshot.Stable != old.Stable {
		t.Fatalf("review snapshot=%+v err=%v", snapshot, err)
	}
	lease := service.beginTurn(scope)
	defer service.endTurn(scope, lease)
	assertCachedCore(t, cache, scope, old)
	in := reviewedDeletionInput()
	store.err = errors.New("review conflict")
	if err := u.DeleteMemoryEntry(ctx, 1, 11, in); !errors.Is(err, store.err) {
		t.Fatalf("failed deletion: %v", err)
	}
	assertCachedCore(t, cache, scope, old)
	assertLeaseCanReserve(t, service, scope, lease)
	store.err = nil
	if err := u.DeleteMemoryEntry(ctx, 1, 11, in); err != nil {
		t.Fatal(err)
	}
	assertCachedCore(t, cache, scope, memory.CoreMemory{Stable: *in.Stable})
	if store.scope != scope || store.operation.EntryID != 11 || service.validRecallLease(scope, lease) {
		t.Fatalf("scope or lease not invalidated: %+v", store.operation)
	}
}
