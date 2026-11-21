package registry

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/darkquasar/patronus/internal/manifest"
)

const fixtureIndexMcpYAML = `apiVersion: patronus/v2
family: artifact
type: mcp
role: tools
name: fixture-cli-mcp
version: 1.0.0
description: invented mcp wiring
targets: [claude, codex]
requires: [package:fixture-cli]
needs: [git]
mcp:
  transport: stdio
  command: "{package:fixture-cli:command}"
  args:
    - --stdio
    - {claude: claude-code, codex: codex}
`

const fixtureIndexProfileYAML = `apiVersion: patronus/v2
family: profile
role: lifecycle
name: fixture-profile
version: 1.0.0
layers:
  tools:
    - {name: fixture-cli@claude, origin: npm}
  memory: fixture-cli
`

func fixtureIndexV3(t *testing.T) IndexV3 {
	t.Helper()
	art, err := manifest.DecodeInstallModelArtifact([]byte(fixtureIndexMcpYAML))
	if err != nil {
		t.Fatal(err)
	}
	prof, err := manifest.DecodeInstallModelProfile([]byte(fixtureIndexProfileYAML))
	if err != nil {
		t.Fatal(err)
	}
	return IndexV3{
		SchemaVersion: InstallModelIndexSchemaVersion,
		Generated:     "2026-11-20T00:00:00Z",
		Artifacts:     []IndexInstallModelArtifact{{Manifest: art, Tarball: Tarball{URL: "https://fixture.invalid/fixture-cli-mcp-1.0.0.tar.gz", SHA256: "sha256:" + strings.Repeat("ab", 32)}}},
		Packages:      []IndexPackage{{Manifest: fixturePackage()}},
		Profiles:      []IndexInstallModelProfile{{Manifest: prof}},
		Plugins:       []IndexPlugin{{Manifest: &manifest.Plugin{Meta: manifest.Meta{APIVersion: manifest.APIVersion, Family: manifest.FamilyPlugin, Name: "fixture-plugin", Version: "1.0.0"}}}},
	}
}

