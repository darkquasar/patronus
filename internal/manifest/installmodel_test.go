package manifest

import (
	"errors"
	"strings"
	"testing"

	"github.com/darkquasar/patronus/internal/requires"
)

// Invented fixtures only (ADR-0002): no real catalogue names or digests.
const fixturePackageYAML = `apiVersion: patronus/v4
family: package
role: memory
name: engram-fixture
version: 1.0.0
description: invented memory engine
from:
  github:
    repository: fixture-org/engram-fixture
    release: v1.0.0
    assets:
      linux/amd64: engram-fixture-linux-amd64.tar.gz
      darwin/arm64: engram-fixture-darwin-arm64.tar.gz
    member: engram-fixture
  brew:
    formula: engram-fixture
    tap: fixture-org/tap
  mise:
    reference: engram-fixture
    version: 1.0.0
prefer: [github, brew, mise]
platforms: [linux/amd64, darwin/arm64]
placement:
  mode: binary
commands:
  - name: engram-fixture
suggests: [git]
`

const fixtureMcpArtifactYAML = `apiVersion: patronus/v2
family: artifact
type: mcp
role: memory
name: memory-engram-fixture
version: 1.0.0
description: invented mcp wiring
targets: [claude, codex]
requires: [package:engram-fixture:brew]
mcp:
  transport: stdio
  command: "{package:engram-fixture:command}"
  args:
    - --stdio
    - {claude: claude-code, codex: codex}
`

const fixtureHostedMcpYAML = `apiVersion: patronus/v2
family: artifact
type: mcp
role: tools
name: fixture-hosted-mcp
version: 1.0.0
description: invented hosted server
targets: [claude, codex, opencode]
requires: [package:fixture-adapter]
mcp:
  transport: http
  url: https://fixture.invalid/mcp
`

