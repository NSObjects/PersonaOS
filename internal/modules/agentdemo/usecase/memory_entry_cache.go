package usecase

import (
	"context"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/memory"
)

// PublishMemoryEntries invalidates cached core only after the combined commit.
func (s *CachedMemoryStore) PublishMemoryEntries(ctx context.Context, scope memory.Scope, version uint64, next memory.CoreMemory, items []memory.EntryMutation) error {
	if err := s.CoreMemoryStore.PublishMemoryEntries(ctx, scope, version, next, items); err != nil {
		return err
	}
	s.Invalidate(scope)
	return nil
}
