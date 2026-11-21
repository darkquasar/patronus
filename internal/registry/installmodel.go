package registry

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/darkquasar/patronus/internal/manifest"
	"github.com/darkquasar/patronus/internal/requires"
)

// This file is the standalone install-model catalogue loader (plan T4). It
// reads a new-format local catalogue with T1's codecs and validators, never a
// stub or a duplicate, and assembles the InstallModelCatalog. It is not
// registered with CLI registry selection: the hard-cut integration makes it
// the normal local loader. Remote index and sourced-file adapters reuse the
// item codecs and ValidateInstallModelCatalog.

// LegacyCatalogError reports a local or git catalogue that still carries a
// recipe manifest. The catalogue's maintainer converts it; this is never an
// installed-state migration instruction (plan "Discovery index and release
// compatibility").
type LegacyCatalogError struct {
	Root string
	Path string // the offending manifest, relative to Root
}

func (e *LegacyCatalogError) Error() string {
	return fmt.Sprintf("registry: catalogue at %s still carries a recipe manifest (%s); this release reads only the install model, so the catalogue maintainer must convert it to the artifact/package/profile/plugin families", e.Root, e.Path)
}

// LoadInstallModel reads artifacts/**/patronus.yaml, packages/*/patronus.yaml,
// profiles/*.yaml and plugins/*.yaml under root, decodes each with its
// install-model codec, records each entry's source directory as provenance,
// sorts every section by name and applies the assembled catalogue validation
// (ValidateInstallModelCatalog). Build descriptors (packages/*/package.yaml)
// are not installables and are ignored; a directory holding only one is
// skipped. Any manifest with family recipe, and any file under recipes/,
// fails with a LegacyCatalogError naming the root.
func LoadInstallModel(ctx context.Context, root string) (*InstallModelCatalog, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("registry: %w", err)
	}
	info, err := os.Stat(abs)
	if err != nil {
		return nil, fmt.Errorf("registry: catalogue root %s: %w", root, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("registry: catalogue root %s is not a directory", root)
	}
	l := &installModelLoader{ctx: ctx, root: abs, cat: &InstallModelCatalog{}}
	for _, step := range []func() error{l.rejectRecipes, l.loadArtifacts, l.loadPackages, l.loadProfiles, l.loadPlugins} {
		if err := step(); err != nil {
			return nil, err
		}
	}
	cat := l.cat
	sort.Slice(cat.Artifacts, func(i, j int) bool { return cat.Artifacts[i].Manifest.Name < cat.Artifacts[j].Manifest.Name })
	sort.Slice(cat.Packages, func(i, j int) bool { return cat.Packages[i].Manifest.Name < cat.Packages[j].Manifest.Name })
	sort.Slice(cat.Profiles, func(i, j int) bool { return cat.Profiles[i].Manifest.Name < cat.Profiles[j].Manifest.Name })
	sort.Slice(cat.Plugins, func(i, j int) bool { return cat.Plugins[i].Manifest.Name < cat.Plugins[j].Manifest.Name })
	if err := ValidateInstallModelCatalog(cat); err != nil {
		return nil, err
	}
	return cat, nil
}

type installModelLoader struct {
	ctx  context.Context
	root string
	cat  *InstallModelCatalog
}

// read returns a manifest's bytes after the context and legacy-family checks.
func (l *installModelLoader) read(path string) ([]byte, string, error) {
	if err := l.ctx.Err(); err != nil {
		return nil, "", err
	}
	rel, err := filepath.Rel(l.root, path)
	if err != nil {
		rel = path
	}
	rel = filepath.ToSlash(rel)
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, rel, fmt.Errorf("registry: %s: %w", rel, err)
	}
	if familyOf(data) == manifest.FamilyRecipe {
		return nil, rel, &LegacyCatalogError{Root: l.root, Path: rel}
	}
	return data, rel, nil
}

// familyOf reads only the family header of a manifest. A document that does
// not decode has no family; the typed decoder reports the shape problem.
func familyOf(data []byte) manifest.Family {
	var head struct {
		Family manifest.Family `yaml:"family"`
	}
	if err := yaml.Unmarshal(data, &head); err != nil {
		return ""
	}
	return head.Family
}

// section lists the entries of one catalogue section directory, sorted by
// name. A missing section is empty; any other discovery failure (an
// unreadable directory, a broken mount) propagates instead of being read as
// an empty catalogue.
func (l *installModelLoader) section(name string) ([]fs.DirEntry, error) {
	entries, err := os.ReadDir(filepath.Join(l.root, name))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("registry: %s: %w", name, err)
	}
	return entries, nil
}

