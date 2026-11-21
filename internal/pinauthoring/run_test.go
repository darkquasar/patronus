package pinauthoring

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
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

// fixtureChecker records what the resolver asks the attestation verifier and
// answers deterministically; the cryptographic path is proven in provision.
type fixtureChecker struct {
	fail  error
	calls []pins.Attestation
	seen  [][]byte
}

func (c *fixtureChecker) Verify(bundle []byte, artifact string, locator pins.Attestation) (*provision.AttestationResult, error) {
	c.calls = append(c.calls, locator)
	c.seen = append(c.seen, bundle)
	if c.fail != nil {
		return nil, c.fail
	}
	if pins.Sum(bundle) != locator.BundleSHA256 {
		return nil, errors.New("fixture checker: bundle digest disagrees with locator")
	}
	return &provision.AttestationResult{SourceRepository: "https://github.com/" + locator.Repository}, nil
}

func TestRunPinsDeclaredAttestationLocator(t *testing.T) {
	g := fixture.New(t)
	const repo, tag = "fixture-org/fixture-attested", "v2.0.0"
	asset := fixture.TarGz(t, "fixture-attested", []byte("#!/bin/sh\necho attested\n"))
	bundle := []byte(`{"mediaType":"application/vnd.dev.sigstore.bundle.v0.3+json","invented":"bundle"}`)
	g.Asset(repo, tag, "fixture-attested.tar.gz", asset, true)
	g.Attestation(t, repo, fixture.Digest(asset), "/bundles/fixture-attested.sigstore.json", bundle)
	root := fixture.CatalogCopy(t)
	checker := &fixtureChecker{}
	opts := fixtureOptions(g, root, "fixture-attested", true)
	opts.Attest = checker
	var out bytes.Buffer
	if err := Run(context.Background(), opts, &out); err != nil {
		t.Fatalf("deploy: %v\n%s", err, out.String())
	}
	pkg := fixtureDecode(t, root, "fixture-attested")
	if err := pkg.ValidatePublished(); err != nil {
		t.Fatal(err)
	}
	set := pkg.From.Github.Pins
	if set == nil || len(set.Pins) != 1 || set.Pins[0].Attestation == nil {
		t.Fatalf("pins = %+v", set)
	}
	loc := set.Pins[0].Attestation
	if loc.BundleURL != g.URL()+"/bundles/fixture-attested.sigstore.json" || loc.BundleSHA256 != pins.Sum(bundle) || loc.Format != "application/vnd.dev.sigstore.bundle.v0.3+json" || loc.Repository != repo || loc.Workflow != ".github/workflows/release.yml" {
		t.Fatalf("locator = %+v", loc)
	}
	if set.Attestations == nil || !set.Attestations.Declared || !set.Attestations.Discovered || set.Attestations.Repository != repo {
		t.Fatalf("declaration = %+v", set.Attestations)
	}
	if len(checker.calls) != 1 || !bytes.Equal(checker.seen[0], bundle) || checker.calls[0] != *loc {
		t.Fatalf("verifier was asked %+v", checker.calls)
	}
	if strings.Contains(out.String(), "warning") {
		t.Fatalf("declared attestation produced a warning:\n%s", out.String())
	}

	// A bundle the verifier rejects is never pinned and nothing is written.
	root2 := fixture.CatalogCopy(t)
	before := fixture.Manifest(t, root2, "fixture-attested")
	opts = fixtureOptions(g, root2, "fixture-attested", true)
	opts.Attest = &fixtureChecker{fail: &provision.AttestationError{Stage: provision.StageIdentity, Err: errors.New("other publisher")}}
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
