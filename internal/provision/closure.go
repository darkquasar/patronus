package provision

import (
	"errors"

	"github.com/darkquasar/patronus/internal/manifest"
	"github.com/darkquasar/patronus/internal/requires"
)

// Edge is one requires reference inside a closure: the item that declared it
// (bare name, family and source label) and the parsed reference, whose Origin
// is the installer segment when one was written.
type Edge struct {
	Requirer    string
	Family      manifest.Family
	Source      string
	Requirement manifest.Requirement
}

// Member is one item of a closure with its provenance: whether it was asked
// for directly and every requirer inside the closure that reached it, in
// closure order. Provenance is retained before deduplication so diagnostics
// can name owners after an item is listed once.
type Member struct {
	Name       string
	Family     manifest.Family
	Source     string
	Seed       bool
	RequiredBy []Edge
}

// Label is the member's display label: "family name (source)".
func (m Member) Label() string { return itemLabel(m.Family, m.Name, m.Source) }

func itemLabel(family manifest.Family, name, source string) string {
	label := string(family) + " " + name
	if source != "" {
		label += " (" + source + ")"
	}
	return label
}

// Close computes the topological artifact and package closure of seeds (bare
// names), dependency before dependent, deterministic for equal inputs. Every
// graph fault (unknown seed, invalid, dangling or family-mismatched reference,
// undeclared installer segment, cycle) is a RequirementError labelled with the
// declaring item and wrapping the requires fault.
func Close(seeds []string, items requires.InstallModelLookup) ([]Member, error) {
	return CloseExcluding(seeds, nil, items)
}

// CloseExcluding is Close with profile exclusions (`without`): excluded names
// are dropped from the seeds and never pulled back through an edge, and a
// retained item that requires an excluded one is a RequirementError.
func CloseExcluding(seeds, excluded []string, items requires.InstallModelLookup) ([]Member, error) {
	order, err := requires.ExpandInstallModelExcluding(seeds, excluded, items)
	if err != nil {
		var ge *requires.InstallModelError
		if errors.As(err, &ge) {
			source := "request"
			if ge.Reason != requires.ReasonUnknown {
				source = itemLabel(ge.Family, ge.Item, ge.Source)
			}
			return nil, &RequirementError{Source: source, Requirement: ge.Requirement, Err: err}
		}
		return nil, err
	}
	seedSet := make(map[string]bool, len(seeds))
	for _, s := range seeds {
		seedSet[s] = true
	}
	members := make([]Member, 0, len(order))
	index := make(map[string]int, len(order))
	for i, name := range order {
		it, _ := items(name)
		members = append(members, Member{Name: name, Family: it.Family, Source: it.Source, Seed: seedSet[name]})
		index[name] = i
	}
	for _, m := range members {
		it, _ := items(m.Name)
		for _, text := range it.Requires {
			req, err := manifest.ParseRequirement(text) // already validated by the expansion
			if err != nil {
				return nil, &RequirementError{Source: m.Label(), Requirement: text, Err: err}
			}
			target := &members[index[req.Name]]
			target.RequiredBy = append(target.RequiredBy, Edge{Requirer: m.Name, Family: m.Family, Source: m.Source, Requirement: req})
		}
	}
	return members, nil
}

// RequiresChoices turns every installer segment in the closure into a
// requires-level origin choice owned by the declaring item (IM-20, IM-25), in
// closure order, so Select can detect disagreeing segments naming both.
func RequiresChoices(members []Member) []Choice {
	var out []Choice
	for _, m := range members {
		for _, e := range m.RequiredBy {
			if e.Requirement.Origin == "" {
				continue
			}
			out = append(out, Choice{Package: m.Name, Origin: e.Requirement.Origin, Level: LevelRequires, Owner: string(e.Family) + " " + e.Requirer})
		}
	}
	return out
}
