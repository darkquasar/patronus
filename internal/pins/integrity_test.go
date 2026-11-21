package pins

import (
	"errors"
	"strings"
	"testing"
)

// fixtureSet is an invented pin set (ADR-0002): digests are sha256 of bytes the
// test names, never upstream values.
func fixtureSet() PinSet {
	return PinSet{
		Encoding:  EncodingVersion,
		Origin:    "github",
		Identity:  "fixture-org/engram-fixture",
		Platforms: []string{"linux/amd64", "darwin/arm64"},
		Pins: []Pin{
			{
				Platform:   "linux/amd64",
				URL:        "https://fixture.invalid/releases/v1.0.0/engram-fixture-linux-amd64.tar.gz",
				Member:     "engram-fixture",
				SHA256:     "sha256:" + strings.Repeat("ab", 32),
				Provenance: Provenance{Method: MethodChecksums, Ref: "v1.0.0", Retrieved: "2026-11-20"},
				Attestation: &Attestation{
					BundleURL:    "https://fixture.invalid/attestations/engram-fixture-linux-amd64.sigstore.json",
					BundleSHA256: "sha256:" + strings.Repeat("ee", 32),
					Format:       "sigstore-bundle/v0.3",
					Repository:   "fixture-org/engram-fixture",
					Workflow:     ".github/workflows/release.yml",
				},
			},
			{
				Platform:   "darwin/arm64",
				URL:        "https://fixture.invalid/releases/v1.0.0/engram-fixture-darwin-arm64.tar.gz",
				Member:     "engram-fixture",
				SHA256:     "sha256:" + strings.Repeat("cd", 32),
				Provenance: Provenance{Method: MethodComputed, Ref: "v1.0.0", Retrieved: "2026-11-20"},
				Attestation: &Attestation{
					BundleURL:    "https://fixture.invalid/attestations/engram-fixture-darwin-arm64.sigstore.json",
					BundleSHA256: "sha256:" + strings.Repeat("ef", 32),
					Format:       "sigstore-bundle/v0.3",
					Repository:   "fixture-org/engram-fixture",
					Workflow:     ".github/workflows/release.yml",
				},
			},
		},
		Attestations: &AttestationDeclaration{Declared: true, Repository: "fixture-org/engram-fixture", Workflow: ".github/workflows/release.yml"},
	}
}

// TestIntegrityMarkIsReproducibleAcrossFieldOrder: the mark is a function of
// the pin set's content, not of entry order, platform order or an existing
// mark value.
func TestIntegrityMarkIsReproducibleAcrossFieldOrder(t *testing.T) {
	a := fixtureSet()
	mark, err := Integrity(a)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(mark, "sha256:") || len(mark) != len("sha256:")+64 {
		t.Fatalf("mark = %q", mark)
	}
	b := fixtureSet()
	b.Pins[0], b.Pins[1] = b.Pins[1], b.Pins[0]
	b.Platforms[0], b.Platforms[1] = b.Platforms[1], b.Platforms[0]
	b.Integrity = "sha256:" + strings.Repeat("00", 32) // the mark field itself is excluded
	again, err := Integrity(b)
	if err != nil {
		t.Fatal(err)
	}
	if again != mark {
		t.Fatalf("mark changed with entry order / existing mark: %s vs %s", mark, again)
	}
	canon, err := Canonical(a)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(canon), `"integrity"`) {
		t.Fatalf("canonical encoding carries the mark field:\n%s", canon)
	}
	if !strings.Contains(string(canon), `"encoding":1`) {
		t.Fatalf("canonical encoding is unversioned:\n%s", canon)
	}

	marked, err := Mark(a)
	if err != nil {
		t.Fatal(err)
	}
	if marked.Integrity != mark {
		t.Fatalf("Mark stamped %q, want %q", marked.Integrity, mark)
	}
	if err := ValidateIntegrity(marked); err != nil {
		t.Fatalf("valid marked set rejected offline: %v", err)
	}
}

// TestIntegrityMarkDetectsEditing: any covered field change fails validation
// naming the pin set, and a missing mark is a distinct failure.
func TestIntegrityMarkDetectsEditing(t *testing.T) {
	base, err := Mark(fixtureSet())
	if err != nil {
		t.Fatal(err)
	}
	edits := map[string]func(*PinSet){
		"digest":              func(s *PinSet) { s.Pins[0].SHA256 = "sha256:" + strings.Repeat("ba", 32) },
		"url":                 func(s *PinSet) { s.Pins[1].URL += "?x" },
		"member":              func(s *PinSet) { s.Pins[0].Member = "other" },
		"provenance":          func(s *PinSet) { s.Pins[0].Provenance.Retrieved = "2026-11-21" },
		"platform":            func(s *PinSet) { s.Platforms = append(s.Platforms, "windows/amd64") },
		"identity":            func(s *PinSet) { s.Identity = "fixture-org/other" },
		"origin":              func(s *PinSet) { s.Origin = "patronus" },
		"attestation-bundle":  func(s *PinSet) { s.Pins[1].Attestation.BundleSHA256 = "sha256:" + strings.Repeat("fe", 32) },
		"attestation-declare": func(s *PinSet) { s.Attestations.Declared = false },
		"attestation-found":   func(s *PinSet) { s.Attestations.Discovered = true },
		"dropped-pin":         func(s *PinSet) { s.Pins = s.Pins[:1] },
		"encoding":            func(s *PinSet) { s.Encoding = 2 },
	}
	for name, edit := range edits {
		t.Run(name, func(t *testing.T) {
			s, err := Mark(fixtureSet())
			if err != nil {
				t.Fatal(err)
			}
			edit(&s)
			err = ValidateIntegrity(s)
			var ie *IntegrityError
			if err == nil || !errors.As(err, &ie) {
				t.Fatalf("edit accepted: %v", err)
			}
			if ie.Identity != s.Identity || !strings.Contains(err.Error(), s.Identity) || ie.Expected != s.Integrity || ie.Computed == "" {
				t.Fatalf("error does not name the pin set: %+v", ie)
			}
			if ie.Missing {
				t.Fatal("an altered mark reported as missing")
			}
		})
	}
	missing := base
	missing.Integrity = ""
	err = ValidateIntegrity(missing)
	var ie *IntegrityError
	if err == nil || !errors.As(err, &ie) || !ie.Missing || !strings.Contains(err.Error(), base.Identity) {
		t.Fatalf("missing mark not reported as missing for the pin set: %v", err)
	}
	malformed := base
	malformed.Integrity = "md5:abc"
	if err := ValidateIntegrity(malformed); err == nil {
		t.Fatal("malformed mark accepted")
	}
}
