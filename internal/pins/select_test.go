package pins

import (
	"strings"
	"testing"
)

func selectFixtureSet() PinSet {
	return PinSet{
		Encoding:  EncodingVersion,
		Origin:    "github",
		Identity:  "fixture-org/fixture-cli",
		Platforms: []string{"linux/amd64", "darwin/arm64"},
		Pins: []Pin{
			{Platform: "linux/amd64", URL: "https://example.invalid/fixture-cli-linux-amd64.tar.gz", Member: "fixture-cli", SHA256: Sum([]byte("linux")), Provenance: Provenance{Method: MethodComputed, Ref: "v1.0.0", Retrieved: "2026-11-21"}},
			{Platform: "darwin/arm64", URL: "https://example.invalid/fixture-cli-darwin-arm64.tar.gz", Member: "fixture-cli", SHA256: Sum([]byte("darwin")), Provenance: Provenance{Method: MethodComputed, Ref: "v1.0.0", Retrieved: "2026-11-21"}},
		},
	}
}

func TestForPlatformSelectsPerPlatformOrUniversalPin(t *testing.T) {
	set := selectFixtureSet()
	pin, err := ForPlatform(set, "darwin/arm64")
	if err != nil {
		t.Fatal(err)
	}
	if pin.URL != "https://example.invalid/fixture-cli-darwin-arm64.tar.gz" {
		t.Fatalf("selected %q", pin.URL)
	}
	if _, err := ForPlatform(set, "windows/amd64"); err == nil || !strings.Contains(err.Error(), "windows/amd64") || !strings.Contains(err.Error(), "fixture-org/fixture-cli") {
		t.Fatalf("missing platform error = %v", err)
	}

	universal := set
	universal.Pins = []Pin{{URL: "https://example.invalid/tk", SHA256: Sum([]byte("tk")), Provenance: Provenance{Method: MethodComputed, Ref: strings.Repeat("a", 40), Retrieved: "2026-11-21"}}}
	pin, err = ForPlatform(universal, "windows/arm64")
	if err != nil {
		t.Fatal(err)
	}
	if pin.URL != "https://example.invalid/tk" {
		t.Fatalf("universal pin not selected: %+v", pin)
	}
}

func TestSumAndValidLocation(t *testing.T) {
	if got := Sum([]byte("abc")); got != "sha256:ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Fatalf("Sum = %s", got)
	}
	if !ValidDigest(Sum(nil)) {
		t.Fatal("Sum output is not a valid digest")
	}
	if err := ValidLocation("https://example.invalid/x"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"http://example.invalid/x", "https://user@example.invalid/x", "https://example.invalid/x#frag", "ftp://example.invalid/x", "https:///x"} {
		if err := ValidLocation(bad); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
}
