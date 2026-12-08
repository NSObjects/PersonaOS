package knowledgeprocessing

import (
	"bytes"
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"

	einopdf "github.com/cloudwego/eino-ext/components/document/parser/pdf"
	"github.com/cloudwego/eino/components/document/parser"
	"github.com/cloudwego/eino/schema"
	"github.com/ledongthuc/pdf"
)

const (
	formatPDF = ".pdf"
	// MaxPDFBytes bounds binary PDF input before parsing.
	MaxPDFBytes = 4 << 20
	maxPDFPages = 128
	maxPDFText  = 2 << 20
)

// IsPDF reports whether a filename selects the PDF parser.
func IsPDF(filename string) bool {
	return strings.EqualFold(filepath.Ext(filename), formatPDF)
}

// ProcessPDF uses Eino's native page parser and the shared recursive splitter.
// Blank pages are skipped without losing the original page numbering.
func ProcessPDF(ctx context.Context, revision, filename string, data []byte, config Config) ([]*schema.Document, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := config.Validate(); err != nil {
		return nil, err
	}
	if !IsPDF(filename) || strings.TrimSpace(revision) == "" || len(revision) > 64 ||
		len(data) > MaxPDFBytes || !bytes.HasPrefix(data, []byte("%PDF-")) {
		return nil, fmt.Errorf("invalid PDF source")
	}
	docs, err := parsePDFPages(ctx, revision, filename, data, config)
	if err != nil {
		return nil, err
	}
	return splitDocuments(ctx, docs, config)
}

func parsePDFPages(ctx context.Context, revision, filename string, data []byte, config Config) (docs []*schema.Document, err error) {
	defer func() {
		if recover() != nil {
			docs = nil
			err = fmt.Errorf("PDF parser failed")
		}
	}()
	// Inspect the page tree before the native parser extracts all page text.
	reader := bytes.NewReader(data)
	parsed, err := pdf.NewReader(reader, int64(reader.Len()))
	if err != nil {
		return nil, fmt.Errorf("open PDF: %w", err)
	}
	if count := parsed.NumPage(); count <= 0 || count > maxPDFPages {
		return nil, fmt.Errorf("invalid PDF page count")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	p, err := einopdf.NewPDFParser(ctx, &einopdf.Config{ToPages: true})
	if err != nil {
		return nil, err
	}
	pages, err := p.Parse(ctx, bytes.NewReader(data), parser.WithURI(filename))
	if err != nil {
		return nil, fmt.Errorf("parse PDF: %w", err)
	}
	return preparePDFPages(ctx, revision, filename, pages, config)
}

func preparePDFPages(ctx context.Context, revision, filename string, pages []*schema.Document, config Config) ([]*schema.Document, error) {
	if len(pages) > maxPDFPages {
		return nil, fmt.Errorf("PDF page limit exceeded")
	}
	var docs []*schema.Document
	total := 0
	for i, page := range pages {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if page == nil || strings.TrimSpace(page.Content) == "" {
			continue
		}
		total += len(page.Content)
		if total > maxPDFText || !utf8.ValidString(page.Content) {
			return nil, fmt.Errorf("invalid or oversized PDF text")
		}
		meta := map[string]any{
			"source_revision": revision, "source_name": filename, "source_format": "pdf",
			"processing": processingID, "chunk_runes": config.ChunkRunes,
			"overlap_runes": config.OverlapRunes, "page_number": i + 1,
		}
		for key, value := range page.MetaData {
			if _, exists := meta[key]; !exists {
				meta[key] = value
			}
		}
		docs = append(docs, &schema.Document{ID: fmt.Sprintf("%s:%d", revision, i), Content: page.Content, MetaData: meta})
	}
	if len(docs) == 0 {
		return nil, fmt.Errorf("PDF contains no extractable text")
	}
	return docs, nil
}
