package knowledgeprocessing

import (
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/cloudwego/eino/components/document/parser"
	"github.com/cloudwego/eino/schema"
)

const (
	formatCSV       = ".csv"
	formatTSV       = ".tsv"
	maxTableRecords = 2048
	maxTableColumns = 256
	maxTableText    = 2 << 20
)

// SupportsTextFormat reports formats accepted by managed UTF-8 imports.
func SupportsTextFormat(filename string) bool {
	switch strings.ToLower(filepath.Ext(filename)) {
	case ".txt", ".md", ".markdown", formatCSV, formatTSV:
		return true
	default:
		return false
	}
}

// FormatKey identifies the parser semantics used in duplicate detection.
// Plain text and Markdown share the same parser; CSV and TSV do not.
func FormatKey(filename string) string {
	switch ext := strings.ToLower(filepath.Ext(filename)); ext {
	case formatCSV, formatTSV, formatPDF:
		return ext
	default:
		return "text"
	}
}

// tableParser implements Eino Parser for delimited UTF-8 text. Each record
// has its own document, so the splitter cannot merge unrelated rows.
type tableParser struct {
	delimiter rune
}

func (p tableParser) Parse(ctx context.Context, input io.Reader, opts ...parser.Option) ([]*schema.Document, error) {
	reader := csv.NewReader(input)
	reader.Comma = p.delimiter
	headers, err := readTableHeaders(reader)
	if err != nil {
		return nil, err
	}
	meta := parser.GetCommonOptions(&parser.Options{}, opts...)
	return readTableRows(ctx, reader, headers, meta)
}

func readTableHeaders(reader *csv.Reader) ([]string, error) {
	headers, err := reader.Read()
	if err != nil {
		return nil, fmt.Errorf("read table header: %w", err)
	}
	if len(headers) > maxTableColumns {
		return nil, fmt.Errorf("too many table columns")
	}
	headers[0] = strings.TrimPrefix(headers[0], "\ufeff")
	seen := make(map[string]bool, len(headers))
	for i, header := range headers {
		header = strings.TrimSpace(header)
		if header == "" || seen[header] {
			return nil, fmt.Errorf("table headers must be nonempty and unique")
		}
		headers[i] = header
		seen[header] = true
	}
	return headers, nil
}

func readTableRows(ctx context.Context, reader *csv.Reader, headers []string, meta *parser.Options) ([]*schema.Document, error) {
	var docs []*schema.Document
	total := 0
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		row, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read table record %d: %w", len(docs)+2, err)
		}
		if len(docs) >= maxTableRecords {
			return nil, fmt.Errorf("too many table records")
		}
		content := formatTableRow(headers, row)
		total += len(content)
		if total > maxTableText {
			return nil, fmt.Errorf("expanded table text too large")
		}
		metadata := map[string]any{
			parser.MetaKeySource: meta.URI,
			"record_number":      len(docs) + 2,
		}
		for key, value := range meta.ExtraMeta {
			metadata[key] = value
		}
		docs = append(docs, &schema.Document{Content: content, MetaData: metadata})
	}
	if len(docs) == 0 {
		return nil, fmt.Errorf("table contains no data records")
	}
	return docs, nil
}

func formatTableRow(headers, row []string) string {
	var content strings.Builder
	for i, header := range headers {
		if i > 0 {
			content.WriteByte('\n')
		}
		content.WriteString(header)
		content.WriteString(": ")
		content.WriteString(row[i])
	}
	return content.String()
}
