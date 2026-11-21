package manifest

import (
	"strings"
	"testing"

	"github.com/darkquasar/patronus/internal/pins"
)

// remark re-stamps a pin set after an edit so the test exercises the
// declaration checks, not the integrity mark.
func remark(t *testing.T, set pins.PinSet, edit func(*pins.PinSet)) pins.PinSet {
	t.Helper()
	set.Pins = append([]pins.Pin(nil), set.Pins...)
	set.Platforms = append([]string(nil), set.Platforms...)
	edit(&set)
	out, err := pins.Mark(set)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TestPublishedPackageRequiresMatchingPins (finding 8): authoring input may
// lack pins, but a published placed package carries a marked set that matches
// its declaration exactly: release tag or commit, member per platform, the
// expanded platform set, and one pin per platform (or one universal pin).
func TestPublishedPackageRequiresMatchingPins(t *testing.T) {
	unpinned, err := DecodePackage([]byte(fixtureAdvisoryYAML))
	if err != nil {
		t.Fatalf("authoring input without pins rejected: %v", err)
	}
	if err := unpinned.ValidatePublished(); err == nil || !strings.Contains(err.Error(), "pins") {
		t.Fatalf("published placed package without pins accepted: %v", err)
	}
	set := fixturePins(t)
	pinned, err := DecodePackage([]byte(withPins(t, fixtureAdvisoryYAML, set)))
	if err != nil {
		t.Fatal(err)
	}
	if err := pinned.ValidatePublished(); err != nil {
		t.Fatalf("published pinned package rejected: %v", err)
	}
	two := mutateYAML(mutateYAML(fixtureAdvisoryYAML, "      linux/amd64: engram-fixture-linux-amd64.tar.gz\n", "      linux/amd64: engram-fixture-linux-amd64.tar.gz\n      darwin/arm64: engram-fixture-darwin-arm64.tar.gz\n"), "platforms: [linux/amd64]", "platforms: [linux/amd64, darwin/arm64]")
	cases := map[string]struct {
		yaml string
		set  pins.PinSet
		want string
	}{
		"ref-not-the-release":  {fixtureAdvisoryYAML, remark(t, set, func(s *pins.PinSet) { s.Pins[0].Provenance.Ref = "v0.9.0" }), "v1.0.0"},
		"member-not-declared":  {fixtureAdvisoryYAML, remark(t, set, func(s *pins.PinSet) { s.Pins[0].Member = "other-member" }), "member"},
		"platform-set-differs": {fixtureAdvisoryYAML, remark(t, set, func(s *pins.PinSet) { s.Platforms = append(s.Platforms, "darwin/arm64") }), "darwin/arm64"},
		"missing-platform-pin": {two, remark(t, set, func(s *pins.PinSet) { s.Platforms = append(s.Platforms, "darwin/arm64") }), "darwin/arm64"},
		"universal-pin-mixed-in": {fixtureAdvisoryYAML, remark(t, set, func(s *pins.PinSet) {
			extra := s.Pins[0]
			extra.Platform = ""
			extra.URL = "https://fixture.invalid/releases/v1.0.0/engram-fixture.sh"
			s.Pins = append(s.Pins, extra)
		}), "platform"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := DecodePackage([]byte(withPins(t, tc.yaml, tc.set)))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("pin set disagreeing with its declaration accepted or not attributed: %v", err)
			}
		})
	}

	kit := `apiVersion: patronus/v4
family: package
role: sandbox
name: fixture-kit
version: 1.0.0
description: invented tree package
from:
  patronus:
    reference: fixture-kit@1.0.0
platforms: [darwin/arm64]
placement:
  mode: tree
  destination: ~/.patronus/kits/fixture-kit
`
	k, err := DecodePackage([]byte(kit))
	if err != nil {
		t.Fatal(err)
	}
	if err := k.ValidatePublished(); err == nil || !strings.Contains(err.Error(), "pins") {
		t.Fatalf("published patronus package without a tarball pin accepted: %v", err)
	}
	file := `apiVersion: patronus/v4
family: package
role: tools
name: tk-fixture
version: 1.0.0
description: invented repository file
from:
  github:
    repository: fixture-org/tk-fixture
    path: bin/tk
    commit: 0123456789abcdef0123456789abcdef01234567
platforms: [linux, darwin]
commands:
  - name: tk-fixture
`
	filePins, err := pins.Mark(pins.PinSet{Encoding: pins.EncodingVersion, Origin: OriginGithub, Identity: "fixture-org/tk-fixture", Platforms: []string{"linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64"}, Pins: []pins.Pin{{
		URL: "https://fixture.invalid/raw/0123456789abcdef0123456789abcdef01234567/bin/tk", SHA256: "sha256:" + strings.Repeat("aa", 32),
		Provenance: pins.Provenance{Method: pins.MethodComputed, Ref: "0123456789abcdef0123456789abcdef01234567", Retrieved: "2026-11-20"},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	f, err := DecodePackage([]byte(mutateYAML(file, "    commit: 0123456789abcdef0123456789abcdef01234567\n", "    commit: 0123456789abcdef0123456789abcdef01234567\n"+indentPins(t, filePins))))
	if err != nil {
		t.Fatalf("pinned repository file rejected: %v", err)
	}
	if err := f.ValidatePublished(); err != nil {
		t.Fatalf("published repository file rejected: %v", err)
	}
	wrongCommit := remark(t, filePins, func(s *pins.PinSet) { s.Pins[0].Provenance.Ref = "v1.0.0" })
	if _, err := DecodePackage([]byte(mutateYAML(file, "    commit: 0123456789abcdef0123456789abcdef01234567\n", "    commit: 0123456789abcdef0123456789abcdef01234567\n"+indentPins(t, wrongCommit)))); err == nil || !strings.Contains(err.Error(), "commit") {
		t.Fatalf("file pin resolved at another ref accepted: %v", err)
	}
}
