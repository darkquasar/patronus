package provision

import (
	"context"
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
		Packages: []registry.PackageEntry{
			{Manifest: &cli, Source: registry.Source{LocalDir: "/fixture/packages/fixture-cli"}},
			{Manifest: &scan, Source: registry.Source{LocalDir: "/fixture/packages/fixture-scan"}},
		},
		Artifacts: []registry.InstallModelArtifactEntry{
			art("fixture-mcp", manifest.TypeMcp, []string{"package:fixture-cli:brew"}, []string{"git"}, []string{"fixture-viewer"}),
			art("fixture-hook", manifest.TypeHook, []string{"package:fixture-scan"}, []string{"git"}, nil),
			art("fixture-skill", manifest.TypeSkill, []string{"artifact:fixture-mcp"}, nil, nil),
		},
	}
}

func boolPtr(b bool) *bool { return &b }

func readinessRequest(seeds ...string) Request {
	return Request{Target: "claude", Scope: ScopeProject, Platform: "linux/amd64", Seeds: seeds, Present: selectPresent("git", "npm", "brew", "mise", "docker", "fixture-viewer"), GlobalWritable: boolPtr(true)}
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
	if in.Package != "fixture-cli" || in.Origin != manifest.OriginMise || in.Reference != "fixture-cli@1.0.0" || in.Placement != "" || in.Pending || in.Platform != "linux/amd64" {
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
		{Scope: ScopeGlobal, Family: manifest.FamilyPackage, Name: "fixture-scan", Action: EffectInstall, Origin: manifest.OriginGithub},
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

// TestPrepareRequiresConcreteHostFacts (F10, IM-21): an actionable plan needs
// the host facts it reasons from. A request without a presence probe, a
// concrete host platform or an explicit answer about machine-wide write
// permission is refused; an answer of "not writable" keeps the plan visible
// but blocks every machine-wide package effect with a typed block.
func TestPrepareRequiresConcreteHostFacts(t *testing.T) {
	cases := map[string]func(r *Request){
		"presence": func(r *Request) { r.Present = nil },
		"platform": func(r *Request) { r.Platform = "" },
		"writable": func(r *Request) { r.GlobalWritable = nil },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			req := readinessRequest("fixture-hook")
			mutate(&req)
			_, err := Prepare(readinessCatalog(t), req)
			var re *RequestError
			if !errors.As(err, &re) || !strings.Contains(err.Error(), name) {
				t.Fatalf("Prepare without %s = %v, want RequestError naming it", name, err)
			}
		})
	}
	req := readinessRequest("fixture-hook")
	req.GlobalWritable = boolPtr(false)
	plan, err := Prepare(readinessCatalog(t), req)
	if err != nil {
		t.Fatal(err)
	}
	scan := readinessItem(t, plan, "fixture-scan")
	if scan.Blocked == nil || scan.Blocked.Reason != diff.BlockOwnership || !strings.Contains(scan.Blocked.Detail, "writable") || scan.Intent.Blocked != scan.Blocked {
		t.Fatalf("unwritable global destination did not block the package: %+v", scan.Blocked)
	}
	if err := scan.Blocked.Validate(); err != nil {
		t.Fatal(err)
	}
	if readinessItem(t, plan, "fixture-hook").Blocked != nil {
		t.Fatalf("project-scope artifact blocked by the global permission: %+v", readinessItem(t, plan, "fixture-hook").Blocked)
	}
}

// TestPrepareRejectsChoicesOutsideThePlan (F11, IM-25): an explicit
// command-line choice that names a package the plan does not contain, or an
// item that is not a package, is a selection error, never silently ignored.
func TestPrepareRejectsChoicesOutsideThePlan(t *testing.T) {
	req := readinessRequest("fixture-hook") // closure: fixture-scan, fixture-hook
	req.Choices = []Choice{{Package: "fixture-cli", Origin: manifest.OriginBrew, Level: LevelCLI, Owner: "--origin fixture-cli=brew"}}
	_, err := Prepare(readinessCatalog(t), req)
	var se *SelectionError
	if !errors.As(err, &se) || se.Reason != ReasonUnmatched || !strings.Contains(err.Error(), "fixture-cli") || !strings.Contains(err.Error(), "--origin fixture-cli=brew") {
		t.Fatalf("unmatched cli choice: %v", err)
	}
	req.Choices = []Choice{{Package: "fixture-hook", Origin: manifest.OriginBrew, Level: LevelCLI, Owner: "--origin fixture-hook=brew"}}
	if _, err := Prepare(readinessCatalog(t), req); !errors.As(err, &se) || se.Reason != ReasonUnmatched || !strings.Contains(err.Error(), "fixture-hook") {
		t.Fatalf("choice naming an artifact: %v", err)
	}
}

