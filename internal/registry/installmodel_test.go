package registry

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/darkquasar/patronus/internal/manifest"
	"github.com/darkquasar/patronus/internal/pins"
	"github.com/darkquasar/patronus/internal/requires"
)

const installModelFixtureRoot = "testdata/installmodel/valid"

// installModelCopy copies the valid fixture into a temp root so a case can
// mutate one file without touching the committed fixture.
func installModelCopy(t *testing.T) string {
	t.Helper()
	dst := t.TempDir()
	err := filepath.WalkDir(installModelFixtureRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(installModelFixtureRoot, path)
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	return dst
}

func installModelEdit(t *testing.T, root, rel, old, replacement string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), old) {
		t.Fatalf("%s lacks %q", rel, old)
	}
	if err := os.WriteFile(path, []byte(strings.Replace(string(data), old, replacement, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
}

func installModelWrite(t *testing.T, root, rel, body string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestLoadInstallModelAcceptsInventedCatalogue: the standalone loader reads
// artifacts, packages/*/patronus.yaml, profiles and plugins, assembles all
// four sections sorted by name with their source provenance, ignores build
// descriptors, and the assembled closure (profile -> artifacts -> packages)
// resolves through the install-model lookup.
func TestLoadInstallModelAcceptsInventedCatalogue(t *testing.T) {
	cat, err := LoadInstallModel(context.Background(), installModelFixtureRoot)
	if err != nil {
		t.Fatalf("LoadInstallModel: %v", err)
	}
	names := func(n int, f func(int) string) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = f(i)
		}
		return out
	}
	if got := names(len(cat.Artifacts), func(i int) string { return cat.Artifacts[i].Manifest.Name }); !reflect.DeepEqual(got, []string{"fixture-cli-mcp", "fixture-guard", "fixture-skill"}) {
		t.Fatalf("artifacts = %v", got)
	}
	if got := names(len(cat.Packages), func(i int) string { return cat.Packages[i].Manifest.Name }); !reflect.DeepEqual(got, []string{"fixture-cli", "fixture-kit", "fixture-scan"}) {
		t.Fatalf("packages = %v", got)
	}
	if got := names(len(cat.Profiles), func(i int) string { return cat.Profiles[i].Manifest.Name }); !reflect.DeepEqual(got, []string{"fixture-core", "fixture-full"}) {
		t.Fatalf("profiles = %v", got)
	}
	if len(cat.Plugins) != 1 || cat.Plugins[0].Manifest.Name != "fixture-plugin" || len(cat.Legacy.Recipes) != 0 || len(cat.Legacy.Artifacts) != 0 || len(cat.Legacy.Profiles) != 0 || len(cat.Legacy.Packages) != 0 {
		t.Fatalf("plugins/legacy slots: %+v", cat.Legacy)
	}
	abs, _ := filepath.Abs(installModelFixtureRoot)
	if cat.Artifacts[0].Source.LocalDir != filepath.Join(abs, "artifacts", "mcp", "fixture-cli-mcp") || cat.Packages[0].Source.LocalDir != filepath.Join(abs, "packages", "fixture-cli") || cat.Profiles[0].Source.LocalDir != filepath.Join(abs, "profiles") || cat.Plugins[0].Source.LocalDir != filepath.Join(abs, "plugins") {
		t.Fatalf("source provenance: %+v %+v %+v %+v", cat.Artifacts[0].Source, cat.Packages[0].Source, cat.Profiles[0].Source, cat.Plugins[0].Source)
	}
	if cat.Artifacts[0].Manifest.Mcp == nil || cat.Profiles[1].Manifest.Layers.Tools[0].Origin != manifest.OriginBrew {
		t.Fatalf("install-model fields lost: %+v %+v", cat.Artifacts[0].Manifest, cat.Profiles[1].Manifest.Layers)
	}
	scan := cat.Packages[2].Manifest
	if scan.From.Github == nil || scan.From.Github.Pins == nil || pins.ValidateIntegrity(*scan.From.Github.Pins) != nil || cat.Packages[1].Manifest.From.Patronus.Pins == nil {
		t.Fatalf("marked pins not carried: %+v", scan.From)
	}
	item, ok := cat.InstallModelItem("fixture-cli")
	if !ok || item.Family != manifest.FamilyPackage || !reflect.DeepEqual(item.Origins, []string{"npm", "brew", "mise"}) || !reflect.DeepEqual(item.Requires, []string{"package:fixture-scan"}) || !strings.HasSuffix(item.Source, filepath.Join("packages", "fixture-cli")) {
		t.Fatalf("InstallModelItem(fixture-cli) = %+v %v", item, ok)
	}
	if _, ok := cat.InstallModelItem("fixture-core"); ok {
		t.Fatal("profiles are not requires targets")
	}
	if got := cat.InstallModelNames(); !reflect.DeepEqual(got, []string{"fixture-cli-mcp", "fixture-guard", "fixture-skill", "fixture-cli", "fixture-kit", "fixture-scan"}) {
		t.Fatalf("InstallModelNames = %v", got)
	}
	if got := cat.ItemNames(); !reflect.DeepEqual(got, cat.InstallModelNames()) {
		t.Fatalf("ItemNames = %v", got)
	}
	if deps, ok := cat.Deps("fixture-cli"); !ok || !reflect.DeepEqual(deps, []string{"package:fixture-scan"}) {
		t.Fatalf("Deps(fixture-cli) = %v %v", deps, ok)
	}
	if _, ok := cat.Deps("fixture-core"); ok {
		t.Fatal("Deps resolves a profile")
	}
	closure, err := requires.ExpandInstallModel([]string{"fixture-skill", "fixture-guard", "fixture-kit"}, cat.InstallModelItem)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"fixture-scan", "fixture-cli", "fixture-cli-mcp", "fixture-skill", "fixture-guard", "fixture-kit"}; !reflect.DeepEqual(closure, want) {
		t.Fatalf("closure = %v, want %v", closure, want)
	}
	if cat.FindPackage("fixture-kit") == nil || cat.FindInstallModelArtifact("fixture-guard") == nil || cat.FindInstallModelProfile("fixture-full") == nil || cat.FindPackage("fixture-guard") != nil {
		t.Fatal("finders")
	}
}

