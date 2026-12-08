package usecase_test

import (
	"context"
	"testing"

	"github.com/cloudwego/eino/schema"

	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
	"github.com/NSObjects/PersonaOS/internal/modules/catalog/knowledgeprocessing"
	"github.com/NSObjects/PersonaOS/internal/modules/catalog/usecase"
)

type documentImportFixture struct {
	*knowledgeImportFixture
	docs    []*schema.Document
	profile knowledgeprocessing.Profile
}

func (f *documentImportFixture) SaveKnowledgeSourceWithProcessing(ctx context.Context, version, filename, text string, profile knowledgeprocessing.Profile) error {
	f.profile = profile
	return f.SaveKnowledgeSource(ctx, version, filename, text)
}

func (f *documentImportFixture) IngestDocuments(_ context.Context, _ string, docs []*schema.Document) error {
	f.docs = docs
	return nil
}

func TestKnowledgeImportUsesNativeDocumentIndexer(t *testing.T) {
	f := &documentImportFixture{knowledgeImportFixture: &knowledgeImportFixture{
		sources: make(map[string]string), indexed: make(map[string]string),
	}}
	uc := usecase.NewResourceUsecase(&resourceMemoryStore{rows: make(map[int64]domain.Resource)}).
		WithKnowledgeImport(f, f)
	row, err := uc.Create(context.Background(), usecase.ResourceInput{
		Kind: domain.ResourceKnowledgeBase, Code: "guide", Name: "Guide",
		KnowledgeFilename: uploadFilename, KnowledgeText: uploadContent,
	})
	if err != nil {
		t.Fatal(err)
	}
	if f.profile != knowledgeprocessing.DefaultProfile() || len(f.docs) != 1 || len(f.indexed) != 0 || f.docs[0].Content != uploadContent ||
		f.docs[0].MetaData["source_revision"] != row.Reference {
		t.Fatalf("native documents=%v legacy indexes=%v", f.docs, f.indexed)
	}
}
