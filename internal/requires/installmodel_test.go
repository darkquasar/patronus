package requires

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/darkquasar/patronus/internal/manifest"
)

// installModelItems adapts an invented catalogue map to the lookup.
func installModelItems(m map[string]InstallModelItem) InstallModelLookup {
	return func(name string) (InstallModelItem, bool) {
		it, ok := m[name]
		return it, ok
	}
}

func fixtureInstallModelGraph() map[string]InstallModelItem {
	return map[string]InstallModelItem{
		"fixture-skill": {Family: manifest.FamilyArtifact, Source: "artifacts/skills/fixture-skill", Requires: []string{"artifact:fixture-mcp"}},
		"fixture-mcp":   {Family: manifest.FamilyArtifact, Source: "artifacts/mcp/fixture-mcp", Requires: []string{"package:fixture-cli:brew"}},
		"fixture-hook":  {Family: manifest.FamilyArtifact, Source: "artifacts/hooks/fixture-hook", Requires: []string{"package:fixture-scan", "package:fixture-cli"}},
		"fixture-cli":   {Family: manifest.FamilyPackage, Source: "packages/fixture-cli", Origins: []string{"npm", "brew"}, Requires: []string{"package:fixture-scan"}},
		"fixture-scan":  {Family: manifest.FamilyPackage, Source: "packages/fixture-scan", Origins: []string{"github"}},
		"fixture-lone":  {Family: manifest.FamilyArtifact, Source: "artifacts/skills/fixture-lone"},
	}
}

// TestExpandInstallModelOrdersDependenciesFirst: the closure strips family
// and segment for the lookup, orders dependency before dependent, keeps seed
// order otherwise and dedupes an item reached twice.
func TestExpandInstallModelOrdersDependenciesFirst(t *testing.T) {
	got, err := ExpandInstallModel([]string{"fixture-skill", "fixture-hook", "fixture-lone"}, installModelItems(fixtureInstallModelGraph()))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"fixture-scan", "fixture-cli", "fixture-mcp", "fixture-skill", "fixture-hook", "fixture-lone"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("closure order = %v, want %v", got, want)
	}
	again, _ := ExpandInstallModel([]string{"fixture-skill", "fixture-hook", "fixture-lone"}, installModelItems(fixtureInstallModelGraph()))
	if !reflect.DeepEqual(again, want) {
		t.Fatalf("closure is not deterministic: %v vs %v", again, want)
	}
}

// TestExpandInstallModelRejectsUnknownSeed: a seed absent from the catalogue
// is a typed error, not a silent pass-through.
func TestExpandInstallModelRejectsUnknownSeed(t *testing.T) {
	_, err := ExpandInstallModel([]string{"fixture-skill", "fixture-missing"}, installModelItems(fixtureInstallModelGraph()))
	var ge *InstallModelError
	if !errors.As(err, &ge) || ge.Reason != ReasonUnknown || ge.Item != "fixture-missing" {
		t.Fatalf("unknown seed: %v", err)
	}
}