// TestLoadInstallModelRejectsLegacyRecipes: a recipe manifest anywhere in
// the catalogue (the retired recipes/ directory, a package or an artifact
// location) fails as a LegacyCatalogError naming the root and asking the
// maintainer to convert, never advertising installed-state migration.
func TestLoadInstallModelRejectsLegacyRecipes(t *testing.T) {
	legacyRecipe := "apiVersion: patronus/v2\nfamily: recipe\nrole: tools\nname: fixture-old\nversion: 1.0.0\ndescription: legacy\n"
	cases := map[string]string{
		"recipe-directory":   "recipes/fixture-old.yaml",
		"recipe-as-package":  "packages/fixture-old/patronus.yaml",
		"recipe-as-artifact": "artifacts/misc/fixture-old/patronus.yaml",
	}
	for name, rel := range cases {
		t.Run(name, func(t *testing.T) {
			root := installModelCopy(t)
			installModelWrite(t, root, rel, legacyRecipe)
			_, err := LoadInstallModel(context.Background(), root)
			var le *LegacyCatalogError
			if !errors.As(err, &le) || le.Root != root || le.Path != rel {
				t.Fatalf("want LegacyCatalogError for %s under %s, got %v", rel, root, err)
			}
			msg := err.Error()
			if !strings.Contains(msg, root) || !strings.Contains(msg, "fixture-old") || !strings.Contains(msg, "maintainer") || strings.Contains(msg, "migrate install-model") {
				t.Fatalf("legacy diagnostic: %s", msg)
			}
		})
	}
}

