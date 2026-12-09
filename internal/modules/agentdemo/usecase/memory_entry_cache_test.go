package usecase

import (
	"errors"
	"testing"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/memory"
)

func TestEntryPublicationInvalidatesCoreCacheOnlyOnSuccess(t *testing.T) {
	store, cache := coreCacheFixture()
	scope := memory.Scope{OwnerID: 12, CharacterID: 9}
	old := memory.CoreMemory{Stable: entryFixtureOld}
	next := memory.CoreMemory{Stable: entryFixtureNew}
	store.values[scope] = old
	assertCachedCore(t, cache, scope, old)
	store.commitErr = errors.New("combined commit failed")
	if err := cache.PublishMemoryEntries(t.Context(), scope, 1, next, nil); err == nil {
		t.Fatal("expected combined publication failure")
	}
	assertCachedCore(t, cache, scope, old)
	store.commitErr = nil
	if err := cache.PublishMemoryEntries(t.Context(), scope, 1, next, nil); err != nil {
		t.Fatal(err)
	}
	assertCachedCore(t, cache, scope, next)
}
