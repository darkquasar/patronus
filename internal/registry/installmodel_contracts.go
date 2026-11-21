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

// IndexInstallModelArtifact is a schema-3 artifact entry: the install-model
// artifact manifest (mcp declaration, needs, suggests) plus its tarball.
type IndexInstallModelArtifact struct {
	Manifest *manifest.InstallModelArtifact `json:"manifest"`
	Tarball  Tarball                        `json:"tarball"`
}

// IndexInstallModelProfile is a schema-3 profile entry whose layers carry
// structured selections.
type IndexInstallModelProfile struct {
	Manifest *manifest.InstallModelProfile `json:"manifest"`
}

// IndexV3 is the schema-3 discovery index: install-model artifacts, packages,
// install-model profiles and plugins. There is no recipes section.
type IndexV3 struct {
	SchemaVersion int                         `json:"schemaVersion"`
	Generated     string                      `json:"generated"`
	Artifacts     []IndexInstallModelArtifact `json:"artifacts"`
	Packages      []IndexPackage              `json:"packages"`
	Profiles      []IndexInstallModelProfile  `json:"profiles"`
	Plugins       []IndexPlugin               `json:"plugins"`
}

// InstallModelArtifactEntry wraps an install-model artifact with its source.
type InstallModelArtifactEntry struct {
	Manifest *manifest.InstallModelArtifact `json:"manifest"`
	Source   Source                         `json:"source"`
}

// InstallModelProfileEntry wraps an install-model profile with its source.
type InstallModelProfileEntry struct {
	Manifest *manifest.InstallModelProfile `json:"manifest"`
	Source   Source                        `json:"source"`
}

// InstallModelCatalog is the standalone catalogue produced from a schema-3
// index or the local install-model loader: install-model artifacts, packages,
// install-model profiles and plugins. The legacy catalogue is held as a named
// field, never embedded, so none of its methods (ItemNames, Deps over
// artifacts and recipes) are promoted onto this type; the install-model
// lookups below are the only ones callers compile against. The legacy slots
// stay empty for catalogues the install-model loader produced; J decides how
// dispatch reaches them.
type InstallModelCatalog struct {
	Legacy    Catalog                     `json:"legacy,omitzero"`
	Artifacts []InstallModelArtifactEntry `json:"artifacts"`
	Packages  []PackageEntry              `json:"packages"`
	Profiles  []InstallModelProfileEntry  `json:"profiles"`
	Plugins   []PluginEntry               `json:"plugins"`
}

// ItemNames lists every installable install-model item (artifacts then
// packages, each in catalogue order). Profiles and plugins are not requires
// targets. It is the install-model counterpart of Catalog.ItemNames.
func (c *InstallModelCatalog) ItemNames() []string { return c.InstallModelNames() }

// Deps reports an install-model item's direct family-qualified requires
// references and whether the name is a known artifact or package, the
// install-model counterpart of Catalog.Deps.
func (c *InstallModelCatalog) Deps(name string) ([]string, bool) {
	it, ok := c.InstallModelItem(name)
	if !ok {
		return nil, false
	}
	return append([]string(nil), it.Requires...), true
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
// family decoding, a recipes key is refused whenever present (the hard cut
// has no such section, whatever its value), every section's entries are
// present and validated by their family's validator (published packages
// carry their pins), and names are unique across families.
func DecodeIndexV3(data []byte) (*IndexV3, error) {
	var probe struct {
		SchemaVersion int `json:"schemaVersion"`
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
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(data, &keys); err != nil {
		return nil, fmt.Errorf("registry: parse index: %w", err)
	}
	if _, present := keys["recipes"]; present {
		return nil, fmt.Errorf("registry: schema 3 index carries a recipes key; the install model has no recipe family (the catalogue mixes vocabularies)")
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
		if err := a.Manifest.Validate(); err != nil {
			return nil, fmt.Errorf("registry: artifact %q: %w", a.Manifest.Name, err)
		}
		artifacts = append(artifacts, a.Manifest.Name)
	}
	packages := make([]string, 0, len(ix.Packages))
	for _, p := range ix.Packages {
		if p.Manifest == nil {
			return nil, fmt.Errorf("registry: missing package manifest")
		}
		if err := p.Manifest.ValidatePublished(); err != nil {
			return nil, fmt.Errorf("registry: package %q: %w", p.Manifest.Name, err)
		}
		packages = append(packages, p.Manifest.Name)
	}
	for _, p := range ix.Profiles {
		if p.Manifest == nil {
			return nil, fmt.Errorf("registry: missing profile manifest")
		}
		if err := p.Manifest.Validate(); err != nil {
			return nil, fmt.Errorf("registry: %w", err)
		}
	}
	for _, p := range ix.Plugins {
		if p.Manifest == nil {
			return nil, fmt.Errorf("registry: missing plugin manifest")
		}
		switch {
		case p.Manifest.Family != manifest.FamilyPlugin:
			return nil, fmt.Errorf("registry: plugin %q: expected family %q, got %q", p.Manifest.Name, manifest.FamilyPlugin, p.Manifest.Family)
		case p.Manifest.Name == "":
			return nil, fmt.Errorf("registry: plugin without a name")
		case p.Manifest.Version == "":
			return nil, fmt.Errorf("registry: plugin %q: missing version", p.Manifest.Name)
		}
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

// ToCatalog converts the index into the standalone install-model catalogue
// without loss: every artifact keeps its mcp/needs/suggests fields and every
// profile its structured selections.
func (ix *IndexV3) ToCatalog() *InstallModelCatalog {
	cat := &InstallModelCatalog{}
	for _, a := range ix.Artifacts {
		cat.Artifacts = append(cat.Artifacts, InstallModelArtifactEntry{
			Manifest: a.Manifest,
			Source:   Source{TarballURL: a.Tarball.URL, SHA256: a.Tarball.SHA256},
		})
	}
	for _, p := range ix.Packages {
		cat.Packages = append(cat.Packages, PackageEntry{Manifest: p.Manifest})
	}
	for _, p := range ix.Profiles {
		cat.Profiles = append(cat.Profiles, InstallModelProfileEntry{Manifest: p.Manifest})
	}
	for _, p := range ix.Plugins {
		cat.Plugins = append(cat.Plugins, PluginEntry{Manifest: p.Manifest})
	}
	return cat
}
