package manifest_test

import (
	"strings"
	"testing"

	"github.com/darkquasar/patronus/internal/requires"
)

// TestLegacyClosureRejectsQualifiedEdge pins the hard-cut boundary from outside
// the manifest package: the legacy closure validator does not understand a
// family-qualified requires edge. It lives in an external test package because
// requires imports manifest.
func TestLegacyClosureRejectsQualifiedEdge(t *testing.T) {
	items := map[string][]string{
		"memory-engram-fixture": {"package:engram-fixture:brew"},
		"engram-fixture":        nil,
	}
	deps := func(name string) ([]string, bool) { d, ok := items[name]; return d, ok }
	err := requires.Validate([]string{"memory-engram-fixture", "engram-fixture"}, deps)
	if err == nil || !strings.Contains(err.Error(), "package:engram-fixture:brew") {
		t.Fatalf("legacy closure validator accepted a qualified edge: %v", err)
	}
}
