package memory

import "context"

// ReviewedEntryDeletion is a deliberate owner operation, not model output.
// Both revisions must match the state reviewed by the owner.
type ReviewedEntryDeletion struct {
	EntryID       int64
	EntryRevision uint64
	CoreVersion   uint64
	RetainedCore  CoreMemory
}

// ReviewedEntryStore provides an authoritative review snapshot and an atomic
// deletion of one entry with an explicitly reviewed replacement summary.
type ReviewedEntryStore interface {
	ReadCoreState(context.Context, Scope) (CoreState, error)
	DeleteReviewedEntry(context.Context, Scope, ReviewedEntryDeletion) error
}
