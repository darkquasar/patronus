package pins

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// IntegrityError reports a pin set whose mark is missing, malformed or does not
// match its content. Identity names the pin set (the origin identity); Pins
// names the members whose per-pin diagnostic mark disagrees or is missing, so
// an altered multi-platform set reports the platform (or locator) that changed.
type IntegrityError struct {
	Identity string
	Origin   string
	Expected string // the recorded mark ("" when missing)
	Computed string // the mark over the current content
	Missing  bool
	Reason   string
	Pins     []string // platforms (or locators for single pins) whose diagnostic mark disagrees
}

func (e *IntegrityError) Error() string {
	switch {
	case e.Missing && len(e.Pins) > 0:
		return fmt.Sprintf("pin set %s (%s): per-pin integrity marks missing for %s; regenerate the pins", e.Identity, e.Origin, strings.Join(e.Pins, ", "))
	case e.Missing:
		return fmt.Sprintf("pin set %s (%s): integrity mark missing; regenerate the pins", e.Identity, e.Origin)
	case e.Reason != "":
		return fmt.Sprintf("pin set %s (%s): %s", e.Identity, e.Origin, e.Reason)
	case len(e.Pins) > 0:
		return fmt.Sprintf("pin set %s (%s): integrity mark %s does not match its pins (computed %s); altered pin(s): %s", e.Identity, e.Origin, e.Expected, e.Computed, strings.Join(e.Pins, ", "))
	default:
		return fmt.Sprintf("pin set %s (%s): integrity mark %s does not match its pins (computed %s); the pin data was edited after generation", e.Identity, e.Origin, e.Expected, e.Computed)
	}
}

// Name returns the diagnostic name of a pin: its platform, or its locator for
// a single platform-independent pin.
func (p Pin) Name() string {
	if p.Platform != "" {
		return p.Platform
	}
	return p.URL
}

// canonicalPin orders the covered fields; maps make the encoder sort keys.
func canonical(s PinSet) map[string]any {
	platforms := append([]string(nil), s.Platforms...)
	sort.Strings(platforms)
	pins := append([]Pin(nil), s.Pins...)
	sort.SliceStable(pins, func(i, j int) bool {
		if pins[i].Platform != pins[j].Platform {
			return pins[i].Platform < pins[j].Platform
		}
		if pins[i].URL != pins[j].URL {
			return pins[i].URL < pins[j].URL
		}
		return pins[i].Member < pins[j].Member
	})
	out := map[string]any{
		"encoding": s.Encoding,
		"origin":   s.Origin,
		"identity": s.Identity,
		"pins":     toMaps(pins),
	}
	if len(platforms) > 0 {
		out["platforms"] = platforms
	}
	if s.Attestations != nil {
		out["attestations"] = toMap(*s.Attestations)
	}
	return out
}

// toMap round-trips a value through JSON into a map so struct field order can
// not influence the encoding; omitempty fields drop out as in the wire form.
func toMap(v any) map[string]any {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err) // the shapes here are plain data; a failure is a programming error
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		panic(err)
	}
	return m
}

func toMaps(pins []Pin) []map[string]any {
	out := make([]map[string]any, len(pins))
	for i, p := range pins {
		p.Integrity = "" // per-pin diagnostic marks are derived, never covered
		out[i] = toMap(p)
	}
	return out
}

// Canonical returns the versioned canonical JSON encoding the integrity mark
// covers: sorted keys, sorted platforms, pins ordered by platform/URL/member,
// and no integrity field.
func Canonical(s PinSet) ([]byte, error) {
	if err := s.checkUTF8(); err != nil {
		return nil, err
	}
	return json.Marshal(canonical(s))
}

// Integrity computes the SHA-256 mark over Canonical(s).
func Integrity(s PinSet) (string, error) {
	canon, err := Canonical(s)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(canon)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

// PinIntegrity computes the per-pin diagnostic mark: SHA-256 over the pin's
// canonical JSON with its own Integrity field excluded. It is derived data
// under the set mark, never covered by it.
func PinIntegrity(p Pin) (string, error) {
	if err := (PinSet{Pins: []Pin{p}}).checkUTF8(); err != nil {
		return "", err
	}
	p.Integrity = ""
	canon, err := json.Marshal(toMap(p))
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(canon)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

// Mark returns a copy of s with Integrity set to its computed mark and every
// pin stamped with its diagnostic mark. The copy shares no mutable member
// with s (platforms, pins, attestation locators and the declaration are all
// copied), so later edits to the input cannot invalidate the marked set.
func Mark(s PinSet) (PinSet, error) {
	s.Platforms = append([]string(nil), s.Platforms...)
	if s.Attestations != nil {
		declaration := *s.Attestations
		s.Attestations = &declaration
	}
	s.Pins = append([]Pin(nil), s.Pins...)
	for i := range s.Pins {
		if s.Pins[i].Attestation != nil {
			locator := *s.Pins[i].Attestation
			s.Pins[i].Attestation = &locator
		}
		mark, err := PinIntegrity(s.Pins[i])
		if err != nil {
			return PinSet{}, err
		}
		s.Pins[i].Integrity = mark
	}
	mark, err := Integrity(s)
	if err != nil {
		return PinSet{}, err
	}
	s.Integrity = mark
	return s, nil
}

// ValidateIntegrity verifies the recorded mark offline against the pin set's
// current content. The set mark is the authority: a missing or malformed mark
// fails distinctly from an altered one, and an altered set names the pins
// whose diagnostic marks disagree. Under a valid set mark, a missing or
// edited per-pin mark is itself reported, naming the pin.
func ValidateIntegrity(s PinSet) error {
	if s.Integrity == "" {
		return &IntegrityError{Identity: s.Identity, Origin: s.Origin, Missing: true}
	}
	if !ValidDigest(s.Integrity) {
		return &IntegrityError{Identity: s.Identity, Origin: s.Origin, Expected: s.Integrity, Reason: fmt.Sprintf("integrity mark %q is not sha256:<64 hex>", s.Integrity)}
	}
	computed, err := Integrity(s)
	if err != nil {
		return err
	}
	var missing, altered []string
	for _, p := range s.Pins {
		if p.Integrity == "" {
			missing = append(missing, p.Name())
			continue
		}
		mark, err := PinIntegrity(p)
		if err != nil {
			return err
		}
		if !ValidDigest(p.Integrity) || mark != p.Integrity {
			altered = append(altered, p.Name())
		}
	}
	if computed != s.Integrity {
		return &IntegrityError{Identity: s.Identity, Origin: s.Origin, Expected: s.Integrity, Computed: computed, Pins: append(altered, missing...)}
	}
	if len(missing) > 0 {
		return &IntegrityError{Identity: s.Identity, Origin: s.Origin, Expected: s.Integrity, Missing: true, Pins: missing}
	}
	if len(altered) > 0 {
		return &IntegrityError{Identity: s.Identity, Origin: s.Origin, Expected: s.Integrity, Computed: computed, Pins: altered, Reason: fmt.Sprintf("per-pin integrity mark edited for %s; regenerate the pins", strings.Join(altered, ", "))}
	}
	return nil
}
