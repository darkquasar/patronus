package state

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/darkquasar/patronus/internal/diff"
	"github.com/darkquasar/patronus/internal/nativepi"
)

func fixtureStateV3() StateV3 {
	digest := "sha256:" + strings.Repeat("ab", 32)
	return StateV3{
		Version: InstallModelVersion,
		Items: []ItemV3{
			{
				Item:            Item{Artifact: "engram-fixture", Tool: "all", Scope: "global", InstalledAt: "2026-11-20T00:00:00Z", Files: []FileState{{Path: "/home/fx/.patronus/bin/engram-fixture", Action: "CREATE", Checksum: digest}}},
				Family:          "package",
				Origin:          "github",
				Reference:       "fixture-org/engram-fixture@v1.0.0",
				ObservedVersion: "1.0.0",
				Commands:        []CommandPath{{Name: "engram-fixture", Path: "/home/fx/.patronus/bin/engram-fixture"}},
				Verification:    VerificationVerified,
				Dependencies:    []string{"package:fixture-dep"},
				Dependents: []Dependent{
					{Root: "/proj/a", Scope: "project", Target: "claude", Artifact: "memory-engram-fixture", Source: "registry", Digest: digest, Status: DependentPending},
					{Scope: "global", Target: "codex", Artifact: "memory-engram-fixture", Export: "engram-fixture", Source: "registry", Digest: digest, Status: DependentVerified},
				},
			},
			{
				Item:         Item{Artifact: "fixture-kit", Tool: "all", Scope: "global"},
				Family:       "package",
				Origin:       "patronus",
				Reference:    "fixture-kit@1.0.0",
				Verification: VerificationPending,
				Tree: []TreeEntry{
					{Path: "bin/fixture-kit", SHA256: digest, Executable: true, Status: TreeVerified, PreviouslyOwned: true, PriorSHA256: "sha256:" + strings.Repeat("cd", 32)},
					{Path: "README.md", SHA256: digest, Executable: false, Status: TreePending, PreviouslyOwned: false},
				},
			},
			{
				Item: Item{Artifact: "memory-engram-fixture", Tool: "claude", Scope: "project", Root: "/proj/a", Files: []FileState{{
					Path: "/proj/a/.mcp.json", Action: "MERGE", Checksum: digest,
					Setting: &diff.SettingEdit{Target: diff.FileTargetRef{File: ".mcp.json", Format: "json"}, Dotted: "mcpServers.engram-fixture", ScalarValue: map[string]any{"command": "/home/fx/.patronus/bin/engram-fixture"}, PriorValue: nil, PriorPresent: false, PruneEmptyParent: true},
				}}},
				Family: "artifact",
			},
			{
				Item: Item{Artifact: "fx-pi-pkg", Tool: "pi", Scope: "global", Root: "/home/fx/.pi/agent", Native: &nativepi.Record{
					Operation:  nativepi.Operation{Identity: nativepi.Identity{Name: "fx-pi-pkg", Scope: "global", Root: "/home/fx/.pi/agent", AgentRoot: "/home/fx/.pi/agent"}, Kind: "install", Source: "npm:fx-pi-pkg@1.0.0"},
					Provenance: "installed",
					Observed:   nativepi.Observation{Status: "present", Source: "npm:fx-pi-pkg@1.0.0", Version: "1.0.0"},
					Outcome:    "ok",
				}},
				Family:       "package",
				Origin:       "pi",
				Reference:    "npm:fx-pi-pkg@1.0.0",
				Verification: VerificationDelegated,
			},
		},
	}
}