// TestLoadInstallModelRejectsInvalidCatalogues: duplicate names, missing
// package edges, invalid origins, missing integrity marks, altered marked
// pins, unpinned placed packages, dangling command exports and unresolvable
// profile selections each fail through the one entrypoint with a diagnostic
// naming the fault.
func TestLoadInstallModelRejectsInvalidCatalogues(t *testing.T) {
	cases := map[string]struct {
		edit func(t *testing.T, root string)
		want []string
	}{
		"duplicate-artifact-name": {func(t *testing.T, root string) {
			installModelEdit(t, root, "artifacts/hooks/fixture-guard/patronus.yaml", "name: fixture-guard", "name: fixture-skill")
		}, []string{"fixture-skill", "more than once"}},
		"artifact-package-shared-name": {func(t *testing.T, root string) {
			installModelEdit(t, root, "artifacts/hooks/fixture-guard/patronus.yaml", "name: fixture-guard", "name: fixture-scan")
		}, []string{"fixture-scan", "never share a name"}},
		"plugin-shared-name": {func(t *testing.T, root string) {
			installModelEdit(t, root, "plugins/fixture-plugin.yaml", "name: fixture-plugin", "name: fixture-kit")
		}, []string{"fixture-kit", "plugin"}},
		"missing-package-edge": {func(t *testing.T, root string) {
			installModelEdit(t, root, "artifacts/hooks/fixture-guard/patronus.yaml", "requires: [package:fixture-scan]", "requires: [package:fixture-gone]")
			installModelEdit(t, root, "artifacts/hooks/fixture-guard/patronus.yaml", "{package:fixture-scan:command}", "{package:fixture-gone:command}")
		}, []string{"fixture-guard", "fixture-gone", "unknown item"}},
		"family-mismatch-edge": {func(t *testing.T, root string) {
			installModelEdit(t, root, "artifacts/skills/fixture-skill/patronus.yaml", "requires: [artifact:fixture-cli-mcp]", "requires: [package:fixture-cli-mcp]")
		}, []string{"fixture-skill", "is a artifact"}},
		"unqualified-edge": {func(t *testing.T, root string) {
			installModelEdit(t, root, "artifacts/hooks/fixture-guard/patronus.yaml", "requires: [package:fixture-scan]", "requires: [fixture-scan]")
		}, []string{"fixture-guard", `"fixture-scan"`}},
		"unknown-origin-segment": {func(t *testing.T, root string) {
			installModelEdit(t, root, "artifacts/mcp/fixture-cli-mcp/patronus.yaml", "package:fixture-cli:brew", "package:fixture-cli:cargo")
		}, []string{"fixture-cli-mcp", "cargo"}},
		"undeclared-origin-segment": {func(t *testing.T, root string) {
			installModelEdit(t, root, "artifacts/mcp/fixture-cli-mcp/patronus.yaml", "package:fixture-cli:brew", "package:fixture-cli:uv")
		}, []string{"fixture-cli-mcp", "uv", "npm, brew, mise"}},
		"unknown-origin-block": {func(t *testing.T, root string) {
			installModelEdit(t, root, "packages/fixture-cli/patronus.yaml", "  mise:\n", "  cargo:\n")
		}, []string{"fixture-cli", "cargo"}},
		"missing-integrity-marks": {func(t *testing.T, root string) {
			installModelEdit(t, root, "packages/fixture-scan/patronus.yaml", "      integrity: sha256:f3e3cec56ba2c522ce2c5cc89c94d5dc34400be913e5967e4284992a8ec6cc66\n", "")
		}, []string{"fixture-scan", "integrity mark missing"}},
		"altered-marked-pin": {func(t *testing.T, root string) {
			installModelEdit(t, root, "packages/fixture-scan/patronus.yaml", "sha256:c81e652244af85ef15d17c5bdbf487634ba818dba6961474c0fd398d8f1de10b", "sha256:c81e652244af85ef15d17c5bdbf487634ba818dba6961474c0fd398d8f1de10c")
		}, []string{"fixture-scan", "does not match", "linux/arm64"}},
		"unpinned-placed-package": {func(t *testing.T, root string) {
			installModelWrite(t, root, "packages/fixture-raw/patronus.yaml", "apiVersion: patronus/v4\nfamily: package\nrole: tools\nname: fixture-raw\nversion: 1.0.0\ndescription: invented unpinned file\nfrom:\n  github:\n    repository: fixture-org/fixture-raw\n    path: bin/raw\n    commit: 0123456789abcdef0123456789abcdef01234567\nplatforms: [linux]\ncommands:\n  - name: fixture-raw\n")
		}, []string{"fixture-raw", "pins"}},
		"missing-command-export": {func(t *testing.T, root string) {
			installModelEdit(t, root, "artifacts/mcp/fixture-cli-mcp/patronus.yaml", "{package:fixture-cli:command:fixture-cli-mcp}", "{package:fixture-cli:command:fixture-nope}")
		}, []string{"fixture-cli-mcp", "fixture-nope"}},
		"default-export-on-commandless-package": {func(t *testing.T, root string) {
			// fixture-kit is a valid tree package that exports no command; an
			// artifact with a matching edge names its default command. Every
			// other manifest stays valid, so the only fault is this reference.
			installModelEdit(t, root, "artifacts/hooks/fixture-guard/patronus.yaml", "requires: [package:fixture-scan]", "requires: [package:fixture-kit]")
			installModelEdit(t, root, "artifacts/hooks/fixture-guard/patronus.yaml", "{package:fixture-scan:command}", "{package:fixture-kit:command}")
		}, []string{"artifact fixture-guard", "{package:fixture-kit:command}", "fixture-kit", "exports no command"}},
		"profile-extends-unknown": {func(t *testing.T, root string) {
			installModelEdit(t, root, "profiles/fixture-full.yaml", "extends: fixture-core", "extends: fixture-nope")
		}, []string{"fixture-full", "fixture-nope"}},
		"profile-origin-undeclared": {func(t *testing.T, root string) {
			installModelEdit(t, root, "profiles/fixture-full.yaml", "{name: fixture-cli@codex, origin: brew}", "{name: fixture-cli@codex, origin: uv}")
		}, []string{"fixture-full", "uv", "npm, brew, mise"}},
		"profile-origin-on-unknown-name": {func(t *testing.T, root string) {
			installModelEdit(t, root, "profiles/fixture-full.yaml", "{name: fixture-cli@codex, origin: brew}", "{name: fixture-nope@codex, origin: brew}")
		}, []string{"fixture-full", "fixture-nope", "origin"}},
		"profile-origin-on-plugin": {func(t *testing.T, root string) {
			installModelEdit(t, root, "profiles/fixture-full.yaml", "{name: fixture-cli@codex, origin: brew}", "{name: fixture-plugin, origin: brew}")
		}, []string{"fixture-full", "fixture-plugin", "origin"}},
		"profile-origin-on-artifact": {func(t *testing.T, root string) {
			installModelEdit(t, root, "profiles/fixture-core.yaml", "capabilities: [fixture-skill]", "capabilities: [{name: fixture-skill, origin: npm}]")
		}, []string{"fixture-core", "fixture-skill", "artifact"}},
		"duplicate-profile-name": {func(t *testing.T, root string) {
			installModelWrite(t, root, "profiles/fixture-dup.yaml", "apiVersion: patronus/v2\nfamily: profile\nrole: lifecycle\nname: fixture-core\nversion: 1.1.0\nsummary: invented duplicate\nlayers:\n  capabilities: [fixture-skill]\n")
		}, []string{"fixture-core", "profiles/fixture-core.yaml", "profiles/fixture-dup.yaml"}},
		"duplicate-plugin-name": {func(t *testing.T, root string) {
			installModelWrite(t, root, "plugins/fixture-dup.yaml", "apiVersion: patronus/v2\nfamily: plugin\nname: fixture-plugin\nversion: 1.1.0\ndescription: invented duplicate\n")
		}, []string{"fixture-plugin", "plugins/fixture-plugin.yaml", "plugins/fixture-dup.yaml"}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			root := installModelCopy(t)
			tc.edit(t, root)
			_, err := LoadInstallModel(context.Background(), root)
			if err == nil {
				t.Fatalf("invalid catalogue accepted")
			}
			for _, w := range tc.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("message lacks %q: %s", w, err)
				}
			}
			var le *LegacyCatalogError
			if errors.As(err, &le) {
				t.Fatalf("a non-recipe fault classified as legacy: %v", err)
			}
			if strings.Contains(err.Error(), "migrate install-model") {
				t.Fatalf("a catalogue fault must not advertise installed-state migration: %v", err)
			}
		})
	}
}

