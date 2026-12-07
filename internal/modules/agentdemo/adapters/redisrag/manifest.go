package redisrag

import (
	"context"
	"fmt"
	"strings"
)

// The resource limit bounds the number of authorized knowledge bases, not the
// number of documents in each base. Bound the expanded Redis filter separately.
const maxManifestGenerations = 4096

// decodeManifest accepts the legacy single generation as well as a composite
// manifest. Only validated generation IDs can enter a Redis Search filter.
func decodeManifest(value string) ([]string, error) {
	if strings.HasPrefix(value, "{") {
		manifest, err := decodeSourceManifest(value)
		if err != nil {
			return nil, err
		}
		generations := make([]string, 0, len(manifest.Sources))
		for _, source := range manifest.Sources {
			generations = append(generations, source.Generation)
		}
		return generations, nil
	}
	if len(value) > maxManifestGenerations*33 {
		return nil, fmt.Errorf("knowledge manifest too large")
	}
	parts := strings.Split(value, ",")
	if len(parts) > maxManifestGenerations {
		return nil, fmt.Errorf("too many knowledge generations")
	}
	seen := make(map[string]bool, len(parts))
	generations := make([]string, 0, len(parts))
	for _, part := range parts {
		if !generationPattern.MatchString(part) {
			return nil, fmt.Errorf("invalid knowledge manifest")
		}
		if !seen[part] {
			generations = append(generations, part)
			seen[part] = true
		}
	}
	return generations, nil
}

func (s *Store) resolveGenerations(ctx context.Context, versions []string) ([]string, error) {
	if len(versions) == 0 || len(versions) > maxManifestGenerations {
		return nil, fmt.Errorf("invalid number of knowledge versions")
	}
	keys := make([]string, 0, len(versions))
	for _, version := range versions {
		if !versionPattern.MatchString(version) {
			return nil, fmt.Errorf("invalid knowledge version")
		}
		keys = append(keys, manifestPrefix+version)
	}
	values, err := s.client.MGet(ctx, keys...).Result()
	if err != nil {
		return nil, fmt.Errorf("resolve knowledge versions: %w", err)
	}
	seen := make(map[string]bool)
	var generations []string
	for _, value := range values {
		raw, ok := value.(string)
		if !ok {
			return nil, fmt.Errorf("knowledge version not indexed")
		}
		parts, err := decodeManifest(raw)
		if err != nil {
			return nil, err
		}
		for _, part := range parts {
			if seen[part] {
				continue
			}
			if len(generations) == maxManifestGenerations {
				return nil, fmt.Errorf("too many knowledge generations")
			}
			seen[part] = true
			generations = append(generations, part)
		}
	}
	return generations, nil
}

// ComposeVersion publishes a new immutable corpus from existing indexed
// versions. It does not re-embed sources or mutate the old manifests.
// Callers must enforce catalog ownership and persist version membership.
func (s *Store) ComposeVersion(ctx context.Context, version string, sources []string) error {
	if !versionPattern.MatchString(version) {
		return fmt.Errorf("invalid knowledge version")
	}
	for _, source := range sources {
		if source == version {
			return fmt.Errorf("knowledge version cannot reference itself")
		}
	}
	generations, err := s.resolveGenerations(ctx, sources)
	if err != nil {
		return err
	}
	published, err := s.client.SetNX(ctx, manifestPrefix+version, strings.Join(generations, ","), 0).Result()
	if err != nil {
		return fmt.Errorf("publish knowledge version: %w", err)
	}
	if !published {
		return fmt.Errorf("knowledge version already exists; use a new version")
	}
	return nil
}
