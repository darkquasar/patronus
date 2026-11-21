package provision

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/sigstore/sigstore-go/pkg/testing/ca"

	"github.com/darkquasar/patronus/internal/pins"
)

func bytesReader(b []byte) *bytes.Reader { return bytes.NewReader(b) }

func attestationFixtureIdentity() attestationIdentity {
	return attestationIdentity{Repository: "fixture-org/fixture-cli", Workflow: ".github/workflows/release.yml", Ref: "refs/tags/v1.0.0", Issuer: attestationFixtureIssuer}
}

func attestationFixtureLocator(bundle []byte) pins.Attestation {
	return pins.Attestation{
		BundleURL:    "https://example.invalid/attestations/fixture.sigstore.json",
		BundleSHA256: pins.Sum(bundle),
		Format:       "application/vnd.dev.sigstore.bundle.v0.3+json",
		Repository:   "fixture-org/fixture-cli",
		Workflow:     ".github/workflows/release.yml",
	}
}

func TestAttestationVerifierAcceptsLocallySignedBundle(t *testing.T) {
	f := attestationFixtureNew(t)
	artifact := []byte("#!/bin/sh\necho fixture-cli\n")
	bundle := f.bundle(t, artifact, attestationFixtureIdentity())
	trust, err := ParseTrustMaterial(f.trustMaterial)
	if err != nil {
		t.Fatal(err)
	}
	v := &AttestationVerifier{Trust: trust, Now: func() time.Time { return f.now }}
	res, err := v.Verify(bundle, pins.Sum(artifact), attestationFixtureLocator(bundle))
	if err != nil {
		t.Fatalf("locally signed bundle rejected: %v", err)
	}
	if res.SubjectAlternativeName != "https://github.com/fixture-org/fixture-cli/.github/workflows/release.yml@refs/tags/v1.0.0" {
		t.Fatalf("SAN = %q", res.SubjectAlternativeName)
	}
	if res.SourceRepository != "https://github.com/fixture-org/fixture-cli" || res.Issuer != attestationFixtureIssuer {
		t.Fatalf("identity = %+v", res)
	}
	if len(res.Timestamps) != 1 || res.Timestamps[0].Sub(f.now).Abs() > 2*time.Second {
		t.Fatalf("timestamps = %v (now %v)", res.Timestamps, f.now)
	}
}

func TestAttestationVerifierRejectsBeforeDecode(t *testing.T) {
	f := attestationFixtureNew(t)
	other := attestationFixtureNew(t) // an unrelated local Sigstore: untrusted issuer
	artifact := []byte("#!/bin/sh\necho fixture-cli\n")
	id := attestationFixtureIdentity()
	good := f.bundle(t, artifact, id)
	trust, err := ParseTrustMaterial(f.trustMaterial)
	if err != nil {
		t.Fatal(err)
	}
	wrongRepo := id
	wrongRepo.Repository = "other-org/fixture-cli"
	wrongWorkflow := id
	wrongWorkflow.Workflow = ".github/workflows/nightly.yml"
	wrongIssuer := id
	wrongIssuer.Issuer = "https://accounts.example.invalid"
	tampered := append([]byte(nil), good...)
	tampered[len(tampered)/2] ^= 0x01

	cases := []struct {
		name    string
		bundle  []byte
		digest  string
		locator func(b []byte) pins.Attestation
		stage   string
		mention string
	}{
		{"wrong bundle digest", good, pins.Sum(artifact), func(b []byte) pins.Attestation {
			l := attestationFixtureLocator(b)
			l.BundleSHA256 = pins.Sum([]byte("other"))
			return l
		}, StageBundleDigest, "bundle"},
		{"altered bundle bytes", tampered, pins.Sum(artifact), func([]byte) pins.Attestation { return attestationFixtureLocator(good) }, StageBundleDigest, "pinned"},
		{"undecodable bundle", []byte("{\"mediaType\":\"application/vnd.dev.sigstore.bundle.v0.3+json\"}"), pins.Sum(artifact), attestationFixtureLocator, StageBundleDecode, "bundle-decode"},
		{"wrong artifact digest", good, pins.Sum([]byte("not the artifact")), attestationFixtureLocator, StageVerification, "verification"},
		{"wrong repository", f.bundle(t, artifact, wrongRepo), pins.Sum(artifact), attestationFixtureLocator, StageIdentity, "fixture-org/fixture-cli"},
		{"wrong workflow", f.bundle(t, artifact, wrongWorkflow), pins.Sum(artifact), attestationFixtureLocator, StageIdentity, "release.yml"},
		{"wrong issuer", f.bundle(t, artifact, wrongIssuer), pins.Sum(artifact), attestationFixtureLocator, StageIdentity, "identity"},
		{"untrusted signing authority", other.bundle(t, artifact, id), pins.Sum(artifact), attestationFixtureLocator, StageVerification, "verification"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := &AttestationVerifier{Trust: trust, Now: func() time.Time { return f.now }}
			_, err := v.Verify(tc.bundle, tc.digest, tc.locator(tc.bundle))
			if err == nil {
				t.Fatal("verification succeeded")
			}
			var ae *AttestationError
			if !errors.As(err, &ae) || ae.Stage != tc.stage {
				t.Fatalf("error %T %v: want stage %s", err, err, tc.stage)
			}
			if !strings.Contains(err.Error(), tc.mention) {
				t.Fatalf("error %q does not mention %q", err, tc.mention)
			}
		})
	}
}

