// Package provision holds the install-model seams for package acquisition,
// origin selection and manager observations (plan "Internal seams"). It
// performs no harness configuration edits and persists no ownership: adapters
// behind Obtainer return verified files or observations, and the lifecycle
// coordinator applies and records them through the common spine.
package provision

import (
	"context"
	"fmt"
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
type Observation struct {
	Origin            string
	Reference         string
	Version           string
	Commands          []Command
	Executed          []string
	UninstallAdvisory []string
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

// Validate enforces the destination-relative path contract and a recorded
// digest on every verified file.
func (f File) Validate() error {
	if err := validatePath(f.Path); err != nil {
		return err
	}
	if !pins.ValidDigest(f.SHA256) {
		return fmt.Errorf("file %q: digest %q is not sha256:<64 hex>", f.Path, f.SHA256)
	}
	return nil
}

func validatePath(p string) error {
	switch {
	case p == "":
		return fmt.Errorf("file path is empty")
	case strings.ContainsAny(p, "\\\x00"):
		return fmt.Errorf("file path %q: backslashes and NUL are not allowed", p)
	case strings.HasPrefix(p, "/"), strings.Contains(p, ":"):
		return fmt.Errorf("file path %q must be destination-relative", p)
	case strings.HasSuffix(p, "/"):
		return fmt.Errorf("file path %q names a directory", p)
	}
	for _, seg := range strings.Split(p, "/") {
		switch seg {
		case "", ".", "..":
			return fmt.Errorf("file path %q must be normalised without empty, dot or dot-dot segments", p)
		}
	}
	return nil
}

// Validate checks an acquired payload: a known origin, files only from placed
// origins, unique (also case-insensitively) normalised paths and unique
// command exports.
func (a Acquired) Validate() error {
	o := a.Observation
	if !manifest.KnownOrigin(o.Origin) {
		return fmt.Errorf("observation: unknown origin %q", o.Origin)
	}
	if !manifest.PlacedOrigin(o.Origin) && len(a.Files) > 0 {
		return fmt.Errorf("observation: delegated origin %s returned %d files; manager-owned content is never placed by Patronus", o.Origin, len(a.Files))
	}
	seen := make(map[string]string, len(a.Files))
	for _, f := range a.Files {
		if err := f.Validate(); err != nil {
			return err
		}
		key := strings.ToLower(f.Path)
		if prev, dup := seen[key]; dup {
			if prev == f.Path {
				return fmt.Errorf("payload: duplicate file %q", f.Path)
			}
			return fmt.Errorf("payload: files %q and %q collide on case-insensitive filesystems", prev, f.Path)
		}
		seen[key] = f.Path
	}
	names := make(map[string]bool, len(o.Commands))
	for _, c := range o.Commands {
		if c.Name == "" || c.Path == "" {
			return fmt.Errorf("observation: command export needs a name and a path, got %+v", c)
		}
		if names[c.Name] {
			return fmt.Errorf("observation: duplicate command export %q", c.Name)
		}
		names[c.Name] = true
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
	default:
		return fmt.Sprintf("package %s: origin selection failed (%s)", e.Package, e.Reason)
	}
}
