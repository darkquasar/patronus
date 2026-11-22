package pinauthoring

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/darkquasar/patronus/internal/manifest"
	"github.com/darkquasar/patronus/internal/pinauthoring/fixture"
	"github.com/darkquasar/patronus/internal/pins"
	"github.com/darkquasar/patronus/internal/provision"
)

var fixtureNow = time.Date(2026, 11, 21, 10, 30, 0, 0, time.UTC)

func fixtureOptions(g *fixture.GitHub, root, pkg string, deploy bool) Options {
	return Options{
		CatalogRoot: root,
		Package:     pkg,
		Deploy:      deploy,
		Transport:   g.Transport,
		Now:         func() time.Time { return fixtureNow },
		Endpoints:   Endpoints{API: g.URL(), Web: g.URL(), Raw: g.URL()},
	}
}

func fixtureDecode(t *testing.T, root, name string) *manifest.Package {
	t.Helper()
	pkg, err := manifest.DecodePackage(fixture.Manifest(t, root, name))
	if err != nil {
		t.Fatalf("decode %s: %v", name, err)
	}
	return pkg
}

func TestRunPreviewResolvesEveryPlatformAndWritesNothing(t *testing.T) {
	g := fixture.New(t)
	assets := fixture.Standard(t, g)
	root := fixture.CatalogCopy(t)
	before := fixture.Manifest(t, root, "fixture-cli")
	var out bytes.Buffer
	if err := Run(context.Background(), fixtureOptions(g, root, "fixture-cli", false), &out); err != nil {
		t.Fatalf("preview: %v\n%s", err, out.String())
	}
	if after := fixture.Manifest(t, root, "fixture-cli"); !bytes.Equal(before, after) {
		t.Fatal("preview wrote the manifest")
	}
	text := out.String()
	for _, want := range []string{"+    pins:", "linux/amd64", "darwin/arm64", "windows/amd64", "method: checksums", "method: release-metadata", "method: computed", "--deploy", "warning", "attestation"} {
		if !strings.Contains(text, want) {
			t.Errorf("preview output lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, fixture.Digest(assets["linux/amd64"])) == false {
		t.Errorf("preview lacks the resolved linux digest:\n%s", text)
	}
	if pkg := fixtureDecode(t, root, "fixture-cli"); pkg.From.Github.Pins != nil {
		t.Fatal("preview left pins in the manifest")
	}
}

func TestRunDeployWritesMarkedPinsWithProvenance(t *testing.T) {
	g := fixture.New(t)
	assets := fixture.Standard(t, g)
	root := fixture.CatalogCopy(t)
	var out bytes.Buffer
	if err := Run(context.Background(), fixtureOptions(g, root, "fixture-cli", true), &out); err != nil {
		t.Fatalf("deploy: %v\n%s", err, out.String())
	}
	pkg := fixtureDecode(t, root, "fixture-cli")
	if err := pkg.ValidatePublished(); err != nil {
		t.Fatalf("written manifest is not publishable: %v", err)
	}
	set := pkg.From.Github.Pins
	if set == nil || len(set.Pins) != 3 || set.Identity != "fixture-org/fixture-cli" || set.Origin != "github" {
		t.Fatalf("pins = %+v", set)
	}
	if err := pins.ValidateIntegrity(*set); err != nil {
		t.Fatal(err)
	}
	want := map[string]struct{ method, member, asset string }{
		"linux/amd64":   {pins.MethodChecksums, "fixture-cli", "fixture-cli-linux-amd64.tar.gz"},
		"darwin/arm64":  {pins.MethodMetadata, "fixture-cli", "fixture-cli-darwin-arm64.tar.gz"},
		"windows/amd64": {pins.MethodComputed, "fixture-cli.exe", "fixture-cli-windows-amd64.zip"},
	}
	for _, p := range set.Pins {
		w, ok := want[p.Platform]
		if !ok {
			t.Fatalf("unexpected pin %+v", p)
		}
		if p.SHA256 != fixture.Digest(assets[p.Platform]) || p.Provenance.Method != w.method || p.Provenance.Ref != "v1.0.0" || p.Provenance.Retrieved != "2026-11-21" || p.Member != w.member || !strings.HasSuffix(p.URL, "/releases/download/v1.0.0/"+w.asset) || p.Attestation != nil {
			t.Fatalf("pin %s = %+v", p.Platform, p)
		}
	}
	if set.Attestations == nil || set.Attestations.Declared || !set.Attestations.Discovered {
		t.Fatalf("discovery metadata = %+v", set.Attestations)
	}
	if !strings.Contains(out.String(), "warning") || !strings.Contains(out.String(), "fixture-cli-linux-amd64.tar.gz") {
		t.Fatalf("deploy output lacks the discovery warning:\n%s", out.String())
	}
	written := fixture.Manifest(t, root, "fixture-cli")
	if !bytes.HasPrefix(written, []byte("# Invented fixture")) || !strings.Contains(string(written), "platforms: [linux/amd64, darwin/arm64, windows/amd64]") {
		t.Fatalf("deploy did not preserve comments and flow style:\n%s", written)
	}

	// A second run resolves identical digests and changes nothing (the
	// retrieval date alone never rewrites a manifest).
	out.Reset()
	if err := Run(context.Background(), fixtureOptions(g, root, "fixture-cli", true), &out); err != nil {
		t.Fatal(err)
	}
	if again := fixture.Manifest(t, root, "fixture-cli"); !bytes.Equal(written, again) {
		t.Fatalf("re-run rewrote identical pins:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "unchanged") {
		t.Fatalf("re-run output does not say the pins are unchanged:\n%s", out.String())
	}
}

func TestRunRepositoryFileAndKitPins(t *testing.T) {
	g := fixture.New(t)
	assets := fixture.Standard(t, g)
	root := fixture.CatalogCopy(t)
	if err := Run(context.Background(), fixtureOptions(g, root, "fixture-tk", true), &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	tk := fixtureDecode(t, root, "fixture-tk")
	set := tk.From.Github.Pins
	if set == nil || len(set.Pins) != 1 || set.Pins[0].Platform != "" || set.Pins[0].SHA256 != fixture.Digest(assets["tk"]) || set.Pins[0].Provenance.Method != pins.MethodComputed || set.Pins[0].Provenance.Ref != "0123456789abcdef0123456789abcdef01234567" || !strings.HasSuffix(set.Pins[0].URL, "/fixture-org/fixture-tk/0123456789abcdef0123456789abcdef01234567/bin/tk") {
		t.Fatalf("tk pins = %+v", set)
	}
	if len(set.Platforms) != 6 {
		t.Fatalf("tk platforms = %v", set.Platforms)
	}

	build := t.TempDir()
	sum := fixture.KitBuild(t, build)
	opts := fixtureOptions(g, root, "fixture-kit", true)
	opts.BuildOut = build
	opts.BaseURL = "https://registry.fixture.invalid"
	if err := Run(context.Background(), opts, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	kit := fixtureDecode(t, root, "fixture-kit")
	kset := kit.From.Patronus.Pins
	if kset == nil || len(kset.Pins) != 1 || kset.Pins[0].SHA256 != sum || kset.Pins[0].Provenance.Method != pins.MethodCatalog || kset.Pins[0].URL != "https://registry.fixture.invalid/packages/fixture-kit/2.3.0/fixture-kit-2.3.0-darwin-arm64.tar.gz" {
		t.Fatalf("kit pins = %+v", kset)
	}
	if err := kit.ValidatePublished(); err != nil {
		t.Fatal(err)
	}
	if len(g.Requests()) == 0 {
		t.Fatal("github fixture saw no requests")
	}
	for _, r := range g.Requests() {
		if strings.Contains(r, "fixture-kit") {
			t.Fatalf("the patronus origin resolver touched upstream: %s", r)
		}
	}
}

func TestRunFailedResolutionWritesNothing(t *testing.T) {
	const repo, tag = "fixture-org/fixture-cli", "v1.0.0"
	cases := []struct {
		name    string
		prepare func(g *fixture.GitHub)
		pkg     string
		opts    func(o *Options)
		mention string
	}{
		{"conflicting authoritative digests", func(g *fixture.GitHub) {
			g.Checksums(repo, tag, "fixture-cli_1.0.0_checksums.txt", []byte(fixture.Hex([]byte("another claim"))+"  fixture-cli-linux-amd64.tar.gz\n"))
		}, "fixture-cli", func(*Options) {}, "conflict"},
		{"missing release", func(g *fixture.GitHub) { g.Status("/repos/fixture-org/fixture-cli/releases/tags/v1.0.0", 404) }, "fixture-cli", func(*Options) {}, "v1.0.0"},
		{"download refused", func(g *fixture.GitHub) {
			g.Status("/fixture-org/fixture-cli/releases/download/v1.0.0/fixture-cli-windows-amd64.zip", 500)
		}, "fixture-cli", func(*Options) {}, "windows/amd64"},
		{"kit build output missing", func(*fixture.GitHub) {}, "fixture-kit", func(o *Options) { o.BuildOut = t.TempDir() }, "patronus build"},
		{"declared attestation absent", func(*fixture.GitHub) {}, "fixture-attested", func(*Options) {}, "attestation"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g := fixture.New(t)
			fixture.Standard(t, g)
			g.Asset("fixture-org/fixture-attested", "v2.0.0", "fixture-attested.tar.gz", fixture.TarGz(t, "fixture-attested", []byte("attested")), true)
			tc.prepare(g)
			root := fixture.CatalogCopy(t)
			before := fixture.Manifest(t, root, tc.pkg)
			opts := fixtureOptions(g, root, tc.pkg, true)
			tc.opts(&opts)
			var out bytes.Buffer
			err := Run(context.Background(), opts, &out)
			if err == nil {
				t.Fatalf("resolution succeeded:\n%s", out.String())
			}
			if !strings.Contains(err.Error(), tc.mention) {
				t.Fatalf("error %v does not mention %q", err, tc.mention)
			}
			var re *ResolutionError
			if !errors.As(err, &re) || re.Package != tc.pkg {
				t.Fatalf("error %T %v is not a ResolutionError for %s", err, err, tc.pkg)
			}
			if after := fixture.Manifest(t, root, tc.pkg); !bytes.Equal(before, after) {
				t.Fatal("failed resolution wrote the manifest")
			}
		})
	}
}

// TestMain lets this test binary act as the gh process double when a test
// re-executes it from PATH (fixture.InstallGhDouble); no test invokes the
// real gh.
func TestMain(m *testing.M) {
	fixture.GhDoubleMain()
	os.Exit(m.Run())
}

// fixtureChecker is the in-process stand-in for the gh adapter where a test
// needs a hook rather than the process boundary; it records what the
// resolver staged and answers deterministically. The process boundary is
// exercised by the gh double in TestRunReportsGhVerificationOutcome.
type fixtureChecker struct {
	fail  error
	calls []pins.Attestation
	seen  [][]byte
}

func (c *fixtureChecker) Available() bool { return true }

func (c *fixtureChecker) Verify(_ context.Context, in provision.AttestationInput) (*provision.AttestationResult, error) {
	bundle, err := os.ReadFile(in.Bundle)
	if err != nil {
		return nil, err
	}
	c.calls = append(c.calls, in.Locator)
	c.seen = append(c.seen, bundle)
	if c.fail != nil {
		return nil, c.fail
	}
	if pins.Sum(bundle) != in.Locator.BundleSHA256 {
		return nil, errors.New("fixture checker: bundle digest disagrees with locator")
	}
	return &provision.AttestationResult{Verified: 1, Run: provision.GhRun{Argv: provision.GhVerifyArgs(in)}}, nil
}

const (
	fixtureAttestedRepo       = "fixture-org/fixture-attested"
	fixtureAttestedTag        = "v2.0.0"
	fixtureAttestedWorkflow   = ".github/workflows/release.yml"
	fixtureAttestedBundlePath = "/bundles/fixture-attested.sigstore.json"
)

// fixtureAttested publishes the attested fixture release with one attestation
// entry and returns the asset and bundle bytes.
func fixtureAttested(t *testing.T, g *fixture.GitHub) (asset, bundle []byte) {
	t.Helper()
	asset = fixture.TarGz(t, "fixture-attested", []byte("#!/bin/sh\necho attested\n"))
	bundle = []byte(`{"mediaType":"application/vnd.dev.sigstore.bundle.v0.3+json","invented":"bundle"}`)
	g.Asset(fixtureAttestedRepo, fixtureAttestedTag, "fixture-attested.tar.gz", asset, true)
	g.Attestation(t, fixtureAttestedRepo, fixture.Digest(asset), fixtureAttestedBundlePath, bundle)
	return asset, bundle
}

// fixtureAttestedLocator asserts the written pin set of fixture-attested
// carries the bundle locator and the effective requirement, and returns it.
func fixtureAttestedLocator(t *testing.T, g *fixture.GitHub, root string, bundle []byte) *pins.Attestation {
	t.Helper()
	pkg := fixtureDecode(t, root, "fixture-attested")
	if err := pkg.ValidatePublished(); err != nil {
		t.Fatal(err)
	}
	set := pkg.From.Github.Pins
	if set == nil || len(set.Pins) != 1 || set.Pins[0].Attestation == nil {
		t.Fatalf("pins = %+v", set)
	}
	loc := set.Pins[0].Attestation
	if loc.BundleURL != g.URL()+fixtureAttestedBundlePath || loc.BundleSHA256 != pins.Sum(bundle) || loc.Format != "application/vnd.dev.sigstore.bundle.v0.3+json" || loc.Repository != fixtureAttestedRepo || loc.Workflow != fixtureAttestedWorkflow {
		t.Fatalf("locator = %+v", loc)
	}
	// The fixture manifest omits the requirement: the resolver writes the
	// effective value so the marked set and the manifest compare equal.
	if set.Attestations == nil || !set.Attestations.Declared || !set.Attestations.Discovered || set.Attestations.Repository != fixtureAttestedRepo || set.Attestations.Requirement != pins.RequirementOptional {
		t.Fatalf("declaration = %+v", set.Attestations)
	}
	return loc
}

// TestRunReportsGhVerificationOutcome (T2b slice 6, IM-16, AC-02): with gh
// present (the process double on PATH) the resolver downloads the asset,
// stages it with the fetched bundle, runs gh with the declared identity and
// reports the outcome; the locator is recorded and nothing is written without
// --deploy. A gh that does not establish verification pins nothing and
// writes nothing, and its output is in the diagnostic.
func TestRunReportsGhVerificationOutcome(t *testing.T) {
	g := fixture.New(t)
	asset, bundle := fixtureAttested(t, g)
	gh := fixture.InstallGhDouble(t, 0, fixture.GhSuccessJSON(fixtureAttestedRepo, fixtureAttestedWorkflow, fixture.Hex(asset)), "")
	root := fixture.CatalogCopy(t)
	before := fixture.Manifest(t, root, "fixture-attested")
	var out bytes.Buffer
	if err := Run(context.Background(), fixtureOptions(g, root, "fixture-attested", false), &out); err != nil {
		t.Fatalf("preview: %v\n%s", err, out.String())
	}
	if after := fixture.Manifest(t, root, "fixture-attested"); !bytes.Equal(before, after) {
		t.Fatal("preview wrote the manifest")
	}
	if text := out.String(); !strings.Contains(text, "verified through gh") || strings.Contains(text, "warning") || !strings.Contains(text, "bundleUrl") {
		t.Fatalf("preview output lacks the gh outcome or the locator, or warns:\n%s", text)
	}
	calls := gh.Invocations(t)
	if len(calls) != 1 {
		t.Fatalf("gh invoked %d times during preview, want 1: %+v", len(calls), calls)
	}
	args := calls[0].Args
	if len(args) != 11 || args[0] != "attestation" || args[1] != "verify" || args[3] != "--repo" || args[4] != fixtureAttestedRepo || args[5] != "--signer-workflow" || args[6] != fixtureAttestedRepo+"/"+fixtureAttestedWorkflow || args[7] != "--format" || args[8] != "json" || args[9] != "--bundle" {
		t.Fatalf("gh argv = %q", args)
	}
	if calls[0].PayloadSHA256 != fixture.Digest(asset) || calls[0].BundleSHA256 != pins.Sum(bundle) {
		t.Fatalf("gh saw payload %s bundle %s, want %s and %s", calls[0].PayloadSHA256, calls[0].BundleSHA256, fixture.Digest(asset), pins.Sum(bundle))
	}
	out.Reset()
	if err := Run(context.Background(), fixtureOptions(g, root, "fixture-attested", true), &out); err != nil {
		t.Fatalf("deploy: %v\n%s", err, out.String())
	}
	fixtureAttestedLocator(t, g, root, bundle)
	if !strings.Contains(out.String(), "verified through gh") {
		t.Fatalf("deploy output lacks the gh outcome:\n%s", out.String())
	}

	// gh present but verification not established: nothing pinned, nothing
	// written, the diagnostic carries gh's output.
	const stderrText = "✗ Verification failed: signing certificate names another repository"
	fixture.InstallGhDouble(t, 1, "", stderrText)
	root2 := fixture.CatalogCopy(t)
	before = fixture.Manifest(t, root2, "fixture-attested")
	err := Run(context.Background(), fixtureOptions(g, root2, "fixture-attested", true), &out)
	if err == nil || !strings.Contains(err.Error(), stderrText) {
		t.Fatalf("unverified bundle pinned or gh output missing: %v", err)
	}
	if after := fixture.Manifest(t, root2, "fixture-attested"); !bytes.Equal(before, after) {
		t.Fatal("failed attestation resolution wrote the manifest")
	}
}

// TestRunRecordsLocatorOnlyWhenGhIsAbsent (T2b slice 6, IM-16, AC-02): with
// gh absent on the authoring host the resolver records the bundle locator
// and digest only, says so, and still writes nothing without --deploy.
func TestRunRecordsLocatorOnlyWhenGhIsAbsent(t *testing.T) {
	fixture.RemoveGh(t)
	g := fixture.New(t)
	_, bundle := fixtureAttested(t, g)
	root := fixture.CatalogCopy(t)
	before := fixture.Manifest(t, root, "fixture-attested")
	var out bytes.Buffer
	if err := Run(context.Background(), fixtureOptions(g, root, "fixture-attested", false), &out); err != nil {
		t.Fatalf("preview without gh: %v\n%s", err, out.String())
	}
	if after := fixture.Manifest(t, root, "fixture-attested"); !bytes.Equal(before, after) {
		t.Fatal("preview wrote the manifest")
	}
	if text := out.String(); !strings.Contains(text, "gh is absent") || !strings.Contains(text, "without verification") || strings.Contains(text, "verified through gh") {
		t.Fatalf("preview output does not say the locator was recorded without verification:\n%s", text)
	}
	if err := Run(context.Background(), fixtureOptions(g, root, "fixture-attested", true), &out); err != nil {
		t.Fatalf("deploy without gh: %v\n%s", err, out.String())
	}
	fixtureAttestedLocator(t, g, root, bundle)
}

// TestRunPinsDeclaredAttestationLocator: the in-process checker sees the
// staged bundle bytes and the locator the resolver records; a checker that
// rejects pins nothing and writes nothing.
func TestRunPinsDeclaredAttestationLocator(t *testing.T) {
	g := fixture.New(t)
	_, bundle := fixtureAttested(t, g)
	root := fixture.CatalogCopy(t)
	checker := &fixtureChecker{}
	opts := fixtureOptions(g, root, "fixture-attested", true)
	opts.Attest = checker
	var out bytes.Buffer
	if err := Run(context.Background(), opts, &out); err != nil {
		t.Fatalf("deploy: %v\n%s", err, out.String())
	}
	loc := fixtureAttestedLocator(t, g, root, bundle)
	if len(checker.calls) != 1 || !bytes.Equal(checker.seen[0], bundle) || checker.calls[0] != *loc {
		t.Fatalf("verifier was asked %+v", checker.calls)
	}
	if strings.Contains(out.String(), "warning") {
		t.Fatalf("declared attestation produced a warning:\n%s", out.String())
	}

	// A bundle the checker rejects is never pinned and nothing is written.
	root2 := fixture.CatalogCopy(t)
	before := fixture.Manifest(t, root2, "fixture-attested")
	opts = fixtureOptions(g, root2, "fixture-attested", true)
	opts.Attest = &fixtureChecker{fail: &provision.AttestationError{Stage: provision.StageGhVerify, Err: errors.New("other publisher")}}
	err := Run(context.Background(), opts, &out)
	if err == nil || !strings.Contains(err.Error(), "other publisher") {
		t.Fatalf("rejected bundle pinned: %v", err)
	}
	if after := fixture.Manifest(t, root2, "fixture-attested"); !bytes.Equal(before, after) {
		t.Fatal("failed attestation resolution wrote the manifest")
	}
}

func TestRunRejectsUnsafeCatalogInputs(t *testing.T) {
	g := fixture.New(t)
	root := fixture.CatalogCopy(t)
	for _, name := range []string{"../fixture-cli", "Fixture-Cli", "fixture cli", ""} {
		if err := Run(context.Background(), fixtureOptions(g, root, name, false), &bytes.Buffer{}); err == nil {
			t.Fatalf("package name %q accepted", name)
		}
	}
	if err := Run(context.Background(), fixtureOptions(g, root, "fixture-none", false), &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "fixture-none") || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unknown package: %v", err)
	}
	if err := Run(context.Background(), fixtureOptions(g, filepath.Join(root, "missing"), "fixture-cli", false), &bytes.Buffer{}); err == nil || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing catalogue root: %v", err)
	}
}

// TestRunRegeneratesPinsAfterDeclarationChange (F06, IM-16): an author who
// changes the release of an already pinned manifest runs the resolver again;
// the stale pins are regenerated for the new release instead of being rejected
// as a declaration mismatch, and the written manifest is publishable.
func TestRunRegeneratesPinsAfterDeclarationChange(t *testing.T) {
	g := fixture.New(t)
	fixture.Standard(t, g)
	root := fixture.CatalogCopy(t)
	if err := Run(context.Background(), fixtureOptions(g, root, "fixture-cli", true), &bytes.Buffer{}); err != nil {
		t.Fatalf("first deploy: %v", err)
	}
	// The author bumps the release; the fixture publishes the new release with
	// different bytes.
	const repo, newTag = "fixture-org/fixture-cli", "v1.1.0"
	linux := fixture.TarGz(t, "fixture-cli", []byte("#!/bin/sh\necho fixture-cli linux 1.1\n"))
	darwin := fixture.TarGz(t, "fixture-cli", []byte("#!/bin/sh\necho fixture-cli darwin 1.1\n"))
	windows := fixture.Zip(t, "fixture-cli.exe", []byte("MZ invented windows 1.1"))
	g.Asset(repo, newTag, "fixture-cli-linux-amd64.tar.gz", linux, true)
	g.Asset(repo, newTag, "fixture-cli-darwin-arm64.tar.gz", darwin, true)
	g.Asset(repo, newTag, "fixture-cli-windows-amd64.zip", windows, true)
	path := filepath.Join(root, "packages", "fixture-cli", "patronus.yaml")
	edited := strings.Replace(string(fixture.Manifest(t, root, "fixture-cli")), "release: v1.0.0", "release: "+newTag, 1)
	if err := os.WriteFile(path, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := Run(context.Background(), fixtureOptions(g, root, "fixture-cli", true), &out); err != nil {
		t.Fatalf("regeneration after a release change: %v\n%s", err, out.String())
	}
	pkg := fixtureDecode(t, root, "fixture-cli")
	if err := pkg.ValidatePublished(); err != nil {
		t.Fatal(err)
	}
	set := pkg.From.Github.Pins
	if set == nil || len(set.Pins) != 3 {
		t.Fatalf("pins = %+v", set)
	}
	for _, p := range set.Pins {
		if p.Provenance.Ref != newTag || !strings.Contains(p.URL, "/releases/download/"+newTag+"/") {
			t.Fatalf("pin %s still carries the old release: %+v", p.Platform, p)
		}
		if p.Platform == "linux/amd64" && p.SHA256 != fixture.Digest(linux) {
			t.Fatalf("linux pin digest %s is not the new release's %s", p.SHA256, fixture.Digest(linux))
		}
	}
}

// TestRunConfinesReadsAndWritesToTheCatalogueRoot (F09): the manifest is read
// and replaced through a handle rooted at the catalogue: a `packages`
// directory that is a symlink to a tree outside the root is refused, so an
// authoring run can never read or replace a manifest the operator did not
// name, and the outside manifest stays untouched.
func TestRunConfinesReadsAndWritesToTheCatalogueRoot(t *testing.T) {
	g := fixture.New(t)
	fixture.Standard(t, g)
	outside := fixture.CatalogCopy(t)
	before := fixture.Manifest(t, outside, "fixture-cli")
	root := t.TempDir()
	if err := os.Symlink(filepath.Join(outside, "packages"), filepath.Join(root, "packages")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	var out bytes.Buffer
	err := Run(context.Background(), fixtureOptions(g, root, "fixture-cli", true), &out)
	if err == nil {
		t.Fatalf("authoring followed a symlinked ancestor out of the catalogue root:\n%s", out.String())
	}
	if after := fixture.Manifest(t, outside, "fixture-cli"); !bytes.Equal(before, after) {
		t.Fatal("a manifest outside the catalogue root was rewritten")
	}
}

// TestRunRefusesToReplaceAManifestEditedDuringResolution (F09): the rename
// into place happens only when the manifest still matches the snapshot that
// was resolved; an author edit made while the resolver ran is kept and the
// run fails instead of silently discarding it.
func TestRunRefusesToReplaceAManifestEditedDuringResolution(t *testing.T) {
	g := fixture.New(t)
	const repo, tag = "fixture-org/fixture-attested", "v2.0.0"
	asset := fixture.TarGz(t, "fixture-attested", []byte("#!/bin/sh\necho attested\n"))
	bundle := []byte(`{"mediaType":"application/vnd.dev.sigstore.bundle.v0.3+json","invented":"bundle"}`)
	g.Asset(repo, tag, "fixture-attested.tar.gz", asset, true)
	g.Attestation(t, repo, fixture.Digest(asset), "/bundles/fixture-attested.sigstore.json", bundle)
	root := fixture.CatalogCopy(t)
	path := filepath.Join(root, "packages", "fixture-attested", "patronus.yaml")
	edited := append(fixture.Manifest(t, root, "fixture-attested"), []byte("# edited by the author while the resolver ran\n")...)
	// The attestation checker runs during resolution: the fixture uses that
	// moment to stand in for a concurrent author edit.
	checker := &fixtureEditingChecker{inner: &fixtureChecker{}, edit: func() {
		if err := os.WriteFile(path, edited, 0o644); err != nil {
			t.Error(err)
		}
	}}
	opts := fixtureOptions(g, root, "fixture-attested", true)
	opts.Attest = checker
	var out bytes.Buffer
	err := Run(context.Background(), opts, &out)
	if err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("manifest edited during resolution was replaced: %v\n%s", err, out.String())
	}
	if after := fixture.Manifest(t, root, "fixture-attested"); !bytes.Equal(after, edited) {
		t.Fatalf("the author's edit was lost:\n%s", after)
	}
}

// fixtureEditingChecker runs an edit the first time it is asked to verify.
type fixtureEditingChecker struct {
	inner *fixtureChecker
	edit  func()
	done  bool
}

func (c *fixtureEditingChecker) Available() bool { return true }

func (c *fixtureEditingChecker) Verify(ctx context.Context, in provision.AttestationInput) (*provision.AttestationResult, error) {
	if !c.done {
		c.done = true
		c.edit()
	}
	return c.inner.Verify(ctx, in)
}

// TestParseChecksumsDistinguishesAbsentFromMalformed (F21, IM-16): a
// checksum line names its whole file name (spaces included); a digest of
// another algorithm's length is not a SHA-256 claim and is skipped; a
// malformed SHA-256 claim (64 characters that are not all hex, or a 64-hex
// digest with other junk) is an error, never silently absent.
func TestParseChecksumsDistinguishesAbsentFromMalformed(t *testing.T) {
	hex64 := strings.Repeat("ab", 32)
	got, err := parseChecksums("checksums.txt", []byte(hex64+"  fixture cli-linux amd64.tar.gz\n"+strings.Repeat("cd", 16)+"  md5-only.tar.gz\n"+strings.Repeat("ef", 64)+"  sha512-only.tar.gz\nSHA512 (bsd.tar.gz) = "+strings.Repeat("ef", 64)+"\n"))
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"fixture cli-linux amd64.tar.gz": hex64}; !reflect.DeepEqual(got, want) {
		t.Fatalf("entries = %v, want %v", got, want)
	}
	for _, bad := range []string{
		strings.Repeat("ab", 31) + "zz  fixture-cli-linux-amd64.tar.gz\n",
		"SHA256 (fixture-cli-linux-amd64.tar.gz) = " + strings.Repeat("ab", 31) + "zz\n",
	} {
		if _, err := parseChecksums("checksums.txt", []byte(bad)); err == nil || !strings.Contains(err.Error(), "malformed") {
			t.Fatalf("malformed sha256 claim %q accepted: %v", bad, err)
		}
	}
	// A sidecar with a malformed digest is likewise an error.
	if _, err := parseChecksums("fixture-cli-linux-amd64.tar.gz.sha256", []byte(strings.Repeat("ab", 31)+"zz\n")); err == nil || !strings.Contains(err.Error(), "malformed") {
		t.Fatalf("malformed sidecar accepted: %v", err)
	}
}

// TestRunFailsOnMalformedPublisherChecksum (F21): a publisher checksum file
// whose SHA-256 claim for the declared asset is malformed stops authoring;
// the resolver never falls back to hashing the bytes as if the publisher had
// published nothing.
func TestRunFailsOnMalformedPublisherChecksum(t *testing.T) {
	g := fixture.New(t)
	fixture.Standard(t, g)
	g.Checksums("fixture-org/fixture-cli", "v1.0.0", "fixture-cli_1.0.0_checksums.txt", []byte(strings.Repeat("ab", 31)+"zz  fixture-cli-linux-amd64.tar.gz\n"))
	root := fixture.CatalogCopy(t)
	before := fixture.Manifest(t, root, "fixture-cli")
	var out bytes.Buffer
	err := Run(context.Background(), fixtureOptions(g, root, "fixture-cli", true), &out)
	if err == nil || !strings.Contains(err.Error(), "malformed") {
		t.Fatalf("malformed publisher checksum became a pin: %v\n%s", err, out.String())
	}
	if after := fixture.Manifest(t, root, "fixture-cli"); !bytes.Equal(before, after) {
		t.Fatal("manifest written despite the malformed checksum")
	}
}

// TestRunEscapesEveryURLComponent (F23): repository file names and release
// tags are placed into URLs as encoded path components, so a reserved
// character in a file name ("#" would start a fragment) and a slash in a tag
// address exactly the declared resource, never a neighbouring one.
func TestRunEscapesEveryURLComponent(t *testing.T) {
	g := fixture.New(t)
	fixture.Standard(t, g)
	const commit = "0123456789abcdef0123456789abcdef01234567"
	wanted := []byte("#!/bin/sh\necho the declared file\n")
	g.Raw("fixture-org/fixture-tk", commit, "bin/tk#1", wanted)
	g.Raw("fixture-org/fixture-tk", commit, "bin/tk", []byte("#!/bin/sh\necho the neighbour a stray fragment would fetch\n"))
	root := fixture.CatalogCopy(t)
	tkPath := filepath.Join(root, "packages", "fixture-tk", "patronus.yaml")
	tk := strings.Replace(string(fixture.Manifest(t, root, "fixture-tk")), "path: bin/tk", `path: "bin/tk#1"`, 1)
	if err := os.WriteFile(tkPath, []byte(tk), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Run(context.Background(), fixtureOptions(g, root, "fixture-tk", true), &bytes.Buffer{}); err != nil {
		t.Fatalf("repository file with a reserved character: %v", err)
	}
	set := fixtureDecode(t, root, "fixture-tk").From.Github.Pins
	if set == nil || len(set.Pins) != 1 || set.Pins[0].SHA256 != fixture.Digest(wanted) || !strings.HasSuffix(set.Pins[0].URL, "/bin/tk%231") {
		t.Fatalf("pin = %+v (want the declared file's digest %s and an encoded location)", set, fixture.Digest(wanted))
	}

	// A slash-bearing release tag: the release API and the download URLs carry
	// it as one encoded component.
	const repo, tag = "fixture-org/fixture-cli", "release/v1"
	linux := fixture.TarGz(t, "fixture-cli", []byte("linux at release/v1"))
	darwin := fixture.TarGz(t, "fixture-cli", []byte("darwin at release/v1"))
	windows := fixture.Zip(t, "fixture-cli.exe", []byte("MZ windows at release/v1"))
	g.Asset(repo, tag, "fixture-cli-linux-amd64.tar.gz", linux, true)
	g.Asset(repo, tag, "fixture-cli-darwin-arm64.tar.gz", darwin, true)
	g.Asset(repo, tag, "fixture-cli-windows-amd64.zip", windows, true)
	cliPath := filepath.Join(root, "packages", "fixture-cli", "patronus.yaml")
	cli := strings.Replace(string(fixture.Manifest(t, root, "fixture-cli")), "release: v1.0.0", "release: "+tag, 1)
	if err := os.WriteFile(cliPath, []byte(cli), 0o644); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := Run(context.Background(), fixtureOptions(g, root, "fixture-cli", true), &out); err != nil {
		t.Fatalf("slash-bearing tag: %v\n%s", err, out.String())
	}
	for _, p := range fixtureDecode(t, root, "fixture-cli").From.Github.Pins.Pins {
		if !strings.Contains(p.URL, "/releases/download/release%2Fv1/") || p.Provenance.Ref != tag {
			t.Fatalf("pin %s = %+v", p.Platform, p)
		}
	}
	for _, req := range g.Requests() {
		if strings.Contains(req, "/releases/tags/release/v1") || strings.Contains(req, "/releases/download/release/v1/") {
			t.Fatalf("tag sent with an unencoded slash: %s", req)
		}
	}
}

// TestRunPreservesKnownDiscoveryWhenTheAPIIsIndeterminate (F22, IM-16): a
// later authoring run whose attestations lookup fails (not a 404) keeps the
// discovery previously recorded for the same digest instead of erasing it;
// the warning says the check could not be repeated and the manifest stays
// unchanged.
func TestRunPreservesKnownDiscoveryWhenTheAPIIsIndeterminate(t *testing.T) {
	g := fixture.New(t)
	assets := fixture.Standard(t, g)
	root := fixture.CatalogCopy(t)
	if err := Run(context.Background(), fixtureOptions(g, root, "fixture-cli", true), &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	written := fixture.Manifest(t, root, "fixture-cli")
	if set := fixtureDecode(t, root, "fixture-cli").From.Github.Pins; set.Attestations == nil || !set.Attestations.Discovered {
		t.Fatalf("control: discovery not recorded: %+v", set.Attestations)
	}
	g.Status("/repos/fixture-org/fixture-cli/attestations/"+fixture.Digest(assets["linux/amd64"]), 500)
	var out bytes.Buffer
	if err := Run(context.Background(), fixtureOptions(g, root, "fixture-cli", true), &out); err != nil {
		t.Fatalf("indeterminate discovery failed the run: %v\n%s", err, out.String())
	}
	if again := fixture.Manifest(t, root, "fixture-cli"); !bytes.Equal(written, again) {
		t.Fatalf("indeterminate discovery rewrote the manifest:\n%s", out.String())
	}
	if set := fixtureDecode(t, root, "fixture-cli").From.Github.Pins; set.Attestations == nil || !set.Attestations.Discovered {
		t.Fatalf("recorded discovery erased: %+v", set.Attestations)
	}
	if !strings.Contains(out.String(), "could not check") || !strings.Contains(out.String(), "unchanged") {
		t.Fatalf("output lacks the indeterminate-check warning or the unchanged note:\n%s", out.String())
	}
}

// TestRunAttestationLookupPaginatesAndNamesInlineOnlyEntries (T2 decision 8,
// IM-16): the attestations API is read page by page until exhausted before
// the result is treated as complete, and an entry that inlines its bundle
// without a durable bundle_url is never silently skipped: it is named in the
// diagnostic when no entry with a durable location verifies.
func TestRunAttestationLookupPaginatesAndNamesInlineOnlyEntries(t *testing.T) {
	const repo, tag = "fixture-org/fixture-attested", "v2.0.0"
	asset := fixture.TarGz(t, "fixture-attested", []byte("#!/bin/sh\necho attested\n"))
	bundle := []byte(`{"mediaType":"application/vnd.dev.sigstore.bundle.v0.3+json","invented":"bundle"}`)
	inline := map[string]any{"repository_id": 42, "bundle": json.RawMessage(`{"mediaType":"application/vnd.dev.sigstore.bundle.v0.3+json","inline":true}`)}

	g := fixture.New(t)
	g.Asset(repo, tag, "fixture-attested.tar.gz", asset, true)
	for i := 0; i < 100; i++ {
		g.AttestationEntry(t, repo, fixture.Digest(asset), inline)
	}
	g.Attestation(t, repo, fixture.Digest(asset), "/bundles/fixture-attested.sigstore.json", bundle) // entry 101: second page
	root := fixture.CatalogCopy(t)
	opts := fixtureOptions(g, root, "fixture-attested", true)
	checker := &fixtureChecker{}
	opts.Attest = checker
	var out bytes.Buffer
	if err := Run(context.Background(), opts, &out); err != nil {
		t.Fatalf("attestation on the second page not found: %v\n%s", err, out.String())
	}
	if loc := fixtureDecode(t, root, "fixture-attested").From.Github.Pins.Pins[0].Attestation; loc == nil || loc.BundleURL != g.URL()+"/bundles/fixture-attested.sigstore.json" {
		t.Fatalf("locator = %+v", loc)
	}
	paged := false
	for _, r := range g.Requests() {
		if strings.Contains(r, "/attestations/") && strings.Contains(r, "page=2") {
			paged = true
		}
	}
	if !paged || len(checker.calls) != 1 {
		t.Fatalf("resolver did not page through the listing (paged=%v, verifier calls=%d): %v", paged, len(checker.calls), g.Requests())
	}

	// Inline-only entries for a declared attestation: fail closed, naming them.
	g2 := fixture.New(t)
	g2.Asset(repo, tag, "fixture-attested.tar.gz", asset, true)
	g2.AttestationEntry(t, repo, fixture.Digest(asset), inline)
	root2 := fixture.CatalogCopy(t)
	opts = fixtureOptions(g2, root2, "fixture-attested", true)
	opts.Attest = &fixtureChecker{}
	err := Run(context.Background(), opts, &out)
	if err == nil || !strings.Contains(err.Error(), "bundle_url") || !strings.Contains(err.Error(), "inline") {
		t.Fatalf("inline-only attestation entries silently skipped or unnamed: %v", err)
	}
}
