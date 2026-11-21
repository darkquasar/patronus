package provision

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/darkquasar/patronus/internal/manifest"
)

// selectPackage builds an invented delegated package declaring npm, brew and
// mise with the author order npm, brew, mise.
func selectPackage() manifest.Package {
	return manifest.Package{
		Meta: manifest.Meta{APIVersion: manifest.PackageAPIVersion, Family: manifest.FamilyPackage, Name: "fixture-cli", Version: "1.0.0", Role: "tools", Description: "invented"},
		From: manifest.From{
			Npm:  &manifest.ManagerOrigin{Reference: "@fixture/cli", Version: "1.0.0"},
			Brew: &manifest.BrewOrigin{Formula: "fixture-cli"},
			Mise: &manifest.ManagerOrigin{Reference: "fixture-cli", Version: "1.0.0"},
		},
		Prefer:    []string{manifest.OriginNpm, manifest.OriginBrew, manifest.OriginMise},
		Platforms: []string{"linux", "darwin"},
		Commands:  []manifest.CommandExport{{Name: "fixture-cli"}},
	}
}

// selectPresent reports the named host tools as present.
func selectPresent(tools ...string) func(string) bool {
	set := map[string]bool{}
	for _, t := range tools {
		set[t] = true
	}
	return func(tool string) bool { return set[tool] }
}

func selectChoice(level, owner, origin string) Choice {
	return Choice{Package: "fixture-cli", Origin: origin, Level: level, Owner: owner}
}

// TestSelectAuthorOrderTakesFirstPresentOrigin (IM-24): with no explicit
// choice and no preferences the author's first origin whose implied need is
// present wins; skipped origins are reported.
func TestSelectAuthorOrderTakesFirstPresentOrigin(t *testing.T) {
	sel, err := Select(selectPackage(), "", nil, nil, selectPresent("npm", "brew", "mise"))
	if err != nil {
		t.Fatal(err)
	}
	if sel.Origin != manifest.OriginNpm || sel.Switch || len(sel.Overridden) != 0 || len(sel.Blocked) != 0 {
		t.Fatalf("author order with every need present: %+v", sel)
	}
	sel, err = Select(selectPackage(), "", nil, nil, selectPresent("mise"))
	if err != nil {
		t.Fatal(err)
	}
	if sel.Origin != manifest.OriginMise || !reflect.DeepEqual(sel.Blocked, []string{"npm", "brew"}) {
		t.Fatalf("author order skipping absent needs: %+v", sel)
	}
}

// TestSelectPreferencesSkipUnavailableAndUndeclared (IM-24, AC-03): the
// user's order is consulted before the author's; entries whose need is absent
// or which the package does not declare are skipped, the next usable wins.
func TestSelectPreferencesSkipUnavailableAndUndeclared(t *testing.T) {
	prefs := []string{manifest.OriginUv, manifest.OriginMise, manifest.OriginBrew}
	sel, err := Select(selectPackage(), "", nil, prefs, selectPresent("npm", "brew"))
	if err != nil {
		t.Fatal(err)
	}
	if sel.Origin != manifest.OriginBrew || !reflect.DeepEqual(sel.Blocked, []string{"mise"}) {
		t.Fatalf("preference order: %+v", sel)
	}
	// Every preference unusable: author order decides and the tried list keeps
	// the preference attempts first.
	sel, err = Select(selectPackage(), "", nil, []string{manifest.OriginMise}, selectPresent("npm"))
	if err != nil {
		t.Fatal(err)
	}
	if sel.Origin != manifest.OriginNpm || !reflect.DeepEqual(sel.Blocked, []string{"mise"}) {
		t.Fatalf("fallthrough to author order: %+v", sel)
	}
}

// TestSelectNoUsableOriginIsBlocked (IM-24): when every candidate's need is
// absent the typed error names every origin tried, in the order tried.
func TestSelectNoUsableOriginIsBlocked(t *testing.T) {
	_, err := Select(selectPackage(), "", nil, []string{manifest.OriginBrew}, selectPresent())
	var se *SelectionError
	if !errors.As(err, &se) || se.Reason != ReasonBlocked || se.Package != "fixture-cli" {
		t.Fatalf("want blocked SelectionError, got %v", err)
	}
	if want := []string{"brew", "npm", "mise"}; !reflect.DeepEqual(se.Tried, want) {
		t.Fatalf("Tried = %v, want %v", se.Tried, want)
	}
}

