package provision

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/darkquasar/patronus/internal/pins"
)

// Attestation verification (IM-18, plan "Attestations and fetch", amended
// 2026-11-22): Patronus verifies nothing in-process and embeds no trust
// material. A declared publisher attestation is verified by the GitHub CLI
// (`gh attestation verify`), a host tool the declaration implies (IM-22) and
// that Patronus never installs, updates or authenticates. The adapter below
// runs gh at the process boundary with an argument list (no shell), bounded
// in time and output, and records its exit status and output as an
// observation. gh's outcome is evidence Patronus records, never a Patronus
// verification claim.

// Attestation failure stages, in the order the adapter reaches them. Every
// stage fails before any payload decode (I-6).
const (
	StageBundleDigest = "bundle-digest" // the fetched bundle is not the pinned bundle
	StageGhAbsent     = "gh-absent"     // gh cannot be found; a required attestation fails closed
	StageGhRun        = "gh-run"        // gh could not be started, timed out or was cancelled
	StageGhVerify     = "gh-verify"     // gh exited non-zero: verification not established
	StageGhOutput     = "gh-output"     // gh exited 0 but its output is not a verification result
)

// Attestation outcomes recorded on an acquisition (Observation.Attestation).
// They describe what happened, never a Patronus verification claim.
const (
	AttestationNotDeclared        = "not-declared"         // the package declares no attestation: digest-only by design
	AttestationVerifiedByGh       = "verified-by-gh"       // gh exited 0 and reported at least one verified attestation
	AttestationUnverifiedGhAbsent = "unverified-gh-absent" // optional attestation, gh absent: placed on digest verification alone
)

// Bounds on one gh invocation.
const (
	GhVerifyTimeout = 2 * time.Minute // wall-clock bound on one gh run, inside the caller's context
	GhOutputLimit   = 4 << 20         // bytes of stdout the adapter reads: gh's JSON carries the verified bundles
	GhStderrLimit   = 64 << 10        // bytes of stderr the adapter reads
	GhRecordLimit   = 8 << 10         // bytes of each stream kept on the observation
)

// GhRun is one gh invocation as Patronus observed it: the exact argument list
// (never a shell string), the exit status (-1 when gh did not run to an exit)
// and the bounded head of each stream.
type GhRun struct {
	Argv     []string
	ExitCode int
	Stdout   string
	Stderr   string
}

// AttestationInput is what a checker verifies: the path of a temporary file
// holding the digest-verified payload, the pinned digest those bytes were
// checked against, the path of the digest-checked bundle ("" when the
// locator records none) and the declared identity. PrepareAttestationInput builds it.
type AttestationInput struct {
	Payload string
	SHA256  string
	Bundle  string
	Locator pins.Attestation
}

// AttestationResult is a verification gh established: how many attestations
// it reported as verified and the run that reported them.
type AttestationResult struct {
	Verified int
	Run      GhRun
}

// AttestationError is a declared attestation whose verification was not
// established, with the stage it failed at and, when gh ran, the run whose
// output is the diagnostic. It unwraps the underlying failure.
type AttestationError struct {
	Stage string
	Run   *GhRun
	Err   error
}

func (e *AttestationError) Error() string {
	msg := fmt.Sprintf("attestation %s: %v", e.Stage, e.Err)
	if e.Run == nil {
		return msg
	}
	msg += fmt.Sprintf(" (gh exit %d", e.Run.ExitCode)
	switch {
	case strings.TrimSpace(e.Run.Stderr) != "":
		msg += "; stderr: " + strings.TrimSpace(e.Run.Stderr)
	case strings.TrimSpace(e.Run.Stdout) != "":
		msg += "; stdout: " + strings.TrimSpace(e.Run.Stdout)
	}
	return msg + ")"
}

// Unwrap exposes the underlying failure.
func (e *AttestationError) Unwrap() error { return e.Err }

// AttestationChecker is the seam the placed obtainer and the authoring
// resolver call. GhAttestationChecker is the production implementation;
// tests stand gh in with a recording process double on PATH, or inject an
// in-process double here.
type AttestationChecker interface {
	// Available reports whether the verifying tool can be invoked on this
	// host. False with a required attestation blocks; with an optional one it
	// means digest-only placement, recorded as such.
	Available() bool
	// Verify establishes the attestation over staged inputs. Any error means
	// verification was not established; nothing is decoded or placed then.
	Verify(ctx context.Context, in AttestationInput) (*AttestationResult, error)
}

