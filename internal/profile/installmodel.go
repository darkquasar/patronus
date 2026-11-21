package profile

import (
	"fmt"
	"path/filepath"
	"sort"

	"github.com/darkquasar/patronus/internal/manifest"
	"github.com/darkquasar/patronus/internal/provision"
	"github.com/darkquasar/patronus/internal/registry"
	"github.com/darkquasar/patronus/internal/source"
)

// This file is the install-model counterpart of Resolve: it expands an
// InstallModelProfile (structured selections, IM-25) against an
// InstallModelCatalog. It keeps extends (lists append, scalars replace),
// without (subtract by base name), `name@tool` flavours and sourced-name
// schemes, and additionally carries every origin-bearing selection as a
// profile-level provision.Choice owned by the profile that declared it, so
// two profiles that disagree are both named when Select runs (AC-03).
//
// Unlike Resolve it does not pull the requires closure: the install-model
// closure (provision.Close/Prepare) retains provenance and validates edges,
// so the coordinator composes the two. Resolve is unchanged until the
// hard-cut integration replaces dispatch.

// InstallModelItem is one install target an install-model profile selected.
// Origin is the explicit origin the selection carried ("" for a plain
// entry); Profile is the profile whose layer declared the entry, through
// extends.
type InstallModelItem struct {
	Name    string
	Slot    string
	Family  manifest.Family
	Source  string
	Origin  string
	Profile string
}

// ResolvedInstallModel is the resolution of an install-model profile for a
// target tool: the selected items in fixed layer order (deduped on base
// name), the profile-level origin choices with their owners, the base names
// `without` subtracted, and warnings.
type ResolvedInstallModel struct {
	Target   string
	Profile  *manifest.InstallModelProfile
	Items    []InstallModelItem
	Choices  []provision.Choice
	Excluded []string
	Warnings []string
}

// Names returns the resolved item names in order.
func (r *ResolvedInstallModel) Names() []string {
	out := make([]string, len(r.Items))
	for i, it := range r.Items {
		out[i] = it.Name
	}
	return out
}

// Sources maps each resolved item name to its lock source ("registry" for
// catalogue names, the exact reference for sourced items), the shape
// provision.Request.Sources takes.
func (r *ResolvedInstallModel) Sources() map[string]string {
	out := make(map[string]string, len(r.Items))
	for _, it := range r.Items {
		out[it.Name] = it.Source
	}
	return out
}

// installModelEntry is one composed layer entry with the profile that
// declared it.
type installModelEntry struct {
	slot    string
	sel     manifest.Selection
	profile string
}

// installModelSlots is the fixed layer order, matching flattenLayers.
var installModelSlots = []string{"instructions", "capabilities", "context", "tools", "memory", "sandbox", "observability", "eval", "guardrails", "orchestration"}

func installModelLists(l *manifest.InstallModelProfileLayers) map[string]manifest.SelectionList {
	return map[string]manifest.SelectionList{
		"instructions": l.Instructions, "capabilities": l.Capabilities, "context": l.Context, "tools": l.Tools,
		"sandbox": l.Sandbox, "observability": l.Observability, "eval": l.Eval, "guardrails": l.Guardrails, "orchestration": l.Orchestration,
	}
}

// ResolveInstallModel expands a named install-model profile for a target tool
// (a harness name, or "" / "all" for the tool-agnostic baseline, which drops
// every `@tool` flavour). Pure: it reads only cat.
func ResolveInstallModel(cat *registry.InstallModelCatalog, name, tool string) (*ResolvedInstallModel, error) {
	layers, prof, err := composeInstallModel(cat, name, map[string]bool{})
	if err != nil {
		return nil, err
	}
	if tool == "" {
		tool = "all"
	}
	out := &ResolvedInstallModel{Profile: prof, Target: tool}
	if prof.Status == "stub" {
		out.Warnings = append(out.Warnings, fmt.Sprintf("profile %q is a stub: layers marked TODO are not yet populated", name))
	}
	var flat []installModelEntry
	for _, slot := range installModelSlots {
		flat = append(flat, layers[slot]...)
	}
	excluded, unmatched := excludeSet(prof.Without)
	for _, e := range flat {
		delete(unmatched, e.sel.Base())
	}
	for _, dropped := range sortedSet(unmatched) {
		out.Warnings = append(out.Warnings, fmt.Sprintf("profile %q: without %q matched nothing", name, dropped))
	}
	out.Excluded = sortedSet(excluded)

	seen := map[string]bool{}
	for _, e := range flat {
		base, flavour := e.sel.Base(), e.sel.Flavour()
		if excluded[base] {
			continue // subtracted by `without`, choices included
		}
		if flavour != "" && flavour != tool {
			continue // a flavour for a different tool: conditional on its target
		}
		it, ok := resolveInstallModelItem(cat, base, e.slot, e.sel.Origin, e.profile)
		if !ok {
			out.Warnings = append(out.Warnings, fmt.Sprintf("profile %q slot %q: %q not resolvable — skipped (not yet sourced?)", name, e.slot, base))
			continue
		}
		if e.sel.Origin != "" && it.Family == manifest.FamilyPackage {
			out.Choices = appendChoice(out.Choices, provision.Choice{Package: base, Origin: e.sel.Origin, Level: provision.LevelProfile, Owner: "profile " + e.profile})
		}
		if seen[base] {
			continue // dedup on the base name; every origin choice was already kept
		}
		seen[base] = true
		out.Items = append(out.Items, it)
	}
	return out, nil
}

