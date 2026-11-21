package provision

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/darkquasar/patronus/internal/diff"
	"github.com/darkquasar/patronus/internal/pins"
)

func asPlacedError(err error) (*PlacedError, bool) {
	var pe *PlacedError
	ok := errors.As(err, &pe)
	return pe, ok
}

func TestPlacedObtainsBinaryFromArchiveUnderDeclaredName(t *testing.T) {
	linuxBin := "#!/bin/sh\necho fixture-cli linux\n"
	windowsBin := "MZ invented windows bytes"
	linuxTarGz := placedFixtureTarGz(t, []placedFixtureMember{{"fixture-cli-1.0.0/", 0755, placedFixtureDir, ""}, {"fixture-cli-1.0.0/fixture-cli", 0755, 0, linuxBin}, {"fixture-cli-1.0.0/LICENSE", 0644, 0, "invented"}})
	windowsZip := placedFixtureZip(t, "fixture-cli.exe", windowsBin)
	set := placedFixtureBinaryPins(linuxTarGz, windowsZip)
	pkg := placedFixturePackage(t, placedFixtureBinaryYAML, set)
	fetch := &placedFixtureFetcher{bodies: map[string][]byte{set.Pins[0].URL: linuxTarGz, set.Pins[1].URL: windowsZip}}
	p := &Placed{Fetch: fetch}

	acq, err := p.Obtain(context.Background(), placedFixtureRequest(pkg, "github", "linux", "amd64"))
	if err != nil {
		t.Fatal(err)
	}
	if len(acq.Files) != 1 || acq.Files[0].Path != "fixture-cli" || !acq.Files[0].Executable || string(acq.Files[0].Data) != linuxBin || acq.Files[0].SHA256 != pins.Sum([]byte(linuxBin)) {
		t.Fatalf("linux acquisition = %+v", acq.Files)
	}
	if acq.Observation.Origin != "github" || acq.Observation.Reference != "fixture-org/fixture-cli@v1.0.0" {
		t.Fatalf("observation = %+v", acq.Observation)
	}
	if err := acq.Validate(); err != nil {
		t.Fatalf("acquired payload fails the handoff contract: %v", err)
	}

	acq, err = p.Obtain(context.Background(), placedFixtureRequest(pkg, "github", "windows", "amd64"))
	if err != nil {
		t.Fatal(err)
	}
	if len(acq.Files) != 1 || acq.Files[0].Path != "fixture-cli.exe" || !acq.Files[0].Executable || string(acq.Files[0].Data) != windowsBin {
		t.Fatalf("windows acquisition = %+v", acq.Files)
	}
	if len(fetch.calls) != 2 {
		t.Fatalf("fetch calls = %v", fetch.calls)
	}
}

func TestPlacedObtainsRawScriptWithOnePinOnEveryPlatform(t *testing.T) {
	script := "#!/bin/sh\necho fixture tk\n"
	url := "https://raw.githubusercontent.com/fixture-org/fixture-tk/0123456789abcdef0123456789abcdef01234567/tk"
	set := pins.PinSet{Encoding: pins.EncodingVersion, Origin: "github", Identity: "fixture-org/fixture-tk",
		Platforms: []string{"linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64", "windows/amd64", "windows/arm64"},
		Pins:      []pins.Pin{{URL: url, SHA256: pins.Sum([]byte(script)), Provenance: pins.Provenance{Method: pins.MethodComputed, Ref: "0123456789abcdef0123456789abcdef01234567", Retrieved: placedFixtureRetrieved}}}}
	pkg := placedFixturePackage(t, placedFixtureScriptYAML, set)
	fetch := &placedFixtureFetcher{bodies: map[string][]byte{url: []byte(script)}}
	p := &Placed{Fetch: fetch}
	for _, host := range [][2]string{{"linux", "arm64"}, {"darwin", "arm64"}, {"windows", "amd64"}} {
		acq, err := p.Obtain(context.Background(), placedFixtureRequest(pkg, "github", host[0], host[1]))
		if err != nil {
			t.Fatalf("%s/%s: %v", host[0], host[1], err)
		}
		want := "tk"
		if host[0] == "windows" {
			want = "tk.exe"
		}
		if len(acq.Files) != 1 || acq.Files[0].Path != want || string(acq.Files[0].Data) != script || !acq.Files[0].Executable {
			t.Fatalf("%s/%s acquisition = %+v", host[0], host[1], acq.Files)
		}
	}
}

