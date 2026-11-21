package state

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/darkquasar/patronus/internal/manifest"
	"github.com/darkquasar/patronus/internal/pins"
)

// InstallModelVersion is the state schema the install model writes (plan
// "Durable ownership on the common spine"). The v2 reader in this package is
// unchanged; explicit migration produces v3 documents.
const InstallModelVersion = 3

// Verification statuses of a package record (I-6). Delegated observations are
// never presented as Patronus verification.
const (
	VerificationVerified  = "verified"  // placed bytes hashed against the pin
	VerificationDelegated = "delegated" // manager-reported identity only
	VerificationPending   = "pending"   // reserved before placement completed
	VerificationMissing   = "missing"   // no digest evidence; the next plan re-obtains
)

var verifications = map[string]bool{VerificationVerified: true, VerificationDelegated: true, VerificationPending: true, VerificationMissing: true}

// Tree inventory and reverse-reference statuses.
const (
	TreePending       = "pending"  // reserved intent, not proof of ownership
	TreeVerified      = "verified" // placed and read back
	DependentPending  = "pending"  // reserved before the local configuration write
	DependentVerified = "verified" // local state persisted
)

// StateV3 is the install-model state document: the v2 shape with the v3
// package fields on each item.
type StateV3 struct {
	Version  int       `json:"version"`
	Items    []ItemV3  `json:"items"`
	Profiles []Profile `json:"profiles,omitempty"`
}

// ItemV3 extends Item with the install-model record. Every v2 field keeps its
// meaning and encoding; the additions are omitted when empty so artifact rows
// stay byte-compatible.
type ItemV3 struct {
	Item
	Family          string        `json:"family,omitempty"`          // artifact | package | plugin ("" on rows written before the field existed)
	Origin          string        `json:"origin,omitempty"`          // selected origin (package rows)
	Reference       string        `json:"reference,omitempty"`       // origin reference obtained
	ObservedVersion string        `json:"observedVersion,omitempty"` // manager-reported or pinned version
	Commands        []CommandPath `json:"commands,omitempty"`        // named command exports at their recorded paths
	Verification    string        `json:"verification,omitempty"`
	Dependencies    []string      `json:"dependencies,omitempty"` // materialized package dependencies, family-qualified
	Tree            []TreeEntry   `json:"tree,omitempty"`         // tree placement inventory
	Dependents      []Dependent   `json:"dependents,omitempty"`   // global reverse references (machine-wide package rows)
}

// CommandPath is one recorded command export.
type CommandPath struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// TreeEntry is one member of a tree package's inventory. A pending entry is
// reserved intent before placement: it is never reported as verified and is
// no proof that a conflicting file is owned. Explicit false values are
// encoded so intent survives round-trips.
type TreeEntry struct {
	Path            string `json:"path"` // destination-relative
	SHA256          string `json:"sha256"`
	Executable      bool   `json:"executable"`
	Status          string `json:"status"`                // pending | verified
	PriorSHA256     string `json:"priorSha256,omitempty"` // owned digest being replaced
	PreviouslyOwned bool   `json:"previouslyOwned"`
}

// Dependent is a reverse reference from a machine-wide package record to an
// artifact that materialized one of its command paths, keyed by canonical
// root (or global scope), target harness, artifact identity and export.
type Dependent struct {
	Root     string `json:"root,omitempty"` // canonical project root; empty for global scope
	Scope    string `json:"scope"`          // project | global
	Target   string `json:"target"`
	Artifact string `json:"artifact"`
	Export   string `json:"export,omitempty"` // "" for the default command
	Source   string `json:"source"`           // the artifact's catalogue source identity
	Digest   string `json:"digest"`           // last materialization digest
	Status   string `json:"status"`           // pending | verified
}

// Marshal renders the document as indented, deterministic JSON with a
// trailing newline, matching Save.
func (s *StateV3) Marshal() ([]byte, error) {
	out, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

// DecodeV3 parses and validates an install-model state document. Legacy
// versions are refused with a migration instruction; this reader never
// interprets a v2 document.
func DecodeV3(data []byte) (*StateV3, error) {
	var s StateV3
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, err
	}
	if err := s.Validate(); err != nil {
		return nil, err
	}
	return &s, nil
}

// Validate checks version and every item's install-model fields.
func (s *StateV3) Validate() error {
	switch {
	case s.Version < InstallModelVersion:
		return fmt.Errorf("state version %d predates the install model; run `patronus migrate install-model`", s.Version)
	case s.Version > InstallModelVersion:
		return fmt.Errorf("unsupported state version %d (supported: %d); upgrade patronus", s.Version, InstallModelVersion)
	}
	for i := range s.Items {
		if err := s.Items[i].validate(); err != nil {
			return err
		}
	}
	return nil
}

