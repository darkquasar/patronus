package registry_test

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/darkquasar/patronus/internal/diff"
	"github.com/darkquasar/patronus/internal/manifest"
	"github.com/darkquasar/patronus/internal/nativepi"
	"github.com/darkquasar/patronus/internal/pins"
	"github.com/darkquasar/patronus/internal/profile"
	"github.com/darkquasar/patronus/internal/provision"
	"github.com/darkquasar/patronus/internal/registry"
	"github.com/darkquasar/patronus/internal/requires"
)

// InstallModelCatalogRootEnv names the catalogue root the opt-in content
// harness checks. Unset, the harness is skipped so mechanism tests stay
// invented and offline (ADR-0002); the catalogue conversion task points it at
// its tree, and this package's own fixture must pass it.
const InstallModelCatalogRootEnv = "PATRONUS_INSTALL_MODEL_CATALOG_ROOT"

// TestInstallModelCatalogContent is the opt-in harness over arbitrary
// supplied catalogue content, through LoadInstallModel. It asserts the shape
// as a general property and never names an item (ADR-0002 point 6): every
// dependency resolves, names are unique, every declared origin is in the
// implemented vocabulary, every placed origin carries marked pins, every
// runnable reference is exact, no package is named for a host tool, no recipe
// manifest is left, and every profile resolves for each of its targets with
// no declared layer hollow and a conflict-free, unblocked closure.
func TestInstallModelCatalogContent(t *testing.T) {
	root := os.Getenv(InstallModelCatalogRootEnv)
	if root == "" {
		t.Skipf("%s not set; the install-model content harness runs only against a supplied catalogue", InstallModelCatalogRootEnv)
	}
	cat, err := registry.LoadInstallModel(context.Background(), root)
	if err != nil {
		t.Fatalf("LoadInstallModel(%s): %v", root, err)
	}

	// All dependencies resolve and all names are unique (re-asserted through
	// the shared validators, so the harness does not depend on the loader
	// having run them).
	if err := requires.ValidateInstallModel(cat.InstallModelNames(), cat.InstallModelItem); err != nil {
		t.Errorf("dependencies: %v", err)
	}
	var artifacts, packages []string
	for _, a := range cat.Artifacts {
		artifacts = append(artifacts, a.Manifest.Name)
	}
	for _, p := range cat.Packages {
		packages = append(packages, p.Manifest.Name)
	}
	if err := manifest.ValidateUniqueNames(artifacts, packages); err != nil {
		t.Errorf("names: %v", err)
	}
	seen := map[string]bool{}
	for _, n := range append(append(append([]string(nil), artifacts...), packages...), pluginNames(cat)...) {
		if seen[n] {
			t.Errorf("name %q is declared by more than one item", n)
		}
		seen[n] = true
	}

	// A supplied fixture must hold the sections it claims to exercise: a
	// section directory that exists yet loads nothing is a misnamed or empty
	// fixture, not a passing catalogue (F18).
	for section, loaded := range map[string]int{"artifacts": len(cat.Artifacts), "packages": len(cat.Packages), "profiles": len(cat.Profiles), "plugins": len(cat.Plugins)} {
		if _, err := os.Stat(filepath.Join(root, section)); err == nil && loaded == 0 {
			t.Errorf("section %s exists under %s but loaded no items", section, root)
		}
	}

	implied := map[string]bool{manifest.AttestationTool: true} // gh: implied by an attestation declaration (IM-22)
	for _, o := range manifest.OriginList() {
		if n := manifest.ImpliedNeed(o); n != "" {
			implied[n] = true
		}
	}
	for _, p := range cat.Packages {
		m := p.Manifest
		// Every supported origin is implemented in the manifest vocabulary
		// (I-1): the declared set is a subset of the closed origin set, and
		// the author order covers it.
		for _, o := range m.From.Declared() {
			if !manifest.KnownOrigin(o) {
				t.Errorf("package %s declares origin %q outside the implemented vocabulary (%s)", m.Name, o, strings.Join(manifest.OriginList(), ", "))
			}
		}
		// All pins marked (I-2).
		for origin, set := range map[string]*pins.PinSet{manifest.OriginGithub: githubPins(m), manifest.OriginPatronus: patronusPins(m)} {
			if !m.From.Has(origin) {
				continue
			}
			if set == nil {
				t.Errorf("package %s: placed origin %s carries no generated pins", m.Name, origin)
				continue
			}
			if err := pins.ValidateIntegrity(*set); err != nil {
				t.Errorf("package %s: %v", m.Name, err)
			}
			for _, pin := range set.Pins {
				if pin.Integrity == "" {
					t.Errorf("package %s: pin %s lacks its integrity mark", m.Name, pin.Name())
				}
			}
			// IM-16: publisher attestations were discovered but the manifest
			// does not declare them; surfaced here as the repeatable warning
			// the offline check owes the maintainer (F22). Verification is
			// gh's at install time (IM-18), never in-process.
			if set.Attestations != nil && set.Attestations.Discovered && !set.Attestations.Declared {
				t.Logf("warning: package %s: publisher attestations exist for its %s pins but the manifest does not declare them; add from.github.attestations (with requirement required or optional) to have gh verify them at install", m.Name, origin)
			}
		}
		// All runnable references exact (IM-10).
		for _, mgr := range []struct {
			name string
			ref  *manifest.ManagerOrigin
		}{{manifest.OriginNpm, m.From.Npm}, {manifest.OriginUv, m.From.Uv}, {manifest.OriginMise, m.From.Mise}} {
			if mgr.ref != nil && !manifest.ExactVersionFor(mgr.name, mgr.ref.Version) {
				t.Errorf("package %s: %s reference %q has inexact version %q", m.Name, mgr.name, mgr.ref.Reference, mgr.ref.Version)
			}
		}
		if m.From.Pi != nil {
			if _, _, err := nativepi.ParseSource(m.From.Pi.Reference); err != nil {
				t.Errorf("package %s: %v", m.Name, err)
			}
		}
		// No host-tool package (IM-23, AC-08).
		if implied[m.Name] {
			t.Errorf("package %s is named for a host tool that origins imply as a need; Patronus does not install host tools", m.Name)
		}
	}
	// Runner references on mcp artifacts are exact (IM-08).
	for _, a := range cat.Artifacts {
		if r := a.Manifest.Mcp; r != nil && r.Runner != nil {
			switch {
			case r.Runner.Commit != "":
			case r.Runner.Version == "":
				t.Errorf("artifact %s: runner reference %q is unpinned", a.Manifest.Name, r.Runner.Reference)
			}
		}
	}

	// No leftover recipe manifests anywhere under the root; a walk or read
	// failure is a harness failure, never an empty result (F18).
	if err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if ext := filepath.Ext(d.Name()); ext != ".yaml" && ext != ".yml" {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var head struct {
			Family manifest.Family `yaml:"family"`
		}
		if yaml.Unmarshal(data, &head) == nil && head.Family == manifest.FamilyRecipe {
			rel, _ := filepath.Rel(root, path)
			t.Errorf("recipe manifest left in the catalogue: %s", rel)
		}
		return nil
	}); err != nil {
		t.Errorf("walking %s: %v", root, err)
	}

	// Every profile resolves for each of its targets, leaves no declared layer
	// hollow, and its closure plans without conflicts or blocks under the
	// harness's stated assumptions: every host tool present, the machine-wide
	// destinations writable, on each supported platform (a package declared
	// for other platforms is allowed its platform block there; any other
	// block is a catalogue fault).
	harnesses := manifest.FlavourToolList()
	writable := true
	allPresent := func(string) bool { return true }
	for _, p := range cat.Profiles {
		prof := p.Manifest
		targets := []string(prof.Targets)
		if len(targets) == 0 {
			targets = harnesses
		}
		for _, target := range targets {
			r, err := profile.ResolveInstallModel(cat, prof.Name, target)
			if err != nil {
				t.Errorf("profile %s for %s: %v", prof.Name, target, err)
				continue
			}
			for _, w := range r.Warnings {
				if strings.Contains(w, "not resolvable") {
					t.Errorf("profile %s for %s: %s", prof.Name, target, w)
				}
			}
			filled := map[string]bool{}
			for _, it := range r.Items {
				filled[it.Slot] = true
			}
			for _, slot := range declaredSlots(prof) {
				if !filled[slot] {
					t.Errorf("profile %s for %s: declared layer %q resolves to nothing (hollow)", prof.Name, target, slot)
				}
			}
			if len(r.Items) == 0 {
				continue
			}
			for _, platform := range manifest.PlatformList() {
				plan, err := provision.Prepare(cat, provision.Request{Target: target, Scope: provision.ScopeGlobal, Platform: platform, Seeds: r.Names(), Excluded: r.Excluded, Sources: r.Sources(), Choices: r.Choices, Present: allPresent, GlobalWritable: &writable})
				if err != nil {
					t.Errorf("profile %s for %s on %s: closure does not plan: %v", prof.Name, target, platform, err)
					continue
				}
				for _, b := range plan.Blocked() {
					if b.Blocked.Reason == diff.BlockPlatform {
						continue
					}
					t.Errorf("profile %s for %s on %s: %s blocked with every host tool present: %s", prof.Name, target, platform, b.Member.Name, b.Blocked.Detail)
				}
			}
		}
	}
}

func pluginNames(cat *registry.InstallModelCatalog) []string {
	out := make([]string, 0, len(cat.Plugins))
	for _, p := range cat.Plugins {
		out = append(out, p.Manifest.Name)
	}
	return out
}

func githubPins(m *manifest.Package) *pins.PinSet {
	if m.From.Github == nil {
		return nil
	}
	return m.From.Github.Pins
}

func patronusPins(m *manifest.Package) *pins.PinSet {
	if m.From.Patronus == nil {
		return nil
	}
	return m.From.Patronus.Pins
}

// declaredSlots lists the layers the profile's own document populates.
func declaredSlots(p *manifest.InstallModelProfile) []string {
	var out []string
	l := p.Layers
	for slot, list := range map[string]manifest.SelectionList{
		"instructions": l.Instructions, "capabilities": l.Capabilities, "context": l.Context, "tools": l.Tools,
		"sandbox": l.Sandbox, "observability": l.Observability, "eval": l.Eval, "guardrails": l.Guardrails, "orchestration": l.Orchestration,
	} {
		if len(list) > 0 {
			out = append(out, slot)
		}
	}
	if !l.Memory.IsZero() {
		out = append(out, "memory")
	}
	sort.Strings(out)
	return out
}
