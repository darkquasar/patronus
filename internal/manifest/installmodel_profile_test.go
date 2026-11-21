package manifest

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const fixtureProfileYAML = `apiVersion: patronus/v2
family: profile
role: lifecycle
name: fixture-profile
version: 1.0.0
layers:
  memory: {name: engram-fixture@codex, origin: brew}
  tools:
    - fixture-cli
    - {name: fixture-kit@claude, origin: patronus}
  sandbox: native@claude
`

// TestProfileSelectionsScalarAndStructured covers IM-25: a layer entry is a
// plain name (with the existing @tool flavour suffix) or a structured
// {name, origin} selection, in both the scalar memory slot and list layers.
func TestProfileSelectionsScalarAndStructured(t *testing.T) {
	p, err := DecodeInstallModelProfile([]byte(fixtureProfileYAML))
	if err != nil {
		t.Fatalf("DecodeInstallModelProfile: %v", err)
	}
	if p.Layers.Memory != (Selection{Name: "engram-fixture@codex", Origin: OriginBrew}) {
		t.Fatalf("memory = %+v", p.Layers.Memory)
	}
	wantTools := SelectionList{{Name: "fixture-cli"}, {Name: "fixture-kit@claude", Origin: OriginPatronus}}
	if len(p.Layers.Tools) != 2 || p.Layers.Tools[0] != wantTools[0] || p.Layers.Tools[1] != wantTools[1] {
		t.Fatalf("tools = %+v", p.Layers.Tools)
	}
	if len(p.Layers.Sandbox) != 1 || p.Layers.Sandbox[0] != (Selection{Name: "native@claude"}) {
		t.Fatalf("sandbox = %+v", p.Layers.Sandbox)
	}
	if p.Layers.Memory.Base() != "engram-fixture" || p.Layers.Memory.Flavour() != "codex" || p.Layers.Tools[0].Flavour() != "" {
		t.Fatalf("flavour split = %q %q", p.Layers.Memory.Base(), p.Layers.Memory.Flavour())
	}

	scalar, err := DecodeInstallModelProfile([]byte(strings.Replace(fixtureProfileYAML, "memory: {name: engram-fixture@codex, origin: brew}", "memory: engram-fixture", 1)))
	if err != nil {
		t.Fatalf("scalar memory slot: %v", err)
	}
	if scalar.Layers.Memory != (Selection{Name: "engram-fixture"}) {
		t.Fatalf("scalar memory = %+v", scalar.Layers.Memory)
	}
	empty, err := DecodeInstallModelProfile([]byte(strings.Replace(fixtureProfileYAML, "  memory: {name: engram-fixture@codex, origin: brew}\n", "", 1)))
	if err != nil || empty.Layers.Memory != (Selection{}) {
		t.Fatalf("absent memory slot = %+v, %v", empty.Layers.Memory, err)
	}
}

// TestProfileSelectionsRoundTrip proves the codec keeps the authored form: a
// plain entry stays a scalar, a structured entry stays a mapping, and the
// @tool suffix survives YAML and JSON.
func TestProfileSelectionsRoundTrip(t *testing.T) {
	p, err := DecodeInstallModelProfile([]byte(fixtureProfileYAML))
	if err != nil {
		t.Fatal(err)
	}
	out, err := yaml.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	text := string(out)
	for _, want := range []string{"- fixture-cli\n", "name: fixture-kit@claude\n", "origin: patronus\n", "name: engram-fixture@codex\n", "- native@claude\n"} {
		if !strings.Contains(text, want) {
			t.Errorf("yaml output lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "origin: \"\"") || strings.Contains(text, "name: fixture-cli\n") {
		t.Errorf("plain entry did not stay scalar:\n%s", text)
	}
	again, err := DecodeInstallModelProfile(out)
	if err != nil || again.Layers.Memory != p.Layers.Memory || len(again.Layers.Tools) != 2 || again.Layers.Tools[1] != p.Layers.Tools[1] {
		t.Fatalf("yaml round-trip changed selections: %+v %v", again.Layers, err)
	}

	js, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"tools":["fixture-cli",{"name":"fixture-kit@claude","origin":"patronus"}]`, `"memory":{"name":"engram-fixture@codex","origin":"brew"}`, `"sandbox":["native@claude"]`} {
		if !strings.Contains(string(js), want) {
			t.Errorf("json output lacks %s:\n%s", want, js)
		}
	}
	var back InstallModelProfile
	if err := json.Unmarshal(js, &back); err != nil {
		t.Fatal(err)
	}
	if back.Layers.Memory != p.Layers.Memory || len(back.Layers.Tools) != 2 || back.Layers.Tools[1] != p.Layers.Tools[1] || back.Layers.Sandbox[0] != p.Layers.Sandbox[0] {
		t.Fatalf("json round-trip changed selections: %+v", back.Layers)
	}
}

func TestProfileSelectionRejections(t *testing.T) {
	cases := []struct {
		name string
		yaml string
		want string
	}{
		{"unknown-origin", strings.Replace(fixtureProfileYAML, "origin: brew", "origin: cargo", 1), "cargo"},
		{"missing-name", strings.Replace(fixtureProfileYAML, "{name: engram-fixture@codex, origin: brew}", "{origin: brew}", 1), "name"},
		{"memory-list", strings.Replace(fixtureProfileYAML, "memory: {name: engram-fixture@codex, origin: brew}", "memory: [engram-fixture]", 1), "memory slot"},
		{"colon-shorthand", strings.Replace(fixtureProfileYAML, "- fixture-cli", "- package:fixture-cli:npm", 1), "fixture-cli"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := DecodeInstallModelProfile([]byte(tc.yaml))
			if err == nil {
				t.Fatal("accepted invalid profile selection")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not name %q", err, tc.want)
			}
			if tc.name == "unknown-origin" {
				var ue *UnknownOriginError
				if !errors.As(err, &ue) {
					t.Fatalf("want UnknownOriginError, got %T", err)
				}
			}
		})
	}
}
