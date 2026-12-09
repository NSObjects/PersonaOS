package usecase

import (
	"context"
	"strconv"
	"time"

	"github.com/NSObjects/PersonaOS/internal/modules/agentdemo/memory"
	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

const memoryEntryManagementPageSize = 16

// MemoryEntryView is the owner-facing allowlist, not the raw storage record.
// Decimal string identifiers avoid loss of precision in browser clients.
type MemoryEntryView struct {
	ID          int64            `json:"id,string"`
	Kind        memory.EntryKind `json:"kind"`
	Content     string           `json:"content"`
	SourceQuote string           `json:"source_quote"`
	SourceAt    time.Time        `json:"source_at"`
	Revision    uint64           `json:"revision,string"`
	CreatedAt   time.Time        `json:"created_at"`
	UpdatedAt   time.Time        `json:"updated_at"`
}

// MemoryEntryPage contains one bounded owner-facing page.
type MemoryEntryPage struct {
	Entries    []MemoryEntryView `json:"entries"`
	NextCursor string            `json:"next_cursor,omitempty"`
}

// ListMemoryEntries resolves scope from authentication and the published
// device config, never from caller-supplied owner or character identifiers.
func (u *ChatUsecase) ListMemoryEntries(ctx context.Context, deviceTypeID, afterID int64) (MemoryEntryPage, error) {
	if afterID < 0 {
		return MemoryEntryPage{}, apperr.NewBadRequest("invalid memory entry cursor")
	}
	scope, _, err := u.memorySnapshotScope(ctx, deviceTypeID)
	if err != nil {
		return MemoryEntryPage{}, err
	}
	reader, ok := u.memory.core.CoreMemoryStore.(memory.EntryReader)
	if !ok {
		return MemoryEntryPage{}, apperr.NewBadRequest("memory entry inspection is not configured")
	}
	readCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	entries, err := reader.ListEntries(readCtx, scope, afterID, memoryEntryManagementPageSize+1)
	if err != nil {
		return MemoryEntryPage{}, err
	}
	if err := readCtx.Err(); err != nil {
		return MemoryEntryPage{}, err
	}
	return memoryEntryPage(scope, afterID, entries)
}

const invalidMemoryEntryPage = "invalid memory entry page"

func memoryEntryPage(scope memory.Scope, afterID int64, entries []memory.Entry) (MemoryEntryPage, error) {
	page := MemoryEntryPage{Entries: make([]MemoryEntryView, 0, min(len(entries), memoryEntryManagementPageSize))}
	if len(entries) > memoryEntryManagementPageSize+1 {
		return MemoryEntryPage{}, apperr.New(apperr.ErrInternalServer, invalidMemoryEntryPage)
	}
	for i, entry := range entries {
		if entry.Scope != scope || entry.ID <= afterID || entry.Revision == 0 {
			return MemoryEntryPage{}, apperr.New(apperr.ErrInternalServer, invalidMemoryEntryPage)
		}
		if i == memoryEntryManagementPageSize {
			page.NextCursor = strconv.FormatInt(afterID, 10)
			break
		}
		page.Entries = append(page.Entries, MemoryEntryView{
			ID: entry.ID, Kind: entry.Kind, Content: entry.Content, SourceQuote: entry.Evidence.Quote,
			SourceAt: entry.SourceAt, Revision: entry.Revision, CreatedAt: entry.CreatedAt, UpdatedAt: entry.UpdatedAt,
		})
		afterID = entry.ID
	}
	return page, nil
}
