package usecase

import (
	"context"
	"strings"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/memory"
	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

// ReviewedMemoryDeletion requires explicit review and pending-discard consent.
// Both summary fields are required, including deliberately empty strings.
type ReviewedMemoryDeletion struct {
	EntryRevision  uint64  `json:"entry_revision,string"`
	CoreVersion    uint64  `json:"core_version,string"`
	Stable         *string `json:"stable"`
	Dynamic        *string `json:"dynamic"`
	Reviewed       bool    `json:"reviewed"`
	DiscardPending bool    `json:"discard_pending"`
}

func (s *MemoryService) inspectCore(ctx context.Context, scope memory.Scope) (memory.CoreMemory, *uint64, error) {
	if store, ok := s.core.CoreMemoryStore.(memory.ReviewedEntryStore); ok {
		state, err := store.ReadCoreState(ctx, scope)
		if err != nil {
			return memory.CoreMemory{}, nil, err
		}
		return state.CoreMemory, &state.Version, nil
	}
	core, err := s.core.ReadCore(ctx, scope)
	return core, nil, err
}

func (in ReviewedMemoryDeletion) operation(entryID int64) (memory.ReviewedEntryDeletion, error) {
	if entryID <= 0 || in.EntryRevision == 0 || in.CoreVersion == 0 || in.Stable == nil || in.Dynamic == nil ||
		!in.Reviewed || !in.DiscardPending {
		return memory.ReviewedEntryDeletion{}, apperr.NewBadRequest("review both summary fields and confirm pending memory discard")
	}
	core := memory.CoreMemory{Stable: strings.TrimSpace(*in.Stable), Dynamic: strings.TrimSpace(*in.Dynamic)}
	if !validCoreMemoryText(core.Stable) || !validCoreMemoryText(core.Dynamic) {
		return memory.ReviewedEntryDeletion{}, apperr.NewBadRequest("invalid reviewed memory summary")
	}
	return memory.ReviewedEntryDeletion{
		EntryID: entryID, EntryRevision: in.EntryRevision, CoreVersion: in.CoreVersion, RetainedCore: core,
	}, nil
}

// DeleteMemoryEntry applies the owner's reviewed deletion. The old summary
// is never silently cleared or rewritten by an additional model call.
func (u *ChatUsecase) DeleteMemoryEntry(ctx context.Context, deviceTypeID, entryID int64, in ReviewedMemoryDeletion) error {
	scope, _, err := u.memorySnapshotScope(ctx, deviceTypeID)
	if err != nil {
		return err
	}
	operation, err := in.operation(entryID)
	if err != nil {
		return err
	}
	store, ok := u.memory.core.CoreMemoryStore.(memory.ReviewedEntryStore)
	if !ok {
		return apperr.NewBadRequest("reviewed memory deletion is not configured")
	}
	return u.memory.mutateMemory(ctx, scope, func(writeCtx context.Context) error {
		if err := store.DeleteReviewedEntry(writeCtx, scope, operation); err != nil {
			return err
		}
		u.memory.core.Invalidate(scope)
		return nil
	})
}
