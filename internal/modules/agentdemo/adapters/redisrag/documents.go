package redisrag

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	redisretriever "github.com/cloudwego/eino-ext/components/retriever/redis"

	"github.com/cloudwego/eino/schema"
	"github.com/redis/go-redis/v9"
)

const (
	documentIDField          = "document_id"
	metadataField            = "document_metadata"
	maxDocumentIDBytes       = 255
	maxDocumentMetadataBytes = 16 << 10
	maxDocumentBatchBytes    = 4 << 20
	maxDocumentBatchCount    = 4096
)

// prepareDocuments creates independent storage documents; callers' documents
// and metadata remain untouched. Corpus membership is always adapter-owned.
func prepareDocuments(generation string, docs []*schema.Document) ([]*schema.Document, error) {
	if len(docs) == 0 || len(docs) > maxDocumentBatchCount {
		return nil, fmt.Errorf("invalid knowledge document count")
	}
	seen := make(map[string]bool, len(docs))
	prepared := make([]*schema.Document, 0, len(docs))
	total := 0
	for _, doc := range docs {
		if err := validateDocument(doc, seen); err != nil {
			return nil, err
		}
		metadata, err := encodeDocumentMetadata(doc.MetaData)
		if err != nil {
			return nil, err
		}
		total += len(doc.Content) + len(doc.ID) + len(metadata)
		if total > maxDocumentBatchBytes {
			return nil, fmt.Errorf("knowledge document batch too large")
		}
		prepared = append(prepared, &schema.Document{
			ID:      fmt.Sprintf("%s:%d", generation, len(prepared)),
			Content: doc.Content,
			MetaData: map[string]any{
				corpusField:     generation,
				documentIDField: doc.ID,
				metadataField:   metadata,
			},
		})
		seen[doc.ID] = true
	}
	return prepared, nil
}

func validateDocument(doc *schema.Document, seen map[string]bool) error {
	if doc == nil || strings.TrimSpace(doc.ID) == "" || len(doc.ID) > maxDocumentIDBytes ||
		!utf8.ValidString(doc.ID) || seen[doc.ID] {
		return fmt.Errorf("knowledge document ID must be unique and nonempty")
	}
	if strings.TrimSpace(doc.Content) == "" || len(doc.Content) > maxTextBytes || !utf8.ValidString(doc.Content) {
		return fmt.Errorf("invalid knowledge document content")
	}
	return nil
}

// Redis hashes accept scalar values, whereas Eino metadata may include nested
// objects and lists. Serialize the application metadata as JSON rather than
// writing arbitrary fields that could collide with the index schema.
func encodeDocumentMetadata(input map[string]any) (string, error) {
	metadata := make(map[string]any, len(input))
	for key, value := range input {
		switch key {
		case corpusField, contentField, vectorField, documentIDField, metadataField:
			continue
		}
		// Eino internal metadata (vectors, scores, etc.) is not source data.
		if !strings.HasPrefix(key, "_") {
			metadata[key] = value
		}
	}
	data, err := json.Marshal(metadata)
	if err != nil {
		return "", fmt.Errorf("encode knowledge metadata: %w", err)
	}
	if len(data) > maxDocumentMetadataBytes {
		return "", fmt.Errorf("knowledge metadata too large")
	}
	return string(data), nil
}

// decodeDocument preserves metadata and tolerates legacy hashes created before
// structured ingestion was introduced. The Redis ID remains the result ID.
func decodeDocument(_ context.Context, raw redis.Document) (*schema.Document, error) {
	content, ok := raw.Fields[contentField]
	if !ok {
		return nil, fmt.Errorf("knowledge result missing content")
	}
	corpus, ok := raw.Fields[corpusField]
	if !ok || !generationPattern.MatchString(corpus) {
		return nil, fmt.Errorf("knowledge result missing valid corpus")
	}
	metadata := make(map[string]any)
	if data := raw.Fields[metadataField]; data != "" {
		if err := json.Unmarshal([]byte(data), &metadata); err != nil {
			return nil, fmt.Errorf("decode knowledge metadata: %w", err)
		}
		if metadata == nil {
			metadata = make(map[string]any)
		}
	}
	metadata[corpusField] = corpus
	if id := raw.Fields[documentIDField]; id != "" {
		metadata[documentIDField] = id
	}
	return &schema.Document{ID: raw.ID, Content: content, MetaData: metadata}, nil
}

func decodeScoredDocument(ctx context.Context, raw redis.Document) (*schema.Document, error) {
	doc, err := decodeDocument(ctx, raw)
	if err != nil {
		return nil, err
	}
	distance, err := strconv.ParseFloat(raw.Fields[redisretriever.SortByDistanceAttributeName], 64)
	if err != nil {
		return nil, fmt.Errorf("decode vector distance: %w", err)
	}
	return doc.WithScore(distance), nil
}
