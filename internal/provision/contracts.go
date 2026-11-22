// Package provision holds the install-model seams for package acquisition,
// origin selection and manager observations (plan "Internal seams"). It
// performs no harness configuration edits and persists no ownership: adapters
// behind Obtainer return verified files or observations, and the lifecycle
// coordinator applies and records them through the common spine.
package provision

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/darkquasar/patronus/internal/manifest"
	"github.com/darkquasar/patronus/internal/pins"
)

// Selection levels, most specific first (IM-24). LevelRecorded is the installed
// package's recorded origin, which outranks segments and preferences (IM-26).
const (
	LevelCLI        = "command-line"
	LevelProfile    = "profile"
	LevelRequires   = "requires"
	LevelRecorded   = "recorded"
	LevelPreference = "preference"
	LevelAuthor     = "author"
)

// Choice is one explicit or implicit origin choice for a package, with the
// level it was made at and the owner that made it (an artifact, a profile, a
// flag, the user configuration or the author). Owners are display labels.
type Choice struct {
	Package string
	Origin  string
	Level   string
	Owner   string
}

// Selection is the outcome of origin selection for one package: the origin to
// use, whether using it switches an installed package away from its recorded
// origin, the less specific choices it overrode (named in the plan) and the
// origins skipped because their implied need is absent.
type Selection struct {
	Origin     string
	Switch     bool
	Recorded   string // the installed origin before this selection ("" for a fresh install); the one a switch removes
	Overridden []Choice
	Blocked    []string
}

// Command is one named executable the package provides, at the path recorded
// from the installation observation: the placed path for placed origins, the
// manager-reported path for delegated ones. Never a PATH lookup.
type Command struct {
	Name string
	Path string
}

// Observation is what an origin adapter reports after obtaining a package.
// Executed is the exact argv run (delegated origins), never a shell-joined
// string; UninstallAdvisory is display text for removal. Version is observed
// for brew and exact for the other managers; it is not Patronus verification.
// Attestation is the placed origins' attestation outcome (IM-18):
// AttestationNotDeclared, AttestationVerifiedByGh or
// AttestationUnverifiedGhAbsent; GhRun is the gh invocation that established
// a verified outcome. Both record what happened, never a Patronus claim.
type Observation struct {
	Origin            string
	Reference         string
	Version           string
	Commands          []Command
	Executed          []string
	UninstallAdvisory []string
	Attestation       string
	GhRun             *GhRun
}

// File is one verified member of a placed payload. Path is destination-relative
// and normalised; Data comes only from a complete, digest-verified payload.
type File struct {
	Path       string
	SHA256     string
	Executable bool
	Data       []byte
}

// Acquired is the result of one Obtain: verified files for placed origins, an
// observation for every origin.
type Acquired struct {
	Files       []File
	Observation Observation
}

// ObtainRequest is the coordinator's checked input to an adapter. ManagerConsent
// is supplied only after the consent preflight; placed adapters ignore it and
// delegated adapters require it. No adapter obtains consent itself.
type ObtainRequest struct {
	Package        manifest.Package
	Selection      Selection
	GOOS, GOARCH   string
	ManagerConsent bool
}

// Obtainer is the per-origin acquisition seam. Placed implementations return
// verified files; delegated ones return observations. Adapters never write
// installation destinations. Native Pi keeps its own action API outside this
// interface.
type Obtainer interface {
	Obtain(context.Context, ObtainRequest) (Acquired, error)
}

// Validate enforces the shared destination-relative path contract and that
// the recorded digest is the digest of Data: a File is "verified" only when
// its bytes hash to what it records (I-6).
func (f File) Validate() error {
	if err := manifest.ValidateRelativePath(f.Path); err != nil {
		return fmt.Errorf("file %w", err)
	}
	if !pins.ValidDigest(f.SHA256) {
		return fmt.Errorf("file %q: digest %q is not sha256:<64 hex>", f.Path, f.SHA256)
	}
	sum := sha256.Sum256(f.Data)
	if got := "sha256:" + hex.EncodeToString(sum[:]); got != f.SHA256 {
		return fmt.Errorf("file %q: recorded digest %s does not match its bytes (%s)", f.Path, f.SHA256, got)
	}
	return nil
}

