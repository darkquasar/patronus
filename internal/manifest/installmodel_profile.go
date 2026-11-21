package manifest

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Selection is one profile layer entry under the install-model vocabulary
// (IM-25): a plain item name, keeping the existing `name@tool` flavour suffix,
// optionally with an explicit origin for a package. A plain entry is authored
// and serialized as a scalar; an entry with an origin as a {name, origin}
// mapping. No one-token colon shorthand exists in profiles.
type Selection struct {
	Name   string `yaml:"name" json:"name"`
	Origin string `yaml:"origin,omitempty" json:"origin,omitempty"`
}

// IsZero reports an absent selection (an empty memory slot).
func (s Selection) IsZero() bool { return s == Selection{} }

// flavourTools is the closed set of harness suffixes a `name@tool` item may
// carry. It mirrors the resolver's rule (internal/profile.splitFlavour): any
// other trailing `@segment`, such as a sourced item's Git revision, stays part
// of the base name. IsFlavourTool and FlavourToolList expose this read-only
// policy without handing out the map.
var flavourTools = map[string]bool{"claude": true, "codex": true, "opencode": true, "pi": true}

// IsFlavourTool reports whether name is a harness a `name@tool` flavour may
// address.
func IsFlavourTool(name string) bool { return flavourTools[name] }

