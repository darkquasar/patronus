// Package migration defines the injected legacy-to-install-model mapping
// contract (plan "Migration mapping", IM-31, IM-32). The built-in table is
// versioned data owned by the migration task; this package owns only its shape
// and validation, so mechanism tests inject invented rows and production
// validation checks shape, uniqueness and complete targets without a
// real-name oracle.
package migration

import (
	"fmt"

	"github.com/darkquasar/patronus/internal/manifest"
)

// Disposition is the IM-31 class a legacy catalogue item moves to.
type Disposition string

// Dispositions.
const (
	DispositionPackage Disposition = "package" // package record of the same name and origin
	DispositionMcp     Disposition = "mcp"     // pure configuration becomes an mcp artifact
	DispositionSplit   Disposition = "split"   // mcp artifact under the legacy name plus a package under a new name
	DispositionWrapper Disposition = "wrapper" // self-wired install: mcp artifact plus a package flagged as needing its wrapper
	DispositionTree    Disposition = "tree"    // kit receipt becomes a tree package's owned files
	DispositionRetired Disposition = "retired" // kept and reported as removable
	DispositionNative  Disposition = "native"  // native Pi record, identity unchanged
)

var dispositions = map[Disposition]bool{
	DispositionPackage: true, DispositionMcp: true, DispositionSplit: true, DispositionWrapper: true,
	DispositionTree: true, DispositionRetired: true, DispositionNative: true,
}

// Legacy evidence classes: the recorded shape a legacy record must present for
// a row to apply. A known name with an incompatible class never inherits a
// mapping by name alone.
const (
	EvidenceWireOnly    = "wire-only"
	EvidenceFetchWire   = "fetch+wire"
	EvidenceFetchRun    = "fetch+run"
	EvidenceInstallOnly = "install-only"
	EvidenceDirectory   = "directory"
	EvidenceNative      = "native"
)

var evidenceClasses = map[string]bool{
	EvidenceWireOnly: true, EvidenceFetchWire: true, EvidenceFetchRun: true,
	EvidenceInstallOnly: true, EvidenceDirectory: true, EvidenceNative: true,
}

// Origin policies for rows that produce a package record.
const (
	PolicyPreserve = "preserve" // record the origin the legacy evidence shows (the manager that installed it)
	PolicyFixed    = "fixed"    // record Row.Origin
)

// Row maps one legacy identity with compatible evidence to its disposition and
// targets. Artifact and Package are the target names; OriginPolicy and Origin
// decide the migrated package record's origin.
type Row struct {
	Legacy       string      `json:"legacy"`
	Evidence     string      `json:"evidence"`
	Disposition  Disposition `json:"disposition"`
	Artifact     string      `json:"artifact,omitempty"`
	Package      string      `json:"package,omitempty"`
	OriginPolicy string      `json:"originPolicy,omitempty"`
	Origin       string      `json:"origin,omitempty"`
}

// Targets lists the family-qualified identities the row produces, artifact
// first.
func (r Row) Targets() []string {
	var out []string
	if r.Artifact != "" {
		out = append(out, manifest.Requirement{Family: manifest.FamilyArtifact, Name: r.Artifact}.String())
	}
	if r.Package != "" {
		out = append(out, manifest.Requirement{Family: manifest.FamilyPackage, Name: r.Package}.String())
	}
	return out
}

// MappingSet is the versioned translation table.
type MappingSet struct {
	Version int   `json:"version"`
	Rows    []Row `json:"rows"`
}

// MappingError names the row (by legacy identity) that fails validation.
type MappingError struct {
	Legacy string
	Reason string
}

func (e *MappingError) Error() string {
	if e.Legacy == "" {
		return "migration mapping: " + e.Reason
	}
	return fmt.Sprintf("migration mapping row %q: %s", e.Legacy, e.Reason)
}

// Lookup returns the row for a legacy identity whose evidence class matches.
func (m MappingSet) Lookup(legacy, evidence string) (Row, bool) {
	for _, r := range m.Rows {
		if r.Legacy == legacy && r.Evidence == evidence {
			return r, true
		}
	}
	return Row{}, false
}

