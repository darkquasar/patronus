package provision

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/darkquasar/patronus/internal/manifest"
)

// delegatedRecorder is the recording subprocess double at the external
// boundary. Every invocation is retained; responses are scripted by exact argv
// so a test states precisely which manager commands it expects to run.
type delegatedRecorder struct {
	calls     []DelegatedInvocation
	responses map[string]DelegatedResult
	errors    map[string]error
}

func newDelegatedRecorder() *delegatedRecorder {
	return &delegatedRecorder{responses: map[string]DelegatedResult{}, errors: map[string]error{}}
}

func delegatedKey(argv []string) string { return strings.Join(argv, "\x00") }

func (r *delegatedRecorder) script(argv []string, stdout string) {
	r.responses[delegatedKey(argv)] = DelegatedResult{Stdout: stdout}
}

func (r *delegatedRecorder) scriptFailure(argv []string, exit int, stderr string) {
	r.responses[delegatedKey(argv)] = DelegatedResult{Stderr: stderr, ExitCode: exit}
}

func (r *delegatedRecorder) Run(_ context.Context, in DelegatedInvocation) (DelegatedResult, error) {
	r.calls = append(r.calls, in)
	key := delegatedKey(in.Argv)
	if err, ok := r.errors[key]; ok {
		return DelegatedResult{}, err
	}
	if res, ok := r.responses[key]; ok {
		return res, nil
	}
	return DelegatedResult{}, errors.New("unscripted manager invocation: " + strings.Join(in.Argv, " "))
}

// delegatedFakeEntry is one node of the fake filesystem: a directory, a
// symlink to another node, or a regular file with its executable bit and
// (for Windows shims) its text.
type delegatedFakeEntry struct {
	dir  bool
	link string
	exec bool
	text string
}

// delegatedFakeFS is the injected filesystem boundary: only the listed
// absolute paths exist, symlinks resolve through the map.
type delegatedFakeFS map[string]delegatedFakeEntry

// resolve follows symlinks in the path itself and in any ancestor, as
// filepath.EvalSymlinks does; "" means the path names nothing.
func (f delegatedFakeFS) resolve(path string) (string, delegatedFakeEntry, error) {
	for hops := 0; hops < 16; hops++ {
		e, ok := f[path]
		if ok && e.link == "" {
			return path, e, nil
		}
		if ok {
			path = e.link
			continue
		}
		// An ancestor may be a link: rewrite the prefix and retry.
		rewritten := false
		for dir := filepath.Dir(path); dir != "/" && dir != "."; dir = filepath.Dir(dir) {
			if a, ok := f[dir]; ok && a.link != "" {
				path = a.link + strings.TrimPrefix(path, dir)
				rewritten = true
				break
			}
		}
		if !rewritten {
			return "", delegatedFakeEntry{}, nil
		}
	}
	return "", delegatedFakeEntry{}, errors.New("fake fs: symlink loop at " + path)
}

func (f delegatedFakeFS) Stat(path string) (DelegatedFile, error) {
	target, e, err := f.resolve(path)
	if err != nil || target == "" {
		return DelegatedFile{}, err
	}
	return DelegatedFile{Exists: true, Target: target, Dir: e.dir, Regular: !e.dir, Executable: e.exec}, nil
}

func (f delegatedFakeFS) ReadFile(path string, limit int64) ([]byte, error) {
	target, e, err := f.resolve(path)
	if err != nil {
		return nil, err
	}
	if target == "" || e.dir {
		return nil, os.ErrNotExist
	}
	text := e.text
	if int64(len(text)) > limit {
		text = text[:limit]
	}
	return []byte(text), nil
}

// delegatedFS merges fake filesystem fragments; later fragments win.
func delegatedFS(parts ...delegatedFakeFS) delegatedFakeFS {
	out := delegatedFakeFS{}
	for _, p := range parts {
		for k, v := range p {
			out[k] = v
		}
	}
	return out
}

func fakeDirs(paths ...string) delegatedFakeFS {
	out := delegatedFakeFS{}
	for _, p := range paths {
		out[p] = delegatedFakeEntry{dir: true}
	}
	return out
}

func fakeExec(paths ...string) delegatedFakeFS {
	out := delegatedFakeFS{}
	for _, p := range paths {
		out[p] = delegatedFakeEntry{exec: true}
	}
	return out
}

func fakePlain(path string) delegatedFakeFS { return delegatedFakeFS{path: delegatedFakeEntry{}} }

func fakeLink(path, target string) delegatedFakeFS {
	return delegatedFakeFS{path: delegatedFakeEntry{link: target}}
}

func fakeShim(path, text string) delegatedFakeFS {
	return delegatedFakeFS{path: delegatedFakeEntry{text: text}}
}

// delegatedPackage builds an invented package declaring every delegated
// origin, with two command exports to mirror the two-executable case.
func delegatedPackage() manifest.Package {
	return manifest.Package{
		Meta: manifest.Meta{Name: "fixture-graph", APIVersion: manifest.PackageAPIVersion, Version: "1.0.0"},
		From: manifest.From{
			Npm:  &manifest.ManagerOrigin{Reference: "@fixture/graph", Version: "2.3.4"},
			Uv:   &manifest.ManagerOrigin{Reference: "fixture-graph", Version: "2.3.4"},
			Brew: &manifest.BrewOrigin{Formula: "fixture-graph", Tap: "fixture-org/tools"},
			Mise: &manifest.ManagerOrigin{Reference: "fixture-graph", Version: "2.3.4"},
		},
		Prefer:    []string{manifest.OriginBrew, manifest.OriginNpm, manifest.OriginUv, manifest.OriginMise},
		Platforms: []string{"linux", "darwin"},
		Commands:  []manifest.CommandExport{{Name: "fixture-graph"}, {Name: "fixture-graph-mcp"}},
	}
}

func delegatedRequest(origin string, consent bool) ObtainRequest {
	return ObtainRequest{Package: delegatedPackage(), Selection: Selection{Origin: origin}, GOOS: "linux", GOARCH: "arm64", ManagerConsent: consent}
}

var delegatedOrigins = []string{manifest.OriginNpm, manifest.OriginUv, manifest.OriginBrew, manifest.OriginMise}

// TestDelegatedWithoutConsentRunsNothing (IM-13, AC-09): the deploy flag alone
// never runs a manager. Without ManagerConsent the adapter makes zero
// subprocess invocations and returns a typed consent error; it never prompts.
func TestDelegatedWithoutConsentRunsNothing(t *testing.T) {
	for _, origin := range delegatedOrigins {
		t.Run(origin, func(t *testing.T) {
			rec := newDelegatedRecorder()
			o := &DelegatedObtainer{Runner: rec, FS: delegatedFakeFS{}}
			_, err := o.Obtain(context.Background(), delegatedRequest(origin, false))
			var de *DelegatedError
			if !errors.As(err, &de) || de.Reason != DelegatedReasonConsent || de.Origin != origin {
				t.Fatalf("want typed consent error for %s, got %v", origin, err)
			}
			if len(rec.calls) != 0 {
				t.Fatalf("manager invoked without consent: %+v", rec.calls)
			}
		})
	}
}