// TestStateV3RoundTripPreservesEvidence: every v3 field, explicit false
// values, scalar priors and the native Pi root identity survive encode/decode.
func TestStateV3RoundTripPreservesEvidence(t *testing.T) {
	doc := fixtureStateV3()
	data, err := doc.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, want := range []string{`"version": 3`, `"family": "package"`, `"origin": "github"`, `"executable": false`, `"previouslyOwned": false`, `"PriorPresent": false`, `"status": "pending"`, `"root": "/proj/a"`, `"export": "engram-fixture"`, `"root": "/home/fx/.pi/agent"`, `"verification": "delegated"`} {
		if !strings.Contains(text, want) {
			t.Errorf("encoded state lacks %s", want)
		}
	}
	if strings.Contains(text, `"dependents": null`) || strings.Contains(text, `"tree": null`) {
		t.Errorf("empty v3 fields were not omitted:\n%s", text)
	}
	back, err := DecodeV3(data)
	if err != nil {
		t.Fatalf("DecodeV3: %v", err)
	}
	if !reflect.DeepEqual(back, &doc) {
		t.Fatalf("round-trip changed the document:\n%s", text)
	}
	if back.Items[3].Native.Operation.Identity.Root != "/home/fx/.pi/agent" || back.Items[2].Files[0].Setting.PriorPresent || back.Items[2].Files[0].Setting.PriorValue != nil {
		t.Fatalf("prior/identity evidence altered: %+v", back.Items[2].Files[0].Setting)
	}

	// The existing v2 reader keeps its behaviour: a v3 document is refused.
	path := filepath.Join(t.TempDir(), "state.json")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "unsupported state version 3") {
		t.Fatalf("legacy Load accepted a v3 document: %v", err)
	}
}

// TestStateV3DecodeRejections: version, enumerations and reverse-reference
// keys are validated on decode.
func TestStateV3DecodeRejections(t *testing.T) {
	cases := map[string]struct {
		edit func(*StateV3)
		want string
	}{
		"legacy-version":         {func(s *StateV3) { s.Version = 2 }, "migrate"},
		"unknown-family":         {func(s *StateV3) { s.Items[0].Family = "recipe" }, "recipe"},
		"unknown-origin":         {func(s *StateV3) { s.Items[0].Origin = "cargo" }, "cargo"},
		"artifact-with-origin":   {func(s *StateV3) { s.Items[2].Origin = "github" }, "memory-engram-fixture"},
		"unknown-verification":   {func(s *StateV3) { s.Items[0].Verification = "trusted" }, "trusted"},
		"unknown-tree-status":    {func(s *StateV3) { s.Items[1].Tree[1].Status = "done" }, "done"},
		"tree-escaping-path":     {func(s *StateV3) { s.Items[1].Tree[1].Path = "../x" }, "../x"},
		"tree-duplicate-path":    {func(s *StateV3) { s.Items[1].Tree[1].Path = s.Items[1].Tree[0].Path }, "bin/fixture-kit"},
		"tree-bad-digest":        {func(s *StateV3) { s.Items[1].Tree[1].SHA256 = "abc" }, "README.md"},
		"dependent-no-root":      {func(s *StateV3) { s.Items[0].Dependents[0].Root = "" }, "project"},
		"dependent-global-root":  {func(s *StateV3) { s.Items[0].Dependents[1].Root = "/x" }, "global"},
		"dependent-no-target":    {func(s *StateV3) { s.Items[0].Dependents[0].Target = "" }, "target"},
		"dependent-no-artifact":  {func(s *StateV3) { s.Items[0].Dependents[0].Artifact = "" }, "artifact"},
		"dependent-bad-status":   {func(s *StateV3) { s.Items[0].Dependents[0].Status = "maybe" }, "maybe"},
		"dependent-duplicate":    {func(s *StateV3) { s.Items[0].Dependents[1] = s.Items[0].Dependents[0] }, "memory-engram-fixture"},
		"unqualified-dependency": {func(s *StateV3) { s.Items[0].Dependencies[0] = "fixture-dep" }, "fixture-dep"},
		"duplicate-command":      {func(s *StateV3) { s.Items[0].Commands = append(s.Items[0].Commands, s.Items[0].Commands[0]) }, "engram-fixture"},
		"native-wrong-tool":      {func(s *StateV3) { s.Items[3].Tool = "codex" }, "fx-pi-pkg"},
		"native-root-mismatch":   {func(s *StateV3) { s.Items[3].Root = "/elsewhere" }, "fx-pi-pkg"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			s := fixtureStateV3()
			tc.edit(&s)
			data, err := s.Marshal()
			if err != nil {
				t.Fatal(err)
			}
			_, err = DecodeV3(data)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %v does not name %q", err, tc.want)
			}
		})
	}
}