// yamlFiles lists the *.yaml and *.yml files directly under a section.
func (l *installModelLoader) yamlFiles(name string) ([]string, error) {
	entries, err := l.section(name)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if ext := filepath.Ext(e.Name()); ext == ".yaml" || ext == ".yml" {
			out = append(out, filepath.Join(l.root, name, e.Name()))
		}
	}
	sort.Strings(out)
	return out, nil
}

// rejectRecipes fails on any manifest under recipes/: the directory itself
// is the retired family's location.
func (l *installModelLoader) rejectRecipes() error {
	paths, err := l.yamlFiles("recipes")
	if err != nil {
		return err
	}
	for _, path := range paths {
		if err := l.ctx.Err(); err != nil {
			return err
		}
		rel, _ := filepath.Rel(l.root, path)
		return &LegacyCatalogError{Root: l.root, Path: filepath.ToSlash(rel)}
	}
	return nil
}

func (l *installModelLoader) loadArtifacts() error {
	dir := filepath.Join(l.root, "artifacts")
	if _, err := l.section("artifacts"); err != nil {
		return err
	}
	if !isDir(dir) {
		return nil
	}
	return filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || d.Name() != "patronus.yaml" {
			return nil
		}
		data, rel, err := l.read(path)
		if err != nil {
			return err
		}
		m, err := manifest.DecodeInstallModelArtifact(data)
		if err != nil {
			return fmt.Errorf("registry: %s: %w", rel, err)
		}
		l.cat.Artifacts = append(l.cat.Artifacts, InstallModelArtifactEntry{Manifest: m, Source: Source{LocalDir: filepath.Dir(path)}})
		return nil
	})
}

// loadPackages reads packages/*/patronus.yaml with the publication-time rule
// (every placed origin carries a marked pin set, verified offline through
// pins.ValidateIntegrity inside the validator). packages/*/package.yaml is a
// build descriptor and is never decoded as a manifest.
func (l *installModelLoader) loadPackages() error {
	entries, err := l.section("packages")
	if err != nil {
		return err
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		path := filepath.Join(l.root, "packages", e.Name(), "patronus.yaml")
		if _, err := os.Stat(path); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue // a build descriptor alone, or an empty directory
			}
			return fmt.Errorf("registry: packages/%s: %w", e.Name(), err)
		}
		data, rel, err := l.read(path)
		if err != nil {
			return err
		}
		p, err := manifest.DecodePackage(data)
		if err != nil {
			return fmt.Errorf("registry: %s: %w", rel, err)
		}
		if err := p.ValidatePublished(); err != nil {
			return fmt.Errorf("registry: %s: %w", rel, err)
		}
		l.cat.Packages = append(l.cat.Packages, PackageEntry{Manifest: p, Source: Source{LocalDir: filepath.Dir(path)}})
	}
	return nil
}

// loadProfiles reads profiles/*.yaml; two files declaring one profile name
// are rejected naming both files.
func (l *installModelLoader) loadProfiles() error {
	paths, err := l.yamlFiles("profiles")
	if err != nil {
		return err
	}
	seen := map[string]string{}
	for _, path := range paths {
		data, rel, err := l.read(path)
		if err != nil {
			return err
		}
		p, err := manifest.DecodeInstallModelProfile(data)
		if err != nil {
			return fmt.Errorf("registry: %s: %w", rel, err)
		}
		if first, dup := seen[p.Name]; dup {
			return fmt.Errorf("registry: profile %q is declared twice (%s and %s)", p.Name, first, rel)
		}
		seen[p.Name] = rel
		l.cat.Profiles = append(l.cat.Profiles, InstallModelProfileEntry{Manifest: p, Source: Source{LocalDir: filepath.Dir(path)}})
	}
	return nil
}

// loadPlugins keeps the existing plugin declarations and reader; two files
// declaring one plugin name are rejected naming both files.
func (l *installModelLoader) loadPlugins() error {
	paths, err := l.yamlFiles("plugins")
	if err != nil {
		return err
	}
	seen := map[string]string{}
	for _, path := range paths {
		data, rel, err := l.read(path)
		if err != nil {
			return err
		}
		p, err := manifest.DecodePlugin(data)
		if err != nil {
			return fmt.Errorf("registry: %s: %w", rel, err)
		}
		if first, dup := seen[p.Name]; dup {
			return fmt.Errorf("registry: plugin %q is declared twice (%s and %s)", p.Name, first, rel)
		}
		seen[p.Name] = rel
		l.cat.Plugins = append(l.cat.Plugins, PluginEntry{Manifest: p, Source: Source{LocalDir: filepath.Dir(path)}})
	}
	return nil
}

