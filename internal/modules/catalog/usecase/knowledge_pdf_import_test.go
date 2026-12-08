package usecase_test

import (
	"bytes"
	"context"
	"os"
	"testing"

	"github.com/cloudwego/eino/schema"

	"github.com/NSObjects/PersonaOS/internal/modules/catalog/knowledgeprocessing"
	"github.com/NSObjects/PersonaOS/internal/modules/catalog/usecase"
)

type pdfArchiveEntry struct {
	filename string
	data     []byte
	profile  knowledgeprocessing.Profile
}

type pdfImportFixture struct {
	*appendFixture
	raw  map[string]pdfArchiveEntry
	docs map[string][]*schema.Document
}

func (f *pdfImportFixture) SaveKnowledgeSourceBytes(_ context.Context, version, filename string, data []byte, profile knowledgeprocessing.Profile) error {
	f.raw[version] = pdfArchiveEntry{filename: filename, data: bytes.Clone(data), profile: profile}
	return nil
}

func (f *pdfImportFixture) LoadKnowledgeSourceBytes(_ context.Context, version string) (string, []byte, *knowledgeprocessing.Profile, error) {
	entry := f.raw[version]
	return entry.filename, entry.data, &entry.profile, nil
}

func (f *pdfImportFixture) IngestDocuments(_ context.Context, version string, docs []*schema.Document) error {
	f.docs[version] = docs
	return nil
}

func TestKnowledgePDFSourceLifecycle(t *testing.T) {
	ctx := context.Background()
	_, originalFixture, original := newAppendFixture(t)
	f := &pdfImportFixture{
		appendFixture: originalFixture,
		raw:           make(map[string]pdfArchiveEntry),
		docs:          make(map[string][]*schema.Document),
	}
	uc := usecase.NewResourceUsecase(f).WithKnowledgeImport(f, f)
	data, err := os.ReadFile("testdata/one_page.pdf")
	if err != nil {
		t.Fatal(err)
	}
	const filename = "guide.pdf"
	next, err := uc.AppendKnowledgePDF(ctx, original.ID, filename, data)
	if err != nil {
		t.Fatal(err)
	}
	members := f.versions[next.Reference]
	if len(members) != 2 || members[0].Revision != original.Reference {
		t.Fatalf("members=%v", members)
	}
	target := members[1]
	if !bytes.Equal(f.raw[target.Revision].data, data) || len(f.docs[target.Revision]) == 0 {
		t.Fatal("original bytes or parsed PDF missing")
	}
	duplicate, err := uc.AppendKnowledgePDF(ctx, original.ID, filename, data)
	if err != nil || duplicate.Reference != next.Reference {
		t.Fatalf("duplicate=%+v err=%v", duplicate, err)
	}
	rebuilt, err := uc.ReindexKnowledgeSource(ctx, original.ID, target.SourceID, next.Reference)
	if err != nil {
		t.Fatal(err)
	}
	revision := f.versions[rebuilt.Reference][1]
	if revision.SourceID != target.SourceID || revision.Revision == target.Revision ||
		revision.ContentSHA256 != target.ContentSHA256 || !bytes.Equal(f.raw[revision.Revision].data, data) {
		t.Fatalf("rebuilt=%+v original=%+v", revision, target)
	}
}
