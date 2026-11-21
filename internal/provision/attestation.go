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

// trustMaterialSchema is the patronus trust document version. Version 2 adds
// the declared evidence policy, the authenticated source and the validity
// statement.
const trustMaterialSchema = 2

// EvidencePolicy is the fixed verification evidence a trust document
// requires. The document declares it; it is never derived from which keys
// happen to be present, so an incomplete root cannot weaken verification.
type EvidencePolicy string

const (
	// PolicyPublicGood is the Sigstore Public Good policy: one verified
	// transparency log inclusion, one observer timestamp (the log's
	// integrated time or an RFC 3161 timestamp) and one signed certificate
	// timestamp from a pinned CT log.
	PolicyPublicGood EvidencePolicy = "public-good"
	// PolicyTimestampAuthority is the private-instance policy without a
	// transparency log: one RFC 3161 signed timestamp from a pinned TSA.
	PolicyTimestampAuthority EvidencePolicy = "timestamp-authority"
)

// TrustSource records where the embedded trusted root was taken from so its
// provenance can be re-checked at release time: the Go module path and
// version that shipped it, the file inside that module and that file's
// SHA-256.
type TrustSource struct {
	Module  string `json:"module"`
	Version string `json:"version"`
	File    string `json:"file"`
	SHA256  string `json:"sha256"`
}

//go:embed attestation_trusted_root.json
var embeddedTrustMaterial []byte

// TrustMaterial is the pinned verifier trust document: a Sigstore trusted
// root plus the date it was pinned and the horizon after which it is treated
// as stale. The library validates certificates at observer time but has no
// notion of the document's own age, so the horizon is the fail-closed check
// (I-6): past it, verification refuses with a named diagnostic instead of
// trusting keys nobody has re-confirmed.
type TrustMaterial struct {
	Pinned   time.Time
	Horizon  time.Time
	Policy   EvidencePolicy
	Source   TrustSource
	Validity string // the document's own statement of its validity policy

	// HasTransparencyLog and HasCertificateTransparency report which evidence
	// the pinned root carries; ParseTrustMaterial requires the keys the
	// declared policy needs, and the policy, not these flags, drives the
	// verifier.
	HasTransparencyLog         bool
	HasCertificateTransparency bool
	HasTimestampAuthority      bool

	root *root.TrustedRoot
}

