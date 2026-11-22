package pins

import (
	"strings"
	"testing"
)

// TestPinSetValidateShape covers the shape checks the catalogue validator
// relies on before it can trust a mark: origin, locations, digests, provenance
// and complete attestation locators.
func TestPinSetValidateShape(t *testing.T) {
	if err := fixtureSet().Validate(); err != nil {
		t.Fatalf("fixture rejected: %v", err)
	}
	cases := map[string]struct {
		edit func(*PinSet)
		want string
	}{
		"delegated-origin":    {func(s *PinSet) { s.Origin = "brew" }, "brew"},
		"http-url":            {func(s *PinSet) { s.Pins[0].URL = "http://fixture.invalid/x" }, "HTTPS"},
		"bad-digest":          {func(s *PinSet) { s.Pins[0].SHA256 = "abc" }, "sha256"},
		"unknown-method":      {func(s *PinSet) { s.Pins[0].Provenance.Method = "guess" }, "guess"},
		"no-retrieval-date":   {func(s *PinSet) { s.Pins[0].Provenance.Retrieved = "" }, "retrieval"},
		"duplicate-platform":  {func(s *PinSet) { s.Pins[1].Platform = s.Pins[0].Platform }, "duplicate"},
		"partial-attestation": {func(s *PinSet) { s.Pins[1].Attestation.Workflow = "" }, "workflow"},
		"declared-but-absent": {func(s *PinSet) { s.Pins[0].Attestation = nil; s.Attestations.Declared = true }, "attestation locator"},
		// Finding 3: every applicable locator binds the declared publisher identity.
		"locator-other-repository":    {func(s *PinSet) { s.Pins[1].Attestation.Repository = "other-org/other" }, "other-org/other"},
		"locator-other-workflow":      {func(s *PinSet) { s.Pins[0].Attestation.Workflow = ".github/workflows/other.yml" }, "other.yml"},
		"declared-without-identity":   {func(s *PinSet) { s.Attestations.Repository = "" }, "repository"},
		"locator-without-declaration": {func(s *PinSet) { s.Attestations = nil }, "declare"},
		// T2b: the attestation requirement is a closed value; an unknown one
		// names the field and both accepted values.
		"unknown-requirement": {func(s *PinSet) { s.Attestations.Requirement = "mandatory" }, "required"},
		// Finding 25: provenance is validated by origin, the retrieval date parses,
		// and a github pin records the tag or commit it was resolved at.
		"github-pin-without-ref":     {func(s *PinSet) { s.Pins[0].Provenance.Ref = "" }, "ref"},
		"github-catalog-method":      {func(s *PinSet) { s.Pins[0].Provenance.Method = MethodCatalog }, "catalog"},
		"unparseable-retrieval-date": {func(s *PinSet) { s.Pins[0].Provenance.Retrieved = "yesterday" }, "yesterday"},
		"patronus-checksums-method": {func(s *PinSet) {
			s.Origin = "patronus"
			s.Identity = "fixture-kit@1.0.0"
			s.Attestations = nil
			s.Pins = []Pin{{URL: "https://fixture.invalid/kits/fixture-kit-1.0.0.tar.gz", SHA256: "sha256:" + strings.Repeat("ab", 32), Provenance: Provenance{Method: MethodChecksums, Retrieved: "2026-11-20"}}}
		}, "catalog"},
		"no-pins":        {func(s *PinSet) { s.Pins = nil }, "no pins"},
		"wrong-encoding": {func(s *PinSet) { s.Encoding = 0 }, "encoding"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			s := fixtureSet()
			tc.edit(&s)
			err := s.Validate()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %v does not name %q", err, tc.want)
			}
		})
	}
	for _, requirement := range []string{"", RequirementRequired, RequirementOptional} {
		accepted := fixtureSet()
		accepted.Attestations.Requirement = requirement
		if err := accepted.Validate(); err != nil {
			t.Fatalf("requirement %q rejected: %v", requirement, err)
		}
	}
	timestamped := fixtureSet()
	timestamped.Pins[0].Provenance.Retrieved = "2026-11-20T10:00:00Z"
	if err := timestamped.Validate(); err != nil {
		t.Fatalf("RFC3339 retrieval timestamp rejected: %v", err)
	}
	catalog := PinSet{Encoding: EncodingVersion, Origin: "patronus", Identity: "fixture-kit@1.0.0", Platforms: []string{"darwin/arm64"}, Pins: []Pin{{URL: "https://fixture.invalid/kits/fixture-kit-1.0.0.tar.gz", SHA256: "sha256:" + strings.Repeat("ab", 32), Provenance: Provenance{Method: MethodCatalog, Retrieved: "2026-11-20"}}}}
	if err := catalog.Validate(); err != nil {
		t.Fatalf("patronus catalog pin rejected: %v", err)
	}
}

// TestAttestationRequirementDefaultsToOptional (T2b, owner clarification
// 2026-11-22): an omitted requirement behaves as optional end to end, so the
// effective value is what readiness and placement compare.
func TestAttestationRequirementDefaultsToOptional(t *testing.T) {
	cases := map[string]string{"": RequirementOptional, RequirementOptional: RequirementOptional, RequirementRequired: RequirementRequired}
	for given, want := range cases {
		d := AttestationDeclaration{Declared: true, Requirement: given}
		if got := d.EffectiveRequirement(); got != want {
			t.Fatalf("EffectiveRequirement(%q) = %q, want %q", given, got, want)
		}
	}
	bad := AttestationDeclaration{Declared: true, Requirement: "compulsory"}
	err := bad.ValidateRequirement()
	if err == nil || !strings.Contains(err.Error(), "compulsory") || !strings.Contains(err.Error(), RequirementRequired) || !strings.Contains(err.Error(), RequirementOptional) {
		t.Fatalf("unknown requirement error %v does not name the value and both accepted values", err)
	}
}
