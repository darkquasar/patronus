package manifest

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/darkquasar/patronus/internal/nativepi"
	"github.com/darkquasar/patronus/internal/pins"
)

// retiredPackageFields are legacy recipe keys a package manifest may not carry
// (IM-31 "retired recipe fields" and the legacy deliver/wire grammar). The
// decoder is otherwise lenient, so these are checked by name before decoding.
var retiredPackageFields = map[string]string{
	"seed":    "the seed field is retired; packages carry no seed list",
	"scope":   "the per-repo scope marker is retired; packages are machine-wide or Pi-scoped by selection",
	"deliver": "the legacy deliver block is retired; declare origins under from",
	"wire":    "the legacy wire block is retired; MCP wiring is an mcp artifact",
}

// rejectRetiredPackageFields scans the document's top-level keys.
func rejectRetiredPackageFields(data []byte) error {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return err
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil // the typed decode reports the shape problem
	}
	root := doc.Content[0]
	for i := 0; i+1 < len(root.Content); i += 2 {
		key, val := root.Content[i], root.Content[i+1]
		if why, retired := retiredPackageFields[key.Value]; retired {
			return fmt.Errorf("retired field %q: %s", key.Value, why)
		}
		switch key.Value {
		case "usage":
			if err := scalarNode("usage", val); err != nil {
				return err
			}
		case "externalWiring":
			if val.Kind != yaml.MappingNode {
				return errors.New("externalWiring: expected a mapping with command and optional cleanup")
			}
			for j := 0; j+1 < len(val.Content); j += 2 {
				if err := scalarNode("externalWiring."+val.Content[j].Value, val.Content[j+1]); err != nil {
					return err
				}
			}
		case "uninstall":
			if val.Kind != yaml.MappingNode {
				return errors.New("uninstall: expected a mapping of origin to advisory text")
			}
			for j := 0; j+1 < len(val.Content); j += 2 {
				if err := scalarNode("uninstall."+val.Content[j].Value, val.Content[j+1]); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// scalarNode enforces the advisory shape rule with the field path in the
// message (custom unmarshalers cannot see their path).
func scalarNode(field string, n *yaml.Node) error {
	if n.Kind != yaml.ScalarNode {
		return fmt.Errorf("%s: advisory text must be a scalar string, not a list or run block (advisories are displayed, never executed)", field)
	}
	return nil
}

var otherSubstitutionPattern = regexp.MustCompile(`\{([A-Za-z_][A-Za-z0-9_-]*):`)

// checkAdvisory validates display-only text: its only substitutions are
// well-formed command-path placeholders for this package (with a declared
// export) or a required package; any other {word:...} token is rejected
// because an advisory is never an executable action.
func (p *Package) checkAdvisory(field string, text Advisory, reqs []Requirement) error {
	refs, err := FindCommandReferences(string(text))
	if err != nil {
		return fmt.Errorf("%s: %w", field, err)
	}
	for _, ref := range refs {
		switch {
		case ref.Package == p.Name:
			if ref.Export != "" && !p.HasCommand(ref.Export) {
				return fmt.Errorf("%s: %s names export %q, which the package does not declare", field, ref, ref.Export)
			}
		case requiresPackage(reqs, ref.Package):
		default:
			return fmt.Errorf("%s: %s references package %q, which is neither this package nor in requires", field, ref, ref.Package)
		}
	}
	for _, m := range otherSubstitutionPattern.FindAllStringSubmatch(string(text), -1) {
		if m[1] != "package" {
			return fmt.Errorf("%s: {%s:...} is not a value substitution; advisory text may only substitute {package:<name>:command[:<export>]} and is never executed", field, m[1])
		}
	}
	return nil
}

// validateAdvisories covers usage, external wiring and per-manager uninstall
// advisories.
func (p *Package) validateAdvisories(reqs []Requirement, declared []string) error {
	if err := p.checkAdvisory("usage", p.Usage, reqs); err != nil {
		return err
	}
	if w := p.ExternalWiring; w != nil {
		if w.Command == "" {
			return errors.New("externalWiring: command is required (the advisory shown instead of running the upstream installer)")
		}
		if err := p.checkAdvisory("externalWiring.command", w.Command, reqs); err != nil {
			return err
		}
		if err := p.checkAdvisory("externalWiring.cleanup", w.Cleanup, reqs); err != nil {
			return err
		}
	}
	for origin, text := range p.Uninstall {
		if !KnownOrigin(origin) {
			return &UnknownOriginError{Origin: origin, Where: "uninstall"}
		}
		if PlacedOrigin(origin) {
			return fmt.Errorf("uninstall: %s is a placed origin; Patronus removes placed files itself and takes no uninstall advisory", origin)
		}
		if !p.From.Has(origin) {
			return fmt.Errorf("uninstall: names undeclared origin %q (declared: %s)", origin, strings.Join(declared, ", "))
		}
		if text == "" {
			return fmt.Errorf("uninstall.%s: empty advisory", origin)
		}
		if err := p.checkAdvisory("uninstall."+origin, text, reqs); err != nil {
			return err
		}
	}
	return nil
}

// validatePins checks a generated pin set inside the manifest: shape, offline
// integrity, agreement with its origin and coverage by the declared platforms.
func (p *Package) validatePins(origin, identity string, set *pins.PinSet) error {
	if set == nil {
		return nil
	}
	if err := set.Validate(); err != nil {
		return fmt.Errorf("from.%s: %w", origin, err)
	}
	if err := pins.ValidateIntegrity(*set); err != nil {
		return fmt.Errorf("from.%s: %w", origin, err)
	}
	if set.Origin != origin {
		return fmt.Errorf("from.%s: pin set declares origin %q", origin, set.Origin)
	}
	if set.Identity != identity {
		return fmt.Errorf("from.%s: pin set identity %q does not match %q", origin, set.Identity, identity)
	}
	for _, pin := range set.Pins {
		if pin.Platform != "" && len(p.Platforms) > 0 && !anyCovers(p.Platforms, pin.Platform) {
			return fmt.Errorf("from.%s: pin for %s is outside the declared platforms (%s)", origin, pin.Platform, strings.Join(p.Platforms, ", "))
		}
	}
	return nil
}

var (
	repositoryPattern   = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	commitPattern       = regexp.MustCompile(`^[0-9a-f]{40}$`)
	exactVersionPattern = regexp.MustCompile(`^[0-9][0-9A-Za-z._+-]*$`)
	commandNamePattern  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)
	hostToolPattern     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.@/-]*$`)
)

var platformOS = map[string]bool{"linux": true, "darwin": true, "windows": true}
var platformArch = map[string]bool{"amd64": true, "arm64": true}

// ParsePlatform splits "os" or "os/arch" into its parts, validating both
// against the supported sets. arch is "" for an OS-only platform.
func ParsePlatform(platform string) (goos, goarch string, err error) {
	goos, goarch, hasArch := strings.Cut(platform, "/")
	if !platformOS[goos] {
		return "", "", fmt.Errorf("unsupported platform %q (want os or os/arch with os in linux, darwin, windows)", platform)
	}
	if hasArch && !platformArch[goarch] {
		return "", "", fmt.Errorf("unsupported platform %q (want arch in amd64, arm64)", platform)
	}
	return goos, goarch, nil
}

// PlatformCovers reports whether the declared platform (os or os/arch) covers
// the concrete os/arch host or asset platform.
func PlatformCovers(declared, platform string) bool {
	dos, darch, err := ParsePlatform(declared)
	if err != nil {
		return false
	}
	pos, parch, err := ParsePlatform(platform)
	if err != nil {
		return false
	}
	return dos == pos && (darch == "" || darch == parch)
}

// ExactVersion reports whether v is an exact, non-floating manager version:
// it starts with a digit and carries no range or wildcard operator.
func ExactVersion(v string) bool {
	return exactVersionPattern.MatchString(v) && !strings.ContainsAny(v, "*^~<>=|")
}

// Validate checks the package declaration without touching the filesystem or
// any installed bytes: header, closed origin set and per-origin fields,
// preference order, platforms, placement combinations, command exports,
// needs/suggests and family-qualified requires.
func (p *Package) Validate() error {
	if p.APIVersion != PackageAPIVersion {
		return fmt.Errorf("unexpected apiVersion %q (want %q)", p.APIVersion, PackageAPIVersion)
	}
	if p.Family == FamilyRecipe {
		return errors.New("family recipe is retired; convert this catalogue item to family: package")
	}
	if p.Family != FamilyPackage {
		return fmt.Errorf("expected family %q, got %q", FamilyPackage, p.Family)
	}
	if p.Name == "" {
		return errors.New("missing name")
	}
	if p.Version == "" {
		return errors.New("missing version")
	}
	if p.Role == "" {
		return errors.New("missing role")
	}
	if p.Description == "" {
		return errors.New("missing description")
	}
	reqs, err := p.Requirements()
	if err != nil {
		return err
	}
	declared := p.From.Declared()
	if len(declared) == 0 {
		return errors.New("from: declare at least one origin")
	}
	if err := p.From.validate(); err != nil {
		return err
	}
	if err := validateUniqueNames("platforms", p.Platforms, func(s string) error {
		_, _, err := ParsePlatform(s)
		return err
	}); err != nil {
		return err
	}
	if err := p.From.validateAssets(p.Platforms); err != nil {
		return err
	}
	if g := p.From.Github; g != nil {
		if g.Attestations != nil && g.Attestations.Declared && (g.Attestations.Repository == "" || g.Attestations.Workflow == "") {
			return errors.New("from.github.attestations: a declared attestation names the publisher repository and workflow")
		}
		if err := p.validatePins(OriginGithub, g.Repository, g.Pins); err != nil {
			return err
		}
	}
	if pt := p.From.Patronus; pt != nil {
		if err := p.validatePins(OriginPatronus, pt.Reference, pt.Pins); err != nil {
			return err
		}
	}
	if err := validateUniqueNames("prefer", p.Prefer, func(s string) error {
		if !KnownOrigin(s) {
			return &UnknownOriginError{Origin: s, Where: "prefer"}
		}
		if !p.From.Has(s) {
			return fmt.Errorf("prefer names undeclared origin %q (declared: %s)", s, strings.Join(declared, ", "))
		}
		return nil
	}); err != nil {
		return err
	}
	if err := validateUniqueNames("commands", commandNames(p.Commands), func(s string) error {
		if !commandNamePattern.MatchString(s) {
			return fmt.Errorf("invalid command export name %q", s)
		}
		return nil
	}); err != nil {
		return err
	}
	if err := p.validatePlacement(); err != nil {
		return err
	}
	if err := p.validateAdvisories(reqs, declared); err != nil {
		return err
	}
	if err := validateUniqueNames("needs", p.Needs, func(s string) error {
		if !hostToolPattern.MatchString(s) {
			return fmt.Errorf("invalid host tool %q", s)
		}
		for _, o := range declared {
			if ImpliedNeed(o) == s {
				return fmt.Errorf("needs repeats %q, which the %s origin already implies", s, o)
			}
		}
		return nil
	}); err != nil {
		return err
	}
	return validateUniqueNames("suggests", p.Suggests, func(s string) error {
		if !hostToolPattern.MatchString(s) {
			return fmt.Errorf("invalid host tool %q", s)
		}
		return nil
	})
}

func commandNames(cs []CommandExport) []string {
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = c.Name
	}
	return out
}

// validateUniqueNames applies check to every entry and rejects duplicates.
func validateUniqueNames(field string, values []string, check func(string) error) error {
	seen := make(map[string]bool, len(values))
	for _, v := range values {
		if v == "" {
			return fmt.Errorf("%s: empty entry", field)
		}
		if err := check(v); err != nil {
			return fmt.Errorf("%s: %w", field, err)
		}
		if seen[v] {
			return fmt.Errorf("%s: duplicate entry %q", field, v)
		}
		seen[v] = true
	}
	return nil
}

func (f From) validate() error {
	if f.Patronus != nil && f.Patronus.Reference == "" {
		return errors.New("from.patronus: missing reference")
	}
	if g := f.Github; g != nil {
		if !repositoryPattern.MatchString(g.Repository) {
			return fmt.Errorf("from.github: repository %q must be owner/repo", g.Repository)
		}
		release := g.Release != "" || len(g.Assets) > 0 || g.Asset != "" || g.Member != ""
		tree := g.Path != "" || g.Commit != ""
		switch {
		case release && tree:
			return errors.New("from.github: declare a release (release + assets or asset) or a repository file (path + commit), not both")
		case tree:
			if g.Path == "" || g.Commit == "" {
				return errors.New("from.github: a repository file needs both path and commit")
			}
			if !commitPattern.MatchString(g.Commit) {
				return fmt.Errorf("from.github: commit %q must be a full 40-hex commit", g.Commit)
			}
			if strings.HasPrefix(g.Path, "/") || strings.Contains(g.Path, "..") {
				return fmt.Errorf("from.github: path %q must be repository-relative", g.Path)
			}
		case release:
			if g.Release == "" {
				return errors.New("from.github: assets require a release tag")
			}
			if (len(g.Assets) == 0) == (g.Asset == "") {
				return errors.New("from.github: a release declares per-platform assets or one platform-independent asset")
			}
		default:
			return errors.New("from.github: declare a release with assets or a repository file (path + commit)")
		}
	}
	for _, m := range []struct {
		name string
		ref  *ManagerOrigin
	}{{OriginNpm, f.Npm}, {OriginUv, f.Uv}, {OriginMise, f.Mise}} {
		if m.ref == nil {
			continue
		}
		if m.ref.Reference == "" {
			return fmt.Errorf("from.%s: missing reference", m.name)
		}
		if !ExactVersion(m.ref.Version) {
			return fmt.Errorf("from.%s: reference %q needs an exact version, got %q", m.name, m.ref.Reference, m.ref.Version)
		}
	}
	if b := f.Brew; b != nil {
		if b.Formula == "" {
			return errors.New("from.brew: missing formula")
		}
		if b.Tap != "" && !repositoryPattern.MatchString(b.Tap) {
			return fmt.Errorf("from.brew: tap %q must be user/repo", b.Tap)
		}
	}
	if f.Pi != nil {
		if _, _, err := nativepi.ParseSource(f.Pi.Reference); err != nil {
			return fmt.Errorf("from.pi: %w", err)
		}
	}
	return nil
}

// validateAssets checks github per-platform asset keys against the declared
// platforms: every key is a concrete os/arch covered by the declaration, and
// every declared platform has an asset.
func (f From) validateAssets(platforms []string) error {
	if f.Github == nil || len(f.Github.Assets) == 0 {
		return nil
	}
	for key := range f.Github.Assets {
		_, arch, err := ParsePlatform(key)
		if err != nil {
			return fmt.Errorf("from.github.assets: %w", err)
		}
		if arch == "" {
			return fmt.Errorf("from.github.assets: key %q must be os/arch", key)
		}
		if f.Github.Assets[key] == "" {
			return fmt.Errorf("from.github.assets: empty asset name for %s", key)
		}
		if len(platforms) > 0 && !anyCovers(platforms, key) {
			return fmt.Errorf("from.github.assets: %s is outside the declared platforms (%s)", key, strings.Join(platforms, ", "))
		}
	}
	for _, p := range platforms {
		covered := false
		for key := range f.Github.Assets {
			if PlatformCovers(p, key) {
				covered = true
				break
			}
		}
		if !covered {
			return fmt.Errorf("from.github.assets: no asset for declared platform %s", p)
		}
	}
	return nil
}

func anyCovers(declared []string, platform string) bool {
	for _, d := range declared {
		if PlatformCovers(d, platform) {
			return true
		}
	}
	return false
}

// validatePlacement applies IM-11: placed origins need a placement mode
// (defaulted per origin), delegated-only packages declare none, and command
// exports match the mode.
func (p *Package) validatePlacement() error {
	placed := p.From.Patronus != nil || p.From.Github != nil
	if !placed {
		if p.Placement != nil {
			return errors.New("placement: only placed origins (patronus, github) declare a placement; delegated origins have none")
		}
		for _, c := range p.Commands {
			if c.Path != "" {
				return fmt.Errorf("commands: export %q carries a path, but a delegated origin's command location is manager-reported", c.Name)
			}
		}
		return nil
	}
	if p.Placement == nil {
		if p.From.Patronus != nil {
			return errors.New("placement: the patronus origin requires a placement block declaring the tree destination")
		}
		p.Placement = &Placement{}
	}
	if p.Placement.Mode == "" {
		p.Placement.Mode = PlacementBinary
		if p.From.Patronus != nil {
			p.Placement.Mode = PlacementTree
		}
	}
	switch p.Placement.Mode {
	case PlacementBinary:
		if p.From.Patronus != nil {
			return errors.New("placement: the patronus origin places a whole tree; mode binary is not supported")
		}
		if p.Placement.Destination != "" {
			return errors.New("placement: binary placement lands under the patronus bin directory and takes no destination")
		}
		if len(p.Commands) != 1 {
			return fmt.Errorf("placement: binary placement exports exactly one command, got %d", len(p.Commands))
		}
		if p.Commands[0].Path != "" {
			return fmt.Errorf("placement: binary export %q takes no path (the placed executable is the command)", p.Commands[0].Name)
		}
	case PlacementTree:
		if p.Placement.Destination == "" {
			return errors.New("placement: tree placement requires a destination")
		}
		for _, c := range p.Commands {
			if c.Path == "" || strings.HasPrefix(c.Path, "/") || strings.Contains(c.Path, "..") || strings.Contains(c.Path, "\\") {
				return fmt.Errorf("commands: tree export %q needs a destination-relative path, got %q", c.Name, c.Path)
			}
		}
	default:
		return fmt.Errorf("placement: unknown mode %q (want binary or tree)", p.Placement.Mode)
	}
	return nil
}

// FindCommandReferences returns every `{package:...}` placeholder in text, in
// order, failing on a malformed one. Other brace tokens are left alone, as the
// existing skill placeholders are.
func FindCommandReferences(text string) ([]CommandReference, error) {
	var out []CommandReference
	for i := 0; i < len(text); i++ {
		if text[i] != '{' || !strings.HasPrefix(text[i:], "{package:") {
			continue
		}
		end := strings.IndexByte(text[i:], '}')
		if end < 0 {
			return nil, fmt.Errorf("invalid command reference %q: unterminated placeholder", text[i:])
		}
		ref, err := ParseCommandReference(text[i : i+end+1])
		if err != nil {
			return nil, err
		}
		out = append(out, ref)
		i += end
	}
	return out, nil
}

// Validate checks the artifact under the install-model vocabulary: the legacy
// artifact rules for every type except mcp, family-qualified requires,
// needs/suggests, command-path placeholders and the mcp declaration.
func (a *InstallModelArtifact) Validate() error {
	if err := validateMeta(a.Meta, FamilyArtifact); err != nil {
		return err
	}
	reqs, err := a.Requirements()
	if err != nil {
		return err
	}
	if err := validateUniqueNames("needs", a.Needs, func(s string) error {
		if !hostToolPattern.MatchString(s) {
			return fmt.Errorf("invalid host tool %q", s)
		}
		return nil
	}); err != nil {
		return err
	}
	if err := validateUniqueNames("suggests", a.Suggests, func(s string) error {
		if !hostToolPattern.MatchString(s) {
			return fmt.Errorf("invalid host tool %q", s)
		}
		return nil
	}); err != nil {
		return err
	}
	if a.Type != TypeMcp {
		if a.Mcp != nil {
			return fmt.Errorf("artifact %q: an mcp block is only valid on type: mcp", a.Name)
		}
		if err := a.Artifact.Validate(); err != nil {
			return err
		}
		if a.Hook != nil {
			if err := a.validateReferences(a.Hook.Command, reqs); err != nil {
				return err
			}
		}
		return nil
	}
	if a.Description == "" {
		return errors.New("missing description")
	}
	if err := validateUniqueNames("targets", a.Targets, func(string) error { return nil }); err != nil {
		return err
	}
	if len(a.Targets) == 0 {
		return fmt.Errorf("mcp artifact %q: targets must name at least one harness", a.Name)
	}
	if a.Mcp == nil {
		return fmt.Errorf("mcp artifact %q: missing mcp block", a.Name)
	}
	return a.validateMcp(reqs)
}

func (a *InstallModelArtifact) validateMcp(reqs []Requirement) error {
	m := a.Mcp
	switch m.Transport {
	case McpHTTP:
		if m.URL == "" {
			return fmt.Errorf("mcp artifact %q: http transport requires url", a.Name)
		}
		u, err := url.Parse(m.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("mcp artifact %q: url %q must be an http(s) location", a.Name, m.URL)
		}
		if m.Command != "" || len(m.Args) > 0 || m.Runner != nil {
			return fmt.Errorf("mcp artifact %q: http transport obtains nothing and takes no command, args or runner", a.Name)
		}
		return nil
	case McpStdio:
		if m.URL != "" {
			return fmt.Errorf("mcp artifact %q: stdio transport takes no url", a.Name)
		}
		if (m.Command == "") == (m.Runner == nil) {
			return fmt.Errorf("mcp artifact %q: stdio transport needs exactly one of command or runner", a.Name)
		}
		if m.Runner != nil {
			if err := a.validateRunner(m.Runner); err != nil {
				return err
			}
		} else if err := a.validateCommand(m.Command, reqs); err != nil {
			return err
		}
		for _, arg := range m.Args {
			if arg.PerTarget != nil {
				if len(arg.PerTarget) == 0 {
					return fmt.Errorf("mcp artifact %q: empty per-harness argument", a.Name)
				}
				for harness := range arg.PerTarget {
					if !contains(a.Targets, harness) {
						return fmt.Errorf("mcp artifact %q: per-harness argument names %q, which is not a declared target (%s)", a.Name, harness, strings.Join(a.Targets, ", "))
					}
				}
				continue
			}
			if err := a.validateReferences(arg.Value, reqs); err != nil {
				return err
			}
		}
		return nil
	default:
		return fmt.Errorf("mcp artifact %q: invalid transport %q (want http or stdio)", a.Name, m.Transport)
	}
}

// validateCommand accepts a command-path placeholder for a required package or
// a bare host command declared in needs (IM-07).
func (a *InstallModelArtifact) validateCommand(command string, reqs []Requirement) error {
	if strings.HasPrefix(command, "{") {
		ref, err := ParseCommandReference(command)
		if err != nil {
			return fmt.Errorf("mcp artifact %q: %w", a.Name, err)
		}
		if !requiresPackage(reqs, ref.Package) {
			return fmt.Errorf("mcp artifact %q: command references package %q, which is not in requires", a.Name, ref.Package)
		}
		return nil
	}
	if strings.ContainsAny(command, " \t") {
		return fmt.Errorf("mcp artifact %q: command %q must be a single executable; put arguments in args", a.Name, command)
	}
	if !contains(a.Needs, command) {
		return fmt.Errorf("mcp artifact %q: host command %q must be declared in needs", a.Name, command)
	}
	return nil
}

// validateRunner applies IM-08: the runner's host tool is a declared need and
// the launched reference is pinned by exactly one of version or commit.
func (a *InstallModelArtifact) validateRunner(r *McpRunner) error {
	if r.Tool == "" || r.Reference == "" {
		return fmt.Errorf("mcp artifact %q: runner needs tool and reference", a.Name)
	}
	if !contains(a.Needs, r.Tool) {
		return fmt.Errorf("mcp artifact %q: runner tool %q must be declared in needs", a.Name, r.Tool)
	}
	switch {
	case r.Version != "" && r.Commit != "":
		return fmt.Errorf("mcp artifact %q: runner reference %q pins version and commit; declare one", a.Name, r.Reference)
	case r.Version != "":
		if !ExactVersion(r.Version) {
			return fmt.Errorf("mcp artifact %q: runner reference %q has floating version %q; pin an exact version", a.Name, r.Reference, r.Version)
		}
	case r.Commit != "":
		if !commitPattern.MatchString(r.Commit) {
			return fmt.Errorf("mcp artifact %q: runner reference %q commit %q must be a full 40-hex commit", a.Name, r.Reference, r.Commit)
		}
	default:
		return fmt.Errorf("mcp artifact %q: runner reference %q is unpinned; declare an exact version or commit", a.Name, r.Reference)
	}
	return nil
}

// validateReferences checks every command-path placeholder in text against the
// artifact's requires.
func (a *InstallModelArtifact) validateReferences(text string, reqs []Requirement) error {
	refs, err := FindCommandReferences(text)
	if err != nil {
		return fmt.Errorf("artifact %q: %w", a.Name, err)
	}
	for _, ref := range refs {
		if !requiresPackage(reqs, ref.Package) {
			return fmt.Errorf("artifact %q: %s references package %q, which is not in requires", a.Name, ref, ref.Package)
		}
	}
	return nil
}

func requiresPackage(reqs []Requirement, name string) bool {
	for _, r := range reqs {
		if r.Family == FamilyPackage && r.Name == name {
			return true
		}
	}
	return false
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