const (
	stagedPayloadName = "payload"
	stagedBundleName  = "bundle.sigstore.json"
)

// PrepareAttestationInput writes the digest-verified payload and the pinned bundle
// into dir, a temporary directory the caller created for the run and removes
// afterwards (never an installation destination), and returns the checker's
// input. The bundle is checked against the locator's digest here, before
// anything can hand it to gh; a payload that does not hash to pinned is a
// programming error reported the same way.
func PrepareAttestationInput(dir string, payload []byte, pinned string, bundle []byte, locator pins.Attestation) (AttestationInput, error) {
	if got := pins.Sum(payload); got != pinned {
		return AttestationInput{}, &AttestationError{Stage: StageBundleDigest, Err: fmt.Errorf("payload hashes to %s, pinned %s; only digest-verified bytes are staged", got, pinned)}
	}
	in := AttestationInput{Payload: filepath.Join(dir, stagedPayloadName), SHA256: pinned, Locator: locator}
	if err := os.WriteFile(in.Payload, payload, 0o600); err != nil {
		return AttestationInput{}, &AttestationError{Stage: StageGhRun, Err: fmt.Errorf("stage payload: %w", err)}
	}
	if locator.BundleURL == "" {
		return in, nil
	}
	if !pins.ValidDigest(locator.BundleSHA256) {
		return AttestationInput{}, &AttestationError{Stage: StageBundleDigest, Err: fmt.Errorf("pinned bundle digest %q is not sha256:<64 hex>", locator.BundleSHA256)}
	}
	if got := pins.Sum(bundle); got != locator.BundleSHA256 {
		return AttestationInput{}, &AttestationError{Stage: StageBundleDigest, Err: fmt.Errorf("bundle at %s hashes to %s, pinned %s", locator.BundleURL, got, locator.BundleSHA256)}
	}
	in.Bundle = filepath.Join(dir, stagedBundleName)
	if err := os.WriteFile(in.Bundle, bundle, 0o600); err != nil {
		return AttestationInput{}, &AttestationError{Stage: StageGhRun, Err: fmt.Errorf("stage bundle: %w", err)}
	}
	return in, nil
}

// GhVerifyArgs is the exact argument list for one verification: the payload
// path positional, the declared repository for --repo verbatim, the declared
// workflow for --signer-workflow prefixed with that repository (gh's
// [host/]<owner>/<repo>/<path> form, which binds the signing workflow to the
// publisher repository), JSON output, and --bundle when a pinned bundle was
// staged (offline verification against the pinned bytes). One argument per
// value; nothing is quoted, joined or interpreted by a shell.
func GhVerifyArgs(in AttestationInput) []string {
	argv := []string{"gh", "attestation", "verify", in.Payload, "--repo", in.Locator.Repository, "--signer-workflow", in.Locator.Repository + "/" + in.Locator.Workflow, "--format", "json"}
	if in.Bundle != "" {
		argv = append(argv, "--bundle", in.Bundle)
	}
	return argv
}

// GhAttestationChecker verifies through the GitHub CLI on the host. LookPath
// resolves the gh executable (nil: exec.LookPath, the same probe the planner
// uses); Timeout bounds one run (zero: GhVerifyTimeout).
type GhAttestationChecker struct {
	LookPath func(string) (string, error)
	Timeout  time.Duration
}

var _ AttestationChecker = (*GhAttestationChecker)(nil)

func (c *GhAttestationChecker) path() (string, error) {
	look := c.LookPath
	if look == nil {
		look = exec.LookPath
	}
	return look("gh")
}

// Available reports whether gh resolves on this host.
func (c *GhAttestationChecker) Available() bool {
	_, err := c.path()
	return err == nil
}

