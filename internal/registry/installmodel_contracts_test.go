package registry

import (
	"encoding/json"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/darkquasar/patronus/internal/manifest"
)

func fixturePackage() *manifest.Package {
	p, err := manifest.DecodePackage([]byte(`apiVersion: patronus/v4
family: package
role: tools
name: fixture-cli
version: 2.0.0
description: invented delegated tool
from:
  npm:
    reference: "@fixture/cli"
    version: 2.0.0
platforms: [linux, darwin, windows]
commands:
  - name: fixture-cli
`))
	if err != nil {
		panic(err)
	}
	return p
}

// TestCatalogPackagesFieldIsAdditive: the new Catalog.Packages field is
// omitted when empty, so every current loader and JSON output is unchanged,
// and existing name/dependency lookups do not yet dispatch over packages.
func TestCatalogPackagesFieldIsAdditive(t *testing.T) {
	empty, err := json.Marshal(&Catalog{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(empty), "packages") {
		t.Fatalf("empty catalog encodes packages: %s", empty)
	}
	cat := &Catalog{Packages: []PackageEntry{{Manifest: fixturePackage(), Source: Source{LocalDir: "/fixture/packages/fixture-cli"}}}}
	data, err := json.Marshal(cat)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"packages":[{"manifest":{"apiVersion":"patronus/v4"`) {
		t.Fatalf("packages not encoded: %s", data)
	}
	var back Catalog
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	if len(back.Packages) != 1 || back.Packages[0].Manifest.Name != "fixture-cli" || back.Packages[0].Source.LocalDir != "/fixture/packages/fixture-cli" {
		t.Fatalf("packages round-trip: %+v", back.Packages)
	}
	if names := cat.ItemNames(); len(names) != 0 {
		t.Fatalf("ItemNames dispatches over packages before integration: %v", names)
	}
	if _, ok := cat.Deps("fixture-cli"); ok {
		t.Fatal("Deps dispatches over packages before integration")
	}
}

// TestIndexV3DecodeAndLegacyGuards: schema 3 round-trips and converts to a
// catalog with packages; schemas 1/2 are refused before family decoding with a
// cache-refresh instruction; newer schemas ask for an upgrade; the legacy
// reader still refuses schema 3.
func TestIndexV3DecodeAndLegacyGuards(t *testing.T) {
	art := &manifest.InstallModelArtifact{Artifact: manifest.Artifact{Meta: manifest.Meta{APIVersion: manifest.APIVersion, Family: manifest.FamilyArtifact, Name: "fixture-skill", Version: "1.0.0", Description: "d", Role: manifest.RoleCapability}, Type: manifest.TypeSkill, Entry: "SKILL.md", Targets: []string{"claude"}}}
	ix := IndexV3{
		SchemaVersion: InstallModelIndexSchemaVersion,
		Generated:     "2026-11-20T00:00:00Z",
		Artifacts:     []IndexInstallModelArtifact{{Manifest: art, Tarball: Tarball{URL: "https://fixture.invalid/fixture-skill-1.0.0.tar.gz", SHA256: "sha256:" + strings.Repeat("ab", 32)}}},
		Packages:      []IndexPackage{{Manifest: fixturePackage()}},
		Profiles:      []IndexInstallModelProfile{{Manifest: &manifest.InstallModelProfile{Meta: manifest.Meta{APIVersion: manifest.APIVersion, Family: manifest.FamilyProfile, Name: "fixture-profile", Version: "1.0.0"}}}},
		Plugins:       []IndexPlugin{{Manifest: &manifest.Plugin{Meta: manifest.Meta{APIVersion: manifest.APIVersion, Family: manifest.FamilyPlugin, Name: "fixture-plugin", Version: "1.0.0"}}}},
	}
	data, err := ix.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"schemaVersion": 3`) || strings.Contains(string(data), `"recipes"`) {
		t.Fatalf("schema-3 index encodes the legacy family:\n%s", data)
	}
	back, err := DecodeIndexV3(data)
	if err != nil {
		t.Fatalf("DecodeIndexV3: %v", err)
	}
	if !reflect.DeepEqual(back, &ix) {
		t.Fatalf("round-trip changed the index:\n%s", data)
	}
	cat := back.ToCatalog()
	if len(cat.Packages) != 1 || cat.Packages[0].Manifest.Name != "fixture-cli" || len(cat.Legacy.Recipes) != 0 || cat.Artifacts[0].Source.TarballURL == "" {
		t.Fatalf("ToCatalog: %+v", cat)
	}
	if _, err := LoadIndex(data); err == nil || !strings.Contains(err.Error(), "upgrade patronus") {
		t.Fatalf("legacy reader accepted schema 3: %v", err)
	}

	for _, schema := range []int{0, 1, 2} {
		legacy := []byte(`{"schemaVersion":` + strconv.Itoa(schema) + `,"recipes":[{"manifest":{"apiVersion":"patronus/v2","family":"recipe","name":"fx","version":"1.0.0"}}]}`)
		_, err := DecodeIndexV3(legacy)
		var le *LegacyIndexError
		if err == nil || !errors.As(err, &le) || !strings.Contains(err.Error(), "patronus update") {
			t.Fatalf("schema %d: want LegacyIndexError with a cache-refresh instruction, got %v", schema, err)
		}
		if strings.Contains(err.Error(), "migrate") {
			t.Fatalf("schema %d: a legacy cache must not produce an installed-state migration instruction: %v", schema, err)
		}
	}
	if _, err := DecodeIndexV3([]byte(`{"schemaVersion":4}`)); err == nil || !strings.Contains(err.Error(), "upgrade patronus") {
		t.Fatalf("newer schema: %v", err)
	}
	mixed := strings.Replace(string(data), `"packages": [`, `"recipes": [{"manifest": {"name": "fx"}}], "packages": [`, 1)
	if _, err := DecodeIndexV3([]byte(mixed)); err == nil || !strings.Contains(err.Error(), "recipes") {
		t.Fatalf("mixed vocabulary accepted: %v", err)
	}
	bad := strings.Replace(string(data), `"family": "package"`, `"family": "recipe"`, 1)
	if _, err := DecodeIndexV3([]byte(bad)); err == nil || !strings.Contains(err.Error(), "fixture-cli") {
		t.Fatalf("invalid package entry accepted: %v", err)
	}
	collide := strings.Replace(string(data), `"name": "fixture-cli"`, `"name": "fixture-skill"`, 1)
	if _, err := DecodeIndexV3([]byte(collide)); err == nil || !strings.Contains(err.Error(), "fixture-skill") {
		t.Fatalf("shared artifact/package name accepted: %v", err)
	}
}
