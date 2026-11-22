package manifest

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/darkquasar/patronus/internal/pins"
)

// This file defines the install-model vocabulary (spec section 3, IM-01–IM-11,
// IM-20–IM-25): packages obtain machine content through a closed origin set,
// artifacts gain the mcp type, and requires edges are family-qualified. The
// decoders here are standalone: nothing registers them with the legacy loaders
// until the hard-cut integration task. They parse and validate only.

// PackageAPIVersion is the schema version of a package manifest. v2
// artifact/profile/plugin documents remain accepted when they use the new
// vocabulary.
const PackageAPIVersion = "patronus/v4"

// FamilyPackage is the installable family that obtains content for the machine
// outside harness configuration. It replaces the retired recipe family.
const FamilyPackage Family = "package"

// TypeMcp is the artifact type describing one MCP server entry (IM-05). It is
// recognised by the install-model artifact validator only; the legacy artifact
// grammar keeps rejecting it until the hard cut.
const TypeMcp ArtifactType = "mcp"

// Origin names form the closed first-release set (spec section 3, I-1).
const (
	OriginPatronus = "patronus"
	OriginGithub   = "github"
	OriginNpm      = "npm"
	OriginUv       = "uv"
	OriginBrew     = "brew"
	OriginMise     = "mise"
	OriginPi       = "pi"
)

// originNames is the closed origin set in canonical order: placed origins
// first, then delegated managers. It is read-only policy; OriginList hands
// out copies so no caller can change the enumeration process-wide.
var originNames = []string{OriginPatronus, OriginGithub, OriginNpm, OriginUv, OriginBrew, OriginMise, OriginPi}

// OriginList returns the closed origin set in canonical order (a copy).
func OriginList() []string { return append([]string(nil), originNames...) }

var knownOrigins = map[string]bool{
	OriginPatronus: true, OriginGithub: true, OriginNpm: true, OriginUv: true,
	OriginBrew: true, OriginMise: true, OriginPi: true,
}

// KnownOrigin reports whether name is in the closed origin set.
func KnownOrigin(name string) bool { return knownOrigins[name] }

// PlacedOrigin reports whether Patronus itself obtains, verifies and places the
// bytes for this origin. Every other known origin is delegated to a manager.
func PlacedOrigin(name string) bool { return name == OriginPatronus || name == OriginGithub }

// ImpliedNeed returns the host tool an origin implies (IM-22), or "" for placed
// origins, which need no host tool.
func ImpliedNeed(origin string) string {
	switch origin {
	case OriginNpm, OriginUv, OriginBrew, OriginMise, OriginPi:
		return origin
	}
	return ""
}

// AttestationTool is the GitHub CLI an attestation declaration implies
// (IM-18, IM-22): a need when the requirement is required, a suggestion when
// it is optional. Patronus never installs, updates or authenticates it.
const AttestationTool = "gh"

// Placement modes for placed origins (IM-11).
const (
	PlacementBinary = "binary"
	PlacementTree   = "tree"
)