func TestPlacedAlteredDigestLeavesNothingAndNamesDigests(t *testing.T) {
	served := []byte("#!/bin/sh\necho not what was pinned\n")
	pinned := []byte("#!/bin/sh\necho fixture tk\n")
	url := "https://raw.githubusercontent.com/fixture-org/fixture-tk/0123456789abcdef0123456789abcdef01234567/tk"
	set := pins.PinSet{Encoding: pins.EncodingVersion, Origin: "github", Identity: "fixture-org/fixture-tk",
		Platforms: []string{"linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64", "windows/amd64", "windows/arm64"},
		Pins:      []pins.Pin{{URL: url, SHA256: pins.Sum(pinned), Provenance: pins.Provenance{Method: pins.MethodComputed, Ref: "0123456789abcdef0123456789abcdef01234567", Retrieved: placedFixtureRetrieved}}}}
	pkg := placedFixturePackage(t, placedFixtureScriptYAML, set)
	fetch := &placedFixtureFetcher{bodies: map[string][]byte{url: served}}
	acq, err := (&Placed{Fetch: fetch}).Obtain(context.Background(), placedFixtureRequest(pkg, "github", "linux", "amd64"))
	placedFixtureError(t, acq, err, StageDigest, url)
	var mismatch *DigestMismatchError
	if !errors.As(err, &mismatch) || mismatch.Expected != pins.Sum(pinned) || mismatch.Observed != pins.Sum(served) {
		t.Fatalf("mismatch error = %v", err)
	}
	if !strings.Contains(err.Error(), pins.Sum(pinned)) || !strings.Contains(err.Error(), pins.Sum(served)) {
		t.Fatalf("message lacks expected/observed digests: %v", err)
	}
}

func TestPlacedUnsupportedPlatformIsBlockedWithoutFetching(t *testing.T) {
	set := placedFixtureBinaryPins([]byte("linux"), []byte("windows"))
	pkg := placedFixturePackage(t, placedFixtureBinaryYAML, set)
	block := PlatformBlock(&pkg, "darwin", "arm64")
	if block == nil || block.Reason != diff.BlockPlatform || !strings.Contains(block.Detail, "darwin/arm64") || strings.Join(block.Tried, ",") != "linux/amd64,windows/amd64" {
		t.Fatalf("block = %+v", block)
	}
	if err := block.Validate(); err != nil {
		t.Fatal(err)
	}
	if PlatformBlock(&pkg, "linux", "amd64") != nil {
		t.Fatal("declared platform blocked")
	}
	if b := PlatformBlock(&pkg, "plan9", "amd64"); b == nil || b.Reason != diff.BlockPlatform {
		t.Fatalf("unsupported host not blocked: %+v", b)
	}
	fetch := &placedFixtureFetcher{bodies: map[string][]byte{}}
	acq, err := (&Placed{Fetch: fetch}).Obtain(context.Background(), placedFixtureRequest(pkg, "github", "darwin", "arm64"))
	pe := placedFixtureError(t, acq, err, StagePlatform, "")
	if pe.Block == nil || pe.Block.Reason != diff.BlockPlatform {
		t.Fatalf("placed error carries no block: %+v", pe)
	}
	if len(fetch.calls) != 0 {
		t.Fatalf("blocked platform fetched %v", fetch.calls)
	}
}