// TestSelectRequiresSegmentBeatsPreferences (IM-24, AC-03): an installer
// segment on a requires reference outranks the user's and the author's order.
func TestSelectRequiresSegmentBeatsPreferences(t *testing.T) {
	seg := selectChoice(LevelRequires, "artifact fixture-hook", manifest.OriginMise)
	sel, err := Select(selectPackage(), "", []Choice{seg}, []string{manifest.OriginBrew}, selectPresent("npm", "brew", "mise"))
	if err != nil {
		t.Fatal(err)
	}
	if sel.Origin != manifest.OriginMise || len(sel.Overridden) != 0 || len(sel.Blocked) != 0 {
		t.Fatalf("requires segment: %+v", sel)
	}
}

// TestSelectProfileOverridesSegmentNamingIt (IM-25, AC-03): a profile entry
// beats a segment and the overridden choice is named with its owner.
func TestSelectProfileOverridesSegmentNamingIt(t *testing.T) {
	seg := selectChoice(LevelRequires, "artifact fixture-hook", manifest.OriginMise)
	prof := selectChoice(LevelProfile, "profile fixture-core", manifest.OriginBrew)
	sel, err := Select(selectPackage(), "", []Choice{seg, prof}, nil, selectPresent("npm", "brew", "mise"))
	if err != nil {
		t.Fatal(err)
	}
	if sel.Origin != manifest.OriginBrew || !reflect.DeepEqual(sel.Overridden, []Choice{seg}) {
		t.Fatalf("profile over segment: %+v", sel)
	}
}

// TestSelectCLIOverridesProfileAndSegment (IM-24, AC-03): the command line
// beats both, and both overridden choices are named, most specific first.
func TestSelectCLIOverridesProfileAndSegment(t *testing.T) {
	seg := selectChoice(LevelRequires, "artifact fixture-hook", manifest.OriginMise)
	prof := selectChoice(LevelProfile, "profile fixture-core", manifest.OriginBrew)
	cli := selectChoice(LevelCLI, "--origin fixture-cli=npm", manifest.OriginNpm)
	sel, err := Select(selectPackage(), "", []Choice{seg, prof, cli}, []string{manifest.OriginMise}, selectPresent("npm", "brew", "mise"))
	if err != nil {
		t.Fatal(err)
	}
	if sel.Origin != manifest.OriginNpm || !reflect.DeepEqual(sel.Overridden, []Choice{prof, seg}) {
		t.Fatalf("cli over profile and segment: %+v", sel)
	}
}

// TestSelectExplicitOriginNeverFallsBack (IM-24): an explicit origin whose
// host tool is absent is still selected, never silently replaced; readiness
// reports the missing need as a block.
func TestSelectExplicitOriginNeverFallsBack(t *testing.T) {
	cli := selectChoice(LevelCLI, "--origin fixture-cli=mise", manifest.OriginMise)
	sel, err := Select(selectPackage(), "", []Choice{cli}, nil, selectPresent("npm"))
	if err != nil {
		t.Fatalf("explicit choice with absent need must not error here: %v", err)
	}
	if sel.Origin != manifest.OriginMise || len(sel.Blocked) != 0 {
		t.Fatalf("explicit origin fell back: %+v", sel)
	}
}