// TestPrepareHonoursProfileExclusions (F13): names a profile subtracted with
// `without` are never pulled back by dependency expansion; a retained item
// whose required dependency was excluded is diagnosed naming both.
func TestPrepareHonoursProfileExclusions(t *testing.T) {
	req := readinessRequest("fixture-hook")
	req.Excluded = []string{"fixture-cli"} // nothing retained requires it
	plan, err := Prepare(readinessCatalog(t), req)
	if err != nil {
		t.Fatal(err)
	}
	if got := plan.Names(); !reflect.DeepEqual(got, []string{"fixture-scan", "fixture-hook"}) {
		t.Fatalf("plan = %v", got)
	}
	req.Excluded = []string{"fixture-scan"} // fixture-hook requires it
	_, err = Prepare(readinessCatalog(t), req)
	var re *RequirementError
	if !errors.As(err, &re) || !strings.Contains(err.Error(), "fixture-hook") || !strings.Contains(err.Error(), "fixture-scan") || !strings.Contains(err.Error(), "exclud") {
		t.Fatalf("excluded required dependency: %v", err)
	}
}

// TestPrepareCarriesLockSourceThroughClosure (F14, IM-33): the exact lock
// source of a sourced item travels from profile resolution through the
// closure into the lock selection; catalogue items keep "registry".
func TestPrepareCarriesLockSourceThroughClosure(t *testing.T) {
	req := readinessRequest("fixture-hook")
	req.Sources = map[string]string{"fixture-hook": "file:/invented/fixture-hook"}
	plan, err := Prepare(readinessCatalog(t), req)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, ls := range plan.Lock {
		got[ls.Name] = ls.Source
	}
	if want := map[string]string{"fixture-scan": "registry", "fixture-hook": "file:/invented/fixture-hook"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("lock sources = %v, want %v", got, want)
	}
}

// TestPlanReferenceMatchesDelegatedObservation (F15, IM-13, IM-33): for every
// delegated manager the reference the plan and lock render is the reference
// the adapter executes, observes and records, so T5-T7 compare them directly.
func TestPlanReferenceMatchesDelegatedObservation(t *testing.T) {
	for _, tc := range delegatedCases() {
		t.Run(tc.origin, func(t *testing.T) {
			pkg := delegatedPackage()
			cat := &registry.InstallModelCatalog{Packages: []registry.PackageEntry{{Manifest: &pkg}}}
			req := Request{Target: "claude", Scope: ScopeProject, Platform: "linux/arm64", Seeds: []string{pkg.Name}, Present: func(string) bool { return true }, GlobalWritable: boolPtr(true),
				Choices: []Choice{{Package: pkg.Name, Origin: tc.origin, Level: LevelCLI, Owner: "--origin"}}}
			plan, err := Prepare(cat, req)
			if err != nil {
				t.Fatal(err)
			}
			rec := newDelegatedRecorder()
			tc.script(t, rec)
			acq, err := (&DelegatedObtainer{Runner: rec, FS: tc.fs}).Obtain(context.Background(), delegatedRequest(tc.origin, true))
			if err != nil {
				t.Fatal(err)
			}
			it := readinessItem(t, plan, pkg.Name)
			if it.Intent.Reference != acq.Observation.Reference || plan.Lock[0].Reference != acq.Observation.Reference {
				t.Fatalf("plan %q / lock %q differ from the observed reference %q", it.Intent.Reference, plan.Lock[0].Reference, acq.Observation.Reference)
			}
		})
	}
}

