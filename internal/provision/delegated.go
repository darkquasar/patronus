package provision

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/darkquasar/patronus/internal/manifest"
)

// This file is the common delegated obtainer (plan T3): one Obtainer for the
// four manager origins (npm, uv, brew, mise). It runs a manager only with the
// coordinator's consent, records the exact argv it executed, observes the
// installed reference, version and manager-reported command paths, and builds
// a display-only uninstall advisory. It never asks for consent, never runs
// sudo, a bootstrap, an update or an uninstall, and never writes manager-owned
// content. Native Pi is not an adapter here: the lifecycle coordinator calls
// nativepi directly (see the T3 report).

// DelegatedInvocation is one subprocess the obtainer asks the boundary to run:
// exact argv, never a shell-joined string. Dir and Env are empty for every
// manager call (inherit the process environment); they exist so a future
// adapter can scope a call without changing the boundary.
type DelegatedInvocation struct {
	Argv []string
	Dir  string
	Env  []string
}

// DelegatedResult is the captured outcome of one invocation. ExitCode is the
// manager's exit status when the process ran; a Runner error means the process
// could not be started or was interrupted.
type DelegatedResult struct {
	Stdout   string
	Stderr   string
	ExitCode int
}

// DelegatedRunner is the external subprocess boundary. Tests inject a recording
// double; production uses OSDelegatedRunner.
type DelegatedRunner interface {
	Run(context.Context, DelegatedInvocation) (DelegatedResult, error)
}

// DelegatedFS is the injected filesystem boundary for the existence check on
// manager-reported command paths, so observation tests stay hermetic.
type DelegatedFS interface {
	// Exists reports whether an absolute path names an existing non-directory
	// (symlinks are followed: managers link their bin entries).
	Exists(path string) (bool, error)
}

// OSDelegatedRunner runs argv through os/exec with no shell.
type OSDelegatedRunner struct{}

// Run executes argv[0] with argv[1:] and captures stdout, stderr and the exit
// status. A non-zero exit is a result, not an error.
func (OSDelegatedRunner) Run(ctx context.Context, in DelegatedInvocation) (DelegatedResult, error) {
	if len(in.Argv) == 0 {
		return DelegatedResult{}, errors.New("delegated: empty argv")
	}
	c := exec.CommandContext(ctx, in.Argv[0], in.Argv[1:]...)
	c.Dir = in.Dir
	if in.Env != nil {
		c.Env = in.Env
	}
	var stdout, stderr strings.Builder
	c.Stdout, c.Stderr = &stdout, &stderr
	err := c.Run()
	res := DelegatedResult{Stdout: stdout.String(), Stderr: stderr.String()}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		res.ExitCode = exitErr.ExitCode()
		return res, nil
	}
	return res, err
}

// OSDelegatedFS is the production filesystem boundary.
type OSDelegatedFS struct{}

// Exists follows symlinks and reports an existing non-directory.
func (OSDelegatedFS) Exists(path string) (bool, error) {
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	return !info.IsDir(), nil
}

// Delegated failure reasons.
const (
	DelegatedReasonConsent     = "consent"     // ManagerConsent was false: nothing ran
	DelegatedReasonOrigin      = "origin"      // not a delegated manager origin, or not declared by the package
	DelegatedReasonReference   = "reference"   // the declared manager reference is unusable as one argv element
	DelegatedReasonInstall     = "install"     // the manager exited non-zero or could not run
	DelegatedReasonObservation = "observation" // the manager's output did not describe the selected installation
	DelegatedReasonUnavailable = "unavailable" // the manager executable could not be started
)

// DelegatedError is the typed failure of a delegated obtain. Argv is the
// invocation that failed (empty for consent and reference failures). Callers
// branch on Reason, never on message text.
type DelegatedError struct {
	Origin  string
	Package string
	Reason  string
	Argv    []string
	Err     error
}

func (e *DelegatedError) Error() string {
	msg := fmt.Sprintf("package %s via %s: %s", e.Package, e.Origin, e.Reason)
	if len(e.Argv) > 0 {
		msg += " (" + strings.Join(e.Argv, " ") + ")"
	}
	if e.Err != nil {
		msg += ": " + e.Err.Error()
	}
	return msg
}