// delegatedSample loads one captured-format manager output sample; the file
// name carries the manager version the sample represents.
func delegatedSample(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "delegated", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// delegatedAssertNoForbiddenCall: no recorded invocation is an uninstall, a
// removal, a sudo, a bootstrap or an update of the manager itself.
func delegatedAssertNoForbiddenCall(t *testing.T, calls []DelegatedInvocation) {
	t.Helper()
	for _, c := range calls {
		if len(c.Argv) == 0 {
			t.Fatal("empty argv recorded")
		}
		for _, a := range c.Argv {
			switch strings.ToLower(a) {
			case "sudo", "doas", "uninstall", "remove", "rm", "self-update", "upgrade", "update", "bootstrap":
				t.Fatalf("forbidden manager invocation recorded: %v", c.Argv)
			}
		}
	}
}

const npmPrefix = "/home/fixture/.local/share/npm-global"

// delegatedNpmScript scripts the npm 10.9.2 install and observation commands
// for the fixture reference.
func delegatedNpmScript(t *testing.T, rec *delegatedRecorder) {
	t.Helper()
	rec.script([]string{"npm", "install", "-g", "--no-fund", "--no-audit", "--no-update-notifier", "@fixture/graph@2.3.4"}, "added 1 package in 2s\n")
	rec.script([]string{"npm", "prefix", "-g"}, delegatedSample(t, "npm-10.9.2-prefix-g.txt"))
	rec.script([]string{"npm", "ls", "-g", "--json", "--long", "--depth=0", "@fixture/graph"}, delegatedSample(t, "npm-10.9.2-ls-g-long.json"))
}

const (
	npmPackage = npmPrefix + "/lib/node_modules/@fixture/graph"
	uvToolDir  = "/home/fixture/.local/share/uv/tools"
	uvEnv      = uvToolDir + "/fixture-graph"
	uvBinDir   = "/home/fixture/.local/bin"
	brewOpt    = "/home/linuxbrew/.linuxbrew/opt/fixture-graph"
	brewCellar = "/home/linuxbrew/.linuxbrew/Cellar/fixture-graph/2.3.4"
	miseInstal = "/home/fixture/.local/share/mise/installs/fixture-graph/2.3.4"
)

// delegatedNpmFS mirrors an npm global prefix: the package under
// lib/node_modules with its executable bin targets, and bin/ shims linking to
// them.
func delegatedNpmFS() delegatedFakeFS {
	return delegatedFS(
		fakeDirs(npmPrefix, npmPrefix+"/bin", npmPackage),
		fakeExec(npmPackage+"/bin/cli.js", npmPackage+"/bin/mcp.js"),
		fakeLink(npmPrefix+"/bin/fixture-graph", npmPackage+"/bin/cli.js"),
		fakeLink(npmPrefix+"/bin/fixture-graph-mcp", npmPackage+"/bin/mcp.js"),
	)
}

// delegatedUvFS mirrors uv's layout: the tool environment under the tool
// directory and bin/ links into it.
func delegatedUvFS() delegatedFakeFS {
	return delegatedFS(
		fakeDirs(uvToolDir, uvEnv, uvBinDir),
		fakeExec(uvEnv+"/bin/fixture-graph", uvEnv+"/bin/fixture-graph-mcp"),
		fakeLink(uvBinDir+"/fixture-graph", uvEnv+"/bin/fixture-graph"),
		fakeLink(uvBinDir+"/fixture-graph-mcp", uvEnv+"/bin/fixture-graph-mcp"),
	)
}

// delegatedBrewFS mirrors Homebrew: the opt prefix is a symlink to the keg.
func delegatedBrewFS() delegatedFakeFS {
	return delegatedFS(
		fakeDirs(brewCellar),
		fakeLink(brewOpt, brewCellar),
		fakeExec(brewCellar+"/bin/fixture-graph", brewCellar+"/bin/fixture-graph-mcp"),
	)
}

// delegatedMiseFS mirrors a mise install directory.
func delegatedMiseFS() delegatedFakeFS {
	return delegatedFS(fakeDirs(miseInstal), fakeExec(miseInstal+"/bin/fixture-graph", miseInstal+"/bin/fixture-graph-mcp"))
}

// delegatedUvScript scripts the uv 0.5.11 install and observation commands.
func delegatedUvScript(t *testing.T, rec *delegatedRecorder) {
	t.Helper()
	rec.script([]string{"uv", "tool", "install", "--no-python-downloads", "fixture-graph==2.3.4"}, "Installed 2 executables: fixture-graph, fixture-graph-mcp\n")
	rec.script([]string{"uv", "tool", "dir"}, delegatedSample(t, "uv-0.5.11-tool-dir.txt"))
	rec.script([]string{"uv", "tool", "dir", "--bin"}, delegatedSample(t, "uv-0.5.11-tool-dir-bin.txt"))
	rec.script([]string{"uv", "tool", "list", "--show-paths"}, delegatedSample(t, "uv-0.5.11-tool-list-show-paths.txt"))
}

// delegatedBrewScript scripts the brew 4.4.15 install and observation commands.
func delegatedBrewScript(t *testing.T, rec *delegatedRecorder) {
	t.Helper()
	rec.script([]string{"brew", "install", "--formula", "fixture-org/tools/fixture-graph"}, "==> Pouring fixture-graph--2.3.4.bottle.tar.gz\n")
	rec.script([]string{"brew", "--prefix", "fixture-org/tools/fixture-graph"}, delegatedSample(t, "brew-4.4.15-prefix-formula.txt"))
	rec.script([]string{"brew", "info", "--json=v2", "fixture-org/tools/fixture-graph"}, delegatedSample(t, "brew-4.4.15-info-json-v2.json"))
}

// delegatedMiseScript scripts the mise 2025.1.0 install and observation commands.
func delegatedMiseScript(t *testing.T, rec *delegatedRecorder) {
	t.Helper()
	rec.script([]string{"mise", "install", "fixture-graph@2.3.4"}, "mise fixture-graph@2.3.4 installed\n")
	rec.script([]string{"mise", "ls", "--json", "fixture-graph"}, delegatedSample(t, "mise-2025.1.0-ls-json.json"))
	rec.script([]string{"mise", "which", "--tool", "fixture-graph@2.3.4", "fixture-graph"}, delegatedSample(t, "mise-2025.1.0-which-fixture-graph.txt"))
	rec.script([]string{"mise", "which", "--tool", "fixture-graph@2.3.4", "fixture-graph-mcp"}, delegatedSample(t, "mise-2025.1.0-which-fixture-graph-mcp.txt"))
}

// delegatedFixtureCase is one manager's expected consented observation.
type delegatedFixtureCase struct {
	origin    string
	script    func(*testing.T, *delegatedRecorder)
	fs        delegatedFakeFS
	executed  string
	reference string
	version   string
	paths     [2]string
}

func delegatedCases() []delegatedFixtureCase {
	return []delegatedFixtureCase{
		{manifest.OriginNpm, delegatedNpmScript, delegatedNpmFS(),
			"npm install -g --no-fund --no-audit --no-update-notifier @fixture/graph@2.3.4", "@fixture/graph@2.3.4", "2.3.4", [2]string{npmPrefix + "/bin/fixture-graph", npmPrefix + "/bin/fixture-graph-mcp"}},
		{manifest.OriginUv, delegatedUvScript, delegatedUvFS(),
			"uv tool install --no-python-downloads fixture-graph==2.3.4", "fixture-graph==2.3.4", "2.3.4", [2]string{uvBinDir + "/fixture-graph", uvBinDir + "/fixture-graph-mcp"}},
		{manifest.OriginBrew, delegatedBrewScript, delegatedBrewFS(),
			"brew install --formula fixture-org/tools/fixture-graph", "fixture-org/tools/fixture-graph", "2.3.4", [2]string{brewOpt + "/bin/fixture-graph", brewOpt + "/bin/fixture-graph-mcp"}},
		{manifest.OriginMise, delegatedMiseScript, delegatedMiseFS(),
			"mise install fixture-graph@2.3.4", "fixture-graph@2.3.4", "2.3.4", [2]string{miseInstal + "/bin/fixture-graph", miseInstal + "/bin/fixture-graph-mcp"}},
	}
}

// TestDelegatedConsentedInstallRecordsObservation (IM-13, AC-09): for every
// manager, consent runs exactly one install argv for the exact reference, the
// manager's own reports supply the version and both export paths (graphify
// and graphify-mcp resolved separately), and the record passes the contract.
func TestDelegatedConsentedInstallRecordsObservation(t *testing.T) {
	for _, tc := range delegatedCases() {
		t.Run(tc.origin, func(t *testing.T) {
			rec := newDelegatedRecorder()
			tc.script(t, rec)
			got, err := (&DelegatedObtainer{Runner: rec, FS: tc.fs}).Obtain(context.Background(), delegatedRequest(tc.origin, true))
			if err != nil {
				t.Fatal(err)
			}
			o := got.Observation
			if o.Origin != tc.origin || o.Reference != tc.reference || o.Version != tc.version {
				t.Fatalf("identity = %+v", o)
			}
			if strings.Join(o.Executed, " ") != tc.executed {
				t.Fatalf("executed = %q", o.Executed)
			}
			want := []Command{{Name: "fixture-graph", Path: tc.paths[0]}, {Name: "fixture-graph-mcp", Path: tc.paths[1]}}
			if !reflect.DeepEqual(o.Commands, want) {
				t.Fatalf("commands = %+v, want %+v", o.Commands, want)
			}
			if err := got.Validate(); err != nil {
				t.Fatalf("observation fails the contract: %v", err)
			}
			if strings.Join(rec.calls[0].Argv, " ") != tc.executed {
				t.Fatalf("first call = %v", rec.calls[0].Argv)
			}
			delegatedAssertNoForbiddenCall(t, rec.calls)
		})
	}
}

// delegatedFailure asserts a typed DelegatedError with the given reason and
// that no Acquired record was produced.
func delegatedFailure(t *testing.T, got Acquired, err error, reason string) *DelegatedError {
	t.Helper()
	var de *DelegatedError
	if !errors.As(err, &de) || de.Reason != reason {
		t.Fatalf("want DelegatedError reason %s, got %v", reason, err)
	}
	if got.Observation.Version != "" || len(got.Observation.Commands) != 0 || got.Observation.Reference != "" {
		t.Fatalf("failed obtain still produced an observation: %+v", got.Observation)
	}
	return de
}

// TestDelegatedInstallFailureProducesNoObservation: a non-zero manager exit
// is a typed install failure carrying the argv; no observation command runs
// and no record is produced. A manager that cannot start is "unavailable".
func TestDelegatedInstallFailureProducesNoObservation(t *testing.T) {
	for _, tc := range delegatedCases() {
		t.Run(tc.origin, func(t *testing.T) {
			rec := newDelegatedRecorder()
			tc.script(t, rec)
			install := strings.Fields(tc.executed)
			rec.scriptFailure(install, 1, "npm ERR! code E404\nregistry refused\n")
			got, err := (&DelegatedObtainer{Runner: rec, FS: tc.fs}).Obtain(context.Background(), delegatedRequest(tc.origin, true))
			de := delegatedFailure(t, got, err, DelegatedReasonInstall)
			if strings.Join(de.Argv, " ") != tc.executed || !strings.Contains(err.Error(), "registry refused") {
				t.Fatalf("install error lacks argv or stderr: %v", err)
			}
			if len(rec.calls) != 1 {
				t.Fatalf("observation ran after a failed install: %+v", rec.calls)
			}
		})
	}
	rec := newDelegatedRecorder()
	rec.errors[delegatedKey([]string{"brew", "install", "--formula", "fixture-org/tools/fixture-graph"})] = errors.New("exec: brew: not found")
	got, err := (&DelegatedObtainer{Runner: rec, FS: delegatedFakeFS{}}).Obtain(context.Background(), delegatedRequest(manifest.OriginBrew, true))
	delegatedFailure(t, got, err, DelegatedReasonUnavailable)
}

// TestDelegatedMalformedObservationNeverSucceeds: each manager's observation
// is rejected when its output is malformed, names a different version,
// lacks a declared export, reports a path outside its installation or a path
// that does not exist. Exit zero is not success.
func TestDelegatedMalformedObservationNeverSucceeds(t *testing.T) {
	type tamper struct {
		name  string
		argv  []string
		out   string
		fs    delegatedFakeFS
		match string
	}
	outside := fakeExec("/elsewhere/fixture-graph", "/elsewhere/fixture-graph-mcp")
	cases := map[string][]tamper{
		manifest.OriginNpm: {
			{name: "malformed json", argv: []string{"npm", "ls", "-g", "--json", "--long", "--depth=0", "@fixture/graph"}, out: `{"dependencies": {`, match: "malformed"},
			{name: "other version", argv: []string{"npm", "ls", "-g", "--json", "--long", "--depth=0", "@fixture/graph"}, out: strings.Replace(delegatedSample(t, "npm-10.9.2-ls-g-long.json"), `"version": "2.3.4"`, `"version": "2.3.5"`, 1), match: "2.3.5"},
			{name: "missing bin", argv: []string{"npm", "ls", "-g", "--json", "--long", "--depth=0", "@fixture/graph"}, out: strings.Replace(delegatedSample(t, "npm-10.9.2-ls-g-long.json"), `"fixture-graph-mcp": "bin/mcp.js"`, `"other": "bin/o.js"`, 1), match: "fixture-graph-mcp"},
			{name: "package outside prefix", argv: []string{"npm", "prefix", "-g"}, out: "/elsewhere\n", match: "outside"},
			{name: "relative prefix", argv: []string{"npm", "prefix", "-g"}, out: "relative/prefix\n", match: "absolute"},
			{name: "bin missing on disk", fs: delegatedFS(delegatedNpmFS(), delegatedFakeFS{npmPrefix + "/bin/fixture-graph-mcp": {link: npmPackage + "/bin/gone.js"}}), match: "does not exist"},
		},
		manifest.OriginUv: {
			{name: "unrecognised line", argv: []string{"uv", "tool", "list", "--show-paths"}, out: "fixture-graph v2.3.4\n", match: "unrecognised"},
			{name: "other version", argv: []string{"uv", "tool", "list", "--show-paths"}, out: strings.Replace(delegatedSample(t, "uv-0.5.11-tool-list-show-paths.txt"), "v2.3.4", "v2.4.0", 1), match: "2.4.0"},
			{name: "not installed", argv: []string{"uv", "tool", "list", "--show-paths"}, out: "other-fixture v0.1.0 (/home/fixture/.local/share/uv/tools/other-fixture)\n- other-fixture (/home/fixture/.local/bin/other-fixture)\n", match: "not installed"},
			{name: "missing executable", argv: []string{"uv", "tool", "list", "--show-paths"}, out: "fixture-graph v2.3.4 (/home/fixture/.local/share/uv/tools/fixture-graph)\n- fixture-graph (/home/fixture/.local/bin/fixture-graph)\n", match: "fixture-graph-mcp"},
			{name: "executable outside bin dir", argv: []string{"uv", "tool", "dir", "--bin"}, out: "/elsewhere/bin\n", match: "outside"},
			{name: "environment outside tool dir", argv: []string{"uv", "tool", "dir"}, out: "/elsewhere/tools\n", match: "outside"},
			{name: "bin missing on disk", fs: delegatedFS(delegatedUvFS(), delegatedFakeFS{uvBinDir + "/fixture-graph-mcp": {link: uvEnv + "/bin/gone"}}), match: "does not exist"},
		},
		manifest.OriginBrew: {
			{name: "malformed json", argv: []string{"brew", "info", "--json=v2", "fixture-org/tools/fixture-graph"}, out: `{"formulae": [`, match: "malformed"},
			{name: "not installed", argv: []string{"brew", "info", "--json=v2", "fixture-org/tools/fixture-graph"}, out: delegatedBrewUninstalled(t), match: "not installed"},
			{name: "other formula", argv: []string{"brew", "info", "--json=v2", "fixture-org/tools/fixture-graph"}, out: strings.Replace(delegatedSample(t, "brew-4.4.15-info-json-v2.json"), `"full_name": "fixture-org/tools/fixture-graph"`, `"full_name": "fixture-org/tools/other"`, 1), match: "other"},
			{name: "bin missing on disk", fs: outside, match: "does not exist"},
		},
		manifest.OriginMise: {
			{name: "malformed json", argv: []string{"mise", "ls", "--json", "fixture-graph"}, out: `{"fixture-graph": [`, match: "malformed"},
			{name: "version not installed", argv: []string{"mise", "ls", "--json", "fixture-graph"}, out: strings.Replace(delegatedSample(t, "mise-2025.1.0-ls-json.json"), `"installed": true,
      "active": false
    },`, `"installed": false,
      "active": false
    },`, 1), match: "not installed"},
			{name: "which outside install path", argv: []string{"mise", "which", "--tool", "fixture-graph@2.3.4", "fixture-graph-mcp"}, out: "/usr/bin/fixture-graph-mcp\n", match: "outside"},
			{name: "which multi-line", argv: []string{"mise", "which", "--tool", "fixture-graph@2.3.4", "fixture-graph"}, out: "warning: something\n/home/fixture/.local/share/mise/installs/fixture-graph/2.3.4/bin/fixture-graph\n", match: "one line"},
			{name: "bin missing on disk", fs: delegatedFS(fakeDirs(miseInstal), fakeExec(miseInstal+"/bin/fixture-graph")), match: "does not exist"},
		},
	}
	for _, tc := range delegatedCases() {
		for _, tm := range cases[tc.origin] {
			t.Run(tc.origin+"/"+tm.name, func(t *testing.T) {
				rec := newDelegatedRecorder()
				tc.script(t, rec)
				fs := tc.fs
				if tm.argv != nil {
					rec.script(tm.argv, tm.out)
				}
				if tm.fs != nil {
					fs = tm.fs
				}
				got, err := (&DelegatedObtainer{Runner: rec, FS: fs}).Obtain(context.Background(), delegatedRequest(tc.origin, true))
				delegatedFailure(t, got, err, DelegatedReasonObservation)
				if tm.match != "" && !strings.Contains(err.Error(), tm.match) {
					t.Fatalf("error %q does not mention %q", err, tm.match)
				}
				delegatedAssertNoForbiddenCall(t, rec.calls)
			})
		}
	}
	// A brew keg that is installed but unlinked with a single version is still
	// observable: the version is the one installed keg.
	rec := newDelegatedRecorder()
	delegatedBrewScript(t, rec)
	rec.script([]string{"brew", "info", "--json=v2", "fixture-org/tools/fixture-graph"}, strings.Replace(delegatedSample(t, "brew-4.4.15-info-json-v2.json"), `"linked_keg": "2.3.4"`, `"linked_keg": null`, 1))
	got, err := (&DelegatedObtainer{Runner: rec, FS: delegatedBrewFS()}).Obtain(context.Background(), delegatedRequest(manifest.OriginBrew, true))
	if err != nil || got.Observation.Version != "2.3.4" {
		t.Fatalf("unlinked single keg: %+v %v", got.Observation, err)
	}
}

// delegatedBrewUninstalled is the brew 4.4.15 info sample with its installed
// kegs removed and nothing linked.
func delegatedBrewUninstalled(t *testing.T) string {
	t.Helper()
	sample := delegatedSample(t, "brew-4.4.15-info-json-v2.json")
	start := strings.Index(sample, `"installed": [`)
	end := strings.Index(sample, `"linked_keg"`)
	if start < 0 || end < 0 {
		t.Fatal("brew sample lost its installed block")
	}
	return sample[:start] + `"installed": [],` + "\n      " + strings.Replace(sample[end:], `"linked_keg": "2.3.4"`, `"linked_keg": null`, 1)
}

// TestDelegatedRejectsUndeclaredOriginAndFlagShapedReference: a placed or
// unknown origin, an origin the package does not declare, and a reference
// that would be read as a manager option are typed failures before consent is
// even considered, with zero invocations.
func TestDelegatedRejectsUndeclaredOriginAndFlagShapedReference(t *testing.T) {
	rec := newDelegatedRecorder()
	o := &DelegatedObtainer{Runner: rec, FS: delegatedFakeFS{}}
	for _, origin := range []string{manifest.OriginGithub, manifest.OriginPi, "cargo", ""} {
		got, err := o.Obtain(context.Background(), delegatedRequest(origin, true))
		delegatedFailure(t, got, err, DelegatedReasonOrigin)
	}
	undeclared := delegatedRequest(manifest.OriginMise, true)
	undeclared.Package.From.Mise = nil
	got, err := o.Obtain(context.Background(), undeclared)
	de := delegatedFailure(t, got, err, DelegatedReasonOrigin)
	if !strings.Contains(de.Error(), "npm, uv, brew") {
		t.Fatalf("undeclared error does not name the declared origins: %v", de)
	}
	for _, bad := range []struct {
		origin string
		mutate func(*manifest.Package)
	}{
		{manifest.OriginNpm, func(p *manifest.Package) { p.From.Npm.Reference = "--registry=https://evil.invalid" }},
		{manifest.OriginNpm, func(p *manifest.Package) { p.From.Npm.Version = "^2.3.4" }},
		{manifest.OriginUv, func(p *manifest.Package) { p.From.Uv.Reference = "fixture graph" }},
		{manifest.OriginUv, func(p *manifest.Package) { p.From.Uv.Version = "latest" }},
		{manifest.OriginBrew, func(p *manifest.Package) { p.From.Brew.Formula = "" }},
		{manifest.OriginBrew, func(p *manifest.Package) { p.From.Brew.Tap = "-tap/x" }},
		{manifest.OriginMise, func(p *manifest.Package) { p.From.Mise.Reference = "fixture\tgraph" }},
		{manifest.OriginMise, func(p *manifest.Package) { p.From.Mise.Version = "2.x" }},
	} {
		req := delegatedRequest(bad.origin, true)
		bad.mutate(&req.Package)
		got, err := o.Obtain(context.Background(), req)
		delegatedFailure(t, got, err, DelegatedReasonReference)
	}
	if len(rec.calls) != 0 {
		t.Fatalf("rejected requests still invoked a manager: %+v", rec.calls)
	}
}

// TestDelegatedReinstallDecision (IM-26, AC-09): the pure helper T5 calls
// before a consented run. An unchanged reference with every declared export
// recorded at an existing path skips reinstallation; a missing command forces
// a new consented run; a changed reference or origin forces one; a different
// observed brew version alone does not.
func TestDelegatedReinstallDecision(t *testing.T) {
	pkg := delegatedPackage()
	recorded := Observation{Origin: manifest.OriginBrew, Reference: "fixture-org/tools/fixture-graph", Version: "2.3.4",
		Commands: []Command{{Name: "fixture-graph", Path: brewOpt + "/bin/fixture-graph"}, {Name: "fixture-graph-mcp", Path: brewOpt + "/bin/fixture-graph-mcp"}}}
	brewProbe := func(fs delegatedFakeFS) DelegatedProbe {
		rec := newDelegatedRecorder()
		delegatedBrewScript(t, rec)
		return DelegatedProbe{Runner: rec, FS: fs, GOOS: "linux"}
	}
	present := delegatedBrewFS()

	d, err := DelegatedReinstall(context.Background(), recorded, pkg, manifest.OriginBrew, brewProbe(present))
	if err != nil || d.Reinstall {
		t.Fatalf("unchanged installation: %+v %v", d, err)
	}
	drifted := recorded
	drifted.Version = "2.9.0"
	if d, err := DelegatedReinstall(context.Background(), drifted, pkg, manifest.OriginBrew, brewProbe(present)); err != nil || d.Reinstall {
		t.Fatalf("brew observed-version change alone forced reinstall: %+v %v", d, err)
	}
	missing := delegatedFS(fakeDirs(brewCellar), fakeLink(brewOpt, brewCellar), fakeExec(brewCellar+"/bin/fixture-graph"))
	if d, err := DelegatedReinstall(context.Background(), recorded, pkg, manifest.OriginBrew, brewProbe(missing)); err != nil || !d.Reinstall || !strings.Contains(d.Reason, "fixture-graph-mcp") {
		t.Fatalf("missing command did not force reinstall: %+v %v", d, err)
	}
	unrecorded := recorded
	unrecorded.Commands = recorded.Commands[:1]
	if d, err := DelegatedReinstall(context.Background(), unrecorded, pkg, manifest.OriginBrew, brewProbe(present)); err != nil || !d.Reinstall || !strings.Contains(d.Reason, "fixture-graph-mcp") {
		t.Fatalf("unrecorded export did not force reinstall: %+v %v", d, err)
	}
	// A changed reference or origin needs no query at all: the probe's runner
	// is an unscripted recorder that would fail any invocation.
	silent := DelegatedProbe{Runner: newDelegatedRecorder(), FS: present, GOOS: "linux"}
	retapped := pkg
	retapped.From.Brew = &manifest.BrewOrigin{Formula: "fixture-graph", Tap: "other-org/tools"}
	if d, err := DelegatedReinstall(context.Background(), recorded, retapped, manifest.OriginBrew, silent); err != nil || !d.Reinstall || !strings.Contains(d.Reason, "other-org/tools/fixture-graph") {
		t.Fatalf("changed brew reference did not force reinstall: %+v %v", d, err)
	}
	if d, err := DelegatedReinstall(context.Background(), recorded, pkg, manifest.OriginMise, silent); err != nil || !d.Reinstall {
		t.Fatalf("origin switch did not force reinstall: %+v %v", d, err)
	}

	npmRecorded := Observation{Origin: manifest.OriginNpm, Reference: "@fixture/graph@2.3.4", Version: "2.3.4",
		Commands: []Command{{Name: "fixture-graph", Path: npmPrefix + "/bin/fixture-graph"}, {Name: "fixture-graph-mcp", Path: npmPrefix + "/bin/fixture-graph-mcp"}}}
	npmRec := newDelegatedRecorder()
	delegatedNpmScript(t, npmRec)
	if d, err := DelegatedReinstall(context.Background(), npmRecorded, pkg, manifest.OriginNpm, DelegatedProbe{Runner: npmRec, FS: delegatedNpmFS(), GOOS: "linux"}); err != nil || d.Reinstall {
		t.Fatalf("unchanged npm installation: %+v %v", d, err)
	}
	bumped := pkg
	bumped.From.Npm = &manifest.ManagerOrigin{Reference: "@fixture/graph", Version: "2.3.5"}
	if d, err := DelegatedReinstall(context.Background(), npmRecorded, bumped, manifest.OriginNpm, silent); err != nil || !d.Reinstall || !strings.Contains(d.Reason, "2.3.5") {
		t.Fatalf("pinned npm version bump did not force reinstall: %+v %v", d, err)
	}
	if _, err := DelegatedReinstall(context.Background(), npmRecorded, pkg, manifest.OriginGithub, silent); err == nil {
		t.Fatal("placed origin accepted by the delegated reinstall helper")
	}
	if ref, err := DelegatedReference(pkg, manifest.OriginMise); err != nil || ref != "fixture-graph@2.3.4" {
		t.Fatalf("DelegatedReference = %q %v", ref, err)
	}
}

// TestDelegatedUninstallAdvisoryIsDisplayOnly (IM-14, AC-09): every manager
// yields a display-only uninstall advisory built from the selected reference
// (brew with its tap, mise with its version), the advisory is never executed
// (zero uninstall invocations), and an author-declared advisory for the
// origin replaces the default.
func TestDelegatedUninstallAdvisoryIsDisplayOnly(t *testing.T) {
	want := map[string]string{
		manifest.OriginNpm:  "npm uninstall -g @fixture/graph",
		manifest.OriginUv:   "uv tool uninstall fixture-graph",
		manifest.OriginBrew: "brew uninstall fixture-org/tools/fixture-graph",
		manifest.OriginMise: "mise uninstall fixture-graph@2.3.4",
	}
	for _, tc := range delegatedCases() {
		t.Run(tc.origin, func(t *testing.T) {
			rec := newDelegatedRecorder()
			tc.script(t, rec)
			got, err := (&DelegatedObtainer{Runner: rec, FS: tc.fs}).Obtain(context.Background(), delegatedRequest(tc.origin, true))
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got.Observation.UninstallAdvisory, []string{want[tc.origin]}) {
				t.Fatalf("advisory = %q, want %q", got.Observation.UninstallAdvisory, want[tc.origin])
			}
			for _, c := range rec.calls {
				for _, a := range c.Argv {
					if a == "uninstall" || a == "remove" {
						t.Fatalf("uninstall executed: %v", c.Argv)
					}
				}
			}
			req := delegatedRequest(tc.origin, true)
			req.Package.Uninstall = map[string]manifest.Advisory{tc.origin: "run the fixture's own remover"}
			rec = newDelegatedRecorder()
			tc.script(t, rec)
			got, err = (&DelegatedObtainer{Runner: rec, FS: tc.fs}).Obtain(context.Background(), req)
			if err != nil || !reflect.DeepEqual(got.Observation.UninstallAdvisory, []string{"run the fixture's own remover"}) {
				t.Fatalf("declared advisory not used: %q %v", got.Observation.UninstallAdvisory, err)
			}
		})
	}
}

