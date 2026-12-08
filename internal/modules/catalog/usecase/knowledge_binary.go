package usecase

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
	"github.com/NSObjects/PersonaOS/internal/modules/catalog/knowledgeprocessing"
	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

type knowledgeRawArchiveWriter interface {
	SaveKnowledgeSourceBytes(context.Context, string, string, []byte, knowledgeprocessing.Profile) error
}

type knowledgeRawArchiveReader interface {
	LoadKnowledgeSourceBytes(context.Context, string) (string, []byte, *knowledgeprocessing.Profile, error)
}

func (s *knowledgeSource) contentHash() string {
	if s.raw != nil {
		return knowledgeContentHash(string(s.raw))
	}
	return knowledgeContentHash(s.text)
}

func prepareBinarySource(filename string, data []byte) (*knowledgeSource, error) {
	filename = strings.TrimSpace(filename)
	if !knowledgeprocessing.IsPDF(filename) || len(filename) > 255 || !utf8.ValidString(filename) ||
		strings.ContainsAny(filename, "/\\\r\n\x00") || len(data) == 0 || len(data) > knowledgeprocessing.MaxPDFBytes {
		return nil, apperr.NewBadRequest("invalid PDF document")
	}
	return &knowledgeSource{version: "kb-" + uuid.NewString(), filename: filename, raw: data}, nil
}

// AppendKnowledgePDF adds a PDF to an existing managed knowledge base.
func (u *ResourceUsecase) AppendKnowledgePDF(ctx context.Context, id int64, filename string, data []byte) (domain.Resource, error) {
	current, err := u.Find(ctx, id)
	if err != nil {
		return domain.Resource{}, err
	}
	if current.Kind != domain.ResourceKnowledgeBase || current.Provider != knowledgeRedisProvider {
		return domain.Resource{}, apperr.NewBadRequest("not a managed knowledge base")
	}
	source, err := prepareBinarySource(filename, data)
	if err != nil {
		return domain.Resource{}, err
	}
	return u.appendSource(ctx, current, source)
}

// ReplaceKnowledgePDF creates a new binary revision under the same source ID.
func (u *ResourceUsecase) ReplaceKnowledgePDF(ctx context.Context, id int64, sourceID, expected, filename string, data []byte) (domain.Resource, error) {
	mutation, err := u.loadSourceMutation(ctx, id, sourceID, expected)
	if err != nil {
		return domain.Resource{}, err
	}
	source, err := prepareBinarySource(filename, data)
	if err != nil {
		return domain.Resource{}, err
	}
	return u.replacePreparedSource(ctx, mutation, source, false)
}

func (u *ResourceUsecase) reindexBinarySource(ctx context.Context, mutation sourceMutation, member domain.KnowledgeSourceRevision) (domain.Resource, error) {
	archive, ok := u.sources.(knowledgeRawArchiveReader)
	if !ok {
		return domain.Resource{}, apperr.NewConflict("knowledge binary archive is unavailable")
	}
	filename, data, profile, err := archive.LoadKnowledgeSourceBytes(ctx, member.Revision)
	if err != nil {
		return domain.Resource{}, err
	}
	source, err := prepareBinarySource(filename, data)
	if err != nil {
		return domain.Resource{}, err
	}
	if source.contentHash() != member.ContentSHA256 {
		return domain.Resource{}, apperr.NewConflict("knowledge source archive hash mismatch")
	}
	source.processing = profile
	return u.replacePreparedSource(ctx, mutation, source, true)
}