// Unwrap exposes the underlying failure.
func (e *DelegatedError) Unwrap() error { return e.Err }

// delegatedRef is one manager reference ready for argv and display: the
// manager's install token (npm name@version, uv name==version, brew
// [tap/]formula, mise tool@version), the exact version the reference pins ("" for
// brew, whose version is observed) and the bare name the manager reports it
// under.
type delegatedRef struct {
	Name    string
	Version string
	Token   string
}

// delegatedManager is the per-manager adapter behind the common obtainer.
type delegatedManager interface {
	// reference extracts and validates the package's declared reference.
	reference(pkg manifest.Package) (delegatedRef, error)
	// installArgv is the consented install command: argv[0] is the manager.
	installArgv(ref delegatedRef) []string
	// observe queries the manager after a successful install and returns the
	// observed version and the absolute command paths for the declared exports.
	observe(ctx context.Context, b delegatedBoundary, req ObtainRequest, ref delegatedRef) (string, []Command, error)
	// uninstallAdvisory is display-only text built from the reference.
	uninstallAdvisory(ref delegatedRef) []string
}

type delegatedBoundary struct {
	runner DelegatedRunner
	fs     DelegatedFS
}

// run executes one observation command and returns its stdout; a non-zero exit
// or a start failure is an observation error carrying the argv.
func (b delegatedBoundary) run(ctx context.Context, argv []string) (string, error) {
	res, err := b.runner.Run(ctx, DelegatedInvocation{Argv: argv})
	if err != nil {
		return "", fmt.Errorf("%s: %w", strings.Join(argv, " "), err)
	}
	if res.ExitCode != 0 {
		return "", fmt.Errorf("%s: exit %d: %s", strings.Join(argv, " "), res.ExitCode, strings.TrimSpace(res.Stderr))
	}
	return res.Stdout, nil
}

var delegatedManagers = map[string]delegatedManager{
	manifest.OriginNpm:  npmManager{},
	manifest.OriginUv:   uvManager{},
	manifest.OriginBrew: brewManager{},
	manifest.OriginMise: miseManager{},
}

// DelegatedObtainer implements Obtainer for the npm, uv, brew and mise origins.
// Runner and FS are the two external boundaries; nil values use the OS.
type DelegatedObtainer struct {
	Runner DelegatedRunner
	FS     DelegatedFS
}

func (o *DelegatedObtainer) boundary() delegatedBoundary {
	b := delegatedBoundary{runner: o.Runner, fs: o.FS}
	if b.runner == nil {
		b.runner = OSDelegatedRunner{}
	}
	if b.fs == nil {
		b.fs = OSDelegatedFS{}
	}
	return b
}

// Obtain runs the selected manager's install for the package's declared
// reference, then observes the installation. Without ManagerConsent it returns
// a DelegatedError with DelegatedReasonConsent and makes no invocation.
func (o *DelegatedObtainer) Obtain(ctx context.Context, req ObtainRequest) (Acquired, error) {
	origin, name := req.Selection.Origin, req.Package.Name
	fail := func(reason string, argv []string, err error) (Acquired, error) {
		return Acquired{}, &DelegatedError{Origin: origin, Package: name, Reason: reason, Argv: argv, Err: err}
	}
	m, ok := delegatedManagers[origin]
	if !ok {
		return fail(DelegatedReasonOrigin, nil, fmt.Errorf("%q is not a delegated manager origin", origin))
	}
	if !req.Package.From.Has(origin) {
		return fail(DelegatedReasonOrigin, nil, fmt.Errorf("package does not declare origin %s (declared: %s)", origin, strings.Join(req.Package.From.Declared(), ", ")))
	}
	ref, err := m.reference(req.Package)
	if err != nil {
		return fail(DelegatedReasonReference, nil, err)
	}
	if !req.ManagerConsent {
		return fail(DelegatedReasonConsent, nil, fmt.Errorf("running %s requires consent; the deploy flag alone does not run a manager", origin))
	}
	argv := m.installArgv(ref)
	b := o.boundary()
	res, err := b.runner.Run(ctx, DelegatedInvocation{Argv: argv})
	if err != nil {
		return fail(DelegatedReasonUnavailable, argv, err)
	}
	if res.ExitCode != 0 {
		return fail(DelegatedReasonInstall, argv, fmt.Errorf("exit %d: %s", res.ExitCode, strings.TrimSpace(res.Stderr)))
	}
	version, commands, err := m.observe(ctx, b, req, ref)
	if err != nil {
		return fail(DelegatedReasonObservation, argv, err)
	}
	acq := Acquired{Observation: Observation{
		Origin:            origin,
		Reference:         ref.Token,
		Version:           version,
		Commands:          commands,
		Executed:          argv,
		UninstallAdvisory: delegatedAdvisory(req.Package, origin, m.uninstallAdvisory(ref)),
	}}
	if err := acq.Validate(); err != nil {
		return fail(DelegatedReasonObservation, argv, err)
	}
	return acq, nil
}

