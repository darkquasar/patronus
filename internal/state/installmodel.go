package state

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/darkquasar/patronus/internal/adapter"
	"github.com/darkquasar/patronus/internal/diff"
	"github.com/darkquasar/patronus/internal/manifest"
	"github.com/darkquasar/patronus/internal/nativepi"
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
	TreeRoot        string        `json:"treeRoot,omitempty"`     // canonical absolute placement destination of a tree
	TreeDirs        []string      `json:"treeDirs,omitempty"`     // destination-relative child directories this package created and owns
	Tree            []TreeEntry   `json:"tree,omitempty"`         // tree placement inventory
	Dependents      []Dependent   `json:"dependents,omitempty"`   // global reverse references (machine-wide package rows)

	// Executed is the exact argv the delegated manager ran (IM-13), never a
	// shell-joined string; UninstallAdvisory is the display-only text removal
	// shows (IM-14). Both live on delegated rows other than native Pi, whose
	// record keeps its own action API.
	Executed          []string `json:"executed,omitempty"`
	UninstallAdvisory []string `json:"uninstallAdvisory,omitempty"`

	// Migration is the evidence an explicit migration recorded for this row;
	// Switch is the evidence retained while an origin switch is in flight.
	// Both are current state, not a journal.
	Migration *MigrationEvidence `json:"migration,omitempty"`
	Switch    *SwitchEvidence    `json:"switch,omitempty"`
}

// Migration input provenance: which legacy record produced this row.
const (
	MigrationInputStateV2 = "state-v2" // a legacy state.json item
	MigrationInputReceipt = "receipt"  // a directory package receipt
	MigrationInputLockV4  = "lock-v4"  // a legacy lock entry (identity only)
)

var migrationInputs = map[string]bool{MigrationInputStateV2: true, MigrationInputReceipt: true, MigrationInputLockV4: true}

// MigrationEvidence records what an explicit migration established for a
// package row. DependentsComplete is true only after the operator asserted
// the affected project roots (RootsConfirmed); a legacy record starts
// incomplete because the old global state cannot enumerate every project,
// and an incomplete inventory blocks origin switching. Recorded booleans are
// always encoded.
type MigrationEvidence struct {
	DependentsComplete bool     `json:"dependentsComplete"`
	RootsConfirmed     bool     `json:"rootsConfirmed"`
	AssertedRoots      []string `json:"assertedRoots,omitempty"` // canonical project roots the operator declared
	Input              string   `json:"input,omitempty"`         // MigrationInput* provenance
	Legacy             string   `json:"legacy,omitempty"`        // legacy catalogue identity
	Evidence           string   `json:"evidence,omitempty"`      // legacy evidence class the mapping row matched
	MappingVersion     int      `json:"mappingVersion,omitempty"`
}

// SwitchEvidence is retained while an origin switch is in flight: the origin
// being left and the command paths dependents may still reference, so a
// partial failure can report which dependents still need repair.
type SwitchEvidence struct {
	PreviousOrigin   string        `json:"previousOrigin"`
	PreviousCommands []CommandPath `json:"previousCommands,omitempty"`
}

// TreePath joins a destination-relative tree member or directory onto the
// recorded placement root, so recovery and removal locate files from state
// alone.
func (it *ItemV3) TreePath(rel string) string {
	return filepath.Join(it.TreeRoot, filepath.FromSlash(rel))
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
	// UseNumber keeps numeric prior values as their exact tokens: a decoded
	// float64 would round a large integer and the next write or removal would
	// change the user's prior value.
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&s); err != nil {
		return nil, err
	}
	if err := s.Validate(); err != nil {
		return nil, err
	}
	if err := validatePriorEvidence(data, &s); err != nil {
		return nil, err
	}
	return &s, nil
}

