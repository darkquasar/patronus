package provision

import (
	"context"
	"strings"
	"testing"

	"github.com/darkquasar/patronus/internal/packagebundle"
	"github.com/darkquasar/patronus/internal/pins"
)

func placedFixtureTreePins(tarGz []byte) pins.PinSet {
	return pins.PinSet{Encoding: pins.EncodingVersion, Origin: "github", Identity: "fixture-org/fixture-tree", Platforms: []string{"linux/amd64"},
		Pins: []pins.Pin{{URL: placedFixtureAssetURL("fixture-org/fixture-tree", "v1.0.0", "fixture-tree.tar.gz"), SHA256: pins.Sum(tarGz), Provenance: pins.Provenance{Method: pins.MethodMetadata, Ref: "v1.0.0", Retrieved: placedFixtureRetrieved}}}}
}

func TestPlacedObtainsOrdinaryGithubTreeWithExecutableIntent(t *testing.T) {
	tarGz := placedFixtureTarGz(t, []placedFixtureMember{
		{"bin/", 0755, placedFixtureDir, ""},
		{"bin/fixture-tree", 0755, 0, "#!/bin/sh\necho tree\n"},
		{"share/notes.md", 0644, 0, "invented notes\n"},
		{"lib/helper.sh", 0750, 0, "echo helper\n"},
	})
	set := placedFixtureTreePins(tarGz)
	pkg := placedFixturePackage(t, placedFixtureTreeYAML, set)
	fetch := &placedFixtureFetcher{bodies: map[string][]byte{set.Pins[0].URL: tarGz}}
	acq, err := (&Placed{Fetch: fetch}).Obtain(context.Background(), placedFixtureRequest(pkg, "github", "linux", "amd64"))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"bin/fixture-tree": true, "share/notes.md": false, "lib/helper.sh": true}
	if len(acq.Files) != len(want) {
		t.Fatalf("files = %+v", acq.Files)
	}
	for _, f := range acq.Files {
		exec, ok := want[f.Path]
		if !ok || f.Executable != exec || f.SHA256 != pins.Sum(f.Data) {
			t.Fatalf("member %+v (want executable=%v)", f, exec)
		}
	}
	if err := acq.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestPlacedObtainsFirstPartyKitWithoutImposingItOnGithubTrees(t *testing.T) {
	kit, err := packagebundle.Build(packagebundle.Identity{Name: "fixture-kit", Version: "1.0.0", OS: "darwin", Arch: "arm64"}, pins.Sum([]byte("source")), []packagebundle.File{
		{Path: "bin/fixture-kit", Mode: 0755, Data: []byte("#!/bin/sh\necho kit\n")},
		{Path: "README.md", Mode: 0644, Data: []byte("invented kit\n")},
	})
	if err != nil {
		t.Fatal(err)
	}
	url := "https://registry.patronus.quasarops.com/packages/fixture-kit/1.0.0/fixture-kit-1.0.0-darwin-arm64.tar.gz"
	set := pins.PinSet{Encoding: pins.EncodingVersion, Origin: "patronus", Identity: "fixture-kit", Platforms: []string{"darwin/arm64"},
		Pins: []pins.Pin{{URL: url, SHA256: pins.Sum(kit), Provenance: pins.Provenance{Method: pins.MethodCatalog, Retrieved: placedFixtureRetrieved}}}}
	pkg := placedFixturePackage(t, placedFixtureKitYAML, set)
	fetch := &placedFixtureFetcher{bodies: map[string][]byte{url: kit}}
	acq, err := (&Placed{Fetch: fetch}).Obtain(context.Background(), placedFixtureRequest(pkg, "patronus", "darwin", "arm64"))
	if err != nil {
		t.Fatal(err)
	}
	paths := map[string]bool{}
	for _, f := range acq.Files {
		paths[f.Path] = f.Executable
	}
	if len(paths) != 2 || !paths["bin/fixture-kit"] || paths["README.md"] {
		t.Fatalf("kit inventory = %+v", acq.Files)
	}
	if acq.Observation.Reference != "fixture-kit" {
		t.Fatalf("observation = %+v", acq.Observation)
	}

	// The same kit bytes served for another platform are refused by identity.
	otherYAML := strings.Replace(placedFixtureKitYAML, "platforms: [darwin/arm64]", "platforms: [linux/amd64]", 1)
	otherSet := set
	otherSet.Platforms = []string{"linux/amd64"}
	otherPkg := placedFixturePackage(t, otherYAML, otherSet)
	acq, err = (&Placed{Fetch: fetch}).Obtain(context.Background(), placedFixtureRequest(otherPkg, "patronus", "linux", "amd64"))
	placedFixtureError(t, acq, err, StageDecode, url)

	// An ordinary GitHub tree needs no package.json: the kit-shaped check is
	// not imposed on it (covered by the github tree test), and a GitHub tree
	// that happens to carry a package.json keeps it as content.
	tarGz := placedFixtureTarGz(t, []placedFixtureMember{{"bin/fixture-tree", 0755, 0, "x"}, {"package.json", 0644, 0, "{}"}})
	treeSet := placedFixtureTreePins(tarGz)
	treePkg := placedFixturePackage(t, placedFixtureTreeYAML, treeSet)
	acq, err = (&Placed{Fetch: &placedFixtureFetcher{bodies: map[string][]byte{treeSet.Pins[0].URL: tarGz}}}).Obtain(context.Background(), placedFixtureRequest(treePkg, "github", "linux", "amd64"))
	if err != nil || len(acq.Files) != 2 {
		t.Fatalf("github tree with package.json: %v %+v", err, acq.Files)
	}
}

