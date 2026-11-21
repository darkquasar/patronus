package provision

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/darkquasar/patronus/internal/manifest"
	"github.com/darkquasar/patronus/internal/requires"
)

// closureItems is an invented catalogue graph: a skill requires an mcp
// artifact, which requires fixture-cli via brew; a hook requires fixture-scan
// and fixture-cli with no segment; fixture-cli itself requires fixture-scan.
func closureItems() requires.InstallModelLookup {
	m := map[string]requires.InstallModelItem{
		"fixture-skill": {Family: manifest.FamilyArtifact, Source: "artifacts/skills/fixture-skill", Requires: []string{"artifact:fixture-mcp"}},
		"fixture-mcp":   {Family: manifest.FamilyArtifact, Source: "artifacts/mcp/fixture-mcp", Requires: []string{"package:fixture-cli:brew"}},
		"fixture-hook":  {Family: manifest.FamilyArtifact, Source: "artifacts/hooks/fixture-hook", Requires: []string{"package:fixture-scan", "package:fixture-cli"}},
		"fixture-cli":   {Family: manifest.FamilyPackage, Source: "packages/fixture-cli", Origins: []string{"npm", "brew"}, Requires: []string{"package:fixture-scan"}},
		"fixture-scan":  {Family: manifest.FamilyPackage, Source: "packages/fixture-scan", Origins: []string{"github"}},
	}
	return func(name string) (requires.InstallModelItem, bool) {
		it, ok := m[name]
		return it, ok
	}
}

// TestCloseRetainsProvenanceBeforeDedup: each member appears once, in
// dependency order, and keeps every requirer (with its segment) that reached
// it, so diagnostics can name owners after deduplication.
func TestCloseRetainsProvenanceBeforeDedup(t *testing.T) {
	members, err := Close([]string{"fixture-skill", "fixture-hook"}, closureItems())
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	byName := map[string]Member{}
	for _, m := range members {
		names = append(names, m.Name)
		byName[m.Name] = m
	}
	if want := []string{"fixture-scan", "fixture-cli", "fixture-mcp", "fixture-skill", "fixture-hook"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("order = %v, want %v", names, want)
	}
	cli := byName["fixture-cli"]
	wantEdges := []Edge{
		{Requirer: "fixture-mcp", Family: manifest.FamilyArtifact, Source: "artifacts/mcp/fixture-mcp", Requirement: manifest.Requirement{Family: manifest.FamilyPackage, Name: "fixture-cli", Origin: "brew"}},
		{Requirer: "fixture-hook", Family: manifest.FamilyArtifact, Source: "artifacts/hooks/fixture-hook", Requirement: manifest.Requirement{Family: manifest.FamilyPackage, Name: "fixture-cli"}},
	}
	if cli.Family != manifest.FamilyPackage || cli.Source != "packages/fixture-cli" || cli.Seed || !reflect.DeepEqual(cli.RequiredBy, wantEdges) {
		t.Fatalf("fixture-cli provenance: %+v", cli)
	}
	scan := byName["fixture-scan"]
	if len(scan.RequiredBy) != 2 || scan.RequiredBy[0].Requirer != "fixture-cli" || scan.RequiredBy[1].Requirer != "fixture-hook" {
		t.Fatalf("fixture-scan provenance: %+v", scan.RequiredBy)
	}
	if !byName["fixture-skill"].Seed || !byName["fixture-hook"].Seed || byName["fixture-mcp"].Seed {
		t.Fatalf("seed flags: %+v", members)
	}
}

// TestRequiresChoicesComeFromSegmentsOnly: only edges carrying an installer
// segment become requires-level choices, owned by the declaring artifact.
func TestRequiresChoicesComeFromSegmentsOnly(t *testing.T) {
	members, err := Close([]string{"fixture-skill", "fixture-hook"}, closureItems())
	if err != nil {
		t.Fatal(err)
	}
	want := []Choice{{Package: "fixture-cli", Origin: "brew", Level: LevelRequires, Owner: "artifact fixture-mcp"}}
	if got := RequiresChoices(members); !reflect.DeepEqual(got, want) {
		t.Fatalf("RequiresChoices = %+v, want %+v", got, want)
	}
}

// TestCloseReportsGraphFaultsWithSourceLabels: a cycle, a dangling edge and a
// family mismatch surface as typed RequirementErrors labelled with the
// declaring item, unwrapping to the requires fault.
func TestCloseReportsGraphFaultsWithSourceLabels(t *testing.T) {
	base := closureItems()
	override := func(name string, it requires.InstallModelItem) requires.InstallModelLookup {
		return func(n string) (requires.InstallModelItem, bool) {
			if n == name {
				return it, true
			}
			return base(n)
		}
	}
	cases := map[string]struct {
		items  requires.InstallModelLookup
		reason string
		want   []string
	}{
		"cycle":    {override("fixture-scan", requires.InstallModelItem{Family: manifest.FamilyPackage, Source: "packages/fixture-scan", Origins: []string{"github"}, Requires: []string{"artifact:fixture-skill"}}), requires.ReasonCycle, []string{"packages/fixture-scan", "fixture-skill -> fixture-mcp -> fixture-cli -> fixture-scan -> fixture-skill"}},
		"dangling": {override("fixture-hook", requires.InstallModelItem{Family: manifest.FamilyArtifact, Source: "artifacts/hooks/fixture-hook", Requires: []string{"package:fixture-gone"}}), requires.ReasonDangling, []string{"artifact fixture-hook", "fixture-gone"}},
		"family":   {override("fixture-hook", requires.InstallModelItem{Family: manifest.FamilyArtifact, Source: "artifacts/hooks/fixture-hook", Requires: []string{"artifact:fixture-cli"}}), requires.ReasonFamily, []string{"artifact fixture-hook", "is a package"}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Close([]string{"fixture-skill", "fixture-hook"}, tc.items)
			var re *RequirementError
			var ge *requires.InstallModelError
			if !errors.As(err, &re) || !errors.As(err, &ge) || ge.Reason != tc.reason {
				t.Fatalf("want RequirementError wrapping %s, got %v", tc.reason, err)
			}
			for _, w := range tc.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("message lacks %q: %s", w, err)
				}
			}
		})
	}
	if _, err := Close([]string{"fixture-nope"}, base); err == nil || !strings.Contains(err.Error(), "fixture-nope") {
		t.Fatalf("unknown seed: %v", err)
	}
}

// TestCloseExcludingPrunesAndDiagnosesRequiredExclusions (F13): excluded names
// are neither seeds nor pulled back through edges; a retained item that
// requires an excluded dependency is a typed graph fault naming both.
func TestCloseExcludingPrunesAndDiagnosesRequiredExclusions(t *testing.T) {
	members, err := CloseExcluding([]string{"fixture-skill", "fixture-hook"}, []string{"fixture-hook"}, closureItems())
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, m := range members {
		names = append(names, m.Name)
	}
	if want := []string{"fixture-scan", "fixture-cli", "fixture-mcp", "fixture-skill"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("members = %v, want %v", names, want)
	}
	_, err = CloseExcluding([]string{"fixture-hook"}, []string{"fixture-cli"}, closureItems())
	var re *RequirementError
	var ge *requires.InstallModelError
	if !errors.As(err, &re) || !errors.As(err, &ge) || ge.Reason != requires.ReasonExcluded || !strings.Contains(err.Error(), "artifact fixture-hook") || !strings.Contains(err.Error(), "fixture-cli") {
		t.Fatalf("excluded required dependency: %v", err)
	}
}
