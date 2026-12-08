package redisrag

import (
	"context"
	"strings"
	"testing"

	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
	"github.com/NSObjects/PersonaOS/internal/modules/catalog/knowledgeprocessing"
	catalog "github.com/NSObjects/PersonaOS/internal/modules/catalog/usecase"
	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

// Only the metadata/archive storage is a fixture. The catalog use case,
// Eino parser/splitter/indexer/retriever and Redis Search are production code.
type demoKnowledgeArchive struct {
	catalog.ResourceStore
	resources map[int64]domain.Resource
	sources   map[string]demoSource
}

type demoSource struct {
	filename string
	text     string
	profile  knowledgeprocessing.Profile
}

func (a *demoKnowledgeArchive) Create(_ context.Context, row domain.Resource) (domain.Resource, error) {
	row.ID = int64(len(a.resources) + 1)
	a.resources[row.ID] = row
	return row, nil
}

func (a *demoKnowledgeArchive) Find(_ context.Context, id int64) (domain.Resource, error) {
	row, ok := a.resources[id]
	if !ok {
		return domain.Resource{}, apperr.NewNotFound("knowledge resource")
	}
	return row, nil
}

func (a *demoKnowledgeArchive) SaveKnowledgeSource(ctx context.Context, version, filename, text string) error {
	return a.SaveKnowledgeSourceWithProcessing(ctx, version, filename, text, knowledgeprocessing.DefaultProfile())
}

func (a *demoKnowledgeArchive) SaveKnowledgeSourceWithProcessing(_ context.Context, version, filename, text string, profile knowledgeprocessing.Profile) error {
	a.sources[version] = demoSource{filename: filename, text: text, profile: profile}
	return nil
}

func (a *demoKnowledgeArchive) LoadKnowledgeSource(_ context.Context, version string) (string, string, error) {
	source, ok := a.sources[version]
	if !ok {
		return "", "", apperr.NewNotFound("knowledge source")
	}
	return source.filename, source.text, nil
}

func (a *demoKnowledgeArchive) LoadKnowledgeSourceWithProcessing(_ context.Context, version string) (string, string, *knowledgeprocessing.Profile, error) {
	source, ok := a.sources[version]
	if !ok {
		return "", "", nil, apperr.NewNotFound("knowledge source")
	}
	return source.filename, source.text, &source.profile, nil
}

func (a *demoKnowledgeArchive) UpdateKnowledgeReference(ctx context.Context, id int64, expected, next string) error {
	row, err := a.Find(ctx, id)
	if err != nil {
		return err
	}
	if row.Reference != expected {
		return apperr.NewConflict("knowledge version changed")
	}
	row.Reference = next
	a.resources[id] = row
	return nil
}

const (
	demoManual = "manual.md"
	demoOld    = "LX-7429"
	demoNew    = "LX-9351"
	demoDenied = "PRIVATE-002"
	demoQuery  = "徽章编号"
)

func TestManagedKnowledgeDemoLifecycle(t *testing.T) {
	ctx, store := compositeTestStore(t)
	archive := &demoKnowledgeArchive{
		resources: make(map[int64]domain.Resource),
		sources:   make(map[string]demoSource),
	}
	uc := catalog.NewResourceUsecase(archive).WithKnowledgeImport(archive, store).WithKnowledgeInspector(store)
	original := createDemoKnowledge(t, ctx, uc, "demo_manual", demoOld)
	_ = createDemoKnowledge(t, ctx, uc, "demo_private", demoDenied)
	next, err := uc.AppendKnowledgeSource(ctx, original.ID, "instructions.csv", "项目,说明\n充电,使用 USB-C 接口")
	if err != nil {
		t.Fatal(err)
	}
	sources, err := uc.ListKnowledgeSources(ctx, original.ID)
	if err != nil || len(sources.Sources) != 2 || sources.Sources[0].Revision != original.Reference {
		t.Fatalf("sources=%+v err=%v", sources, err)
	}
	assertDemoKnowledge(t, ctx, store, next.Reference, demoOld, demoNew)
	updated, err := uc.ReplaceKnowledgeSource(ctx, original.ID, sources.Sources[0].SourceID, next.Reference, demoManual, "徽章编号为 "+demoNew+"。")
	if err != nil {
		t.Fatal(err)
	}
	assertDemoKnowledge(t, ctx, store, original.Reference, demoOld, demoNew)
	assertDemoKnowledge(t, ctx, store, updated.Reference, demoNew, demoOld)
	preview, err := uc.SearchKnowledge(ctx, original.ID, demoQuery)
	if err != nil || preview.Version != updated.Reference || len(preview.Hits) == 0 || !strings.Contains(preview.Hits[0].Content, demoNew) {
		t.Fatalf("admin preview=%+v err=%v", preview, err)
	}
	status, err := uc.InspectKnowledge(ctx, original.ID)
	if err != nil || status.Chunks != 2 {
		t.Fatalf("status=%+v err=%v", status, err)
	}
}

func createDemoKnowledge(t *testing.T, ctx context.Context, uc *catalog.ResourceUsecase, code, fact string) domain.Resource {
	t.Helper()
	row, err := uc.Create(ctx, catalog.ResourceInput{
		Kind: domain.ResourceKnowledgeBase, Code: code, Name: code, Enabled: true,
		KnowledgeFilename: demoManual, KnowledgeText: "徽章编号为 " + fact + "。",
	})
	if err != nil {
		t.Fatal(err)
	}
	return row
}

func assertDemoKnowledge(t *testing.T, ctx context.Context, store *Store, version, expected, excluded string) {
	t.Helper()
	docs, err := store.Retrieve(ctx, []string{version}, demoQuery)
	if err != nil || len(docs) == 0 || !strings.Contains(docs[0].Content, expected) {
		t.Fatalf("version=%s docs=%v err=%v", version, docs, err)
	}
	if docs[0].MetaData["source_name"] != demoManual {
		t.Fatalf("missing original document provenance: %v", docs[0].MetaData)
	}
	for _, doc := range docs {
		if strings.Contains(doc.Content, excluded) || strings.Contains(doc.Content, demoDenied) {
			t.Fatalf("unauthorized revision retrieved: %s", doc.Content)
		}
	}
}
