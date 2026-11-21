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

var methods = map[string]bool{MethodChecksums: true, MethodMetadata: true, MethodComputed: true, MethodCatalog: true}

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

// AttestationDeclaration is the package-level attestation statement. Declared
// means the manifest requires attestation verification (IM-18). Discovered
// means the resolver found publisher attestations; when Declared is false this
// is the repeatable warning input.
type AttestationDeclaration struct {
	Declared   bool   `json:"declared" yaml:"declared"`
	Discovered bool   `json:"discovered,omitempty" yaml:"discovered,omitempty"`
	Repository string `json:"repository,omitempty" yaml:"repository,omitempty"`
	Workflow   string `json:"workflow,omitempty" yaml:"workflow,omitempty"`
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
	seen := map[string]bool{}
	for _, p := range s.Pins {
		if seen[p.Platform] {
			return fmt.Errorf("pin set %q: duplicate pin for platform %q", s.Identity, p.Platform)
		}
		seen[p.Platform] = true
		if err := p.validate(); err != nil {
			return fmt.Errorf("pin set %q: %w", s.Identity, err)
		}
		if s.Attestations != nil && s.Attestations.Declared && p.Attestation == nil {
			return fmt.Errorf("pin set %q: attestations are declared but pin %q has no attestation locator", s.Identity, p.URL)
		}
	}
	return nil
}

func (p Pin) validate() error {
	if err := httpsURL(p.URL); err != nil {
		return fmt.Errorf("pin %q: %w", p.Platform, err)
	}
	if !ValidDigest(p.SHA256) {
		return fmt.Errorf("pin %q: digest %q is not sha256:<64 hex>", p.URL, p.SHA256)
	}
	if !methods[p.Provenance.Method] {
		return fmt.Errorf("pin %q: unknown provenance method %q", p.URL, p.Provenance.Method)
	}
	if p.Provenance.Retrieved == "" {
		return fmt.Errorf("pin %q: provenance lacks a retrieval date", p.URL)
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

func httpsURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return fmt.Errorf("location %q must be a plain HTTPS URL", raw)
	}
	return nil
}