// TestDelegatedReferenceWithShellPunctuationStaysOneArgument: a reference
// carrying shell metacharacters is passed to the manager as exactly one argv
// element (no shell is involved) and is quoted in the displayed advisory so
// the text a user pastes means the same reference.
func TestDelegatedReferenceWithShellPunctuationStaysOneArgument(t *testing.T) {
	const name = "fixture$(graph);echo"
	for _, origin := range delegatedOrigins {
		t.Run(origin, func(t *testing.T) {
			req := delegatedRequest(origin, true)
			switch origin {
			case manifest.OriginNpm:
				req.Package.From.Npm.Reference = name
			case manifest.OriginUv:
				req.Package.From.Uv.Reference = name
			case manifest.OriginBrew:
				req.Package.From.Brew = &manifest.BrewOrigin{Formula: name}
			case manifest.OriginMise:
				req.Package.From.Mise.Reference = name
			}
			rec := newDelegatedRecorder()
			// Every call is unscripted: the install returns an error, which is fine;
			// this test is about the argv the boundary received.
			_, err := (&DelegatedObtainer{Runner: rec, FS: delegatedFakeFS{}}).Obtain(context.Background(), req)
			if err == nil {
				t.Fatal("unscripted install succeeded")
			}
			if len(rec.calls) != 1 {
				t.Fatalf("calls = %+v", rec.calls)
			}
			argv := rec.calls[0].Argv
			token := argv[len(argv)-1]
			wantToken := map[string]string{manifest.OriginNpm: name + "@2.3.4", manifest.OriginUv: name + "==2.3.4", manifest.OriginBrew: name, manifest.OriginMise: name + "@2.3.4"}[origin]
			if token != wantToken {
				t.Fatalf("reference token = %q, want %q (argv %q)", token, wantToken, argv)
			}
			for _, a := range argv[:len(argv)-1] {
				if strings.ContainsAny(a, "$;()") {
					t.Fatalf("punctuation leaked into another argv element: %q", argv)
				}
			}
			ref, err := DelegatedReference(req.Package, origin)
			if err != nil || ref != wantToken {
				t.Fatalf("DelegatedReference = %q %v", ref, err)
			}
			advisory := delegatedManagers[origin].uninstallAdvisory(delegatedRef{Name: name, Version: "2.3.4", Token: wantToken})
			if len(advisory) != 1 || !strings.Contains(advisory[0], "'") || !strings.Contains(advisory[0], name) {
				t.Fatalf("advisory does not quote the punctuated reference: %q", advisory)
			}
		})
	}
	if q := delegatedShellQuote("it's"); q != `'it'\''s'` {
		t.Fatalf("single quote escaping = %s", q)
	}
	if q := delegatedShellQuote("@fixture/graph@2.3.4"); q != "@fixture/graph@2.3.4" {
		t.Fatalf("safe reference was quoted: %s", q)
	}
}

