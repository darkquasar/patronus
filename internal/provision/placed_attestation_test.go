package provision

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/darkquasar/patronus/internal/manifest"
	"github.com/darkquasar/patronus/internal/pinauthoring/fixture"
	"github.com/darkquasar/patronus/internal/pins"
)

// The attestation fixture package: an invented two-platform binary whose
// publisher ships attestations. The declared workflow carries a space, a
// semicolon and a command substitution so a shell-joined argv would be
// visible (IM-18: argument list only).
const (
	placedFixtureAttestedRepository = "fixture-org/fixture-cli"
	placedFixtureAttestedWorkflow   = ".github/workflows/release v1;$(touch pwned).yml"
)

// placedFixtureAttestedPins pins the two-platform binary with a declared
// attestation locator per pin at the given requirement ("" omits it).
func placedFixtureAttestedPins(linuxTarGz, windowsZip, linuxBundle, windowsBundle []byte, requirement string) pins.PinSet {
	set := placedFixtureBinaryPins(linuxTarGz, windowsZip)
	set.Attestations = &pins.AttestationDeclaration{Declared: true, Repository: placedFixtureAttestedRepository, Workflow: placedFixtureAttestedWorkflow, Requirement: requirement}
	for i, b := range [][]byte{linuxBundle, windowsBundle} {
		set.Pins[i].Attestation = &pins.Attestation{
			BundleURL:    "https://api.github.invalid/attestations/" + set.Pins[i].Platform + ".sigstore.json",
			BundleSHA256: pins.Sum(b),
			Format:       "application/vnd.dev.sigstore.bundle.v0.3+json",
			Repository:   placedFixtureAttestedRepository,
			Workflow:     placedFixtureAttestedWorkflow,
		}
	}
	return set
}

// placedFixtureAttestedYAML declares the attested package; requirement "" is
// the omitted field.
func placedFixtureAttestedYAML(requirement string) string {
	line := ""
	if requirement != "" {
		line = "      requirement: " + requirement + "\n"
	}
	return `apiVersion: patronus/v4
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
      workflow: ".github/workflows/release v1;$(touch pwned).yml"
` + line + `platforms: [linux/amd64, windows/amd64]
commands:
  - name: fixture-cli
`
}

// attestedFixture is one attested package with its payloads, bundles and a
// transport double serving them.
type attestedFixture struct {
	pkg           manifest.Package
	set           pins.PinSet
	linuxTarGz    []byte
	linuxBundle   []byte
	windowsZip    []byte
	bodies        map[string][]byte
	requirement   string
	windowsBundle []byte
}

func newAttestedFixture(t *testing.T, requirement string) *attestedFixture {
	t.Helper()
	f := &attestedFixture{requirement: requirement}
	f.linuxTarGz = placedFixtureTarGz(t, []placedFixtureMember{{"fixture-cli", 0755, 0, "#!/bin/sh\necho attested\n"}})
	f.windowsZip = placedFixtureZip(t, "fixture-cli.exe", "MZ attested")
	f.linuxBundle = []byte(`{"mediaType":"application/vnd.dev.sigstore.bundle.v0.3+json","invented":"linux bundle"}`)
	f.windowsBundle = []byte(`{"mediaType":"application/vnd.dev.sigstore.bundle.v0.3+json","invented":"windows bundle"}`)
	f.set = placedFixtureAttestedPins(f.linuxTarGz, f.windowsZip, f.linuxBundle, f.windowsBundle, requirement)
	f.pkg = placedFixturePackage(t, placedFixtureAttestedYAML(requirement), f.set)
	f.bodies = map[string][]byte{f.set.Pins[0].URL: f.linuxTarGz, f.set.Pins[1].URL: f.windowsZip, f.set.Pins[0].Attestation.BundleURL: f.linuxBundle, f.set.Pins[1].Attestation.BundleURL: f.windowsBundle}
	return f
}

func (f *attestedFixture) fetcher() *placedFixtureFetcher {
	b := make(map[string][]byte, len(f.bodies))
	for k, v := range f.bodies {
		b[k] = v
	}
	return &placedFixtureFetcher{bodies: b}
}

func (f *attestedFixture) obtain(t *testing.T, fetch *placedFixtureFetcher, checker AttestationChecker) (Acquired, error) {
	t.Helper()
	return (&Placed{Fetch: fetch, Attest: checker}).Obtain(context.Background(), placedFixtureRequest(f.pkg, "github", "linux", "amd64"))
}

