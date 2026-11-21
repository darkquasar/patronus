package provision_test

import (
	"strings"
	"testing"

	"github.com/darkquasar/patronus/internal/lock"
	"github.com/darkquasar/patronus/internal/manifest"
	"github.com/darkquasar/patronus/internal/pins"
	"github.com/darkquasar/patronus/internal/provision"
	"github.com/darkquasar/patronus/internal/registry"
)

// TestLockSelectionFillsInstallModelLockEntries (IM-33, AC-10): the closure's
// lock selection data for a package and the artifact that pulled it fills
// lock v5 entries that the lock validator accepts once the lock writer adds
// the manifest digests; placed packages carry the host pin digest, delegated
// ones none. This proves the data shape against the real lock contract from
// outside the package (lock imports profile, which imports provision).
func TestLockSelectionFillsInstallModelLockEntries(t *testing.T) {
	set, err := pins.Mark(pins.PinSet{Encoding: pins.EncodingVersion, Origin: manifest.OriginGithub, Identity: "fixture-org/fixture-scan", Platforms: []string{"linux/amd64"}, Pins: []pins.Pin{{Platform: "linux/amd64", URL: "https://fixture.invalid/v1/fixture-scan-linux-amd64.tar.gz", Member: "fixture-scan", SHA256: "sha256:" + strings.Repeat("11", 32), Provenance: pins.Provenance{Method: pins.MethodChecksums, Ref: "v1.0.0", Retrieved: "2026-11-21"}}}})
	if err != nil {
		t.Fatal(err)
	}
	scan := manifest.Package{Meta: manifest.Meta{Family: manifest.FamilyPackage, Name: "fixture-scan"}, From: manifest.From{Github: &manifest.GithubOrigin{Repository: "fixture-org/fixture-scan", Release: "v1.0.0", Assets: map[string]string{"linux/amd64": "fixture-scan-linux-amd64.tar.gz"}, Member: "fixture-scan", Pins: &set}}, Platforms: []string{"linux/amd64"}, Commands: []manifest.CommandExport{{Name: "fixture-scan"}}}
	cli := manifest.Package{Meta: manifest.Meta{Family: manifest.FamilyPackage, Name: "fixture-cli"}, From: manifest.From{Brew: &manifest.BrewOrigin{Formula: "fixture-cli"}}, Platforms: []string{"linux"}}
	hook := &manifest.InstallModelArtifact{Artifact: manifest.Artifact{Meta: manifest.Meta{Family: manifest.FamilyArtifact, Name: "fixture-hook", Requires: []string{"package:fixture-scan", "package:fixture-cli"}}, Type: manifest.TypeHook}}
	cat := &registry.InstallModelCatalog{
		Packages:  []registry.PackageEntry{{Manifest: &scan}, {Manifest: &cli}},
		Artifacts: []registry.InstallModelArtifactEntry{{Manifest: hook}},
	}
	writable := true
	plan, err := provision.Prepare(cat, provision.Request{Target: "claude", Scope: provision.ScopeProject, Platform: "linux/amd64", Seeds: []string{"fixture-hook"}, Present: func(string) bool { return true }, GlobalWritable: &writable})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Lock) != 3 {
		t.Fatalf("lock selection = %+v", plan.Lock)
	}
	doc := lock.LockV5{Version: lock.InstallModelVersion, Target: "claude", Generated: "2026-11-21T00:00:00Z"}
	for _, ls := range plan.Lock {
		doc.Entries = append(doc.Entries, lock.EntryV5{
			Entry:     lock.Entry{Name: ls.Name, Kind: string(ls.Family), Source: ls.Source, SHA256: "sha256:" + strings.Repeat("cd", 32)},
			Origin:    ls.Origin,
			Reference: ls.Reference,
			PinDigest: ls.PinDigest,
		})
	}
	if err := doc.Validate(); err != nil {
		t.Fatalf("lock built from the selection data rejected: %v\n%+v", err, doc.Entries)
	}
	byName := map[string]lock.EntryV5{}
	for _, e := range doc.Entries {
		byName[e.Name] = e
	}
	if e := byName["fixture-scan"]; e.Origin != manifest.OriginGithub || e.Reference != "fixture-org/fixture-scan@v1.0.0" || e.PinDigest != "sha256:"+strings.Repeat("11", 32) {
		t.Fatalf("placed package entry: %+v", e)
	}
	if e := byName["fixture-cli"]; e.Origin != manifest.OriginBrew || e.Reference != "fixture-cli" || e.PinDigest != "" {
		t.Fatalf("delegated package entry: %+v", e)
	}
	if e := byName["fixture-hook"]; e.Kind != "artifact" || e.Origin != "" || e.Reference != "" || e.PinDigest != "" {
		t.Fatalf("artifact entry: %+v", e)
	}
	data, err := doc.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lock.DecodeV5(data); err != nil {
		t.Fatalf("round-trip: %v", err)
	}
}