// delegatedAdvisory prefers the author's declared uninstall advisory for the
// origin and falls back to the manager default built from the reference.
func delegatedAdvisory(pkg manifest.Package, origin string, fallback []string) []string {
	if text, ok := pkg.Uninstall[origin]; ok && strings.TrimSpace(string(text)) != "" {
		return []string{string(text)}
	}
	return fallback
}

// validateDelegatedToken checks that a manager reference component can travel
// as one argv element and be displayed unambiguously: non-empty, no whitespace
// or control characters, and not flag-shaped (a leading dash would be parsed by
// the manager as an option).
func validateDelegatedToken(what, s string) error {
	if s == "" {
		return fmt.Errorf("%s is empty", what)
	}
	if strings.HasPrefix(s, "-") {
		return fmt.Errorf("%s %q starts with a dash and would be read as a manager option", what, s)
	}
	for _, r := range s {
		if r <= ' ' || r == 0x7f {
			return fmt.Errorf("%s %q contains whitespace or a control character", what, s)
		}
	}
	return nil
}

// delegatedShellQuote renders one argv element for display in an advisory
// line. Elements made only of safe characters are shown bare; anything else is
// single-quoted so the displayed command is unambiguous when a user pastes it.
func delegatedShellQuote(s string) string {
	if s == "" {
		return "''"
	}
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case strings.ContainsRune("@%+=:,./-_", r):
		default:
			return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
		}
	}
	return s
}

func delegatedDisplay(argv ...string) string {
	parts := make([]string, len(argv))
	for i, a := range argv {
		parts[i] = delegatedShellQuote(a)
	}
	return strings.Join(parts, " ")
}

// delegatedWithin reports whether path is root itself or lies beneath root
// after cleaning; both must be absolute.
func delegatedWithin(root, path string) bool {
	if !filepath.IsAbs(root) || !filepath.IsAbs(path) {
		return false
	}
	root, path = filepath.Clean(root), filepath.Clean(path)
	if root == path {
		return true
	}
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// delegatedCommandPath checks one manager-reported command location: absolute,
// inside the manager's reported installation root and present on disk.
func delegatedCommandPath(b delegatedBoundary, origin, name, root, path string) (Command, error) {
	if !filepath.IsAbs(path) {
		return Command{}, fmt.Errorf("%s reported a non-absolute path %q for command %s", origin, path, name)
	}
	if !delegatedWithin(root, path) {
		return Command{}, fmt.Errorf("%s reported command %s at %s, outside its installation %s", origin, name, path, root)
	}
	ok, err := b.fs.Exists(path)
	if err != nil {
		return Command{}, fmt.Errorf("command %s at %s: %w", name, path, err)
	}
	if !ok {
		return Command{}, fmt.Errorf("%s reported command %s at %s, which does not exist", origin, name, path)
	}
	return Command{Name: name, Path: path}, nil
}

// delegatedLine returns the single trimmed line of a manager's output, or an
// error when the output is empty or spans several lines.
func delegatedLine(argv []string, out string) (string, error) {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 1 || strings.TrimSpace(lines[0]) == "" {
		return "", fmt.Errorf("%s: expected one line, got %q", strings.Join(argv, " "), out)
	}
	return strings.TrimSpace(lines[0]), nil
}

// delegatedAbsLine is delegatedLine for an absolute directory report.
func delegatedAbsLine(argv []string, out string) (string, error) {
	line, err := delegatedLine(argv, out)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(line) {
		return "", fmt.Errorf("%s: expected an absolute path, got %q", strings.Join(argv, " "), line)
	}
	return filepath.Clean(line), nil
}
