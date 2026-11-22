package provision

import (
	"os"
	"testing"

	"github.com/darkquasar/patronus/internal/pinauthoring/fixture"
)

// TestMain lets this test binary act as the gh process double when a test
// re-executes it from PATH (fixture.InstallGhDouble); otherwise it runs the
// tests. No test here invokes the real gh.
func TestMain(m *testing.M) {
	fixture.GhDoubleMain()
	os.Exit(m.Run())
}
