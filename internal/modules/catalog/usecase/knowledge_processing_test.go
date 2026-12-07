package usecase

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/NSObjects/PersonaOS/internal/modules/catalog/knowledgeprocessing"
)

func TestProcessKnowledgeText(t *testing.T) {
	source := &knowledgeSource{
		version:  "kb-fixture",
		filename: "manual.md",
		text:     strings.Repeat("资料", 901),
	}
	docs, err := processKnowledgeText(context.Background(), source)
	if err != nil || len(docs) < 2 {
		t.Fatalf("docs=%v err=%v", docs, err)
	}
	seen := make(map[string]bool)
	for i, doc := range docs {
		if seen[doc.ID] || !utf8.ValidString(doc.Content) || utf8.RuneCountInString(doc.Content) > knowledgeprocessing.DefaultChunkRunes {
			t.Fatalf("invalid chunk %d: %s", i, doc.ID)
		}
		seen[doc.ID] = true
		if doc.MetaData["source_revision"] != source.version ||
			doc.MetaData["source_name"] != source.filename ||
			doc.MetaData["chunk_index"] != i || doc.MetaData["source_format"] != "md" {
			t.Fatalf("chunk metadata=%v", doc.MetaData)
		}
	}
}

func TestProcessKnowledgeTextPreservesShortDocument(t *testing.T) {
	source := &knowledgeSource{
		version:  "kb-short",
		filename: "notes.txt",
		text:     "第一段。\r\n\r\n第二段！",
	}
	docs, err := processKnowledgeText(context.Background(), source)
	if err != nil || len(docs) != 1 || docs[0].Content != "第一段。\n\n第二段！" {
		t.Fatalf("docs=%v err=%v", docs, err)
	}
}

func TestProcessKnowledgeTextCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := processKnowledgeText(ctx, &knowledgeSource{}); err == nil {
		t.Fatal("canceled processing accepted")
	}
}