// TestSelectConflictAtEachExplicitLevelNamesBoth (IM-25, AC-03): two
// disagreeing choices at one level are an error naming both owners, at every
// explicit level, and even when a more specific level would have decided.
func TestSelectConflictAtEachExplicitLevelNamesBoth(t *testing.T) {
	cases := map[string]struct {
		level  string
		owners [2]string
		higher []Choice
	}{
		"requires":               {LevelRequires, [2]string{"artifact fixture-hook", "artifact fixture-mcp"}, nil},
		"profile":                {LevelProfile, [2]string{"profile fixture-core", "profile fixture-full"}, nil},
		"command-line":           {LevelCLI, [2]string{"--origin fixture-cli=brew", "--origin fixture-cli=mise"}, nil},
		"requires-under-cli":     {LevelRequires, [2]string{"artifact fixture-hook", "artifact fixture-mcp"}, []Choice{selectChoice(LevelCLI, "--origin fixture-cli=npm", manifest.OriginNpm)}},
		"profile-under-cli":      {LevelProfile, [2]string{"profile fixture-core", "profile fixture-full"}, []Choice{selectChoice(LevelCLI, "--origin fixture-cli=npm", manifest.OriginNpm)}},
		"requires-under-profile": {LevelRequires, [2]string{"artifact fixture-hook", "artifact fixture-mcp"}, []Choice{selectChoice(LevelProfile, "profile fixture-core", manifest.OriginNpm)}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			a := selectChoice(tc.level, tc.owners[0], manifest.OriginBrew)
			b := selectChoice(tc.level, tc.owners[1], manifest.OriginMise)
			choices := append([]Choice{a, b}, tc.higher...)
			_, err := Select(selectPackage(), "", choices, nil, selectPresent("npm", "brew", "mise"))
			var se *SelectionError
			if !errors.As(err, &se) || se.Reason != ReasonConflict || se.Level != tc.level {
				t.Fatalf("want conflict at %s, got %v", tc.level, err)
			}
			if !reflect.DeepEqual(se.Choices, []Choice{a, b}) {
				t.Fatalf("conflict must name both owners: %+v", se.Choices)
			}
			msg := err.Error()
			for _, owner := range tc.owners {
				if !strings.Contains(msg, owner) {
					t.Fatalf("message lacks owner %q: %s", owner, msg)
				}
			}
		})
	}
	// Two choices at one level that agree are not a conflict.
	agree := []Choice{selectChoice(LevelRequires, "artifact fixture-hook", manifest.OriginBrew), selectChoice(LevelRequires, "artifact fixture-mcp", manifest.OriginBrew)}
	if sel, err := Select(selectPackage(), "", agree, nil, selectPresent("brew")); err != nil || sel.Origin != manifest.OriginBrew {
		t.Fatalf("agreeing segments rejected: %+v %v", sel, err)
	}
}

// TestSelectUndeclaredOriginIsValidatedAtEveryLevel (IM-25, AC-03): an
// explicit origin the package does not declare is an error naming the
// declared origins, at any level, including a lower level a higher one would
// otherwise override.
func TestSelectUndeclaredOriginIsValidatedAtEveryLevel(t *testing.T) {
	cli := selectChoice(LevelCLI, "--origin fixture-cli=npm", manifest.OriginNpm)
	cases := []struct {
		level  string
		higher []Choice
	}{
		{LevelCLI, nil},
		{LevelProfile, []Choice{cli}},
		{LevelRequires, []Choice{cli}},
	}
	for _, tc := range cases {
		t.Run(tc.level, func(t *testing.T) {
			bad := selectChoice(tc.level, "owner-"+tc.level, manifest.OriginUv)
			choices := append([]Choice{bad}, tc.higher...)
			_, err := Select(selectPackage(), "", choices, nil, selectPresent("npm", "uv"))
			var se *SelectionError
			if !errors.As(err, &se) || se.Reason != ReasonUndeclared || se.Level != tc.level {
				t.Fatalf("want undeclared at %s, got %v", tc.level, err)
			}
			if !reflect.DeepEqual(se.Declared, []string{"npm", "brew", "mise"}) || len(se.Choices) != 1 || se.Choices[0] != bad {
				t.Fatalf("undeclared error must name the choice and the declared origins: %+v", se)
			}
		})
	}
}

// TestSelectRecordedOriginOutranksSegmentsAndPreferences (IM-26, AC-09): an
// installed package keeps its recorded origin against a differing requires
// segment and preference order; the differing segment is named, not acted on,
// and the recorded origin is kept even when its host tool is now absent.
func TestSelectRecordedOriginOutranksSegmentsAndPreferences(t *testing.T) {
	seg := selectChoice(LevelRequires, "artifact fixture-hook", manifest.OriginMise)
	sel, err := Select(selectPackage(), manifest.OriginBrew, []Choice{seg}, []string{manifest.OriginMise}, selectPresent("npm", "mise"))
	if err != nil {
		t.Fatal(err)
	}
	if sel.Origin != manifest.OriginBrew || sel.Switch || !reflect.DeepEqual(sel.Overridden, []Choice{seg}) || len(sel.Blocked) != 0 {
		t.Fatalf("recorded origin retention: %+v", sel)
	}
	same := selectChoice(LevelRequires, "artifact fixture-hook", manifest.OriginBrew)
	if sel, err := Select(selectPackage(), manifest.OriginBrew, []Choice{same}, nil, selectPresent("brew")); err != nil || sel.Origin != manifest.OriginBrew || len(sel.Overridden) != 0 {
		t.Fatalf("agreeing segment is not overridden: %+v %v", sel, err)
	}
}

