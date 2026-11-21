package provision

import (
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/sigstore/sigstore-go/pkg/bundle"
	"github.com/sigstore/sigstore-go/pkg/fulcio/certificate"
	"github.com/sigstore/sigstore-go/pkg/root"
	"github.com/sigstore/sigstore-go/pkg/verify"

	"github.com/darkquasar/patronus/internal/pins"
)

// Attestation verification (IM-18, plan "Attestations and fetch"): a declared
// publisher attestation binds the obtained artifact's digest to the declared
// repository and workflow identity. The adapter wraps the pinned sigstore-go
// verifier behind one call; trust material is embedded and pinned, never
// refreshed over the network and never read from $HOME/.sigstore.

// Attestation failure stages, in the order the verifier reaches them. Every
// stage fails before any payload decode.
const (
	StageTrustMaterial = "trust-material" // the pinned trust document is stale or unusable
	StageBundleDigest  = "bundle-digest"  // the fetched bundle is not the pinned bundle
	StageBundleDecode  = "bundle-decode"  // the bundle is not a Sigstore bundle this verifier reads
	StageVerification  = "verification"   // signature, timestamp, chain or artifact digest failed
	StageIdentity      = "identity"       // signed by an identity other than the declared publisher
)

// GitHubActionsIssuer is the OIDC issuer of GitHub Actions workflow identities.
const GitHubActionsIssuer = "https://token.actions.githubusercontent.com"

// trustMaterialSchema is the patronus trust document version.
const trustMaterialSchema = 1

//go:embed attestation_trusted_root.json
var embeddedTrustMaterial []byte

// TrustMaterial is the pinned verifier trust document: a Sigstore trusted
// root plus the date it was pinned and the horizon after which it is treated
// as stale. The library validates certificates at observer time but has no
// notion of the document's own age, so the horizon is the fail-closed check
// (I-6): past it, verification refuses with a named diagnostic instead of
// trusting keys nobody has re-confirmed.
type TrustMaterial struct {
	Pinned  time.Time
	Horizon time.Time
	Source  string

	// HasTransparencyLog and HasCertificateTransparency report which evidence
	// the pinned root can check; the verifier requires every kind it can check.
	HasTransparencyLog         bool
	HasCertificateTransparency bool
	HasTimestampAuthority      bool

	root *root.TrustedRoot
}

type trustDocument struct {
	SchemaVersion int             `json:"schemaVersion"`
	Pinned        string          `json:"pinned"`
	Horizon       string          `json:"horizon"`
	Source        string          `json:"source"`
	TrustedRoot   json.RawMessage `json:"trustedRoot"`
}

// ParseTrustMaterial decodes a patronus trust document. The embedded trusted
// root is parsed with root.NewTrustedRootFromJSON, the library's offline
// pinned-root path; no TUF client is involved.
func ParseTrustMaterial(doc []byte) (*TrustMaterial, error) {
	var d trustDocument
	if err := json.Unmarshal(doc, &d); err != nil {
		return nil, &TrustMaterialError{Reason: fmt.Sprintf("trust document is not JSON: %v", err)}
	}
	if d.SchemaVersion != trustMaterialSchema {
		return nil, &TrustMaterialError{Reason: fmt.Sprintf("trust document schema %d is not %d", d.SchemaVersion, trustMaterialSchema)}
	}
	pinned, err := time.Parse(time.RFC3339, d.Pinned)
	if err != nil {
		return nil, &TrustMaterialError{Reason: fmt.Sprintf("trust document pin date %q: %v", d.Pinned, err)}
	}
	horizon, err := time.Parse(time.RFC3339, d.Horizon)
	if err != nil {
		return nil, &TrustMaterialError{Reason: fmt.Sprintf("trust document horizon %q: %v", d.Horizon, err)}
	}
	if !horizon.After(pinned) {
		return nil, &TrustMaterialError{Pinned: pinned, Horizon: horizon, Reason: "trust document horizon does not follow its pin date"}
	}
	if len(d.TrustedRoot) == 0 {
		return nil, &TrustMaterialError{Pinned: pinned, Horizon: horizon, Reason: "trust document carries no trusted root"}
	}
	tr, err := root.NewTrustedRootFromJSON(d.TrustedRoot)
	if err != nil {
		return nil, &TrustMaterialError{Pinned: pinned, Horizon: horizon, Reason: fmt.Sprintf("trusted root unusable: %v", err)}
	}
	m := &TrustMaterial{
		Pinned: pinned, Horizon: horizon, Source: d.Source, root: tr,
		HasTransparencyLog:         len(tr.RekorLogs()) > 0,
		HasCertificateTransparency: len(tr.CTLogs()) > 0,
		HasTimestampAuthority:      len(tr.TimestampingAuthorities()) > 0,
	}
	if !m.HasTransparencyLog && !m.HasTimestampAuthority {
		return nil, &TrustMaterialError{Pinned: pinned, Horizon: horizon, Reason: "trusted root lists neither a transparency log nor a timestamp authority, so no signature time can be established"}
	}
	return m, nil
}

