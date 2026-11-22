package pins

import (
	"errors"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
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
		"attestation-require": func(s *PinSet) { s.Attestations.Requirement = RequirementRequired },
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

// TestIntegrityRequiresValidUTF8 (finding 4): Go's JSON encoder replaces
// invalid UTF-8 with U+FFFD, so two distinct accepted byte strings could
// canonicalize to one mark. Every covered string must be valid UTF-8 before
// hashing, and a binary-tagged YAML scalar never reaches a textual field.
func TestIntegrityRequiresValidUTF8(t *testing.T) {
	a := fixtureSet()
	a.Pins[0].Member = "eng\xffram"
	b := fixtureSet()
	b.Pins[0].Member = "eng\xferam"
	ma, errA := Integrity(a)
	mb, errB := Integrity(b)
	if errA == nil || errB == nil {
		if ma == mb {
			t.Fatalf("distinct invalid-UTF-8 members canonicalized to one mark %s", ma)
		}
		t.Fatalf("invalid UTF-8 accepted into the canonical encoding: %v %v", errA, errB)
	}
	for _, err := range []error{errA, errB} {
		if !strings.Contains(err.Error(), "UTF-8") || !strings.Contains(err.Error(), "member") {
			t.Fatalf("error does not name the UTF-8 fault and field: %v", err)
		}
	}
	marked, err := Mark(fixtureSet())
	if err != nil {
		t.Fatal(err)
	}
	marked.Pins[1].URL = "https://fixture.invalid/\xff"
	if err := ValidateIntegrity(marked); err == nil || !strings.Contains(err.Error(), "UTF-8") {
		t.Fatalf("ValidateIntegrity accepted invalid UTF-8: %v", err)
	}
	bad := fixtureSet()
	bad.Identity = "fixture-org/\xff"
	if err := bad.Validate(); err == nil || !strings.Contains(err.Error(), "UTF-8") {
		t.Fatalf("Validate accepted invalid UTF-8: %v", err)
	}

	binary := "encoding: 1\norigin: github\nidentity: fixture-org/engram-fixture\npins:\n  - url: https://fixture.invalid/x\n    member: !!binary ZW5n/w==\n    sha256: sha256:" + strings.Repeat("ab", 32) + "\n    provenance: {method: computed, ref: v1.0.0, retrieved: \"2026-11-20\"}\n"
	var set PinSet
	if err := yaml.Unmarshal([]byte(binary), &set); err == nil || !strings.Contains(err.Error(), "binary") {
		t.Fatalf("binary-tagged scalar accepted into a textual pin field: %v (pins %+v)", err, set.Pins)
	}
}

// TestIntegrityMarkNamesAlteredPin (finding 23): the set mark stays the
// authority, and per-pin diagnostic marks let the failure name the platform
// (or locator, for a single pin) whose bytes changed, as I-2 and AC-02 ask.
func TestIntegrityMarkNamesAlteredPin(t *testing.T) {
	marked, err := Mark(fixtureSet())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range marked.Pins {
		if !ValidDigest(p.Integrity) {
			t.Fatalf("Mark did not stamp a per-pin diagnostic mark: %+v", p)
		}
	}
	if err := ValidateIntegrity(marked); err != nil {
		t.Fatalf("marked set rejected: %v", err)
	}
	altered := marked
	altered.Pins = append([]Pin(nil), marked.Pins...)
	altered.Pins[1].SHA256 = "sha256:" + strings.Repeat("ba", 32)
	err = ValidateIntegrity(altered)
	var ie *IntegrityError
	if err == nil || !errors.As(err, &ie) {
		t.Fatalf("altered pin accepted: %v", err)
	}
	if len(ie.Pins) != 1 || ie.Pins[0] != "darwin/arm64" || !strings.Contains(err.Error(), "darwin/arm64") || strings.Contains(err.Error(), "linux/amd64") {
		t.Fatalf("error does not name exactly the altered pin: %+v (%v)", ie.Pins, err)
	}
	if ie.Identity != marked.Identity {
		t.Fatalf("error lost the pin set identity: %+v", ie)
	}

	single, err := Mark(PinSet{Encoding: EncodingVersion, Origin: "github", Identity: "fixture-org/tk-fixture", Pins: []Pin{{
		URL: "https://fixture.invalid/raw/0123456789abcdef0123456789abcdef01234567/tk", SHA256: "sha256:" + strings.Repeat("aa", 32),
		Provenance: Provenance{Method: MethodComputed, Ref: "0123456789abcdef0123456789abcdef01234567", Retrieved: "2026-11-20"},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	single.Pins[0].Member = "tk.exe"
	err = ValidateIntegrity(single)
	if err == nil || !errors.As(err, &ie) || len(ie.Pins) != 1 || ie.Pins[0] != single.Pins[0].URL || !strings.Contains(err.Error(), single.Pins[0].URL) {
		t.Fatalf("single altered pin not named by its locator: %v", err)
	}

	setOnly := marked
	setOnly.Platforms = append([]string(nil), marked.Platforms...)
	setOnly.Platforms[0] = "windows/amd64"
	err = ValidateIntegrity(setOnly)
	if err == nil || !errors.As(err, &ie) || len(ie.Pins) != 0 {
		t.Fatalf("set-level edit named a pin: %v", err)
	}

	forged := marked
	forged.Pins = append([]Pin(nil), marked.Pins...)
	forged.Pins[0].Integrity = "sha256:" + strings.Repeat("00", 32)
	err = ValidateIntegrity(forged)
	if err == nil || !errors.As(err, &ie) || len(ie.Pins) != 1 || ie.Pins[0] != "linux/amd64" {
		t.Fatalf("edited per-pin mark under a valid set mark not named: %v", err)
	}
	unstamped := fixtureSet()
	unstamped.Integrity = marked.Integrity
	err = ValidateIntegrity(unstamped)
	if err == nil || !errors.As(err, &ie) || !ie.Missing || len(ie.Pins) != 2 {
		t.Fatalf("pins without diagnostic marks accepted: %v", err)
	}
}

// TestIntegrityEncodingV1Golden (finding 31) pins the encoding-v1 mark of the
// fixture set to the value recorded before this correction batch, so an
// incompatible encoder change can never stay green by recomputing both sides.
func TestIntegrityEncodingV1Golden(t *testing.T) {
	const golden = "sha256:716d7b4ec472a3017eec593be3551949008398e559be2cf6513124794198f25a"
	mark, err := Integrity(fixtureSet())
	if err != nil {
		t.Fatal(err)
	}
	if mark != golden {
		t.Fatalf("encoding-v1 mark drifted: got %s, want %s", mark, golden)
	}
	marked, err := Mark(fixtureSet())
	if err != nil {
		t.Fatal(err)
	}
	if marked.Integrity != golden {
		t.Fatalf("Mark stamped %s, want the golden %s", marked.Integrity, golden)
	}
	// Per-pin diagnostic marks are derived and never covered by the set mark.
	if again, err := Integrity(marked); err != nil || again != golden {
		t.Fatalf("per-pin marks changed the set mark: %s %v", again, err)
	}
}

// TestMarkCopiesEveryMutableMember (style 2): Mark returns a set that shares
// nothing mutable with its input: editing the input's platforms, a pin's
// attestation locator or the set's attestation declaration afterwards leaves
// the marked set, and therefore its validity, untouched.
func TestMarkCopiesEveryMutableMember(t *testing.T) {
	in := PinSet{Encoding: EncodingVersion, Origin: "github", Identity: "fixture-org/fixture-cli", Platforms: []string{"linux/amd64"},
		Attestations: &AttestationDeclaration{Declared: true, Repository: "fixture-org/fixture-cli", Workflow: ".github/workflows/release.yml"},
		Pins: []Pin{{Platform: "linux/amd64", URL: "https://fixture.invalid/a.tar.gz", SHA256: "sha256:" + strings.Repeat("11", 32), Provenance: Provenance{Method: MethodChecksums, Ref: "v1", Retrieved: "2026-11-21"},
			Attestation: &Attestation{BundleURL: "https://fixture.invalid/a.sigstore.json", BundleSHA256: "sha256:" + strings.Repeat("22", 32), Format: "application/vnd.dev.sigstore.bundle.v0.3+json", Repository: "fixture-org/fixture-cli", Workflow: ".github/workflows/release.yml"}}}}
	marked, err := Mark(in)
	if err != nil {
		t.Fatal(err)
	}
	in.Platforms[0] = "windows/amd64"
	in.Pins[0].Attestation.Repository = "other-org/other"
	in.Attestations.Workflow = ".github/workflows/nightly.yml"
	if marked.Platforms[0] != "linux/amd64" || marked.Pins[0].Attestation.Repository != "fixture-org/fixture-cli" || marked.Attestations.Workflow != ".github/workflows/release.yml" {
		t.Fatalf("marked set shares mutable members with its input: %+v", marked)
	}
	if err := ValidateIntegrity(marked); err != nil {
		t.Fatalf("marked set invalidated by editing the input: %v", err)
	}
}
