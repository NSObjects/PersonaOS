package usecase

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/memory"
)

func TestClearInvalidatesOnlyOldScopedTurnLeases(t *testing.T) {
	_, cache := coreCacheFixture()
	s := NewMemoryService(cache)
	scope := memory.Scope{OwnerID: 1, CharacterID: 2}
	other := memory.Scope{OwnerID: 1, CharacterID: 3}
	old, unrelated := s.beginTurn(scope), s.beginTurn(other)
	defer s.endTurn(other, unrelated)
	if err := s.mutateMemory(t.Context(), scope, func(ctx context.Context) error {
		if s.beginTurn(scope) != nil {
			t.Fatal("turn admitted during clear")
		}
		return cache.ClearMemory(ctx, scope)
	}); err != nil {
		t.Fatal(err)
	}
	if s.remember(memory.Exchange{Scope: scope}, old) {
		t.Fatal("pre-clear turn queued")
	}
	fresh := s.beginTurn(scope)
	s.endTurn(scope, old)
	assertLeaseCanReserve(t, s, scope, fresh)
	assertLeaseCanReserve(t, s, other, unrelated)
	s.endTurn(scope, fresh)
	if _, ok := s.turns[scope]; ok {
		t.Fatal("idle lease retained")
	}
}

func assertLeaseCanReserve(t *testing.T, s *MemoryService, scope memory.Scope, lease *memoryTurnLease) {
	t.Helper()
	_, done, ok := s.reserveWriteWithLease(scope, lease)
	if !ok {
		t.Fatal("valid lease rejected")
	}
	s.releaseWrite(scope, done)
}

func TestFailedClearKeepsExistingTurnLease(t *testing.T) {
	_, cache := coreCacheFixture()
	s := NewMemoryService(cache)
	scope := memory.Scope{OwnerID: 1, CharacterID: 2}
	lease := s.beginTurn(scope)
	defer s.endTurn(scope, lease)
	if err := s.mutateMemory(t.Context(), scope, func(context.Context) error {
		return errors.New("clear failed")
	}); err == nil {
		t.Fatal("expected clear error")
	}
	assertLeaseCanReserve(t, s, scope, lease)
}

type blockedCoreReadStore struct {
	*coreCacheStoreStub
	started chan struct{}
	release chan struct{}
}

func (s *blockedCoreReadStore) ReadCore(ctx context.Context, scope memory.Scope) (memory.CoreMemory, error) {
	value, err := s.coreCacheStoreStub.ReadCore(ctx, scope)
	close(s.started)
	select {
	case <-ctx.Done():
		return memory.CoreMemory{}, ctx.Err()
	case <-s.release:
		return value, err
	}
}

func TestCoreCacheDoesNotReturnClearedInFlightRead(t *testing.T) {
	store, _ := coreCacheFixture()
	scope := memory.Scope{OwnerID: 1, CharacterID: 2}
	store.values[scope] = memory.CoreMemory{Stable: "old"}
	blocked := &blockedCoreReadStore{coreCacheStoreStub: store, started: make(chan struct{}), release: make(chan struct{})}
	cache := NewCachedMemoryStore(blocked)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	type readResult struct {
		value memory.CoreMemory
		err   error
	}
	done := make(chan readResult, 1)
	go func() {
		value, err := cache.ReadCore(ctx, scope)
		done <- readResult{value: value, err: err}
	}()
	select {
	case <-blocked.started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := cache.ClearMemory(ctx, scope); err != nil {
		t.Fatal(err)
	}
	close(blocked.release)
	select {
	case got := <-done:
		if got.err != nil || got.value != (memory.CoreMemory{}) || len(cache.entries) != 0 || len(cache.reads) != 0 {
			t.Fatalf("cleared read returned or cached: %+v", got)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}
