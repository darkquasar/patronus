package manifest

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/darkquasar/patronus/internal/pins"
)

const fixtureAdvisoryYAML = `apiVersion: patronus/v4
family: package
role: memory
name: engram-fixture
version: 1.0.0
description: invented memory engine
from:
  github:
    repository: fixture-org/engram-fixture
    release: v1.0.0
    assets:
      linux/amd64: engram-fixture-linux-amd64.tar.gz
    member: engram-fixture
    attestations:
      declared: true
      repository: fixture-org/engram-fixture
      workflow: .github/workflows/release.yml
  brew:
    formula: engram-fixture
  mise:
    reference: engram-fixture
    version: 1.0.0
prefer: [github, brew, mise]
platforms: [linux/amd64]
commands:
  - name: engram-fixture
usage: "start the server with {package:engram-fixture:command} serve --port 7331"
externalWiring:
  command: "engram-fixture install-mcp"
  cleanup: "remove the engram-fixture entry from the harness MCP configuration"
uninstall:
  brew: "brew uninstall engram-fixture"
  mise: "mise uninstall engram-fixture"
`

func fixturePins(t *testing.T) pins.PinSet {
	t.Helper()
	set, err := pins.Mark(pins.PinSet{
		Encoding:  pins.EncodingVersion,
		Origin:    OriginGithub,
		Identity:  "fixture-org/engram-fixture",
		Platforms: []string{"linux/amd64"},
		Pins: []pins.Pin{{
			Platform:   "linux/amd64",
			URL:        "https://fixture.invalid/releases/v1.0.0/engram-fixture-linux-amd64.tar.gz",
			Member:     "engram-fixture",
			SHA256:     "sha256:" + strings.Repeat("ab", 32),
			Provenance: pins.Provenance{Method: pins.MethodChecksums, Ref: "v1.0.0", Retrieved: "2026-11-20"},
			Attestation: &pins.Attestation{
				BundleURL:    "https://fixture.invalid/attestations/engram-fixture-linux-amd64.sigstore.json",
				BundleSHA256: "sha256:" + strings.Repeat("ef", 32),
				Format:       "sigstore-bundle/v0.3",
				Repository:   "fixture-org/engram-fixture",
				Workflow:     ".github/workflows/release.yml",
			},
		}},
		Attestations: &pins.AttestationDeclaration{Declared: true, Repository: "fixture-org/engram-fixture", Workflow: ".github/workflows/release.yml"},
	})
	if err != nil {
		t.Fatal(err)
	}
	return set
}

// indentPins renders a generated pin block at origin-field indentation, the
// way the authoring resolver writes it.
func indentPins(t *testing.T, set pins.PinSet) string {
	t.Helper()
	block, err := yaml.Marshal(map[string]any{"pins": set})
	if err != nil {
		t.Fatal(err)
	}
	return "    " + strings.ReplaceAll(strings.TrimSuffix(string(block), "\n"), "\n", "\n    ") + "\n"
}

// withPins appends a generated pin block to the github origin.
func withPins(t *testing.T, src string, set pins.PinSet) string {
	t.Helper()
	return mutateYAML(src, "    member: engram-fixture\n", "    member: engram-fixture\n"+indentPins(t, set))
}