// TestDelegatedParsesVersionedSamples: each parser is checked against the
// captured-format sample of the manager version named in the file, and
// against the alternate shapes the manager is known to print.
func TestDelegatedParsesVersionedSamples(t *testing.T) {
	t.Run("npm 10.9.2 ls --json --long", func(t *testing.T) {
		rep, err := parseNpmLs(delegatedSample(t, "npm-10.9.2-ls-g-long.json"), "@fixture/graph")
		if err != nil || rep.Version != "2.3.4" || rep.Path != npmPrefix+"/lib/node_modules/@fixture/graph" || len(rep.Bin) != 2 {
			t.Fatalf("report = %+v %v", rep, err)
		}
		if _, err := parseNpmLs(`{"dependencies": {}}`, "@fixture/graph"); err == nil {
			t.Fatal("empty tree accepted")
		}
		if _, err := parseNpmLs(`{"dependencies": {"@fixture/graph": {"version": "2.3.4"}}}`, "@fixture/graph"); err == nil {
			t.Fatal("report without a path accepted")
		}
		if dir, suffix := npmBinDir(`/fixture/prefix`, "windows"); dir != `/fixture/prefix` || suffix != ".cmd" {
			t.Fatalf("windows bin dir = %q %q", dir, suffix)
		}
		if dir, suffix := npmBinDir(`/fixture/prefix`, "darwin"); dir != `/fixture/prefix/bin` || suffix != "" {
			t.Fatalf("unix bin dir = %q %q", dir, suffix)
		}
	})
	t.Run("uv 0.5.11 tool list --show-paths", func(t *testing.T) {
		rep, err := parseUvToolList(delegatedSample(t, "uv-0.5.11-tool-list-show-paths.txt"), "Fixture_Graph")
		if err != nil || rep.Version != "2.3.4" || rep.Environment != uvToolDir+"/fixture-graph" || rep.Executables["fixture-graph-mcp"] != uvBinDir+"/fixture-graph-mcp" {
			t.Fatalf("report = %+v %v", rep, err)
		}
		if _, err := parseUvToolList("fixture-graph v2.3.4 (/x)\nfixture-graph v2.3.4 (/y)\n", "fixture-graph"); err == nil {
			t.Fatal("duplicate tool accepted")
		}
		if _, err := parseUvToolList("fixture-graph v2.3.4 (/x)\n", "fixture-graph"); err == nil {
			t.Fatal("tool without executables accepted")
		}
		if got := normalizeUvName("Fixture__Graph.Tool"); got != "fixture-graph-tool" {
			t.Fatalf("normalised = %q", got)
		}
	})
	t.Run("brew 4.4.15 info --json=v2", func(t *testing.T) {
		v, err := parseBrewInfo(delegatedSample(t, "brew-4.4.15-info-json-v2.json"), "fixture-org/tools/fixture-graph")
		if err != nil || v != "2.3.4" {
			t.Fatalf("version = %q %v", v, err)
		}
		if _, err := parseBrewInfo(`{"formulae": [], "casks": []}`, "fixture-graph"); err == nil {
			t.Fatal("empty formulae accepted")
		}
		two := `{"formulae": [{"name": "fixture-graph", "full_name": "fixture-graph", "installed": [{"version": "1.0.0"}, {"version": "2.0.0"}], "linked_keg": null}]}`
		if _, err := parseBrewInfo(two, "fixture-graph"); err == nil {
			t.Fatal("two unlinked kegs accepted as one version")
		}
	})
	t.Run("mise 2025.1.0 ls --json", func(t *testing.T) {
		rep, err := parseMiseLs(delegatedSample(t, "mise-2025.1.0-ls-json.json"), "fixture-graph", "2.3.4")
		if err != nil || rep.InstallPath != miseInstal {
			t.Fatalf("report = %+v %v", rep, err)
		}
		array := `[{"version": "2.3.4", "install_path": "` + miseInstal + `", "installed": true}]`
		if rep, err := parseMiseLs(array, "fixture-graph", "2.3.4"); err != nil || rep.InstallPath != miseInstal {
			t.Fatalf("array shape: %+v %v", rep, err)
		}
		if _, err := parseMiseLs(delegatedSample(t, "mise-2025.1.0-ls-json.json"), "fixture-graph", "3.0.0"); err == nil {
			t.Fatal("unlisted version accepted")
		}
		if _, err := parseMiseLs(`{"other": []}`, "fixture-graph", "2.3.4"); err == nil {
			t.Fatal("missing tool accepted")
		}
	})
}

