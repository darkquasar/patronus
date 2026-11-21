package manifest

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// TestExecutorCommandsMustUseRunner (finding 9): every spelling of a package
// executor (npx, pnpx, bunx, uvx, pipx, uv run, uv tool run) is a runner
// invocation and must use the pinned runner block (IM-08, AC-05); a bare
// command naming one is rejected pointing to runner. Ordinary host commands
// are bare executable names, in the command and in needs.
func TestExecutorCommandsMustUseRunner(t *testing.T) {
	bare := func(command, need string, args string) string {
		src := mutateYAML(fixtureMcpArtifactYAML, "command: \"{package:engram-fixture:command}\"", "command: "+command)
		src = mutateYAML(src, "requires: [package:engram-fixture:brew]\n", "needs: ["+need+"]\n")
		return mutateYAML(src, "    - --stdio\n    - {claude: claude-code, codex: codex}\n", args)
	}
	floating := "    - \"@fixture/mcp-server@latest\"\n"
	for _, executor := range []string{"npx", "pnpx", "bunx", "uvx", "pipx"} {
		t.Run(executor, func(t *testing.T) {
			_, err := DecodeInstallModelArtifact([]byte(bare(executor, executor, floating)))
			if err == nil || !strings.Contains(err.Error(), "runner") || !strings.Contains(err.Error(), executor) {
				t.Fatalf("bare executor %s accepted or diagnostic does not point to runner: %v", executor, err)
			}
		})
	}
	for name, args := range map[string]string{"uv-run": "    - run\n    - fixture-server\n", "uv-tool-run": "    - tool\n    - run\n    - --from\n    - \"git+https://fixture.invalid/serena\"\n    - serena\n"} {
		t.Run(name, func(t *testing.T) {
			_, err := DecodeInstallModelArtifact([]byte(bare("uv", "uv", args)))
			if err == nil || !strings.Contains(err.Error(), "runner") {
				t.Fatalf("%s form accepted as a host command: %v", name, err)
			}
		})
	}
	for name, command := range map[string]string{"relative-path": "bin/server", "absolute-path": "/usr/local/bin/server", "backslash-path": "tools\\server.exe"} {
		t.Run(name, func(t *testing.T) {
			_, err := DecodeInstallModelArtifact([]byte(bare("'"+command+"'", "fixture-host-cli", "    - --stdio\n")))
			if err == nil || !strings.Contains(err.Error(), "bare executable name") {
				t.Fatalf("path-bearing command %q accepted: %v", command, err)
			}
		})
	}
	if _, err := DecodeInstallModelArtifact([]byte(bare("fixture-host-cli", "fixture-host-cli", "    - --stdio\n"))); err != nil {
		t.Fatalf("bare host command rejected: %v", err)
	}
	pkg := mutateYAML(fixturePackageYAML, "suggests: [git]\n", "needs: [tools/helper]\n")
	if _, err := DecodePackage([]byte(pkg)); err == nil || !strings.Contains(err.Error(), "tools/helper") {
		t.Fatalf("relative path accepted as a package need: %v", err)
	}
}

// TestCatalogueNameGrammar (finding 29): declaration names and reference
// names share one grammar, so every accepted name is addressable by the
// reference syntax; a self-reference to the default command needs an export.
func TestCatalogueNameGrammar(t *testing.T) {
	for _, name := range []string{"a:b", "Engram", "engram fixture", "-engram", "engram{x}", "engram@codex"} {
		if ValidCatalogName(name) {
			t.Errorf("name %q accepted by the grammar", name)
		}
		if _, err := DecodePackage([]byte(mutateYAML(fixturePackageYAML, "name: engram-fixture\n", "name: '"+name+"'\n"))); err == nil || !strings.Contains(err.Error(), "name") {
			t.Errorf("package name %q accepted: %v", name, err)
		}
		if _, err := DecodeInstallModelArtifact([]byte(mutateYAML(fixtureMcpArtifactYAML, "name: memory-engram-fixture\n", "name: '"+name+"'\n"))); err == nil || !strings.Contains(err.Error(), "name") {
			t.Errorf("artifact name %q accepted: %v", name, err)
		}
	}
	for _, name := range []string{"engram-fixture", "tk", "ticket.pi", "x_1", "0day"} {
		if !ValidCatalogName(name) {
			t.Errorf("name %q rejected by the grammar", name)
		}
	}
	if _, err := ParseRequirement("package:Engram:brew"); err == nil {
		t.Error("requirement with a name outside the grammar accepted")
	}
	if _, err := ParseCommandReference("{package:Engram:command}"); err == nil {
		t.Error("command reference with a name outside the grammar accepted")
	}
	noExport := mutateYAML(mutateYAML(fixturePackageYAML, "commands:\n  - name: engram-fixture\n", ""), "placement:\n  mode: binary\n", "placement:\n  mode: tree\n  destination: ~/.patronus/engram\n")
	noExport += "usage: \"run {package:engram-fixture:command} serve\"\n"
	if _, err := DecodePackage([]byte(noExport)); err == nil || !strings.Contains(err.Error(), "command") {
		t.Fatalf("self-reference to a default export the package does not declare accepted: %v", err)
	}
}