// TestAdvisoryAndAttestationFieldsRoundTrip: usage, external wiring, uninstall
// advisories and the attestation locator survive YAML and JSON unchanged, and
// the generated pin set validates offline inside the manifest.
func TestAdvisoryAndAttestationFieldsRoundTrip(t *testing.T) {
	set := fixturePins(t)
	src := withPins(t, fixtureAdvisoryYAML, set)
	p, err := DecodePackage([]byte(src))
	if err != nil {
		t.Fatalf("DecodePackage: %v\n%s", err, src)
	}
	if p.Usage != "start the server with {package:engram-fixture:command} serve --port 7331" {
		t.Fatalf("usage = %q", p.Usage)
	}
	if p.ExternalWiring == nil || p.ExternalWiring.Command != "engram-fixture install-mcp" || !strings.HasPrefix(string(p.ExternalWiring.Cleanup), "remove") {
		t.Fatalf("externalWiring = %+v", p.ExternalWiring)
	}
	if p.Uninstall[OriginBrew] != "brew uninstall engram-fixture" || p.Uninstall[OriginMise] != "mise uninstall engram-fixture" {
		t.Fatalf("uninstall = %+v", p.Uninstall)
	}
	if p.From.Github.Attestations == nil || !p.From.Github.Attestations.Declared || p.From.Github.Attestations.Workflow != ".github/workflows/release.yml" {
		t.Fatalf("attestation declaration = %+v", p.From.Github.Attestations)
	}
	if p.From.Github.Pins == nil || !reflect.DeepEqual(*p.From.Github.Pins, set) {
		t.Fatalf("pins changed in decode:\n got %+v\nwant %+v", p.From.Github.Pins, set)
	}
	loc := p.From.Github.Pins.Pins[0].Attestation
	if loc.BundleURL == "" || loc.BundleSHA256 != "sha256:"+strings.Repeat("ef", 32) || loc.Format != "sigstore-bundle/v0.3" {
		t.Fatalf("attestation locator = %+v", loc)
	}

	out, err := yaml.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	again, err := DecodePackage(out)
	if err != nil {
		t.Fatalf("yaml round-trip: %v\n%s", err, out)
	}
	if !reflect.DeepEqual(again, p) {
		t.Fatalf("yaml round-trip changed the package:\n%s", out)
	}
	js, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	var back Package
	if err := json.Unmarshal(js, &back); err != nil {
		t.Fatal(err)
	}
	if err := back.Validate(); err != nil {
		t.Fatalf("json-restored package invalid: %v", err)
	}
	if !reflect.DeepEqual(&back, p) {
		t.Fatalf("json round-trip changed the package:\n%s", js)
	}
	for _, want := range []string{`"usage":"start the server`, `"externalWiring":{"command":"engram-fixture install-mcp"`, `"uninstall":{"brew":"brew uninstall engram-fixture"`, `"bundleUrl":"https://fixture.invalid/attestations/`} {
		if !strings.Contains(string(js), want) {
			t.Errorf("json lacks %s", want)
		}
	}
}

