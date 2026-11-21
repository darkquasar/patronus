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

// delegatedFakeFS is the injected filesystem boundary: only the listed
// absolute paths exist.
type delegatedFakeFS map[string]bool

func (f delegatedFakeFS) Exists(path string) (bool, error) { return f[path], nil }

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
	rec.script([]string{"npm", "install", "-g", "@fixture/graph@2.3.4"}, "added 1 package in 2s\n")
	rec.script([]string{"npm", "prefix", "-g"}, delegatedSample(t, "npm-10.9.2-prefix-g.txt"))
	rec.script([]string{"npm", "ls", "-g", "--json", "--long", "--depth=0", "@fixture/graph"}, delegatedSample(t, "npm-10.9.2-ls-g-long.json"))
}

const (
	uvToolDir  = "/home/fixture/.local/share/uv/tools"
	uvBinDir   = "/home/fixture/.local/bin"
	brewOpt    = "/home/linuxbrew/.linuxbrew/opt/fixture-graph"
	miseInstal = "/home/fixture/.local/share/mise/installs/fixture-graph/2.3.4"
)

// delegatedUvScript scripts the uv 0.5.11 install and observation commands.
func delegatedUvScript(t *testing.T, rec *delegatedRecorder) {
	t.Helper()
	rec.script([]string{"uv", "tool", "install", "fixture-graph==2.3.4"}, "Installed 2 executables: fixture-graph, fixture-graph-mcp\n")
	rec.script([]string{"uv", "tool", "dir"}, delegatedSample(t, "uv-0.5.11-tool-dir.txt"))
	rec.script([]string{"uv", "tool", "dir", "--bin"}, delegatedSample(t, "uv-0.5.11-tool-dir-bin.txt"))
	rec.script([]string{"uv", "tool", "list", "--show-paths"}, delegatedSample(t, "uv-0.5.11-tool-list-show-paths.txt"))
}

