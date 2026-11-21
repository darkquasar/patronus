package manifest

import (
	"strings"
	"testing"
)

// TestExactVersionByManager (finding 10): each manager has its own exact
// version rule. A selector that can resolve to more than one release (partial
// npm versions, wildcards, range operators, floating words) is rejected.
func TestExactVersionByManager(t *testing.T) {
	accept := map[string][]string{
		OriginNpm:  {"1.2.3", "0.0.1", "1.2.3-beta.1", "1.2.3-rc.1+build.5"},
		OriginUv:   {"6.0", "1.2.3", "1.2.3rc1", "2024.1.0.post1", "1.0.0.dev3", "1!2.0"},
		OriginMise: {"22.1", "3.12.1", "1.2.3-rc1", "2024.11.1"},
	}
	reject := map[string][]string{
		OriginNpm:  {"", "1", "1.2", "1.x", "1.2.x", "latest", "^1.2.3", "~1.2.3", ">=1.0.0", "1.2.3 || 2.0.0", "v1.2.3", "01.2.3", "1.2.3-01"},
		OriginUv:   {"", "1", "1.*", "1.x", "==1.2.3", ">=1.2", "~=1.2", "latest", "1.2.3,<2", "v1.2.3", "1.2.3+bad meta"},
		OriginMise: {"", "1", "latest", "lts", "lts-hydrogen", "1.x", "1.X", "22.*", "*", "^22.1", "~22.1", ">=22", "22.1 || 23", "latest.1", "lts/hydrogen"},
	}
	for manager, versions := range accept {
		for _, v := range versions {
			if !ExactVersionFor(manager, v) {
				t.Errorf("%s: exact version %q rejected", manager, v)
			}
		}
	}
	for manager, versions := range reject {
		for _, v := range versions {
			if ExactVersionFor(manager, v) {
				t.Errorf("%s: floating selector %q accepted", manager, v)
			}
		}
	}
	if ExactVersionFor("cargo", "1.2.3") {
		t.Error("unknown manager accepted a version")
	}
}

// TestManagerAndRunnerVersionsAreExactThroughDecoders: the manager rules apply
// to from.<manager>.version and to MCP runner references by tool.
func TestManagerAndRunnerVersionsAreExactThroughDecoders(t *testing.T) {
	delegated := `apiVersion: patronus/v4
family: package
role: tools
name: fixture-cli
version: 2.0.0
description: invented delegated tool
from:
  npm:
    reference: "@fixture/cli"
    version: 2.0.0
  uv:
    reference: fixture-cli
    version: 2.0.0
  mise:
    reference: fixture-cli
    version: 2.0.0
prefer: [npm, uv, mise]
platforms: [linux, darwin]
commands:
  - name: fixture-cli
`
	if _, err := DecodePackage([]byte(delegated)); err != nil {
		t.Fatalf("exact versions rejected: %v", err)
	}
	cases := map[string]struct{ old, replacement, want string }{
		"npm-major-only":  {"    reference: \"@fixture/cli\"\n    version: 2.0.0\n", "    reference: \"@fixture/cli\"\n    version: 2\n", "npm"},
		"npm-major-minor": {"    reference: \"@fixture/cli\"\n    version: 2.0.0\n", "    reference: \"@fixture/cli\"\n    version: \"2.0\"\n", "npm"},
		"npm-wildcard":    {"    reference: \"@fixture/cli\"\n    version: 2.0.0\n", "    reference: \"@fixture/cli\"\n    version: 2.x\n", "npm"},
		"npm-caret":       {"    reference: \"@fixture/cli\"\n    version: 2.0.0\n", "    reference: \"@fixture/cli\"\n    version: ^2.0.0\n", "npm"},
		"uv-specifier":    {"  uv:\n    reference: fixture-cli\n    version: 2.0.0\n", "  uv:\n    reference: fixture-cli\n    version: ==2.0.0\n", "uv"},
		"uv-wildcard":     {"  uv:\n    reference: fixture-cli\n    version: 2.0.0\n", "  uv:\n    reference: fixture-cli\n    version: 2.*\n", "uv"},
		"mise-lts":        {"  mise:\n    reference: fixture-cli\n    version: 2.0.0\n", "  mise:\n    reference: fixture-cli\n    version: lts\n", "mise"},
		"mise-major-only": {"  mise:\n    reference: fixture-cli\n    version: 2.0.0\n", "  mise:\n    reference: fixture-cli\n    version: 2\n", "mise"},
		"mise-x-segment":  {"  mise:\n    reference: fixture-cli\n    version: 2.0.0\n", "  mise:\n    reference: fixture-cli\n    version: 2.x\n", "mise"},
		"mise-latest":     {"  mise:\n    reference: fixture-cli\n    version: 2.0.0\n", "  mise:\n    reference: fixture-cli\n    version: latest\n", "mise"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := DecodePackage([]byte(mutateYAML(delegated, tc.old, tc.replacement)))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("floating %s version accepted or not attributed: %v", tc.want, err)
			}
		})
	}

	runner := `apiVersion: patronus/v2
family: artifact
type: mcp
role: tools
name: fixture-runner-mcp
version: 1.0.0
description: invented runner-launched server
targets: [claude]
needs: [npx]
mcp:
  transport: stdio
  runner:
    tool: npx
    reference: "@fixture/mcp-server"
    version: 3.1.4
`
	for name, version := range map[string]string{"runner-npm-major": "3", "runner-npm-minor": "\"3.1\"", "runner-npm-wildcard": "3.x", "runner-npm-caret": "^3.1.4"} {
		t.Run(name, func(t *testing.T) {
			_, err := DecodeInstallModelArtifact([]byte(mutateYAML(runner, "    version: 3.1.4\n", "    version: "+version+"\n")))
			if err == nil || !strings.Contains(err.Error(), "@fixture/mcp-server") {
				t.Fatalf("floating runner version accepted or not attributed: %v", err)
			}
		})
	}
	uvx := mutateYAML(mutateYAML(mutateYAML(runner, "needs: [npx]", "needs: [uvx]"), "    tool: npx\n", "    tool: uvx\n"), "    version: 3.1.4\n", "    version: 3.1.4rc1\n")
	if _, err := DecodeInstallModelArtifact([]byte(uvx)); err != nil {
		t.Fatalf("exact PEP 440 uvx runner version rejected: %v", err)
	}
	if _, err := DecodeInstallModelArtifact([]byte(mutateYAML(uvx, "    version: 3.1.4rc1\n", "    version: 3.*\n"))); err == nil || !strings.Contains(err.Error(), "@fixture/mcp-server") {
		t.Fatalf("wildcard uvx runner version accepted: %v", err)
	}
	if _, err := DecodeInstallModelArtifact([]byte(mutateYAML(mutateYAML(runner, "needs: [npx]", "needs: [cargo-run]"), "    tool: npx\n", "    tool: cargo-run\n"))); err == nil || !strings.Contains(err.Error(), "cargo-run") {
		t.Fatalf("unknown runner tool accepted: %v", err)
	}
}
