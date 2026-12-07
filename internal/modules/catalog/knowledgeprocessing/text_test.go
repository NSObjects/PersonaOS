package knowledgeprocessing

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestConfigValidation(t *testing.T) {
	for _, config := range []Config{
		{},
		{ChunkRunes: 63},
		{ChunkRunes: 4097},
		{ChunkRunes: 64, OverlapRunes: -1},
		{ChunkRunes: 64, OverlapRunes: 64},
	} {
		if err := config.Validate(); err == nil {
			t.Fatalf("invalid config accepted: %+v", config)
		}
	}
	if err := DefaultConfig().Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestCustomChunkConfig(t *testing.T) {
	config := Config{ChunkRunes: 64, OverlapRunes: 8}
	docs, err := ProcessText(context.Background(), "rev-1", "guide.txt", strings.Repeat("资料", 100), config)
	if err != nil || len(docs) < 2 {
		t.Fatalf("docs=%v err=%v", docs, err)
	}
	for _, doc := range docs {
		if utf8.RuneCountInString(doc.Content) > config.ChunkRunes ||
			doc.MetaData["chunk_runes"] != config.ChunkRunes ||
			doc.MetaData["overlap_runes"] != config.OverlapRunes {
			t.Fatalf("invalid configured chunk: %+v", doc)
		}
	}
}

func TestProcessTextRejectsInvalidInput(t *testing.T) {
	for _, input := range []string{"", "  ", string([]byte{0xff}), strings.Repeat("a", MaxInputBytes+1)} {
		if _, err := ProcessText(context.Background(), "rev-2", "notes.txt", input, DefaultConfig()); err == nil {
			t.Fatal("invalid text accepted")
		}
	}
}