// TestSelectSwitchDetection (IM-26, AC-09): only a command-line or profile
// choice that differs from the recorded origin is a switch; one that agrees is
// not, and the recorded origin is kept for a package with no explicit choice.
func TestSelectSwitchDetection(t *testing.T) {
	present := selectPresent("npm", "brew", "mise")
	prof := selectChoice(LevelProfile, "profile fixture-core", manifest.OriginMise)
	sel, err := Select(selectPackage(), manifest.OriginBrew, []Choice{prof}, nil, present)
	if err != nil {
		t.Fatal(err)
	}
	if sel.Origin != manifest.OriginMise || !sel.Switch {
		t.Fatalf("profile switch not detected: %+v", sel)
	}
	cli := selectChoice(LevelCLI, "--origin fixture-cli=npm", manifest.OriginNpm)
	if sel, err := Select(selectPackage(), manifest.OriginBrew, []Choice{cli}, nil, present); err != nil || sel.Origin != manifest.OriginNpm || !sel.Switch {
		t.Fatalf("cli switch not detected: %+v %v", sel, err)
	}
	keep := selectChoice(LevelCLI, "--origin fixture-cli=brew", manifest.OriginBrew)
	if sel, err := Select(selectPackage(), manifest.OriginBrew, []Choice{keep}, nil, present); err != nil || sel.Origin != manifest.OriginBrew || sel.Switch {
		t.Fatalf("agreeing cli choice reported as a switch: %+v %v", sel, err)
	}
	if sel, err := Select(selectPackage(), manifest.OriginBrew, nil, nil, present); err != nil || sel.Origin != manifest.OriginBrew || sel.Switch {
		t.Fatalf("no choice must keep the recorded origin: %+v %v", sel, err)
	}
	// A fresh install is never a switch.
	if sel, err := Select(selectPackage(), "", []Choice{cli}, nil, present); err != nil || sel.Switch {
		t.Fatalf("fresh install reported as a switch: %+v %v", sel, err)
	}
}

// TestSelectRecordedOriginMustStillBeDeclared: a recorded origin the package
// no longer declares cannot be kept silently; it is an undeclared-origin error
// at the recorded level naming the declared origins.
func TestSelectRecordedOriginMustStillBeDeclared(t *testing.T) {
	_, err := Select(selectPackage(), manifest.OriginUv, nil, nil, selectPresent("npm"))
	var se *SelectionError
	if !errors.As(err, &se) || se.Reason != ReasonUndeclared || se.Level != LevelRecorded || !reflect.DeepEqual(se.Declared, []string{"npm", "brew", "mise"}) {
		t.Fatalf("stale recorded origin accepted or misreported: %v", err)
	}
}

// TestSelectExplicitChoiceMaySwitchAwayFromRetiredOrigin (F12, IM-26): when
// the recorded origin is no longer declared, an explicit command-line or
// profile choice of a declared origin is the recovery: the selection names
// the replacement as a switch and carries the retired origin for removal and
// confirmation. A requires segment alone cannot switch, so the stale-record
// error stays without an explicit replacement.
func TestSelectExplicitChoiceMaySwitchAwayFromRetiredOrigin(t *testing.T) {
	present := selectPresent("npm", "brew", "mise")
	for _, c := range []Choice{selectChoice(LevelCLI, "--origin fixture-cli=npm", manifest.OriginNpm), selectChoice(LevelProfile, "profile fixture-core", manifest.OriginNpm)} {
		sel, err := Select(selectPackage(), manifest.OriginUv, []Choice{c}, nil, present)
		if err != nil {
			t.Fatalf("%s: explicit replacement of a retired origin rejected: %v", c.Level, err)
		}
		if sel.Origin != manifest.OriginNpm || !sel.Switch || sel.Recorded != manifest.OriginUv {
			t.Fatalf("%s: selection = %+v", c.Level, sel)
		}
	}
	seg := selectChoice(LevelRequires, "artifact fixture-hook", manifest.OriginNpm)
	_, err := Select(selectPackage(), manifest.OriginUv, []Choice{seg}, nil, present)
	var se *SelectionError
	if !errors.As(err, &se) || se.Reason != ReasonUndeclared || se.Level != LevelRecorded {
		t.Fatalf("segment alone switched away from a retired origin: %v", err)
	}
	if sel, err := Select(selectPackage(), manifest.OriginBrew, nil, nil, present); err != nil || sel.Recorded != manifest.OriginBrew || sel.Switch {
		t.Fatalf("recorded origin not carried: %+v %v", sel, err)
	}
}