// EmbeddedTrustMaterial returns the trust document compiled into this binary.
func EmbeddedTrustMaterial() (*TrustMaterial, error) {
	return ParseTrustMaterial(embeddedTrustMaterial)
}

// Check fails closed when the document is stale at now. It reads the injected
// clock only to judge the document's age; signature times come from the
// bundle's observer timestamps, never from the wall clock.
func (m *TrustMaterial) Check(now time.Time) error {
	if now.After(m.Horizon) {
		return &TrustMaterialError{Pinned: m.Pinned, Horizon: m.Horizon, Reason: fmt.Sprintf("the pinned verifier trust material (pinned %s) passed its horizon %s", m.Pinned.Format("2006-01-02"), m.Horizon.Format("2006-01-02"))}
	}
	return nil
}

// verifierOptions requires every kind of evidence the pinned root can check:
// transparency-log inclusion and observer timestamps when Rekor logs are
// pinned, signed certificate timestamps when CT logs are pinned, and RFC 3161
// signed timestamps when only timestamp authorities are. Signature time
// always comes from an observer, never WithCurrentTime().
func (m *TrustMaterial) verifierOptions() []verify.VerifierOption {
	var opts []verify.VerifierOption
	if m.HasTransparencyLog {
		opts = append(opts, verify.WithTransparencyLog(1), verify.WithObserverTimestamps(1))
	} else {
		opts = append(opts, verify.WithSignedTimestamps(1))
	}
	if m.HasCertificateTransparency {
		opts = append(opts, verify.WithSignedCertificateTimestamps(1))
	}
	return opts
}

// TrustMaterialError is the named trust-material diagnostic: the pinned
// verifier policy is stale or cannot establish validity. Its instruction is
// fixed, because there is no deploy-time refresh (plan: no silent weakening).
type TrustMaterialError struct {
	Pinned  time.Time
	Horizon time.Time
	Reason  string
}

func (e *TrustMaterialError) Error() string {
	return fmt.Sprintf("verifier trust material: %s; attestation verification fails closed. Obtain a supported Patronus release carrying current trust material", e.Reason)
}

// AttestationError is a declared attestation that did not verify, with the
// stage it failed at. It unwraps the verifier's error.
type AttestationError struct {
	Stage string
	Err   error
}

func (e *AttestationError) Error() string {
	return fmt.Sprintf("attestation %s: %v", e.Stage, e.Err)
}

// Unwrap exposes the underlying failure.
func (e *AttestationError) Unwrap() error { return e.Err }

// AttestationResult is the verified binding: the signing identity the
// certificate asserted and the observer timestamps the signature was placed at.
type AttestationResult struct {
	SubjectAlternativeName string
	Issuer                 string
	SourceRepository       string
	Timestamps             []time.Time
}

// AttestationVerifier verifies pinned attestation bundles against pinned trust
// material. Now is the clock used only for the trust-material horizon; nil
// means time.Now.
type AttestationVerifier struct {
	Trust *TrustMaterial
	Now   func() time.Time
}

// AttestationChecker is the seam the placed obtainer calls; the real
// implementation is AttestationVerifier and tests use locally signed bundles
// through it.
type AttestationChecker interface {
	Verify(bundleBytes []byte, artifactSHA256 string, locator pins.Attestation) (*AttestationResult, error)
}

var _ AttestationChecker = (*AttestationVerifier)(nil)

var repositoryPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)