// Verify runs gh attestation verify over the staged inputs: exec.CommandContext
// with GhVerifyArgs, no shell, the inherited environment plus gh's
// non-interactive switches, bounded time and output. A non-zero exit, or an
// exit 0 whose stdout is not the JSON array gh documents, is "verification
// not established"; the run is recorded on the error either way.
func (c *GhAttestationChecker) Verify(ctx context.Context, in AttestationInput) (*AttestationResult, error) {
	path, err := c.path()
	if err != nil {
		return nil, &AttestationError{Stage: StageGhAbsent, Err: fmt.Errorf("gh is not available on this host: %w", err)}
	}
	if in.Payload == "" || in.Locator.Repository == "" || in.Locator.Workflow == "" {
		return nil, &AttestationError{Stage: StageGhRun, Err: errors.New("attestation input lacks the staged payload or the declared repository and workflow")}
	}
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = GhVerifyTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	argv := GhVerifyArgs(in)
	cmd := exec.CommandContext(ctx, path, argv[1:]...)
	cmd.Env = ghEnvironment()
	cmd.WaitDelay = 5 * time.Second
	stdout := &boundedBuffer{limit: GhOutputLimit}
	stderr := &boundedBuffer{limit: GhStderrLimit}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	err = cmd.Run()
	run := GhRun{Argv: argv, ExitCode: -1, Stdout: stdout.record(), Stderr: stderr.record()}
	var exitErr *exec.ExitError
	switch {
	case errors.As(err, &exitErr) && ctx.Err() == nil:
		run.ExitCode = exitErr.ExitCode()
		return nil, &AttestationError{Stage: StageGhVerify, Run: &run, Err: fmt.Errorf("gh attestation verify exited %d: verification not established for %s %s", run.ExitCode, in.Locator.Repository, in.Locator.Workflow)}
	case err != nil:
		cause := err
		if ctxErr := ctx.Err(); ctxErr != nil {
			cause = fmt.Errorf("gh did not complete within %s: %w", timeout, ctxErr)
		}
		return nil, &AttestationError{Stage: StageGhRun, Run: &run, Err: fmt.Errorf("gh attestation verify: %w", cause)}
	}
	run.ExitCode = 0
	verified, err := parseGhVerification(stdout)
	if err != nil {
		return nil, &AttestationError{Stage: StageGhOutput, Run: &run, Err: err}
	}
	return &AttestationResult{Verified: verified, Run: run}, nil
}

// ghEnvironment is the inherited environment with gh's interactive features
// off: no update notifier, no prompts, no colour in the recorded output.
func ghEnvironment() []string {
	return append(os.Environ(), "GH_NO_UPDATE_NOTIFIER=1", "GH_PROMPT_DISABLED=1", "NO_COLOR=1")
}

// parseGhVerification reads gh's --format json success body: a JSON array
// with one object per verified attestation, each carrying a verificationResult
// object. Anything else, including an empty array or output beyond the read
// bound, is not a verification result.
func parseGhVerification(out *boundedBuffer) (int, error) {
	if out.truncated() {
		return 0, fmt.Errorf("gh stdout exceeded %d bytes; output not read", out.limit)
	}
	var entries []struct {
		VerificationResult json.RawMessage `json:"verificationResult"`
	}
	dec := json.NewDecoder(bytes.NewReader(out.Bytes()))
	if err := dec.Decode(&entries); err != nil {
		return 0, fmt.Errorf("gh stdout is not the JSON array gh --format json documents: %w", err)
	}
	if dec.More() {
		return 0, errors.New("gh stdout carries data after the JSON array")
	}
	if len(entries) == 0 {
		return 0, errors.New("gh reported no verified attestation")
	}
	for i, e := range entries {
		if len(e.VerificationResult) == 0 || e.VerificationResult[0] != '{' {
			return 0, fmt.Errorf("gh result entry %d carries no verificationResult object", i+1)
		}
	}
	return len(entries), nil
}

// boundedBuffer keeps at most limit bytes of a stream and remembers whether
// more arrived, so a flooding process can neither exhaust memory nor pass as
// readable.
type boundedBuffer struct {
	limit int
	buf   bytes.Buffer
	total int
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	b.total += len(p)
	if room := b.limit - b.buf.Len(); room > 0 {
		if len(p) > room {
			p = p[:room]
		}
		b.buf.Write(p)
	}
	return len(p), nil
}

func (b *boundedBuffer) Bytes() []byte   { return b.buf.Bytes() }
func (b *boundedBuffer) truncated() bool { return b.total > b.limit }

// record is the bounded head kept on the observation, marked when cut.
func (b *boundedBuffer) record() string {
	data := b.buf.Bytes()
	if len(data) > GhRecordLimit {
		return string(data[:GhRecordLimit]) + fmt.Sprintf("... [%d bytes total]", b.total)
	}
	if b.truncated() {
		return string(data) + fmt.Sprintf("... [%d bytes total]", b.total)
	}
	return string(data)
}
