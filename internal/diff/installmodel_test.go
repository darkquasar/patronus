package diff

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// TestPackageIntentRoundTripKeepsExplicitFalse: the plan-level package intent
// (origin, placement, platform, block reason, pending classification and tree
// members with executable intent) round-trips through JSON without losing
// explicit false values.
func TestPackageIntentRoundTripKeepsExplicitFalse(t *testing.T) {
	in := PackageIntent{
		Package:   "fixture-kit",
		Origin:    "patronus",
		Reference: "fixture-kit@1.0.0",
		Placement: "tree",
		Platform:  "darwin/arm64",
		Pending:   true,
		Members: []TreeMember{
			{Path: "bin/fixture-kit", SHA256: "sha256:" + strings.Repeat("ab", 32), Executable: true},
			{Path: "README.md", SHA256: "sha256:" + strings.Repeat("cd", 32), Executable: false},
		},
		Commands:   []CommandMaterialization{{Package: "fixture-kit", Export: "", Pending: true}},
		Advisories: []Advisory{{Kind: AdvisoryUsage, Text: "fixture-kit up"}, {Kind: AdvisoryUninstall, Text: "brew uninstall x"}},
	}
	data, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"executable":false`, `"pending":true`, `"placement":"tree"`, `"kind":"usage"`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("json lacks %s: %s", want, data)
		}
	}
	if strings.Contains(string(data), `"blocked"`) {
		t.Errorf("nil block was encoded: %s", data)
	}
	var out PackageIntent
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(in, out) {
		t.Fatalf("round-trip changed intent: %+v", out)
	}
	if got := in.Commands[0].String(); got != "{package:fixture-kit:command}" {
		t.Fatalf("pending command renders %q, want the symbolic reference", got)
	}
	resolved := CommandMaterialization{Package: "fixture-cli", Export: "fixture-cli-mcp", Path: "/opt/fixture/bin/fixture-cli-mcp"}
	if resolved.String() != "/opt/fixture/bin/fixture-cli-mcp" {
		t.Fatalf("resolved command renders %q", resolved.String())
	}
}

// TestBlockReasonsAreClosed: a blocked plan item names a known reason and the
// platforms/origins/tools tried, so renderers never guess.
func TestBlockReasonsAreClosed(t *testing.T) {
	b := Block{Reason: BlockPlatform, Detail: "host linux/amd64 is outside the declared platforms", Tried: []string{"darwin/arm64"}}
	if err := b.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, reason := range []string{BlockNeed, BlockPlatform, BlockOrigin, BlockConsent, BlockOwnership, BlockRoot, BlockVerification} {
		if err := (Block{Reason: reason, Detail: "x"}).Validate(); err != nil {
			t.Errorf("%s: %v", reason, err)
		}
	}
	if err := (Block{Reason: "vibes", Detail: "x"}).Validate(); err == nil || !strings.Contains(err.Error(), "vibes") {
		t.Fatalf("unknown reason accepted: %v", err)
	}
	if err := (Block{Reason: BlockNeed}).Validate(); err == nil {
		t.Fatal("block without detail accepted")
	}
	data, _ := json.Marshal(PackageIntent{Package: "x", Origin: "github", Blocked: &b})
	if !strings.Contains(string(data), `"blocked":{"reason":"platform"`) {
		t.Fatalf("block not encoded: %s", data)
	}
	if err := (Advisory{Kind: "exec", Text: "rm -rf"}).Validate(); err == nil {
		t.Fatal("unknown advisory kind accepted")
	}
}
