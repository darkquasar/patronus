package pins

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
)

// IntegrityError reports a pin set whose mark is missing, malformed or does not
// match its content. Identity names the pin set (the origin identity).
type IntegrityError struct {
	Identity string
	Origin   string
	Expected string // the recorded mark ("" when missing)
	Computed string // the mark over the current content
	Missing  bool
	Reason   string
}

func (e *IntegrityError) Error() string {
	switch {
	case e.Missing:
		return fmt.Sprintf("pin set %s (%s): integrity mark missing; regenerate the pins", e.Identity, e.Origin)
	case e.Reason != "":
		return fmt.Sprintf("pin set %s (%s): %s", e.Identity, e.Origin, e.Reason)
	default:
		return fmt.Sprintf("pin set %s (%s): integrity mark %s does not match its pins (computed %s); the pin data was edited after generation", e.Identity, e.Origin, e.Expected, e.Computed)
	}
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
		out[i] = toMap(p)
	}
	return out
}

// Canonical returns the versioned canonical JSON encoding the integrity mark
// covers: sorted keys, sorted platforms, pins ordered by platform/URL/member,
// and no integrity field.
func Canonical(s PinSet) ([]byte, error) {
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

// Mark returns a copy of s with Integrity set to its computed mark.
func Mark(s PinSet) (PinSet, error) {
	mark, err := Integrity(s)
	if err != nil {
		return PinSet{}, err
	}
	s.Integrity = mark
	return s, nil
}

// ValidateIntegrity verifies the recorded mark offline against the pin set's
// current content. A missing or malformed mark fails distinctly from an
// altered one.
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
	if computed != s.Integrity {
		return &IntegrityError{Identity: s.Identity, Origin: s.Origin, Expected: s.Integrity, Computed: computed}
	}
	return nil
}
