package provision

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/darkquasar/patronus/internal/manifest"
)

// miseManager installs a mise tool at an exact version and observes it through
// mise's JSON listing and path commands. It installs into mise's own store and
// never edits the user's mise configuration (`mise use` is not run). Sample
// outputs live under testdata/delegated/mise-*.
type miseManager struct{}

func (miseManager) reference(pkg manifest.Package) (delegatedRef, error) {
	o := pkg.From.Mise
	if err := validateDelegatedToken("mise reference", o.Reference); err != nil {
		return delegatedRef{}, err
	}
	if !manifest.ExactVersionFor(manifest.OriginMise, o.Version) {
		return delegatedRef{}, fmt.Errorf("mise reference %q needs an exact version, got %q", o.Reference, o.Version)
	}
	return delegatedRef{Name: o.Reference, Version: o.Version, Token: o.Reference + "@" + o.Version}, nil
}

// installArgv is `mise install <tool@version>`.
func (miseManager) installArgv(ref delegatedRef) []string {
	return []string{"mise", "install", ref.Token}
}

func (miseManager) env() []string { return nil }

// miseVersionReport is one installed version of `mise ls --json <tool>` (mise
// 2025.1): the version, its install path and whether it is installed.
type miseVersionReport struct {
	Version     string `json:"version"`
	InstallPath string `json:"install_path"`
	Installed   bool   `json:"installed"`
}

// parseMiseLs finds the pinned version of the selected tool. mise prints a
// map of tool to versions, or the bare version array when one tool is
// requested; both shapes are accepted. A missing or uninstalled version is an
// observation failure.
func parseMiseLs(out, name, version string) (miseVersionReport, error) {
	trimmed := strings.TrimSpace(out)
	var versions []miseVersionReport
	switch {
	case strings.HasPrefix(trimmed, "["):
		if err := json.Unmarshal([]byte(trimmed), &versions); err != nil {
			return miseVersionReport{}, fmt.Errorf("mise ls: malformed JSON: %w", err)
		}
	default:
		var doc map[string][]miseVersionReport
		if err := json.Unmarshal([]byte(trimmed), &doc); err != nil {
			return miseVersionReport{}, fmt.Errorf("mise ls: malformed JSON: %w", err)
		}
		var ok bool
		if versions, ok = doc[name]; !ok {
			return miseVersionReport{}, fmt.Errorf("mise ls: no tool %s", name)
		}
	}
	for _, v := range versions {
		if v.Version != version {
			continue
		}
		if !v.Installed {
			return miseVersionReport{}, fmt.Errorf("mise ls: %s@%s is listed but not installed", name, version)
		}
		if v.InstallPath == "" {
			return miseVersionReport{}, fmt.Errorf("mise ls: %s@%s reports no install path", name, version)
		}
		return v, nil
	}
	return miseVersionReport{}, fmt.Errorf("mise ls: %s@%s is not installed", name, version)
}

// observe lists the tool's installed versions, then asks `mise which --tool
// <tool@version> <export>` for each declared export and records the path after
// checking it lies under the reported install path.
func (miseManager) observe(ctx context.Context, b delegatedBoundary, req ObtainRequest, ref delegatedRef) (string, []Command, error) {
	out, err := b.run(ctx, []string{"mise", "ls", "--json", ref.Name})
	if err != nil {
		return "", nil, err
	}
	rep, err := parseMiseLs(out, ref.Name, ref.Version)
	if err != nil {
		return "", nil, err
	}
	if !filepath.IsAbs(rep.InstallPath) {
		return "", nil, fmt.Errorf("mise ls: install path %q is not absolute", rep.InstallPath)
	}
	commands := make([]Command, 0, len(req.Package.Commands))
	for _, export := range req.Package.Commands {
		whichArgv := []string{"mise", "which", "--tool", ref.Token, export.Name}
		out, err := b.run(ctx, whichArgv)
		if err != nil {
			return "", nil, err
		}
		path, err := delegatedAbsLine(whichArgv, out)
		if err != nil {
			return "", nil, err
		}
		cmd, err := delegatedCommandPath(b, req.GOOS, manifest.OriginMise, export.Name, rep.InstallPath, rep.InstallPath, path)
		if err != nil {
			return "", nil, err
		}
		commands = append(commands, cmd)
	}
	return rep.Version, commands, nil
}

func (miseManager) uninstallAdvisory(ref delegatedRef) []string {
	return []string{delegatedDisplay("mise", "uninstall", ref.Token)}
}