// Package is a catalogue item that produces something for the machine outside
// harness configuration (spec section 3). It is never translated per harness.
type Package struct {
	Meta     `yaml:",inline" json:",inline"`
	Summary  string `yaml:"summary,omitempty" json:"summary,omitempty"`
	Upstream string `yaml:"upstream,omitempty" json:"upstream,omitempty"`
	License  string `yaml:"license,omitempty" json:"license,omitempty"`

	// From declares every supported origin with only the fields that origin
	// needs (IM-10). Prefer is the author's origin preference order; every entry
	// must be declared in From. Platforms is the author's support statement,
	// "os" or "os/arch" entries; empty means every supported platform.
	From      From     `yaml:"from" json:"from"`
	Prefer    []string `yaml:"prefer,omitempty" json:"prefer,omitempty"`
	Platforms []string `yaml:"platforms,omitempty" json:"platforms,omitempty"`

	// Placement applies to placed origins only. Its mode defaults to binary for
	// github and to tree for patronus, which also requires the block for its
	// destination; delegated-only packages declare none.
	Placement *Placement `yaml:"placement,omitempty" json:"placement,omitempty"`

	// Commands are the package's exported executables in declaration order; the
	// first is the default `{package:<name>:command}` export. Names are unique.
	Commands []CommandExport `yaml:"commands,omitempty" json:"commands,omitempty"`

	// Needs are host tools that must be present; Suggests are advisory (IM-21).
	// Implied needs of declared origins are not repeated here (IM-22).
	Needs    []string `yaml:"needs,omitempty" json:"needs,omitempty"`
	Suggests []string `yaml:"suggests,omitempty" json:"suggests,omitempty"`

	// Usage is display-only text shown after install (IM-12): typically the
	// command that starts a server the user runs themselves. It is never
	// executed. ExternalWiring is the self-wiring escape hatch (IM-09), shown as
	// advisory and never run unprompted. Uninstall carries per-manager uninstall
	// advisories keyed by delegated origin (IM-14); absent entries fall back to
	// the manager's default advisory at display time.
	Usage          Advisory            `yaml:"usage,omitempty" json:"usage,omitempty"`
	ExternalWiring *ExternalWiring     `yaml:"externalWiring,omitempty" json:"externalWiring,omitempty"`
	Uninstall      map[string]Advisory `yaml:"uninstall,omitempty" json:"uninstall,omitempty"`
}

// Advisory is display-only text. It decodes only from a scalar: an argv list
// or a run block is rejected so an advisory can never be mistaken for an
// executable action. Its only substitutions are command-path placeholders.
type Advisory string

// UnmarshalYAML rejects non-scalar advisory shapes.
func (a *Advisory) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind != yaml.ScalarNode {
		return fmt.Errorf("advisory text must be a scalar string, got yaml kind %d (advisories are displayed, never executed)", value.Kind)
	}
	*a = Advisory(value.Value)
	return nil
}

// ExternalWiring declares that the upstream registers its own MCP entry.
// Command is shown as advisory; Cleanup is the manual cleanup reported on
// removal. Neither is executed by Patronus.
type ExternalWiring struct {
	Command Advisory `yaml:"command" json:"command"`
	Cleanup Advisory `yaml:"cleanup,omitempty" json:"cleanup,omitempty"`
}