// delegatedBrewScript scripts the brew 4.4.15 install and observation commands.
func delegatedBrewScript(t *testing.T, rec *delegatedRecorder) {
	t.Helper()
	rec.script([]string{"brew", "install", "fixture-org/tools/fixture-graph"}, "==> Pouring fixture-graph--2.3.4.bottle.tar.gz\n")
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
		{manifest.OriginNpm, delegatedNpmScript, delegatedFakeFS{npmPrefix + "/bin/fixture-graph": true, npmPrefix + "/bin/fixture-graph-mcp": true},
			"npm install -g @fixture/graph@2.3.4", "@fixture/graph@2.3.4", "2.3.4", [2]string{npmPrefix + "/bin/fixture-graph", npmPrefix + "/bin/fixture-graph-mcp"}},
		{manifest.OriginUv, delegatedUvScript, delegatedFakeFS{uvBinDir + "/fixture-graph": true, uvBinDir + "/fixture-graph-mcp": true},
			"uv tool install fixture-graph==2.3.4", "fixture-graph==2.3.4", "2.3.4", [2]string{uvBinDir + "/fixture-graph", uvBinDir + "/fixture-graph-mcp"}},
		{manifest.OriginBrew, delegatedBrewScript, delegatedFakeFS{brewOpt + "/bin/fixture-graph": true, brewOpt + "/bin/fixture-graph-mcp": true},
			"brew install fixture-org/tools/fixture-graph", "fixture-org/tools/fixture-graph", "2.3.4", [2]string{brewOpt + "/bin/fixture-graph", brewOpt + "/bin/fixture-graph-mcp"}},
		{manifest.OriginMise, delegatedMiseScript, delegatedFakeFS{miseInstal + "/bin/fixture-graph": true, miseInstal + "/bin/fixture-graph-mcp": true},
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
	rec.errors[delegatedKey([]string{"brew", "install", "fixture-org/tools/fixture-graph"})] = errors.New("exec: brew: not found")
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
	outside := delegatedFakeFS{"/elsewhere/fixture-graph": true, "/elsewhere/fixture-graph-mcp": true}
	cases := map[string][]tamper{
		manifest.OriginNpm: {
			{name: "malformed json", argv: []string{"npm", "ls", "-g", "--json", "--long", "--depth=0", "@fixture/graph"}, out: `{"dependencies": {`, match: "malformed"},
			{name: "other version", argv: []string{"npm", "ls", "-g", "--json", "--long", "--depth=0", "@fixture/graph"}, out: strings.Replace(delegatedSample(t, "npm-10.9.2-ls-g-long.json"), `"version": "2.3.4"`, `"version": "2.3.5"`, 1), match: "2.3.5"},
			{name: "missing bin", argv: []string{"npm", "ls", "-g", "--json", "--long", "--depth=0", "@fixture/graph"}, out: strings.Replace(delegatedSample(t, "npm-10.9.2-ls-g-long.json"), `"fixture-graph-mcp": "bin/mcp.js"`, `"other": "bin/o.js"`, 1), match: "fixture-graph-mcp"},
			{name: "package outside prefix", argv: []string{"npm", "prefix", "-g"}, out: "/elsewhere\n", match: "outside"},
			{name: "relative prefix", argv: []string{"npm", "prefix", "-g"}, out: "relative/prefix\n", match: "absolute"},
			{name: "bin missing on disk", fs: delegatedFakeFS{npmPrefix + "/bin/fixture-graph": true}, match: "does not exist"},
		},
		manifest.OriginUv: {
			{name: "unrecognised line", argv: []string{"uv", "tool", "list", "--show-paths"}, out: "fixture-graph v2.3.4\n", match: "unrecognised"},
			{name: "other version", argv: []string{"uv", "tool", "list", "--show-paths"}, out: strings.Replace(delegatedSample(t, "uv-0.5.11-tool-list-show-paths.txt"), "v2.3.4", "v2.4.0", 1), match: "2.4.0"},
			{name: "not installed", argv: []string{"uv", "tool", "list", "--show-paths"}, out: "other-fixture v0.1.0 (/home/fixture/.local/share/uv/tools/other-fixture)\n- other-fixture (/home/fixture/.local/bin/other-fixture)\n", match: "not installed"},
			{name: "missing executable", argv: []string{"uv", "tool", "list", "--show-paths"}, out: "fixture-graph v2.3.4 (/home/fixture/.local/share/uv/tools/fixture-graph)\n- fixture-graph (/home/fixture/.local/bin/fixture-graph)\n", match: "fixture-graph-mcp"},
			{name: "executable outside bin dir", argv: []string{"uv", "tool", "dir", "--bin"}, out: "/elsewhere/bin\n", match: "outside"},
			{name: "environment outside tool dir", argv: []string{"uv", "tool", "dir"}, out: "/elsewhere/tools\n", match: "outside"},
			{name: "bin missing on disk", fs: delegatedFakeFS{uvBinDir + "/fixture-graph": true}, match: "does not exist"},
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
			{name: "bin missing on disk", fs: delegatedFakeFS{miseInstal + "/bin/fixture-graph": true}, match: "does not exist"},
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
	got, err := (&DelegatedObtainer{Runner: rec, FS: delegatedFakeFS{brewOpt + "/bin/fixture-graph": true, brewOpt + "/bin/fixture-graph-mcp": true}}).Obtain(context.Background(), delegatedRequest(manifest.OriginBrew, true))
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
	present := delegatedFakeFS{brewOpt + "/bin/fixture-graph": true, brewOpt + "/bin/fixture-graph-mcp": true}

	d, err := DelegatedReinstall(recorded, pkg, manifest.OriginBrew, present)
	if err != nil || d.Reinstall {
		t.Fatalf("unchanged installation: %+v %v", d, err)
	}
	drifted := recorded
	drifted.Version = "2.9.0"
	if d, err := DelegatedReinstall(drifted, pkg, manifest.OriginBrew, present); err != nil || d.Reinstall {
		t.Fatalf("brew observed-version change alone forced reinstall: %+v %v", d, err)
	}
	missing := delegatedFakeFS{brewOpt + "/bin/fixture-graph": true}
	if d, err := DelegatedReinstall(recorded, pkg, manifest.OriginBrew, missing); err != nil || !d.Reinstall || !strings.Contains(d.Reason, "fixture-graph-mcp") {
		t.Fatalf("missing command did not force reinstall: %+v %v", d, err)
	}
	unrecorded := recorded
	unrecorded.Commands = recorded.Commands[:1]
	if d, err := DelegatedReinstall(unrecorded, pkg, manifest.OriginBrew, present); err != nil || !d.Reinstall || !strings.Contains(d.Reason, "fixture-graph-mcp") {
		t.Fatalf("unrecorded export did not force reinstall: %+v %v", d, err)
	}
	retapped := pkg
	retapped.From.Brew = &manifest.BrewOrigin{Formula: "fixture-graph", Tap: "other-org/tools"}
	if d, err := DelegatedReinstall(recorded, retapped, manifest.OriginBrew, present); err != nil || !d.Reinstall || !strings.Contains(d.Reason, "other-org/tools/fixture-graph") {
		t.Fatalf("changed brew reference did not force reinstall: %+v %v", d, err)
	}
	if d, err := DelegatedReinstall(recorded, pkg, manifest.OriginMise, present); err != nil || !d.Reinstall {
		t.Fatalf("origin switch did not force reinstall: %+v %v", d, err)
	}

	npmRecorded := Observation{Origin: manifest.OriginNpm, Reference: "@fixture/graph@2.3.4", Version: "2.3.4",
		Commands: []Command{{Name: "fixture-graph", Path: npmPrefix + "/bin/fixture-graph"}, {Name: "fixture-graph-mcp", Path: npmPrefix + "/bin/fixture-graph-mcp"}}}
	npmPresent := delegatedFakeFS{npmPrefix + "/bin/fixture-graph": true, npmPrefix + "/bin/fixture-graph-mcp": true}
	if d, err := DelegatedReinstall(npmRecorded, pkg, manifest.OriginNpm, npmPresent); err != nil || d.Reinstall {
		t.Fatalf("unchanged npm installation: %+v %v", d, err)
	}
	bumped := pkg
	bumped.From.Npm = &manifest.ManagerOrigin{Reference: "@fixture/graph", Version: "2.3.5"}
	if d, err := DelegatedReinstall(npmRecorded, bumped, manifest.OriginNpm, npmPresent); err != nil || !d.Reinstall || !strings.Contains(d.Reason, "2.3.5") {
		t.Fatalf("pinned npm version bump did not force reinstall: %+v %v", d, err)
	}
	if _, err := DelegatedReinstall(npmRecorded, pkg, manifest.OriginGithub, npmPresent); err == nil {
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