// FlavourToolList returns the flavour harnesses in sorted order (a copy).
func FlavourToolList() []string {
	out := make([]string, 0, len(flavourTools))
	for name := range flavourTools {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// SplitFlavour separates a profile item into its base name and optional
// `@tool` flavour using the flavour-tool rule.
func SplitFlavour(item string) (base, flavour string) {
	i := strings.LastIndexByte(item, '@')
	if i < 0 || !flavourTools[item[i+1:]] {
		return item, ""
	}
	return item[:i], item[i+1:]
}

// Base returns the item name without its `@tool` flavour suffix.
func (s Selection) Base() string {
	base, _ := SplitFlavour(s.Name)
	return base
}

// Flavour returns the `@tool` suffix without the "@", or "" when unflavoured.
func (s Selection) Flavour() string {
	_, flavour := SplitFlavour(s.Name)
	return flavour
}

func (s Selection) validate() error {
	if s.Name == "" {
		return errors.New("profile selection: missing name")
	}
	if fam, _, qualified := strings.Cut(s.Name, ":"); qualified && (fam == string(FamilyPackage) || fam == string(FamilyArtifact)) {
		return fmt.Errorf("profile selection %q: profiles take no colon shorthand; write {name: <item>, origin: <origin>}", s.Name)
	}
	if s.Origin != "" && !KnownOrigin(s.Origin) {
		return &UnknownOriginError{Origin: s.Origin, Where: "profile selection " + s.Name}
	}
	return nil
}

type selectionAlias Selection

// UnmarshalYAML accepts a scalar name or a {name, origin} mapping.
func (s *Selection) UnmarshalYAML(value *yaml.Node) error {
	switch value.Kind {
	case yaml.ScalarNode:
		*s = Selection{Name: value.Value}
	case yaml.MappingNode:
		var a selectionAlias
		if err := value.Decode(&a); err != nil {
			return err
		}
		*s = Selection(a)
	default:
		return fmt.Errorf("profile selection: expected a single name or {name, origin}, got yaml kind %d (the memory slot is scalar; only list layers take sequences)", value.Kind)
	}
	return s.validate()
}

// MarshalYAML keeps a plain entry scalar and an origin-bearing entry a mapping.
func (s Selection) MarshalYAML() (interface{}, error) {
	if s.Origin == "" {
		return s.Name, nil
	}
	return selectionAlias(s), nil
}

// UnmarshalJSON mirrors the YAML forms: a string or a {name, origin} object.
func (s *Selection) UnmarshalJSON(data []byte) error {
	if len(data) > 0 && data[0] == '"' {
		var name string
		if err := json.Unmarshal(data, &name); err != nil {
			return err
		}
		*s = Selection{Name: name}
		return s.validate()
	}
	var a selectionAlias
	if err := json.Unmarshal(data, &a); err != nil {
		return err
	}
	*s = Selection(a)
	return s.validate()
}

// MarshalJSON mirrors MarshalYAML.
func (s Selection) MarshalJSON() ([]byte, error) {
	if s.Origin == "" {
		return json.Marshal(s.Name)
	}
	return json.Marshal(selectionAlias(s))
}

// SelectionList accepts a single entry or a sequence of entries, like
// StringList does for plain names.
type SelectionList []Selection

// UnmarshalYAML implements the scalar-or-sequence shape for selections.
func (l *SelectionList) UnmarshalYAML(value *yaml.Node) error {
	switch value.Kind {
	case yaml.ScalarNode, yaml.MappingNode:
		var s Selection
		if err := s.UnmarshalYAML(value); err != nil {
			return err
		}
		*l = SelectionList{s}
		return nil
	case yaml.SequenceNode:
		var out []Selection
		if err := value.Decode(&out); err != nil {
			return err
		}
		*l = out
		return nil
	default:
		return fmt.Errorf("expected a selection or a sequence of selections, got yaml kind %d", value.Kind)
	}
}

// InstallModelProfileLayers mirrors ProfileLayers with selections in place of
// plain strings. Memory stays the lone scalar slot.
type InstallModelProfileLayers struct {
	Instructions  SelectionList `yaml:"instructions,omitempty" json:"instructions,omitempty"`
	Capabilities  SelectionList `yaml:"capabilities,omitempty" json:"capabilities,omitempty"`
	Context       SelectionList `yaml:"context,omitempty" json:"context,omitempty"`
	Tools         SelectionList `yaml:"tools,omitempty" json:"tools,omitempty"`
	Memory        Selection     `yaml:"memory,omitempty" json:"memory,omitzero"`
	Sandbox       SelectionList `yaml:"sandbox,omitempty" json:"sandbox,omitempty"`
	Observability SelectionList `yaml:"observability,omitempty" json:"observability,omitempty"`
	Eval          SelectionList `yaml:"eval,omitempty" json:"eval,omitempty"`
	Guardrails    SelectionList `yaml:"guardrails,omitempty" json:"guardrails,omitempty"`
	Orchestration SelectionList `yaml:"orchestration,omitempty" json:"orchestration,omitempty"`
}

// Lists returns every list layer in ProfileLayers order, for callers that walk
// all selections.
func (l *InstallModelProfileLayers) Lists() []SelectionList {
	return []SelectionList{l.Instructions, l.Capabilities, l.Context, l.Tools, l.Sandbox, l.Observability, l.Eval, l.Guardrails, l.Orchestration}
}

// InstallModelProfile is a profile under the install-model vocabulary. Every
// field except Layers keeps the Profile meaning.
type InstallModelProfile struct {
	Meta    `yaml:",inline" json:",inline"`
	Summary string                    `yaml:"summary,omitempty" json:"summary,omitempty"`
	Status  string                    `yaml:"status,omitempty" json:"status,omitempty"`
	Extends string                    `yaml:"extends,omitempty" json:"extends,omitempty"`
	Without StringList                `yaml:"without,omitempty" json:"without,omitempty"`
	Layers  InstallModelProfileLayers `yaml:"layers" json:"layers"`
	Todo    []string                  `yaml:"todo,omitempty" json:"todo,omitempty"`
	Targets StringList                `yaml:"targets,omitempty" json:"targets,omitempty"`
}

// Header returns the profile's shared identity header (implements Installable).
func (p *InstallModelProfile) Header() Meta { return p.Meta }

// Validate checks the profile header and every selection (the decoders
// validate selections as they read them; this covers profiles built or
// decoded another way, such as the discovery index).
func (p *InstallModelProfile) Validate() error {
	if err := validateMeta(p.Meta, FamilyProfile); err != nil {
		return fmt.Errorf("profile %q: %w", p.Name, err)
	}
	if !p.Layers.Memory.IsZero() {
		if err := p.Layers.Memory.validate(); err != nil {
			return fmt.Errorf("profile %q: %w", p.Name, err)
		}
	}
	for _, list := range p.Layers.Lists() {
		for _, sel := range list {
			if err := sel.validate(); err != nil {
				return fmt.Errorf("profile %q: %w", p.Name, err)
			}
		}
	}
	return nil
}

// DecodeInstallModelProfile parses and validates a profile from YAML bytes.
func DecodeInstallModelProfile(data []byte) (*InstallModelProfile, error) {
	var p InstallModelProfile
	if err := decodeBytes(data, &p); err != nil {
		return nil, err
	}
	if err := p.Validate(); err != nil {
		return nil, err
	}
	return &p, nil
}
