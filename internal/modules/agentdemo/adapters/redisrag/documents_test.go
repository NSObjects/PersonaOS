package redisrag

import (
	"context"
	"strings"
	"testing"

	"github.com/cloudwego/eino/schema"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

const (
	testEpisodeID       = "episode-1"
	testUntrusted       = "untrusted"
	testDocumentID      = "one"
	testDocumentContent = "正文"
)

func TestPrepareDocuments(t *testing.T) {
	input := &schema.Document{
		ID:      testEpisodeID,
		Content: "人物关系",
		MetaData: map[string]any{
			corpusField:  testUntrusted,
			contentField: testUntrusted,
			"entities":   []string{"甲", "乙"},
		},
	}
	generation := strings.Repeat("a", 32)
	docs, err := prepareDocuments(generation, []*schema.Document{input})
	if err != nil || len(docs) != 1 {
		t.Fatalf("prepared=%v err=%v", docs, err)
	}
	got := docs[0]
	if got.ID != generation+":0" || got.MetaData[corpusField] != generation ||
		got.MetaData[documentIDField] != input.ID || got.Content != input.Content {
		t.Fatalf("unexpected prepared document: %+v", got)
	}
	if got.MetaData[metadataField] != `{"entities":["甲","乙"]}` {
		t.Fatalf("unexpected metadata: %v", got.MetaData)
	}
	if input.ID != testEpisodeID || input.MetaData[corpusField] != testUntrusted {
		t.Fatal("input modified")
	}
}

func TestPrepareDocumentsRejectsInvalid(t *testing.T) {
	valid := &schema.Document{ID: testDocumentID, Content: testDocumentContent}
	for _, docs := range [][]*schema.Document{
		nil,
		{nil},
		{{ID: "", Content: testDocumentContent}},
		{{ID: testDocumentID, Content: ""}},
		{valid, valid},
		{{ID: testDocumentID, Content: testDocumentContent, MetaData: map[string]any{"bad": make(chan int)}}},
		{{ID: testDocumentID, Content: testDocumentContent, MetaData: map[string]any{"large": strings.Repeat("x", maxDocumentMetadataBytes)}}},
	} {
		if _, err := prepareDocuments(strings.Repeat("a", 32), docs); err == nil {
			t.Fatal("invalid document accepted")
		}
	}
}

func TestDecodeLegacyDocument(t *testing.T) {
	generation := strings.Repeat("a", 32)
	doc, err := decodeDocument(context.Background(), redis.Document{
		ID: "legacy",
		Fields: map[string]string{
			contentField: "旧资料",
			corpusField:  generation,
		},
	})
	if err != nil || doc.Content != "旧资料" || doc.MetaData[corpusField] != generation {
		t.Fatalf("legacy document=%v err=%v", doc, err)
	}
}

func TestStructuredKnowledgeDocuments(t *testing.T) {
	ctx, store := compositeTestStore(t)
	version := uuid.NewString()
	input := &schema.Document{
		ID:      "episode-1:scene-1",
		Content: "徽章是朋友赠送的。",
		MetaData: map[string]any{
			"source_id": testEpisodeID,
			"type":      "relationship",
			"entities":  []string{"甲", "乙"},
		},
	}
	if err := store.IngestDocuments(ctx, version, []*schema.Document{input}); err != nil {
		t.Fatal(err)
	}
	docs, err := store.Retrieve(ctx, []string{version}, "徽章")
	if err != nil || len(docs) != 1 {
		t.Fatalf("docs=%v err=%v", docs, err)
	}
	got := docs[0]
	if got.Content != input.Content || got.MetaData[documentIDField] != input.ID ||
		got.MetaData["source_id"] != testEpisodeID || got.MetaData["type"] != "relationship" {
		t.Fatalf("metadata missing: %+v", got)
	}
	entities, ok := got.MetaData["entities"].([]any)
	if !ok || len(entities) != 2 || entities[0] != "甲" || entities[1] != "乙" {
		t.Fatalf("entities missing: %v", got.MetaData)
	}
}

func TestRetrieveLegacyKnowledgeHash(t *testing.T) {
	ctx, store := compositeTestStore(t)
	version := uuid.NewString()
	generation := strings.ReplaceAll(uuid.NewString(), "-", "")
	legacy, err := splitText(generation, "徽章旧资料")
	if err != nil {
		t.Fatal(err)
	}
	// Write the pre-upgrade format directly through the Eino indexer.
	if _, err := store.indexer.Store(ctx, legacy); err != nil {
		t.Fatal(err)
	}
	if err := store.client.Set(ctx, manifestPrefix+version, generation, 0).Err(); err != nil {
		t.Fatal(err)
	}
	docs, err := store.Retrieve(ctx, []string{version}, "徽章")
	if err != nil || len(docs) != 1 {
		t.Fatalf("legacy docs=%v err=%v", docs, err)
	}
	if docs[0].Content != legacy[0].Content || docs[0].MetaData[corpusField] != generation {
		t.Fatalf("legacy result=%+v", docs[0])
	}
	if _, exists := docs[0].MetaData[documentIDField]; exists {
		t.Fatal("legacy document ID metadata was invented")
	}
}
