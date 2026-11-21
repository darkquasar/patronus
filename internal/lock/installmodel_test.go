package lock

import (
	"reflect"
	"strings"
	"testing"
)

func fixtureLockV5() LockV5 {
	sum := "sha256:" + strings.Repeat("ab", 32)
	return LockV5{
		Version:   InstallModelVersion,
		Target:    "pi",
		Profile:   "fixture-profile",
		Generated: "2026-11-20T00:00:00Z",
		Entries: []EntryV5{
			{Entry: Entry{Name: "fixture-skill", Source: "registry", Version: "1.0.0", SHA256: sum, TarballSha256: sum, Slot: "capabilities", Kind: "artifact"}},
			{Entry: Entry{Name: "engram-fixture", Source: "registry", Version: "1.0.0", SHA256: sum, Slot: "memory", Kind: "package"}, Origin: "github", Reference: "fixture-org/engram-fixture@v1.0.0", PinDigest: sum},
			{Entry: Entry{Name: "fixture-cli", Source: "git:https://fixture.invalid/catalogue.git", ResolvedRef: strings.Repeat("0", 40), Version: "2.0.0", SHA256: sum, Slot: "tools", Kind: "package"}, Origin: "brew", Reference: "fixture-cli"},
			{Entry: Entry{NativeSource: "npm:fx-pi-pkg@1.0.0", Name: "fx-pi-pkg", Source: "registry", Version: "1.0.0", SHA256: sum, Slot: "tools", Kind: "package"}, Origin: "pi", Reference: "npm:fx-pi-pkg@1.0.0"},
			{Entry: Entry{Name: "fixture-plugin", Source: "registry", Version: "0.1.0", Kind: "plugin", Status: StatusUnverified}},
		},
	}
}

// TestLockV5RoundTripKeepsSourceDistinctFromOrigin: catalogue provenance
// (source) and the obtaining origin are separate fields with separate
// meanings; the pin digest, native source and target survive round-trips.
func TestLockV5RoundTripKeepsSourceDistinctFromOrigin(t *testing.T) {
	l := fixtureLockV5()
	data, err := l.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, want := range []string{`"version": 5`, `"target": "pi"`, `"source": "registry"`, `"origin": "github"`, `"source": "git:https://fixture.invalid/catalogue.git"`, `"origin": "brew"`, `"pinDigest": "sha256:`, `"nativeSource": "npm:fx-pi-pkg@1.0.0"`, `"kind": "package"`} {
		if !strings.Contains(text, want) {
			t.Errorf("encoded lock lacks %s", want)
		}
	}
	back, err := DecodeV5(data)
	if err != nil {
		t.Fatalf("DecodeV5: %v", err)
	}
	if !reflect.DeepEqual(back, &l) {
		t.Fatalf("round-trip changed the lock:\n%s", text)
	}
	if back.Entries[1].Source != "registry" || back.Entries[1].Origin != "github" {
		t.Fatalf("source/origin conflated: %+v", back.Entries[1])
	}
	// The existing reader keeps its behaviour: v5 is refused as unsupported.
	if _, err := Load(writeTemp(t, data)); err == nil || !strings.Contains(err.Error(), "unsupported lock schema v5") {
		t.Fatalf("legacy Load accepted a v5 lock: %v", err)
	}
}

