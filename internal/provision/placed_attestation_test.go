package provision

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/darkquasar/patronus/internal/manifest"
	"github.com/darkquasar/patronus/internal/pins"
)

// placedFixtureAttestedPins pins the two-platform binary with a declared
// attestation locator per pin.
func placedFixtureAttestedPins(linuxTarGz, windowsZip, linuxBundle, windowsBundle []byte) pins.PinSet {
	set := placedFixtureBinaryPins(linuxTarGz, windowsZip)
	set.Attestations = &pins.AttestationDeclaration{Declared: true, Repository: "fixture-org/fixture-cli", Workflow: ".github/workflows/release.yml"}
	for i, b := range [][]byte{linuxBundle, windowsBundle} {
		set.Pins[i].Attestation = &pins.Attestation{
			BundleURL:    "https://api.github.invalid/attestations/" + set.Pins[i].Platform + ".sigstore.json",
			BundleSHA256: pins.Sum(b),
			Format:       "application/vnd.dev.sigstore.bundle.v0.3+json",
			Repository:   "fixture-org/fixture-cli",
			Workflow:     ".github/workflows/release.yml",
		}
	}
	return set
}

const placedFixtureAttestedYAML = `apiVersion: patronus/v4
family: package
role: tool
name: fixture-cli
version: 1.0.0
description: invented attested binary package
from:
  github:
    repository: fixture-org/fixture-cli
    release: v1.0.0
    assets:
      linux/amd64: fixture-cli-linux-amd64.tar.gz
      windows/amd64: fixture-cli-windows-amd64.zip
    member: fixture-cli
    members:
      windows/amd64: fixture-cli.exe
    attestations:
      declared: true
      repository: fixture-org/fixture-cli
      workflow: .github/workflows/release.yml
platforms: [linux/amd64, windows/amd64]
commands:
  - name: fixture-cli
`