// TestLoadInstallModelHonoursContext: a cancelled context stops the load.
func TestLoadInstallModelHonoursContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := LoadInstallModel(ctx, installModelFixtureRoot); !errors.Is(err, context.Canceled) {
		t.Fatalf("want context.Canceled, got %v", err)
	}
}

// TestLoadInstallModelRequiresReadableRoot (F18): a missing or unreadable
// catalogue root is an error naming it, never an empty catalogue; a
// discovery failure inside the tree propagates instead of being read as an
// empty section.
func TestLoadInstallModelRequiresReadableRoot(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")
	_, err := LoadInstallModel(context.Background(), missing)
	if err == nil || !errors.Is(err, fs.ErrNotExist) || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("missing root: %v", err)
	}
	file := filepath.Join(t.TempDir(), "root.yaml")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadInstallModel(context.Background(), file); err == nil || !strings.Contains(err.Error(), "directory") {
		t.Fatalf("file as root: %v", err)
	}
	if os.Geteuid() == 0 {
		t.Skip("permission probes are meaningless as root")
	}
	root := installModelCopy(t)
	sealed := filepath.Join(root, "packages")
	if err := os.Chmod(sealed, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(sealed, 0o755) })
	if _, err := LoadInstallModel(context.Background(), root); err == nil || !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("unreadable section read as empty: %v", err)
	}
}

// TestLoadInstallModelSkipsBuildDescriptorOnlyDirectories (F25): a package
// directory holding only a build descriptor (package.yaml) is not an
// installable; the otherwise valid catalogue loads and lists no such package.
func TestLoadInstallModelSkipsBuildDescriptorOnlyDirectories(t *testing.T) {
	root := installModelCopy(t)
	installModelWrite(t, root, "packages/fixture-descriptor-only/package.yaml", "schemaVersion: 1\nname: fixture-descriptor-only\nversion: 1.0.0\n")
	cat, err := LoadInstallModel(context.Background(), root)
	if err != nil {
		t.Fatalf("descriptor-only directory broke the load: %v", err)
	}
	if cat.FindPackage("fixture-descriptor-only") != nil {
		t.Fatal("a build descriptor was loaded as a package")
	}
	if got := len(cat.Packages); got != 3 {
		t.Fatalf("packages = %d, want the fixture's 3", got)
	}
}
