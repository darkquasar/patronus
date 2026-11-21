package provision

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"

	"github.com/darkquasar/patronus/internal/manifest"
)

// brewManager installs a Homebrew formula (optionally from a tap) and observes
// the version it reports: brew does not pin formula versions, so the version is
// an observation, never a pin (research section 9, decision 4). Sample outputs
// live under testdata/delegated/brew-*.
type brewManager struct{}

func (brewManager) reference(pkg manifest.Package) (delegatedRef, error) {
	o := pkg.From.Brew
	if err := validateDelegatedToken("brew formula", o.Formula); err != nil {
		return delegatedRef{}, err
	}
	token := o.Formula
	if o.Tap != "" {
		if err := validateDelegatedToken("brew tap", o.Tap); err != nil {
			return delegatedRef{}, err
		}
		token = o.Tap + "/" + o.Formula
	}
	return delegatedRef{Name: o.Formula, Token: token}, nil
}

// installArgv is `brew install --formula <[tap/]formula>`: formula mode so the
// token is never read as a cask; brew taps on demand, so no separate tap,
// update or upgrade call is made.
func (brewManager) installArgv(ref delegatedRef) []string {
	return []string{"brew", "install", "--formula", ref.Token}
}

// brewEnvironment is the policy every brew invocation carries (I-3): no
// Homebrew self-update before the command, no upgrade of already installed
// formulae during install, no installed-dependents check that could rebuild
// other kegs, and no analytics.
var brewEnvironment = []string{
	"HOMEBREW_NO_AUTO_UPDATE=1",
	"HOMEBREW_NO_INSTALL_UPGRADE=1",
	"HOMEBREW_NO_INSTALLED_DEPENDENTS_CHECK=1",
	"HOMEBREW_NO_ANALYTICS=1",
}

func (brewManager) env() []string { return append([]string(nil), brewEnvironment...) }

// brewFormulaReport is one formula of `brew info --json=v2` (brew 4.4): its
// full name (tap-qualified when tapped), the installed kegs and the linked one.
type brewFormulaReport struct {
	Name      string `json:"name"`
	FullName  string `json:"full_name"`
	Installed []struct {
		Version string `json:"version"`
	} `json:"installed"`
	LinkedKeg string `json:"linked_keg"`
}

// parseBrewInfo returns the observed installed version of the selected
// formula: the linked keg when one is linked, otherwise the single installed
// keg. No installed keg, several unlinked kegs or a different formula is an
// observation failure.
func parseBrewInfo(out, token string) (string, error) {
	var doc struct {
		Formulae []brewFormulaReport `json:"formulae"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		return "", fmt.Errorf("brew info: malformed JSON: %w", err)
	}
	if len(doc.Formulae) != 1 {
		return "", fmt.Errorf("brew info: expected one formula for %s, got %d", token, len(doc.Formulae))
	}
	f := doc.Formulae[0]
	if f.FullName != token && f.Name != token {
		return "", fmt.Errorf("brew info: asked for %s, got formula %s", token, f.FullName)
	}
	if len(f.Installed) == 0 {
		return "", fmt.Errorf("brew info: %s is not installed", token)
	}
	if f.LinkedKeg != "" {
		return f.LinkedKeg, nil
	}
	if len(f.Installed) > 1 {
		return "", fmt.Errorf("brew info: %s has %d unlinked kegs; cannot tell which version is current", token, len(f.Installed))
	}
	if f.Installed[0].Version == "" {
		return "", fmt.Errorf("brew info: %s reports an empty installed version", token)
	}
	return f.Installed[0].Version, nil
}

// observe reads the formula's opt prefix (`brew --prefix <formula>`, stable
// across upgrades) and its info JSON, records the observed version and
// <formula prefix>/bin/<export> for every declared export.
func (brewManager) observe(ctx context.Context, b delegatedBoundary, req ObtainRequest, ref delegatedRef) (string, []Command, error) {
	prefixArgv := []string{"brew", "--prefix", ref.Token}
	out, err := b.run(ctx, prefixArgv)
	if err != nil {
		return "", nil, err
	}
	prefix, err := delegatedAbsLine(prefixArgv, out)
	if err != nil {
		return "", nil, err
	}
	out, err = b.run(ctx, []string{"brew", "info", "--json=v2", ref.Token})
	if err != nil {
		return "", nil, err
	}
	version, err := parseBrewInfo(out, ref.Token)
	if err != nil {
		return "", nil, err
	}
	commands := make([]Command, 0, len(req.Package.Commands))
	for _, export := range req.Package.Commands {
		cmd, err := delegatedCommandPath(b, req.GOOS, manifest.OriginBrew, export.Name, prefix, prefix, filepath.Join(prefix, "bin", export.Name))
		if err != nil {
			return "", nil, err
		}
		commands = append(commands, cmd)
	}
	return version, commands, nil
}

func (brewManager) uninstallAdvisory(ref delegatedRef) []string {
	return []string{delegatedDisplay("brew", "uninstall", ref.Token)}
}
