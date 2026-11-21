package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/darkquasar/patronus/internal/manifest"
	"github.com/darkquasar/patronus/internal/pinauthoring"
	"github.com/darkquasar/patronus/internal/pinauthoring/fixture"
)

func runnerFixtureBase(g *fixture.GitHub) pinauthoring.Options {
	return pinauthoring.Options{
		Transport: g.Transport,
		Now:       func() time.Time { return time.Date(2026, 11, 21, 10, 30, 0, 0, time.UTC) },
		Endpoints: pinauthoring.Endpoints{API: g.URL(), Web: g.URL(), Raw: g.URL()},
	}
}

func TestRunnerPreviewDeployAndFailure(t *testing.T) {
	g := fixture.New(t)
	fixture.Standard(t, g)
	root := fixture.CatalogCopy(t)
	before := fixture.Manifest(t, root, "fixture-cli")

	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"--catalog-root", root, "fixture-cli"}, runnerFixtureBase(g), &stdout, &stderr); code != 0 {
		t.Fatalf("preview exit %d: %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "preview: no changes written") || !strings.Contains(stdout.String(), "+    pins:") {
		t.Fatalf("preview output:\n%s", stdout.String())
	}
	if after := fixture.Manifest(t, root, "fixture-cli"); !bytes.Equal(before, after) {
		t.Fatal("preview wrote the manifest")
	}

	stdout.Reset()
	if code := run(context.Background(), []string{"--catalog-root", root, "fixture-cli", "--deploy"}, runnerFixtureBase(g), &stdout, &stderr); code != 0 {
		t.Fatalf("deploy exit %d: %s", code, stderr.String())
	}
	pkg, err := manifest.DecodePackage(fixture.Manifest(t, root, "fixture-cli"))
	if err != nil || pkg.From.Github.Pins == nil || len(pkg.From.Github.Pins.Pins) != 3 {
		t.Fatalf("deploy did not write pins: %v", err)
	}
	if err := pkg.ValidatePublished(); err != nil {
		t.Fatal(err)
	}

	failing := fixture.New(t)
	fixture.Standard(t, failing)
	failing.Status("/fixture-org/fixture-cli/releases/download/v1.0.0/fixture-cli-windows-amd64.zip", 500)
	root2 := fixture.CatalogCopy(t)
	before2 := fixture.Manifest(t, root2, "fixture-cli")
	stdout.Reset()
	stderr.Reset()
	if code := run(context.Background(), []string{"--catalog-root", root2, "fixture-cli", "--deploy"}, runnerFixtureBase(failing), &stdout, &stderr); code != 1 {
		t.Fatalf("failed resolution exit %d", code)
	}
	if !strings.Contains(stderr.String(), "windows/amd64") {
		t.Fatalf("stderr %q does not name the failing pin", stderr.String())
	}
	if after := fixture.Manifest(t, root2, "fixture-cli"); !bytes.Equal(before2, after) {
		t.Fatal("failed resolution wrote the manifest")
	}
}

func TestRunnerUsageErrors(t *testing.T) {
	g := fixture.New(t)
	var stdout, stderr bytes.Buffer
	for _, args := range [][]string{{}, {"--catalog-root", "x"}, {"a", "b"}, {"--unknown", "pkg"}} {
		if code := run(context.Background(), args, runnerFixtureBase(g), &stdout, &stderr); code != 2 {
			t.Fatalf("args %v: exit %d (%s)", args, code, stderr.String())
		}
	}
}
