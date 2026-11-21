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
				Switch: &SwitchEvidence{
					PreviousOrigin:   "brew",
					PreviousCommands: []CommandPath{{Name: "engram-fixture", Path: "/opt/homebrew/bin/engram-fixture"}},
				},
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
				TreeRoot:     "/home/fx/.patronus/kits/fixture-kit",
				TreeDirs:     []string{"bin"},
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
			{
				Item:              Item{Artifact: "fixture-cli", Tool: "all", Scope: "global", InstalledAt: "2026-11-20T00:00:00Z"},
				Family:            "package",
				Origin:            "brew",
				Reference:         "fixture-cli",
				ObservedVersion:   "2.0.1",
				Commands:          []CommandPath{{Name: "fixture-cli", Path: "/opt/homebrew/bin/fixture-cli"}},
				Verification:      VerificationDelegated,
				Executed:          []string{"brew", "install", "fixture-org/tap/fixture cli"},
				UninstallAdvisory: []string{"brew uninstall fixture-cli"},
				Migration: &MigrationEvidence{
					Input:    MigrationInputStateV2,
					Legacy:   "fixture-cli",
					Evidence: "install-only",
				},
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
		// Finding 1: verification and ownership are validated together (I-6, IM-14).
		"delegated-claims-verified": {func(s *StateV3) { s.Items[4].Verification = VerificationVerified }, "fixture-cli"},
		"delegated-owns-files": {func(s *StateV3) {
			s.Items[4].Files = []FileState{{Path: "/opt/homebrew/bin/fixture-cli", Action: "CREATE", Checksum: "sha256:" + strings.Repeat("ab", 32)}}
		}, "fixture-cli"},
		"delegated-owns-tree": {func(s *StateV3) {
			s.Items[4].Tree = []TreeEntry{{Path: "bin/x", SHA256: "sha256:" + strings.Repeat("ab", 32), Status: TreeVerified}}
		}, "fixture-cli"},
		"placed-verified-without-digest-evidence": {func(s *StateV3) { s.Items[0].Files = nil }, "engram-fixture"},
		"placed-verified-with-pending-tree":       {func(s *StateV3) { s.Items[1].Verification = VerificationVerified }, "fixture-kit"},
		"placed-claims-delegated":                 {func(s *StateV3) { s.Items[0].Verification = VerificationDelegated }, "engram-fixture"},
		"package-without-verification":            {func(s *StateV3) { s.Items[0].Verification = "" }, "engram-fixture"},
		"placed-file-without-digest": {func(s *StateV3) {
			s.Items[0].Files[0].Checksum = ""
		}, "engram-fixture"},
		// Finding 14: a tree inventory names its placement root and owned child directories.
		"tree-without-root":      {func(s *StateV3) { s.Items[1].TreeRoot = "" }, "fixture-kit"},
		"tree-relative-root":     {func(s *StateV3) { s.Items[1].TreeRoot = "kits/fixture-kit" }, "fixture-kit"},
		"tree-dir-escapes":       {func(s *StateV3) { s.Items[1].TreeDirs = []string{"../x"} }, "../x"},
		"tree-dir-duplicate":     {func(s *StateV3) { s.Items[1].TreeDirs = []string{"bin", "bin"} }, "bin"},
		"tree-root-on-delegated": {func(s *StateV3) { s.Items[4].TreeRoot = "/opt/x" }, "fixture-cli"},
		// Finding 24: tree inventories share the portable component rules.
		"tree-case-only-directories": {func(s *StateV3) { s.Items[1].Tree[1].Path = "Bin/README.md" }, "Bin"},
		"tree-file-under-file":       {func(s *StateV3) { s.Items[1].Tree[1].Path = "bin/fixture-kit/extra" }, "bin/fixture-kit"},
		"tree-dir-is-a-file":         {func(s *StateV3) { s.Items[1].TreeDirs = []string{"bin/fixture-kit"} }, "bin/fixture-kit"},
		"tree-reserved-basename":     {func(s *StateV3) { s.Items[1].Tree[1].Path = "docs/nul" }, "nul"},
		// Finding 15: exact argv and display-only uninstall advisory live on delegated rows only.
		"executed-on-placed":           {func(s *StateV3) { s.Items[0].Executed = []string{"curl"} }, "engram-fixture"},
		"uninstall-advisory-on-placed": {func(s *StateV3) { s.Items[0].UninstallAdvisory = []string{"rm x"} }, "engram-fixture"},
		"executed-on-native-pi":        {func(s *StateV3) { s.Items[3].Executed = []string{"pi", "install"} }, "fx-pi-pkg"},
		"executed-empty-argument":      {func(s *StateV3) { s.Items[4].Executed = []string{"brew", ""} }, "fixture-cli"},
		// Finding 16: migration evidence and retained switch evidence are coherent.
		"complete-without-confirmation": {func(s *StateV3) { s.Items[4].Migration.DependentsComplete = true }, "fixture-cli"},
		"asserted-root-relative":        {func(s *StateV3) { s.Items[4].Migration.AssertedRoots = []string{"proj/a"} }, "proj/a"},
		"migration-unknown-input":       {func(s *StateV3) { s.Items[4].Migration.Input = "guess" }, "guess"},
		"migration-on-artifact":         {func(s *StateV3) { s.Items[2].Migration = &MigrationEvidence{Input: MigrationInputStateV2} }, "memory-engram-fixture"},
		"switch-same-origin":            {func(s *StateV3) { s.Items[0].Switch.PreviousOrigin = "github" }, "github"},
		"switch-without-commands":       {func(s *StateV3) { s.Items[0].Switch.PreviousCommands = nil }, "engram-fixture"},
		// Finding 17: reverse references carry source identity and digest evidence when finalized.
		"dependent-without-source":          {func(s *StateV3) { s.Items[0].Dependents[0].Source = "" }, "source"},
		"dependent-verified-without-digest": {func(s *StateV3) { s.Items[0].Dependents[1].Digest = "" }, "digest"},
		"dependent-relative-root":           {func(s *StateV3) { s.Items[0].Dependents[0].Root = "proj/a" }, "proj/a"},
		// Finding 19: a Pi package row carries a coherent native record.
		"pi-without-native":         {func(s *StateV3) { s.Items[3].Native = nil }, "fx-pi-pkg"},
		"native-bad-provenance":     {func(s *StateV3) { s.Items[3].Native.Provenance = "guessed" }, "guessed"},
		"native-bad-operation":      {func(s *StateV3) { s.Items[3].Native.Operation.Kind = "upgrade" }, "upgrade"},
		"native-source-other-name":  {func(s *StateV3) { s.Items[3].Native.Operation.Source = "npm:other@1.0.0" }, "other"},
		"native-reference-mismatch": {func(s *StateV3) { s.Items[3].Reference = "npm:fx-pi-pkg@1.0.1" }, "fx-pi-pkg"},
		"native-bad-scope":          {func(s *StateV3) { s.Items[3].Native.Operation.Identity.Scope = "machine" }, "fx-pi-pkg"},
		"native-scope-root-mismatch": {func(s *StateV3) {
			s.Items[3].Native.Operation.Identity.AgentRoot = "/home/fx/.pi/other"
		}, "fx-pi-pkg"},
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

// TestStateV3DecodePreservesPriorEvidence (findings 2 and 22): the v3 reader
// never fabricates an absent prior. An omitted or null PriorPresent, an
// omitted PriorValue and structurally invalid setting evidence are refused;
// an explicit false and an explicit null prior are kept; numeric priors keep
// their exact tokens through decode and re-encode.
func TestStateV3DecodePreservesPriorEvidence(t *testing.T) {
	doc := fixtureStateV3()
	data, err := doc.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.Contains(text, `"PriorValue": null,`) || !strings.Contains(text, `"PriorPresent": false,`) {
		t.Fatalf("fixture does not encode explicit prior evidence:\n%s", text)
	}
	if _, err := DecodeV3(data); err != nil {
		t.Fatalf("explicit false prior rejected: %v", err)
	}
	rejections := map[string]string{
		"omitted-prior-present":   strings.Replace(text, `"PriorPresent": false,`, ``, 1),
		"null-prior-present":      strings.Replace(text, `"PriorPresent": false,`, `"PriorPresent": null,`, 1),
		"omitted-prior-value":     strings.Replace(text, `"PriorValue": null,`, ``, 1),
		"value-with-absent-prior": strings.Replace(text, `"PriorValue": null,`, `"PriorValue": {"command": "old"},`, 1),
		"missing-target-file":     strings.Replace(text, `"File": ".mcp.json"`, `"File": ""`, 1),
	}
	for name, bad := range rejections {
		t.Run(name, func(t *testing.T) {
			if bad == text {
				t.Fatal("fixture mutation did not apply")
			}
			_, err := DecodeV3([]byte(bad))
			if err == nil || !strings.Contains(err.Error(), "memory-engram-fixture") {
				t.Fatalf("prior evidence defect accepted or not attributed: %v", err)
			}
		})
	}
	explicitNull := strings.Replace(text, `"PriorPresent": false,`, `"PriorPresent": true,`, 1)
	back, err := DecodeV3([]byte(explicitNull))
	if err != nil {
		t.Fatalf("explicit null prior rejected: %v", err)
	}
	if st := back.Items[2].Files[0].Setting; !st.PriorPresent || st.PriorValue != nil {
		t.Fatalf("explicit null prior altered: %+v", st)
	}

	numeric := strings.Replace(strings.Replace(text, `"PriorPresent": false,`, `"PriorPresent": true,`, 1), `"PriorValue": null,`, `"PriorValue": {"port": 9007199254740993, "ratio": 0.10},`, 1)
	back, err = DecodeV3([]byte(numeric))
	if err != nil {
		t.Fatalf("numeric prior rejected: %v", err)
	}
	out, err := back.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), `"port": 9007199254740993`) || !strings.Contains(string(out), `"ratio": 0.10`) {
		t.Fatalf("numeric prior tokens changed through decode/encode:\n%s", out)
	}
}