// TestAdvisoryFieldsRejectExecutableSubstitutions: advisory text is display
// only. A non-scalar shape, a malformed placeholder, a non-value substitution
// or a reference to a package the item does not declare is rejected, as is an
// altered pin digest or a pin set that disagrees with its origin.
func TestAdvisoryFieldsRejectExecutableSubstitutions(t *testing.T) {
	set := fixturePins(t)
	base := withPins(t, fixtureAdvisoryYAML, set)
	altered := set
	altered.Pins = append([]pins.Pin(nil), set.Pins...)
	altered.Pins[0].SHA256 = "sha256:" + strings.Repeat("ba", 32)
	wrongOrigin := set
	wrongOrigin.Origin = OriginPatronus
	wrongOrigin, _ = pins.Mark(wrongOrigin)
	uncovered := set
	uncovered.Pins = append([]pins.Pin(nil), set.Pins...)
	uncovered.Pins[0].Platform = "windows/amd64"
	uncovered, _ = pins.Mark(uncovered)
	undeclared := set
	undeclared.Attestations = &pins.AttestationDeclaration{Declared: false, Discovered: true}
	undeclared, _ = pins.Mark(undeclared)
	otherWorkflow := set
	otherWorkflow.Attestations = &pins.AttestationDeclaration{Declared: true, Repository: "fixture-org/engram-fixture", Workflow: ".github/workflows/other.yml"}
	otherWorkflow, _ = pins.Mark(otherWorkflow)
	cases := []struct {
		name string
		yaml string
		want string
	}{
		{"usage-list", mutateYAML(base, "usage: \"start the server with {package:engram-fixture:command} serve --port 7331\"\n", "usage: [engram-fixture, serve]\n"), "usage"},
		{"usage-exec-substitution", mutateYAML(base, "{package:engram-fixture:command} serve", "{exec:engram-fixture serve}"), "exec"},
		{"usage-malformed-reference", mutateYAML(base, "{package:engram-fixture:command} serve", "{package:engram-fixture} serve"), "command reference"},
		{"usage-foreign-package", mutateYAML(base, "{package:engram-fixture:command} serve", "{package:other-fixture:command} serve"), "other-fixture"},
		{"usage-unknown-export", mutateYAML(base, "{package:engram-fixture:command} serve", "{package:engram-fixture:command:nope} serve"), "nope"},
		{"wiring-without-command", mutateYAML(base, "  command: \"engram-fixture install-mcp\"\n", ""), "externalWiring"},
		{"wiring-command-run-block", mutateYAML(base, "  command: \"engram-fixture install-mcp\"\n", "  command:\n    run: [engram-fixture, install-mcp]\n"), "externalWiring"},
		{"uninstall-placed-origin", mutateYAML(base, "  brew: \"brew uninstall engram-fixture\"\n", "  github: \"rm engram-fixture\"\n"), "github"},
		{"uninstall-undeclared-origin", mutateYAML(base, "  brew: \"brew uninstall engram-fixture\"\n", "  npm: \"npm uninstall -g engram-fixture\"\n"), "npm"},
		{"uninstall-list", mutateYAML(base, "  brew: \"brew uninstall engram-fixture\"\n", "  brew: [brew, uninstall]\n"), "brew"},
		{"pins-altered-digest", withPins(t, fixtureAdvisoryYAML, altered), "integrity"},
		// Finding 3: the authored attestation policy and the marked policy agree.
		{"pins-mark-undeclares", withPins(t, fixtureAdvisoryYAML, undeclared), "attestations"},
		{"pins-mark-other-workflow", withPins(t, fixtureAdvisoryYAML, otherWorkflow), "release.yml"},
		{"author-undeclares-marked-set", withPins(t, mutateYAML(fixtureAdvisoryYAML, "      declared: true\n", "      declared: false\n"), set), "attestations"},
		{"author-drops-declaration-marked-set", withPins(t, mutateYAML(fixtureAdvisoryYAML, "    attestations:\n      declared: true\n      repository: fixture-org/engram-fixture\n      workflow: .github/workflows/release.yml\n", ""), set), "attestations"},
		{"author-other-repository", withPins(t, mutateYAML(fixtureAdvisoryYAML, "      repository: fixture-org/engram-fixture\n", "      repository: other-org/engram-fixture\n"), set), "other-org/engram-fixture"},
		// T2b (IM-18): the requirement is closed, and a requirement that differs
		// between the manifest and the marked pin set fails like a changed
		// publisher identity.
		{"author-unknown-requirement", withPins(t, mutateYAML(fixtureAdvisoryYAML, "      workflow: .github/workflows/release.yml\n", "      workflow: .github/workflows/release.yml\n      requirement: mandatory\n"), set), "from.github.attestations.requirement"},
		{"author-requires-marked-optional", withPins(t, mutateYAML(fixtureAdvisoryYAML, "      workflow: .github/workflows/release.yml\n", "      workflow: .github/workflows/release.yml\n      requirement: required\n"), set), "requirement"},
		{"pins-origin-mismatch", withPins(t, fixtureAdvisoryYAML, wrongOrigin), "patronus"},
		{"pins-uncovered-platform", withPins(t, fixtureAdvisoryYAML, uncovered), "windows/amd64"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := DecodePackage([]byte(tc.yaml))
			if err == nil {
				t.Fatalf("accepted invalid package")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not name %q", err, tc.want)
			}
			if tc.name == "pins-altered-digest" {
				var ie *pins.IntegrityError
				if !errors.As(err, &ie) || ie.Identity != "fixture-org/engram-fixture" {
					t.Fatalf("altered pin digest did not surface a typed IntegrityError naming the pin set: %v", err)
				}
			}
		})
	}
	// Finding 4: a binary-tagged scalar never decodes into a textual pin field.
	binary := strings.Replace(base, "          member: engram-fixture\n", "          member: !!binary ZW5n/w==\n", 1)
	if binary == base {
		t.Fatal("pins member line not found in the generated fixture")
	}
	if _, err := DecodePackage([]byte(binary)); err == nil || !strings.Contains(err.Error(), "binary") {
		t.Fatalf("binary-tagged pin member accepted: %v", err)
	}
	missing := set
	missing.Integrity = ""
	_, err := DecodePackage([]byte(withPins(t, fixtureAdvisoryYAML, missing)))
	var ie *pins.IntegrityError
	if err == nil || !errors.As(err, &ie) || !ie.Missing {
		t.Fatalf("pin set without a mark accepted: %v", err)
	}
}

