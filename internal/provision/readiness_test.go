package provision

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/darkquasar/patronus/internal/diff"
	"github.com/darkquasar/patronus/internal/manifest"
	"github.com/darkquasar/patronus/internal/pins"
	"github.com/darkquasar/patronus/internal/registry"
)

// readinessCatalog is an invented in-memory install-model catalogue: a skill
// requires an mcp artifact, which requires fixture-cli via brew and needs
// git; a hook requires the placed fixture-scan and needs git; fixture-cli
// (npm, brew, mise) requires fixture-scan (github, linux only).
func readinessCatalog(t *testing.T) *registry.InstallModelCatalog {
	t.Helper()
	art := func(name string, typ manifest.ArtifactType, requires, needs, suggests []string) registry.InstallModelArtifactEntry {
		return registry.InstallModelArtifactEntry{Manifest: &manifest.InstallModelArtifact{
			Artifact: manifest.Artifact{Meta: manifest.Meta{Family: manifest.FamilyArtifact, Name: name, Requires: requires}, Type: typ, Targets: []string{"claude", "codex"}},
			Needs:    needs, Suggests: suggests,
		}, Source: registry.Source{LocalDir: "/fixture/artifacts/" + name}}
	}
	set, err := pins.Mark(pins.PinSet{Encoding: pins.EncodingVersion, Origin: manifest.OriginGithub, Identity: "fixture-org/fixture-scan", Platforms: []string{"linux/amd64", "linux/arm64"}, Pins: []pins.Pin{
		{Platform: "linux/amd64", URL: "https://fixture.invalid/v1/fixture-scan-linux-amd64.tar.gz", Member: "fixture-scan", SHA256: "sha256:" + strings.Repeat("11", 32), Provenance: pins.Provenance{Method: pins.MethodChecksums, Ref: "v1.0.0", Retrieved: "2026-11-21"}},
		{Platform: "linux/arm64", URL: "https://fixture.invalid/v1/fixture-scan-linux-arm64.tar.gz", Member: "fixture-scan", SHA256: "sha256:" + strings.Repeat("22", 32), Provenance: pins.Provenance{Method: pins.MethodChecksums, Ref: "v1.0.0", Retrieved: "2026-11-21"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	cli := selectPackage()
	cli.Requires = []string{"package:fixture-scan"}
	cli.Suggests = []string{"docker"}
	cli.Usage = "run {package:fixture-cli:command} serve"
	cli.Uninstall = map[string]manifest.Advisory{manifest.OriginBrew: "brew uninstall fixture-cli"}
	scan := manifest.Package{
		Meta:      manifest.Meta{Family: manifest.FamilyPackage, Name: "fixture-scan", Version: "1.0.0"},
		From:      manifest.From{Github: &manifest.GithubOrigin{Repository: "fixture-org/fixture-scan", Release: "v1.0.0", Assets: map[string]string{"linux/amd64": "fixture-scan-linux-amd64.tar.gz", "linux/arm64": "fixture-scan-linux-arm64.tar.gz"}, Member: "fixture-scan", Pins: &set}},
		Platforms: []string{"linux"},
		Placement: &manifest.Placement{Mode: manifest.PlacementBinary},
		Commands:  []manifest.CommandExport{{Name: "fixture-scan"}},
	}
	return &registry.InstallModelCatalog{
		Catalog: registry.Catalog{Packages: []registry.PackageEntry{
			{Manifest: &cli, Source: registry.Source{LocalDir: "/fixture/packages/fixture-cli"}},
			{Manifest: &scan, Source: registry.Source{LocalDir: "/fixture/packages/fixture-scan"}},
		}},
		Artifacts: []registry.InstallModelArtifactEntry{
			art("fixture-mcp", manifest.TypeMcp, []string{"package:fixture-cli:brew"}, []string{"git"}, []string{"fixture-viewer"}),
			art("fixture-hook", manifest.TypeHook, []string{"package:fixture-scan"}, []string{"git"}, nil),
			art("fixture-skill", manifest.TypeSkill, []string{"artifact:fixture-mcp"}, nil, nil),
		},
	}
}

func readinessRequest(seeds ...string) Request {
	return Request{Target: "claude", Scope: ScopeProject, Platform: "linux/amd64", Seeds: seeds, Present: selectPresent("git", "npm", "brew", "mise", "docker", "fixture-viewer")}
}

func readinessItem(t *testing.T, plan *Plan, name string) Item {
	t.Helper()
	for _, it := range plan.Items {
		if it.Member.Name == name {
			return it
		}
	}
	t.Fatalf("plan lacks %s: %+v", name, plan.Items)
	return Item{}
}

// TestPrepareShowsEveryBlockedItem (IM-21, AC-08): the plan is complete; two
// independent items blocked by different absent needs are both visible with
// their reasons, and unaffected items are still listed.
func TestPrepareShowsEveryBlockedItem(t *testing.T) {
	req := readinessRequest("fixture-skill", "fixture-hook")
	req.Present = selectPresent("npm", "mise", "fixture-viewer") // git and brew absent
	plan, err := Prepare(readinessCatalog(t), req)
	if err != nil {
		t.Fatal(err)
	}
	if got := plan.Names(); !reflect.DeepEqual(got, []string{"fixture-scan", "fixture-cli", "fixture-mcp", "fixture-skill", "fixture-hook"}) {
		t.Fatalf("plan order = %v", got)
	}
	mcp, hook, cli, scan := readinessItem(t, plan, "fixture-mcp"), readinessItem(t, plan, "fixture-hook"), readinessItem(t, plan, "fixture-cli"), readinessItem(t, plan, "fixture-scan")
	if mcp.Blocked == nil || mcp.Blocked.Reason != diff.BlockNeed || !reflect.DeepEqual(mcp.Blocked.Tried, []string{"git"}) || !strings.Contains(mcp.Blocked.Detail, "git") {
		t.Fatalf("fixture-mcp block: %+v", mcp.Blocked)
	}
	if hook.Blocked == nil || hook.Blocked.Reason != diff.BlockNeed || !reflect.DeepEqual(hook.Blocked.Tried, []string{"git"}) {
		t.Fatalf("fixture-hook block: %+v", hook.Blocked)
	}
	// The explicit brew segment is kept although brew is absent: no silent
	// fallback, the implied need blocks the package instead.
	if cli.Blocked == nil || cli.Blocked.Reason != diff.BlockNeed || !reflect.DeepEqual(cli.Blocked.Tried, []string{"brew"}) || cli.Intent == nil || cli.Intent.Origin != manifest.OriginBrew || cli.Intent.Blocked != cli.Blocked {
		t.Fatalf("fixture-cli block: %+v intent %+v", cli.Blocked, cli.Intent)
	}
	if scan.Blocked != nil || readinessItem(t, plan, "fixture-skill").Blocked != nil {
		t.Fatalf("unaffected items blocked: %+v %+v", scan.Blocked, readinessItem(t, plan, "fixture-skill").Blocked)
	}
	if got := plan.Blocked(); len(got) != 3 {
		t.Fatalf("Blocked() = %d items, want 3", len(got))
	}
	for _, b := range plan.Blocked() {
		if err := b.Blocked.Validate(); err != nil {
			t.Fatalf("invalid block shape: %v", err)
		}
	}
}

// TestPrepareSuggestionsWarnAndNeverBlock (IM-21, IM-30, AC-08): an absent
// suggestion is reported as a warning naming the tool; the item stays
// unblocked.
func TestPrepareSuggestionsWarnAndNeverBlock(t *testing.T) {
	req := readinessRequest("fixture-skill")
	req.Present = selectPresent("git", "npm", "brew", "mise") // docker and fixture-viewer absent
	plan, err := Prepare(readinessCatalog(t), req)
	if err != nil {
		t.Fatal(err)
	}
	for name, tool := range map[string]string{"fixture-mcp": "fixture-viewer", "fixture-cli": "docker"} {
		it := readinessItem(t, plan, name)
		if it.Blocked != nil {
			t.Fatalf("%s blocked by a suggestion: %+v", name, it.Blocked)
		}
		if !hasWarning(it.Warnings, tool) || !hasWarning(plan.Warnings, tool) {
			t.Fatalf("%s: absent suggestion %s not reported: %v / %v", name, tool, it.Warnings, plan.Warnings)
		}
	}
	if len(plan.Blocked()) != 0 {
		t.Fatalf("plan blocked: %+v", plan.Blocked())
	}
}

func hasWarning(ws []string, sub string) bool {
	for _, w := range ws {
		if strings.Contains(w, sub) {
			return true
		}
	}
	return false
}

// TestPrepareOriginAndPlatformBlocks (IM-24, IM-10): no usable origin blocks
// the package naming the origins tried; a host outside the declared
// platforms blocks with the platforms; the plan is still returned.
func TestPrepareOriginAndPlatformBlocks(t *testing.T) {
	req := readinessRequest("fixture-cli")
	req.Present = selectPresent("git") // every manager absent
	plan, err := Prepare(readinessCatalog(t), req)
	if err != nil {
		t.Fatal(err)
	}
	cli := readinessItem(t, plan, "fixture-cli")
	if cli.Blocked == nil || cli.Blocked.Reason != diff.BlockOrigin || !reflect.DeepEqual(cli.Blocked.Tried, []string{"npm", "brew", "mise"}) || cli.Intent == nil || cli.Intent.Origin != "" {
		t.Fatalf("no usable origin: %+v %+v", cli.Blocked, cli.Intent)
	}
	req = readinessRequest("fixture-hook")
	req.Platform = "windows/amd64"
	plan, err = Prepare(readinessCatalog(t), req)
	if err != nil {
		t.Fatal(err)
	}
	scan := readinessItem(t, plan, "fixture-scan")
	if scan.Blocked == nil || scan.Blocked.Reason != diff.BlockPlatform || !reflect.DeepEqual(scan.Blocked.Tried, []string{"linux"}) || scan.Intent.Platform != "windows/amd64" {
		t.Fatalf("platform block: %+v %+v", scan.Blocked, scan.Intent)
	}
}

// TestPrepareConflictIsAPlanError (IM-25): disagreeing explicit choices are
// a plan error naming both owners, never a silently chosen origin.
func TestPrepareConflictIsAPlanError(t *testing.T) {
	cat := readinessCatalog(t)
	cat.Artifacts[1].Manifest.Requires = []string{"package:fixture-scan", "package:fixture-cli:mise"}
	_, err := Prepare(cat, readinessRequest("fixture-skill", "fixture-hook"))
	var se *SelectionError
	if !errors.As(err, &se) || se.Reason != ReasonConflict || !strings.Contains(err.Error(), "artifact fixture-mcp") || !strings.Contains(err.Error(), "artifact fixture-hook") {
		t.Fatalf("segment conflict: %v", err)
	}
	req := readinessRequest("fixture-skill")
	req.Choices = []Choice{{Package: "fixture-cli", Origin: manifest.OriginUv, Level: LevelCLI, Owner: "--origin fixture-cli=uv"}}
	if _, err := Prepare(readinessCatalog(t), req); err == nil || !strings.Contains(err.Error(), "does not declare") {
		t.Fatalf("undeclared cli origin: %v", err)
	}
}

// TestPreparePackageIntentCarriesProvenance (IM-26, AC-03, AC-09): the
// package intent names the selected origin, its reference and symbolic
// pending command materializations; the overridden choice and a switch are
// reported; the chosen level and owner are kept for the plan.
func TestPreparePackageIntentCarriesProvenance(t *testing.T) {
	req := readinessRequest("fixture-skill")
	req.Choices = []Choice{{Package: "fixture-cli", Origin: manifest.OriginMise, Level: LevelProfile, Owner: "profile fixture-core"}}
	req.Recorded = map[string]string{"fixture-cli": manifest.OriginNpm}
	plan, err := Prepare(readinessCatalog(t), req)
	if err != nil {
		t.Fatal(err)
	}
	cli := readinessItem(t, plan, "fixture-cli")
	if cli.Selection == nil || cli.Selection.Origin != manifest.OriginMise || !cli.Selection.Switch || len(cli.Selection.Overridden) != 1 || cli.Selection.Overridden[0].Owner != "artifact fixture-mcp" {
		t.Fatalf("selection: %+v", cli.Selection)
	}
	if cli.Chosen.Level != LevelProfile || cli.Chosen.Owner != "profile fixture-core" {
		t.Fatalf("chosen provenance: %+v", cli.Chosen)
	}
	in := cli.Intent
	if in.Package != "fixture-cli" || in.Origin != manifest.OriginMise || in.Reference != "fixture-cli@1.0.0" || in.Placement != "" || !in.Pending || in.Platform != "linux/amd64" {
		t.Fatalf("intent: %+v", in)
	}
	if len(in.Commands) != 1 || !in.Commands[0].Pending || in.Commands[0].String() != "{package:fixture-cli:command}" {
		t.Fatalf("commands: %+v", in.Commands)
	}
	if len(in.Advisories) != 1 || in.Advisories[0].Kind != diff.AdvisoryUsage {
		t.Fatalf("advisories for a non-brew selection: %+v", in.Advisories)
	}
	if !hasWarning(cli.Warnings, "overrid") || !hasWarning(cli.Warnings, "artifact fixture-mcp") || !hasWarning(cli.Warnings, "switch") {
		t.Fatalf("overridden choice and switch not named: %v", cli.Warnings)
	}
	scan := readinessItem(t, plan, "fixture-scan")
	if scan.Intent.Placement != manifest.PlacementBinary || scan.Intent.Reference != "fixture-org/fixture-scan@v1.0.0" || scan.Chosen.Level != LevelAuthor {
		t.Fatalf("placed intent: %+v chosen %+v", scan.Intent, scan.Chosen)
	}
	brew := readinessRequest("fixture-skill")
	plan, err = Prepare(readinessCatalog(t), brew)
	if err != nil {
		t.Fatal(err)
	}
	if adv := readinessItem(t, plan, "fixture-cli").Intent.Advisories; len(adv) != 2 || adv[1].Kind != diff.AdvisoryUninstall || adv[1].Text != "brew uninstall fixture-cli" {
		t.Fatalf("brew uninstall advisory: %+v", adv)
	}
}

// TestPrepareLocksAndCrossScopeEffects (IM-20, AC-10, cross-scope
// dependents): the closure carries the package and the artifact into the lock
// selection data (origin, reference and the host platform's pin digest for a
// placed package), and a local artifact whose dependency is machine-wide
// shows the global package effect, the dependent registration and the local
// artifact effect explicitly; an installed package shows registration on the
// existing package rather than a new install.
func TestPrepareLocksAndCrossScopeEffects(t *testing.T) {
	plan, err := Prepare(readinessCatalog(t), readinessRequest("fixture-hook"))
	if err != nil {
		t.Fatal(err)
	}
	wantLock := []LockSelection{
		{Name: "fixture-scan", Family: manifest.FamilyPackage, Source: "registry", Origin: manifest.OriginGithub, Reference: "fixture-org/fixture-scan@v1.0.0", PinDigest: "sha256:" + strings.Repeat("11", 32)},
		{Name: "fixture-hook", Family: manifest.FamilyArtifact, Source: "registry"},
	}
	if !reflect.DeepEqual(plan.Lock, wantLock) {
		t.Fatalf("lock selection = %+v, want %+v", plan.Lock, wantLock)
	}
	wantEffects := []Effect{
		{Scope: ScopeGlobal, Family: manifest.FamilyPackage, Name: "fixture-scan", Action: EffectInstall},
		{Scope: ScopeGlobal, Family: manifest.FamilyPackage, Name: "fixture-scan", Action: EffectRegisterDependent, Dependent: "fixture-hook"},
		{Scope: ScopeProject, Family: manifest.FamilyArtifact, Name: "fixture-hook", Action: EffectInstall},
	}
	if !reflect.DeepEqual(plan.Effects, wantEffects) {
		t.Fatalf("effects = %+v, want %+v", plan.Effects, wantEffects)
	}
	req := readinessRequest("fixture-hook")
	req.Recorded = map[string]string{"fixture-scan": manifest.OriginGithub}
	plan, err = Prepare(readinessCatalog(t), req)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Effects[0].Action != EffectExisting || plan.Effects[1].Action != EffectRegisterDependent {
		t.Fatalf("existing package effects = %+v", plan.Effects)
	}
	for _, e := range plan.Effects {
		if e.Scope == "" || e.Name == "" || e.Action == "" {
			t.Fatalf("incomplete effect: %+v", e)
		}
	}
}

// TestPrepareFailsOnGraphFaults: a closure fault is a plan error, so no plan
// is produced over an unsound graph.
func TestPrepareFailsOnGraphFaults(t *testing.T) {
	if _, err := Prepare(readinessCatalog(t), readinessRequest("fixture-nope")); err == nil || !strings.Contains(err.Error(), "fixture-nope") {
		t.Fatalf("unknown seed: %v", err)
	}
}