func TestPlacedVerifiesDeclaredAttestationBeforeDecode(t *testing.T) {
	f := attestationFixtureNew(t)
	id := attestationFixtureIdentity()
	linuxTarGz := placedFixtureTarGz(t, []placedFixtureMember{{"fixture-cli", 0755, 0, "#!/bin/sh\necho attested\n"}})
	windowsZip := placedFixtureZip(t, "fixture-cli.exe", "MZ attested")
	linuxBundle := f.bundle(t, linuxTarGz, id)
	windowsBundle := f.bundle(t, windowsZip, id)
	set := placedFixtureAttestedPins(linuxTarGz, windowsZip, linuxBundle, windowsBundle)
	pkg := placedFixturePackage(t, placedFixtureAttestedYAML, set)
	trust, err := ParseTrustMaterial(f.trustMaterial)
	if err != nil {
		t.Fatal(err)
	}
	bodies := map[string][]byte{set.Pins[0].URL: linuxTarGz, set.Pins[1].URL: windowsZip, set.Pins[0].Attestation.BundleURL: linuxBundle, set.Pins[1].Attestation.BundleURL: windowsBundle}
	verifier := &AttestationVerifier{Trust: trust, Now: func() time.Time { return f.now }}

	fetch := &placedFixtureFetcher{bodies: bodies}
	acq, err := (&Placed{Fetch: fetch, Attest: verifier}).Obtain(context.Background(), placedFixtureRequest(pkg, "github", "linux", "amd64"))
	if err != nil {
		t.Fatalf("valid locally signed bundle rejected: %v", err)
	}
	if len(acq.Files) != 1 || acq.Files[0].Path != "fixture-cli" {
		t.Fatalf("files = %+v", acq.Files)
	}
	if len(fetch.calls) != 2 || fetch.calls[1] != set.Pins[0].Attestation.BundleURL {
		t.Fatalf("bundle not fetched through the same transport: %v", fetch.calls)
	}

	wrongRepo := id
	wrongRepo.Repository = "other-org/fixture-cli"
	wrongWorkflow := id
	wrongWorkflow.Workflow = ".github/workflows/nightly.yml"
	cases := []struct {
		name     string
		mutate   func(bodies map[string][]byte)
		now      time.Time
		trustErr bool
		stage    string
		mention  string
	}{
		{"missing bundle", func(b map[string][]byte) { delete(b, set.Pins[0].Attestation.BundleURL) }, f.now, false, StageAttestation, "404"},
		{"wrong bundle digest", func(b map[string][]byte) { b[set.Pins[0].Attestation.BundleURL] = windowsBundle }, f.now, false, StageAttestation, StageBundleDigest},
		{"invalid bundle", func(b map[string][]byte) { b[set.Pins[0].Attestation.BundleURL] = []byte("not a bundle") }, f.now, false, StageAttestation, StageBundleDigest},
		{"stale trust policy", func(map[string][]byte) {}, f.horizon.Add(time.Hour), true, StageAttestation, "supported Patronus release"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b := map[string][]byte{}
			for k, v := range bodies {
				b[k] = v
			}
			tc.mutate(b)
			fetch := &placedFixtureFetcher{bodies: b}
			v := &AttestationVerifier{Trust: trust, Now: func() time.Time { return tc.now }}
			acq, err := (&Placed{Fetch: fetch, Attest: v}).Obtain(context.Background(), placedFixtureRequest(pkg, "github", "linux", "amd64"))
			placedFixtureError(t, acq, err, tc.stage, "linux/amd64")
			if !strings.Contains(err.Error(), tc.mention) {
				t.Fatalf("error %v does not mention %q", err, tc.mention)
			}
			var tm *TrustMaterialError
			if errors.As(err, &tm) != tc.trustErr {
				t.Fatalf("trust material error presence = %v, want %v (%v)", !tc.trustErr, tc.trustErr, err)
			}
		})
	}
	// Wrong publisher identities: bundles that verify cryptographically but
	// were signed by another repository or workflow.
	for name, badID := range map[string]attestationIdentity{"wrong repository": wrongRepo, "wrong workflow": wrongWorkflow} {
		t.Run(name, func(t *testing.T) {
			bad := f.bundle(t, linuxTarGz, badID)
			badSet := placedFixtureAttestedPins(linuxTarGz, windowsZip, bad, windowsBundle)
			badPkg := placedFixturePackage(t, placedFixtureAttestedYAML, badSet)
			fetch := &placedFixtureFetcher{bodies: map[string][]byte{badSet.Pins[0].URL: linuxTarGz, badSet.Pins[0].Attestation.BundleURL: bad}}
			acq, err := (&Placed{Fetch: fetch, Attest: verifier}).Obtain(context.Background(), placedFixtureRequest(badPkg, "github", "linux", "amd64"))
			placedFixtureError(t, acq, err, StageAttestation, "linux/amd64")
			var ae *AttestationError
			if !errors.As(err, &ae) || ae.Stage != StageIdentity {
				t.Fatalf("error %v is not an identity failure", err)
			}
		})
	}
	// Undeclared attestations: a bundle is never fetched (digest-only).
	plain := placedFixturePackage(t, placedFixtureBinaryYAML, placedFixtureBinaryPins(linuxTarGz, windowsZip))
	fetch = &placedFixtureFetcher{bodies: bodies}
	if _, err := (&Placed{Fetch: fetch, Attest: verifier}).Obtain(context.Background(), placedFixtureRequest(plain, "github", "linux", "amd64")); err != nil || len(fetch.calls) != 1 {
		t.Fatalf("undeclared package: %v calls %v", err, fetch.calls)
	}
}