// TestPrepareDerivesPlacementAndSwitchEffectsFromChosenOrigin (F16, IM-26):
// placement and pending classification follow the origin actually chosen, so
// choosing a manager on a github/brew package yields no placement intent; a
// confirmed switch candidate shows the old origin's removal and the new
// origin's install as distinct effects instead of "existing".
func TestPrepareDerivesPlacementAndSwitchEffectsFromChosenOrigin(t *testing.T) {
	cat := readinessCatalog(t)
	scan := cat.FindPackage("fixture-scan").Manifest
	scan.From.Brew = &manifest.BrewOrigin{Formula: "fixture-scan"}
	scan.Prefer = []string{manifest.OriginGithub, manifest.OriginBrew}
	req := readinessRequest("fixture-hook")
	req.Choices = []Choice{{Package: "fixture-scan", Origin: manifest.OriginBrew, Level: LevelCLI, Owner: "--origin fixture-scan=brew"}}
	plan, err := Prepare(cat, req)
	if err != nil {
		t.Fatal(err)
	}
	in := readinessItem(t, plan, "fixture-scan").Intent
	if in.Origin != manifest.OriginBrew || in.Placement != "" || in.Pending || in.Reference != "fixture-scan" {
		t.Fatalf("brew choice on a github/brew package: %+v", in)
	}
	if ls := plan.Lock[0]; ls.Origin != manifest.OriginBrew || ls.PinDigest != "" {
		t.Fatalf("lock for the brew choice: %+v", ls)
	}
	req.Choices = nil
	plan, err = Prepare(cat, req)
	if err != nil {
		t.Fatal(err)
	}
	if in := readinessItem(t, plan, "fixture-scan").Intent; in.Origin != manifest.OriginGithub || in.Placement != manifest.PlacementBinary || !in.Pending {
		t.Fatalf("github author order: %+v", in)
	}

	sw := readinessRequest("fixture-skill")
	sw.Recorded = map[string]string{"fixture-cli": manifest.OriginNpm}
	sw.Choices = []Choice{{Package: "fixture-cli", Origin: manifest.OriginMise, Level: LevelProfile, Owner: "profile fixture-core"}}
	plan, err = Prepare(readinessCatalog(t), sw)
	if err != nil {
		t.Fatal(err)
	}
	var cli []Effect
	for _, e := range plan.Effects {
		if e.Name == "fixture-cli" && e.Action != EffectRegisterDependent {
			cli = append(cli, e)
		}
	}
	want := []Effect{
		{Scope: ScopeGlobal, Family: manifest.FamilyPackage, Name: "fixture-cli", Action: EffectSwitchRemove, Origin: manifest.OriginNpm},
		{Scope: ScopeGlobal, Family: manifest.FamilyPackage, Name: "fixture-cli", Action: EffectSwitchInstall, Origin: manifest.OriginMise},
	}
	if !reflect.DeepEqual(cli, want) {
		t.Fatalf("switch effects = %+v, want %+v", cli, want)
	}
	if sel := readinessItem(t, plan, "fixture-cli").Selection; sel.Recorded != manifest.OriginNpm {
		t.Fatalf("selection does not carry the recorded origin: %+v", sel)
	}
}

// readinessAttestedCatalog is readinessCatalog with fixture-scan declaring a
// publisher attestation at the given requirement ("" leaves it omitted) and
// every pin carrying a bundle locator, marked through pins.Mark.
func readinessAttestedCatalog(t *testing.T, requirement string) *registry.InstallModelCatalog {
	t.Helper()
	cat := readinessCatalog(t)
	scan := cat.FindPackage("fixture-scan").Manifest
	g := scan.From.Github
	g.Attestations = &pins.AttestationDeclaration{Declared: true, Repository: g.Repository, Workflow: ".github/workflows/release.yml", Requirement: requirement}
	set := *g.Pins
	set.Pins = append([]pins.Pin(nil), set.Pins...)
	for i := range set.Pins {
		set.Pins[i].Attestation = &pins.Attestation{BundleURL: set.Pins[i].URL + ".sigstore.json", BundleSHA256: "sha256:" + strings.Repeat("33", 32), Format: "application/vnd.dev.sigstore.bundle.v0.3+json", Repository: g.Repository, Workflow: ".github/workflows/release.yml"}
	}
	set.Attestations = &pins.AttestationDeclaration{Declared: true, Repository: g.Repository, Workflow: ".github/workflows/release.yml", Requirement: g.Attestations.EffectiveRequirement()}
	marked, err := pins.Mark(set)
	if err != nil {
		t.Fatal(err)
	}
	g.Pins = &marked
	return cat
}

