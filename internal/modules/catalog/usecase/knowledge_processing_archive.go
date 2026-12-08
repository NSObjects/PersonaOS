package usecase

import (
	"context"

	"github.com/NSObjects/PersonaOS/internal/modules/catalog/knowledgeprocessing"
	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

type knowledgeProcessingArchiveWriter interface {
	SaveKnowledgeSourceWithProcessing(context.Context, string, string, string, knowledgeprocessing.Profile) error
}

type knowledgeProcessingArchiveReader interface {
	LoadKnowledgeSourceWithProcessing(context.Context, string) (string, string, *knowledgeprocessing.Profile, error)
}

func (u *ResourceUsecase) archiveKnowledgeSource(ctx context.Context, source *knowledgeSource) error {
	if _, native := u.indexer.(KnowledgeDocumentIndexer); !native {
		if source.processing != nil || source.raw != nil {
			return apperr.NewConflict("knowledge document indexer is unavailable")
		}
		return u.sources.SaveKnowledgeSource(ctx, source.version, source.filename, source.text)
	}
	if source.processing == nil {
		profile := knowledgeprocessing.DefaultProfile()
		source.processing = &profile
	}
	if err := source.processing.Validate(); err != nil {
		return err
	}
	if source.raw != nil {
		writer, ok := u.sources.(knowledgeRawArchiveWriter)
		if !ok {
			return apperr.New(apperr.ErrInternalServer, "knowledge binary archive is not configured")
		}
		return writer.SaveKnowledgeSourceBytes(ctx, source.version, source.filename, source.raw, *source.processing)
	}
	writer, ok := u.sources.(knowledgeProcessingArchiveWriter)
	if !ok {
		return apperr.New(apperr.ErrInternalServer, "knowledge processing archive is not configured")
	}
	return writer.SaveKnowledgeSourceWithProcessing(ctx, source.version, source.filename, source.text, *source.processing)
}

func (u *ResourceUsecase) loadReindexSource(ctx context.Context, revision string) (string, string, *knowledgeprocessing.Profile, error) {
	if archive, ok := u.sources.(knowledgeProcessingArchiveReader); ok {
		return archive.LoadKnowledgeSourceWithProcessing(ctx, revision)
	}
	archive, ok := u.sources.(knowledgeArchiveReader)
	if !ok {
		return "", "", nil, apperr.NewConflict("knowledge source archive is unavailable")
	}
	filename, text, err := archive.LoadKnowledgeSource(ctx, revision)
	return filename, text, nil, err
}