func TestPlacedTreeRejectsHostileInventoriesBeforeReturningFiles(t *testing.T) {
	big := make([]placedFixtureMember, 0, PlacedLimits.Entries+2)
	big = append(big, placedFixtureMember{"bin/fixture-tree", 0755, 0, "x"})
	for i := 0; i <= PlacedLimits.Entries; i++ {
		big = append(big, placedFixtureMember{"f" + strings.Repeat("a", i%50) + string(rune('a'+i%26)) + strings.Repeat("b", i/26), 0644, 0, "x"})
	}
	cases := []struct {
		name    string
		members []placedFixtureMember
		want    string
	}{
		{"traversal", []placedFixtureMember{{"bin/fixture-tree", 0755, 0, "x"}, {"../escape", 0644, 0, "x"}}, "unsafe"},
		{"duplicate", []placedFixtureMember{{"bin/fixture-tree", 0755, 0, "x"}, {"bin/fixture-tree", 0755, 0, "y"}}, "duplicate"},
		{"case collision", []placedFixtureMember{{"bin/fixture-tree", 0755, 0, "x"}, {"bin/Fixture-Tree", 0755, 0, "y"}}, "case"},
		{"symlink", []placedFixtureMember{{"bin/fixture-tree", 0755, 0, "x"}, {"bin/link", 0777, placedFixtureSymlink, ""}}, "type"},
		{"hard link", []placedFixtureMember{{"bin/fixture-tree", 0755, 0, "x"}, {"bin/hard", 0644, placedFixtureLink, ""}}, "type"},
		{"windows reserved", []placedFixtureMember{{"bin/fixture-tree", 0755, 0, "x"}, {"docs/CON.txt", 0644, 0, "x"}}, "Windows"},
		{"trailing dot", []placedFixtureMember{{"bin/fixture-tree", 0755, 0, "x"}, {"docs/notes.", 0644, 0, "x"}}, "Windows"},
		{"backslash", []placedFixtureMember{{"bin/fixture-tree", 0755, 0, "x"}, {"docs\\notes", 0644, 0, "x"}}, "unsafe"},
		{"missing export", []placedFixtureMember{{"bin/other", 0755, 0, "x"}}, "fixture-tree"},
		{"entry bound", big, "limit"},
		{"directory case collision", []placedFixtureMember{{"Bin/", 0755, placedFixtureDir, ""}, {"bin/fixture-tree", 0755, 0, "x"}}, "case"},
		{"directory reserved spelling", []placedFixtureMember{{"docs./", 0755, placedFixtureDir, ""}, {"bin/fixture-tree", 0755, 0, "x"}}, "Windows"},
		{"path bytes ceiling", []placedFixtureMember{{"bin/fixture-tree", 0755, 0, "x"}, {"docs/" + strings.Repeat("n", 600), 0644, 0, "x"}}, "path"},
		{"export without executable intent", []placedFixtureMember{{"bin/fixture-tree", 0644, 0, "x"}}, "executable"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tarGz := placedFixtureTarGz(t, tc.members)
			set := placedFixtureTreePins(tarGz)
			pkg := placedFixturePackage(t, placedFixtureTreeYAML, set)
			fetch := &placedFixtureFetcher{bodies: map[string][]byte{set.Pins[0].URL: tarGz}}
			acq, err := (&Placed{Fetch: fetch}).Obtain(context.Background(), placedFixtureRequest(pkg, "github", "linux", "amd64"))
			placedFixtureError(t, acq, err, StageDecode, set.Pins[0].URL)
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %v does not mention %q", err, tc.want)
			}
		})
	}
	// Oversized payload: refused by the fetch bound before any decode.
	huge := placedFixtureTarGz(t, []placedFixtureMember{{"bin/fixture-tree", 0755, 0, strings.Repeat("x", 2048)}})
	set := placedFixtureTreePins(huge)
	pkg := placedFixturePackage(t, placedFixtureTreeYAML, set)
	small := PlacedLimits
	small.CompressedBytes = 64
	acq, err := (&Placed{Fetch: &placedFixtureFetcher{bodies: map[string][]byte{set.Pins[0].URL: huge}}, Limits: small}).Obtain(context.Background(), placedFixtureRequest(pkg, "github", "linux", "amd64"))
	placedFixtureError(t, acq, err, StageFetch, set.Pins[0].URL)
}