// composeInstallModel returns the composed layers of a profile, parent first:
// list layers append (deduped on the whole selection, so two origins for one
// package both survive to the conflict check), the memory scalar is replaced.
// Each entry remembers the profile that declared it.
func composeInstallModel(cat *registry.InstallModelCatalog, name string, visiting map[string]bool) (map[string][]installModelEntry, *manifest.InstallModelProfile, error) {
	if visiting[name] {
		return nil, nil, fmt.Errorf("profile extends cycle detected at %q", name)
	}
	visiting[name] = true
	entry := cat.FindInstallModelProfile(name)
	if entry == nil {
		return nil, nil, fmt.Errorf("unknown profile %q", name)
	}
	prof := entry.Manifest
	layers := map[string][]installModelEntry{}
	if prof.Extends != "" {
		parent, _, err := composeInstallModel(cat, prof.Extends, visiting)
		if err != nil {
			return nil, nil, err
		}
		layers = parent
	}
	for slot, list := range installModelLists(&prof.Layers) {
		for _, sel := range list {
			if !hasSelection(layers[slot], sel) {
				layers[slot] = append(layers[slot], installModelEntry{slot: slot, sel: sel, profile: name})
			}
		}
	}
	if !prof.Layers.Memory.IsZero() {
		layers["memory"] = []installModelEntry{{slot: "memory", sel: prof.Layers.Memory, profile: name}}
	}
	return layers, prof, nil
}

func hasSelection(entries []installModelEntry, sel manifest.Selection) bool {
	for _, e := range entries {
		if e.sel == sel {
			return true
		}
	}
	return false
}

func appendChoice(choices []provision.Choice, c provision.Choice) []provision.Choice {
	for _, have := range choices {
		if have == c {
			return choices
		}
	}
	return append(choices, c)
}

// resolveInstallModelItem classifies a base name against the catalogue: bare
// names by catalogue name; sourced references by the catalogue entry that was
// registered from that source (its validated manifest name is the item
// identity, the exact reference stays the lock source).
func resolveInstallModelItem(cat *registry.InstallModelCatalog, base, slot, origin, profile string) (InstallModelItem, bool) {
	ref, err := source.Parse(base)
	if err != nil {
		return InstallModelItem{}, false
	}
	name, fam, ok := installModelIdentity(cat, ref)
	if !ok {
		return InstallModelItem{}, false
	}
	return InstallModelItem{Name: name, Slot: slot, Family: fam, Source: ref.LockSource(), Origin: origin, Profile: profile}, true
}

// installModelIdentity maps a reference to a catalogue item: a bare name by
// name; a file: reference by the entry whose local directory is that path; a
// git:/https: reference by the entry registered under that URL.
func installModelIdentity(cat *registry.InstallModelCatalog, ref *source.Ref) (string, manifest.Family, bool) {
	if ref.Scheme == source.Registry {
		switch {
		case cat.FindPackage(ref.Name) != nil:
			return ref.Name, manifest.FamilyPackage, true
		case cat.FindInstallModelArtifact(ref.Name) != nil:
			return ref.Name, manifest.FamilyArtifact, true
		}
		return "", "", false
	}
	matches := func(src registry.Source) bool {
		if ref.Scheme == source.File {
			return src.LocalDir != "" && sameLocalPath(src.LocalDir, ref.Path)
		}
		return src.TarballURL != "" && src.TarballURL == ref.Raw
	}
	for _, p := range cat.Packages {
		if matches(p.Source) {
			return p.Manifest.Name, manifest.FamilyPackage, true
		}
	}
	for _, a := range cat.Artifacts {
		if matches(a.Source) {
			return a.Manifest.Name, manifest.FamilyArtifact, true
		}
	}
	return "", "", false
}

// sameLocalPath compares two local paths after cleaning, resolving a relative
// reference against the working directory.
func sameLocalPath(have, want string) bool {
	if filepath.Clean(have) == filepath.Clean(want) {
		return true
	}
	abs, err := filepath.Abs(want)
	return err == nil && filepath.Clean(have) == abs
}

func sortedSet(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
