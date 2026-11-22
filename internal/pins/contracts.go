// Package pins defines the generated pin shapes for placed origins (spec
// section 3 "Pin", IM-16, I-2) and the offline integrity mark over a pin set.
// It is pure data and hashing: no network, no manifest loading. The authoring
// resolver (T2) produces these shapes; manifest validation (T4) checks them.
package pins

import (
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

// EncodingVersion is the canonical encoding version folded into every
// integrity mark, so a later encoding change can never verify an old mark by
// accident.
const EncodingVersion = 1

// Provenance methods: how a pin's digest was established.
const (
	MethodChecksums = "checksums"        // publisher checksum file
	MethodMetadata  = "release-metadata" // digest from release metadata
	MethodComputed  = "computed"         // hashed from the downloaded bytes by the resolver
	MethodCatalog   = "catalog"          // patronus origin: the published tarball digest from the build
)

// methodsByOrigin lists the provenance methods each placed origin can
// establish (IM-16): github resolves publisher checksums, release metadata or
// hashes the bytes; patronus pins come from the catalogue build only.
var methodsByOrigin = map[string]map[string]bool{
	"github":   {MethodChecksums: true, MethodMetadata: true, MethodComputed: true},
	"patronus": {MethodCatalog: true},
}

// PinSet is the generated pin set for one package origin. Integrity is the
// SHA-256 mark over the canonical encoding of every other field (see
// Integrity); it detects editing, not authorship.
type PinSet struct {
	Encoding  int      `json:"encoding" yaml:"encoding"`
	Origin    string   `json:"origin" yaml:"origin"`                           // github | patronus
	Identity  string   `json:"identity" yaml:"identity"`                       // repository (github) or published reference (patronus)
	Platforms []string `json:"platforms,omitempty" yaml:"platforms,omitempty"` // declared platforms the pins cover
	Pins      []Pin    `json:"pins" yaml:"pins"`

	// Attestations records the manifest's declaration and the resolver's
	// discovery, so the offline catalogue check can repeat the warning when a
	// publisher ships attestations the manifest does not declare (IM-16).
	Attestations *AttestationDeclaration `json:"attestations,omitempty" yaml:"attestations,omitempty"`

	Integrity string `json:"integrity,omitempty" yaml:"integrity,omitempty"`
}

// Pin is one exact download: per platform for release assets, or a single pin
// (Platform "") for a repository file or a platform-independent asset.
type Pin struct {
	Platform    string       `json:"platform,omitempty" yaml:"platform,omitempty"` // os/arch, or "" for one pin
	URL         string       `json:"url" yaml:"url"`
	Member      string       `json:"member,omitempty" yaml:"member,omitempty"` // archive member to extract
	SHA256      string       `json:"sha256" yaml:"sha256"`                     // "sha256:" + hex over the download bytes
	Provenance  Provenance   `json:"provenance" yaml:"provenance"`
	Attestation *Attestation `json:"attestation,omitempty" yaml:"attestation,omitempty"`

	// Integrity is the per-pin diagnostic mark over this pin's own canonical
	// encoding (excluding itself). The set mark stays the authority; this
	// lets an altered set name the pin whose bytes changed (I-2, AC-02).
	Integrity string `json:"integrity,omitempty" yaml:"integrity,omitempty"`
}

// Provenance records how and when the digest was established. Retrieved is an
// explicit recorded input, never a clock read at verification time.
type Provenance struct {
	Method    string `json:"method" yaml:"method"`
	Ref       string `json:"ref,omitempty" yaml:"ref,omitempty"` // tag or commit
	Retrieved string `json:"retrieved" yaml:"retrieved"`         // RFC3339 date or timestamp
}

// Attestation is the locator for one attested pin's publisher attestation
// bundle (plan "Attestations and fetch"): the exact bundle, its digest, its
// format and the publisher identity the verifier must bind the payload to.
type Attestation struct {
	BundleURL    string `json:"bundleUrl" yaml:"bundleUrl"`
	BundleSHA256 string `json:"bundleSha256" yaml:"bundleSha256"`
	Format       string `json:"format" yaml:"format"` // bundle format/version
	Repository   string `json:"repository" yaml:"repository"`
	Workflow     string `json:"workflow" yaml:"workflow"`
}

// Attestation requirements (spec section 3, IM-18): whether a declared
// attestation gates placement when the verifying tool (the GitHub CLI) is
// absent. An omitted requirement means optional (owner clarification
// 2026-11-22); any other value fails validation.
const (
	RequirementRequired = "required" // placed only after gh verified the attestation; gh absent blocks
	RequirementOptional = "optional" // gh absent: placed on digest verification alone, with a warning
)

// AttestationDeclaration is the package-level attestation statement. Declared
// means the manifest declares publisher attestations that gh verifies at
// install (IM-18); Requirement is the closed-value gate (RequirementRequired
// or RequirementOptional, "" meaning optional); the resolver writes the
// effective value. Discovered means the resolver found publisher
// attestations; when Declared is false this is the repeatable warning input.
type AttestationDeclaration struct {
	Declared    bool   `json:"declared" yaml:"declared"`
	Discovered  bool   `json:"discovered,omitempty" yaml:"discovered,omitempty"`
	Repository  string `json:"repository,omitempty" yaml:"repository,omitempty"`
	Workflow    string `json:"workflow,omitempty" yaml:"workflow,omitempty"`
	Requirement string `json:"requirement,omitempty" yaml:"requirement,omitempty"`
}

// EffectiveRequirement is the requirement readiness and placement act on:
// the declared value, or RequirementOptional when none was given.
func (d AttestationDeclaration) EffectiveRequirement() string {
	if d.Requirement == "" {
		return RequirementOptional
	}
	return d.Requirement
}

// ValidateRequirement rejects a requirement outside the closed set, naming
// the value and both accepted values. An omitted requirement is accepted.
func (d AttestationDeclaration) ValidateRequirement() error {
	switch d.Requirement {
	case "", RequirementRequired, RequirementOptional:
		return nil
	}
	return fmt.Errorf("attestation requirement %q is not one of %s, %s (omitted means %s)", d.Requirement, RequirementRequired, RequirementOptional, RequirementOptional)
}

// ValidDigest reports whether s is "sha256:" followed by 64 lowercase hex
// characters.
func ValidDigest(s string) bool {
	hexPart, ok := strings.CutPrefix(s, "sha256:")
	if !ok || len(hexPart) != 64 || strings.ToLower(hexPart) != hexPart {
		return false
	}
	_, err := hex.DecodeString(hexPart)
	return err == nil
}

// Validate checks the pin set's shape (not its integrity mark): origin,
// identity, well-formed HTTPS locations and digests, known provenance methods
// and complete attestation locators.
func (s PinSet) Validate() error {
	if err := s.checkUTF8(); err != nil {
		return err
	}
	if s.Encoding != EncodingVersion {
		return fmt.Errorf("pin set %q: unsupported encoding %d (want %d)", s.Identity, s.Encoding, EncodingVersion)
	}
	if s.Origin != "github" && s.Origin != "patronus" {
		return fmt.Errorf("pin set %q: origin %q has no pins (only placed origins are pinned)", s.Identity, s.Origin)
	}
	if s.Identity == "" {
		return errors.New("pin set: missing identity")
	}
	if len(s.Pins) == 0 {
		return fmt.Errorf("pin set %q: no pins", s.Identity)
	}
	declared := s.Attestations != nil && s.Attestations.Declared
	if s.Attestations != nil {
		if err := s.Attestations.ValidateRequirement(); err != nil {
			return fmt.Errorf("pin set %q: %w", s.Identity, err)
		}
	}
	if declared && (s.Attestations.Repository == "" || s.Attestations.Workflow == "") {
		return fmt.Errorf("pin set %q: a declared attestation names the publisher repository and workflow", s.Identity)
	}
	seen := map[string]bool{}
	for _, p := range s.Pins {
		if seen[p.Platform] {
			return fmt.Errorf("pin set %q: duplicate pin for platform %q", s.Identity, p.Platform)
		}
		seen[p.Platform] = true
		if err := p.validate(s.Origin); err != nil {
			return fmt.Errorf("pin set %q: %w", s.Identity, err)
		}
		switch {
		case declared && p.Attestation == nil:
			return fmt.Errorf("pin set %q: attestations are declared but pin %q has no attestation locator", s.Identity, p.URL)
		case declared && p.Attestation.Repository != s.Attestations.Repository:
			return fmt.Errorf("pin set %q: pin %q attestation binds repository %q, but the declaration names %q", s.Identity, p.URL, p.Attestation.Repository, s.Attestations.Repository)
		case declared && p.Attestation.Workflow != s.Attestations.Workflow:
			return fmt.Errorf("pin set %q: pin %q attestation binds workflow %q, but the declaration names %q", s.Identity, p.URL, p.Attestation.Workflow, s.Attestations.Workflow)
		case !declared && p.Attestation != nil:
			return fmt.Errorf("pin set %q: pin %q carries an attestation locator, but the set does not declare attestations; declare them or drop the locator (undeclared packages verify by digest only)", s.Identity, p.URL)
		}
	}
	return nil
}

func (p Pin) validate(origin string) error {
	if err := httpsURL(p.URL); err != nil {
		return fmt.Errorf("pin %q: %w", p.Platform, err)
	}
	if !ValidDigest(p.SHA256) {
		return fmt.Errorf("pin %q: digest %q is not sha256:<64 hex>", p.URL, p.SHA256)
	}
	if !methodsByOrigin[origin][p.Provenance.Method] {
		return fmt.Errorf("pin %q: provenance method %q is not one the %s origin establishes (%s)", p.URL, p.Provenance.Method, origin, strings.Join(methodNames(origin), ", "))
	}
	if origin == "github" && p.Provenance.Ref == "" {
		return fmt.Errorf("pin %q: github provenance needs the ref (release tag or commit) the pin was resolved at", p.URL)
	}
	if p.Provenance.Retrieved == "" {
		return fmt.Errorf("pin %q: provenance lacks a retrieval date", p.URL)
	}
	if !validRetrieved(p.Provenance.Retrieved) {
		return fmt.Errorf("pin %q: retrieval date %q is not an RFC3339 date or timestamp", p.URL, p.Provenance.Retrieved)
	}
	if a := p.Attestation; a != nil {
		if err := httpsURL(a.BundleURL); err != nil {
			return fmt.Errorf("pin %q attestation: %w", p.URL, err)
		}
		if !ValidDigest(a.BundleSHA256) {
			return fmt.Errorf("pin %q attestation: bundle digest %q is not sha256:<64 hex>", p.URL, a.BundleSHA256)
		}
		if a.Format == "" || a.Repository == "" || a.Workflow == "" {
			return fmt.Errorf("pin %q attestation: format, repository and workflow are required", p.URL)
		}
	}
	return nil
}

// checkUTF8 requires every covered string to be valid UTF-8. The JSON encoder
// would otherwise replace invalid bytes with U+FFFD, letting two distinct
// accepted inputs canonicalize to one integrity mark (I-2).
func (s PinSet) checkUTF8() error {
	fields := []struct{ name, value string }{
		{"origin", s.Origin}, {"identity", s.Identity}, {"integrity", s.Integrity},
	}
	for i, p := range s.Platforms {
		fields = append(fields, struct{ name, value string }{fmt.Sprintf("platforms[%d]", i), p})
	}
	if a := s.Attestations; a != nil {
		fields = append(fields, struct{ name, value string }{"attestations.repository", a.Repository}, struct{ name, value string }{"attestations.workflow", a.Workflow}, struct{ name, value string }{"attestations.requirement", a.Requirement})
	}
	for i, p := range s.Pins {
		prefix := fmt.Sprintf("pins[%d].", i)
		fields = append(fields,
			struct{ name, value string }{prefix + "platform", p.Platform},
			struct{ name, value string }{prefix + "url", p.URL},
			struct{ name, value string }{prefix + "member", p.Member},
			struct{ name, value string }{prefix + "sha256", p.SHA256},
			struct{ name, value string }{prefix + "integrity", p.Integrity},
			struct{ name, value string }{prefix + "provenance.method", p.Provenance.Method},
			struct{ name, value string }{prefix + "provenance.ref", p.Provenance.Ref},
			struct{ name, value string }{prefix + "provenance.retrieved", p.Provenance.Retrieved},
		)
		if a := p.Attestation; a != nil {
			fields = append(fields,
				struct{ name, value string }{prefix + "attestation.bundleUrl", a.BundleURL},
				struct{ name, value string }{prefix + "attestation.bundleSha256", a.BundleSHA256},
				struct{ name, value string }{prefix + "attestation.format", a.Format},
				struct{ name, value string }{prefix + "attestation.repository", a.Repository},
				struct{ name, value string }{prefix + "attestation.workflow", a.Workflow},
			)
		}
	}
	for _, f := range fields {
		if !utf8.ValidString(f.value) {
			return fmt.Errorf("pin set %q: field %s is not valid UTF-8 (%q); pin text must be valid UTF-8 so the integrity mark covers its exact bytes", s.Identity, f.name, f.value)
		}
	}
	return nil
}

type pinSetAlias PinSet

// UnmarshalYAML rejects binary-tagged scalars anywhere in the pin block: a
// `!!binary` scalar would decode arbitrary bytes into a textual field and
// bypass the UTF-8 rule the integrity mark relies on.
func (s *PinSet) UnmarshalYAML(value *yaml.Node) error {
	if err := rejectBinaryScalars(value, "pins"); err != nil {
		return err
	}
	var a pinSetAlias
	if err := value.Decode(&a); err != nil {
		return err
	}
	*s = PinSet(a)
	return nil
}

func rejectBinaryScalars(n *yaml.Node, path string) error {
	switch n.Kind {
	case yaml.ScalarNode:
		if n.Tag == "!!binary" {
			return fmt.Errorf("%s: binary-tagged scalar is not accepted for a textual pin field", path)
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			if err := rejectBinaryScalars(n.Content[i+1], path+"."+n.Content[i].Value); err != nil {
				return err
			}
		}
	case yaml.SequenceNode:
		for i, c := range n.Content {
			if err := rejectBinaryScalars(c, fmt.Sprintf("%s[%d]", path, i)); err != nil {
				return err
			}
		}
	case yaml.DocumentNode, yaml.AliasNode:
		for _, c := range n.Content {
			if err := rejectBinaryScalars(c, path); err != nil {
				return err
			}
		}
	}
	return nil
}

func methodNames(origin string) []string {
	var out []string
	for _, m := range []string{MethodChecksums, MethodMetadata, MethodComputed, MethodCatalog} {
		if methodsByOrigin[origin][m] {
			out = append(out, m)
		}
	}
	return out
}

// validRetrieved accepts an RFC3339 date (2006-01-02) or timestamp.
func validRetrieved(s string) bool {
	if _, err := time.Parse("2006-01-02", s); err == nil {
		return true
	}
	_, err := time.Parse(time.RFC3339, s)
	return err == nil
}

func httpsURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return fmt.Errorf("location %q must be a plain HTTPS URL", raw)
	}
	return nil
}
