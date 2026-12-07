package usecase

import (
	"context"

	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

// KnowledgeSourcesResult identifies the immutable version whose membership
// was read. Sources contains metadata only, not archived document contents.
type KnowledgeSourcesResult struct {
	Version string                           `json:"version"`
	Sources []domain.KnowledgeSourceRevision `json:"sources"`
}

// ListKnowledgeSources resolves the current resource on the server. Clients
// cannot supply an arbitrary manifest or source revision to read.
func (u *ResourceUsecase) ListKnowledgeSources(ctx context.Context, id int64) (KnowledgeSourcesResult, error) {
	current, err := u.Find(ctx, id)
	if err != nil {
		return KnowledgeSourcesResult{}, err
	}
	if current.Kind != domain.ResourceKnowledgeBase || current.Provider != knowledgeRedisProvider {
		return KnowledgeSourcesResult{}, apperr.NewBadRequest("not a managed knowledge base")
	}
	versions, ok := u.indexer.(KnowledgeVersionStore)
	if !ok {
		return KnowledgeSourcesResult{}, apperr.New(apperr.ErrInternalServer, "knowledge source management is not configured")
	}
	sources, err := u.currentSources(ctx, versions, current.Reference)
	if err != nil {
		return KnowledgeSourcesResult{}, err
	}
	return KnowledgeSourcesResult{Version: current.Reference, Sources: sources}, nil
}
