package main

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/darkquasar/patronus/internal/manifest"
	"github.com/darkquasar/patronus/internal/pinauthoring"
	"github.com/darkquasar/patronus/internal/pinauthoring/fixture"
)

func packagePinFixtureBase(g *fixture.GitHub) pinauthoring.Options {
	return pinauthoring.Options{
		Transport: g.Transport,
		Now:       func() time.Time { return time.Date(2026, 11, 21, 10, 30, 0, 0, time.UTC) },
		Endpoints: pinauthoring.Endpoints{API: g.URL(), Web: g.URL(), Raw: g.URL()},
	}
}

func packagePinExecute(t *testing.T, base pinauthoring.Options, args ...string) (string, error) {
	t.Helper()
	cmd := newPackagePinCmdWith(base)
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), err
}

// TestPackagePinMatchesDevelopmentRunner: the unregistered Cobra adapter and
// the development runner share one implementation, so preview, deploy and
// failed resolution produce identical manifests and identical text.
func TestPackagePinMatchesDevelopmentRunner(t *testing.T) {
	g := fixture.New(t)
	fixture.Standard(t, g)
	cobraRoot := fixture.CatalogCopy(t)
	runnerRoot := fixture.CatalogCopy(t)
	before := fixture.Manifest(t, cobraRoot, "fixture-cli")

	cobraOut, err := packagePinExecute(t, packagePinFixtureBase(g), "--catalog-root", cobraRoot, "fixture-cli")
	if err != nil {
		t.Fatalf("preview: %v\n%s", err, cobraOut)
	}
	var runnerOut bytes.Buffer
	if err := pinauthoring.Run(t.Context(), pinauthoring.Options{CatalogRoot: runnerRoot, Package: "fixture-cli", Transport: g.Transport, Now: packagePinFixtureBase(g).Now, Endpoints: packagePinFixtureBase(g).Endpoints}, &runnerOut); err != nil {
		t.Fatal(err)
	}
	if cobraOut != runnerOut.String() {
		t.Fatalf("preview text differs:\n--- cobra\n%s\n--- runner\n%s", cobraOut, runnerOut.String())
	}
	if after := fixture.Manifest(t, cobraRoot, "fixture-cli"); !bytes.Equal(before, after) {
		t.Fatal("preview wrote the manifest")
	}
	if !strings.Contains(cobraOut, "preview: no changes written") {
		t.Fatalf("preview output:\n%s", cobraOut)
	}

	cobraOut, err = packagePinExecute(t, packagePinFixtureBase(g), "--catalog-root", cobraRoot, "--deploy", "fixture-cli")
	if err != nil {
		t.Fatalf("deploy: %v\n%s", err, cobraOut)
	}
	runnerOut.Reset()
	if err := pinauthoring.Run(t.Context(), pinauthoring.Options{CatalogRoot: runnerRoot, Package: "fixture-cli", Deploy: true, Transport: g.Transport, Now: packagePinFixtureBase(g).Now, Endpoints: packagePinFixtureBase(g).Endpoints}, &runnerOut); err != nil {
		t.Fatal(err)
	}
	if cobraOut != runnerOut.String() {
		t.Fatalf("deploy text differs:\n--- cobra\n%s\n--- runner\n%s", cobraOut, runnerOut.String())
	}
	cobraWritten := fixture.Manifest(t, cobraRoot, "fixture-cli")
	if !bytes.Equal(cobraWritten, fixture.Manifest(t, runnerRoot, "fixture-cli")) {
		t.Fatal("deploy wrote different manifests")
	}
	pkg, err := manifest.DecodePackage(cobraWritten)
	if err != nil || pkg.ValidatePublished() != nil || pkg.From.Github.Pins == nil || pkg.From.Github.Pins.Integrity == "" {
		t.Fatalf("written manifest: %v %+v", err, pkg)
	}

	failing := fixture.New(t)
	fixture.Standard(t, failing)
	failing.Status("/repos/fixture-org/fixture-cli/releases/tags/v1.0.0", 500)
	failRoot := fixture.CatalogCopy(t)
	before = fixture.Manifest(t, failRoot, "fixture-cli")
	cobraOut, err = packagePinExecute(t, packagePinFixtureBase(failing), "--catalog-root", failRoot, "--deploy", "fixture-cli")
	if err == nil || !strings.Contains(err.Error(), "fixture-cli") {
		t.Fatalf("failed resolution: %v\n%s", err, cobraOut)
	}
	if after := fixture.Manifest(t, failRoot, "fixture-cli"); !bytes.Equal(before, after) {
		t.Fatal("failed resolution wrote the manifest")
	}
}

func TestPackagePinIsNotRegisteredYet(t *testing.T) {
	root := newRootCmd()
	for _, c := range root.Commands() {
		if c.Name() == "package" {
			t.Fatal("package command is registered; registration belongs to the integration task")
		}
	}
	cmd := newPackagePinCmd()
	if cmd.Use != "pin <package>" || cmd.Flags().Lookup("catalog-root") == nil || cmd.Flags().Lookup("deploy") == nil {
		t.Fatalf("command shape: use %q", cmd.Use)
	}
	if err := cmd.Args(cmd, nil); err == nil {
		t.Fatal("missing package argument accepted")
	}
}
