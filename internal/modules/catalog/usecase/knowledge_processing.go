package usecase

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/cloudwego/eino-ext/components/document/transformer/splitter/recursive"
	"github.com/cloudwego/eino/components/document/parser"
	"github.com/cloudwego/eino/schema"
)

const (
	knowledgeChunkRunes   = 600
	knowledgeOverlapRunes = 80
	knowledgeProcessingID = "recursive-v1"
)

// KnowledgeDocumentIndexer consumes native Eino documents. Existing adapters
// that only implement KnowledgeIndexer retain the legacy text ingestion path.
type KnowledgeDocumentIndexer interface {
	IngestDocuments(context.Context, string, []*schema.Document) error
}

func (u *ResourceUsecase) ingestKnowledgeDocuments(ctx context.Context, source *knowledgeSource) error {
	indexer, ok := u.indexer.(KnowledgeDocumentIndexer)
	if !ok {
		return u.indexer.IngestText(ctx, source.version, source.text)
	}
	docs, err := processKnowledgeText(ctx, source)
	if err != nil {
		return err
	}
	return indexer.IngestDocuments(ctx, source.version, docs)
}

// processKnowledgeText uses Eino's parser and recursive transformer, leaving
// embedding and persistence to the indexer. The caller has already validated
// the upload; no local file or remote URL is opened.
func processKnowledgeText(ctx context.Context, source *knowledgeSource) ([]*schema.Document, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	text := strings.ReplaceAll(source.text, "\r\n", "\n")
	docs, err := (parser.TextParser{}).Parse(ctx, strings.NewReader(text),
		parser.WithURI(source.filename),
		parser.WithExtraMeta(map[string]any{
			"source_revision": source.version,
			"source_name":     source.filename,
			"source_format":   strings.TrimPrefix(strings.ToLower(filepath.Ext(source.filename)), "."),
			"processing":      knowledgeProcessingID,
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("parse knowledge text: %w", err)
	}
	for i, doc := range docs {
		doc.ID = fmt.Sprintf("%s:%d", source.version, i)
	}
	transformer, err := recursive.NewSplitter(ctx, &recursive.Config{
		ChunkSize:   knowledgeChunkRunes,
		OverlapSize: knowledgeOverlapRunes,
		Separators:  []string{"\n\n", "\n", "。", "！", "？", "；", ". ", "! ", "? ", " ", ""},
		LenFunc:     utf8.RuneCountInString,
		KeepType:    recursive.KeepTypeEnd,
		IDGenerator: func(_ context.Context, id string, index int) string {
			return fmt.Sprintf("%s:%d", id, index)
		},
	})
	if err != nil {
		return nil, fmt.Errorf("configure knowledge splitter: %w", err)
	}
	chunks, err := transformer.Transform(ctx, docs)
	if err != nil {
		return nil, fmt.Errorf("split knowledge text: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(chunks) == 0 {
		return nil, fmt.Errorf("knowledge text produced no documents")
	}
	for i, chunk := range chunks {
		chunk.MetaData["chunk_index"] = i
	}
	return chunks, nil
}
