package mysql

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/memory"
	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

type memoryEntryModel struct {
	ID              int64            `gorm:"primaryKey;index:idx_memory_entry_scope,priority:3;index:idx_memory_entry_recent,priority:4"`
	OwnerID         int64            `gorm:"not null;index:idx_memory_entry_scope,priority:1;index:idx_memory_entry_recent,priority:1"`
	CharacterID     int64            `gorm:"not null;index:idx_memory_entry_scope,priority:2;index:idx_memory_entry_recent,priority:2"`
	Kind            memory.EntryKind `gorm:"type:varchar(16);not null"`
	Content         string           `gorm:"type:varchar(300);not null"`
	SourceMessageID int64            `gorm:"not null"`
	SourceQuote     string           `gorm:"type:varchar(200);not null"`
	Revision        uint64           `gorm:"not null"`
	SourceAt        time.Time        `gorm:"not null"`
	CreatedAt       time.Time        `gorm:"not null"`
	UpdatedAt       time.Time        `gorm:"not null;index:idx_memory_entry_recent,priority:3"`
}

func (memoryEntryModel) TableName() string { return "memory_entries" }

var (
	_ memory.EntryPublisher       = (*Store)(nil)
	_ memory.EntryReader          = (*Store)(nil)
	_ memory.EntryCandidateReader = (*Store)(nil)
)

// PublishMemoryEntries validates the current claim and commits the entire
// core/entry update or nothing. No historical archive is reprocessed.
func (s *Store) PublishMemoryEntries(ctx context.Context, scope memory.Scope, version uint64, next memory.CoreMemory, items []memory.EntryMutation) error {
	if ctx == nil || scope.OwnerID <= 0 || scope.CharacterID <= 0 || version == 0 || !validCorePublication(next) {
		return apperr.NewBadRequest("invalid memory entry publication")
	}
	if err := memory.ValidateEntryMutations(items); err != nil {
		return apperr.NewBadRequest(err.Error())
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		state, err := lockCoreState(tx, scope)
		if err != nil {
			return apperr.WrapDatabase(err, "lock entry publication")
		}
		if state.Version != version || state.ClaimSources == "" {
			return apperr.NewConflict("stale memory entry claim")
		}
		if err := publishClaimedEntries(tx, scope, state.ClaimSources, items); err != nil {
			return err
		}
		err = tx.Model(&state).Updates(map[string]any{
			coreStableColumn: next.Stable, coreDynamicColumn: next.Dynamic, coreVersionColumn: version + 1, coreClaimSourcesColumn: "",
		}).Error
		if err != nil {
			return apperr.WrapDatabase(err, "publish core and entries")
		}
		return nil
	})
}

func publishClaimedEntries(tx *gorm.DB, scope memory.Scope, sources string, items []memory.EntryMutation) error {
	var ids []int64
	if err := json.Unmarshal([]byte(sources), &ids); err != nil || len(ids) == 0 || len(ids) > memory.MaxPendingBatchSize {
		return apperr.NewConflict("invalid memory entry claim sources")
	}
	for _, item := range items {
		if !slices.Contains(ids, item.Evidence.MessageID) {
			return apperr.NewBadRequest("memory evidence is outside the claimed batch")
		}
		source, err := readEntryEvidence(tx, scope, item.Evidence)
		if err != nil {
			return err
		}
		if err := writeMemoryEntry(tx, scope, item, source.CreatedAt); err != nil {
			return err
		}
	}
	return nil
}

func readEntryEvidence(tx *gorm.DB, scope memory.Scope, evidence memory.EntryEvidence) (conversationMessageModel, error) {
	var source conversationMessageModel
	result := tx.Where(scopePredicate, scope.OwnerID, scope.CharacterID).
		Where("id = ? AND role = ?", evidence.MessageID, "user").Find(&source)
	if result.Error != nil {
		return source, apperr.WrapDatabase(result.Error, "read memory evidence")
	}
	if result.RowsAffected != 1 || !strings.Contains(source.Content, evidence.Quote) {
		return source, apperr.NewBadRequest("memory evidence is not a literal scoped user statement")
	}
	return source, nil
}

