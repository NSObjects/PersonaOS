package knowledgeprocessing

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

// Default processing limits and strategy version.
const (
	DefaultChunkRunes   = 600
	DefaultOverlapRunes = 80
	MaxInputBytes       = 1 << 20
	processingID        = "recursive-v1"
)

// Config controls the recursive transformer independently of source format.
// OverlapRunes is an upper bound, not a guarantee across section boundaries.
type Config struct {
	ChunkRunes   int `json:"chunk_runes"`
	OverlapRunes int `json:"overlap_runes"`
}

// DefaultConfig returns the default recursive splitting parameters.
func DefaultConfig() Config {
	return Config{ChunkRunes: DefaultChunkRunes, OverlapRunes: DefaultOverlapRunes}
}

// Validate checks supported chunk and overlap bounds.
func (c Config) Validate() error {
	if c.ChunkRunes < 64 || c.ChunkRunes > 4096 ||
		c.OverlapRunes < 0 || c.OverlapRunes >= c.ChunkRunes {
		return fmt.Errorf("knowledge chunk size must be 64–4096 runes and overlap must be smaller than chunk size")
	}
	return nil
}

// ProcessText parses in-memory UTF-8 input and splits it using native Eino
// components. It never accesses a path/URL or calls an embedding model.
func ProcessText(ctx context.Context, revision, filename, text string, config Config) ([]*schema.Document, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := config.Validate(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(revision) == "" || len(revision) > 64 ||
		len(text) > MaxInputBytes || !utf8.ValidString(text) || strings.TrimSpace(text) == "" {
		return nil, fmt.Errorf("invalid knowledge source revision or text")
	}
	docs, err := parseText(ctx, revision, filename, text, config)
	if err != nil {
		return nil, err
	}
	return splitDocuments(ctx, docs, config)
}

func parseText(ctx context.Context, revision, filename, text string, config Config) ([]*schema.Document, error) {
	ext := filepath.Ext(filename)
	uri := strings.TrimSuffix(filename, ext) + strings.ToLower(ext)
	p, err := parser.NewExtParser(ctx, &parser.ExtParserConfig{
		Parsers: map[string]parser.Parser{
			formatCSV: tableParser{delimiter: ','},
			formatTSV: tableParser{delimiter: '\t'},
		},
	})
	if err != nil {
		return nil, err
	}
	docs, err := p.Parse(ctx, strings.NewReader(strings.ReplaceAll(text, "\r\n", "\n")),
		parser.WithURI(uri),
		parser.WithExtraMeta(map[string]any{
			"source_revision": revision,
			"source_name":     filename,
			"source_format":   strings.TrimPrefix(strings.ToLower(filepath.Ext(filename)), "."),
			"processing":      processingID,
			"chunk_runes":     config.ChunkRunes,
			"overlap_runes":   config.OverlapRunes,
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("parse knowledge text: %w", err)
	}
	for i, doc := range docs {
		doc.ID = fmt.Sprintf("%s:%d", revision, i)
	}
	return docs, nil
}

func splitDocuments(ctx context.Context, docs []*schema.Document, config Config) ([]*schema.Document, error) {
	transformer, err := recursive.NewSplitter(ctx, &recursive.Config{
		ChunkSize:   config.ChunkRunes,
		OverlapSize: config.OverlapRunes,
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