func (f *attestedFixture) linuxDigestHex() string {
	return strings.TrimPrefix(f.set.Pins[0].SHA256, "sha256:")
}

func attestationStage(t *testing.T, err error, stage string) *AttestationError {
	t.Helper()
	var ae *AttestationError
	if !errors.As(err, &ae) || ae.Stage != stage {
		t.Fatalf("error %v is not an attestation %s failure", err, stage)
	}
	return ae
}

// TestPlacedRequiredAttestationWithoutGhFailsClosedBeforeAnyFetch (T2b slice
// 1, IM-18, AC-06): the plan blocks a required attestation without gh at
// preflight (TestPrepareRequiredAttestationNeedsGh), so the obtainer is never
// reached for it; reached anyway, it fails closed at the attestation stage
// with zero fetches, zero files and zero gh invocations.
func TestPlacedRequiredAttestationWithoutGhFailsClosedBeforeAnyFetch(t *testing.T) {
	fixture.RemoveGh(t)
	f := newAttestedFixture(t, pins.RequirementRequired)
	fetch := f.fetcher()
	acq, err := f.obtain(t, fetch, &GhAttestationChecker{})
	placedFixtureError(t, acq, err, StageAttestation, "linux/amd64")
	attestationStage(t, err, StageGhAbsent)
	if !strings.Contains(err.Error(), "gh") {
		t.Fatalf("diagnostic does not name gh: %v", err)
	}
	if len(fetch.calls) != 0 {
		t.Fatalf("required attestation without gh fetched %v", fetch.calls)
	}
}

// TestPlacedOptionalAttestationWithoutGhPlacesOnDigestAlone (T2b slices 2
// and 5, IM-18, AC-06): an optional attestation, explicit or omitted, with
// gh absent fetches and digest-verifies the payload only (no bundle), places
// it, and the acquisition states digest-only placement; the digest check is
// not weakened (I-6).
func TestPlacedOptionalAttestationWithoutGhPlacesOnDigestAlone(t *testing.T) {
	fixture.RemoveGh(t)
	for name, requirement := range map[string]string{"explicit optional": pins.RequirementOptional, "omitted requirement": ""} {
		t.Run(name, func(t *testing.T) {
			f := newAttestedFixture(t, requirement)
			fetch := f.fetcher()
			acq, err := f.obtain(t, fetch, &GhAttestationChecker{})
			if err != nil {
				t.Fatalf("optional attestation without gh refused: %v", err)
			}
			if len(acq.Files) != 1 || acq.Files[0].Path != "fixture-cli" {
				t.Fatalf("files = %+v", acq.Files)
			}
			if acq.Observation.Attestation != AttestationUnverifiedGhAbsent || acq.Observation.GhRun != nil {
				t.Fatalf("observation = %+v, want %s and no gh run", acq.Observation, AttestationUnverifiedGhAbsent)
			}
			if !reflect.DeepEqual(fetch.calls, []string{f.set.Pins[0].URL}) {
				t.Fatalf("digest-only placement fetched %v, want the payload only", fetch.calls)
			}
			tampered := f.fetcher()
			tampered.bodies[f.set.Pins[0].URL] = append([]byte("tampered"), f.linuxTarGz...)
			acq, err = f.obtain(t, tampered, &GhAttestationChecker{})
			placedFixtureError(t, acq, err, StageDigest, "linux/amd64")
		})
	}
}

