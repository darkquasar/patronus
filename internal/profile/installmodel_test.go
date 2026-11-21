package profile

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/darkquasar/patronus/internal/manifest"
	"github.com/darkquasar/patronus/internal/provision"
	"github.com/darkquasar/patronus/internal/registry"
)

// installModelCatalog builds an in-memory install-model catalogue from
// invented artifact names, package names (declaring npm, brew and mise) and
// profiles.
func installModelCatalog(artifacts, packages []string, profiles ...*manifest.InstallModelProfile) *registry.InstallModelCatalog {
	cat := &registry.InstallModelCatalog{}
	for _, n := range artifacts {
		cat.Artifacts = append(cat.Artifacts, registry.InstallModelArtifactEntry{Manifest: &manifest.InstallModelArtifact{Artifact: manifest.Artifact{Meta: manifest.Meta{Family: manifest.FamilyArtifact, Name: n}, Type: manifest.TypeSkill}}})
	}
	for _, n := range packages {
		cat.Packages = append(cat.Packages, registry.PackageEntry{Manifest: &manifest.Package{
			Meta:   manifest.Meta{Family: manifest.FamilyPackage, Name: n},
			From:   manifest.From{Npm: &manifest.ManagerOrigin{Reference: n, Version: "1.0.0"}, Brew: &manifest.BrewOrigin{Formula: n}, Mise: &manifest.ManagerOrigin{Reference: n, Version: "1.0.0"}},
			Prefer: []string{manifest.OriginNpm, manifest.OriginBrew, manifest.OriginMise},
		}})
	}
	for _, p := range profiles {
		cat.Profiles = append(cat.Profiles, registry.InstallModelProfileEntry{Manifest: p})
	}
	return cat
}

func installModelProfile(name, extends string, layers manifest.InstallModelProfileLayers) *manifest.InstallModelProfile {
	return &manifest.InstallModelProfile{Meta: manifest.Meta{Family: manifest.FamilyProfile, Name: name}, Extends: extends, Layers: layers}
}

func sel(name, origin string) manifest.Selection {
	return manifest.Selection{Name: name, Origin: origin}
}

// TestResolveInstallModelCarriesStructuredChoicesWithOwners (IM-25, AC-03):
// origin-bearing entries become profile-level choices owned by the profile
// that declared them, through extends, so two profiles that disagree are
// both named when Select runs; the item itself is listed once.
func TestResolveInstallModelCarriesStructuredChoicesWithOwners(t *testing.T) {
	core := installModelProfile("fixture-core", "", manifest.InstallModelProfileLayers{Tools: manifest.SelectionList{sel("fixture-cli", "npm")}, Capabilities: manifest.SelectionList{sel("fixture-skill", "")}})
	full := installModelProfile("fixture-full", "fixture-core", manifest.InstallModelProfileLayers{Tools: manifest.SelectionList{sel("fixture-cli", "brew")}, Memory: sel("fixture-mem", "mise")})
	cat := installModelCatalog([]string{"fixture-skill"}, []string{"fixture-cli", "fixture-mem"}, core, full)
	r, err := ResolveInstallModel(cat, "fixture-full", "claude")
	if err != nil {
		t.Fatal(err)
	}
	if got := r.Names(); !reflect.DeepEqual(got, []string{"fixture-skill", "fixture-cli", "fixture-mem"}) {
		t.Fatalf("items = %v", got)
	}
	for _, it := range r.Items {
		switch it.Name {
		case "fixture-skill":
			if it.Family != manifest.FamilyArtifact || it.Slot != "capabilities" || it.Source != "registry" || it.Profile != "fixture-core" {
				t.Fatalf("fixture-skill item: %+v", it)
			}
		case "fixture-mem":
			if it.Family != manifest.FamilyPackage || it.Slot != "memory" || it.Origin != "mise" || it.Profile != "fixture-full" {
				t.Fatalf("fixture-mem item: %+v", it)
			}
		}
	}
	want := []provision.Choice{
		{Package: "fixture-cli", Origin: "npm", Level: provision.LevelProfile, Owner: "profile fixture-core"},
		{Package: "fixture-cli", Origin: "brew", Level: provision.LevelProfile, Owner: "profile fixture-full"},
		{Package: "fixture-mem", Origin: "mise", Level: provision.LevelProfile, Owner: "profile fixture-full"},
	}
	if !reflect.DeepEqual(r.Choices, want) {
		t.Fatalf("choices = %+v, want %+v", r.Choices, want)
	}
	_, err = provision.Select(*cat.FindPackage("fixture-cli").Manifest, "", r.Choices, nil, nil)
	var se *provision.SelectionError
	if !errors.As(err, &se) || se.Reason != provision.ReasonConflict || !strings.Contains(err.Error(), "profile fixture-core") || !strings.Contains(err.Error(), "profile fixture-full") {
		t.Fatalf("disagreeing profiles not named: %v", err)
	}
}

