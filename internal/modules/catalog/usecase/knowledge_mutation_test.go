package usecase_test

import (
	"context"
	"testing"

	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

func TestKnowledgeSourceMutationLifecycle(t *testing.T) {
	ctx := context.Background()
	uc, f, original := newAppendFixture(t)
	const filename = "reference.md"
	next, err := uc.AppendKnowledgeSource(ctx, original.ID, filename, "additional material")
	if err != nil {
		t.Fatal(err)
	}
	old := f.versions[next.Reference]
	target := old[0]
	updated, err := uc.ReplaceKnowledgeSource(ctx, original.ID, target.SourceID, next.Reference, uploadFilename, "replacement material")
	if err != nil {
		t.Fatal(err)
	}
	members := f.versions[updated.Reference]
	if len(members) != 2 || members[0].SourceID != target.SourceID ||
		members[0].Revision == target.Revision || members[1] != old[1] || old[0] != target {
		t.Fatalf("membership changed unexpectedly: %v", members)
	}
	reindexed, err := uc.ReindexKnowledgeSource(ctx, original.ID, target.SourceID, updated.Reference)
	if err != nil {
		t.Fatal(err)
	}
	rebuilt := f.versions[reindexed.Reference]
	if rebuilt[0].Revision == members[0].Revision || rebuilt[0].ContentSHA256 != members[0].ContentSHA256 {
		t.Fatalf("invalid rebuilt revision: %v", rebuilt)
	}
	reduced, err := uc.RemoveKnowledgeSource(ctx, original.ID, target.SourceID, reindexed.Reference)
	if err != nil {
		t.Fatal(err)
	}
	if remaining := f.versions[reduced.Reference]; len(remaining) != 1 || remaining[0] != old[1] {
		t.Fatalf("remaining=%v", remaining)
	}
}

func TestKnowledgeSourceMutationRejectsStaleAndUnknown(t *testing.T) {
	ctx := context.Background()
	uc, f, original := newAppendFixture(t)
	_, err := uc.RemoveKnowledgeSource(ctx, original.ID, original.Reference, "stale")
	requireCode(t, err, apperr.ErrConflict)
	_, err = uc.RemoveKnowledgeSource(ctx, original.ID, "unrelated", original.Reference)
	requireCode(t, err, apperr.ErrNotFound)
	_, err = uc.RemoveKnowledgeSource(ctx, original.ID, original.Reference, original.Reference)
	requireCode(t, err, apperr.ErrConflict)
	f.fail = true
	_, err = uc.ReplaceKnowledgeSource(ctx, original.ID, original.Reference, original.Reference, uploadFilename, "changed material")
	if err == nil {
		t.Fatal("failed index accepted")
	}
	if f.rows[original.ID].Reference != original.Reference {
		t.Fatal("failed mutation changed active version")
	}
}