func TestAttestationVerifierFailsClosedOnStaleTrustMaterial(t *testing.T) {
	f := attestationFixtureNew(t)
	artifact := []byte("#!/bin/sh\necho fixture-cli\n")
	good := f.bundle(t, artifact, attestationFixtureIdentity())
	trust, err := ParseTrustMaterial(f.trustMaterial)
	if err != nil {
		t.Fatal(err)
	}
	v := &AttestationVerifier{Trust: trust, Now: func() time.Time { return f.horizon.Add(time.Hour) }}
	_, err = v.Verify(good, pins.Sum(artifact), attestationFixtureLocator(good))
	var tm *TrustMaterialError
	if !errors.As(err, &tm) || !strings.Contains(err.Error(), "supported Patronus release") {
		t.Fatalf("stale trust material error = %v", err)
	}
}

func TestEmbeddedTrustMaterialIsPinnedPublicGood(t *testing.T) {
	trust, err := EmbeddedTrustMaterial()
	if err != nil {
		t.Fatal(err)
	}
	if trust.Pinned.IsZero() || !trust.Horizon.After(trust.Pinned) {
		t.Fatalf("pinned %v horizon %v", trust.Pinned, trust.Horizon)
	}
	if !trust.HasTransparencyLog || !trust.HasCertificateTransparency {
		t.Fatalf("public-good material should list Rekor and CT logs: %+v", trust)
	}
	if trust.Policy != PolicyPublicGood {
		t.Fatalf("policy = %q, want %q", trust.Policy, PolicyPublicGood)
	}
	if trust.Source.Module != "github.com/sigstore/sigstore-go" || trust.Source.Version != "v1.3.0" || trust.Source.File != "examples/trusted-root-public-good.json" || !pins.ValidDigest(trust.Source.SHA256) || trust.Validity == "" {
		t.Fatalf("authenticated source not recorded: %+v validity %q", trust.Source, trust.Validity)
	}
	if err := trust.Check(trust.Pinned.Add(time.Hour)); err != nil {
		t.Fatalf("fresh material rejected: %v", err)
	}
	err = trust.Check(trust.Horizon.Add(time.Second))
	var tm *TrustMaterialError
	if !errors.As(err, &tm) || !strings.Contains(err.Error(), "trust material") || !strings.Contains(err.Error(), "supported Patronus release") {
		t.Fatalf("stale material error = %v", err)
	}
	if _, err := ParseTrustMaterial([]byte(`{"schemaVersion":2,"policy":"public-good","pinned":"2026-01-01T00:00:00Z","horizon":"2025-01-01T00:00:00Z","trustedRoot":{}}`)); err == nil {
		t.Fatal("horizon before pin accepted")
	}
}

