package redisrag

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
)

const (
	sourceManifestFormat   = 1
	maxSourceManifestBytes = 2 << 20
)

var contentHashPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)

type sourceManifestEntry struct {
	domain.KnowledgeSourceRevision
	Generation string `json:"generation"`
}

type sourceManifest struct {
	Format  int                   `json:"format"`
	Sources []sourceManifestEntry `json:"sources"`
}

// ComposeSourceVersion atomically publishes the source membership and corpus
// filter in the same immutable manifest. Revisions must already be indexed as
// individual sources. Callers must authorize all source references against
// the catalog; this method is not an authorization boundary.
func (s *Store) ComposeSourceVersion(ctx context.Context, version string, sources []domain.KnowledgeSourceRevision) error {
	if !versionPattern.MatchString(version) {
		return fmt.Errorf("invalid knowledge version")
	}
	keys, err := sourceRevisionKeys(version, sources)
	if err != nil {
		return err
	}
	values, err := s.client.MGet(ctx, keys...).Result()
	if err != nil {
		return fmt.Errorf("resolve source revisions: %w", err)
	}
	manifest, err := buildSourceManifest(sources, values)
	if err != nil {
		return err
	}
	payload, err := json.Marshal(manifest)
	if err != nil {
		return err
	}
	if len(payload) > maxSourceManifestBytes {
		return fmt.Errorf("source manifest too large")
	}
	published, err := s.client.SetNX(ctx, manifestPrefix+version, string(payload), 0).Result()
	if err != nil {
		return fmt.Errorf("publish source manifest: %w", err)
	}
	if !published {
		return fmt.Errorf("knowledge version already exists; use a new version")
	}
	return nil
}

func sourceRevisionKeys(version string, sources []domain.KnowledgeSourceRevision) ([]string, error) {
	if len(sources) == 0 || len(sources) > maxManifestGenerations {
		return nil, fmt.Errorf("invalid knowledge source count")
	}
	ids := make(map[string]bool, len(sources))
	revisions := make(map[string]bool, len(sources))
	keys := make([]string, 0, len(sources))
	for _, source := range sources {
		if !validSourceRevision(source) || source.Revision == version ||
			ids[source.SourceID] || revisions[source.Revision] {
			return nil, fmt.Errorf("invalid or duplicate knowledge source revision")
		}
		ids[source.SourceID] = true
		revisions[source.Revision] = true
		keys = append(keys, manifestPrefix+source.Revision)
	}
	return keys, nil
}

func validSourceRevision(source domain.KnowledgeSourceRevision) bool {
	return versionPattern.MatchString(source.SourceID) &&
		versionPattern.MatchString(source.Revision) &&
		strings.TrimSpace(source.Name) != "" &&
		len(source.Name) <= 255 &&
		utf8.ValidString(source.Name) &&
		contentHashPattern.MatchString(source.ContentSHA256)
}

func buildSourceManifest(sources []domain.KnowledgeSourceRevision, values []any) (sourceManifest, error) {
	if len(sources) != len(values) {
		return sourceManifest{}, fmt.Errorf("invalid source revision response")
	}
	manifest := sourceManifest{Format: sourceManifestFormat, Sources: make([]sourceManifestEntry, 0, len(sources))}
	seen := make(map[string]bool, len(sources))
	for i, value := range values {
		generation, ok := value.(string)
		// A composite manifest is not an individual source revision.
		if !ok || !generationPattern.MatchString(generation) || seen[generation] {
			return sourceManifest{}, fmt.Errorf("source revision is missing or not an individual index")
		}
		seen[generation] = true
		manifest.Sources = append(manifest.Sources, sourceManifestEntry{
			KnowledgeSourceRevision: sources[i],
			Generation:              generation,
		})
	}
	return manifest, nil
}

func decodeSourceManifest(value string) (sourceManifest, error) {
	if len(value) > maxSourceManifestBytes {
		return sourceManifest{}, fmt.Errorf("source manifest too large")
	}
	var manifest sourceManifest
	if err := json.Unmarshal([]byte(value), &manifest); err != nil {
		return sourceManifest{}, fmt.Errorf("decode source manifest: %w", err)
	}
	if manifest.Format != sourceManifestFormat {
		return sourceManifest{}, fmt.Errorf("unsupported source manifest format")
	}
	sources := make([]domain.KnowledgeSourceRevision, 0, len(manifest.Sources))
	values := make([]any, 0, len(manifest.Sources))
	for _, entry := range manifest.Sources {
		sources = append(sources, entry.KnowledgeSourceRevision)
		values = append(values, entry.Generation)
	}
	if _, err := sourceRevisionKeys("", sources); err != nil {
		return sourceManifest{}, err
	}
	return buildSourceManifest(sources, values)
}

// VersionSources returns the immutable source membership. Legacy manifests
// remain retrievable but have no recorded source membership; for those this
// method returns nil, nil. A missing manifest returns an error.
func (s *Store) VersionSources(ctx context.Context, version string) ([]domain.KnowledgeSourceRevision, error) {
	if !versionPattern.MatchString(version) {
		return nil, fmt.Errorf("invalid knowledge version")
	}
	value, err := s.client.Get(ctx, manifestPrefix+version).Result()
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(value, "{") {
		_, err := decodeManifest(value)
		return nil, err
	}
	manifest, err := decodeSourceManifest(value)
	if err != nil {
		return nil, err
	}
	sources := make([]domain.KnowledgeSourceRevision, 0, len(manifest.Sources))
	for _, source := range manifest.Sources {
		sources = append(sources, source.KnowledgeSourceRevision)
	}
	return sources, nil
}
