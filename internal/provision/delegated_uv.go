package provision

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/darkquasar/patronus/internal/manifest"
)

// uvManager installs a uv tool at an exact version and observes it through
// uv's tool directory and tool listing. Sample outputs live under
// testdata/delegated/uv-*.
type uvManager struct{}

func (uvManager) reference(pkg manifest.Package) (delegatedRef, error) {
	o := pkg.From.Uv
	if err := validateDelegatedToken("uv reference", o.Reference); err != nil {
		return delegatedRef{}, err
	}
	if !manifest.ExactVersionFor(manifest.OriginUv, o.Version) {
		return delegatedRef{}, fmt.Errorf("uv reference %q needs an exact version, got %q", o.Reference, o.Version)
	}
	return delegatedRef{Name: o.Reference, Version: o.Version, Token: o.Reference + "==" + o.Version}, nil
}

// installArgv is `uv tool install --no-python-downloads <name==version>`: uv
// may use an interpreter already on the host but never fetches one (I-3).
func (uvManager) installArgv(ref delegatedRef) []string {
	return []string{"uv", "tool", "install", "--no-python-downloads", ref.Token}
}

func (uvManager) env() []string { return nil }

// uvToolReport is one tool of `uv tool list --show-paths` (uv 0.5): the tool
// line `<name> v<version> (<environment dir>)` followed by one `- <command>
// (<path>)` line per installed executable.
type uvToolReport struct {
	Name        string
	Version     string
	Environment string
	Executables map[string]string
}

var (
	uvToolLine = regexp.MustCompile(`^(\S+) v(\S+) \((.+)\)$`)
	uvExecLine = regexp.MustCompile(`^- (\S+) \((.+)\)$`)
)

// normalizeUvName applies the PEP 503 name normalisation uv prints: lowercase
// with runs of `-`, `_` and `.` collapsed to one dash.
func normalizeUvName(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		if r == '-' || r == '_' || r == '.' {
			dash = true
			continue
		}
		if dash && b.Len() > 0 {
			b.WriteByte('-')
		}
		dash = false
		b.WriteRune(r)
	}
	return b.String()
}

// parseUvToolList finds the selected tool in the listing. A malformed line, a
// missing tool or a tool without executables is an observation failure.
func parseUvToolList(out, name string) (uvToolReport, error) {
	want := normalizeUvName(name)
	var current *uvToolReport
	var found *uvToolReport
	for _, raw := range strings.Split(out, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if m := uvToolLine.FindStringSubmatch(line); m != nil {
			rep := uvToolReport{Name: m[1], Version: m[2], Environment: m[3], Executables: map[string]string{}}
			current = &rep
			if normalizeUvName(m[1]) == want {
				if found != nil {
					return uvToolReport{}, fmt.Errorf("uv tool list: %s is listed twice", name)
				}
				found = current
			}
			continue
		}
		if m := uvExecLine.FindStringSubmatch(line); m != nil && current != nil {
			current.Executables[m[1]] = m[2]
			continue
		}
		return uvToolReport{}, fmt.Errorf("uv tool list: unrecognised line %q", line)
	}
	if found == nil {
		return uvToolReport{}, fmt.Errorf("uv tool list: %s is not installed as a tool", name)
	}
	if len(found.Executables) == 0 {
		return uvToolReport{}, fmt.Errorf("uv tool list: %s installs no executables", name)
	}
	return *found, nil
}

// observe reads uv's tool directory and bin directory, lists tools with their
// paths, and records the listed path of every declared export after checking
// the tool environment lies under the tool directory, each listed executable
// under the bin directory, and each executable resolves into the tool's own
// environment.
func (uvManager) observe(ctx context.Context, b delegatedBoundary, req ObtainRequest, ref delegatedRef) (string, []Command, error) {
	dirArgv := []string{"uv", "tool", "dir"}
	out, err := b.run(ctx, dirArgv)
	if err != nil {
		return "", nil, err
	}
	toolDir, err := delegatedAbsLine(dirArgv, out)
	if err != nil {
		return "", nil, err
	}
	binArgv := []string{"uv", "tool", "dir", "--bin"}
	out, err = b.run(ctx, binArgv)
	if err != nil {
		return "", nil, err
	}
	binDir, err := delegatedAbsLine(binArgv, out)
	if err != nil {
		return "", nil, err
	}
	out, err = b.run(ctx, []string{"uv", "tool", "list", "--show-paths"})
	if err != nil {
		return "", nil, err
	}
	rep, err := parseUvToolList(out, ref.Name)
	if err != nil {
		return "", nil, err
	}
	if rep.Version != ref.Version {
		return "", nil, fmt.Errorf("uv installed %s %s, not the pinned %s", ref.Name, rep.Version, ref.Version)
	}
	if !delegatedWithin(toolDir, rep.Environment) {
		return "", nil, fmt.Errorf("uv reports %s at %s, outside its tool directory %s", ref.Name, rep.Environment, toolDir)
	}
	commands := make([]Command, 0, len(req.Package.Commands))
	for _, export := range req.Package.Commands {
		path, ok := rep.Executables[export.Name]
		if !ok {
			return "", nil, fmt.Errorf("uv tool %s installs no executable %q (listed: %s)", ref.Name, export.Name, strings.Join(sortedKeys(rep.Executables), ", "))
		}
		cmd, err := delegatedCommandPath(b, req.GOOS, manifest.OriginUv, export.Name, binDir, rep.Environment, path)
		if err != nil {
			return "", nil, err
		}
		commands = append(commands, cmd)
	}
	return rep.Version, commands, nil
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func (uvManager) uninstallAdvisory(ref delegatedRef) []string {
	return []string{delegatedDisplay("uv", "tool", "uninstall", ref.Name)}
}
