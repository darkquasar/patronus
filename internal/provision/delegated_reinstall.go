package provision

import (
	"context"
	"fmt"
	"os"
	"runtime"

	"github.com/darkquasar/patronus/internal/manifest"
)

// DelegatedReinstallDecision is the pure answer to "must this installed
// delegated package be obtained again?". Reason is display text for the plan.
type DelegatedReinstallDecision struct {
	Reinstall bool
	Reason    string
}

// DelegatedReference returns the manager reference the package currently
// declares for a delegated origin, in the form the adapter would execute and
// record (npm name@version, uv name==version, brew [tap/]formula, mise
// tool@version). It runs nothing.
func DelegatedReference(pkg manifest.Package, origin string) (string, error) {
	m, ok := delegatedManagers[origin]
	if !ok {
		return "", fmt.Errorf("%q is not a delegated manager origin", origin)
	}
	if !pkg.From.Has(origin) {
		return "", fmt.Errorf("package %s does not declare origin %s", pkg.Name, origin)
	}
	ref, err := m.reference(pkg)
	if err != nil {
		return "", err
	}
	return ref.Token, nil
}

// DelegatedProbe is the read-only host access DelegatedReinstall uses to
// observe the current installation: the manager's own listing and path
// queries through Runner (never an install) and the filesystem through FS.
// Nil values use the OS; GOOS "" means the running host.
type DelegatedProbe struct {
	Runner DelegatedRunner
	FS     DelegatedFS
	GOOS   string
}

// DelegatedReinstall compares a recorded observation with the package as now
// declared and with the installation the manager currently reports (IM-26).
// A changed origin or reference forces a new consented run without any
// query. Otherwise the manager's read-only queries establish the current
// version and command locations: a package that is no longer installed, one
// whose exports moved, or an export the record lacks forces a new consented
// run; an unchanged installation skips it. A package with no declared
// commands is still checked for presence through the manager listing. The
// recorded version is not consulted: for brew the version is an observation
// and a change in it alone never forces a reinstall; for the other managers
// the version is part of the reference and the observation enforces it.
func DelegatedReinstall(ctx context.Context, recorded Observation, pkg manifest.Package, origin string, probe DelegatedProbe) (DelegatedReinstallDecision, error) {
	token, err := DelegatedReference(pkg, origin)
	if err != nil {
		return DelegatedReinstallDecision{}, err
	}
	if recorded.Origin != origin {
		return DelegatedReinstallDecision{Reinstall: true, Reason: fmt.Sprintf("origin changes from %s to %s", recorded.Origin, origin)}, nil
	}
	if recorded.Reference != token {
		return DelegatedReinstallDecision{Reinstall: true, Reason: fmt.Sprintf("reference changes from %s to %s", recorded.Reference, token)}, nil
	}
	fs := probe.FS
	if fs == nil {
		fs = OSDelegatedFS{}
	}
	runner := probe.Runner
	if runner == nil {
		runner = OSDelegatedRunner{}
	}
	goos := probe.GOOS
	if goos == "" {
		goos = runtime.GOOS
	}
	m := delegatedManagers[origin] // DelegatedReference proved the origin is delegated
	ref, err := m.reference(pkg)
	if err != nil {
		return DelegatedReinstallDecision{}, err
	}
	b := delegatedBoundary{runner: runner, fs: fs}
	if policy := m.env(); len(policy) > 0 {
		b.env = append(os.Environ(), policy...)
	}
	// Read-only observation of the current installation: the manager's own
	// listing establishes presence (and, for every manager but brew, the exact
	// version); its reported command locations are then compared with the
	// record. No install, update or uninstall runs here.
	_, current, err := m.observe(ctx, b, ObtainRequest{Package: pkg, Selection: Selection{Origin: origin}, GOOS: goos}, ref)
	if err != nil {
		return DelegatedReinstallDecision{Reinstall: true, Reason: fmt.Sprintf("%s is not currently installed via %s as recorded: %v", token, origin, err)}, nil
	}
	recordedPath := make(map[string]string, len(recorded.Commands))
	for _, c := range recorded.Commands {
		recordedPath[c.Name] = c.Path
	}
	for _, c := range current {
		was, ok := recordedPath[c.Name]
		if !ok {
			return DelegatedReinstallDecision{Reinstall: true, Reason: fmt.Sprintf("command %s was not recorded for %s", c.Name, token)}, nil
		}
		if was != c.Path {
			return DelegatedReinstallDecision{Reinstall: true, Reason: fmt.Sprintf("command %s moved from %s to %s", c.Name, was, c.Path)}, nil
		}
	}
	return DelegatedReinstallDecision{Reason: fmt.Sprintf("%s is installed via %s with every command where it was recorded", token, origin)}, nil
}
