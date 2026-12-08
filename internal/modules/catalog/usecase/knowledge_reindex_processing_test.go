package usecase_test

import (
	"context"
	"testing"

	"github.com/cloudwego/eino/schema"

	"github.com/NSObjects/PersonaOS/internal/modules/catalog/knowledgeprocessing"
	"github.com/NSObjects/PersonaOS/internal/modules/catalog/usecase"
)

type processingReindexFixture struct {
	*appendFixture
	profile knowledgeprocessing.Profile
	docs    []*schema.Document
}

func (f *processingReindexFixture) LoadKnowledgeSourceWithProcessing(ctx context.Context, version string) (string, string, *knowledgeprocessing.Profile, error) {
	filename, text, err := f.LoadKnowledgeSource(ctx, version)
	profile := f.profile
	return filename, text, &profile, err
}

func (f *processingReindexFixture) SaveKnowledgeSourceWithProcessing(ctx context.Context, version, filename, text string, profile knowledgeprocessing.Profile) error {
	f.profile = profile
	return f.SaveKnowledgeSource(ctx, version, filename, text)
}

func (f *processingReindexFixture) IngestDocuments(_ context.Context, _ string, docs []*schema.Document) error {
	f.docs = docs
	return nil
}

func TestReindexUsesArchivedProcessingProfile(t *testing.T) {
	_, originalFixture, original := newAppendFixture(t)
	profile := knowledgeprocessing.DefaultProfile()
	profile.Config.ChunkRunes = 128
	profile.Config.OverlapRunes = 12
	f := &processingReindexFixture{appendFixture: originalFixture, profile: profile}
	uc := usecase.NewResourceUsecase(f).WithKnowledgeImport(f, f)
	next, err := uc.ReindexKnowledgeSource(context.Background(), original.ID, original.Reference, original.Reference)
	if err != nil || next.Reference == original.Reference || len(f.docs) == 0 {
		t.Fatalf("reindex=%+v docs=%v err=%v", next, f.docs, err)
	}
	if f.profile != profile || f.docs[0].MetaData["chunk_runes"] != profile.Config.ChunkRunes ||
		f.docs[0].MetaData["overlap_runes"] != profile.Config.OverlapRunes {
		t.Fatalf("archived processing not preserved: %+v", f.docs[0].MetaData)
	}
}