type trustDocument struct {
	SchemaVersion int             `json:"schemaVersion"`
	Pinned        string          `json:"pinned"`
	Horizon       string          `json:"horizon"`
	Policy        EvidencePolicy  `json:"policy"`
	Source        TrustSource     `json:"source"`
	Validity      string          `json:"validity"`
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
		Pinned: pinned, Horizon: horizon, Policy: d.Policy, Source: d.Source, Validity: d.Validity, root: tr,
		HasTransparencyLog:         len(tr.RekorLogs()) > 0,
		HasCertificateTransparency: len(tr.CTLogs()) > 0,
		HasTimestampAuthority:      len(tr.TimestampingAuthorities()) > 0,
	}
	fail := func(reason string) (*TrustMaterial, error) {
		return nil, &TrustMaterialError{Pinned: pinned, Horizon: horizon, Reason: reason}
	}
	if d.Source.Module == "" || d.Source.Version == "" || d.Source.File == "" || !pins.ValidDigest(d.Source.SHA256) {
		return fail("trust document names no authenticated source (module, version, file and sha256:<64 hex> of the trusted root file)")
	}
	switch d.Policy {
	case PolicyPublicGood:
		if !m.HasTransparencyLog {
			return fail("policy public-good requires a transparency log key, but the trusted root pins none")
		}
		if !m.HasCertificateTransparency {
			return fail("policy public-good requires a certificate transparency log key, but the trusted root pins none")
		}
	case PolicyTimestampAuthority:
		if !m.HasTimestampAuthority {
			return fail("policy timestamp-authority requires a timestamp authority, but the trusted root pins none")
		}
	case "":
		return fail("trust document declares no evidence policy (public-good or timestamp-authority)")
	default:
		return fail(fmt.Sprintf("trust document declares unknown evidence policy %q (want public-good or timestamp-authority)", d.Policy))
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

// verifierOptions encodes the declared policy with fixed thresholds: Public
// Good requires one transparency log inclusion, one observer timestamp and
// one signed certificate timestamp; the timestamp-authority policy requires
// one RFC 3161 signed timestamp. Signature time always comes from an
// observer, never WithCurrentTime().
func (m *TrustMaterial) verifierOptions() []verify.VerifierOption {
	switch m.Policy {
	case PolicyPublicGood:
		return []verify.VerifierOption{verify.WithTransparencyLog(1), verify.WithObserverTimestamps(1), verify.WithSignedCertificateTimestamps(1)}
	default:
		return []verify.VerifierOption{verify.WithSignedTimestamps(1)}
	}
}

// keyGap explains a failed verification that is a trust-material problem
// rather than a bad bundle: the bundle's transparency log entry names a log
// the pinned root does not carry (an unavailable key), or names a pinned log
// whose key validity does not cover the entry's integrated time (an expired
// key), or the signing certificate was issued outside every pinned
// certificate authority's validity window. It returns nil when the pinned
// material does cover the bundle's evidence, leaving the failure to the
// verification stage.
func (m *TrustMaterial) keyGap(b *bundle.Bundle) error {
	fail := func(reason string) error {
		return &TrustMaterialError{Pinned: m.Pinned, Horizon: m.Horizon, Reason: reason}
	}
	if m.Policy == PolicyPublicGood {
		entries, err := b.TlogEntries()
		if err == nil && len(entries) > 0 {
			logs := m.root.RekorLogs()
			covered := false
			for _, entry := range entries {
				id := hex.EncodeToString([]byte(entry.LogKeyID()))
				log, ok := logs[id]
				if !ok {
					continue
				}
				at := entry.IntegratedTime()
				if (!log.ValidityPeriodStart.IsZero() && at.Before(log.ValidityPeriodStart)) || (!log.ValidityPeriodEnd.IsZero() && at.After(log.ValidityPeriodEnd)) {
					return fail(fmt.Sprintf("the pinned transparency log key %s was not valid at the bundle's integrated time %s (pinned validity %s to %s)", id, at.UTC().Format(time.RFC3339), log.ValidityPeriodStart.UTC().Format(time.RFC3339), log.ValidityPeriodEnd.UTC().Format(time.RFC3339)))
				}
				covered = true
			}
			if !covered {
				return fail(fmt.Sprintf("the bundle's transparency log %s is not in the pinned trust material (unavailable key)", hex.EncodeToString([]byte(entries[0].LogKeyID()))))
			}
		}
	}
	content, err := b.VerificationContent()
	if err != nil {
		return nil
	}
	leaf := content.Certificate()
	if leaf == nil {
		return nil
	}
	issuedWithin := false
	for _, authority := range m.root.FulcioCertificateAuthorities() {
		fca, ok := authority.(*root.FulcioCertificateAuthority)
		if !ok {
			return nil
		}
		if (fca.ValidityPeriodStart.IsZero() || !leaf.NotBefore.Before(fca.ValidityPeriodStart)) && (fca.ValidityPeriodEnd.IsZero() || !leaf.NotBefore.After(fca.ValidityPeriodEnd)) {
			issuedWithin = true
		}
	}
	if !issuedWithin {
		return fail(fmt.Sprintf("no pinned certificate authority was valid when the signing certificate was issued (%s); the trust material predates or postdates this signature", leaf.NotBefore.UTC().Format(time.RFC3339)))
	}
	return nil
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

// supportedBundleFormats are the Sigstore bundle media types this verifier
// reads as attestation carriers. Every one wraps a DSSE envelope with an
// in-toto statement when used for attestations; the content check below
// enforces that shape, since the same media types also carry bare message
// signatures.
var supportedBundleFormats = map[string]bool{
	"application/vnd.dev.sigstore.bundle+json;version=0.1": true,
	"application/vnd.dev.sigstore.bundle+json;version=0.2": true,
	"application/vnd.dev.sigstore.bundle+json;version=0.3": true,
	"application/vnd.dev.sigstore.bundle.v0.3+json":        true,
}

// checkBundleShape requires the bundle to declare a supported format equal to
// the pinned one and to carry a DSSE envelope (an in-toto statement), never a
// bare message signature: a valid artifact signature from the right identity is
// not a publisher attestation (IM-18).
func checkBundleShape(bundleBytes []byte, locator pins.Attestation) error {
	var header struct {
		MediaType string `json:"mediaType"`
	}
	if err := json.Unmarshal(bundleBytes, &header); err != nil {
		return fmt.Errorf("bundle is not JSON: %w", err)
	}
	if !supportedBundleFormats[locator.Format] {
		return fmt.Errorf("pinned bundle format %q is not a supported Sigstore DSSE bundle format", locator.Format)
	}
	if header.MediaType != locator.Format {
		return fmt.Errorf("bundle declares media type %q, pinned format is %q", header.MediaType, locator.Format)
	}
	return nil
}

// statementCoversDigest requires the verified in-toto statement to name the
// pinned artifact digest among its subjects. The library already binds the
// digest to the envelope; this keeps the binding explicit at this boundary.
func statementCoversDigest(res *verify.VerificationResult, digestHex string) error {
	if res.Statement == nil {
		return errors.New("bundle verified without an in-toto statement; a signature alone is not an attestation")
	}
	for _, subject := range res.Statement.GetSubject() {
		if strings.EqualFold(subject.GetDigest()["sha256"], digestHex) {
			return nil
		}
	}
	return fmt.Errorf("verified statement names no subject with sha256 %s", digestHex)
}

// Verify checks, in order: trust material freshness; that bundleBytes are the
// pinned bundle (SHA-256); that they declare the pinned, supported DSSE bundle
// format and decode as a Sigstore bundle carrying a DSSE envelope; and that
// the library verifies the signature, observer timestamps, certificate chain
// and artifact digest, that the verified in-toto statement names the pinned
// digest, and that the certificate identity is the declared repository's
// workflow signed through GitHub Actions. Any failure returns a typed error
// naming the stage; nothing is decoded from the artifact here.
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
	if err := checkBundleShape(bundleBytes, locator); err != nil {
		return nil, &AttestationError{Stage: StageBundleDecode, Err: err}
	}
	var b bundle.Bundle
	if err := b.UnmarshalJSON(bundleBytes); err != nil {
		return nil, &AttestationError{Stage: StageBundleDecode, Err: err}
	}
	if b.Bundle.GetDsseEnvelope() == nil {
		return nil, &AttestationError{Stage: StageBundleDecode, Err: errors.New("bundle carries a message signature, not a DSSE envelope with an in-toto statement; a signature alone is not an attestation")}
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
		if gap := v.Trust.keyGap(&b); gap != nil {
			return nil, gap
		}
		return nil, &AttestationError{Stage: StageVerification, Err: err}
	}
	if err := statementCoversDigest(res, digestHex); err != nil {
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
