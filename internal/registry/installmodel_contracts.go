package registry

import (
	"encoding/json"
	"fmt"

	"github.com/darkquasar/patronus/internal/manifest"
)

// InstallModelIndexSchemaVersion is the discovery index schema that carries
// packages instead of recipes (plan "Discovery index and release
// compatibility"). Released readers refuse it with an upgrade instruction;
// the install-model reader accepts it alone.
const InstallModelIndexSchemaVersion = 3

// PackageEntry wraps a package manifest with its catalogue source.
type PackageEntry struct {
	Manifest *manifest.Package `json:"manifest"`
	Source   Source            `json:"source"`
}

// IndexPackage carries only the manifest: a package's content is obtained
// through its declared origins, and patronus-origin pins live in the manifest.
type IndexPackage struct {
	Manifest *manifest.Package `json:"manifest"`
}

// IndexV3 is the schema-3 discovery index: artifacts, packages, profiles and
// plugins. There is no recipes section.
type IndexV3 struct {
	SchemaVersion int             `json:"schemaVersion"`
	Generated     string          `json:"generated"`
	Artifacts     []IndexArtifact `json:"artifacts"`
	Packages      []IndexPackage  `json:"packages"`
	Profiles      []IndexProfile  `json:"profiles"`
	Plugins       []IndexPlugin   `json:"plugins"`
}

// LegacyIndexError reports a schema-1/2 index: a stale remote cache that
// `patronus update` refreshes. It is never an installed-state migration
// instruction, and a local or git catalogue at this schema needs maintainer
// conversion instead.
type LegacyIndexError struct {
	Schema int
}

func (e *LegacyIndexError) Error() string {
	return fmt.Sprintf("registry: index schema v%d predates the install model; run `patronus update` to refresh the catalogue cache (a local or git catalogue at this schema needs its maintainer to convert it)", e.Schema)
}

// DecodeIndexV3 parses a schema-3 index. The schema is checked before any
// family decoding, a legacy recipes section is refused as mixed vocabulary,
// every package manifest is validated and names are unique across families.
func DecodeIndexV3(data []byte) (*IndexV3, error) {
	var probe struct {
		SchemaVersion int             `json:"schemaVersion"`
		Recipes       json.RawMessage `json:"recipes"`
	}
	if err := json.Unmarshal(data, &probe); err != nil {
		return nil, fmt.Errorf("registry: parse index: %w", err)
	}
	switch {
	case probe.SchemaVersion < InstallModelIndexSchemaVersion:
		return nil, &LegacyIndexError{Schema: probe.SchemaVersion}
	case probe.SchemaVersion > InstallModelIndexSchemaVersion:
		return nil, fmt.Errorf("registry: index schema v%d is newer than this binary supports (v%d); upgrade patronus", probe.SchemaVersion, InstallModelIndexSchemaVersion)
	}
	if len(probe.Recipes) > 0 && string(probe.Recipes) != "null" && string(probe.Recipes) != "[]" {
		return nil, fmt.Errorf("registry: schema 3 index carries a legacy recipes section; the catalogue mixes vocabularies")
	}
	var ix IndexV3
	if err := json.Unmarshal(data, &ix); err != nil {
		return nil, fmt.Errorf("registry: parse index: %w", err)
	}
	artifacts := make([]string, 0, len(ix.Artifacts))
	for _, a := range ix.Artifacts {
		if a.Manifest == nil {
			return nil, fmt.Errorf("registry: missing artifact manifest")
		}
		artifacts = append(artifacts, a.Manifest.Name)
	}
	packages := make([]string, 0, len(ix.Packages))
	for _, p := range ix.Packages {
		if p.Manifest == nil {
			return nil, fmt.Errorf("registry: missing package manifest")
		}
		if err := p.Manifest.Validate(); err != nil {
			return nil, fmt.Errorf("registry: package %q: %w", p.Manifest.Name, err)
		}
		packages = append(packages, p.Manifest.Name)
	}
	if err := manifest.ValidateUniqueNames(artifacts, packages); err != nil {
		return nil, fmt.Errorf("registry: %w", err)
	}
	return &ix, nil
}

// Marshal renders the index as deterministic, indented JSON with a trailing
// newline, matching Index.Marshal.
func (ix *IndexV3) Marshal() ([]byte, error) {
	out, err := json.MarshalIndent(ix, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

// ToCatalog converts the index into the Catalog shape, filling Packages.
func (ix *IndexV3) ToCatalog() *Catalog {
	cat := &Catalog{}
	for _, a := range ix.Artifacts {
		cat.Artifacts = append(cat.Artifacts, ArtifactEntry{
			Manifest: a.Manifest,
			Source:   Source{TarballURL: a.Tarball.URL, SHA256: a.Tarball.SHA256},
		})
	}
	for _, p := range ix.Packages {
		cat.Packages = append(cat.Packages, PackageEntry{Manifest: p.Manifest})
	}
	for _, p := range ix.Profiles {
		cat.Profiles = append(cat.Profiles, ProfileEntry{Manifest: p.Manifest})
	}
	for _, p := range ix.Plugins {
		cat.Plugins = append(cat.Plugins, PluginEntry{Manifest: p.Manifest})
	}
	return cat
}