// catalogNamePattern is the one catalogue-name grammar: lowercase, digits,
// `_`, `.` and `-`, starting with a letter or digit. It is the grammar the
// reference syntax (family:name[:origin], {package:name:command}) can address
// without ambiguity; every current catalogue name already satisfies it.
var catalogNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]*$`)

// ValidCatalogName reports whether name is addressable by the reference grammar.
func ValidCatalogName(name string) bool { return catalogNamePattern.MatchString(name) }

// Header returns the package's shared identity header (implements Installable).
func (p *Package) Header() Meta { return p.Meta }

// DefaultCommand returns the name of the default command export, or "" when the
// package exports no command.
func (p *Package) DefaultCommand() string {
	if len(p.Commands) == 0 {
		return ""
	}
	return p.Commands[0].Name
}

// HasCommand reports whether the package declares the named command export.
func (p *Package) HasCommand(name string) bool {
	for _, c := range p.Commands {
		if c.Name == name {
			return true
		}
	}
	return false
}

// CommandExport is one executable a package provides. Path is the
// destination-relative member for tree placement; binary placement and
// delegated origins leave it empty (the placed executable, or the
// manager-reported location, is recorded at install time).
type CommandExport struct {
	Name string `yaml:"name" json:"name"`
	Path string `yaml:"path,omitempty" json:"path,omitempty"`
}

// Placement is how much of a placed origin's content lands and where (IM-11).
type Placement struct {
	Mode        string `yaml:"mode" json:"mode"`                                   // binary | tree
	Destination string `yaml:"destination,omitempty" json:"destination,omitempty"` // tree only
}

var placementFields = map[string]bool{"mode": true, "destination": true}

type placementAlias Placement

// UnmarshalYAML rejects unsupported placement keys.
func (p *Placement) UnmarshalYAML(value *yaml.Node) error {
	if err := closedMappingNode("placement", value, placementFields); err != nil {
		return err
	}
	var a placementAlias
	if err := value.Decode(&a); err != nil {
		return err
	}
	*p = Placement(a)
	return nil
}

// UnmarshalJSON rejects unsupported placement keys.
func (p *Placement) UnmarshalJSON(data []byte) error {
	if err := closedJSONObject("placement", data, placementFields); err != nil {
		return err
	}
	var a placementAlias
	if err := json.Unmarshal(data, &a); err != nil {
		return err
	}
	*p = Placement(a)
	return nil
}

// UnsupportedFieldError names a key outside a closed declaration block. The
// decoders are otherwise lenient, so closed blocks check their raw keys in
// both formats: a field that looks like a pin or a selector must never be
// discarded silently before validation (IM-10).
type UnsupportedFieldError struct {
	Block   string
	Field   string
	Allowed []string
}

func (e *UnsupportedFieldError) Error() string {
	return fmt.Sprintf("%s: unsupported field %q (supported: %s)", e.Block, e.Field, strings.Join(e.Allowed, ", "))
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// closedMappingNode checks a YAML mapping's keys against an allowed set.
func closedMappingNode(block string, n *yaml.Node, allowed map[string]bool) error {
	if n.Kind != yaml.MappingNode {
		return fmt.Errorf("%s: expected a mapping", block)
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if key := n.Content[i].Value; !allowed[key] {
			return &UnsupportedFieldError{Block: block, Field: key, Allowed: sortedKeys(allowed)}
		}
	}
	return nil
}

// closedJSONObject checks a JSON object's keys against an allowed set.
func closedJSONObject(block string, data []byte, allowed map[string]bool) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return fmt.Errorf("%s: expected an object: %w", block, err)
	}
	for key := range raw {
		if !allowed[key] {
			return &UnsupportedFieldError{Block: block, Field: key, Allowed: sortedKeys(allowed)}
		}
	}
	return nil
}

// From is the per-origin declaration block. Each origin is present when
// declared; its YAML decoder rejects an origin outside the closed set so an
// undeclared origin never decodes silently as an ignored field.
type From struct {
	Patronus *PatronusOrigin `yaml:"patronus,omitempty" json:"patronus,omitempty"`
	Github   *GithubOrigin   `yaml:"github,omitempty" json:"github,omitempty"`
	Npm      *ManagerOrigin  `yaml:"npm,omitempty" json:"npm,omitempty"`
	Uv       *ManagerOrigin  `yaml:"uv,omitempty" json:"uv,omitempty"`
	Brew     *BrewOrigin     `yaml:"brew,omitempty" json:"brew,omitempty"`
	Mise     *ManagerOrigin  `yaml:"mise,omitempty" json:"mise,omitempty"`
	Pi       *PiOrigin       `yaml:"pi,omitempty" json:"pi,omitempty"`
}

// originFields is the closed field set of each origin block (IM-10: each
// origin carries only the fields that origin needs).
var originFields = map[string]map[string]bool{
	OriginPatronus: {"reference": true, "pins": true},
	OriginGithub:   {"repository": true, "release": true, "assets": true, "asset": true, "member": true, "members": true, "path": true, "commit": true, "attestations": true, "pins": true},
	OriginNpm:      {"reference": true, "version": true},
	OriginUv:       {"reference": true, "version": true},
	OriginBrew:     {"formula": true, "tap": true},
	OriginMise:     {"reference": true, "version": true},
	OriginPi:       {"reference": true},
}

// fromAlias decodes with the default struct rules; the From decoders wrap it
// with the closed-set origin and field checks.
type fromAlias From

// UnmarshalYAML implements yaml.Unmarshaler, rejecting unknown origin keys and
// unsupported fields inside each origin block.
func (f *From) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind != yaml.MappingNode {
		return errors.New("from: expected a mapping of origin declarations")
	}
	for i := 0; i+1 < len(value.Content); i += 2 {
		key := value.Content[i].Value
		if !KnownOrigin(key) {
			return &UnknownOriginError{Origin: key, Where: "from"}
		}
		if err := closedMappingNode("from."+key, value.Content[i+1], originFields[key]); err != nil {
			return err
		}
	}
	var a fromAlias
	if err := value.Decode(&a); err != nil {
		return err
	}
	*f = From(a)
	return nil
}

// UnmarshalJSON mirrors UnmarshalYAML for JSON documents (the discovery index).
func (f *From) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return fmt.Errorf("from: expected an object of origin declarations: %w", err)
	}
	for _, key := range sortedRawKeys(raw) {
		if !KnownOrigin(key) {
			return &UnknownOriginError{Origin: key, Where: "from"}
		}
		if err := closedJSONObject("from."+key, raw[key], originFields[key]); err != nil {
			return err
		}
	}
	var a fromAlias
	if err := json.Unmarshal(data, &a); err != nil {
		return err
	}
	*f = From(a)
	return nil
}

func sortedRawKeys(m map[string]json.RawMessage) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

type packageAlias Package

// UnmarshalJSON rejects the retired top-level recipe keys in JSON documents,
// matching the YAML pre-decode scan.
func (p *Package) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	for _, key := range sortedRawKeys(raw) {
		if why, retired := retiredPackageFields[key]; retired {
			return fmt.Errorf("retired field %q: %s", key, why)
		}
	}
	var a packageAlias
	if err := json.Unmarshal(data, &a); err != nil {
		return err
	}
	*p = Package(a)
	return nil
}

// Declared returns the declared origin names in canonical order.
func (f From) Declared() []string {
	var out []string
	for _, name := range originNames {
		if f.Has(name) {
			out = append(out, name)
		}
	}
	return out
}

// Has reports whether the named origin is declared.
func (f From) Has(name string) bool {
	switch name {
	case OriginPatronus:
		return f.Patronus != nil
	case OriginGithub:
		return f.Github != nil
	case OriginNpm:
		return f.Npm != nil
	case OriginUv:
		return f.Uv != nil
	case OriginBrew:
		return f.Brew != nil
	case OriginMise:
		return f.Mise != nil
	case OriginPi:
		return f.Pi != nil
	}
	return false
}

// PatronusOrigin obtains a published catalogue tarball; its pin is the tarball
// digest, generated by the catalogue build (IM-16).
type PatronusOrigin struct {
	Reference string       `yaml:"reference" json:"reference"` // published package name/version key
	Pins      *pins.PinSet `yaml:"pins,omitempty" json:"pins,omitempty"`
}

// GithubOrigin obtains a release asset per platform, a single
// platform-independent asset, or one file in the repository tree at a commit.
type GithubOrigin struct {
	Repository string            `yaml:"repository" json:"repository"`               // owner/repo
	Release    string            `yaml:"release,omitempty" json:"release,omitempty"` // release tag
	Assets     map[string]string `yaml:"assets,omitempty" json:"assets,omitempty"`   // platform -> asset name
	Asset      string            `yaml:"asset,omitempty" json:"asset,omitempty"`     // platform-independent asset name
	Member     string            `yaml:"member,omitempty" json:"member,omitempty"`   // archive member to extract (shared default)
	Members    map[string]string `yaml:"members,omitempty" json:"members,omitempty"` // platform -> exact member, overriding Member per asset
	Path       string            `yaml:"path,omitempty" json:"path,omitempty"`       // file in the repository tree
	Commit     string            `yaml:"commit,omitempty" json:"commit,omitempty"`   // commit the file is taken at

	// Attestations is the author's declaration that the publisher ships
	// artifact attestations (IM-18): the identity they must bind to and the
	// requirement (required or optional, omitted meaning optional). Patronus
	// verifies nothing in-process; the GitHub CLI (AttestationTool) does, as
	// a host need the declaration implies. Pins is the generated pin set with
	// its integrity mark (IM-16); hand edits fail validation offline.
	Attestations *pins.AttestationDeclaration `yaml:"attestations,omitempty" json:"attestations,omitempty"`
	Pins         *pins.PinSet                 `yaml:"pins,omitempty" json:"pins,omitempty"`
}

// AttestationRequirement is the effective attestation requirement of a
// declared attestation (pins.RequirementRequired or pins.RequirementOptional,
// an omitted value reading as optional), or "" when the origin declares none.
func (g *GithubOrigin) AttestationRequirement() string {
	if g == nil || g.Attestations == nil || !g.Attestations.Declared {
		return ""
	}
	return g.Attestations.EffectiveRequirement()
}

// MemberFor returns the archive member to extract for a platform: the exact
// per-asset member when declared, otherwise the shared default ("" when the
// download is the file itself).
func (g *GithubOrigin) MemberFor(platform string) string {
	if m, ok := g.Members[platform]; ok {
		return m
	}
	return g.Member
}

// ManagerOrigin is a delegated manager reference with an exact version
// (npm, uv, mise).
type ManagerOrigin struct {
	Reference string `yaml:"reference" json:"reference"`
	Version   string `yaml:"version" json:"version"`
}

// BrewOrigin is a Homebrew formula, optionally from a tap. The installed version
// is an observation, never a pin (research section 9, decision 4).
type BrewOrigin struct {
	Formula string `yaml:"formula" json:"formula"`
	Tap     string `yaml:"tap,omitempty" json:"tap,omitempty"`
}

// PiOrigin is a native Pi package reference (npm:name@version).
type PiOrigin struct {
	Reference string `yaml:"reference" json:"reference"`
}

// UnknownOriginError names an origin outside the closed set and where it was
// written.
type UnknownOriginError struct {
	Origin string
	Where  string
}

func (e *UnknownOriginError) Error() string {
	return fmt.Sprintf("%s: unknown origin %q (known: %s)", e.Where, e.Origin, strings.Join(originNames, ", "))
}

// Requirement is a parsed family-qualified requires reference (IM-20). Origin
// is the optional installer segment, legal for packages only.
type Requirement struct {
	Family Family
	Name   string
	Origin string
}

// String renders the canonical reference text.
func (r Requirement) String() string {
	s := string(r.Family) + ":" + r.Name
	if r.Origin != "" {
		s += ":" + r.Origin
	}
	return s
}

// InvalidRequirementError reports a requires reference that is not
// family-qualified or carries an invalid installer segment.
type InvalidRequirementError struct {
	Text   string
	Reason string
}

func (e *InvalidRequirementError) Error() string {
	return fmt.Sprintf("invalid requires reference %q: %s", e.Text, e.Reason)
}

// ParseRequirement parses "family:name" or "package:name:origin".
func ParseRequirement(text string) (Requirement, error) {
	parts := strings.Split(text, ":")
	if len(parts) < 2 || len(parts) > 3 {
		return Requirement{}, &InvalidRequirementError{Text: text, Reason: "want artifact:<name>, package:<name> or package:<name>:<origin>"}
	}
	family := Family(parts[0])
	if family != FamilyArtifact && family != FamilyPackage {
		return Requirement{}, &InvalidRequirementError{Text: text, Reason: fmt.Sprintf("unknown family %q (want artifact or package)", parts[0])}
	}
	name := parts[1]
	if name == "" {
		return Requirement{}, &InvalidRequirementError{Text: text, Reason: "missing item name"}
	}
	if !ValidCatalogName(name) {
		return Requirement{}, &InvalidRequirementError{Text: text, Reason: fmt.Sprintf("item name %q is not a valid catalogue name", name)}
	}
	r := Requirement{Family: family, Name: name}
	if len(parts) == 3 {
		if family != FamilyPackage {
			return Requirement{}, &InvalidRequirementError{Text: text, Reason: "only a package reference may name an installer"}
		}
		if parts[2] == "" || !KnownOrigin(parts[2]) {
			return Requirement{}, &InvalidRequirementError{Text: text, Reason: fmt.Sprintf("unknown origin %q (known: %s)", parts[2], strings.Join(originNames, ", "))}
		}
		r.Origin = parts[2]
	}
	return r, nil
}

// CommandReference is a parsed `{package:<name>:command}` or
// `{package:<name>:command:<export>}` placeholder. Export is "" for the
// package's default command.
type CommandReference struct {
	Package string
	Export  string
}

// String renders the placeholder text.
func (c CommandReference) String() string {
	if c.Export == "" {
		return "{package:" + c.Package + ":command}"
	}
	return "{package:" + c.Package + ":command:" + c.Export + "}"
}

var commandReferencePattern = regexp.MustCompile(`^\{package:([a-z0-9][a-z0-9_.-]*):command(?::([^:{}\s]+))?\}$`)

// ParseCommandReference parses one whole placeholder token.
func ParseCommandReference(text string) (CommandReference, error) {
	m := commandReferencePattern.FindStringSubmatch(text)
	if m == nil {
		return CommandReference{}, fmt.Errorf("invalid command reference %q (want {package:<name>:command} or {package:<name>:command:<export>})", text)
	}
	return CommandReference{Package: m[1], Export: m[2]}, nil
}

// MCP transports (IM-05).
const (
	McpHTTP  = "http"
	McpStdio = "stdio"
)

// McpSpec is the declarative definition of an mcp artifact: one server entry
// merged into each target harness's MCP configuration. Command is a bare host
// command (declared in needs) or a command-path placeholder resolved from
// installation records; Runner is the pinned ephemeral-runner alternative
// (IM-08). The artifact is the wiring; nothing here is executed by Patronus.
type McpSpec struct {
	Transport string     `yaml:"transport" json:"transport"`
	URL       string     `yaml:"url,omitempty" json:"url,omitempty"`
	Command   string     `yaml:"command,omitempty" json:"command,omitempty"`
	Args      []McpArg   `yaml:"args,omitempty" json:"args,omitempty"`
	Runner    *McpRunner `yaml:"runner,omitempty" json:"runner,omitempty"`
}

// McpRunner launches the server through a host executor (npx, uvx) that the
// artifact declares as a need. Exactly one of Version or Commit pins the
// launched reference; a floating reference fails validation (AC-05).
type McpRunner struct {
	Tool      string `yaml:"tool" json:"tool"`                           // host executor, e.g. npx | uvx
	Reference string `yaml:"reference" json:"reference"`                 // launched package or repository reference
	Version   string `yaml:"version,omitempty" json:"version,omitempty"` // exact version
	Commit    string `yaml:"commit,omitempty" json:"commit,omitempty"`   // exact commit
}

// McpArg is one server argument: a literal Value, or a PerTarget mapping keyed
// by target harness whose value the adapter substitutes (IM-05).
type McpArg struct {
	Value     string
	PerTarget map[string]string
}

// UnmarshalYAML accepts a scalar or a harness-keyed mapping.
func (a *McpArg) UnmarshalYAML(value *yaml.Node) error {
	switch value.Kind {
	case yaml.ScalarNode:
		*a = McpArg{Value: value.Value}
		return nil
	case yaml.MappingNode:
		var m map[string]string
		if err := value.Decode(&m); err != nil {
			return err
		}
		*a = McpArg{PerTarget: m}
		return nil
	default:
		return fmt.Errorf("mcp arg: expected scalar or per-harness mapping, got yaml kind %d", value.Kind)
	}
}

// MarshalYAML renders the scalar or mapping form.
func (a McpArg) MarshalYAML() (interface{}, error) {
	if a.PerTarget != nil {
		return a.PerTarget, nil
	}
	return a.Value, nil
}

// UnmarshalJSON mirrors UnmarshalYAML: a string or a harness-keyed object.
func (a *McpArg) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	switch {
	case strings.HasPrefix(trimmed, "\""):
		var v string
		if err := json.Unmarshal(data, &v); err != nil {
			return err
		}
		*a = McpArg{Value: v}
		return nil
	case strings.HasPrefix(trimmed, "{"):
		var m map[string]string
		if err := json.Unmarshal(data, &m); err != nil {
			return err
		}
		*a = McpArg{PerTarget: m}
		return nil
	default:
		return fmt.Errorf("mcp arg: expected a string or a per-harness object, got %s", trimmed)
	}
}

// MarshalJSON mirrors MarshalYAML.
func (a McpArg) MarshalJSON() ([]byte, error) {
	if a.PerTarget != nil {
		return json.Marshal(a.PerTarget)
	}
	return json.Marshal(a.Value)
}

// InstallModelArtifact is an artifact under the install-model vocabulary: the
// existing artifact fields plus needs/suggests and the mcp declaration.
type InstallModelArtifact struct {
	Artifact `yaml:",inline" json:",inline"`
	Needs    []string `yaml:"needs,omitempty" json:"needs,omitempty"`
	Suggests []string `yaml:"suggests,omitempty" json:"suggests,omitempty"`
	Mcp      *McpSpec `yaml:"mcp,omitempty" json:"mcp,omitempty"`
}

// Requirements parses every requires reference, failing on the first
// unqualified or invalid one.
func (a *InstallModelArtifact) Requirements() ([]Requirement, error) {
	return parseRequirements(a.Requires)
}

// Requirements parses every requires reference of the package.
func (p *Package) Requirements() ([]Requirement, error) {
	return parseRequirements(p.Requires)
}

func parseRequirements(texts []string) ([]Requirement, error) {
	out := make([]Requirement, 0, len(texts))
	for _, t := range texts {
		r, err := ParseRequirement(t)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

// DecodePackage parses and validates a package manifest from YAML bytes.
func DecodePackage(data []byte) (*Package, error) {
	if err := rejectRetiredPackageFields(data); err != nil {
		return nil, err
	}
	var p Package
	if err := decodeBytes(data, &p); err != nil {
		return nil, err
	}
	if err := p.Validate(); err != nil {
		return nil, err
	}
	return &p, nil
}

// DecodeInstallModelArtifact parses and validates an artifact under the
// install-model vocabulary from YAML bytes.
func DecodeInstallModelArtifact(data []byte) (*InstallModelArtifact, error) {
	var a InstallModelArtifact
	if err := decodeBytes(data, &a); err != nil {
		return nil, err
	}
	if err := a.Validate(); err != nil {
		return nil, err
	}
	return &a, nil
}

// NameCollisionError reports a name shared across families or repeated within
// one (I-8): a bare name must denote exactly one item.
type NameCollisionError struct {
	Name     string
	Families []Family
}

func (e *NameCollisionError) Error() string {
	fams := make([]string, len(e.Families))
	for i, f := range e.Families {
		fams[i] = string(f)
	}
	return fmt.Sprintf("name %q is declared more than once (%s); an artifact and a package never share a name", e.Name, strings.Join(fams, ", "))
}

// ValidateUniqueNames enforces I-8 over the artifact and package name sets.
func ValidateUniqueNames(artifacts, packages []string) error {
	seen := map[string]Family{}
	check := func(names []string, fam Family) error {
		for _, n := range names {
			if prev, dup := seen[n]; dup {
				return &NameCollisionError{Name: n, Families: []Family{prev, fam}}
			}
			seen[n] = fam
		}
		return nil
	}
	if err := check(artifacts, FamilyArtifact); err != nil {
		return err
	}
	return check(packages, FamilyPackage)
}
