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
		"no-pins":             {func(s *PinSet) { s.Pins = nil }, "no pins"},
		"wrong-encoding":      {func(s *PinSet) { s.Encoding = 0 }, "encoding"},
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
}