// TestPlacedVerifiesDeclaredAttestationThroughGh (T2b slice 3, IM-18, AC-06):
// with gh present, the obtainer fetches the pinned bundle through the same
// transport, checks it against the pin, stages payload and bundle in a
// temporary directory, runs gh with an argument list carrying the declared
// repository and workflow verbatim (one argument per value, no shell), places
// the files on exit 0 with a readable JSON result, records the run, and
// removes the staged files afterwards. A bundle that is missing or not the
// pinned one fails before gh sees anything.
func TestPlacedVerifiesDeclaredAttestationThroughGh(t *testing.T) {
	for _, requirement := range []string{pins.RequirementRequired, pins.RequirementOptional} {
		t.Run(requirement, func(t *testing.T) {
			f := newAttestedFixture(t, requirement)
			gh := fixture.InstallGhDouble(t, 0, fixture.GhSuccessJSON(placedFixtureAttestedRepository, placedFixtureAttestedWorkflow, f.linuxDigestHex()), "")
			fetch := f.fetcher()
			acq, err := f.obtain(t, fetch, &GhAttestationChecker{})
			if err != nil {
				t.Fatalf("gh success rejected: %v", err)
			}
			if len(acq.Files) != 1 || acq.Files[0].Path != "fixture-cli" {
				t.Fatalf("files = %+v", acq.Files)
			}
			if !reflect.DeepEqual(fetch.calls, []string{f.set.Pins[0].URL, f.set.Pins[0].Attestation.BundleURL}) {
				t.Fatalf("fetch order = %v, want payload then bundle through the same transport", fetch.calls)
			}
			obs := acq.Observation
			if obs.Attestation != AttestationVerifiedByGh || obs.GhRun == nil || obs.GhRun.ExitCode != 0 {
				t.Fatalf("observation = %+v, want %s with a recorded exit 0 run", obs, AttestationVerifiedByGh)
			}
			calls := gh.Invocations(t)
			if len(calls) != 1 {
				t.Fatalf("gh invoked %d times, want 1: %+v", len(calls), calls)
			}
			argv := obs.GhRun.Argv
			if len(argv) != 12 || argv[0] != "gh" || !reflect.DeepEqual(argv[1:], calls[0].Args) {
				t.Fatalf("recorded argv %q disagrees with the double's %q", argv, calls[0].Args)
			}
			payload, bundle := argv[3], argv[11]
			want := []string{"gh", "attestation", "verify", payload, "--repo", placedFixtureAttestedRepository, "--signer-workflow", placedFixtureAttestedRepository + "/" + placedFixtureAttestedWorkflow, "--format", "json", "--bundle", bundle}
			if !reflect.DeepEqual(argv, want) {
				t.Fatalf("argv = %q\nwant %q", argv, want)
			}
			if calls[0].PayloadSHA256 != f.set.Pins[0].SHA256 || calls[0].BundleSHA256 != f.set.Pins[0].Attestation.BundleSHA256 {
				t.Fatalf("gh saw payload %s bundle %s, want the pinned %s and %s", calls[0].PayloadSHA256, calls[0].BundleSHA256, f.set.Pins[0].SHA256, f.set.Pins[0].Attestation.BundleSHA256)
			}
			for _, staged := range []string{payload, bundle} {
				if _, err := os.Stat(staged); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("staged file %s still exists after the run (%v)", staged, err)
				}
			}
			if !strings.Contains(obs.GhRun.Stdout, "verificationResult") {
				t.Fatalf("recorded stdout lacks gh's result: %q", obs.GhRun.Stdout)
			}
		})
	}

	// Bundle problems fail before gh runs: missing (404) and not the pinned
	// bytes. Both leave zero gh invocations and nothing placed.
	f := newAttestedFixture(t, pins.RequirementOptional)
	gh := fixture.InstallGhDouble(t, 0, fixture.GhSuccessJSON(placedFixtureAttestedRepository, placedFixtureAttestedWorkflow, f.linuxDigestHex()), "")
	cases := map[string]struct {
		mutate  func(map[string][]byte)
		mention string
	}{
		"missing bundle":      {func(b map[string][]byte) { delete(b, f.set.Pins[0].Attestation.BundleURL) }, "404"},
		"wrong bundle digest": {func(b map[string][]byte) { b[f.set.Pins[0].Attestation.BundleURL] = f.windowsBundle }, StageBundleDigest},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			fetch := f.fetcher()
			tc.mutate(fetch.bodies)
			acq, err := f.obtain(t, fetch, &GhAttestationChecker{})
			placedFixtureError(t, acq, err, StageAttestation, "linux/amd64")
			if !strings.Contains(err.Error(), tc.mention) {
				t.Fatalf("error %v does not mention %q", err, tc.mention)
			}
			if calls := gh.Invocations(t); len(calls) != 0 {
				t.Fatalf("gh ran although the bundle was not established: %+v", calls)
			}
		})
	}
	// Undeclared attestations: no bundle fetch, no gh, outcome not-declared.
	plain := placedFixturePackage(t, placedFixtureBinaryYAML, placedFixtureBinaryPins(f.linuxTarGz, f.windowsZip))
	fetch := f.fetcher()
	acq, err := (&Placed{Fetch: fetch, Attest: &GhAttestationChecker{}}).Obtain(context.Background(), placedFixtureRequest(plain, "github", "linux", "amd64"))
	if err != nil || len(fetch.calls) != 1 || acq.Observation.Attestation != AttestationNotDeclared || len(gh.Invocations(t)) != 0 {
		t.Fatalf("undeclared package: %v calls %v observation %+v gh %d", err, fetch.calls, acq.Observation, len(gh.Invocations(t)))
	}
}