// validatePriorEvidence reuses the structural setting checks and requires the
// prior evidence of every scalar MERGE row to be explicitly serialized: an
// omitted or null PriorPresent decodes as false, which would fabricate an
// absent prior and let removal delete a key the user owned.
func validatePriorEvidence(data []byte, s *StateV3) error {
	var evidence struct {
		Items []struct {
			Files []struct {
				Setting map[string]json.RawMessage `json:"setting"`
			} `json:"files"`
		} `json:"items"`
	}
	if err := json.Unmarshal(data, &evidence); err != nil {
		return err
	}
	for i, it := range s.Items {
		for j, f := range it.Files {
			if f.Action != string(diff.Merge) || f.Setting == nil {
				continue
			}
			if err := adapter.ValidateSettingEdit(f.Setting); err != nil {
				return fmt.Errorf("state %s %s: %w", it.Artifact, f.Path, err)
			}
			if f.Setting.IdentityKey != "" {
				continue
			}
			fields := evidence.Items[i].Files[j].Setting
			present := string(fields["PriorPresent"])
			if len(fields["PriorValue"]) == 0 || (present != "true" && present != "false") {
				return fmt.Errorf("state %s %s: missing or invalid pre-management prior evidence (PriorValue and PriorPresent must be serialized explicitly)", it.Artifact, f.Path)
			}
		}
	}
	return nil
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
	if !isPackage && (it.Origin != "" || it.Reference != "" || len(it.Commands) > 0 || len(it.Tree) > 0 || it.TreeRoot != "" || len(it.TreeDirs) > 0 || len(it.Dependents) > 0 || len(it.Executed) > 0 || len(it.UninstallAdvisory) > 0 || it.Migration != nil || it.Switch != nil) {
		return fmt.Errorf("%s: origin, commands, tree, dependents, observations, migration and switch evidence belong to package rows", label)
	}
	if isPackage && !manifest.KnownOrigin(it.Origin) {
		return fmt.Errorf("%s: unknown origin %q", label, it.Origin)
	}
	if it.Verification != "" && !verifications[it.Verification] {
		return fmt.Errorf("%s: unknown verification status %q", label, it.Verification)
	}
	if isPackage {
		if err := it.validateVerification(label); err != nil {
			return err
		}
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
	if err := it.validateTree(label); err != nil {
		return err
	}
	if err := it.validateObservations(label); err != nil {
		return err
	}
	if err := it.validateMigration(label); err != nil {
		return err
	}
	if err := it.validateSwitch(label); err != nil {
		return err
	}
	if err := it.validateDependents(label); err != nil {
		return err
	}
	return it.validateNative(label, isPackage)
}

// validateTree checks the tree inventory with its placement root and owned
// child directories: state alone must locate every member after an
// interruption and tell an owned empty directory from a pre-existing one.
func (it *ItemV3) validateTree(label string) error {
	if len(it.Tree) == 0 && len(it.TreeDirs) == 0 && it.TreeRoot == "" {
		return nil
	}
	if !manifest.PlacedOrigin(it.Origin) {
		return fmt.Errorf("%s: delegated origin %s owns no tree (manager-owned content is never placed or removed by Patronus)", label, it.Origin)
	}
	if !canonicalAbsolute(it.TreeRoot) {
		return fmt.Errorf("%s: tree placement root %q must be a canonical absolute path (the inventory is destination-relative and recovery needs the destination)", label, it.TreeRoot)
	}
	paths := make([]string, 0, len(it.Tree))
	for _, e := range it.Tree {
		if err := manifest.ValidateRelativePath(e.Path); err != nil {
			return fmt.Errorf("%s: tree entry %q must be a destination-relative path: %w", label, e.Path, err)
		}
		paths = append(paths, e.Path)
		if !pins.ValidDigest(e.SHA256) || (e.PriorSHA256 != "" && !pins.ValidDigest(e.PriorSHA256)) {
			return fmt.Errorf("%s: tree entry %s has a malformed digest", label, e.Path)
		}
		if e.Status != TreePending && e.Status != TreeVerified {
			return fmt.Errorf("%s: tree entry %s has unknown status %q", label, e.Path, e.Status)
		}
	}
	for _, d := range it.TreeDirs {
		if err := manifest.ValidateRelativePath(d); err != nil {
			return fmt.Errorf("%s: owned tree directory %q must be a destination-relative path: %w", label, d, err)
		}
	}
	if err := manifest.ValidateInventory(paths, it.TreeDirs); err != nil {
		return fmt.Errorf("%s: tree inventory: %w", label, err)
	}
	return nil
}

// validateObservations keeps the exact manager argv and the display-only
// uninstall advisory on delegated rows other than native Pi.
func (it *ItemV3) validateObservations(label string) error {
	if len(it.Executed) == 0 && len(it.UninstallAdvisory) == 0 {
		return nil
	}
	if manifest.PlacedOrigin(it.Origin) {
		return fmt.Errorf("%s: placed origin %s runs no manager; executed argv and uninstall advisory belong to delegated rows", label, it.Origin)
	}
	if it.Origin == manifest.OriginPi {
		return fmt.Errorf("%s: native Pi keeps its own action record; executed argv and uninstall advisory belong to the other delegated origins", label)
	}
	for _, arg := range it.Executed {
		if arg == "" {
			return fmt.Errorf("%s: executed argv carries an empty argument", label)
		}
	}
	for _, line := range it.UninstallAdvisory {
		if line == "" {
			return fmt.Errorf("%s: uninstall advisory carries an empty line", label)
		}
	}
	return nil
}

// validateMigration keeps migration evidence coherent: a complete dependent
// inventory requires the operator's explicit root assertion, and asserted
// roots are canonical absolute paths.
func (it *ItemV3) validateMigration(label string) error {
	m := it.Migration
	if m == nil {
		return nil
	}
	if !migrationInputs[m.Input] {
		return fmt.Errorf("%s: unknown migration input %q (want %s, %s or %s)", label, m.Input, MigrationInputStateV2, MigrationInputReceipt, MigrationInputLockV4)
	}
	if m.DependentsComplete && !m.RootsConfirmed {
		return fmt.Errorf("%s: dependent discovery marked complete without the operator's project-root confirmation; an unseen project cannot be proven absent", label)
	}
	seen := map[string]bool{}
	for _, root := range m.AssertedRoots {
		if !canonicalAbsolute(root) || seen[root] {
			return fmt.Errorf("%s: asserted project root %q must be a unique canonical absolute path", label, root)
		}
		seen[root] = true
	}
	return nil
}

// validateSwitch keeps the retained switch evidence usable for repair: the
// origin being left differs from the recorded one and its command paths are
// retained until every dependent render is recorded.
func (it *ItemV3) validateSwitch(label string) error {
	sw := it.Switch
	if sw == nil {
		return nil
	}
	if !manifest.KnownOrigin(sw.PreviousOrigin) {
		return fmt.Errorf("%s: switch evidence names unknown previous origin %q", label, sw.PreviousOrigin)
	}
	if sw.PreviousOrigin == it.Origin {
		return fmt.Errorf("%s: switch evidence names previous origin %q, which is the recorded origin; a switch leaves one origin for another", label, sw.PreviousOrigin)
	}
	if len(sw.PreviousCommands) == 0 {
		return fmt.Errorf("%s: switch evidence retains no previous command paths; dependents could not be repaired after a partial failure", label)
	}
	names := map[string]bool{}
	for _, c := range sw.PreviousCommands {
		if c.Name == "" || c.Path == "" || names[c.Name] {
			return fmt.Errorf("%s: previous command exports need unique names and paths, got %+v", label, c)
		}
		names[c.Name] = true
	}
	return nil
}

// validateDependents checks the global reverse references: canonical root
// for project scope, source identity always, digest evidence once finalized,
// and uniqueness over the agreed identity (root, scope, target, artifact,
// export, source identity, materialization digest).
func (it *ItemV3) validateDependents(label string) error {
	type refKey struct{ root, scope, target, artifact, export, source, digest string }
	keys := map[refKey]bool{}
	for _, d := range it.Dependents {
		switch d.Scope {
		case "project":
			if !canonicalAbsolute(d.Root) {
				return fmt.Errorf("%s: dependent %s at project scope needs a canonical absolute root, got %q", label, d.Artifact, d.Root)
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
		if d.Source == "" {
			return fmt.Errorf("%s: dependent %s needs the artifact's source identity", label, d.Artifact)
		}
		switch d.Status {
		case DependentPending:
		case DependentVerified:
			if d.Digest == "" {
				return fmt.Errorf("%s: verified dependent %s needs its last materialization digest", label, d.Artifact)
			}
		default:
			return fmt.Errorf("%s: dependent %s has unknown status %q", label, d.Artifact, d.Status)
		}
		if d.Digest != "" && !pins.ValidDigest(d.Digest) {
			return fmt.Errorf("%s: dependent %s has a malformed digest", label, d.Artifact)
		}
		key := refKey{d.Root, d.Scope, d.Target, d.Artifact, d.Export, d.Source, d.Digest}
		if keys[key] {
			return fmt.Errorf("%s: duplicate dependent reference for %s (%s %s %s %s %s)", label, d.Artifact, d.Scope, d.Root, d.Target, d.Source, d.Digest)
		}
		keys[key] = true
	}
	return nil
}

var nativeProvenances = map[string]bool{"installed": true, "tracked": true, "pending": true}

// validateNative applies the pure native checks: a Pi package row carries a
// coherent native record (identity, provenance, operation kind, matching
// source and reference, scope/root relation, canonical paths) without
// touching the filesystem; the lifecycle keeps the live checks.
func (it *ItemV3) validateNative(label string, isPackage bool) error {
	n := it.Native
	if n == nil {
		if isPackage && it.Origin == manifest.OriginPi {
			return fmt.Errorf("%s: a pi package row needs its native record", label)
		}
		return nil
	}
	if it.Tool != "pi" || it.Root != n.Operation.Identity.Root || it.Scope != n.Operation.Identity.Scope || len(it.Files) > 0 {
		return fmt.Errorf("malformed native ownership for %s", it.Artifact)
	}
	if isPackage && it.Origin != manifest.OriginPi {
		return fmt.Errorf("%s: native Pi record with origin %q", label, it.Origin)
	}
	if !nativeProvenances[n.Provenance] {
		return fmt.Errorf("%s: unknown native provenance %q (want installed, tracked or pending)", label, n.Provenance)
	}
	op := n.Operation
	if op.Kind != "install" && op.Kind != "remove" {
		return fmt.Errorf("%s: unsupported native operation %q", label, op.Kind)
	}
	name, _, err := nativepi.ParseSource(op.Source)
	if err != nil {
		return fmt.Errorf("%s: %w", label, err)
	}
	if name != op.Identity.Name {
		return fmt.Errorf("%s: native source %q does not name the identity %q", label, op.Source, op.Identity.Name)
	}
	if isPackage && it.Reference != op.Source {
		return fmt.Errorf("%s: reference %q disagrees with the native source %q", label, it.Reference, op.Source)
	}
	id := op.Identity
	switch id.Scope {
	case "global":
		if id.Root != id.AgentRoot {
			return fmt.Errorf("%s: global native root %q differs from agent root %q", label, id.Root, id.AgentRoot)
		}
	case "local":
		if id.Root != filepath.Join(id.Project, ".pi") {
			return fmt.Errorf("%s: local native root %q differs from project/.pi", label, id.Root)
		}
	default:
		return fmt.Errorf("%s: invalid native scope %q", label, id.Scope)
	}
	for _, p := range []string{id.Root, id.AgentRoot} {
		if !canonicalAbsolute(p) {
			return fmt.Errorf("%s: noncanonical native path %q", label, p)
		}
	}
	return nil
}

var windowsRootPattern = regexp.MustCompile(`^[A-Za-z]:[\\/]`)

// canonicalAbsolute reports whether p is an absolute, clean path on either
// path syntax (a POSIX root or a Windows drive), without consulting the host.
func canonicalAbsolute(p string) bool {
	if p == "" {
		return false
	}
	if strings.HasPrefix(p, "/") {
		return filepath.ToSlash(filepath.Clean(p)) == p || p == "/"
	}
	if !windowsRootPattern.MatchString(p) {
		return false
	}
	for _, seg := range strings.FieldsFunc(p[3:], func(r rune) bool { return r == '/' || r == '\\' }) {
		if seg == "." || seg == ".." {
			return false
		}
	}
	return !strings.HasSuffix(p, "/") && !strings.HasSuffix(p, "\\") || len(p) == 3
}

// validateVerification checks verification status and ownership together
// (I-6, IM-14): a delegated row records manager identity only and never owns
// files or a tree; a placed row claims "verified" only with digest evidence
// on every owned file and no pending tree member; "missing" is the explicit
// record of absent evidence (IM-32), which the next plan re-obtains.
func (it *ItemV3) validateVerification(label string) error {
	if it.Verification == "" {
		return fmt.Errorf("%s: package row needs a verification status (%s)", label, strings.Join([]string{VerificationVerified, VerificationDelegated, VerificationPending, VerificationMissing}, ", "))
	}
	if !manifest.PlacedOrigin(it.Origin) {
		if it.Verification != VerificationDelegated {
			return fmt.Errorf("%s: delegated origin %s records manager identity only; verification %q is not Patronus verification (want %s)", label, it.Origin, it.Verification, VerificationDelegated)
		}
		if len(it.Files) > 0 || len(it.Tree) > 0 {
			return fmt.Errorf("%s: delegated origin %s owns no files or tree (manager-owned content is never placed or removed by Patronus)", label, it.Origin)
		}
		return nil
	}
	if it.Verification == VerificationDelegated {
		return fmt.Errorf("%s: placed origin %s is verified against its pin, never delegated", label, it.Origin)
	}
	for _, f := range it.Files {
		if f.Checksum != "" && !pins.ValidDigest(f.Checksum) {
			return fmt.Errorf("%s: placed file %s has a malformed digest %q", label, f.Path, f.Checksum)
		}
	}
	if it.Verification != VerificationVerified {
		return nil
	}
	if len(it.Files) == 0 && len(it.Tree) == 0 {
		return fmt.Errorf("%s: verification verified without any placed file or tree evidence; record %s instead", label, VerificationMissing)
	}
	for _, f := range it.Files {
		if f.Checksum == "" {
			return fmt.Errorf("%s: verified row has placed file %s without a digest; record %s instead", label, f.Path, VerificationMissing)
		}
	}
	for _, e := range it.Tree {
		if e.Status != TreeVerified {
			return fmt.Errorf("%s: verified row has tree entry %s still %s; record %s until every member is read back", label, e.Path, e.Status, VerificationPending)
		}
	}
	return nil
}
