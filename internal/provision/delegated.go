package provision

import (
	"context"
	"errors"
	"fmt"
	"io"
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
// exact argv, never a shell-joined string. Dir is empty for every manager
// call. Env is nil to inherit the process environment unchanged, or the
// inherited environment plus the manager's invocation policy (brew: no
// auto-update, no install-time upgrades, no dependents check, no analytics).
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

// DelegatedFS is the injected filesystem boundary for checking manager-reported
// command paths against the selected installation, so observation tests stay
// hermetic. Managers link their bin entries, so the boundary resolves symlinks.
type DelegatedFS interface {
	// Stat follows symlinks and describes what an absolute path finally
	// names. A missing path is a zero DelegatedFile with Exists false and no
	// error; any other failure is returned.
	Stat(path string) (DelegatedFile, error)
	// ReadFile returns the first limit bytes of a small regular file (the
	// text of a Windows command shim).
	ReadFile(path string, limit int64) ([]byte, error)
}

// DelegatedFile describes a resolved path: whether it exists, the absolute
// path it resolves to after following symlinks, and whether that target is a
// directory, a regular file, and executable (any execute bit; always false on
// Windows, where the bit carries no meaning).
type DelegatedFile struct {
	Exists     bool
	Target     string
	Dir        bool
	Regular    bool
	Executable bool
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

var _ DelegatedFS = OSDelegatedFS{}

// Stat resolves symlinks with filepath.EvalSymlinks and describes the target.
func (OSDelegatedFS) Stat(path string) (DelegatedFile, error) {
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return DelegatedFile{}, nil
		}
		return DelegatedFile{}, err
	}
	info, err := os.Stat(target)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return DelegatedFile{}, nil
		}
		return DelegatedFile{}, err
	}
	if !filepath.IsAbs(target) {
		if target, err = filepath.Abs(target); err != nil {
			return DelegatedFile{}, err
		}
	}
	return DelegatedFile{Exists: true, Target: target, Dir: info.IsDir(), Regular: info.Mode().IsRegular(), Executable: info.Mode()&0o111 != 0}, nil
}

// ReadFile reads at most limit bytes of path.
func (OSDelegatedFS) ReadFile(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, limit))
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
	// env lists the environment entries every invocation of this manager
	// carries on top of the inherited process environment, or nil when the
	// manager needs no policy through the environment (I-3: no implicit
	// update, upgrade or download of host tooling).
	env() []string
	// observe queries the manager after a successful install and returns the
	// observed version and the absolute command paths for the declared exports.
	observe(ctx context.Context, b delegatedBoundary, req ObtainRequest, ref delegatedRef) (string, []Command, error)
	// uninstallAdvisory is display-only text built from the reference.
	uninstallAdvisory(ref delegatedRef) []string
}

type delegatedBoundary struct {
	runner DelegatedRunner
	fs     DelegatedFS
	env    []string // nil: inherit; otherwise the inherited environment plus the manager policy
}

// run executes one observation command and returns its stdout; a non-zero exit
// or a start failure is an observation error carrying the argv.
func (b delegatedBoundary) run(ctx context.Context, argv []string) (string, error) {
	res, err := b.runner.Run(ctx, DelegatedInvocation{Argv: argv, Env: b.env})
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
	if policy := m.env(); len(policy) > 0 {
		b.env = append(os.Environ(), policy...)
	}
	res, err := b.runner.Run(ctx, DelegatedInvocation{Argv: argv, Env: b.env})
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

// delegatedCommandPath checks one manager-reported command location against
// the selected installation: the path is absolute and lies lexically inside
// listedRoot (where the manager says it exposes commands); once symlinks are
// resolved it is a regular executable file (on Windows a regular file) whose
// resolved location lies inside the resolved root (the installation it must
// belong to). A link into another package, a directory, a plain data file or
// an absent target is an observation failure, never a recorded command.
func delegatedCommandPath(b delegatedBoundary, goos, origin, name, listedRoot, root, path string) (Command, error) {
	if !filepath.IsAbs(path) {
		return Command{}, fmt.Errorf("%s reported a non-absolute path %q for command %s", origin, path, name)
	}
	if !delegatedWithin(listedRoot, path) {
		return Command{}, fmt.Errorf("%s reported command %s at %s, outside its installation %s", origin, name, path, listedRoot)
	}
	rootInfo, err := b.fs.Stat(root)
	if err != nil {
		return Command{}, fmt.Errorf("installation %s: %w", root, err)
	}
	if !rootInfo.Exists || !rootInfo.Dir {
		return Command{}, fmt.Errorf("%s installation %s does not exist as a directory", origin, root)
	}
	info, err := delegatedExecutable(b, goos, origin, name, path)
	if err != nil {
		return Command{}, err
	}
	if !delegatedWithin(rootInfo.Target, info.Target) {
		return Command{}, fmt.Errorf("%s reported command %s at %s, which resolves to %s, outside its installation %s", origin, name, path, info.Target, rootInfo.Target)
	}
	return Command{Name: name, Path: path}, nil
}

// delegatedExecutable resolves path and requires an existing regular file that
// is executable (any execute bit) on POSIX hosts.
func delegatedExecutable(b delegatedBoundary, goos, origin, name, path string) (DelegatedFile, error) {
	info, err := b.fs.Stat(path)
	if err != nil {
		return DelegatedFile{}, fmt.Errorf("command %s at %s: %w", name, path, err)
	}
	if !info.Exists || info.Dir {
		return DelegatedFile{}, fmt.Errorf("%s reported command %s at %s, which does not exist", origin, name, path)
	}
	if !info.Regular {
		return DelegatedFile{}, fmt.Errorf("%s reported command %s at %s, which resolves to %s, not a regular file", origin, name, path, info.Target)
	}
	if goos != "windows" && !info.Executable {
		return DelegatedFile{}, fmt.Errorf("%s reported command %s at %s, which resolves to %s, a file that is not executable", origin, name, path, info.Target)
	}
	return info, nil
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
