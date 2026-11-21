package provision

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"

	"github.com/darkquasar/patronus/internal/manifest"
)

// npmManager installs a global npm package at an exact version and observes
// it through npm's own reports: the global prefix and the installed package's
// metadata (IM-13). Sample outputs live under testdata/delegated/npm-*.
type npmManager struct{}

func (npmManager) reference(pkg manifest.Package) (delegatedRef, error) {
	o := pkg.From.Npm
	if err := validateDelegatedToken("npm reference", o.Reference); err != nil {
		return delegatedRef{}, err
	}
	if !manifest.ExactVersionFor(manifest.OriginNpm, o.Version) {
		return delegatedRef{}, fmt.Errorf("npm reference %q needs an exact version, got %q", o.Reference, o.Version)
	}
	return delegatedRef{Name: o.Reference, Version: o.Version, Token: o.Reference + "@" + o.Version}, nil
}

// installArgv is `npm install -g <name@version>`: user-scope global install,
// no sudo (a system prefix fails with npm's own permission error).
func (npmManager) installArgv(ref delegatedRef) []string {
	return []string{"npm", "install", "-g", ref.Token}
}

// npmPackageReport is the installed package node of `npm ls -g --json --long
// --depth=0 <name>` (npm 10): version, the package's own bin map and its
// absolute install path under the global prefix.
type npmPackageReport struct {
	Version string            `json:"version"`
	Bin     map[string]string `json:"bin"`
	Path    string            `json:"path"`
}

// parseNpmLs extracts the selected package's report from npm's ls JSON. Any
// other shape (missing dependency, no version, no bin map) is an observation
// failure, never a partial record.
func parseNpmLs(out, name string) (npmPackageReport, error) {
	var doc struct {
		Dependencies map[string]npmPackageReport `json:"dependencies"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		return npmPackageReport{}, fmt.Errorf("npm ls: malformed JSON: %w", err)
	}
	rep, ok := doc.Dependencies[name]
	if !ok {
		return npmPackageReport{}, fmt.Errorf("npm ls: global tree does not list %s", name)
	}
	if rep.Version == "" || rep.Path == "" {
		return npmPackageReport{}, fmt.Errorf("npm ls: %s report lacks version or path: %+v", name, rep)
	}
	return rep, nil
}

// npmBinDir is where npm links global executables: <prefix>/bin on Unix and the
// prefix itself on Windows, where shims carry the .cmd suffix.
func npmBinDir(prefix, goos string) (string, string) {
	if goos == "windows" {
		return prefix, ".cmd"
	}
	return filepath.Join(prefix, "bin"), ""
}

// observe reads `npm prefix -g` and the installed package's ls report, checks
// the installed version is the pinned one and the package lives under the
// prefix, and records <bin dir>/<export> for every declared export that the
// package's own bin map names.
func (npmManager) observe(ctx context.Context, b delegatedBoundary, req ObtainRequest, ref delegatedRef) (string, []Command, error) {
	prefixArgv := []string{"npm", "prefix", "-g"}
	out, err := b.run(ctx, prefixArgv)
	if err != nil {
		return "", nil, err
	}
	prefix, err := delegatedAbsLine(prefixArgv, out)
	if err != nil {
		return "", nil, err
	}
	lsArgv := []string{"npm", "ls", "-g", "--json", "--long", "--depth=0", ref.Name}
	out, err = b.run(ctx, lsArgv)
	if err != nil {
		return "", nil, err
	}
	rep, err := parseNpmLs(out, ref.Name)
	if err != nil {
		return "", nil, err
	}
	if rep.Version != ref.Version {
		return "", nil, fmt.Errorf("npm installed %s@%s, not the pinned %s", ref.Name, rep.Version, ref.Version)
	}
	if !delegatedWithin(prefix, rep.Path) {
		return "", nil, fmt.Errorf("npm reports %s at %s, outside its global prefix %s", ref.Name, rep.Path, prefix)
	}
	binDir, suffix := npmBinDir(prefix, req.GOOS)
	commands := make([]Command, 0, len(req.Package.Commands))
	for _, export := range req.Package.Commands {
		if _, ok := rep.Bin[export.Name]; !ok {
			return "", nil, fmt.Errorf("npm package %s declares no bin %q (reported: %v)", ref.Name, export.Name, npmBinNames(rep.Bin))
		}
		cmd, err := delegatedCommandPath(b, manifest.OriginNpm, export.Name, prefix, filepath.Join(binDir, export.Name+suffix))
		if err != nil {
			return "", nil, err
		}
		commands = append(commands, cmd)
	}
	return rep.Version, commands, nil
}

func npmBinNames(bin map[string]string) []string {
	names := make([]string, 0, len(bin))
	for name := range bin {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func (npmManager) uninstallAdvisory(ref delegatedRef) []string {
	return []string{delegatedDisplay("npm", "uninstall", "-g", ref.Name)}
}
