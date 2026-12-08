package usecase

import (
	"context"
	"fmt"
	"slices"

	"github.com/google/uuid"

	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
	"github.com/NSObjects/PersonaOS/internal/modules/catalog/knowledgeprocessing"
	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

type sourceMutation struct {
	current  domain.Resource
	members  []domain.KnowledgeSourceRevision
	position int
	versions KnowledgeVersionStore
	pointers knowledgeReferenceStore
}

func (u *ResourceUsecase) loadSourceMutation(ctx context.Context, id int64, sourceID, expected string) (sourceMutation, error) {
	current, err := u.Find(ctx, id)
	if err != nil {
		return sourceMutation{}, err
	}
	if current.Kind != domain.ResourceKnowledgeBase || current.Provider != knowledgeRedisProvider {
		return sourceMutation{}, apperr.NewBadRequest("not a managed knowledge base")
	}
	if expected == "" || sourceID == "" {
		return sourceMutation{}, apperr.NewBadRequest("source and expected version are required")
	}
	if current.Reference != expected {
		return sourceMutation{}, apperr.NewConflict("knowledge version changed")
	}
	versions, versionOK := u.indexer.(KnowledgeVersionStore)
	pointers, pointerOK := u.store.(knowledgeReferenceStore)
	if !versionOK || !pointerOK {
		return sourceMutation{}, apperr.New(apperr.ErrInternalServer, "knowledge source management is not configured")
	}
	members, err := u.currentSources(ctx, versions, current.Reference)
	if err != nil {
		return sourceMutation{}, err
	}
	for i, member := range members {
		if member.SourceID == sourceID {
			return sourceMutation{current: current, members: slices.Clone(members), position: i, versions: versions, pointers: pointers}, nil
		}
	}
	return sourceMutation{}, apperr.NewNotFound("knowledge source")
}

// ReplaceKnowledgeSource indexes a new revision while preserving the source ID.
func (u *ResourceUsecase) ReplaceKnowledgeSource(ctx context.Context, id int64, sourceID, expected, filename, text string) (domain.Resource, error) {
	mutation, err := u.loadSourceMutation(ctx, id, sourceID, expected)
	if err != nil {
		return domain.Resource{}, err
	}
	return u.replaceSource(ctx, mutation, filename, text, nil, false)
}

// ReindexKnowledgeSource rebuilds one source from its verified archived input.
func (u *ResourceUsecase) ReindexKnowledgeSource(ctx context.Context, id int64, sourceID, expected string) (domain.Resource, error) {
	mutation, err := u.loadSourceMutation(ctx, id, sourceID, expected)
	if err != nil {
		return domain.Resource{}, err
	}
	member := mutation.members[mutation.position]
	if knowledgeprocessing.IsPDF(member.Name) {
		return u.reindexBinarySource(ctx, mutation, member)
	}
	filename, text, profile, err := u.loadReindexSource(ctx, member.Revision)
	if err != nil {
		return domain.Resource{}, err
	}
	if knowledgeContentHash(text) != member.ContentSHA256 {
		return domain.Resource{}, apperr.NewConflict("knowledge source archive hash mismatch")
	}
	return u.replaceSource(ctx, mutation, filename, text, profile, true)
}

func (u *ResourceUsecase) replaceSource(ctx context.Context, mutation sourceMutation, filename, text string, profile *knowledgeprocessing.Profile, force bool) (domain.Resource, error) {
	_, source, err := u.prepareKnowledge(ResourceInput{KnowledgeFilename: filename, KnowledgeText: text}, mutation.current.Kind)
	if err != nil {
		return domain.Resource{}, err
	}
	if source == nil {
		return domain.Resource{}, apperr.NewBadRequest("knowledge source is required")
	}
	source.processing = profile
	return u.replacePreparedSource(ctx, mutation, source, force)
}

func (u *ResourceUsecase) replacePreparedSource(ctx context.Context, mutation sourceMutation, source *knowledgeSource, force bool) (domain.Resource, error) {
	hash := source.contentHash()
	member := mutation.members[mutation.position]
	if !force && member.ContentSHA256 == hash && member.Name == source.filename {
		return mutation.current, nil
	}
	for i, other := range mutation.members {
		if i != mutation.position && other.ContentSHA256 == hash &&
			knowledgeprocessing.FormatKey(other.Name) == knowledgeprocessing.FormatKey(source.filename) {
			return domain.Resource{}, apperr.NewConflict("duplicate knowledge source content")
		}
	}
	if err := u.indexKnowledge(ctx, source); err != nil {
		return domain.Resource{}, err
	}
	member.Revision, member.Name, member.ContentSHA256 = source.version, source.filename, hash
	mutation.members[mutation.position] = member
	return u.publishSourceMutation(ctx, mutation)
}

// RemoveKnowledgeSource removes membership only; published versions remain intact.
func (u *ResourceUsecase) RemoveKnowledgeSource(ctx context.Context, id int64, sourceID, expected string) (domain.Resource, error) {
	mutation, err := u.loadSourceMutation(ctx, id, sourceID, expected)
	if err != nil {
		return domain.Resource{}, err
	}
	if len(mutation.members) == 1 {
		return domain.Resource{}, apperr.NewConflict("cannot remove the last knowledge source")
	}
	mutation.members = slices.Delete(mutation.members, mutation.position, mutation.position+1)
	return u.publishSourceMutation(ctx, mutation)
}

func (u *ResourceUsecase) publishSourceMutation(ctx context.Context, mutation sourceMutation) (domain.Resource, error) {
	next := "kb-" + uuid.NewString()
	if err := mutation.versions.ComposeSourceVersion(ctx, next, mutation.members); err != nil {
		return domain.Resource{}, fmt.Errorf("compose knowledge version: %w", err)
	}
	if err := mutation.pointers.UpdateKnowledgeReference(ctx, mutation.current.ID, mutation.current.Reference, next); err != nil {
		return domain.Resource{}, err
	}
	return u.Find(ctx, mutation.current.ID)
}
