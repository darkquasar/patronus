package requires

import (
	"fmt"
	"sort"
	"strings"

	"github.com/darkquasar/patronus/internal/manifest"
)

// This file is the install-model counterpart of Expand/Validate (IM-20): edges
// are family-qualified `family:name[:origin]` references, the lookup speaks in
// bare names because names are unique across families (I-8), and every fault
// is a typed error carrying the declaring item and its source label. The
// legacy entrypoints are unchanged until the hard-cut integration replaces
// dispatch.

// InstallModelItem is one catalogue item as the install-model closure sees it:
// its family, a display label of where it was declared, its raw requires
// references and, for a package, its declared origins (so an installer
// segment can be checked against them).
type InstallModelItem struct {
	Family   manifest.Family
	Source   string
	Requires []string
	Origins  []string
}

// InstallModelLookup reports an item by bare name and whether it exists.
type InstallModelLookup func(name string) (InstallModelItem, bool)

// Install-model graph fault reasons.
const (
	ReasonUnknown  = "unknown"  // a seed names no catalogue item
	ReasonInvalid  = "invalid"  // a reference is unqualified or malformed
	ReasonDangling = "dangling" // a reference names no catalogue item
	ReasonFamily   = "family"   // the referenced item has another family
	ReasonOrigin   = "origin"   // the installer segment names an undeclared origin
	ReasonCycle    = "cycle"    // the edge closes a dependency cycle
	ReasonExcluded = "excluded" // the edge reaches an item the caller excluded (profile `without`)
)

// InstallModelError is a typed requires-graph fault. Item and Source label the
// declaring item (empty for an unknown seed); Requirement is the reference
// text; Path is the cycle, start to repeat, for ReasonCycle; Err is the
// underlying parse error for ReasonInvalid.
type InstallModelError struct {
	Reason      string
	Item        string
	Family      manifest.Family
	Source      string
	Requirement string
	Detail      string
	Path        []string
	Err         error
}

func (e *InstallModelError) Error() string {
	if e.Reason == ReasonUnknown {
		return fmt.Sprintf("requires: unknown item %q", e.Item)
	}
	label := string(e.Family) + " " + e.Item
	if e.Source != "" {
		label += " (" + e.Source + ")"
	}
	detail := e.Detail
	if e.Err != nil {
		detail = e.Err.Error()
	}
	return fmt.Sprintf("%s: requires %q: %s", label, e.Requirement, detail)
}

// Unwrap exposes the parse error of an invalid reference.
func (e *InstallModelError) Unwrap() error { return e.Err }

// ExpandInstallModel returns the transitive closure of seeds (bare names):
// every seed plus everything reachable through requires edges, ordered
// dependency before dependent, deduped, seed order otherwise preserved and
// references visited in declaration order, so the result is deterministic.
// Unlike Expand it is a gate as well as the closure step: an unknown seed,
// an invalid, dangling or family-mismatched reference, an undeclared installer
// segment or a cycle fails with an InstallModelError.
func ExpandInstallModel(seeds []string, items InstallModelLookup) ([]string, error) {
	return ExpandInstallModelExcluding(seeds, nil, items)
}

// ExpandInstallModelExcluding is ExpandInstallModel with exclusions: an
// excluded seed is dropped, an excluded item is never reached, and an edge
// from a retained item to an excluded one is an InstallModelError with
// ReasonExcluded naming the requirer.
func ExpandInstallModelExcluding(seeds, excluded []string, items InstallModelLookup) ([]string, error) {
	w := &installModelWalk{items: items, onStack: map[string]bool{}, done: map[string]bool{}, excluded: make(map[string]bool, len(excluded))}
	for _, e := range excluded {
		w.excluded[e] = true
	}
	for _, s := range seeds {
		if w.excluded[s] {
			continue
		}
		if _, ok := items(s); !ok {
			return nil, &InstallModelError{Reason: ReasonUnknown, Item: s}
		}
		if err := w.visit(s); err != nil {
			return nil, err
		}
	}
	return w.order, nil
}

// ValidateInstallModel proves the install-model requires graph over names is
// sound: every reference parses, points at a known item of the referenced
// family, names only a declared origin, and the graph has no cycle. Names are
// checked in sorted order so the first fault reported is deterministic.
func ValidateInstallModel(names []string, items InstallModelLookup) error {
	sorted := append([]string(nil), names...)
	sort.Strings(sorted)
	w := &installModelWalk{items: items, onStack: map[string]bool{}, done: map[string]bool{}}
	for _, n := range sorted {
		if _, ok := items(n); !ok {
			return &InstallModelError{Reason: ReasonUnknown, Item: n}
		}
		if err := w.visit(n); err != nil {
			return err
		}
	}
	return nil
}

type installModelWalk struct {
	items    InstallModelLookup
	onStack  map[string]bool
	done     map[string]bool
	excluded map[string]bool
	stack    []string
	order    []string
}

func (w *installModelWalk) visit(name string) error {
	if w.done[name] {
		return nil
	}
	w.onStack[name] = true
	w.stack = append(w.stack, name)
	it, _ := w.items(name)
	for _, text := range it.Requires {
		req, err := checkInstallModelEdge(name, it, text, w.items)
		if err != nil {
			return err
		}
		if w.excluded[req.Name] {
			return &InstallModelError{Reason: ReasonExcluded, Item: name, Family: it.Family, Source: it.Source, Requirement: text, Detail: fmt.Sprintf("%s is excluded by the profile (without), yet %s requires it; drop the requirer or the exclusion", req.Name, name)}
		}
		if w.onStack[req.Name] {
			start := 0
			for i, s := range w.stack {
				if s == req.Name {
					start = i
					break
				}
			}
			path := append(append([]string(nil), w.stack[start:]...), req.Name)
			return &InstallModelError{Reason: ReasonCycle, Item: name, Family: it.Family, Source: it.Source, Requirement: text, Detail: "dependency cycle " + strings.Join(path, " -> "), Path: path}
		}
		if err := w.visit(req.Name); err != nil {
			return err
		}
	}
	w.stack = w.stack[:len(w.stack)-1]
	w.onStack[name] = false
	w.done[name] = true
	w.order = append(w.order, name)
	return nil
}

// checkInstallModelEdge parses one reference of item and resolves it: the
// target exists, has the referenced family and, when a segment names an
// origin, declares it.
func checkInstallModelEdge(name string, it InstallModelItem, text string, items InstallModelLookup) (manifest.Requirement, error) {
	fail := func(reason, detail string, err error) error {
		return &InstallModelError{Reason: reason, Item: name, Family: it.Family, Source: it.Source, Requirement: text, Detail: detail, Err: err}
	}
	req, err := manifest.ParseRequirement(text)
	if err != nil {
		return manifest.Requirement{}, fail(ReasonInvalid, "", err)
	}
	target, ok := items(req.Name)
	if !ok {
		return manifest.Requirement{}, fail(ReasonDangling, fmt.Sprintf("unknown item %q", req.Name), nil)
	}
	if target.Family != req.Family {
		return manifest.Requirement{}, fail(ReasonFamily, fmt.Sprintf("%s is a %s, not an %s", req.Name, target.Family, req.Family), nil)
	}
	if req.Origin != "" && !containsString(target.Origins, req.Origin) {
		return manifest.Requirement{}, fail(ReasonOrigin, fmt.Sprintf("%s does not declare origin %s (declared: %s)", req.Name, req.Origin, strings.Join(target.Origins, ", ")), nil)
	}
	return req, nil
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
