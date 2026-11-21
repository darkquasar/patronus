package provision

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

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
	if err := trust.Check(trust.Pinned.Add(time.Hour)); err != nil {
		t.Fatalf("fresh material rejected: %v", err)
	}
	err = trust.Check(trust.Horizon.Add(time.Second))
	var tm *TrustMaterialError
	if !errors.As(err, &tm) || !strings.Contains(err.Error(), "trust material") || !strings.Contains(err.Error(), "supported Patronus release") {
		t.Fatalf("stale material error = %v", err)
	}
	if _, err := ParseTrustMaterial([]byte(`{"schemaVersion":1,"pinned":"2026-01-01T00:00:00Z","horizon":"2025-01-01T00:00:00Z","trustedRoot":{}}`)); err == nil {
		t.Fatal("horizon before pin accepted")
	}
}
