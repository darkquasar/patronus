package lock

import (
	"encoding/json"
	"fmt"

	"github.com/darkquasar/patronus/internal/manifest"
	"github.com/darkquasar/patronus/internal/nativepi"
	"github.com/darkquasar/patronus/internal/pins"
)

// InstallModelVersion is the lock schema the install model writes (IM-33). The
// v1-v4 reader in this package is unchanged; explicit migration rewrites a
// legacy lock in this form.
const InstallModelVersion = 5

// LockV5 is the install-model lock document. Target keeps its existing
// meaning: a harness name or "all" when the generator knew it, absent
// ("unspecified") for a lock migrated from a legacy document that carried
// none; an absent target is never coerced to "all". A pi package still
// requires a pi-target lock.
type LockV5 struct {
	Version   int       `json:"version"`
	Target    string    `json:"target,omitempty"`
	Profile   string    `json:"profile,omitempty"`
	Generated string    `json:"generated,omitempty"`
	Entries   []EntryV5 `json:"entries"`
}

// EntryV5 extends Entry with the package fields. Source keeps its catalogue
// provenance meaning; Origin is how the package is obtained; Reference is the
// origin reference; PinDigest is the pin digest for placed origins only. The
// legacy Delivery pin is retired and must be absent.
type EntryV5 struct {
	Entry
	Origin    string `json:"origin,omitempty"`
	Reference string `json:"reference,omitempty"`
	PinDigest string `json:"pinDigest,omitempty"`
	// PinStatus is the explicit unresolved representation for a migrated
	// placed entry whose legacy lock carried no payload digest (IM-32: the
	// absence is recorded, the next plan re-obtains). Newly generated placed
	// entries carry PinDigest and no status.
	PinStatus string `json:"pinStatus,omitempty"`
}

// PinStatusUnresolved marks a migrated placed entry lacking pin evidence.
const PinStatusUnresolved = "unresolved"

// knownLockTarget reuses the legacy target rule so the enum stays in one place.
func knownLockTarget(target string) bool {
	return validateTarget(&Lock{Version: TargetVersion, Target: target}) == nil
}

