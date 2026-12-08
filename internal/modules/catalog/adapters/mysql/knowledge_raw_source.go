package mysql

import (
	"context"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/NSObjects/PersonaOS/internal/modules/catalog/knowledgeprocessing"
	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

const maxRawKnowledgeBytes = 4 << 20

// SaveKnowledgeSourceBytes archives immutable original bytes without text
// transcoding. The legacy text column is left empty for binary revisions.
// This storage method does not authorize a file type or execute its parser.
func (s *ResourceStore) SaveKnowledgeSourceBytes(ctx context.Context, version, filename string, data []byte, profile knowledgeprocessing.Profile) error {
	if strings.TrimSpace(version) == "" || len(version) > 64 ||
		strings.TrimSpace(filename) == "" || len(filename) > 255 || !utf8.ValidString(filename) ||
		strings.ContainsAny(filename, "/\\\r\n\x00") || len(data) == 0 || len(data) > maxRawKnowledgeBytes {
		return apperr.NewBadRequest("invalid raw knowledge source")
	}
	if err := profile.Validate(); err != nil {
		return err
	}
	encoded, err := json.Marshal(profile)
	if err != nil {
		return err
	}
	config := string(encoded)
	return s.saveKnowledgeSource(ctx, knowledgeSourceModel{
		Version: version, Filename: filename, RawContent: data, ProcessingConfig: &config,
	})
}

// LoadKnowledgeSourceBytes reads original bytes for both binary and legacy
// text revisions. A nil profile indicates an older archive without settings.
func (s *ResourceStore) LoadKnowledgeSourceBytes(ctx context.Context, version string) (string, []byte, *knowledgeprocessing.Profile, error) {
	row, err := s.loadKnowledgeSource(ctx, version)
	if err != nil {
		return "", nil, nil, err
	}
	profile, err := decodeKnowledgeProfile(row.ProcessingConfig)
	if err != nil {
		return "", nil, nil, err
	}
	data := row.RawContent
	if data == nil {
		data = []byte(row.Content)
	}
	return row.Filename, data, profile, nil
}
