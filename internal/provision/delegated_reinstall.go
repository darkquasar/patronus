package provision

import (
	"fmt"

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

// DelegatedReinstall compares a recorded observation with the package as now
// declared (IM-26). An unchanged origin and reference whose every declared
// export is recorded at a path that still exists skips reinstallation. A
// changed origin or reference, an unrecorded export or a missing command
// forces a new consented run. The recorded version is not consulted: for brew
// the version is an observation and a change in it alone never forces a
// reinstall; for the other managers the version is part of the reference.
func DelegatedReinstall(recorded Observation, pkg manifest.Package, origin string, fs DelegatedFS) (DelegatedReinstallDecision, error) {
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
	if fs == nil {
		fs = OSDelegatedFS{}
	}
	byName := make(map[string]string, len(recorded.Commands))
	for _, c := range recorded.Commands {
		byName[c.Name] = c.Path
	}
	for _, export := range pkg.Commands {
		path, ok := byName[export.Name]
		if !ok {
			return DelegatedReinstallDecision{Reinstall: true, Reason: fmt.Sprintf("command %s was not recorded for %s", export.Name, token)}, nil
		}
		exists, err := fs.Exists(path)
		if err != nil {
			return DelegatedReinstallDecision{}, fmt.Errorf("command %s at %s: %w", export.Name, path, err)
		}
		if !exists {
			return DelegatedReinstallDecision{Reinstall: true, Reason: fmt.Sprintf("command %s is missing at %s", export.Name, path)}, nil
		}
	}
	return DelegatedReinstallDecision{Reason: fmt.Sprintf("%s is installed via %s with every command present", token, origin)}, nil
}
