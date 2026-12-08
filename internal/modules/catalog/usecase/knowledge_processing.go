package usecase

import (
	"context"

	"github.com/cloudwego/eino/schema"

	"github.com/NSObjects/PersonaOS/internal/modules/catalog/knowledgeprocessing"
	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

// KnowledgeDocumentIndexer consumes native Eino documents. Existing adapters
// that only implement KnowledgeIndexer retain the legacy text ingestion path.
type KnowledgeDocumentIndexer interface {
	IngestDocuments(context.Context, string, []*schema.Document) error
}

func (u *ResourceUsecase) ingestKnowledgeDocuments(ctx context.Context, source *knowledgeSource) error {
	indexer, ok := u.indexer.(KnowledgeDocumentIndexer)
	if !ok {
		if source.raw != nil {
			return apperr.NewConflict("knowledge document indexer is unavailable")
		}
		return u.indexer.IngestText(ctx, source.version, source.text)
	}
	docs, err := processKnowledgeText(ctx, source)
	if err != nil {
		return err
	}
	return indexer.IngestDocuments(ctx, source.version, docs)
}

func processKnowledgeText(ctx context.Context, source *knowledgeSource) ([]*schema.Document, error) {
	profile := knowledgeprocessing.DefaultProfile()
	if source.processing != nil {
		profile = *source.processing
	}
	if err := profile.Validate(); err != nil {
		return nil, err
	}
	if source.raw != nil {
		return knowledgeprocessing.ProcessPDF(ctx, source.version, source.filename, source.raw, profile.Config)
	}
	return knowledgeprocessing.ProcessText(ctx, source.version, source.filename, source.text, profile.Config)
}