// TestAttestationVerifierRejectsSignatureWithoutStatement (F01, IM-18): a
// correctly signed bare message signature from the declared repository and
// workflow is not a publisher attestation. It fails with a typed error before
// any signature is verified, as does a bundle whose media type is not the
// pinned format or not a supported DSSE bundle format at all.
func TestAttestationVerifierRejectsSignatureWithoutStatement(t *testing.T) {
	f := attestationFixtureNew(t)
	artifact := []byte("#!/bin/sh\necho fixture-cli\n")
	id := attestationFixtureIdentity()
	trust, err := ParseTrustMaterial(f.trustMaterial)
	if err != nil {
		t.Fatal(err)
	}
	v := &AttestationVerifier{Trust: trust, Now: func() time.Time { return f.now }}
	good := f.bundle(t, artifact, id)
	if _, err := v.Verify(good, pins.Sum(artifact), attestationFixtureLocator(good)); err != nil {
		t.Fatalf("control: attested bundle rejected: %v", err)
	}
	bare := f.messageSignatureBundle(t, artifact, id)
	cases := []struct {
		name    string
		bundle  []byte
		locator pins.Attestation
		mention string
	}{
		{"bare message signature from the right identity", bare, attestationFixtureLocator(bare), "statement"},
		{"media type differs from the pinned format", good, func() pins.Attestation {
			l := attestationFixtureLocator(good)
			l.Format = "application/vnd.dev.sigstore.bundle+json;version=0.2"
			return l
		}(), "format"},
		{"unsupported media type", []byte(strings.Replace(string(good), "application/vnd.dev.sigstore.bundle.v0.3+json", "application/vnd.dev.cosign.simplesigning.v1+json", 1)), func() pins.Attestation {
			altered := []byte(strings.Replace(string(good), "application/vnd.dev.sigstore.bundle.v0.3+json", "application/vnd.dev.cosign.simplesigning.v1+json", 1))
			l := attestationFixtureLocator(altered)
			l.Format = "application/vnd.dev.cosign.simplesigning.v1+json"
			return l
		}(), "format"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := v.Verify(tc.bundle, pins.Sum(artifact), tc.locator)
			if err == nil {
				t.Fatalf("verification succeeded: %+v", res)
			}
			var ae *AttestationError
			if !errors.As(err, &ae) || ae.Stage != StageBundleDecode {
				t.Fatalf("error %T %v: want stage %s", err, err, StageBundleDecode)
			}
			if !strings.Contains(err.Error(), tc.mention) {
				t.Fatalf("error %q does not mention %q", err, tc.mention)
			}
		})
	}
}

// TestParseTrustMaterialRequiresDeclaredPolicyAndSource (F08): the evidence
// policy is declared by the trust document, never inferred from which keys
// happen to be present. A document without a policy, with an unknown policy,
// with a policy its root cannot serve (public-good over a TSA-only root), or
// without an authenticated source is unusable trust material.
func TestParseTrustMaterialRequiresDeclaredPolicyAndSource(t *testing.T) {
	f := attestationFixtureNew(t)
	var doc map[string]any
	if err := json.Unmarshal(f.trustMaterial, &doc); err != nil {
		t.Fatal(err)
	}
	render := func(mutate func(map[string]any)) []byte {
		copy := map[string]any{}
		for k, v := range doc {
			copy[k] = v
		}
		mutate(copy)
		out, err := json.Marshal(copy)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	cases := []struct {
		name    string
		doc     []byte
		mention string
	}{
		{"no policy", render(func(m map[string]any) { delete(m, "policy") }), "policy"},
		{"unknown policy", render(func(m map[string]any) { m["policy"] = "trust-me" }), "policy"},
		{"public-good policy over a timestamp-authority root", render(func(m map[string]any) { m["policy"] = "public-good" }), "transparency log"},
		{"no source", render(func(m map[string]any) { delete(m, "source") }), "source"},
		{"malformed source digest", render(func(m map[string]any) {
			m["source"] = map[string]string{"module": "x", "version": "v1", "file": "f", "sha256": "nope"}
		}), "source"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseTrustMaterial(tc.doc)
			var tm *TrustMaterialError
			if !errors.As(err, &tm) || !strings.Contains(err.Error(), tc.mention) {
				t.Fatalf("ParseTrustMaterial = %v, want TrustMaterialError mentioning %q", err, tc.mention)
			}
		})
	}
	if _, err := ParseTrustMaterial(f.trustMaterial); err != nil {
		t.Fatalf("control: fixture document rejected: %v", err)
	}
}