func (it *ItemV3) validate() error {
	label := fmt.Sprintf("state %s (%s/%s)", it.Artifact, it.Tool, it.Scope)
	switch it.Family {
	case "", string(manifest.FamilyArtifact), string(manifest.FamilyPackage), string(manifest.FamilyPlugin):
	default:
		return fmt.Errorf("%s: unknown family %q", label, it.Family)
	}
	isPackage := it.Family == string(manifest.FamilyPackage)
	if !isPackage && (it.Origin != "" || it.Reference != "" || len(it.Commands) > 0 || len(it.Tree) > 0 || len(it.Dependents) > 0) {
		return fmt.Errorf("%s: origin, commands, tree and dependents belong to package rows", label)
	}
	if isPackage && !manifest.KnownOrigin(it.Origin) {
		return fmt.Errorf("%s: unknown origin %q", label, it.Origin)
	}
	if it.Verification != "" && !verifications[it.Verification] {
		return fmt.Errorf("%s: unknown verification status %q", label, it.Verification)
	}
	for _, d := range it.Dependencies {
		if _, err := manifest.ParseRequirement(d); err != nil {
			return fmt.Errorf("%s: %w", label, err)
		}
	}
	names := map[string]bool{}
	for _, c := range it.Commands {
		if c.Name == "" || c.Path == "" || names[c.Name] {
			return fmt.Errorf("%s: command exports need unique names and paths, got %+v", label, c)
		}
		names[c.Name] = true
	}
	paths := map[string]bool{}
	for _, e := range it.Tree {
		if !relativePath(e.Path) || paths[e.Path] {
			return fmt.Errorf("%s: tree entry %q must be a unique destination-relative path", label, e.Path)
		}
		paths[e.Path] = true
		if !pins.ValidDigest(e.SHA256) || (e.PriorSHA256 != "" && !pins.ValidDigest(e.PriorSHA256)) {
			return fmt.Errorf("%s: tree entry %s has a malformed digest", label, e.Path)
		}
		if e.Status != TreePending && e.Status != TreeVerified {
			return fmt.Errorf("%s: tree entry %s has unknown status %q", label, e.Path, e.Status)
		}
	}
	keys := map[string]bool{}
	for _, d := range it.Dependents {
		switch d.Scope {
		case "project":
			if d.Root == "" {
				return fmt.Errorf("%s: dependent %s at project scope needs a canonical root", label, d.Artifact)
			}
		case "global":
			if d.Root != "" {
				return fmt.Errorf("%s: dependent %s at global scope carries a root %q", label, d.Artifact, d.Root)
			}
		default:
			return fmt.Errorf("%s: dependent %s has unknown scope %q", label, d.Artifact, d.Scope)
		}
		if d.Target == "" {
			return fmt.Errorf("%s: dependent %s needs a target harness", label, d.Artifact)
		}
		if d.Artifact == "" {
			return fmt.Errorf("%s: dependent needs an artifact identity", label)
		}
		if d.Status != DependentPending && d.Status != DependentVerified {
			return fmt.Errorf("%s: dependent %s has unknown status %q", label, d.Artifact, d.Status)
		}
		if d.Digest != "" && !pins.ValidDigest(d.Digest) {
			return fmt.Errorf("%s: dependent %s has a malformed digest", label, d.Artifact)
		}
		key := strings.Join([]string{d.Root, d.Scope, d.Target, d.Artifact, d.Export}, "\x00")
		if keys[key] {
			return fmt.Errorf("%s: duplicate dependent reference for %s (%s %s %s)", label, d.Artifact, d.Scope, d.Root, d.Target)
		}
		keys[key] = true
	}
	if n := it.Native; n != nil {
		if it.Tool != "pi" || it.Root != n.Operation.Identity.Root || it.Scope != n.Operation.Identity.Scope || len(it.Files) > 0 {
			return fmt.Errorf("malformed native ownership for %s", it.Artifact)
		}
		if isPackage && it.Origin != manifest.OriginPi {
			return fmt.Errorf("%s: native Pi record with origin %q", label, it.Origin)
		}
	}
	return nil
}

func relativePath(p string) bool {
	if p == "" || strings.HasPrefix(p, "/") || strings.ContainsAny(p, "\\\x00:") || strings.HasSuffix(p, "/") {
		return false
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}