func TestPlacedRefusesNonHTTPSRedirectsForPayloadAndBundle(t *testing.T) {
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("downgraded")) }))
	t.Cleanup(plain.Close)
	f := attestationFixtureNew(t)
	linuxTarGz := placedFixtureTarGz(t, []placedFixtureMember{{"fixture-cli", 0755, 0, "#!/bin/sh\necho attested\n"}})
	windowsZip := placedFixtureZip(t, "fixture-cli.exe", "MZ attested")
	linuxBundle := f.bundle(t, linuxTarGz, attestationFixtureIdentity())
	srv, fetcher := placedFixtureServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/download/v1.0.0/fixture-cli-linux-amd64.tar.gz":
			w.Write(linuxTarGz)
		case "/downgrade/releases/download/v1.0.0/fixture-cli-linux-amd64.tar.gz", "/downgrade/bundle.sigstore.json":
			http.Redirect(w, r, plain.URL+r.URL.Path, http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	trust, err := ParseTrustMaterial(f.trustMaterial)
	if err != nil {
		t.Fatal(err)
	}
	verifier := &AttestationVerifier{Trust: trust, Now: func() time.Time { return f.now }}
	build := func(payloadURL, bundleURL string) (pinSetT pins.PinSet) {
		set := placedFixtureAttestedPins(linuxTarGz, windowsZip, linuxBundle, []byte("windows bundle placeholder"))
		set.Pins[0].URL = payloadURL
		set.Pins[1].URL = srv.URL + "/releases/download/v1.0.0/fixture-cli-windows-amd64.zip"
		set.Pins[0].Attestation.BundleURL = bundleURL
		set.Pins[1].Attestation.BundleURL = srv.URL + "/bundle-windows.sigstore.json"
		return set
	}
	// Payload redirected to HTTP: fetch stage, no bundle fetched, no files.
	set := build(srv.URL+"/downgrade/releases/download/v1.0.0/fixture-cli-linux-amd64.tar.gz", srv.URL+"/bundle.sigstore.json")
	pkg := placedFixturePackage(t, placedFixtureAttestedYAML, set)
	acq, err := (&Placed{Fetch: fetcher, Attest: verifier}).Obtain(context.Background(), placedFixtureRequest(pkg, "github", "linux", "amd64"))
	placedFixtureError(t, acq, err, StageFetch, "linux/amd64")
	if !strings.Contains(err.Error(), "https") {
		t.Fatalf("redirect refusal not explained: %v", err)
	}
	// Bundle redirected to HTTP: attestation stage, before decode.
	set = build(srv.URL+"/releases/download/v1.0.0/fixture-cli-linux-amd64.tar.gz", srv.URL+"/downgrade/bundle.sigstore.json")
	pkg = placedFixturePackage(t, placedFixtureAttestedYAML, set)
	acq, err = (&Placed{Fetch: fetcher, Attest: verifier}).Obtain(context.Background(), placedFixtureRequest(pkg, "github", "linux", "amd64"))
	placedFixtureError(t, acq, err, StageAttestation, "linux/amd64")
	if !strings.Contains(err.Error(), "https") {
		t.Fatalf("bundle redirect refusal not explained: %v", err)
	}
}

// TestPlacedRefusesPinSetThatContradictsDeclaration (F05, IM-18): a direct
// caller cannot bypass the manifest's attestation requirement by pairing a
// declaration that requires a workflow attestation with a previously marked
// digest-only pin set. The mismatch is a pins-stage failure before any fetch.
func TestPlacedRefusesPinSetThatContradictsDeclaration(t *testing.T) {
	linuxTarGz := placedFixtureTarGz(t, []placedFixtureMember{{"fixture-cli", 0755, 0, "#!/bin/sh\necho attested\n"}})
	windowsZip := placedFixtureZip(t, "fixture-cli.exe", "MZ attested")
	pkg, err := manifest.DecodePackage([]byte(placedFixtureAttestedYAML))
	if err != nil {
		t.Fatal(err)
	}
	digestOnly, err := pins.Mark(placedFixtureBinaryPins(linuxTarGz, windowsZip))
	if err != nil {
		t.Fatal(err)
	}
	pkg.From.Github.Pins = &digestOnly // marked, integrity-valid, but attestations undeclared
	fetch := &placedFixtureFetcher{bodies: map[string][]byte{digestOnly.Pins[0].URL: linuxTarGz}}
	acq, err := (&Placed{Fetch: fetch}).Obtain(context.Background(), placedFixtureRequest(*pkg, "github", "linux", "amd64"))
	placedFixtureError(t, acq, err, StagePins, "")
	if !strings.Contains(err.Error(), "attestations") {
		t.Fatalf("error %v does not explain the attestation mismatch", err)
	}
	if len(fetch.calls) != 0 {
		t.Fatalf("mismatched pin set still fetched %v", fetch.calls)
	}
}