// TestOldGrammarRejectsInstallModelVocabulary pins the hard-cut boundary: the
// legacy decoders and the legacy closure validator do not understand a package
// manifest, an mcp artifact or a family-qualified requires edge.
func TestOldGrammarRejectsInstallModelVocabulary(t *testing.T) {
	if _, err := DecodeRecipe([]byte(fixturePackageYAML)); err == nil {
		t.Fatal("legacy recipe decoder accepted a package manifest")
	}
	if _, err := DecodeArtifact([]byte(fixtureMcpArtifactYAML)); err == nil {
		t.Fatal("legacy artifact decoder accepted an mcp artifact")
	}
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

// TestInstallModelDecodersAcceptQualifiedBrewDependency is the tracer bullet:
// an invented artifact requiring an invented package via brew decodes and
// validates through the new standalone decoders.
func TestInstallModelDecodersAcceptQualifiedBrewDependency(t *testing.T) {
	pkg, err := DecodePackage([]byte(fixturePackageYAML))
	if err != nil {
		t.Fatalf("DecodePackage: %v", err)
	}
	if pkg.Family != FamilyPackage || pkg.APIVersion != PackageAPIVersion {
		t.Fatalf("header = %q %q", pkg.Family, pkg.APIVersion)
	}
	if got := pkg.From.Declared(); strings.Join(got, ",") != "github,brew,mise" {
		t.Fatalf("declared origins = %v", got)
	}
	if pkg.From.Brew == nil || pkg.From.Brew.Formula != "engram-fixture" || pkg.From.Brew.Tap != "fixture-org/tap" {
		t.Fatalf("brew origin = %+v", pkg.From.Brew)
	}
	if pkg.Placement == nil || pkg.Placement.Mode != PlacementBinary {
		t.Fatalf("placement = %+v", pkg.Placement)
	}
	if pkg.DefaultCommand() != "engram-fixture" || !pkg.HasCommand("engram-fixture") || pkg.HasCommand("nope") {
		t.Fatalf("commands = %+v", pkg.Commands)
	}

	art, err := DecodeInstallModelArtifact([]byte(fixtureMcpArtifactYAML))
	if err != nil {
		t.Fatalf("DecodeInstallModelArtifact: %v", err)
	}
	if art.Type != TypeMcp || art.Mcp == nil || art.Mcp.Transport != McpStdio {
		t.Fatalf("mcp = %+v", art.Mcp)
	}
	if len(art.Mcp.Args) != 2 || art.Mcp.Args[0].Value != "--stdio" || art.Mcp.Args[1].PerTarget["codex"] != "codex" {
		t.Fatalf("args = %+v", art.Mcp.Args)
	}
	reqs, err := art.Requirements()
	if err != nil {
		t.Fatal(err)
	}
	want := Requirement{Family: FamilyPackage, Name: "engram-fixture", Origin: OriginBrew}
	if len(reqs) != 1 || reqs[0] != want {
		t.Fatalf("requirements = %+v, want %+v", reqs, want)
	}
	ref, err := ParseCommandReference(art.Mcp.Command)
	if err != nil || ref.Package != "engram-fixture" || ref.Export != "" {
		t.Fatalf("command reference = %+v, %v", ref, err)
	}
}

func TestParseRequirement(t *testing.T) {
	cases := []struct {
		text string
		want Requirement
		bad  bool
	}{
		{"artifact:fixture-hook", Requirement{Family: FamilyArtifact, Name: "fixture-hook"}, false},
		{"package:engram-fixture", Requirement{Family: FamilyPackage, Name: "engram-fixture"}, false},
		{"package:engram-fixture:brew", Requirement{Family: FamilyPackage, Name: "engram-fixture", Origin: OriginBrew}, false},
		{"engram-fixture", Requirement{}, true},             // unqualified
		{"recipe:engram-fixture", Requirement{}, true},      // retired family
		{"artifact:fixture-hook:brew", Requirement{}, true}, // artifacts take no installer segment
		{"package:engram-fixture:cargo", Requirement{}, true},
		{"package::brew", Requirement{}, true},
		{"package:a:brew:x", Requirement{}, true},
	}
	for _, tc := range cases {
		got, err := ParseRequirement(tc.text)
		if tc.bad {
			var ie *InvalidRequirementError
			if err == nil || !errors.As(err, &ie) || ie.Text != tc.text {
				t.Errorf("%q: want InvalidRequirementError, got %v", tc.text, err)
			}
			continue
		}
		if err != nil || got != tc.want || got.String() != tc.text {
			t.Errorf("%q: got %+v (%v), want %+v", tc.text, got, err, tc.want)
		}
	}
}

// mutateYAML applies a line-level rewrite to a fixture so each negative case
// states exactly the fault it introduces.
func mutateYAML(src, old, replacement string) string {
	if !strings.Contains(src, old) {
		panic("fixture does not contain " + old)
	}
	return strings.Replace(src, old, replacement, 1)
}

// TestPackageValidationRejections covers the validator's negative paths from
// the plan's T1 RED list: unknown origin, retired grammar, unpinned manager
// references, duplicate exports, placement combinations and repeated implied
// needs. Each case names the fault in its error.
func TestPackageValidationRejections(t *testing.T) {
	cases := []struct {
		name string
		yaml string
		want string
	}{
		{"unknown-origin-in-from", mutateYAML(fixturePackageYAML, "  brew:\n    formula: engram-fixture\n    tap: fixture-org/tap\n", "  cargo:\n    reference: engram-fixture\n"), "cargo"},
		{"undeclared-origin-in-prefer", mutateYAML(fixturePackageYAML, "prefer: [github, brew, mise]", "prefer: [github, npm]"), "npm"},
		{"unknown-origin-in-prefer", mutateYAML(fixturePackageYAML, "prefer: [github, brew, mise]", "prefer: [github, docker]"), "docker"},
		{"family-recipe", mutateYAML(fixturePackageYAML, "family: package", "family: recipe"), "recipe"},
		{"retired-seed", fixturePackageYAML + "seed: [memory.md]\n", "seed"},
		{"retired-scope-marker", fixturePackageYAML + "scope:\n  marker: .engram\n", "scope"},
		{"legacy-deliver", fixturePackageYAML + "deliver:\n  via: fetch\n", "deliver"},
		{"unqualified-requires", fixturePackageYAML + "requires: [fixture-hook]\n", "fixture-hook"},
		{"duplicate-command-export", mutateYAML(fixturePackageYAML, "  - name: engram-fixture\n", "  - name: engram-fixture\n  - name: engram-fixture\n"), "engram-fixture"},
		{"mise-missing-exact-version", mutateYAML(fixturePackageYAML, "    reference: engram-fixture\n    version: 1.0.0\n", "    reference: engram-fixture\n"), "mise"},
		{"mise-floating-version", mutateYAML(fixturePackageYAML, "    version: 1.0.0\nprefer", "    version: latest\nprefer"), "latest"},
		{"brew-missing-formula", mutateYAML(fixturePackageYAML, "    formula: engram-fixture\n", ""), "brew"},
		{"github-release-without-assets", mutateYAML(fixturePackageYAML, "    assets:\n      linux/amd64: engram-fixture-linux-amd64.tar.gz\n      darwin/arm64: engram-fixture-darwin-arm64.tar.gz\n", ""), "github"},
		{"github-asset-outside-platforms", mutateYAML(fixturePackageYAML, "      darwin/arm64: engram-fixture-darwin-arm64.tar.gz\n", "      windows/amd64: engram-fixture-windows-amd64.zip\n"), "windows/amd64"},
		{"os-only-platform-missing-arch-asset", mutateYAML(fixturePackageYAML, "platforms: [linux/amd64, darwin/arm64]", "platforms: [linux, darwin/arm64]"), "linux/arm64"},
		{"missing-platforms", mutateYAML(fixturePackageYAML, "platforms: [linux/amd64, darwin/arm64]\n", ""), "platforms"},
		{"missing-prefer-with-three-origins", mutateYAML(fixturePackageYAML, "prefer: [github, brew, mise]\n", ""), "prefer"},
		{"incomplete-prefer", mutateYAML(fixturePackageYAML, "prefer: [github, brew, mise]", "prefer: [github, brew]"), "mise"},
		{"bad-platform", mutateYAML(fixturePackageYAML, "platforms: [linux/amd64, darwin/arm64]", "platforms: [linux/amd64, plan9]"), "plan9"},
		{"tree-without-destination", mutateYAML(fixturePackageYAML, "  mode: binary\n", "  mode: tree\n"), "destination"},
		{"unknown-placement-mode", mutateYAML(fixturePackageYAML, "  mode: binary\n", "  mode: bundle\n"), "bundle"},
		{"binary-with-destination", mutateYAML(fixturePackageYAML, "  mode: binary\n", "  mode: binary\n  destination: ~/tools\n"), "destination"},
		{"binary-with-two-commands", mutateYAML(fixturePackageYAML, "  - name: engram-fixture\n", "  - name: engram-fixture\n  - name: engram-fixture-mcp\n"), "exactly one command"},
		{"binary-export-with-path", mutateYAML(fixturePackageYAML, "  - name: engram-fixture\n", "  - name: engram-fixture\n    path: bin/engram\n"), "path"},
		{"repeated-implied-need", fixturePackageYAML + "needs: [brew]\n", "brew"},
		{"missing-role", mutateYAML(fixturePackageYAML, "role: memory\n", ""), "role"},
		{"no-origins", mutateYAML(mutateYAML(mutateYAML(fixturePackageYAML, "  github:\n    repository: fixture-org/engram-fixture\n    release: v1.0.0\n    assets:\n      linux/amd64: engram-fixture-linux-amd64.tar.gz\n      darwin/arm64: engram-fixture-darwin-arm64.tar.gz\n    member: engram-fixture\n  brew:\n    formula: engram-fixture\n    tap: fixture-org/tap\n  mise:\n    reference: engram-fixture\n    version: 1.0.0\n", "  {}\n"), "prefer: [github, brew, mise]\n", ""), "placement:\n  mode: binary\n", ""), "origin"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := DecodePackage([]byte(tc.yaml))
			if err == nil {
				t.Fatalf("accepted invalid package")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not name %q", err, tc.want)
			}
		})
	}
}

