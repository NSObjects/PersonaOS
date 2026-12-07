package cataloghttp_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/NSObjects/PersonaOS/internal/modules/audit/oprec"
	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
	cataloghttp "github.com/NSObjects/PersonaOS/internal/modules/catalog/http"
	"github.com/NSObjects/PersonaOS/internal/modules/catalog/usecase"
	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

type sourceAPIStore struct {
	*resourceStoreStub
	sources map[string][]domain.KnowledgeSourceRevision
	indexed map[string]string
}

func (s *sourceAPIStore) SaveKnowledgeSource(context.Context, string, string, string) error {
	return nil
}

func (s *sourceAPIStore) EnsureIndex(context.Context) error { return nil }

func (s *sourceAPIStore) IngestText(_ context.Context, version, text string) error {
	s.indexed[version] = text
	return nil
}

func (s *sourceAPIStore) VersionSources(_ context.Context, version string) ([]domain.KnowledgeSourceRevision, error) {
	return s.sources[version], nil
}

func (s *sourceAPIStore) ComposeSourceVersion(_ context.Context, version string, sources []domain.KnowledgeSourceRevision) error {
	s.sources[version] = append([]domain.KnowledgeSourceRevision(nil), sources...)
	return nil
}

func (s *sourceAPIStore) UpdateKnowledgeReference(_ context.Context, id int64, expected, next string) error {
	row := s.values[id]
	if row.Reference != expected {
		return apperr.NewConflict("knowledge version changed")
	}
	row.Reference = next
	s.values[id] = row
	return nil
}

func TestKnowledgeSourceHTTP(t *testing.T) {
	const path = "/api/capability-resources/1/knowledge-sources"
	const version = "kb-initial"
	const sourceName = "manual.txt"
	store := &sourceAPIStore{
		resourceStoreStub: &resourceStoreStub{values: map[int64]domain.Resource{
			1: {ID: 1, Kind: domain.ResourceKnowledgeBase, Provider: "redis", Reference: version},
			2: {ID: 2, Kind: domain.ResourceVoice},
		}},
		sources: map[string][]domain.KnowledgeSourceRevision{
			version: {{SourceID: "source-1", Revision: "rev-1", Name: sourceName, ContentSHA256: strings.Repeat("a", 64)}},
		},
		indexed: make(map[string]string),
	}
	e := testEcho()
	audit := &fakeAudit{}
	cataloghttp.RegisterResources(e.Group("/api"), cataloghttp.NewResourceHandler(
		usecase.NewResourceUsecase(store).WithKnowledgeImport(store, store), oprec.New(audit),
	))
	initial := call(e, http.MethodGet, path, "")
	if initial.Code != http.StatusOK || !strings.Contains(initial.Body.String(), sourceName) {
		t.Fatalf("list status=%d body=%s", initial.Code, initial.Body.String())
	}
	added := call(e, http.MethodPost, path, `{"filename":"notes.md","text":"additional instructions"}`)
	if added.Code != http.StatusOK {
		t.Fatalf("append status=%d body=%s", added.Code, added.Body.String())
	}
	updated := call(e, http.MethodGet, path, "")
	if updated.Code != http.StatusOK || !strings.Contains(updated.Body.String(), "notes.md") ||
		!strings.Contains(updated.Body.String(), sourceName) || strings.Contains(updated.Body.String(), "additional instructions") {
		t.Fatalf("updated list status=%d body=%s", updated.Code, updated.Body.String())
	}
	if len(audit.records) != 1 || len(store.indexed) != 1 {
		t.Fatalf("audit=%d indexed=%d", len(audit.records), len(store.indexed))
	}
	for _, invalid := range []string{"/api/capability-resources/2/knowledge-sources", "/api/capability-resources/nope/knowledge-sources"} {
		got := call(e, http.MethodGet, invalid, "")
		if got.Code != http.StatusBadRequest {
			t.Fatalf("invalid source list status=%d body=%s", got.Code, got.Body.String())
		}
	}
}
