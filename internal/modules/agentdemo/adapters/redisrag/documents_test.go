package redisrag

import (
	"context"
	"strings"
	"testing"

	"github.com/cloudwego/eino/schema"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

func TestPrepareDocuments(t *testing.T) {
	input := &schema.Document{
		ID:      "episode-1",
		Content: "人物关系",
		MetaData: map[string]any{
			corpusField:  "untrusted",
			contentField: "untrusted",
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
	if input.ID != "episode-1" || input.MetaData[corpusField] != "untrusted" {
		t.Fatal("input modified")
	}
}

func TestPrepareDocumentsRejectsInvalid(t *testing.T) {
	valid := &schema.Document{ID: "one", Content: "正文"}
	for _, docs := range [][]*schema.Document{
		nil,
		{nil},
		{{ID: "", Content: "正文"}},
		{{ID: "one", Content: ""}},
		{valid, valid},
		{{ID: "one", Content: "正文", MetaData: map[string]any{"bad": make(chan int)}}},
		{{ID: "one", Content: "正文", MetaData: map[string]any{"large": strings.Repeat("x", maxDocumentMetadataBytes)}}},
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
			"source_id": "episode-1",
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
		got.MetaData["source_id"] != "episode-1" || got.MetaData["type"] != "relationship" {
		t.Fatalf("metadata missing: %+v", got)
	}
	entities, ok := got.MetaData["entities"].([]any)
	if !ok || len(entities) != 2 || entities[0] != "甲" || entities[1] != "乙" {
		t.Fatalf("entities missing: %v", got.MetaData)
	}
}
