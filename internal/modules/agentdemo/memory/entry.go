package memory

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"
)

// EntryKind describes the user's remembered information, not model instructions.
type EntryKind string

const (
	// EntryPreference is a stated preference or habit.
	EntryPreference EntryKind = "preference"
	// EntryExperience is a meaningful user-reported event.
	EntryExperience EntryKind = "experience"
	// EntryAgreement is an explicit shared agreement.
	EntryAgreement EntryKind = "agreement"
	// EntryGoal is an ongoing goal or plan.
	EntryGoal EntryKind = "goal"
)

const (
	// MaxEntryContentRunes bounds a normalized memory entry.
	MaxEntryContentRunes = 300
	// MaxEntryEvidenceRunes bounds the literal user quotation.
	MaxEntryEvidenceRunes = 200
	// MaxEntryMutations bounds work in one consolidation transaction.
	MaxEntryMutations = 8
	// MaxEntryPageSize bounds a scoped storage page.
	MaxEntryPageSize = 32
)

// EntryEvidence identifies a literal quotation in a claimed user message.
type EntryEvidence struct {
	MessageID int64
	Quote     string
}

// Entry is durable, scoped memory derived from a user statement. SourceAt
// is the original message time, distinct from publication time.
type Entry struct {
	ID        int64
	Scope     Scope
	Kind      EntryKind
	Content   string
	Evidence  EntryEvidence
	Revision  uint64
	SourceAt  time.Time
	CreatedAt time.Time
	UpdatedAt time.Time
}

// EntryMutation creates a new entry (ID and Revision zero) or replaces a
// scoped entry at its expected revision. The server allocates new IDs.
type EntryMutation struct {
	ID       int64
	Revision uint64
	Kind     EntryKind
	Content  string
	Evidence EntryEvidence
}

// ValidateEntryMutations checks shape and bounds; the store separately
// verifies claim membership, literal evidence, ownership and revisions.
func ValidateEntryMutations(items []EntryMutation) error {
	if len(items) == 0 || len(items) > MaxEntryMutations {
		return errors.New("invalid memory entry mutation count")
	}
	seen := make(map[int64]bool, len(items))
	for _, item := range items {
		if !validEntryMutation(item) || (item.ID > 0 && seen[item.ID]) {
			return errors.New("invalid or duplicate memory entry mutation")
		}
		seen[item.ID] = true
	}
	return nil
}

func validEntryMutation(item EntryMutation) bool {
	if item.ID < 0 || (item.ID == 0) != (item.Revision == 0) || item.Evidence.MessageID <= 0 {
		return false
	}
	switch item.Kind {
	case EntryPreference, EntryExperience, EntryAgreement, EntryGoal:
	default:
		return false
	}
	return validEntryText(item.Content, MaxEntryContentRunes) &&
		validEntryText(item.Evidence.Quote, MaxEntryEvidenceRunes)
}

func validEntryText(text string, maxRunes int) bool {
	return utf8.ValidString(text) && strings.TrimSpace(text) != "" && utf8.RuneCountInString(text) <= maxRunes
}

// EntryPublisher atomically publishes entries and core against one claim.
type EntryPublisher interface {
	PublishMemoryEntries(context.Context, Scope, uint64, CoreMemory, []EntryMutation) error
}

// EntryReader lists a bounded scope-local page in ascending ID order.
type EntryReader interface {
	ListEntries(context.Context, Scope, int64, int) ([]Entry, error)
}

// EntryCandidateReader loads a bounded recent candidate set for an eligible
// consolidation batch. It is not called on the interactive reply path.
type EntryCandidateReader interface {
	ListRecentEntries(context.Context, Scope, int) ([]Entry, error)
}
