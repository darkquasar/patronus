// Package userconfig parses the Patronus user configuration file,
// ~/.patronus/config.toml (plan "Preferences"). It is read independently of
// any harness configuration. The only setting the install model consumes is
// the optional ordered origin preference list.
package userconfig

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/pelletier/go-toml/v2"

	"github.com/darkquasar/patronus/internal/manifest"
)

// Config is the parsed user configuration.
type Config struct {
	// OriginPreferences is the user's ordered origin preference (IM-24): the
	// first declared origin whose implied need is present wins before the
	// author's order. Empty means author order. Every entry is in the closed
	// origin set; an origin a package does not declare is skipped at
	// selection time, not here.
	OriginPreferences []string `toml:"origin_preferences"`
}

// Load reads the configuration at path. A missing file is not an error: it
// yields an empty configuration, so selection uses author order. Unknown or
// repeated origin identifiers fail parsing; other keys are left to their
// owners.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return &Config{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("user config %s: %w", path, err)
	}
	var cfg Config
	if err := toml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("user config %s: %w", path, err)
	}
	seen := make(map[string]bool, len(cfg.OriginPreferences))
	for _, origin := range cfg.OriginPreferences {
		if !manifest.KnownOrigin(origin) {
			return nil, fmt.Errorf("user config %s: %w", path, &manifest.UnknownOriginError{Origin: origin, Where: "origin_preferences"})
		}
		if seen[origin] {
			return nil, fmt.Errorf("user config %s: origin_preferences repeats %q", path, origin)
		}
		seen[origin] = true
	}
	return &cfg, nil
}

// DefaultPath returns ~/.patronus/config.toml.
func DefaultPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".patronus", "config.toml"), nil
}