// Verify checks, in order: trust material freshness; that bundleBytes are the
// pinned bundle (SHA-256); that they decode as a Sigstore bundle; and that the
// library verifies the signature, observer timestamps, certificate chain and
// artifact digest, then that the certificate identity is the declared
// repository's workflow signed through GitHub Actions. Any failure returns a
// typed error naming the stage; nothing is decoded from the artifact here.
func (v *AttestationVerifier) Verify(bundleBytes []byte, artifactSHA256 string, locator pins.Attestation) (*AttestationResult, error) {
	if v.Trust == nil {
		return nil, &TrustMaterialError{Reason: "no trust material configured"}
	}
	now := time.Now
	if v.Now != nil {
		now = v.Now
	}
	if err := v.Trust.Check(now()); err != nil {
		return nil, err
	}
	if !pins.ValidDigest(locator.BundleSHA256) {
		return nil, &AttestationError{Stage: StageBundleDigest, Err: fmt.Errorf("pinned bundle digest %q is not sha256:<64 hex>", locator.BundleSHA256)}
	}
	if got := pins.Sum(bundleBytes); got != locator.BundleSHA256 {
		return nil, &AttestationError{Stage: StageBundleDigest, Err: fmt.Errorf("bundle at %s hashes to %s, pinned %s", locator.BundleURL, got, locator.BundleSHA256)}
	}
	digestHex, ok := strings.CutPrefix(artifactSHA256, "sha256:")
	digest, err := hex.DecodeString(digestHex)
	if !ok || err != nil || len(digest) != 32 {
		return nil, &AttestationError{Stage: StageVerification, Err: fmt.Errorf("artifact digest %q is not sha256:<64 hex>", artifactSHA256)}
	}
	identity, err := publisherIdentity(locator)
	if err != nil {
		return nil, &AttestationError{Stage: StageIdentity, Err: err}
	}
	var b bundle.Bundle
	if err := b.UnmarshalJSON(bundleBytes); err != nil {
		return nil, &AttestationError{Stage: StageBundleDecode, Err: err}
	}
	verifier, err := verify.NewVerifier(v.Trust.root, v.Trust.verifierOptions()...)
	if err != nil {
		return nil, &TrustMaterialError{Pinned: v.Trust.Pinned, Horizon: v.Trust.Horizon, Reason: fmt.Sprintf("verifier cannot be configured from the pinned root: %v", err)}
	}
	policy := verify.NewPolicy(verify.WithArtifactDigest("sha256", digest), verify.WithCertificateIdentity(identity))
	res, err := verifier.Verify(&b, policy)
	if err != nil {
		var noIdentity *verify.ErrNoMatchingCertificateIdentity
		if errors.As(err, &noIdentity) {
			return nil, &AttestationError{Stage: StageIdentity, Err: fmt.Errorf("signed by an identity other than %s %s: %w", locator.Repository, locator.Workflow, err)}
		}
		return nil, &AttestationError{Stage: StageVerification, Err: err}
	}
	out := &AttestationResult{}
	if res.Signature != nil && res.Signature.Certificate != nil {
		out.SubjectAlternativeName = res.Signature.Certificate.SubjectAlternativeName
		out.Issuer = res.Signature.Certificate.Extensions.Issuer
		out.SourceRepository = res.Signature.Certificate.Extensions.SourceRepositoryURI
	}
	for _, ts := range res.VerifiedTimestamps {
		out.Timestamps = append(out.Timestamps, ts.Timestamp)
	}
	return out, nil
}

// publisherIdentity builds the certificate identity a declared repository and
// workflow must present: the workflow SAN under that repository (any ref),
// the GitHub Actions issuer and the source repository extension. SAN and
// issuer criteria are both mandatory in sigstore-go v1.2.2+.
func publisherIdentity(locator pins.Attestation) (verify.CertificateIdentity, error) {
	if !repositoryPattern.MatchString(locator.Repository) {
		return verify.CertificateIdentity{}, fmt.Errorf("attestation repository %q must be owner/repo", locator.Repository)
	}
	if locator.Workflow == "" || strings.HasPrefix(locator.Workflow, "/") || strings.Contains(locator.Workflow, "@") {
		return verify.CertificateIdentity{}, fmt.Errorf("attestation workflow %q must be a repository-relative workflow path", locator.Workflow)
	}
	san, err := verify.NewSANMatcher("", "^https://github\\.com/"+regexp.QuoteMeta(locator.Repository)+"/"+regexp.QuoteMeta(locator.Workflow)+"@")
	if err != nil {
		return verify.CertificateIdentity{}, err
	}
	issuer, err := verify.NewIssuerMatcher(GitHubActionsIssuer, "")
	if err != nil {
		return verify.CertificateIdentity{}, err
	}
	return verify.NewCertificateIdentity(san, issuer, certificate.Extensions{SourceRepositoryURI: "https://github.com/" + locator.Repository})
}