// wantBrewEnv is the Homebrew environment every brew invocation carries so
// a consented install never updates Homebrew itself, upgrades other formulae,
// re-checks installed dependents or reports analytics (I-3: Patronus never
// changes host tooling beyond the selected package).
var wantBrewEnv = []string{"HOMEBREW_NO_AUTO_UPDATE=1", "HOMEBREW_NO_INSTALL_UPGRADE=1", "HOMEBREW_NO_INSTALLED_DEPENDENTS_CHECK=1", "HOMEBREW_NO_ANALYTICS=1"}

// TestDelegatedInvocationPolicyDisablesImplicitHostToolEffects (F02, I-3): the
// effective invocation policy is asserted per manager, not just the words of
// argv: brew runs in formula mode with the auto-update, install-upgrade,
// dependents-check and analytics switches set in an environment that inherits
// the process environment; uv never downloads a Python; npm runs without fund,
// audit or update-notifier side effects. npm, uv and mise inherit the
// environment unchanged (nil Env).
func TestDelegatedInvocationPolicyDisablesImplicitHostToolEffects(t *testing.T) {
	inherited := os.Environ()
	for _, tc := range delegatedCases() {
		t.Run(tc.origin, func(t *testing.T) {
			rec := newDelegatedRecorder()
			tc.script(t, rec)
			if _, err := (&DelegatedObtainer{Runner: rec, FS: tc.fs}).Obtain(context.Background(), delegatedRequest(tc.origin, true)); err != nil {
				t.Fatal(err)
			}
			install := rec.calls[0].Argv
			switch tc.origin {
			case manifest.OriginBrew:
				if !reflect.DeepEqual(install[:3], []string{"brew", "install", "--formula"}) {
					t.Fatalf("brew install is not in formula mode: %v", install)
				}
			case manifest.OriginUv:
				if !reflect.DeepEqual(install[:4], []string{"uv", "tool", "install", "--no-python-downloads"}) {
					t.Fatalf("uv install may download a Python: %v", install)
				}
			case manifest.OriginNpm:
				if !reflect.DeepEqual(install[:6], []string{"npm", "install", "-g", "--no-fund", "--no-audit", "--no-update-notifier"}) {
					t.Fatalf("npm install keeps fund/audit/notifier side effects: %v", install)
				}
			}
			for _, call := range rec.calls {
				if tc.origin != manifest.OriginBrew {
					if call.Env != nil {
						t.Fatalf("%s invocation %v sets an environment: %v", tc.origin, call.Argv, call.Env)
					}
					continue
				}
				if len(call.Env) < len(inherited)+len(wantBrewEnv) || !reflect.DeepEqual(call.Env[:len(inherited)], inherited) {
					t.Fatalf("brew invocation %v does not inherit the process environment: %d entries", call.Argv, len(call.Env))
				}
				for _, want := range wantBrewEnv {
					found := false
					for _, have := range call.Env[len(inherited):] {
						if have == want {
							found = true
						}
					}
					if !found {
						t.Fatalf("brew invocation %v lacks %s: %v", call.Argv, want, call.Env[len(inherited):])
					}
				}
			}
		})
	}
}