func TestPlacedTamperedOrMissingIntegrityMarkNamesPinWithoutFetching(t *testing.T) {
	linuxTarGz := placedFixtureTarGz(t, []placedFixtureMember{{"fixture-cli", 0755, 0, "linux"}})
	windowsZip := placedFixtureZip(t, "fixture-cli.exe", "windows")
	set := placedFixtureBinaryPins(linuxTarGz, windowsZip)
	pkg := placedFixturePackage(t, placedFixtureBinaryYAML, set)
	fetch := &placedFixtureFetcher{bodies: map[string][]byte{set.Pins[0].URL: linuxTarGz, set.Pins[1].URL: windowsZip}}

	tampered := pkg
	edited := *pkg.From.Github
	edited.Pins = &pins.PinSet{}
	*edited.Pins = *pkg.From.Github.Pins
	edited.Pins.Pins = append([]pins.Pin(nil), pkg.From.Github.Pins.Pins...)
	edited.Pins.Pins[1].SHA256 = pins.Sum([]byte("hand edited"))
	tampered.From.Github = &edited
	acq, err := (&Placed{Fetch: fetch}).Obtain(context.Background(), placedFixtureRequest(tampered, "github", "windows", "amd64"))
	placedFixtureError(t, acq, err, StageIntegrity, "windows/amd64")
	var ie *pins.IntegrityError
	if !errors.As(err, &ie) || len(ie.Pins) != 1 || ie.Pins[0] != "windows/amd64" {
		t.Fatalf("integrity error = %v", err)
	}

	unmarked := pkg
	none := *pkg.From.Github
	none.Pins = &pins.PinSet{}
	*none.Pins = *pkg.From.Github.Pins
	none.Pins.Integrity = ""
	unmarked.From.Github = &none
	acq, err = (&Placed{Fetch: fetch}).Obtain(context.Background(), placedFixtureRequest(unmarked, "github", "linux", "amd64"))
	placedFixtureError(t, acq, err, StageIntegrity, "")
	if !errors.As(err, &ie) || !ie.Missing {
		t.Fatalf("missing mark error = %v", err)
	}

	noPins := pkg
	bare := *pkg.From.Github
	bare.Pins = nil
	noPins.From.Github = &bare
	acq, err = (&Placed{Fetch: fetch}).Obtain(context.Background(), placedFixtureRequest(noPins, "github", "linux", "amd64"))
	placedFixtureError(t, acq, err, StagePins, "")
	if len(fetch.calls) != 0 {
		t.Fatalf("integrity failures fetched %v", fetch.calls)
	}
}

func TestPlacedHonoursCancellationAndIgnoresConsent(t *testing.T) {
	linuxTarGz := placedFixtureTarGz(t, []placedFixtureMember{{"fixture-cli", 0755, 0, "linux"}})
	windowsZip := placedFixtureZip(t, "fixture-cli.exe", "windows")
	set := placedFixtureBinaryPins(linuxTarGz, windowsZip)
	pkg := placedFixturePackage(t, placedFixtureBinaryYAML, set)
	fetch := &placedFixtureFetcher{bodies: map[string][]byte{set.Pins[0].URL: linuxTarGz, set.Pins[1].URL: windowsZip}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	acq, err := (&Placed{Fetch: fetch}).Obtain(ctx, placedFixtureRequest(pkg, "github", "linux", "amd64"))
	placedFixtureError(t, acq, err, StageFetch, "linux/amd64")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation not surfaced: %v", err)
	}
	req := placedFixtureRequest(pkg, "github", "linux", "amd64")
	req.ManagerConsent = true
	if _, err := (&Placed{Fetch: fetch}).Obtain(context.Background(), req); err != nil {
		t.Fatalf("consent flag changed placed behaviour: %v", err)
	}
	req.Selection.Origin = "npm"
	acq, err = (&Placed{Fetch: fetch}).Obtain(context.Background(), req)
	placedFixtureError(t, acq, err, StageOrigin, "")
}

func TestDecideReinstallIsZeroFetchOnMatchingDigests(t *testing.T) {
	recorded := []RecordedFile{{Path: "bin/fixture", SHA256: pins.Sum([]byte("a"))}, {Path: "README.md", SHA256: pins.Sum([]byte("b"))}}
	observed := map[string]string{"bin/fixture": pins.Sum([]byte("a")), "README.md": pins.Sum([]byte("b"))}
	d := DecideReinstall(recorded, observed)
	if !d.UpToDate || len(d.Acquire) != 0 {
		t.Fatalf("matching digests decided %+v", d)
	}
	observed["README.md"] = pins.Sum([]byte("edited"))
	d = DecideReinstall(recorded, observed)
	if d.UpToDate || len(d.Acquire) != 1 || d.Acquire[0].Path != "README.md" || d.Acquire[0].Reason != ReacquireMismatch {
		t.Fatalf("mismatch decided %+v", d)
	}
	delete(observed, "bin/fixture")
	d = DecideReinstall(recorded, observed)
	if d.UpToDate || len(d.Acquire) != 2 || d.Acquire[0].Path != "README.md" || d.Acquire[1].Reason != ReacquireAbsent {
		t.Fatalf("absent decided %+v", d)
	}
	d = DecideReinstall([]RecordedFile{{Path: "bin/fixture"}}, map[string]string{"bin/fixture": pins.Sum([]byte("a"))})
	if d.UpToDate || len(d.Acquire) != 1 || d.Acquire[0].Reason != ReacquireUnrecorded {
		t.Fatalf("unrecorded digest decided %+v", d)
	}
	if d := DecideReinstall(nil, nil); d.UpToDate {
		t.Fatal("no record decided up to date")
	}
}
