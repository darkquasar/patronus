package pins

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
)

// Sum returns the "sha256:" + hex digest of data, the pin digest form.
func Sum(data []byte) string {
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// ValidLocation reports whether raw is a plain HTTPS URL: the only location
// a pin, a bundle locator or a resolver request may name (IM-15).
func ValidLocation(raw string) error { return httpsURL(raw) }

// ForPlatform selects the pin that obtains the package on a concrete os/arch
// platform: a set with one platform-independent pin (Platform "") serves every
// platform the package declares; a per-platform set needs the exact entry. The
// error names the set and the platform so a plan can show what was tried.
func ForPlatform(set PinSet, platform string) (Pin, error) {
	if len(set.Pins) == 1 && set.Pins[0].Platform == "" {
		return set.Pins[0], nil
	}
	var have []string
	for _, p := range set.Pins {
		if p.Platform == platform {
			return p, nil
		}
		have = append(have, p.Platform)
	}
	return Pin{}, fmt.Errorf("pin set %s (%s): no pin for platform %s (pinned: %s)", set.Identity, set.Origin, platform, strings.Join(have, ", "))
}
