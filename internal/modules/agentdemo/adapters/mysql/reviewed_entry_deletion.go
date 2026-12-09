package mysql

import (
	"context"

	"gorm.io/gorm"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/memory"
	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

var _ memory.ReviewedEntryStore = (*Store)(nil)

// ReadCoreState reads the authoritative version and summary in one row.
func (s *Store) ReadCoreState(ctx context.Context, scope memory.Scope) (memory.CoreState, error) {
	if ctx == nil || scope.OwnerID <= 0 || scope.CharacterID <= 0 {
		return memory.CoreState{}, apperr.NewBadRequest("invalid memory review scope")
	}
	var state coreMemoryModel
	if err := s.db.WithContext(ctx).Where(scopePredicate, scope.OwnerID, scope.CharacterID).Find(&state).Error; err != nil {
		return memory.CoreState{}, apperr.WrapDatabase(err, "read memory review revision")
	}
	return memory.CoreState{
		CoreMemory: memory.CoreMemory{Stable: state.Stable, Dynamic: state.Dynamic},
		Version:    state.Version,
		ThroughID:  state.ThroughID,
	}, nil
}

// DeleteReviewedEntry preserves unrelated entries and commits the reviewed
// summary and deletion together. Old pending exchanges are discarded by the
// explicit management operation, not replayed from the archive.
func (s *Store) DeleteReviewedEntry(ctx context.Context, scope memory.Scope, in memory.ReviewedEntryDeletion) error {
	if ctx == nil || scope.OwnerID <= 0 || scope.CharacterID <= 0 ||
		in.EntryID <= 0 || in.EntryRevision == 0 || in.CoreVersion == 0 || !validCorePublication(in.RetainedCore) {
		return apperr.NewBadRequest("invalid reviewed entry deletion")
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		state, err := lockCoreState(tx, scope)
		if err != nil {
			return apperr.WrapDatabase(err, "lock memory review")
		}
		if state.Version != in.CoreVersion {
			return apperr.NewConflict("memory summary changed; review again")
		}
		if err := deleteReviewedEntryRow(tx, scope, in); err != nil {
			return err
		}
		if err := tx.Model(&state).Updates(map[string]any{
			coreStableColumn: in.RetainedCore.Stable, coreDynamicColumn: in.RetainedCore.Dynamic,
			coreVersionColumn: state.Version + 1, coreClaimSourcesColumn: "",
		}).Error; err != nil {
			return apperr.WrapDatabase(err, "publish reviewed memory summary")
		}
		if err := tx.Where(scopePredicate, scope.OwnerID, scope.CharacterID).Delete(&pendingExchangeModel{}).Error; err != nil {
			return apperr.WrapDatabase(err, "discard old pending memory")
		}
		return nil
	})
}

func deleteReviewedEntryRow(tx *gorm.DB, scope memory.Scope, in memory.ReviewedEntryDeletion) error {
	result := tx.Where(scopePredicate, scope.OwnerID, scope.CharacterID).
		Where("id = ? AND revision = ?", in.EntryID, in.EntryRevision).Delete(&memoryEntryModel{})
	if result.Error != nil {
		return apperr.WrapDatabase(result.Error, "delete reviewed memory entry")
	}
	if result.RowsAffected != 1 {
		return apperr.NewConflict("memory entry changed or unavailable; review again")
	}
	return nil
}