// TestDelegatedCommandMustBelongToSelectedInstallation (F03, IM-13): a
// manager-reported command is recorded only when, after resolving symlinks,
// it is a regular executable that belongs to the selected installation: for
// npm the shim must resolve to the package's own reported bin target, and for
// uv, brew and mise the resolved path must lie inside the selected tool
// environment, keg or install directory. A same-named shim pointing into
// another package, a plain file in the bin directory, or a non-executable
// target is an observation failure, never a recorded command.
func TestDelegatedCommandMustBelongToSelectedInstallation(t *testing.T) {
	other := npmPrefix + "/lib/node_modules/other/bin/mcp.js"
	cases := []struct {
		name   string
		origin string
		fs     delegatedFakeFS
		match  string
	}{
		{"npm shim links into another package", manifest.OriginNpm, delegatedFS(delegatedNpmFS(), fakeExec(other), fakeLink(npmPrefix+"/bin/fixture-graph-mcp", other)), other},
		{"npm shim is a plain file, not the package target", manifest.OriginNpm, delegatedFS(delegatedNpmFS(), fakeExec(npmPrefix+"/bin/fixture-graph-mcp")), "bin/mcp.js"},
		{"npm bin target is not executable", manifest.OriginNpm, delegatedFS(delegatedNpmFS(), fakePlain(npmPackage+"/bin/mcp.js")), "executable"},
		{"uv link leaves the tool environment", manifest.OriginUv, delegatedFS(delegatedUvFS(), fakeExec(uvToolDir+"/other-fixture/bin/fixture-graph-mcp"), fakeLink(uvBinDir+"/fixture-graph-mcp", uvToolDir+"/other-fixture/bin/fixture-graph-mcp")), "outside"},
		{"uv target is not executable", manifest.OriginUv, delegatedFS(delegatedUvFS(), fakePlain(uvEnv+"/bin/fixture-graph-mcp")), "executable"},
		{"brew keg entry links outside the keg", manifest.OriginBrew, delegatedFS(delegatedBrewFS(), fakeExec("/usr/bin/fixture-graph-mcp"), fakeLink(brewCellar+"/bin/fixture-graph-mcp", "/usr/bin/fixture-graph-mcp")), "outside"},
		{"mise which resolves outside the install", manifest.OriginMise, delegatedFS(delegatedMiseFS(), fakeExec("/usr/bin/fixture-graph-mcp"), fakeLink(miseInstal+"/bin/fixture-graph-mcp", "/usr/bin/fixture-graph-mcp")), "outside"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := newDelegatedRecorder()
			for _, c := range delegatedCases() {
				if c.origin == tc.origin {
					c.script(t, rec)
				}
			}
			got, err := (&DelegatedObtainer{Runner: rec, FS: tc.fs}).Obtain(context.Background(), delegatedRequest(tc.origin, true))
			delegatedFailure(t, got, err, DelegatedReasonObservation)
			if !strings.Contains(err.Error(), tc.match) {
				t.Fatalf("error %q does not mention %q", err, tc.match)
			}
		})
	}

	// Windows: npm shims are .cmd files beside the prefix whose text names the
	// package target; a shim naming another package is rejected.
	winFS := func(mcpText string) delegatedFakeFS {
		return delegatedFS(
			fakeDirs(npmPrefix, npmPackage),
			fakePlain(npmPackage+"/bin/cli.js"), fakePlain(npmPackage+"/bin/mcp.js"),
			fakeShim(npmPrefix+"/fixture-graph.cmd", "@ECHO off\r\nnode \"%~dp0\\node_modules\\@fixture\\graph\\bin\\cli.js\" %*\r\n"),
			fakeShim(npmPrefix+"/fixture-graph-mcp.cmd", mcpText),
		)
	}
	rec := newDelegatedRecorder()
	delegatedNpmScript(t, rec)
	req := delegatedRequest(manifest.OriginNpm, true)
	req.GOOS = "windows"
	got, err := (&DelegatedObtainer{Runner: rec, FS: winFS("@ECHO off\r\nnode \"%~dp0\\node_modules\\@fixture\\graph\\bin\\mcp.js\" %*\r\n")}).Obtain(context.Background(), req)
	if err != nil || len(got.Observation.Commands) != 2 || got.Observation.Commands[1].Path != npmPrefix+"/fixture-graph-mcp.cmd" {
		t.Fatalf("windows shims naming the package target: %+v %v", got.Observation.Commands, err)
	}
	rec = newDelegatedRecorder()
	delegatedNpmScript(t, rec)
	got, err = (&DelegatedObtainer{Runner: rec, FS: winFS("@ECHO off\r\nnode \"%~dp0\\node_modules\\other\\bin\\mcp.js\" %*\r\n")}).Obtain(context.Background(), req)
	delegatedFailure(t, got, err, DelegatedReasonObservation)
	if !strings.Contains(err.Error(), "mcp.js") {
		t.Fatalf("windows shim into another package accepted or misreported: %v", err)
	}
}