// TestResolveInstallModelConditionalChoicesResolvePerTarget: a flavoured
// origin entry applies only to its harness, so per-target choices never
// conflict with each other and the tool-agnostic resolution drops them.
func TestResolveInstallModelConditionalChoicesResolvePerTarget(t *testing.T) {
	prof := installModelProfile("fixture-flavoured", "", manifest.InstallModelProfileLayers{Tools: manifest.SelectionList{sel("fixture-cli@codex", "brew"), sel("fixture-cli@claude", "mise"), sel("fixture-skill", "")}})
	cat := installModelCatalog([]string{"fixture-skill"}, []string{"fixture-cli"}, prof)
	for tool, origin := range map[string]string{"codex": "brew", "claude": "mise"} {
		r, err := ResolveInstallModel(cat, "fixture-flavoured", tool)
		if err != nil {
			t.Fatal(err)
		}
		if got := r.Names(); !reflect.DeepEqual(got, []string{"fixture-cli", "fixture-skill"}) {
			t.Fatalf("%s items = %v", tool, got)
		}
		want := []provision.Choice{{Package: "fixture-cli", Origin: origin, Level: provision.LevelProfile, Owner: "profile fixture-flavoured"}}
		if !reflect.DeepEqual(r.Choices, want) {
			t.Fatalf("%s choices = %+v, want %+v", tool, r.Choices, want)
		}
		if sel, err := provision.Select(*cat.FindPackage("fixture-cli").Manifest, "", r.Choices, nil, nil); err != nil || sel.Origin != origin {
			t.Fatalf("%s selection: %+v %v", tool, sel, err)
		}
	}
	all, err := ResolveInstallModel(cat, "fixture-flavoured", "all")
	if err != nil {
		t.Fatal(err)
	}
	if got := all.Names(); !reflect.DeepEqual(got, []string{"fixture-skill"}) || len(all.Choices) != 0 {
		t.Fatalf("tool-agnostic resolution kept flavours: %v %+v", got, all.Choices)
	}
}

// TestResolveInstallModelWithoutSchemesAndWarnings: without subtracts by base
// name (and its choices), sourced names keep their scheme as the lock
// source, unknown names warn and skip, a stub warns, and extends cycles and
// unknown profiles fail.
func TestResolveInstallModelWithoutSchemesAndWarnings(t *testing.T) {
	core := installModelProfile("fixture-core", "", manifest.InstallModelProfileLayers{Tools: manifest.SelectionList{sel("fixture-cli", "npm"), sel("fixture-skill", ""), sel("file:/invented/fixture-local", "")}})
	overlay := installModelProfile("fixture-lean", "fixture-core", manifest.InstallModelProfileLayers{Context: manifest.SelectionList{sel("fixture-missing", "")}})
	overlay.Without = manifest.StringList{"fixture-cli@codex", "fixture-nothing"}
	overlay.Status = "stub"
	cat := installModelCatalog([]string{"fixture-skill"}, []string{"fixture-cli"}, core, overlay)
	// A sourced reference resolves to the catalogue item registered from that
	// source (a validated bare name), never to an item named after the raw
	// reference text (F14).
	cat.Artifacts = append(cat.Artifacts, registry.InstallModelArtifactEntry{Manifest: &manifest.InstallModelArtifact{Artifact: manifest.Artifact{Meta: manifest.Meta{Family: manifest.FamilyArtifact, Name: "fixture-local"}, Type: manifest.TypeSkill}}, Source: registry.Source{LocalDir: "/invented/fixture-local"}})
	r, err := ResolveInstallModel(cat, "fixture-lean", "codex")
	if err != nil {
		t.Fatal(err)
	}
	if got := r.Names(); !reflect.DeepEqual(got, []string{"fixture-skill", "fixture-local"}) {
		t.Fatalf("items = %v", got)
	}
	if len(r.Choices) != 0 {
		t.Fatalf("subtracted package kept its choice: %+v", r.Choices)
	}
	if r.Items[1].Source != "file:/invented/fixture-local" {
		t.Fatalf("sourced name lost its scheme: %+v", r.Items[1])
	}
	if got := r.Sources(); !reflect.DeepEqual(got, map[string]string{"fixture-skill": "registry", "fixture-local": "file:/invented/fixture-local"}) {
		t.Fatalf("Sources() = %v", got)
	}
	for _, want := range []string{`"fixture-missing" not resolvable`, `without "fixture-nothing" matched nothing`, "is a stub"} {
		if !hasWarning(r.Warnings, want) {
			t.Errorf("warnings lack %q: %v", want, r.Warnings)
		}
	}
	if !reflect.DeepEqual(r.Excluded, []string{"fixture-cli", "fixture-nothing"}) {
		t.Fatalf("Excluded = %v", r.Excluded)
	}
	loopA := installModelProfile("fixture-a", "fixture-b", manifest.InstallModelProfileLayers{})
	loopB := installModelProfile("fixture-b", "fixture-a", manifest.InstallModelProfileLayers{})
	if _, err := ResolveInstallModel(installModelCatalog(nil, nil, loopA, loopB), "fixture-a", "all"); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("extends cycle: %v", err)
	}
	if _, err := ResolveInstallModel(cat, "fixture-nope", "all"); err == nil || !strings.Contains(err.Error(), "fixture-nope") {
		t.Fatalf("unknown profile: %v", err)
	}
}

// TestResolveUnchangedBesideInstallModel: the legacy resolver keeps its
// contract beside the new entrypoint.
func TestResolveUnchangedBesideInstallModel(t *testing.T) {
	cat := fakeCatalog([]string{"demo-cap"}, nil, &manifest.Profile{Meta: manifest.Meta{Family: manifest.FamilyProfile, Name: "p"}, Layers: manifest.ProfileLayers{Capabilities: manifest.StringList{"demo-cap"}}})
	r, err := Resolve(cat, "p", "all")
	if err != nil || len(r.Items) != 1 || r.Items[0].Name != "demo-cap" {
		t.Fatalf("legacy Resolve changed: %+v %v", r, err)
	}
}
