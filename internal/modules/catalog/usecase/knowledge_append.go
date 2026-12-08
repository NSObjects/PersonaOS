package usecase

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"

	"github.com/google/uuid"

	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
	"github.com/NSObjects/PersonaOS/internal/modules/catalog/knowledgeprocessing"
	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

// KnowledgeVersionStore extends the indexer's existing ingestion contract.
type KnowledgeVersionStore interface {
	VersionSources(context.Context, string) ([]domain.KnowledgeSourceRevision, error)
	ComposeSourceVersion(context.Context, string, []domain.KnowledgeSourceRevision) error
}

type knowledgeArchiveReader interface {
	LoadKnowledgeSource(context.Context, string) (string, string, error)
}

type knowledgeReferenceStore interface {
	UpdateKnowledgeReference(context.Context, int64, string, string) error
}

type knowledgeResourceUpdater interface {
	UpdateKnowledgeResource(context.Context, domain.Resource, string) (domain.Resource, error)
}

func (u *ResourceUsecase) updateResource(ctx context.Context, existing, next domain.Resource) (domain.Resource, error) {
	if existing.Kind == domain.ResourceKnowledgeBase {
		if store, ok := u.store.(knowledgeResourceUpdater); ok {
			return store.UpdateKnowledgeResource(ctx, next, existing.Reference)
		}
	}
	return u.store.Update(ctx, next)
}

// AppendKnowledgeSource archives and indexes a new source, composes an
// immutable version from the current membership and advances the resource
// pointer only if no concurrent update has changed it. Identical raw content
// is a no-op under the current text ingestion strategy.
func (u *ResourceUsecase) AppendKnowledgeSource(ctx context.Context, id int64, filename, text string) (domain.Resource, error) {
	current, err := u.Find(ctx, id)
	if err != nil {
		return domain.Resource{}, err
	}
	if current.Kind != domain.ResourceKnowledgeBase || current.Provider != knowledgeRedisProvider {
		return domain.Resource{}, apperr.NewBadRequest("not a managed knowledge base")
	}
	_, source, err := u.prepareKnowledge(ResourceInput{KnowledgeFilename: filename, KnowledgeText: text}, current.Kind)
	if err != nil {
		return domain.Resource{}, err
	}
	if source == nil {
		return domain.Resource{}, apperr.NewBadRequest("knowledge source is required")
	}
	return u.appendSource(ctx, current, source)
}

func (u *ResourceUsecase) appendSource(ctx context.Context, current domain.Resource, source *knowledgeSource) (domain.Resource, error) {
	versions, versionOK := u.indexer.(KnowledgeVersionStore)
	pointers, pointerOK := u.store.(knowledgeReferenceStore)
	if !versionOK || !pointerOK {
		return domain.Resource{}, apperr.New(apperr.ErrInternalServer, "knowledge source management is not configured")
	}
	members, err := u.currentSources(ctx, versions, current.Reference)
	if err != nil {
		return domain.Resource{}, err
	}
	hash := knowledgeContentHash(source.text)
	for _, member := range members {
		if member.ContentSHA256 == hash && knowledgeprocessing.FormatKey(member.Name) == knowledgeprocessing.FormatKey(source.filename) {
			return current, nil
		}
	}
	if err := u.indexKnowledge(ctx, source); err != nil {
		return domain.Resource{}, err
	}
	members = append(members, domain.KnowledgeSourceRevision{
		SourceID: uuid.NewString(), Revision: source.version, Name: source.filename, ContentSHA256: hash,
	})
	next := "kb-" + uuid.NewString()
	if err := versions.ComposeSourceVersion(ctx, next, members); err != nil {
		return domain.Resource{}, fmt.Errorf("compose knowledge version: %w", err)
	}
	if err := pointers.UpdateKnowledgeReference(ctx, current.ID, current.Reference, next); err != nil {
		return domain.Resource{}, err
	}
	return u.Find(ctx, current.ID)
}

func (u *ResourceUsecase) currentSources(ctx context.Context, versions KnowledgeVersionStore, reference string) ([]domain.KnowledgeSourceRevision, error) {
	members, err := versions.VersionSources(ctx, reference)
	if err != nil {
		return nil, err
	}
	if members != nil {
		return members, nil
	}
	// Legacy uploaded sources have an original archived under the exact
	// revision. Never guess membership for an externally indexed corpus.
	archive, ok := u.sources.(knowledgeArchiveReader)
	if !ok {
		return nil, apperr.NewConflict("legacy knowledge source archive is unavailable")
	}
	filename, text, err := archive.LoadKnowledgeSource(ctx, reference)
	if err != nil {
		return nil, fmt.Errorf("read legacy knowledge source: %w", err)
	}
	return []domain.KnowledgeSourceRevision{{
		SourceID: reference, Revision: reference, Name: filename, ContentSHA256: knowledgeContentHash(text),
	}}, nil
}

func knowledgeContentHash(text string) string {
	hash := sha256.Sum256([]byte(text))
	return hex.EncodeToString(hash[:])
}