// TestAttestationVerifierPublicGoodPolicyWithLocalLogs (F08): the production
// evidence policy (one verified transparency log inclusion, one observer
// timestamp, one SCT) runs against a local Rekor and CT log with real
// cryptography. The complete bundle verifies with the log's integrated time as
// its observer timestamp; a bundle lacking the log entry or the SCT fails
// verification; an inclusion promise from a log the root does not pin, or a
// pinned log key that had expired at the integrated time, is the named
// trust-material diagnostic rather than a generic verification failure.
func TestAttestationVerifierPublicGoodPolicyWithLocalLogs(t *testing.T) {
	f := attestationFixturePublicGood(t)
	artifact := []byte("#!/bin/sh\necho fixture-cli\n")
	id := attestationFixtureIdentity()
	statement := attestationFixtureStatement(t, artifact)
	trust, err := ParseTrustMaterial(f.trustMaterial)
	if err != nil {
		t.Fatal(err)
	}
	v := &AttestationVerifier{Trust: trust, Now: func() time.Time { return f.now }}
	good := f.bundleWith(t, statement, id, bundleOptions{})
	res, err := v.Verify(good, pins.Sum(artifact), attestationFixtureLocator(good))
	if err != nil {
		t.Fatalf("public-good bundle rejected: %v", err)
	}
	if len(res.Timestamps) != 1 || res.Timestamps[0].Sub(f.now).Abs() > 2*time.Second {
		t.Fatalf("observer timestamps = %v (integrated at %v)", res.Timestamps, f.now)
	}
	foreign, err := ca.NewVirtualSigstore()
	if err != nil {
		t.Fatal(err)
	}
	noLog := f.bundleWith(t, statement, id, bundleOptions{withoutTlog: true})
	noSCT := f.bundleWith(t, statement, id, bundleOptions{withoutSCT: true})
	foreignLog := f.bundleWith(t, statement, id, bundleOptions{foreignLog: foreign})
	cases := []struct {
		name     string
		bundle   []byte
		trustErr bool
		stage    string
		mention  string
	}{
		{"no transparency log entry", noLog, false, StageVerification, "log"},
		{"no signed certificate timestamp", noSCT, false, StageVerification, "SCT"},
		{"inclusion promise from an unpinned log", foreignLog, true, "", "transparency log"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := v.Verify(tc.bundle, pins.Sum(artifact), attestationFixtureLocator(tc.bundle))
			if err == nil {
				t.Fatal("verification succeeded")
			}
			var tm *TrustMaterialError
			if errors.As(err, &tm) != tc.trustErr {
				t.Fatalf("trust material error presence = %v, want %v (%v)", !tc.trustErr, tc.trustErr, err)
			}
			if tc.stage != "" {
				var ae *AttestationError
				if !errors.As(err, &ae) || ae.Stage != tc.stage {
					t.Fatalf("error %T %v: want stage %s", err, err, tc.stage)
				}
			}
			if !strings.Contains(err.Error(), tc.mention) {
				t.Fatalf("error %q does not mention %q", err, tc.mention)
			}
		})
	}
	// The same key, pinned with a validity that ended before the entry was
	// integrated: an expired trust key, named as such.
	expiredRoot := f.trustedRootJSON(t, f.fulcioCA(t), f.tsaAuthority(t), f.now.Add(-time.Hour))
	expired, err := ParseTrustMaterial(attestationFixtureDocument(t, f.pinned, f.horizon, f.policy, expiredRoot))
	if err != nil {
		t.Fatal(err)
	}
	_, err = (&AttestationVerifier{Trust: expired, Now: func() time.Time { return f.now }}).Verify(good, pins.Sum(artifact), attestationFixtureLocator(good))
	var tm *TrustMaterialError
	if !errors.As(err, &tm) || !strings.Contains(err.Error(), "valid") {
		t.Fatalf("expired log key = %v, want TrustMaterialError naming the validity", err)
	}
}