// TestAttestationRequirementOmittedMeansOptional (T2b, owner clarification
// 2026-11-22): a declaration without a requirement validates and reads as
// optional; the two closed values validate against a pin set marked with the
// same effective value; an unknown value names the field and both values.
func TestAttestationRequirementOmittedMeansOptional(t *testing.T) {
	set := fixturePins(t)
	p, err := DecodePackage([]byte(withPins(t, fixtureAdvisoryYAML, set)))
	if err != nil {
		t.Fatalf("declaration without a requirement rejected: %v", err)
	}
	if got := p.From.Github.AttestationRequirement(); got != pins.RequirementOptional {
		t.Fatalf("omitted requirement reads as %q, want %q", got, pins.RequirementOptional)
	}
	for _, requirement := range []string{pins.RequirementRequired, pins.RequirementOptional} {
		marked := set
		marked.Attestations = &pins.AttestationDeclaration{Declared: true, Repository: "fixture-org/engram-fixture", Workflow: ".github/workflows/release.yml", Requirement: requirement}
		marked, err := pins.Mark(marked)
		if err != nil {
			t.Fatal(err)
		}
		src := withPins(t, mutateYAML(fixtureAdvisoryYAML, "      workflow: .github/workflows/release.yml\n", "      workflow: .github/workflows/release.yml\n      requirement: "+requirement+"\n"), marked)
		p, err := DecodePackage([]byte(src))
		if err != nil {
			t.Fatalf("requirement %s rejected: %v", requirement, err)
		}
		if got := p.From.Github.AttestationRequirement(); got != requirement {
			t.Fatalf("requirement %s reads as %q", requirement, got)
		}
	}
	// Marked optional explicitly, authored with the requirement omitted: the
	// effective values agree, so no regeneration is demanded.
	explicit := set
	explicit.Attestations = &pins.AttestationDeclaration{Declared: true, Repository: "fixture-org/engram-fixture", Workflow: ".github/workflows/release.yml", Requirement: pins.RequirementOptional}
	explicit, err = pins.Mark(explicit)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecodePackage([]byte(withPins(t, fixtureAdvisoryYAML, explicit))); err != nil {
		t.Fatalf("omitted requirement against a set marked optional rejected: %v", err)
	}
	unknown := mutateYAML(fixtureAdvisoryYAML, "      workflow: .github/workflows/release.yml\n", "      workflow: .github/workflows/release.yml\n      requirement: mandatory\n")
	_, err = DecodePackage([]byte(unknown))
	for _, want := range []string{"from.github.attestations.requirement", "mandatory", pins.RequirementRequired, pins.RequirementOptional} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("unknown requirement error %v does not name %q", err, want)
		}
	}
	// A package without attestations is unaffected and carries no requirement.
	plain, err := DecodePackage([]byte(mutateYAML(fixtureAdvisoryYAML, "    attestations:\n      declared: true\n      repository: fixture-org/engram-fixture\n      workflow: .github/workflows/release.yml\n", "")))
	if err != nil {
		t.Fatal(err)
	}
	if got := plain.From.Github.AttestationRequirement(); got != "" {
		t.Fatalf("undeclared package reports requirement %q", got)
	}
}
