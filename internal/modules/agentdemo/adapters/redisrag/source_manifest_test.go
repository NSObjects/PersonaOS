package redisrag

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
)

func sourceFixture(name string) domain.KnowledgeSourceRevision {
	return domain.KnowledgeSourceRevision{
		SourceID:      uuid.NewString(),
		Revision:      uuid.NewString(),
		Name:          name,
		ContentSHA256: strings.Repeat("a", 64),
	}
}

func TestSourceRevisionKeys(t *testing.T) {
	const version = "new-version"
	first, second := sourceFixture("manual.md"), sourceFixture("notes.txt")
	keys, err := sourceRevisionKeys(version, []domain.KnowledgeSourceRevision{first, second})
	if err != nil || len(keys) != 2 || keys[0] != manifestPrefix+first.Revision {
		t.Fatalf("keys=%v err=%v", keys, err)
	}
	for _, sources := range [][]domain.KnowledgeSourceRevision{
		nil,
		{first, first},
		{{SourceID: first.SourceID, Revision: first.Revision, Name: first.Name}},
		{{SourceID: first.SourceID, Revision: version, Name: first.Name, ContentSHA256: first.ContentSHA256}},
	} {
		if _, err := sourceRevisionKeys(version, sources); err == nil {
			t.Fatal("invalid source membership accepted")
		}
	}
}

func TestRejectMalformedSourceManifest(t *testing.T) {
	for _, value := range []string{
		`{"format":1,"sources":[]}`,
		`{"format":2,"sources":[]}`,
		`{"format":1,"sources":[{"source_id":"a","revision":"b","name":"notes","content_sha256":"bad","generation":"*"}]}`,
	} {
		if _, err := decodeManifest(value); err == nil {
			t.Fatal("invalid source manifest accepted")
		}
	}
}

func TestSourceManifestLifecycle(t *testing.T) {
	ctx, store := compositeTestStore(t)
	first, second := sourceFixture("manual.md"), sourceFixture("notes.txt")
	for _, source := range []domain.KnowledgeSourceRevision{first, second} {
		if err := store.IngestText(ctx, source.Revision, "徽章 "+source.Name); err != nil {
			t.Fatal(err)
		}
	}
	combined, reduced := uuid.NewString(), uuid.NewString()
	if err := store.ComposeSourceVersion(ctx, combined, []domain.KnowledgeSourceRevision{first, second}); err != nil {
		t.Fatal(err)
	}
	if err := store.ComposeSourceVersion(ctx, reduced, []domain.KnowledgeSourceRevision{second}); err != nil {
		t.Fatal(err)
	}
	for _, item := range []struct {
		version string
		count   int64
	}{
		{combined, 2},
		{reduced, 1},
	} {
		sources, err := store.VersionSources(ctx, item.version)
		if err != nil || int64(len(sources)) != item.count {
			t.Fatalf("sources=%v err=%v", sources, err)
		}
		count, err := store.VersionChunkCount(ctx, item.version)
		if err != nil || count != item.count {
			t.Fatalf("count=%d err=%v", count, err)
		}
	}
	hits, err := store.PreviewVersion(ctx, reduced, "徽章")
	if err != nil || len(hits) != 1 || !strings.Contains(hits[0].Content, second.Name) {
		t.Fatalf("hits=%v err=%v", hits, err)
	}
}

func TestSourceManifestRejectsInvalidPublication(t *testing.T) {
	ctx, store := compositeTestStore(t)
	source := sourceFixture("reference.txt")
	if err := store.IngestText(ctx, source.Revision, "参考资料"); err != nil {
		t.Fatal(err)
	}
	version := uuid.NewString()
	if err := store.ComposeSourceVersion(ctx, version, []domain.KnowledgeSourceRevision{source}); err != nil {
		t.Fatal(err)
	}
	if err := store.ComposeSourceVersion(ctx, version, []domain.KnowledgeSourceRevision{source}); err == nil {
		t.Fatal("immutable source manifest overwritten")
	}
	source.Revision = version
	target := uuid.NewString()
	if err := store.ComposeSourceVersion(ctx, target, []domain.KnowledgeSourceRevision{source}); err == nil {
		t.Fatal("composite version accepted as a source revision")
	}
	source.Revision = uuid.NewString()
	if err := store.ComposeSourceVersion(ctx, target, []domain.KnowledgeSourceRevision{source}); err == nil {
		t.Fatal("missing source accepted")
	}
	if count, err := store.VersionChunkCount(ctx, target); err != nil || count != 0 {
		t.Fatalf("failed version count=%d err=%v", count, err)
	}
}