// TestDelegatedReinstallComparesCurrentManagerState (F17, IM-26): the
// reinstall decision is taken against what the manager reports now, through
// its read-only queries, not against the record alone. A record whose old
// shim still exists but whose package npm now installs elsewhere is stale; a
// package with no declared commands is still checked for presence; an
// installation that matches the record is up to date and only read-only
// queries ran; brew's observed-version drift alone still forces nothing.
func TestDelegatedReinstallComparesCurrentManagerState(t *testing.T) {
	pkg := delegatedPackage()
	npmRecorded := Observation{Origin: manifest.OriginNpm, Reference: "@fixture/graph@2.3.4", Version: "2.3.4",
		Commands: []Command{{Name: "fixture-graph", Path: npmPrefix + "/bin/fixture-graph"}, {Name: "fixture-graph-mcp", Path: npmPrefix + "/bin/fixture-graph-mcp"}}}

	// npm now reports another global prefix; the old shims survive on disk.
	const moved = "/home/fixture/.local/share/npm-moved"
	movedPkg := moved + "/lib/node_modules/@fixture/graph"
	rec := newDelegatedRecorder()
	delegatedNpmScript(t, rec)
	rec.script([]string{"npm", "prefix", "-g"}, moved+"\n")
	rec.script([]string{"npm", "ls", "-g", "--json", "--long", "--depth=0", "@fixture/graph"}, strings.ReplaceAll(delegatedSample(t, "npm-10.9.2-ls-g-long.json"), npmPrefix, moved))
	fs := delegatedFS(delegatedNpmFS(),
		fakeDirs(moved, moved+"/bin", movedPkg), fakeExec(movedPkg+"/bin/cli.js", movedPkg+"/bin/mcp.js"),
		fakeLink(moved+"/bin/fixture-graph", movedPkg+"/bin/cli.js"), fakeLink(moved+"/bin/fixture-graph-mcp", movedPkg+"/bin/mcp.js"))
	d, err := DelegatedReinstall(context.Background(), npmRecorded, pkg, manifest.OriginNpm, DelegatedProbe{Runner: rec, FS: fs, GOOS: "linux"})
	if err != nil || !d.Reinstall || !strings.Contains(d.Reason, moved) {
		t.Fatalf("moved installation reported up to date: %+v %v", d, err)
	}
	delegatedAssertNoForbiddenCall(t, rec.calls)
	for _, c := range rec.calls {
		if len(c.Argv) > 1 && c.Argv[1] == "install" {
			t.Fatalf("reinstall decision ran an install: %v", c.Argv)
		}
	}

	// No declared commands: presence is still established through the listing.
	bare := pkg
	bare.Commands = nil
	bareRecorded := Observation{Origin: manifest.OriginNpm, Reference: "@fixture/graph@2.3.4", Version: "2.3.4"}
	rec = newDelegatedRecorder()
	delegatedNpmScript(t, rec)
	rec.script([]string{"npm", "ls", "-g", "--json", "--long", "--depth=0", "@fixture/graph"}, `{"dependencies": {}}`)
	d, err = DelegatedReinstall(context.Background(), bareRecorded, bare, manifest.OriginNpm, DelegatedProbe{Runner: rec, FS: delegatedNpmFS(), GOOS: "linux"})
	if err != nil || !d.Reinstall || !strings.Contains(d.Reason, "@fixture/graph") {
		t.Fatalf("absent commandless package reported up to date: %+v %v", d, err)
	}

	// Current state matches the record: up to date.
	rec = newDelegatedRecorder()
	delegatedNpmScript(t, rec)
	if d, err := DelegatedReinstall(context.Background(), npmRecorded, pkg, manifest.OriginNpm, DelegatedProbe{Runner: rec, FS: delegatedNpmFS(), GOOS: "linux"}); err != nil || d.Reinstall {
		t.Fatalf("matching installation: %+v %v", d, err)
	}

	// brew: the observed version drifted, every path is unchanged: no reinstall.
	brewRecorded := Observation{Origin: manifest.OriginBrew, Reference: "fixture-org/tools/fixture-graph", Version: "2.3.4",
		Commands: []Command{{Name: "fixture-graph", Path: brewOpt + "/bin/fixture-graph"}, {Name: "fixture-graph-mcp", Path: brewOpt + "/bin/fixture-graph-mcp"}}}
	rec = newDelegatedRecorder()
	delegatedBrewScript(t, rec)
	rec.script([]string{"brew", "info", "--json=v2", "fixture-org/tools/fixture-graph"}, strings.ReplaceAll(delegatedSample(t, "brew-4.4.15-info-json-v2.json"), "2.3.4", "2.9.0"))
	if d, err := DelegatedReinstall(context.Background(), brewRecorded, pkg, manifest.OriginBrew, DelegatedProbe{Runner: rec, FS: delegatedBrewFS(), GOOS: "linux"}); err != nil || d.Reinstall {
		t.Fatalf("brew version drift forced reinstall: %+v %v", d, err)
	}
}