// Validate checks an acquired payload at the handoff: a known origin, at
// least one verified file from a placed origin and none from a delegated one,
// a collision-free inventory under the shared path rules, the applicable
// manager observation fields (reference, observed version, exact argv) and
// unique absolute command exports.
func (a Acquired) Validate() error {
	o := a.Observation
	if !manifest.KnownOrigin(o.Origin) {
		return fmt.Errorf("observation: unknown origin %q", o.Origin)
	}
	if o.Reference == "" {
		return fmt.Errorf("observation: %s origin reports no reference", o.Origin)
	}
	if manifest.PlacedOrigin(o.Origin) {
		if len(a.Files) == 0 {
			return fmt.Errorf("observation: placed origin %s returned no verified files", o.Origin)
		}
		if err := o.validateAttestation(); err != nil {
			return err
		}
	} else {
		if len(a.Files) > 0 {
			return fmt.Errorf("observation: delegated origin %s returned %d files; manager-owned content is never placed by Patronus", o.Origin, len(a.Files))
		}
		if o.Attestation != "" || o.GhRun != nil {
			return fmt.Errorf("observation: delegated origin %s records an attestation outcome; only placed origins carry pins and attestations", o.Origin)
		}
		if o.Version == "" {
			return fmt.Errorf("observation: delegated origin %s reports no observed version", o.Origin)
		}
		if o.Origin != manifest.OriginPi && len(o.Executed) == 0 {
			return fmt.Errorf("observation: delegated origin %s records no executed argv", o.Origin)
		}
		for _, arg := range o.Executed {
			if arg == "" {
				return fmt.Errorf("observation: %s executed argv carries an empty argument", o.Origin)
			}
		}
	}
	paths := make([]string, 0, len(a.Files))
	for _, f := range a.Files {
		if err := f.Validate(); err != nil {
			return err
		}
		paths = append(paths, f.Path)
	}
	if err := manifest.ValidateInventory(paths, nil); err != nil {
		return fmt.Errorf("payload: %w", err)
	}
	names := make(map[string]bool, len(o.Commands))
	for _, c := range o.Commands {
		if c.Name == "" || c.Path == "" {
			return fmt.Errorf("observation: command export needs a name and a path, got %+v", c)
		}
		if !filepath.IsAbs(c.Path) {
			return fmt.Errorf("observation: %s command export %q path %q must be the absolute recorded location, never a PATH lookup", o.Origin, c.Name, c.Path)
		}
		if names[c.Name] {
			return fmt.Errorf("observation: duplicate command export %q", c.Name)
		}
		names[c.Name] = true
	}
	return nil
}

// validateAttestation requires a placed observation's attestation outcome to
// be one of the recorded values ("" is accepted as "not recorded") and a gh
// run to accompany only a verified outcome.
func (o Observation) validateAttestation() error {
	switch o.Attestation {
	case "", AttestationNotDeclared, AttestationVerifiedByGh, AttestationUnverifiedGhAbsent:
	default:
		return fmt.Errorf("observation: %s attestation outcome %q is not one of %s, %s, %s", o.Origin, o.Attestation, AttestationNotDeclared, AttestationVerifiedByGh, AttestationUnverifiedGhAbsent)
	}
	if o.GhRun != nil && o.Attestation != AttestationVerifiedByGh {
		return fmt.Errorf("observation: %s records a gh run with attestation outcome %q; a run accompanies only %s", o.Origin, o.Attestation, AttestationVerifiedByGh)
	}
	return nil
}

// RequirementError is a requires reference that failed to parse or resolve,
// labelled with the item that declared it. It unwraps the underlying failure.
type RequirementError struct {
	Source      string // e.g. "artifact fixture-hook"
	Requirement string
	Err         error
}

func (e *RequirementError) Error() string {
	return fmt.Sprintf("%s: requires %q: %v", e.Source, e.Requirement, e.Err)
}

// Unwrap exposes the underlying parse or resolution error.
func (e *RequirementError) Unwrap() error { return e.Err }

// Selection failure reasons (IM-24, IM-25).
const (
	ReasonConflict   = "conflict"   // two explicit choices at one level disagree
	ReasonUndeclared = "undeclared" // an explicit origin the package does not declare
	ReasonBlocked    = "blocked"    // no usable origin: every candidate's need is absent
	ReasonUnmatched  = "unmatched"  // an explicit choice names a package the plan does not contain
)

// SelectionError is a typed origin-selection failure. Choices carry the
// owners involved so the message names both sides of a conflict; Declared
// lists the package's origins for an undeclared choice; Tried lists the
// origins whose needs were absent for a blocked package.
type SelectionError struct {
	Package  string
	Level    string
	Reason   string
	Choices  []Choice
	Declared []string
	Tried    []string
}

func (e *SelectionError) Error() string {
	switch e.Reason {
	case ReasonConflict:
		parts := make([]string, len(e.Choices))
		for i, c := range e.Choices {
			parts[i] = fmt.Sprintf("%s selects %s", c.Owner, c.Origin)
		}
		return fmt.Sprintf("package %s: conflicting %s selections: %s", e.Package, e.Level, strings.Join(parts, "; "))
	case ReasonUndeclared:
		owner, origin := "", ""
		if len(e.Choices) > 0 {
			owner, origin = e.Choices[0].Owner, e.Choices[0].Origin
		}
		return fmt.Sprintf("package %s: %s selects origin %s, which the package does not declare (declared: %s)", e.Package, owner, origin, strings.Join(e.Declared, ", "))
	case ReasonBlocked:
		return fmt.Sprintf("package %s: no usable origin; tried %s (host tool absent)", e.Package, strings.Join(e.Tried, ", "))
	case ReasonUnmatched:
		owner, origin := "", ""
		if len(e.Choices) > 0 {
			owner, origin = e.Choices[0].Owner, e.Choices[0].Origin
		}
		return fmt.Sprintf("package %s: %s selects origin %s, but %s is not a package in this plan", e.Package, owner, origin, e.Package)
	default:
		return fmt.Sprintf("package %s: origin selection failed (%s)", e.Package, e.Reason)
	}
}