// TestValidateInstallModelErrors: dangling edges, cycles, family mismatches,
// undeclared installer segments and unqualified references each fail with a
// typed error carrying the declaring item and its source label.
func TestValidateInstallModelErrors(t *testing.T) {
	cases := map[string]struct {
		edit   func(map[string]InstallModelItem)
		reason string
		item   string
		want   []string
	}{
		"dangling": {func(m map[string]InstallModelItem) {
			it := m["fixture-hook"]
			it.Requires = []string{"package:fixture-gone"}
			m["fixture-hook"] = it
		}, ReasonDangling, "fixture-hook", []string{"fixture-gone", "artifacts/hooks/fixture-hook"}},
		"cycle": {func(m map[string]InstallModelItem) {
			it := m["fixture-scan"]
			it.Requires = []string{"artifact:fixture-skill"}
			m["fixture-scan"] = it
		}, ReasonCycle, "fixture-mcp", []string{"fixture-cli -> fixture-scan -> fixture-skill -> fixture-mcp -> fixture-cli", "artifacts/mcp/fixture-mcp"}},
		"family-mismatch": {func(m map[string]InstallModelItem) {
			it := m["fixture-hook"]
			it.Requires = []string{"artifact:fixture-cli"}
			m["fixture-hook"] = it
		}, ReasonFamily, "fixture-hook", []string{"artifact:fixture-cli", "is a package", "artifacts/hooks/fixture-hook"}},
		"undeclared-segment": {func(m map[string]InstallModelItem) {
			it := m["fixture-mcp"]
			it.Requires = []string{"package:fixture-cli:mise"}
			m["fixture-mcp"] = it
		}, ReasonOrigin, "fixture-mcp", []string{"mise", "npm, brew", "artifacts/mcp/fixture-mcp"}},
		"segment-on-artifact": {func(m map[string]InstallModelItem) {
			it := m["fixture-skill"]
			it.Requires = []string{"artifact:fixture-mcp:brew"}
			m["fixture-skill"] = it
		}, ReasonInvalid, "fixture-skill", []string{"artifact:fixture-mcp:brew", "artifacts/skills/fixture-skill"}},
		"unqualified": {func(m map[string]InstallModelItem) {
			it := m["fixture-skill"]
			it.Requires = []string{"fixture-mcp"}
			m["fixture-skill"] = it
		}, ReasonInvalid, "fixture-skill", []string{`"fixture-mcp"`}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			graph := fixtureInstallModelGraph()
			tc.edit(graph)
			names := make([]string, 0, len(graph))
			for n := range graph {
				names = append(names, n)
			}
			err := ValidateInstallModel(names, installModelItems(graph))
			var ge *InstallModelError
			if !errors.As(err, &ge) {
				t.Fatalf("want InstallModelError, got %v", err)
			}
			if ge.Reason != tc.reason || ge.Item != tc.item {
				t.Fatalf("got reason %q item %q, want %q %q: %v", ge.Reason, ge.Item, tc.reason, tc.item, err)
			}
			for _, w := range tc.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("message lacks %q: %s", w, err)
				}
			}
			// The same faults surface through the closure, so a plan never
			// proceeds over a graph that validation would reject.
			if _, err := ExpandInstallModel([]string{tc.item}, installModelItems(graph)); err == nil {
				t.Fatalf("ExpandInstallModel accepted a graph ValidateInstallModel rejects")
			}
		})
	}
	if err := ValidateInstallModel([]string{"fixture-skill", "fixture-mcp", "fixture-hook", "fixture-cli", "fixture-scan", "fixture-lone"}, installModelItems(fixtureInstallModelGraph())); err != nil {
		t.Fatalf("sound graph rejected: %v", err)
	}
}

// TestLegacyExpandAndValidateUnchanged: the legacy entrypoints keep their
// bare-name behaviour beside the install-model ones.
func TestLegacyExpandAndValidateUnchanged(t *testing.T) {
	deps := mapDeps(map[string][]string{"a": {"b"}, "b": nil})
	if got := Expand([]string{"a", "zzz"}, deps); !reflect.DeepEqual(got, []string{"b", "a", "zzz"}) {
		t.Fatalf("legacy Expand changed: %v", got)
	}
	if err := Validate([]string{"a", "b"}, deps); err != nil {
		t.Fatalf("legacy Validate changed: %v", err)
	}
}

// TestExpandInstallModelExcludingDiagnosesRequiredExclusion (F13): an excluded
// name is dropped from the seeds and never reached through an edge; an edge
// from a retained item to an excluded one is a typed fault.
func TestExpandInstallModelExcludingDiagnosesRequiredExclusion(t *testing.T) {
	items := installModelItems(fixtureInstallModelGraph())
	got, err := ExpandInstallModelExcluding([]string{"fixture-skill", "fixture-lone"}, []string{"fixture-lone"}, items)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"fixture-scan", "fixture-cli", "fixture-mcp", "fixture-skill"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("closure = %v, want %v", got, want)
	}
	_, err = ExpandInstallModelExcluding([]string{"fixture-skill"}, []string{"fixture-scan"}, items)
	var ge *InstallModelError
	if !errors.As(err, &ge) || ge.Reason != ReasonExcluded || ge.Item != "fixture-cli" || !strings.Contains(err.Error(), "fixture-scan") || !strings.Contains(err.Error(), "exclud") {
		t.Fatalf("excluded dependency fault = %v", err)
	}
}
