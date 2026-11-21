package userconfig

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/darkquasar/patronus/internal/manifest"
)

func writeConfig(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestLoadMissingFileMeansAuthorOrder: no user configuration means no
// preference order, so selection falls through to the author's order.
func TestLoadMissingFileMeansAuthorOrder(t *testing.T) {
	cfg, err := Load(filepath.Join(t.TempDir(), "absent", "config.toml"))
	if err != nil {
		t.Fatalf("missing config is not an error: %v", err)
	}
	if cfg == nil || len(cfg.OriginPreferences) != 0 {
		t.Fatalf("missing config must yield an empty preference order, got %+v", cfg)
	}
}

// TestLoadParsesOrderedOriginPreferences: the order is kept as written and
// other keys of the Patronus configuration are left alone.
func TestLoadParsesOrderedOriginPreferences(t *testing.T) {
	path := writeConfig(t, "# patronus user configuration\norigin_preferences = [\"brew\", \"npm\", \"github\"]\n\n[other]\nkey = 1\n")
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if want := []string{"brew", "npm", "github"}; !reflect.DeepEqual(cfg.OriginPreferences, want) {
		t.Fatalf("OriginPreferences = %v, want %v", cfg.OriginPreferences, want)
	}
	empty, err := Load(writeConfig(t, "[other]\nkey = 1\n"))
	if err != nil || len(empty.OriginPreferences) != 0 {
		t.Fatalf("config without preferences: %+v, %v", empty, err)
	}
}

// TestLoadRejectsUnknownAndRepeatedOrigins: an origin outside the closed set
// fails parsing (never a silent skip), naming the identifier; a repeated
// origin is an authoring error too.
func TestLoadRejectsUnknownAndRepeatedOrigins(t *testing.T) {
	_, err := Load(writeConfig(t, "origin_preferences = [\"brew\", \"cargo\"]\n"))
	var unknown *manifest.UnknownOriginError
	if err == nil || !errors.As(err, &unknown) || unknown.Origin != "cargo" || !strings.Contains(err.Error(), "origin_preferences") {
		t.Fatalf("unknown origin accepted or not attributed: %v", err)
	}
	if _, err := Load(writeConfig(t, "origin_preferences = [\"brew\", \"brew\"]\n")); err == nil || !strings.Contains(err.Error(), "brew") {
		t.Fatalf("repeated origin accepted: %v", err)
	}
	if _, err := Load(writeConfig(t, "origin_preferences = \"brew\"\n")); err == nil {
		t.Fatal("non-list preference accepted")
	}
	if _, err := Load(writeConfig(t, "origin_preferences = [\"brew\"\n")); err == nil {
		t.Fatal("malformed TOML accepted")
	}
}

// TestDefaultPathIsUnderPatronusHome: the configuration lives beside the
// other Patronus user files, independent of any harness configuration.
func TestDefaultPathIsUnderPatronusHome(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	path, err := DefaultPath()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(os.Getenv("HOME"), ".patronus", "config.toml"); path != want {
		t.Fatalf("DefaultPath = %q, want %q", path, want)
	}
}