// TestPrepareRequiredAttestationNeedsGh (T2b slice 1, IM-18, IM-22, AC-06): a
// required attestation implies gh as a need; with gh absent the item is
// blocked at preflight with BlockNeed naming gh, so nothing is ever fetched
// for it; with gh present the item is unblocked and still lists the need.
func TestPrepareRequiredAttestationNeedsGh(t *testing.T) {
	cat := readinessAttestedCatalog(t, pins.RequirementRequired)
	req := readinessRequest("fixture-hook")
	plan, err := Prepare(cat, req) // readinessRequest's presence probe has no gh
	if err != nil {
		t.Fatal(err)
	}
	scan := readinessItem(t, plan, "fixture-scan")
	if scan.Blocked == nil || scan.Blocked.Reason != diff.BlockNeed || !reflect.DeepEqual(scan.Blocked.Tried, []string{manifest.AttestationTool}) || !strings.Contains(scan.Blocked.Detail, "gh") {
		t.Fatalf("required attestation without gh not blocked as a missing need: %+v", scan.Blocked)
	}
	if !reflect.DeepEqual(scan.Needs, []string{manifest.AttestationTool}) || scan.Attestation != pins.RequirementRequired {
		t.Fatalf("needs = %v attestation = %q", scan.Needs, scan.Attestation)
	}
	if scan.Intent == nil || scan.Intent.Blocked != scan.Blocked {
		t.Fatalf("intent does not carry the block: %+v", scan.Intent)
	}
	if hasWarning(plan.Warnings, "digest verification alone") {
		t.Fatalf("a required attestation must block, never warn about digest-only placement: %v", plan.Warnings)
	}
	req.Present = selectPresent("git", "npm", "brew", "mise", "docker", "fixture-viewer", "gh")
	plan, err = Prepare(cat, req)
	if err != nil {
		t.Fatal(err)
	}
	if scan := readinessItem(t, plan, "fixture-scan"); scan.Blocked != nil || !reflect.DeepEqual(scan.Needs, []string{manifest.AttestationTool}) {
		t.Fatalf("with gh present: blocked %+v needs %v", scan.Blocked, scan.Needs)
	}
}

// TestPrepareOptionalAttestationSuggestsGhWithTailoredWarning (T2b slices 2
// and 5, IM-18, IM-22): an optional attestation, explicit or omitted, implies
// gh as a suggestion; with gh absent the item is not blocked and the plan
// carries the tailored warning naming the package and digest-only placement;
// with gh present there is no warning.
func TestPrepareOptionalAttestationSuggestsGhWithTailoredWarning(t *testing.T) {
	for name, requirement := range map[string]string{"explicit optional": pins.RequirementOptional, "omitted requirement": ""} {
		t.Run(name, func(t *testing.T) {
			cat := readinessAttestedCatalog(t, requirement)
			plan, err := Prepare(cat, readinessRequest("fixture-hook"))
			if err != nil {
				t.Fatal(err)
			}
			scan := readinessItem(t, plan, "fixture-scan")
			if scan.Blocked != nil {
				t.Fatalf("optional attestation blocked: %+v", scan.Blocked)
			}
			if len(scan.Needs) != 0 || !reflect.DeepEqual(scan.Suggests, []string{manifest.AttestationTool}) || scan.Attestation != pins.RequirementOptional {
				t.Fatalf("needs = %v suggests = %v attestation = %q", scan.Needs, scan.Suggests, scan.Attestation)
			}
			want := "attestation for fixture-scan will not be verified: gh is absent; installing on digest verification alone"
			if !hasWarning(scan.Warnings, want) || !hasWarning(plan.Warnings, want) {
				t.Fatalf("tailored warning missing: item %v plan %v", scan.Warnings, plan.Warnings)
			}
			if hasWarning(scan.Warnings, "advisory, never blocks") {
				t.Fatalf("generic suggestion text duplicated the tailored warning: %v", scan.Warnings)
			}
			req := readinessRequest("fixture-hook")
			req.Present = selectPresent("git", "npm", "brew", "mise", "docker", "fixture-viewer", "gh")
			plan, err = Prepare(cat, req)
			if err != nil {
				t.Fatal(err)
			}
			if scan := readinessItem(t, plan, "fixture-scan"); scan.Blocked != nil || hasWarning(scan.Warnings, "gh") {
				t.Fatalf("with gh present: blocked %+v warnings %v", scan.Blocked, scan.Warnings)
			}
		})
	}
}