// TestPerHarnessArgumentsAreValidatedAndComplete (finding 21): every mapped
// value is validated like a literal, a per-harness argument supplies a value
// for every declared target, and the scalar/mapping union round-trips JSON.
func TestPerHarnessArgumentsAreValidatedAndComplete(t *testing.T) {
	undeclared := mutateYAML(fixtureMcpArtifactYAML, "{claude: claude-code, codex: codex}", "{claude: \"{package:other-fixture:command}\", codex: codex}")
	if _, err := DecodeInstallModelArtifact([]byte(undeclared)); err == nil || !strings.Contains(err.Error(), "other-fixture") {
		t.Fatalf("per-harness value referencing an undeclared package accepted: %v", err)
	}
	malformed := mutateYAML(fixtureMcpArtifactYAML, "{claude: claude-code, codex: codex}", "{claude: \"{package:engram-fixture}\", codex: codex}")
	if _, err := DecodeInstallModelArtifact([]byte(malformed)); err == nil || !strings.Contains(err.Error(), "command reference") {
		t.Fatalf("malformed per-harness value accepted: %v", err)
	}
	partial := mutateYAML(fixtureMcpArtifactYAML, "{claude: claude-code, codex: codex}", "{claude: claude-code}")
	if _, err := DecodeInstallModelArtifact([]byte(partial)); err == nil || !strings.Contains(err.Error(), "codex") {
		t.Fatalf("per-harness argument without a value for every target accepted: %v", err)
	}
	a, err := DecodeInstallModelArtifact([]byte(fixtureMcpArtifactYAML))
	if err != nil {
		t.Fatal(err)
	}
	js, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(js), `"args":["--stdio",{"claude":"claude-code","codex":"codex"}]`) {
		t.Fatalf("JSON does not use the scalar/mapping union: %s", js)
	}
	var back InstallModelArtifact
	if err := json.Unmarshal(js, &back); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(back.Mcp.Args, a.Mcp.Args) {
		t.Fatalf("JSON round-trip changed args: %+v", back.Mcp.Args)
	}
	if err := back.Validate(); err != nil {
		t.Fatalf("JSON-restored artifact invalid: %v", err)
	}
	if err := json.Unmarshal([]byte(`{"transport":"stdio","args":[["a"]]}`), &McpSpec{}); err == nil {
		t.Fatal("JSON list argument accepted")
	}
}

// TestSelectionFlavourUsesKnownHarnessSuffixes (finding 20): only a trailing
// `@<known harness>` is a flavour; a sourced item's Git revision keeps its `@`.
func TestSelectionFlavourUsesKnownHarnessSuffixes(t *testing.T) {
	cases := []struct{ name, base, flavour string }{
		{"engram-fixture@codex", "engram-fixture", "codex"},
		{"git:host/org/repo@v1", "git:host/org/repo@v1", ""},
		{"git:host/org/repo@v1@codex", "git:host/org/repo@v1", "codex"},
		{"a@b.com", "a@b.com", ""},
		{"sandbox@opencode", "sandbox", "opencode"},
		{"ticket@pi", "ticket", "pi"},
		{"plain", "plain", ""},
	}
	for _, tc := range cases {
		s := Selection{Name: tc.name}
		if s.Base() != tc.base || s.Flavour() != tc.flavour {
			t.Errorf("%q: base %q flavour %q, want %q %q", tc.name, s.Base(), s.Flavour(), tc.base, tc.flavour)
		}
	}
}