// Validate checks shape, uniqueness of (legacy, evidence) rows, complete and
// non-surplus targets per disposition, distinct target names and coherent
// origin policies.
func (m MappingSet) Validate() error {
	if m.Version < 1 {
		return &MappingError{Reason: "table version must be at least 1"}
	}
	seenRows := map[[2]string]bool{}
	seenTargets := map[string]string{}
	type bareOwner struct {
		family manifest.Family
		legacy string
	}
	seenNames := map[string]bareOwner{}
	for _, r := range m.Rows {
		if r.Legacy == "" {
			return &MappingError{Reason: "row with empty legacy identity"}
		}
		key := [2]string{r.Legacy, r.Evidence}
		if seenRows[key] {
			return &MappingError{Legacy: r.Legacy, Reason: fmt.Sprintf("duplicate row for evidence class %q", r.Evidence)}
		}
		seenRows[key] = true
		if !evidenceClasses[r.Evidence] {
			return &MappingError{Legacy: r.Legacy, Reason: fmt.Sprintf("unknown evidence class %q", r.Evidence)}
		}
		if !dispositions[r.Disposition] {
			return &MappingError{Legacy: r.Legacy, Reason: fmt.Sprintf("unknown disposition %q", r.Disposition)}
		}
		if err := r.validateTargets(); err != nil {
			return err
		}
		if err := r.validatePolicy(); err != nil {
			return err
		}
		for _, target := range r.Targets() {
			if owner, dup := seenTargets[target]; dup && owner != r.Legacy {
				return &MappingError{Legacy: r.Legacy, Reason: fmt.Sprintf("target %s is also produced by row %q", target, owner)}
			}
			seenTargets[target] = r.Legacy
		}
		for _, t := range []struct {
			family manifest.Family
			name   string
		}{{manifest.FamilyArtifact, r.Artifact}, {manifest.FamilyPackage, r.Package}} {
			if t.name == "" {
				continue
			}
			if owner, dup := seenNames[t.name]; dup && owner.family != t.family {
				return &MappingError{Legacy: r.Legacy, Reason: fmt.Sprintf("bare name %q is produced as a %s here and as a %s by row %q; an artifact and a package never share a name (I-8)", t.name, t.family, owner.family, owner.legacy)}
			}
			seenNames[t.name] = bareOwner{t.family, r.Legacy}
		}
	}
	return nil
}

func (r Row) validateTargets() error {
	wantArtifact, wantPackage := false, false
	switch r.Disposition {
	case DispositionPackage, DispositionTree:
		wantPackage = true
	case DispositionMcp:
		wantArtifact = true
	case DispositionSplit, DispositionWrapper:
		wantArtifact, wantPackage = true, true
	}
	if wantArtifact && r.Artifact == "" {
		return &MappingError{Legacy: r.Legacy, Reason: fmt.Sprintf("disposition %s requires a target artifact name", r.Disposition)}
	}
	if !wantArtifact && r.Artifact != "" {
		return &MappingError{Legacy: r.Legacy, Reason: fmt.Sprintf("disposition %s produces no artifact, but names %q", r.Disposition, r.Artifact)}
	}
	if wantPackage && r.Package == "" {
		return &MappingError{Legacy: r.Legacy, Reason: fmt.Sprintf("disposition %s requires a target package name", r.Disposition)}
	}
	if !wantPackage && r.Package != "" {
		return &MappingError{Legacy: r.Legacy, Reason: fmt.Sprintf("disposition %s produces no package, but names %q", r.Disposition, r.Package)}
	}
	if wantArtifact && wantPackage && r.Artifact == r.Package {
		return &MappingError{Legacy: r.Legacy, Reason: fmt.Sprintf("artifact and package targets share the name %q (I-8)", r.Artifact)}
	}
	return nil
}

func (r Row) validatePolicy() error {
	if r.Package == "" {
		if r.OriginPolicy != "" || r.Origin != "" {
			return &MappingError{Legacy: r.Legacy, Reason: "origin policy applies only to rows that produce a package"}
		}
		return nil
	}
	switch r.OriginPolicy {
	case PolicyPreserve:
		if r.Origin != "" {
			return &MappingError{Legacy: r.Legacy, Reason: "policy preserve takes the origin from the legacy evidence; drop the fixed origin"}
		}
	case PolicyFixed:
		if r.Origin == "" {
			return &MappingError{Legacy: r.Legacy, Reason: "policy fixed requires an origin"}
		}
		if !manifest.KnownOrigin(r.Origin) {
			return &MappingError{Legacy: r.Legacy, Reason: fmt.Sprintf("unknown origin %q", r.Origin)}
		}
	case "":
		return &MappingError{Legacy: r.Legacy, Reason: "a package-producing row needs an origin policy (preserve or fixed)"}
	default:
		return &MappingError{Legacy: r.Legacy, Reason: fmt.Sprintf("unknown origin policy %q", r.OriginPolicy)}
	}
	return nil
}
