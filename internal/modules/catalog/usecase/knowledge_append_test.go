package usecase_test

import (
	"context"
	"errors"
	"testing"

	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
	"github.com/NSObjects/PersonaOS/internal/modules/catalog/usecase"
	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

type appendFixture struct {
	*resourceMemoryStore
	*knowledgeImportFixture
	versions        map[string][]domain.KnowledgeSourceRevision
	conflict        bool
	archiveFilename string
}

func (f *appendFixture) LoadKnowledgeSource(_ context.Context, version string) (string, string, error) {
	if text, ok := f.indexed[version]; ok {
		if f.archiveFilename != "" {
			return f.archiveFilename, text, nil
		}
		return uploadFilename, text, nil
	}
	return "", "", errors.New("archive unavailable")
}

func (f *appendFixture) VersionSources(_ context.Context, version string) ([]domain.KnowledgeSourceRevision, error) {
	return f.versions[version], nil
}

func (f *appendFixture) ComposeSourceVersion(_ context.Context, version string, sources []domain.KnowledgeSourceRevision) error {
	f.versions[version] = append([]domain.KnowledgeSourceRevision(nil), sources...)
	return nil
}

func (f *appendFixture) UpdateKnowledgeReference(_ context.Context, id int64, expected, next string) error {
	row := f.rows[id]
	if f.conflict || row.Reference != expected {
		return apperr.NewConflict("knowledge version changed")
	}
	row.Reference = next
	f.rows[id] = row
	return nil
}

func newAppendFixture(t *testing.T) (*usecase.ResourceUsecase, *appendFixture, domain.Resource) {
	t.Helper()
	f := &appendFixture{
		resourceMemoryStore:    &resourceMemoryStore{rows: make(map[int64]domain.Resource)},
		knowledgeImportFixture: &knowledgeImportFixture{sources: make(map[string]string), indexed: make(map[string]string)},
		versions:               make(map[string][]domain.KnowledgeSourceRevision),
	}
	uc := usecase.NewResourceUsecase(f).WithKnowledgeImport(f, f)
	row, err := uc.Create(context.Background(), usecase.ResourceInput{
		Kind: domain.ResourceKnowledgeBase, Code: "manual", Name: "Product manual",
		KnowledgeFilename: uploadFilename, KnowledgeText: uploadContent,
	})
	if err != nil {
		t.Fatal(err)
	}
	return uc, f, row
}

func TestAppendKnowledgeSource(t *testing.T) {
	ctx := context.Background()
	uc, f, original := newAppendFixture(t)
	const filename = "notes.txt"
	const content = "Additional instructions"
	next, err := uc.AppendKnowledgeSource(ctx, original.ID, filename, content)
	if err != nil || next.Reference == original.Reference {
		t.Fatalf("next=%+v err=%v", next, err)
	}
	members := f.versions[next.Reference]
	if len(members) != 2 || members[0].Revision != original.Reference ||
		members[1].Name != filename || f.indexed[members[1].Revision] != content {
		t.Fatalf("members=%+v", members)
	}
	if len(f.indexed) != 2 || f.indexed[original.Reference] != uploadContent {
		t.Fatal("existing source was re-indexed or lost")
	}
	duplicate, err := uc.AppendKnowledgeSource(ctx, original.ID, "duplicate.txt", content)
	if err != nil || duplicate.Reference != next.Reference || len(f.indexed) != 2 {
		t.Fatalf("duplicate=%+v err=%v", duplicate, err)
	}
}

func TestAppendKnowledgeSourceFailurePreservesReference(t *testing.T) {
	ctx := context.Background()
	uc, f, original := newAppendFixture(t)
	f.fail = true
	if _, err := uc.AppendKnowledgeSource(ctx, original.ID, "notes.txt", "New instructions"); err == nil {
		t.Fatal("failed indexing accepted")
	}
	f.fail, f.conflict = false, true
	_, err := uc.AppendKnowledgeSource(ctx, original.ID, "notes.txt", "Other instructions")
	requireCode(t, err, apperr.ErrConflict)
	current, err := uc.Find(ctx, original.ID)
	if err != nil || current.Reference != original.Reference {
		t.Fatalf("current=%+v err=%v", current, err)
	}
}

func TestAppendKnowledgeSourceDoesNotGuessLegacyMembership(t *testing.T) {
	ctx := context.Background()
	uc, f, original := newAppendFixture(t)
	delete(f.indexed, original.Reference)
	if _, err := uc.AppendKnowledgeSource(ctx, original.ID, "notes.txt", "New instructions"); err == nil {
		t.Fatal("missing archive accepted")
	}
	if len(f.indexed) != 0 || len(f.versions) != 0 {
		t.Fatal("missing archive caused indexing")
	}
}