func TestLockV5DecodeRejections(t *testing.T) {
	cases := map[string]struct {
		edit func(*LockV5)
		want string
	}{
		"legacy-version": {func(l *LockV5) { l.Version = 4 }, "migrate"},
		"newer-version":  {func(l *LockV5) { l.Version = 6 }, "upgrade"},
		"unknown-target": {func(l *LockV5) { l.Target = "emacs" }, "emacs"},
		// Finding 18: a pi package still needs a pi-target lock; an absent target is legal otherwise.
		"pi-package-without-target":    {func(l *LockV5) { l.Target = "" }, "fx-pi-pkg"},
		"placed-without-pin-or-status": {func(l *LockV5) { l.Entries[1].PinDigest = "" }, "engram-fixture"},
		"unresolved-with-pin":          {func(l *LockV5) { l.Entries[1].PinStatus = PinStatusUnresolved }, "engram-fixture"},
		"unknown-pin-status":           {func(l *LockV5) { l.Entries[1].PinDigest = ""; l.Entries[1].PinStatus = "guess" }, "guess"},
		"delegated-with-pin-status":    {func(l *LockV5) { l.Entries[2].PinStatus = PinStatusUnresolved }, "fixture-cli"},
		// Finding 26: every supplied digest uses its wire format and status is plugin-only.
		"malformed-manifest-sha": {func(l *LockV5) { l.Entries[1].SHA256 = "x" }, "engram-fixture"},
		"malformed-tarball-sha":  {func(l *LockV5) { l.Entries[0].TarballSha256 = "sha256:zz" }, "fixture-skill"},
		"artifact-with-status":   {func(l *LockV5) { l.Entries[0].Status = StatusVerified }, "fixture-skill"},
		"package-with-status":    {func(l *LockV5) { l.Entries[1].Status = StatusMissing }, "engram-fixture"},
		"plugin-with-sha":        {func(l *LockV5) { l.Entries[4].SHA256 = "sha256:" + strings.Repeat("ab", 32) }, "fixture-plugin"},
		// Finding 19 (lock half): the native source and the reference agree.
		"native-source-differs-from-reference": {func(l *LockV5) { l.Entries[3].NativeSource = "npm:fx-pi-pkg@1.0.1" }, "fx-pi-pkg"},
		"recipe-kind":                          {func(l *LockV5) { l.Entries[1].Kind = "recipe" }, "recipe"},
		"unknown-origin":                       {func(l *LockV5) { l.Entries[1].Origin = "cargo" }, "cargo"},
		"package-without-origin":               {func(l *LockV5) { l.Entries[1].Origin = "" }, "engram-fixture"},
		"delegated-with-pin":                   {func(l *LockV5) { l.Entries[2].PinDigest = "sha256:" + strings.Repeat("cd", 32) }, "fixture-cli"},
		"malformed-pin":                        {func(l *LockV5) { l.Entries[1].PinDigest = "abc" }, "engram-fixture"},
		"artifact-with-origin":                 {func(l *LockV5) { l.Entries[0].Origin = "github" }, "fixture-skill"},
		"missing-source":                       {func(l *LockV5) { l.Entries[0].Source = "" }, "fixture-skill"},
		"native-non-pi-origin":                 {func(l *LockV5) { l.Entries[3].Origin = "npm" }, "fx-pi-pkg"},
		"native-bad-source":                    {func(l *LockV5) { l.Entries[3].NativeSource = "fx-pi-pkg" }, "npm:name@version"},
		"pi-without-native":                    {func(l *LockV5) { l.Entries[3].NativeSource = "" }, "fx-pi-pkg"},
		"missing-reference":                    {func(l *LockV5) { l.Entries[2].Reference = "" }, "fixture-cli"},
		"missing-sha":                          {func(l *LockV5) { l.Entries[1].SHA256 = "" }, "engram-fixture"},
		"duplicate-name":                       {func(l *LockV5) { l.Entries[0].Name = "engram-fixture" }, "engram-fixture"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			l := fixtureLockV5()
			tc.edit(&l)
			data, err := l.Marshal()
			if err != nil {
				t.Fatal(err)
			}
			_, err = DecodeV5(data)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %v does not name %q", err, tc.want)
			}
		})
	}
}

// TestLockV5LegacyTargetAndUnresolvedPins (finding 18): a migrated lock keeps
// an absent target with its existing "unspecified" meaning (never coerced to
// "all"), and a migrated placed entry lacking pin evidence is represented
// explicitly as unresolved while newly generated entries carry a pin digest.
func TestLockV5LegacyTargetAndUnresolvedPins(t *testing.T) {
	l := fixtureLockV5()
	l.Target = ""
	l.Entries = l.Entries[:3] // drop the pi entry, which needs a pi target
	l.Entries[1].PinDigest = ""
	l.Entries[1].PinStatus = PinStatusUnresolved
	data, err := l.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), `"target"`) {
		t.Fatalf("absent target was encoded:\n%s", data)
	}
	if !strings.Contains(string(data), `"pinStatus": "unresolved"`) {
		t.Fatalf("unresolved pin status not encoded:\n%s", data)
	}
	back, err := DecodeV5(data)
	if err != nil {
		t.Fatalf("targetless migrated lock rejected: %v", err)
	}
	if back.Target != "" || back.Entries[1].PinStatus != PinStatusUnresolved || back.Entries[1].PinDigest != "" {
		t.Fatalf("legacy target or unresolved pin altered: %+v", back)
	}
}