// TestIndexV3CarriesInstallModelFamilies (finding 5): schema 3 carries mcp
// artifacts and origin-bearing profile selections through marshal, decode and
// the standalone catalogue conversion without loss.
func TestIndexV3CarriesInstallModelFamilies(t *testing.T) {
	ix := fixtureIndexV3(t)
	data, err := ix.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"mcp": {`, `"needs": [`, `"args": [`, `"claude": "claude-code"`, `"origin": "npm"`, `"memory": "fixture-cli"`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("index JSON lacks %s:\n%s", want, data)
		}
	}
	back, err := DecodeIndexV3(data)
	if err != nil {
		t.Fatalf("DecodeIndexV3: %v", err)
	}
	art := back.Artifacts[0].Manifest
	if art.Mcp == nil || art.Mcp.Command != "{package:fixture-cli:command}" || len(art.Mcp.Args) != 2 || art.Mcp.Args[1].PerTarget["codex"] != "codex" || len(art.Needs) != 1 {
		t.Fatalf("mcp artifact lost fields through schema 3: %+v", art)
	}
	prof := back.Profiles[0].Manifest
	if len(prof.Layers.Tools) != 1 || prof.Layers.Tools[0] != (manifest.Selection{Name: "fixture-cli@claude", Origin: manifest.OriginNpm}) || prof.Layers.Memory != (manifest.Selection{Name: "fixture-cli"}) {
		t.Fatalf("profile selections lost through schema 3: %+v", prof.Layers)
	}
	cat := back.ToCatalog()
	if len(cat.Artifacts) != 1 || cat.Artifacts[0].Manifest != art || cat.Artifacts[0].Source.TarballURL == "" || cat.Artifacts[0].Source.SHA256 == "" {
		t.Fatalf("ToCatalog lost the mcp artifact or its source: %+v", cat.Artifacts)
	}
	if len(cat.Profiles) != 1 || cat.Profiles[0].Manifest != prof {
		t.Fatalf("ToCatalog lost the profile: %+v", cat.Profiles)
	}
	if len(cat.Packages) != 1 || cat.Packages[0].Manifest.Name != "fixture-cli" || len(cat.Plugins) != 1 || len(cat.Legacy.Recipes) != 0 {
		t.Fatalf("ToCatalog packages/plugins: %+v", cat.Legacy)
	}
	var generic map[string]any
	if err := json.Unmarshal(data, &generic); err != nil {
		t.Fatal(err)
	}
	if _, ok := generic["recipes"]; ok {
		t.Fatal("schema 3 encodes a recipes section")
	}
}

// TestIndexV3ValidatesEverySection (finding 7): presence, family, version and
// the applicable item validator apply to every section before the index is
// returned, and published packages carry their pins (finding 8).
func TestIndexV3ValidatesEverySection(t *testing.T) {
	ix := fixtureIndexV3(t)
	data, err := ix.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	textCases := map[string]struct{ old, replacement, want string }{
		"artifact-recipe-family":        {`"family": "artifact"`, `"family": "recipe"`, "recipe"},
		"artifact-unqualified-requires": {`"package:fixture-cli"`, `"fixture-cli"`, "fixture-cli"},
		"artifact-nil-manifest":         {`"artifacts": [`, `"artifacts": [{"manifest": null}, `, "artifact"},
		"profile-nil-manifest":          {`"profiles": [`, `"profiles": [{"manifest": null}, `, "profile"},
		"profile-unknown-origin":        {`"origin": "npm"`, `"origin": "cargo"`, "cargo"},
		"profile-wrong-family":          {`"family": "profile"`, `"family": "plugin"`, "fixture-profile"},
		"plugin-nil-manifest":           {`"plugins": [`, `"plugins": [{"manifest": null}, `, "plugin"},
		"package-unknown-origin-key":    {`"npm": {`, `"cargo": {"reference": "x"}, "npm": {`, "cargo"},
	}
	for name, tc := range textCases {
		t.Run(name, func(t *testing.T) {
			mutated := strings.Replace(text, tc.old, tc.replacement, 1)
			if mutated == text {
				t.Fatalf("fixture lacks %q:\n%s", tc.old, text)
			}
			_, err := DecodeIndexV3([]byte(mutated))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("invalid %s accepted or not attributed: %v", name, err)
			}
		})
	}
	structCases := map[string]struct {
		edit func(*IndexV3)
		want string
	}{
		"artifact-partial-per-target-arg": {func(ix *IndexV3) {
			ix.Artifacts[0].Manifest.Mcp.Args[1].PerTarget = map[string]string{"claude": "claude-code"}
		}, "codex"},
		"plugin-missing-version":  {func(ix *IndexV3) { ix.Plugins[0].Manifest.Version = "" }, "fixture-plugin"},
		"plugin-wrong-family":     {func(ix *IndexV3) { ix.Plugins[0].Manifest.Family = manifest.FamilyArtifact }, "fixture-plugin"},
		"profile-missing-version": {func(ix *IndexV3) { ix.Profiles[0].Manifest.Version = "" }, "fixture-profile"},
	}
	for name, tc := range structCases {
		t.Run(name, func(t *testing.T) {
			ix := fixtureIndexV3(t)
			tc.edit(&ix)
			data, err := ix.Marshal()
			if err != nil {
				t.Fatal(err)
			}
			_, err = DecodeIndexV3(data)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("invalid %s accepted or not attributed: %v", name, err)
			}
		})
	}
	unpinned, err := manifest.DecodePackage([]byte(`apiVersion: patronus/v4
family: package
role: tools
name: engram-fixture
version: 1.0.0
description: invented placed tool
from:
  github:
    repository: fixture-org/engram-fixture
    release: v1.0.0
    assets:
      linux/amd64: engram-fixture-linux-amd64.tar.gz
    member: engram-fixture
platforms: [linux/amd64]
commands:
  - name: engram-fixture
`))
	if err != nil {
		t.Fatal(err)
	}
	ix = fixtureIndexV3(t)
	ix.Packages = append(ix.Packages, IndexPackage{Manifest: unpinned})
	data, err = ix.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeIndexV3(data); err == nil || !strings.Contains(err.Error(), "pins") {
		t.Fatalf("published placed package without pins accepted by the index: %v", err)
	}
}

// TestIndexV3RejectsRecipesSectionInAnySpelling (finding 30): the hard cut
// refuses the key whenever present, whatever its whitespace or value.
func TestIndexV3RejectsRecipesSectionInAnySpelling(t *testing.T) {
	ix := fixtureIndexV3(t)
	data, err := ix.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{"empty": `[]`, "spaced": `[ ]`, "null": `null`, "populated": `[{"manifest": {"name": "fx"}}]`} {
		t.Run(name, func(t *testing.T) {
			mutated := strings.Replace(string(data), `"packages": [`, `"recipes": `+value+`, "packages": [`, 1)
			_, err := DecodeIndexV3([]byte(mutated))
			if err == nil || !strings.Contains(err.Error(), "recipes") {
				t.Fatalf("recipes section %s accepted: %v", name, err)
			}
		})
	}
}
