package provision

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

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

// installArgv is `npm install -g --no-fund --no-audit --no-update-notifier
// <name@version>`: user-scope global install, no sudo (a system prefix fails
// with npm's own permission error), and no funding, audit or npm-update
// side channels during the install.
func (npmManager) installArgv(ref delegatedRef) []string {
	return []string{"npm", "install", "-g", "--no-fund", "--no-audit", "--no-update-notifier", ref.Token}
}

func (npmManager) env() []string { return nil }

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
		target, ok := rep.Bin[export.Name]
		if !ok {
			return "", nil, fmt.Errorf("npm package %s declares no bin %q (reported: %v)", ref.Name, export.Name, npmBinNames(rep.Bin))
		}
		cmd, err := npmCommandPath(b, req.GOOS, export.Name, filepath.Join(binDir, export.Name+suffix), rep.Path, target)
		if err != nil {
			return "", nil, err
		}
		commands = append(commands, cmd)
	}
	return rep.Version, commands, nil
}

// npmShimLimit bounds the bytes read from a Windows command shim.
const npmShimLimit = 64 << 10

// npmCommandPath checks that the shim npm exposes for an export belongs to the
// selected package: its reported bin map gives the package-relative target,
// and the shim must resolve (through symlinks) to exactly that executable
// inside the package directory. On Windows the shim is a .cmd text file whose
// body must name the package's bin target. A same-named shim that points into
// another package is rejected.
func npmCommandPath(b delegatedBoundary, goos, name, shim, pkgPath, target string) (Command, error) {
	targetPath := filepath.Join(pkgPath, filepath.FromSlash(target))
	if !delegatedWithin(pkgPath, targetPath) || targetPath == filepath.Clean(pkgPath) {
		return Command{}, fmt.Errorf("npm reports bin %s as %q, which escapes the package directory %s", name, target, pkgPath)
	}
	pkgInfo, err := b.fs.Stat(pkgPath)
	if err != nil {
		return Command{}, fmt.Errorf("package directory %s: %w", pkgPath, err)
	}
	if !pkgInfo.Exists || !pkgInfo.Dir {
		return Command{}, fmt.Errorf("npm package directory %s does not exist", pkgPath)
	}
	targetInfo, err := delegatedExecutable(b, goos, manifest.OriginNpm, name, targetPath)
	if err != nil {
		return Command{}, err
	}
	if !delegatedWithin(pkgInfo.Target, targetInfo.Target) {
		return Command{}, fmt.Errorf("npm bin target %s resolves to %s, outside the package directory %s", targetPath, targetInfo.Target, pkgInfo.Target)
	}
	shimInfo, err := delegatedExecutable(b, goos, manifest.OriginNpm, name, shim)
	if err != nil {
		return Command{}, err
	}
	if goos == "windows" {
		text, err := b.fs.ReadFile(shim, npmShimLimit)
		if err != nil {
			return Command{}, fmt.Errorf("command %s shim %s: %w", name, shim, err)
		}
		if !npmShimNames(string(text), targetPath) {
			return Command{}, fmt.Errorf("npm shim %s does not name the package's bin target %s", shim, targetPath)
		}
		return Command{Name: name, Path: shim}, nil
	}
	if shimInfo.Target != targetInfo.Target {
		return Command{}, fmt.Errorf("npm shim %s resolves to %s, not the package's bin target %s", shim, shimInfo.Target, targetPath)
	}
	return Command{Name: name, Path: shim}, nil
}

// npmShimNames reports whether a Windows shim body names the bin target by
// its path below the last node_modules directory (`node_modules\<pkg>\<bin>`),
// in either separator spelling.
func npmShimNames(text, targetPath string) bool {
	slash := filepath.ToSlash(targetPath)
	i := strings.LastIndex(slash, "/node_modules/")
	if i < 0 {
		return false
	}
	below := slash[i+1:]
	return strings.Contains(text, below) || strings.Contains(text, strings.ReplaceAll(below, "/", `\`))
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