// TestPlacedGhFailureBlocksInBothModes (T2b slice 4, IM-18, AC-06): with gh
// present, a non-zero exit, and separately an exit 0 whose output is not a
// verification result, fail the item in both modes before decode (the payload
// here is not an archive, so a decode attempt would surface as a decode
// failure); the diagnostic carries gh's stderr; nothing is placed.
func TestPlacedGhFailureBlocksInBothModes(t *testing.T) {
	const stderrText = "✗ Verification failed: no attestations found for subject sha256:fixture"
	cases := []struct {
		name   string
		exit   int
		stdout string
		stage  string
	}{
		{"non-zero exit", 1, "", StageGhVerify},
		{"exit 0 unreadable output", 0, "Loaded 1 attestation\n✓ Verification succeeded!\n", StageGhOutput},
		{"exit 0 empty array", 0, "[]\n", StageGhOutput},
	}
	for _, requirement := range []string{pins.RequirementRequired, pins.RequirementOptional} {
		for _, tc := range cases {
			t.Run(requirement+"/"+tc.name, func(t *testing.T) {
				f := newAttestedFixture(t, requirement)
				notArchive := []byte("not an archive at all")
				f.set = placedFixtureAttestedPins(notArchive, f.windowsZip, f.linuxBundle, f.windowsBundle, requirement)
				f.pkg = placedFixturePackage(t, placedFixtureAttestedYAML(requirement), f.set)
				f.bodies = map[string][]byte{f.set.Pins[0].URL: notArchive, f.set.Pins[0].Attestation.BundleURL: f.linuxBundle}
				gh := fixture.InstallGhDouble(t, tc.exit, tc.stdout, stderrText)
				acq, err := f.obtain(t, f.fetcher(), &GhAttestationChecker{})
				placedFixtureError(t, acq, err, StageAttestation, "linux/amd64")
				ae := attestationStage(t, err, tc.stage)
				if ae.Run == nil || ae.Run.ExitCode != tc.exit || !strings.Contains(err.Error(), stderrText) {
					t.Fatalf("diagnostic lacks gh's run or stderr: %v (run %+v)", err, ae.Run)
				}
				if calls := gh.Invocations(t); len(calls) != 1 {
					t.Fatalf("gh invoked %d times, want 1", len(calls))
				}
			})
		}
	}
}

// TestGhAttestationCheckerBoundsTimeAndOutput (T2b, plan "bounded timeout
// and output"): a gh that outlives the timeout is killed and reported as a
// run failure; a gh that floods stdout beyond the read bound is unreadable;
// the recorded streams are bounded.
func TestGhAttestationCheckerBoundsTimeAndOutput(t *testing.T) {
	f := newAttestedFixture(t, pins.RequirementOptional)
	dir := t.TempDir()
	in, err := PrepareAttestationInput(dir, f.linuxTarGz, f.set.Pins[0].SHA256, f.linuxBundle, *f.set.Pins[0].Attestation)
	if err != nil {
		t.Fatal(err)
	}
	gh := fixture.InstallGhDouble(t, 0, fixture.GhSuccessJSON(placedFixtureAttestedRepository, placedFixtureAttestedWorkflow, f.linuxDigestHex()), "")
	gh.Sleep(t, 3*time.Second)
	_, err = (&GhAttestationChecker{Timeout: 150 * time.Millisecond}).Verify(context.Background(), in)
	if ae := attestationStage(t, err, StageGhRun); !errors.Is(err, context.DeadlineExceeded) || ae.Run == nil {
		t.Fatalf("timeout not reported as a deadline: %v", err)
	}
	gh = fixture.InstallGhDouble(t, 0, strings.Repeat("x", 64<<10), "")
	gh.RepeatStdout(t, GhOutputLimit/(64<<10)+2)
	_, err = (&GhAttestationChecker{}).Verify(context.Background(), in)
	ae := attestationStage(t, err, StageGhOutput)
	if ae.Run == nil || len(ae.Run.Stdout) > GhRecordLimit+64 {
		t.Fatalf("flooded stdout not bounded in the record: run %+v", ae.Run)
	}
	// Without a bundle locator the argument list carries no --bundle.
	noBundle := in
	noBundle.Bundle = ""
	if argv := GhVerifyArgs(noBundle); len(argv) != 10 || argv[len(argv)-2] != "--format" {
		t.Fatalf("argv without a bundle = %q", argv)
	}
}