// Marshal renders the lock as indented, deterministic JSON with a trailing
// newline, matching Save.
func (l *LockV5) Marshal() ([]byte, error) {
	out, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

// DecodeV5 parses and validates an install-model lock. Legacy schemas are
// refused with a migration instruction; this reader never interprets them.
func DecodeV5(data []byte) (*LockV5, error) {
	var l LockV5
	if err := json.Unmarshal(data, &l); err != nil {
		return nil, err
	}
	if err := l.Validate(); err != nil {
		return nil, err
	}
	return &l, nil
}

// Validate checks the schema, target and every entry's field combination.
func (l *LockV5) Validate() error {
	switch {
	case l.Version < InstallModelVersion:
		return fmt.Errorf("lock schema v%d predates the install model; run `patronus migrate install-model`", l.Version)
	case l.Version > InstallModelVersion:
		return fmt.Errorf("unsupported lock schema v%d; upgrade patronus", l.Version)
	}
	if l.Target != "" && !knownLockTarget(l.Target) {
		return fmt.Errorf("lock schema v5 target must be a known harness or all when present, got %q", l.Target)
	}
	seen := make(map[string]bool, len(l.Entries))
	for _, e := range l.Entries {
		if seen[e.Name] {
			return fmt.Errorf("lock entry %q: duplicate name", e.Name)
		}
		seen[e.Name] = true
		if err := e.validate(l.Target); err != nil {
			return err
		}
	}
	return nil
}

func (e EntryV5) validate(target string) error {
	if e.Name == "" {
		return fmt.Errorf("lock entry without a name")
	}
	if e.Source == "" {
		return fmt.Errorf("lock entry %q: missing catalogue source", e.Name)
	}
	if e.Delivery != nil {
		return fmt.Errorf("lock entry %q: the legacy directory pin is retired; run `patronus migrate install-model`", e.Name)
	}
	if e.TarballSha256 != "" && !pins.ValidDigest(e.TarballSha256) {
		return fmt.Errorf("lock entry %q: tarball digest %q is not sha256:<64 hex>", e.Name, e.TarballSha256)
	}
	switch e.Kind {
	case "recipe":
		return fmt.Errorf("lock entry %q: kind recipe is retired; run `patronus migrate install-model`", e.Name)
	case string(manifest.FamilyPlugin):
		if e.Origin != "" || e.Reference != "" || e.PinDigest != "" || e.PinStatus != "" || e.NativeSource != "" {
			return fmt.Errorf("lock entry %q: a plugin carries no origin, reference or pin", e.Name)
		}
		if e.SHA256 != "" || e.TarballSha256 != "" {
			return fmt.Errorf("lock entry %q: a plugin is tracked by identity and carries no content digest", e.Name)
		}
		if e.Status != "" && e.Status != StatusVerified && e.Status != StatusUnverified && e.Status != StatusMissing {
			return fmt.Errorf("lock entry %q: unknown plugin status %q", e.Name, e.Status)
		}
		return nil
	case string(manifest.FamilyArtifact):
		if e.Origin != "" || e.Reference != "" || e.PinDigest != "" || e.PinStatus != "" || e.NativeSource != "" {
			return fmt.Errorf("lock entry %q: an artifact carries no origin, reference or pin", e.Name)
		}
		if e.Status != "" {
			return fmt.Errorf("lock entry %q: status applies to plugin entries only", e.Name)
		}
		if !pins.ValidDigest(e.SHA256) {
			return fmt.Errorf("lock entry %q: manifest digest %q is not sha256:<64 hex>", e.Name, e.SHA256)
		}
		return nil
	case string(manifest.FamilyPackage):
	default:
		return fmt.Errorf("lock entry %q: unknown kind %q (want artifact, package or plugin)", e.Name, e.Kind)
	}
	if e.Status != "" {
		return fmt.Errorf("lock entry %q: status applies to plugin entries only", e.Name)
	}
	if !pins.ValidDigest(e.SHA256) {
		return fmt.Errorf("lock entry %q: manifest digest %q is not sha256:<64 hex>", e.Name, e.SHA256)
	}
	if !manifest.KnownOrigin(e.Origin) {
		return fmt.Errorf("lock entry %q: unknown origin %q", e.Name, e.Origin)
	}
	if e.Reference == "" {
		return fmt.Errorf("lock entry %q: missing origin reference", e.Name)
	}
	if e.PinStatus != "" && e.PinStatus != PinStatusUnresolved {
		return fmt.Errorf("lock entry %q: unknown pin status %q (only %q is defined)", e.Name, e.PinStatus, PinStatusUnresolved)
	}
	if manifest.PlacedOrigin(e.Origin) {
		switch {
		case e.PinDigest != "" && e.PinStatus != "":
			return fmt.Errorf("lock entry %q: a pin digest and pin status %s are exclusive", e.Name, e.PinStatus)
		case e.PinDigest != "" && !pins.ValidDigest(e.PinDigest):
			return fmt.Errorf("lock entry %q: pin digest %q is not sha256:<64 hex>", e.Name, e.PinDigest)
		case e.PinDigest == "" && e.PinStatus != PinStatusUnresolved:
			return fmt.Errorf("lock entry %q: placed origin %s requires a sha256 pin digest, or pinStatus %q for a migrated entry whose legacy lock carried none", e.Name, e.Origin, PinStatusUnresolved)
		}
	} else if e.PinDigest != "" || e.PinStatus != "" {
		return fmt.Errorf("lock entry %q: delegated origin %s records no pin digest or pin status (the manager verifies its own bytes)", e.Name, e.Origin)
	}
	if e.Origin == manifest.OriginPi {
		if e.NativeSource == "" || target != "pi" {
			return fmt.Errorf("lock entry %q: a pi package requires a native source in a pi-target lock", e.Name)
		}
		if _, _, err := nativepi.ParseSource(e.NativeSource); err != nil {
			return fmt.Errorf("lock entry %q: %w", e.Name, err)
		}
		if e.NativeSource != e.Reference {
			return fmt.Errorf("lock entry %q: native source %q disagrees with reference %q", e.Name, e.NativeSource, e.Reference)
		}
	} else if e.NativeSource != "" {
		return fmt.Errorf("lock entry %q: native source belongs to the pi origin, not %s", e.Name, e.Origin)
	}
	return nil
}