// TestPackageDelegatedOnlyAndPatronusTree covers the accepted placement
// combinations the rejections above bracket: a delegated-only package has no
// placement, and a patronus-origin package defaults to tree placement.
func TestPackageDelegatedOnlyAndPatronusTree(t *testing.T) {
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
  pi:
    reference: npm:fixture-cli@2.0.0
prefer: [npm, uv, pi]
platforms: [linux, darwin, windows]
commands:
  - name: fixture-cli
  - name: fixture-cli-mcp
`
	p, err := DecodePackage([]byte(delegated))
	if err != nil {
		t.Fatalf("delegated-only: %v", err)
	}
	if p.Placement != nil || strings.Join(p.Prefer, ",") != "npm,uv,pi" {
		t.Fatalf("delegated-only package gained placement or lost its prefer order: %+v", p)
	}
	// Finding 12: platforms and (for several origins) prefer are required IM-10 declarations.
	if _, err := DecodePackage([]byte(mutateYAML(delegated, "prefer: [npm, uv, pi]\n", ""))); err == nil || !strings.Contains(err.Error(), "prefer") {
		t.Fatalf("three origins without a preference order accepted: %v", err)
	}
	if _, err := DecodePackage([]byte(mutateYAML(delegated, "prefer: [npm, uv, pi]\n", "prefer: [npm, uv]\n"))); err == nil || !strings.Contains(err.Error(), "pi") {
		t.Fatalf("incomplete preference order accepted: %v", err)
	}
	if _, err := DecodePackage([]byte(mutateYAML(delegated, "platforms: [linux, darwin, windows]\n", ""))); err == nil || !strings.Contains(err.Error(), "platforms") {
		t.Fatalf("package without platforms accepted: %v", err)
	}
	if p.DefaultCommand() != "fixture-cli" || !p.HasCommand("fixture-cli-mcp") {
		t.Fatalf("exports = %+v", p.Commands)
	}
	if ref, err := ParseCommandReference("{package:fixture-cli:command:fixture-cli-mcp}"); err != nil || ref.Package != "fixture-cli" || ref.Export != "fixture-cli-mcp" {
		t.Fatalf("export reference = %+v, %v", ref, err)
	}
	if _, err := DecodePackage([]byte(mutateYAML(delegated, "  - name: fixture-cli-mcp\n", "  - name: fixture-cli-mcp\n    path: bin/mcp\n"))); err == nil {
		t.Fatal("delegated export accepted a path")
	}
	if _, err := DecodePackage([]byte(delegated + "placement:\n  mode: binary\n")); err == nil {
		t.Fatal("delegated-only package accepted a placement")
	}
	if _, err := DecodePackage([]byte(mutateYAML(delegated, "    reference: npm:fixture-cli@2.0.0\n", "    reference: fixture-cli\n"))); err == nil {
		t.Fatal("pi origin accepted a non npm:name@version reference")
	}

	kit := `apiVersion: patronus/v4
family: package
role: sandbox
name: fixture-kit
version: 1.0.0
description: invented tree package
from:
  patronus:
    reference: fixture-kit
platforms: [darwin/arm64]
placement:
  mode: tree
  destination: ~/.patronus/kits/fixture-kit
commands:
  - name: fixture-kit
    path: bin/fixture-kit
suggests: [sbx]
`
	k, err := DecodePackage([]byte(kit))
	if err != nil {
		t.Fatalf("tree package: %v", err)
	}
	if k.Placement.Mode != PlacementTree {
		t.Fatalf("placement = %+v", k.Placement)
	}
	if _, err := DecodePackage([]byte(mutateYAML(kit, "  mode: tree\n  destination: ~/.patronus/kits/fixture-kit\n", "  mode: binary\n"))); err == nil {
		t.Fatal("patronus origin accepted binary placement")
	}
	if _, err := DecodePackage([]byte(mutateYAML(kit, "platforms: [darwin/arm64]\n", "platforms: [darwin/arm64]\nprefer: [patronus]\n"))); err != nil {
		t.Fatalf("single-origin prefer equal to the origin rejected: %v", err)
	}
	defaulted, err := DecodePackage([]byte(mutateYAML(kit, "  mode: tree\n", "")))
	if err != nil {
		t.Fatalf("patronus origin with a destination but no mode should default to tree: %v", err)
	}
	if defaulted.Placement == nil || defaulted.Placement.Mode != PlacementTree {
		t.Fatalf("defaulted placement = %+v", defaulted.Placement)
	}
	if _, err := DecodePackage([]byte(mutateYAML(kit, "placement:\n  mode: tree\n  destination: ~/.patronus/kits/fixture-kit\n", ""))); err == nil {
		t.Fatal("patronus origin accepted a package with no declared destination")
	}
	if _, err := DecodePackage([]byte(mutateYAML(kit, "    path: bin/fixture-kit\n", "    path: ../escape\n"))); err == nil {
		t.Fatal("tree export accepted an escaping path")
	}
	// Finding 24: tree exports follow the shared portable path rules.
	for _, bad := range []string{"C:/tool", "bin/nul", "bin/tool.", "bin/a<b"} {
		if _, err := DecodePackage([]byte(mutateYAML(kit, "    path: bin/fixture-kit\n", "    path: '"+bad+"'\n"))); err == nil {
			t.Errorf("tree export accepted unportable path %q", bad)
		}
	}
	if _, err := DecodePackage([]byte(mutateYAML(kit, "    path: bin/fixture-kit\n", "    path: bin/tool..old\n"))); err != nil {
		t.Fatalf("tree export rejected the legal basename tool..old: %v", err)
	}
	two := mutateYAML(kit, "  - name: fixture-kit\n    path: bin/fixture-kit\n", "  - name: fixture-kit\n    path: bin/fixture-kit\n  - name: fixture-kit-helper\n    path: bin/fixture-kit/helper\n")
	if _, err := DecodePackage([]byte(two)); err == nil {
		t.Fatal("tree export beneath another export file accepted")
	}
	github := mutateYAML(fixturePackageYAML, "placement:\n  mode: binary\n", "")
	g, err := DecodePackage([]byte(github))
	if err != nil || g.Placement == nil || g.Placement.Mode != PlacementBinary {
		t.Fatalf("github origin without placement should default to binary: %+v %v", g, err)
	}
}

// TestInstallModelArtifactValidationRejections covers the artifact side:
// unqualified dependency, unpinned runner, runner without its host need, a
// bare command not declared as a need, per-harness values outside targets and
// transport-specific field combinations.
func TestInstallModelArtifactValidationRejections(t *testing.T) {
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
	if _, err := DecodeInstallModelArtifact([]byte(runner)); err != nil {
		t.Fatalf("pinned runner rejected: %v", err)
	}
	cases := []struct {
		name string
		yaml string
		want string
	}{
		{"unqualified-dependency", mutateYAML(fixtureMcpArtifactYAML, "requires: [package:engram-fixture:brew]", "requires: [engram-fixture]"), "engram-fixture"},
		{"unknown-origin-segment", mutateYAML(fixtureMcpArtifactYAML, "requires: [package:engram-fixture:brew]", "requires: [package:engram-fixture:cargo]"), "cargo"},
		{"command-reference-without-requires", mutateYAML(fixtureMcpArtifactYAML, "requires: [package:engram-fixture:brew]\n", ""), "engram-fixture"},
		{"malformed-command-reference", mutateYAML(fixtureMcpArtifactYAML, "{package:engram-fixture:command}", "{package:engram-fixture}"), "command reference"},
		{"bare-command-not-a-need", mutateYAML(fixtureMcpArtifactYAML, "command: \"{package:engram-fixture:command}\"", "command: fixture-host-cli"), "fixture-host-cli"},
		{"per-target-outside-targets", mutateYAML(fixtureMcpArtifactYAML, "{claude: claude-code, codex: codex}", "{claude: claude-code, opencode: oc}"), "opencode"},
		{"stdio-without-command", mutateYAML(fixtureMcpArtifactYAML, "  command: \"{package:engram-fixture:command}\"\n", ""), "command"},
		{"http-with-command", fixtureHostedMcpYAML + "  command: fixture-host-cli\n", "obtains nothing"},
		{"http-with-runner", fixtureHostedMcpYAML + "  runner:\n    tool: npx\n    reference: \"@fixture/mcp-server\"\n    version: 3.1.4\n", "obtains nothing"},
		{"http-without-url", mutateYAML(mutateYAML(fixtureMcpArtifactYAML, "transport: stdio", "transport: http"), "  command: \"{package:engram-fixture:command}\"\n  args:\n    - --stdio\n    - {claude: claude-code, codex: codex}\n", ""), "url"},
		{"no-targets", mutateYAML(fixtureMcpArtifactYAML, "targets: [claude, codex]\n", ""), "targets"},
		{"mcp-block-on-skill", mutateYAML(fixtureMcpArtifactYAML, "type: mcp", "type: skill"), "mcp"},
		{"runner-floating-version", mutateYAML(runner, "    version: 3.1.4\n", "    version: latest\n"), "@fixture/mcp-server"},
		{"runner-unpinned", mutateYAML(runner, "    version: 3.1.4\n", ""), "@fixture/mcp-server"},
		{"runner-version-and-commit", mutateYAML(runner, "    version: 3.1.4\n", "    version: 3.1.4\n    commit: 0123456789abcdef0123456789abcdef01234567\n"), "@fixture/mcp-server"},
		{"runner-tool-not-a-need", mutateYAML(runner, "needs: [npx]\n", ""), "npx"},
		{"runner-and-command", mutateYAML(runner, "  runner:\n", "  command: fixture-host-cli\n  runner:\n"), "runner"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := DecodeInstallModelArtifact([]byte(tc.yaml))
			if err == nil {
				t.Fatalf("accepted invalid artifact")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not name %q", err, tc.want)
			}
		})
	}
	hosted := fixtureHostedMcpYAML
	if _, err := DecodeInstallModelArtifact([]byte(hosted)); err != nil {
		t.Fatalf("hosted mcp artifact rejected: %v", err)
	}
	if _, err := DecodeInstallModelArtifact([]byte(mutateYAML(hosted, "https://fixture.invalid/mcp", "http://fixture.invalid/mcp"))); err != nil {
		t.Fatalf("plain-http local server URL should remain legal (the ai-memory case): %v", err)
	}
}

// TestValidateUniqueNames enforces I-8: an artifact and a package never share a
// name, and the error names the shared name.
func TestValidateUniqueNames(t *testing.T) {
	if err := ValidateUniqueNames([]string{"fixture-hook", "memory-engram-fixture"}, []string{"engram-fixture"}); err != nil {
		t.Fatalf("distinct names rejected: %v", err)
	}
	err := ValidateUniqueNames([]string{"fixture-hook", "graphify-fixture"}, []string{"graphify-fixture", "engram-fixture"})
	var ne *NameCollisionError
	if err == nil || !errors.As(err, &ne) || ne.Name != "graphify-fixture" {
		t.Fatalf("shared name not rejected: %v", err)
	}
	if err := ValidateUniqueNames([]string{"dup", "dup"}, nil); err == nil {
		t.Fatal("duplicate artifact names accepted")
	}
}

// TestExpandPlatforms (finding 12): an OS-only declaration covers every
// supported architecture for that OS, so an asset matrix must supply all of
// them before the declaration is satisfied.
func TestExpandPlatforms(t *testing.T) {
	got, err := ExpandPlatforms([]string{"linux", "darwin/arm64"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, ",") != "linux/amd64,linux/arm64,darwin/arm64" {
		t.Fatalf("expanded = %v", got)
	}
	if _, err := ExpandPlatforms([]string{"plan9"}); err == nil {
		t.Fatal("unsupported platform expanded")
	}
	if strings.Join(SupportedPlatforms, ",") != "linux/amd64,linux/arm64,darwin/amd64,darwin/arm64,windows/amd64,windows/arm64" {
		t.Fatalf("supported platforms = %v", SupportedPlatforms)
	}
	ok := mutateYAML(mutateYAML(fixturePackageYAML, "platforms: [linux/amd64, darwin/arm64]", "platforms: [linux, darwin/arm64]"), "      linux/amd64: engram-fixture-linux-amd64.tar.gz\n", "      linux/amd64: engram-fixture-linux-amd64.tar.gz\n      linux/arm64: engram-fixture-linux-arm64.tar.gz\n")
	if _, err := DecodePackage([]byte(ok)); err != nil {
		t.Fatalf("complete OS-wide asset matrix rejected: %v", err)
	}
}

// TestGithubMemberPerAsset (finding 13): a release may extract a different
// archive member per platform (gitleaks on Windows is gitleaks.exe); members
// overrides the shared member default per asset platform.
func TestGithubMemberPerAsset(t *testing.T) {
	src := mutateYAML(mutateYAML(fixturePackageYAML, "      darwin/arm64: engram-fixture-darwin-arm64.tar.gz\n    member: engram-fixture\n", "      windows/amd64: engram-fixture-windows-amd64.zip\n    member: engram-fixture\n    members:\n      windows/amd64: engram-fixture.exe\n"), "platforms: [linux/amd64, darwin/arm64]", "platforms: [linux/amd64, windows/amd64]")
	p, err := DecodePackage([]byte(src))
	if err != nil {
		t.Fatalf("per-asset member rejected: %v", err)
	}
	g := p.From.Github
	if g.MemberFor("windows/amd64") != "engram-fixture.exe" || g.MemberFor("linux/amd64") != "engram-fixture" {
		t.Fatalf("members = %q / %q", g.MemberFor("windows/amd64"), g.MemberFor("linux/amd64"))
	}
	if _, err := DecodePackage([]byte(mutateYAML(src, "      windows/amd64: engram-fixture.exe\n", "      darwin/arm64: engram-fixture\n"))); err == nil || !strings.Contains(err.Error(), "darwin/arm64") {
		t.Fatalf("member for a platform without an asset accepted: %v", err)
	}
	if _, err := DecodePackage([]byte(mutateYAML(src, "    member: engram-fixture\n    members:\n", "    members:\n"))); err != nil {
		t.Fatalf("per-asset members without a shared default rejected: %v", err)
	}
}
