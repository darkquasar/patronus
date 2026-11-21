package manifest

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestClosedDeclarationBlocksRejectUnknownKeys (finding 11): the per-origin
// blocks, placement and the retired top-level keys are closed grammar in YAML
// and JSON alike, so an unsupported field (a brew "version" that looks like a
// pin) never disappears silently before validation.
func TestClosedDeclarationBlocksRejectUnknownKeys(t *testing.T) {
	yamlCases := map[string]struct{ old, replacement, want string }{
		"brew-version":    {"    formula: engram-fixture\n", "    formula: engram-fixture\n    version: 1.2.3\n", "version"},
		"github-tag":      {"    release: v1.0.0\n", "    release: v1.0.0\n    tag: v1.0.0\n", "tag"},
		"mise-range":      {"    reference: engram-fixture\n    version: 1.0.0\n", "    reference: engram-fixture\n    version: 1.0.0\n    range: \">=1\"\n", "range"},
		"placement-extra": {"placement:\n  mode: binary\n", "placement:\n  mode: binary\n  strip: 1\n", "strip"},
	}
	for name, tc := range yamlCases {
		t.Run("yaml-"+name, func(t *testing.T) {
			_, err := DecodePackage([]byte(mutateYAML(fixturePackageYAML, tc.old, tc.replacement)))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("unsupported key %s accepted or not named: %v", tc.want, err)
			}
		})
	}

	valid, err := DecodePackage([]byte(fixturePackageYAML))
	if err != nil {
		t.Fatal(err)
	}
	base, err := json.Marshal(valid)
	if err != nil {
		t.Fatal(err)
	}
	var back Package
	if err := json.Unmarshal(base, &back); err != nil {
		t.Fatalf("valid JSON package rejected: %v", err)
	}
	jsonCases := map[string]struct{ old, replacement, want string }{
		"unknown-origin-beside-valid": {`"brew":{`, `"cargo":{"reference":"x"},"brew":{`, "cargo"},
		"brew-version":                {`"formula":"engram-fixture"`, `"formula":"engram-fixture","version":"1.2.3"`, "version"},
		"retired-wire":                {`"from":{`, `"wire":{"method":"merge"},"from":{`, "wire"},
		"retired-seed":                {`"from":{`, `"seed":["memory.md"],"from":{`, "seed"},
		"placement-extra":             {`"mode":"binary"`, `"mode":"binary","strip":1`, "strip"},
	}
	for name, tc := range jsonCases {
		t.Run("json-"+name, func(t *testing.T) {
			text := strings.Replace(string(base), tc.old, tc.replacement, 1)
			if text == string(base) {
				t.Fatalf("fixture lacks %q:\n%s", tc.old, base)
			}
			var p Package
			err := json.Unmarshal([]byte(text), &p)
			if err == nil {
				err = p.Validate()
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("unsupported JSON key %s accepted or not named: %v", tc.want, err)
			}
		})
	}
}