func TestPlacedRefusesNonHTTPSRedirectsForPayloadAndBundle(t *testing.T) {
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("downgraded")) }))
	t.Cleanup(plain.Close)
	f := newAttestedFixture(t, pins.RequirementRequired)
	gh := fixture.InstallGhDouble(t, 0, fixture.GhSuccessJSON(placedFixtureAttestedRepository, placedFixtureAttestedWorkflow, f.linuxDigestHex()), "")
	srv, fetcher := placedFixtureServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/download/v1.0.0/fixture-cli-linux-amd64.tar.gz":
			w.Write(f.linuxTarGz)
		case "/downgrade/releases/download/v1.0.0/fixture-cli-linux-amd64.tar.gz", "/downgrade/bundle.sigstore.json":
			http.Redirect(w, r, plain.URL+r.URL.Path, http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	build := func(payloadURL, bundleURL string) pins.PinSet {
		set := placedFixtureAttestedPins(f.linuxTarGz, f.windowsZip, f.linuxBundle, f.windowsBundle, pins.RequirementRequired)
		set.Pins[0].URL = payloadURL
		set.Pins[1].URL = srv.URL + "/releases/download/v1.0.0/fixture-cli-windows-amd64.zip"
		set.Pins[0].Attestation.BundleURL = bundleURL
		set.Pins[1].Attestation.BundleURL = srv.URL + "/bundle-windows.sigstore.json"
		return set
	}
	// Payload redirected to HTTP: fetch stage, no bundle fetched, no files.
	set := build(srv.URL+"/downgrade/releases/download/v1.0.0/fixture-cli-linux-amd64.tar.gz", srv.URL+"/bundle.sigstore.json")
	pkg := placedFixturePackage(t, placedFixtureAttestedYAML(pins.RequirementRequired), set)
	acq, err := (&Placed{Fetch: fetcher, Attest: &GhAttestationChecker{}}).Obtain(context.Background(), placedFixtureRequest(pkg, "github", "linux", "amd64"))
	placedFixtureError(t, acq, err, StageFetch, "linux/amd64")
	if !strings.Contains(err.Error(), "https") {
		t.Fatalf("redirect refusal not explained: %v", err)
	}
	// Bundle redirected to HTTP: attestation stage, before decode and before gh.
	set = build(srv.URL+"/releases/download/v1.0.0/fixture-cli-linux-amd64.tar.gz", srv.URL+"/downgrade/bundle.sigstore.json")
	pkg = placedFixturePackage(t, placedFixtureAttestedYAML(pins.RequirementRequired), set)
	acq, err = (&Placed{Fetch: fetcher, Attest: &GhAttestationChecker{}}).Obtain(context.Background(), placedFixtureRequest(pkg, "github", "linux", "amd64"))
	placedFixtureError(t, acq, err, StageAttestation, "linux/amd64")
	if !strings.Contains(err.Error(), "https") {
		t.Fatalf("bundle redirect refusal not explained: %v", err)
	}
	if calls := gh.Invocations(t); len(calls) != 0 {
		t.Fatalf("gh ran after a refused bundle redirect: %+v", calls)
	}
}

// TestPlacedRefusesPinSetThatContradictsDeclaration (F05, IM-18): a direct
// caller cannot bypass the manifest's attestation declaration by pairing it
// with a previously marked digest-only pin set. The mismatch is a pins-stage
// failure before any fetch.
func TestPlacedRefusesPinSetThatContradictsDeclaration(t *testing.T) {
	linuxTarGz := placedFixtureTarGz(t, []placedFixtureMember{{"fixture-cli", 0755, 0, "#!/bin/sh\necho attested\n"}})
	windowsZip := placedFixtureZip(t, "fixture-cli.exe", "MZ attested")
	pkg, err := manifest.DecodePackage([]byte(placedFixtureAttestedYAML(pins.RequirementRequired)))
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