// ValidateInstallModelCatalog applies the assembled-catalogue rules every
// install-model source shares after its items decoded: names unique across
// artifacts, packages and plugins (I-8); the family-qualified requires graph
// sound, with installer segments naming declared origins (IM-20); every
// command-path reference naming a package in the catalogue whose export
// exists (plan "Command references"); and every profile's extends chain
// resolving without a cycle, with origin-bearing selections naming a
// catalogue package that declares that origin.
func ValidateInstallModelCatalog(cat *InstallModelCatalog) error {
	artifacts := make([]string, 0, len(cat.Artifacts))
	for _, a := range cat.Artifacts {
		artifacts = append(artifacts, a.Manifest.Name)
	}
	packages := make([]string, 0, len(cat.Packages))
	for _, p := range cat.Packages {
		packages = append(packages, p.Manifest.Name)
	}
	if err := manifest.ValidateUniqueNames(artifacts, packages); err != nil {
		return fmt.Errorf("registry: %w", err)
	}
	plugins := map[string]string{}
	for _, pl := range cat.Plugins {
		if it, ok := cat.InstallModelItem(pl.Manifest.Name); ok {
			return fmt.Errorf("registry: name %q used by both %s and plugin", pl.Manifest.Name, it.Family)
		}
		if first, dup := plugins[pl.Manifest.Name]; dup {
			return fmt.Errorf("registry: plugin %q is declared twice (%s and %s)", pl.Manifest.Name, first, pl.Source.Label())
		}
		plugins[pl.Manifest.Name] = pl.Source.Label()
	}
	profiles := map[string]string{}
	for _, p := range cat.Profiles {
		if first, dup := profiles[p.Manifest.Name]; dup {
			return fmt.Errorf("registry: profile %q is declared twice (%s and %s)", p.Manifest.Name, first, p.Source.Label())
		}
		profiles[p.Manifest.Name] = p.Source.Label()
	}
	if err := requires.ValidateInstallModel(cat.InstallModelNames(), cat.InstallModelItem); err != nil {
		return fmt.Errorf("registry: %w", err)
	}
	for _, a := range cat.Artifacts {
		m := a.Manifest
		var texts []string
		if m.Mcp != nil {
			texts = append(texts, m.Mcp.Command)
			for _, arg := range m.Mcp.Args {
				texts = append(texts, arg.Value)
				for _, harness := range sortedKeys(arg.PerTarget) {
					texts = append(texts, arg.PerTarget[harness])
				}
			}
		}
		if m.Hook != nil {
			texts = append(texts, m.Hook.Command)
		}
		if err := cat.checkCommandReferences("artifact "+m.Name, texts); err != nil {
			return err
		}
	}
	for _, p := range cat.Packages {
		m := p.Manifest
		texts := []string{string(m.Usage)}
		if m.ExternalWiring != nil {
			texts = append(texts, string(m.ExternalWiring.Command), string(m.ExternalWiring.Cleanup))
		}
		for _, origin := range sortedKeys(m.Uninstall) {
			texts = append(texts, string(m.Uninstall[origin]))
		}
		if err := cat.checkCommandReferences("package "+m.Name, texts); err != nil {
			return err
		}
	}
	for _, p := range cat.Profiles {
		if err := cat.validateProfile(p.Manifest); err != nil {
			return fmt.Errorf("registry: profile %q: %w", p.Manifest.Name, err)
		}
	}
	return nil
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// checkCommandReferences resolves every {package:<name>:command[:<export>]}
// in texts against the catalogue: the package exists and the export (or a
// default command) is declared. The manifest validators already proved the
// requires edge.
func (c *InstallModelCatalog) checkCommandReferences(owner string, texts []string) error {
	for _, text := range texts {
		refs, err := manifest.FindCommandReferences(text)
		if err != nil {
			return fmt.Errorf("registry: %s: %w", owner, err)
		}
		for _, ref := range refs {
			pkg := c.FindPackage(ref.Package)
			switch {
			case pkg == nil:
				return fmt.Errorf("registry: %s: %s names package %q, which the catalogue does not hold", owner, ref, ref.Package)
			case ref.Export == "" && pkg.Manifest.DefaultCommand() == "":
				return fmt.Errorf("registry: %s: %s names the default command of %q, which exports no command", owner, ref, ref.Package)
			case ref.Export != "" && !pkg.Manifest.HasCommand(ref.Export):
				return fmt.Errorf("registry: %s: %s names export %q, which package %q does not declare (exports: %s)", owner, ref, ref.Export, ref.Package, strings.Join(commandNames(pkg.Manifest), ", "))
			}
		}
	}
	return nil
}

func commandNames(p *manifest.Package) []string {
	out := make([]string, len(p.Commands))
	for i, c := range p.Commands {
		out[i] = c.Name
	}
	return out
}

// validateProfile checks the extends chain and the origin-bearing
// selections. Plain names that resolve to nothing are left to plan time,
// where the resolver warns and skips them as today (a sourced item may still
// arrive); an origin can only belong to a catalogue package.
func (c *InstallModelCatalog) validateProfile(p *manifest.InstallModelProfile) error {
	visiting := map[string]bool{}
	for cur := p; cur.Extends != ""; {
		if visiting[cur.Name] {
			return fmt.Errorf("extends cycle at %q", cur.Name)
		}
		visiting[cur.Name] = true
		parent := c.FindInstallModelProfile(cur.Extends)
		if parent == nil {
			return fmt.Errorf("extends unknown profile %q", cur.Extends)
		}
		cur = parent.Manifest
	}
	var selections []manifest.Selection
	if !p.Layers.Memory.IsZero() {
		selections = append(selections, p.Layers.Memory)
	}
	for _, list := range p.Layers.Lists() {
		selections = append(selections, list...)
	}
	for _, sel := range selections {
		if sel.Origin == "" {
			continue
		}
		base := sel.Base()
		if pkg := c.FindPackage(base); pkg != nil {
			if !pkg.Manifest.From.Has(sel.Origin) {
				return fmt.Errorf("selection %q names origin %s, which package %q does not declare (declared: %s)", sel.Name, sel.Origin, base, strings.Join(pkg.Manifest.From.Declared(), ", "))
			}
			continue
		}
		if c.FindInstallModelArtifact(base) != nil {
			return fmt.Errorf("selection %q names origin %s, but %q is an artifact; only packages have origins", sel.Name, sel.Origin, base)
		}
		// An origin can only belong to a catalogue package: a plugin or an
		// unknown name carrying one is an authoring fault, never a silent
		// plan-time skip (plain unresolved names still warn at plan time).
		for _, pl := range c.Plugins {
			if pl.Manifest.Name == base {
				return fmt.Errorf("selection %q names origin %s, but %q is a plugin; only packages have origins", sel.Name, sel.Origin, base)
			}
		}
		return fmt.Errorf("selection %q names origin %s, but %q is not a package in the catalogue", sel.Name, sel.Origin, base)
	}
	return nil
}

// InstallModelItem adapts the catalogue to the install-model closure lookup:
// an artifact or package by bare name with its family, source label, raw
// requires references and declared origins. Profiles and plugins are not
// requires targets.
func (c *InstallModelCatalog) InstallModelItem(name string) (requires.InstallModelItem, bool) {
	if a := c.FindInstallModelArtifact(name); a != nil {
		return requires.InstallModelItem{Family: manifest.FamilyArtifact, Source: a.Source.Label(), Requires: a.Manifest.Requires}, true
	}
	if p := c.FindPackage(name); p != nil {
		return requires.InstallModelItem{Family: manifest.FamilyPackage, Source: p.Source.Label(), Requires: p.Manifest.Requires, Origins: p.Manifest.From.Declared()}, true
	}
	return requires.InstallModelItem{}, false
}

// Label is the source's display label: its local directory or tarball URL.
func (s Source) Label() string {
	if s.LocalDir != "" {
		return s.LocalDir
	}
	return s.TarballURL
}

// InstallModelNames lists every installable name, artifacts then packages,
// each in catalogue order.
func (c *InstallModelCatalog) InstallModelNames() []string {
	out := make([]string, 0, len(c.Artifacts)+len(c.Packages))
	for _, a := range c.Artifacts {
		out = append(out, a.Manifest.Name)
	}
	for _, p := range c.Packages {
		out = append(out, p.Manifest.Name)
	}
	return out
}

// FindPackage returns the named package entry or nil.
func (c *InstallModelCatalog) FindPackage(name string) *PackageEntry {
	for i := range c.Packages {
		if c.Packages[i].Manifest.Name == name {
			return &c.Packages[i]
		}
	}
	return nil
}

// FindInstallModelArtifact returns the named artifact entry or nil.
func (c *InstallModelCatalog) FindInstallModelArtifact(name string) *InstallModelArtifactEntry {
	for i := range c.Artifacts {
		if c.Artifacts[i].Manifest.Name == name {
			return &c.Artifacts[i]
		}
	}
	return nil
}

// FindInstallModelProfile returns the named profile entry or nil.
func (c *InstallModelCatalog) FindInstallModelProfile(name string) *InstallModelProfileEntry {
	for i := range c.Profiles {
		if c.Profiles[i].Manifest.Name == name {
			return &c.Profiles[i]
		}
	}
	return nil
}