func writeMemoryEntry(tx *gorm.DB, scope memory.Scope, item memory.EntryMutation, sourceAt time.Time) error {
	now := time.Now().UTC()
	if item.ID == 0 {
		err := tx.Create(&memoryEntryModel{
			OwnerID: scope.OwnerID, CharacterID: scope.CharacterID, Kind: item.Kind,
			Content: item.Content, SourceMessageID: item.Evidence.MessageID, SourceQuote: item.Evidence.Quote,
			Revision: 1, SourceAt: sourceAt, CreatedAt: now, UpdatedAt: now,
		}).Error
		if err != nil {
			return apperr.WrapDatabase(err, "insert memory entry")
		}
		return nil
	}
	result := tx.Model(&memoryEntryModel{}).Where(scopePredicate, scope.OwnerID, scope.CharacterID).
		Where("id = ? AND revision = ?", item.ID, item.Revision).
		Updates(map[string]any{
			"kind": item.Kind, "content": item.Content, "source_message_id": item.Evidence.MessageID,
			"source_quote": item.Evidence.Quote, "source_at": sourceAt, "revision": item.Revision + 1, "updated_at": now,
		})
	if result.Error != nil {
		return apperr.WrapDatabase(result.Error, "update memory entry")
	}
	if result.RowsAffected != 1 {
		return apperr.NewConflict("stale or unavailable memory entry")
	}
	return nil
}

// ListEntries returns only an explicitly scoped, bounded keyset page. It
// does not search archives, invoke a model, or automatically recall entries.
func (s *Store) ListEntries(ctx context.Context, scope memory.Scope, afterID int64, limit int) ([]memory.Entry, error) {
	if ctx == nil || scope.OwnerID <= 0 || scope.CharacterID <= 0 || afterID < 0 || limit < 1 || limit > memory.MaxEntryPageSize {
		return nil, apperr.NewBadRequest("invalid memory entry page")
	}
	var rows []memoryEntryModel
	if err := s.db.WithContext(ctx).Where(scopePredicate, scope.OwnerID, scope.CharacterID).
		Where("id > ?", afterID).Order("id ASC").Limit(limit).Find(&rows).Error; err != nil {
		return nil, apperr.WrapDatabase(err, "list memory entries")
	}
	return memoryEntries(scope, rows), nil
}

// ListRecentEntries loads the newest scoped candidates with stable tie order.
func (s *Store) ListRecentEntries(ctx context.Context, scope memory.Scope, limit int) ([]memory.Entry, error) {
	if ctx == nil || scope.OwnerID <= 0 || scope.CharacterID <= 0 || limit < 1 || limit > memory.MaxEntryPageSize {
		return nil, apperr.NewBadRequest("invalid memory candidate limit")
	}
	var rows []memoryEntryModel
	if err := s.db.WithContext(ctx).Where(scopePredicate, scope.OwnerID, scope.CharacterID).
		Order("updated_at DESC, id DESC").Limit(limit).Find(&rows).Error; err != nil {
		return nil, apperr.WrapDatabase(err, "list recent memory entries")
	}
	return memoryEntries(scope, rows), nil
}

func memoryEntries(scope memory.Scope, rows []memoryEntryModel) []memory.Entry {
	entries := make([]memory.Entry, 0, len(rows))
	for _, row := range rows {
		entries = append(entries, memory.Entry{
			ID: row.ID, Scope: scope, Kind: row.Kind, Content: row.Content, Revision: row.Revision,
			Evidence: memory.EntryEvidence{MessageID: row.SourceMessageID, Quote: row.SourceQuote},
			SourceAt: row.SourceAt, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
		})
	}
	return entries
}