// TestStateV3RecoversTreeFromStateAlone (finding 14): with the catalogue
// absent, serialized state alone locates every tree member and the owned
// child directories, so recovery and removal need no manifest.
func TestStateV3RecoversTreeFromStateAlone(t *testing.T) {
	doc := fixtureStateV3()
	data, err := doc.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"treeRoot": "/home/fx/.patronus/kits/fixture-kit"`) || !strings.Contains(string(data), `"treeDirs": [`) {
		t.Fatalf("tree placement root or directories not serialized:\n%s", data)
	}
	back, err := DecodeV3(data)
	if err != nil {
		t.Fatal(err)
	}
	kit := back.Items[1]
	if got := kit.TreePath(kit.Tree[0].Path); got != "/home/fx/.patronus/kits/fixture-kit/bin/fixture-kit" {
		t.Fatalf("tree member path = %q", got)
	}
	if got := kit.TreePath(kit.TreeDirs[0]); got != "/home/fx/.patronus/kits/fixture-kit/bin" {
		t.Fatalf("owned directory path = %q", got)
	}
	brew := back.Items[4]
	if len(brew.Executed) != 3 || brew.Executed[2] != "fixture-org/tap/fixture cli" || len(brew.UninstallAdvisory) != 1 {
		t.Fatalf("delegated observation lost: %+v", brew)
	}
	if brew.Migration == nil || brew.Migration.DependentsComplete || brew.Migration.RootsConfirmed || brew.Migration.Input != MigrationInputStateV2 {
		t.Fatalf("migration evidence lost: %+v", brew.Migration)
	}
	if !strings.Contains(string(data), `"dependentsComplete": false`) || !strings.Contains(string(data), `"rootsConfirmed": false`) {
		t.Fatalf("recorded migration booleans omitted:\n%s", data)
	}
	if back.Items[0].Switch == nil || back.Items[0].Switch.PreviousOrigin != "brew" || back.Items[0].Switch.PreviousCommands[0].Path != "/opt/homebrew/bin/engram-fixture" {
		t.Fatalf("switch evidence lost: %+v", back.Items[0].Switch)
	}
	// Finding 16: confirmed-empty inventory is an explicit assertion.
	confirmed := fixtureStateV3()
	confirmed.Items[4].Migration = &MigrationEvidence{DependentsComplete: true, RootsConfirmed: true, Input: MigrationInputStateV2, Legacy: "fixture-cli", Evidence: "install-only"}
	data, err = confirmed.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeV3(data); err != nil {
		t.Fatalf("confirmed-empty migration evidence rejected: %v", err)
	}
	partial := fixtureStateV3()
	partial.Items[4].Migration = &MigrationEvidence{DependentsComplete: false, RootsConfirmed: true, AssertedRoots: []string{"/proj/a", "/proj/b"}, Input: MigrationInputStateV2, Legacy: "fixture-cli", Evidence: "install-only"}
	data, err = partial.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeV3(data); err != nil {
		t.Fatalf("partially repaired migration evidence rejected: %v", err)
	}
	// Finding 17: distinct materializations of one consumer are distinct references.
	distinct := fixtureStateV3()
	other := distinct.Items[0].Dependents[0]
	other.Digest = "sha256:" + strings.Repeat("ef", 32)
	distinct.Items[0].Dependents = append(distinct.Items[0].Dependents, other)
	data, err = distinct.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeV3(data); err != nil {
		t.Fatalf("reference with a different materialization digest rejected as duplicate: %v", err)
	}
}
