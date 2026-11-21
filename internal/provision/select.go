package provision

import (
	"github.com/darkquasar/patronus/internal/manifest"
)

// explicitLevels are the levels a user or author names an origin at, most
// specific first (IM-24). Recorded, preference and author levels are implicit.
var explicitLevels = []string{LevelCLI, LevelProfile, LevelRequires}

// decision is Select's full outcome: the public Selection plus the choice that
// decided it, so the plan can show origin provenance (level and owner).
type decision struct {
	Selection
	Chosen Choice
}

// Select resolves the origin for one package (IM-24, IM-25, IM-26).
//
// Precedence is command line, then profile, then requires segment, then the
// user's preference order, then the author's order. Every explicit choice is
// validated and the levels are checked for disagreement before precedence is
// applied, so an invalid or conflicting lower-level choice is reported even
// when a higher level would override it. The choices a winner overrode are
// named in Selection.Overridden, most specific first.
//
// An explicit origin is never replaced: when its host tool is absent the
// selection still names it and readiness blocks the item. With no explicit
// choice the preference and author orders are walked; an origin the package
// does not declare is skipped silently and one whose implied host tool is
// absent is skipped and reported in Selection.Blocked. When every candidate is
// unusable the result is a typed blocked error naming the origins tried.
func Select(pkg manifest.Package, recorded string, choices []Choice, preferences []string, present func(string) bool) (Selection, error) {
	d, err := decide(pkg, recorded, choices, preferences, present)
	return d.Selection, err
}

func decide(pkg manifest.Package, recorded string, choices []Choice, preferences []string, present func(string) bool) (decision, error) {
	if present == nil {
		present = func(string) bool { return true }
	}
	byLevel := map[string][]Choice{}
	for _, c := range choices {
		if c.Package != pkg.Name {
			continue
		}
		byLevel[c.Level] = append(byLevel[c.Level], c)
	}
	if err := validateExplicit(pkg, byLevel); err != nil {
		return decision{}, err
	}

	// Explicit levels, most specific first; lower levels are overridden. Only
	// the command line or a profile may switch an installed package (IM-26):
	// a requires segment never does, so for an installed package the walk
	// stops at the recorded level. The same two levels are the recovery for a
	// recorded origin the package no longer declares: the replacement is a
	// switch that carries the retired origin for removal and confirmation.
	for i, level := range explicitLevels {
		if level == LevelRequires && recorded != "" {
			break
		}
		if len(byLevel[level]) == 0 {
			continue
		}
		d := decision{Chosen: byLevel[level][0]}
		d.Origin = d.Chosen.Origin
		d.Recorded = recorded
		d.Switch = recorded != "" && d.Origin != recorded
		for _, lower := range explicitLevels[i+1:] {
			d.Overridden = append(d.Overridden, byLevel[lower]...)
		}
		return d, nil
	}

	if recorded != "" && !pkg.From.Has(recorded) {
		stale := Choice{Package: pkg.Name, Origin: recorded, Level: LevelRecorded, Owner: "installation record"}
		return decision{}, &SelectionError{Package: pkg.Name, Level: LevelRecorded, Reason: ReasonUndeclared, Choices: []Choice{stale}, Declared: pkg.From.Declared()}
	}

	// Recorded level: the installed origin is kept; a differing segment is
	// named without being acted on, and preferences are not consulted.
	if recorded != "" {
		d := decision{Chosen: Choice{Package: pkg.Name, Origin: recorded, Level: LevelRecorded, Owner: "installation record"}}
		d.Origin, d.Recorded = recorded, recorded
		for _, c := range byLevel[LevelRequires] {
			if c.Origin != recorded {
				d.Overridden = append(d.Overridden, c)
			}
		}
		return d, nil
	}

	// Implicit levels: preference order, then author order.
	var d decision
	tried := map[string]bool{}
	candidates := append(append([]string(nil), preferences...), authorOrder(pkg)...)
	for i, origin := range candidates {
		if !pkg.From.Has(origin) || tried[origin] {
			continue // a valid origin this package does not offer, or one already tried: skipped, not an error
		}
		tried[origin] = true
		if need := manifest.ImpliedNeed(origin); need != "" && !present(need) {
			d.Blocked = append(d.Blocked, origin)
			continue
		}
		d.Origin = origin
		d.Chosen = Choice{Package: pkg.Name, Origin: origin, Level: LevelAuthor, Owner: "author order"}
		if i < len(preferences) {
			d.Chosen.Level, d.Chosen.Owner = LevelPreference, "user configuration"
		}
		return d, nil
	}
	return decision{}, &SelectionError{Package: pkg.Name, Level: LevelAuthor, Reason: ReasonBlocked, Tried: d.Blocked}
}

// validateExplicit checks every explicit level before precedence applies
// (IM-25): an origin the package does not declare is an error naming the
// declared origins, and two choices at one level that disagree are an error
// naming both owners. Levels are checked most specific first.
func validateExplicit(pkg manifest.Package, byLevel map[string][]Choice) error {
	declared := pkg.From.Declared()
	for _, level := range explicitLevels {
		for _, c := range byLevel[level] {
			if !pkg.From.Has(c.Origin) {
				return &SelectionError{Package: pkg.Name, Level: level, Reason: ReasonUndeclared, Choices: []Choice{c}, Declared: declared}
			}
		}
		for _, c := range byLevel[level] {
			if first := byLevel[level][0]; c.Origin != first.Origin {
				return &SelectionError{Package: pkg.Name, Level: level, Reason: ReasonConflict, Choices: []Choice{first, c}}
			}
		}
	}
	return nil
}

// authorOrder is the package's preference order; a single-origin package may
// omit prefer, in which case its one declared origin is the order.
func authorOrder(pkg manifest.Package) []string {
	if len(pkg.Prefer) > 0 {
		return pkg.Prefer
	}
	return pkg.From.Declared()
}