func TestPlacedFilesDetectReadbackMismatch(t *testing.T) {
	script := "#!/bin/sh\necho fixture tk\n"
	url := "https://raw.githubusercontent.com/fixture-org/fixture-tk/0123456789abcdef0123456789abcdef01234567/tk"
	set := pins.PinSet{Encoding: pins.EncodingVersion, Origin: "github", Identity: "fixture-org/fixture-tk",
		Platforms: []string{"linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64", "windows/amd64", "windows/arm64"},
		Pins:      []pins.Pin{{URL: url, SHA256: pins.Sum([]byte(script)), Provenance: pins.Provenance{Method: pins.MethodComputed, Ref: "0123456789abcdef0123456789abcdef01234567", Retrieved: placedFixtureRetrieved}}}}
	pkg := placedFixturePackage(t, placedFixtureScriptYAML, set)
	acq, err := (&Placed{Fetch: &placedFixtureFetcher{bodies: map[string][]byte{url: []byte(script)}}}).Obtain(context.Background(), placedFixtureRequest(pkg, "github", "linux", "amd64"))
	if err != nil {
		t.Fatal(err)
	}
	acq.Files[0].Data = []byte("#!/bin/sh\necho altered after acquisition\n")
	if err := acq.Files[0].Validate(); err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("altered bytes still verified: %v", err)
	}
	if err := acq.Validate(); err == nil {
		t.Fatal("acquired payload with altered bytes passed the handoff contract")
	}
}

// TestPlacedTreeHonoursTighterCallerLimits (F24): both tree decoders apply
// the caller's tighter ceilings: a small first-party kit that exceeds a
// caller-specified expansion limit is refused, and an ordinary GitHub tree
// does not inherit the 32 MiB executable member allowance that binary
// placement grants.
func TestPlacedTreeHonoursTighterCallerLimits(t *testing.T) {
	kit, err := packagebundle.Build(packagebundle.Identity{Name: "fixture-kit", Version: "1.0.0", OS: "darwin", Arch: "arm64"}, pins.Sum([]byte("source")), []packagebundle.File{
		{Path: "bin/fixture-kit", Mode: 0755, Data: []byte(strings.Repeat("k", 3000))},
		{Path: "README.md", Mode: 0644, Data: []byte("invented kit\n")},
	})
	if err != nil {
		t.Fatal(err)
	}
	url := "https://registry.patronus.quasarops.com/packages/fixture-kit/1.0.0/fixture-kit-1.0.0-darwin-arm64.tar.gz"
	set := pins.PinSet{Encoding: pins.EncodingVersion, Origin: "patronus", Identity: "fixture-kit", Platforms: []string{"darwin/arm64"},
		Pins: []pins.Pin{{URL: url, SHA256: pins.Sum(kit), Provenance: pins.Provenance{Method: pins.MethodCatalog, Retrieved: placedFixtureRetrieved}}}}
	pkg := placedFixturePackage(t, placedFixtureKitYAML, set)
	tight := PlacedLimits
	tight.ExpandedBytes = 2048
	acq, err := (&Placed{Fetch: &placedFixtureFetcher{bodies: map[string][]byte{url: kit}}, Limits: tight}).Obtain(context.Background(), placedFixtureRequest(pkg, "patronus", "darwin", "arm64"))
	placedFixtureError(t, acq, err, StageDecode, url)
	if !strings.Contains(err.Error(), "limit") {
		t.Fatalf("kit over the caller's expansion limit: %v", err)
	}

	big := placedFixtureTarGz(t, []placedFixtureMember{{"bin/fixture-tree", 0755, 0, "x"}, {"share/blob", 0644, 0, strings.Repeat("\x00", int(packagebundle.DefaultLimits.FileBytes)+1)}})
	treeSet := placedFixtureTreePins(big)
	treePkg := placedFixturePackage(t, placedFixtureTreeYAML, treeSet)
	acq, err = (&Placed{Fetch: &placedFixtureFetcher{bodies: map[string][]byte{treeSet.Pins[0].URL: big}}}).Obtain(context.Background(), placedFixtureRequest(treePkg, "github", "linux", "amd64"))
	placedFixtureError(t, acq, err, StageDecode, treeSet.Pins[0].URL)
	if !strings.Contains(err.Error(), "limit") {
		t.Fatalf("tree member above the 16 MiB kit ceiling accepted under the binary allowance: %v", err)
	}
}
