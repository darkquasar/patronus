package provision

import (
	"errors"
	"fmt"
	"strings"

	"github.com/darkquasar/patronus/internal/diff"
	"github.com/darkquasar/patronus/internal/manifest"
	"github.com/darkquasar/patronus/internal/pins"
	"github.com/darkquasar/patronus/internal/registry"
)

// This file turns a request (seeds, explicit choices, recorded origins, user
// preferences, host presence) into the complete deterministic plan input
// (IM-21, IM-22, IM-24, IM-26 and the plan's cross-scope dependents): closure
// with provenance, origin selection per package, needs/suggests readiness,
// package intents in the diff shapes, explicit global/local effects and the
// lock selection data. It performs no writes, fetches or permission checks;
// those belong to the apply and ownership tasks.

// Request scopes: where the requested artifacts land. Packages are
// machine-wide regardless, except native Pi packages, which keep Pi's own
// local/global semantics and so follow the request scope.
const (
	ScopeGlobal  = "global"
	ScopeProject = "project"
)

// Effect actions.
const (
	EffectInstall           = "install"            // a new item lands in this scope
	EffectExisting          = "existing"           // the package is already installed (recorded origin); no new install
	EffectRegisterDependent = "register-dependent" // the global package record gains a reverse reference to the dependent artifact
)

// Request is the planner's input. Seeds are bare catalogue names in request
// order; Recorded maps installed packages to their recorded origin; Choices
// are the command-line and profile choices (requires segments come from the
// closure); Preferences is the user's configured origin order; Present
// reports host tools on PATH (nil means every tool is present).
type Request struct {
	Target      string
	Scope       string
	Platform    string
	Seeds       []string
	Recorded    map[string]string
	Choices     []Choice
	Preferences []string
	Present     func(string) bool
}

// Item is one plan item: its closure member, its host needs (declared plus
// the selected origin's implied need) and suggestions, and for a package the
// selection with the choice that decided it and the package intent. Blocked
// is the first reason the item cannot proceed; Warnings carry advisories,
// overridden choices and switches.
type Item struct {
	Member    Member
	Needs     []string
	Suggests  []string
	Selection *Selection
	Chosen    Choice
	Intent    *diff.PackageIntent
	Blocked   *diff.Block
	Warnings  []string
}

// Effect is one explicit effect the deploy would authorize: a package or
// artifact landing in a scope, or the registration of a dependent artifact on
// a (new or existing) global package record.
type Effect struct {
	Scope     string
	Family    manifest.Family
	Name      string
	Action    string
	Dependent string
}

// LockSelection is the closure's lock selection data for one item: both the
// artifact and the package it pulled are carried. Origin, Reference and the
// host platform's PinDigest (placed origins) fill lock.EntryV5; the lock
// writer adds the manifest digest.
type LockSelection struct {
	Name      string
	Family    manifest.Family
	Source    string
	Origin    string
	Reference string
	PinDigest string
}

// Plan is the complete deterministic plan input.
type Plan struct {
	Target   string
	Items    []Item
	Effects  []Effect
	Lock     []LockSelection
	Warnings []string
}

// Names lists the plan items in order.
func (p *Plan) Names() []string {
	out := make([]string, len(p.Items))
	for i, it := range p.Items {
		out[i] = it.Member.Name
	}
	return out
}

// Blocked lists the blocked items; any one of them prevents every fetch,
// manager call and destination write.
func (p *Plan) Blocked() []Item {
	var out []Item
	for _, it := range p.Items {
		if it.Blocked != nil {
			out = append(out, it)
		}
	}
	return out
}

// Prepare produces the plan input. Graph faults, conflicting explicit choices
// and undeclared explicit origins are errors (nothing to show safely); a
// missing need, an unsupported platform and no usable origin are blocks on
// the item, so the whole plan stays visible.
func Prepare(cat *registry.InstallModelCatalog, req Request) (*Plan, error) {
	if req.Target == "" {
		req.Target = "all"
	}
	if req.Scope == "" {
		req.Scope = ScopeProject
	}
	present := req.Present
	if present == nil {
		present = func(string) bool { return true }
	}
	members, err := Close(req.Seeds, cat.InstallModelItem)
	if err != nil {
		return nil, err
	}
	choices := append(append([]Choice(nil), req.Choices...), RequiresChoices(members)...)
	plan := &Plan{Target: req.Target}
	for _, m := range members {
		it := Item{Member: m}
		switch m.Family {
		case manifest.FamilyArtifact:
			a := cat.FindInstallModelArtifact(m.Name)
			it.Needs, it.Suggests = a.Manifest.Needs, a.Manifest.Suggests
		case manifest.FamilyPackage:
			if err := preparePackage(&it, *cat.FindPackage(m.Name).Manifest, req, choices, present); err != nil {
				return nil, err
			}
		}
		if missing := absent(it.Needs, present); len(missing) > 0 {
			detail := fmt.Sprintf("%s needs host tool(s) %s, which are absent; Patronus never installs host tools", m.Label(), strings.Join(missing, ", "))
			if it.Blocked == nil {
				it.Blocked = &diff.Block{Reason: diff.BlockNeed, Detail: detail, Tried: missing}
			} else {
				it.Warnings = append(it.Warnings, detail)
			}
		}
		for _, s := range absent(it.Suggests, present) {
			it.Warnings = append(it.Warnings, fmt.Sprintf("%s suggests %s, which is absent (advisory, never blocks)", m.Label(), s))
		}
		if it.Intent != nil {
			it.Intent.Blocked = it.Blocked
		}
		plan.Items = append(plan.Items, it)
		plan.Warnings = append(plan.Warnings, it.Warnings...)
	}
	plan.Lock, plan.Effects = lockSelections(cat, plan.Items, req), effects(plan.Items, req)
	return plan, nil
}

// preparePackage checks the host platform, selects the origin and fills the
// package intent, needs and provenance warnings for one package item.
func preparePackage(it *Item, pkg manifest.Package, req Request, choices []Choice, present func(string) bool) error {
	it.Needs, it.Suggests = pkg.Needs, pkg.Suggests
	intent := &diff.PackageIntent{Package: pkg.Name, Platform: req.Platform, Pending: true, Placement: placementMode(pkg)}
	it.Intent = intent
	if req.Platform != "" && !platformCovered(pkg.Platforms, req.Platform) {
		it.Blocked = &diff.Block{Reason: diff.BlockPlatform, Detail: fmt.Sprintf("%s declares platforms %s; host %s is outside them", it.Member.Label(), strings.Join(pkg.Platforms, ", "), req.Platform), Tried: pkg.Platforms}
	}
	d, err := decide(pkg, req.Recorded[pkg.Name], choices, req.Preferences, present)
	if err != nil {
		var se *SelectionError
		if errors.As(err, &se) && se.Reason == ReasonBlocked {
			if it.Blocked == nil {
				it.Blocked = &diff.Block{Reason: diff.BlockOrigin, Detail: se.Error(), Tried: se.Tried}
			}
			return nil
		}
		return err
	}
	sel := d.Selection
	it.Selection, it.Chosen = &sel, d.Chosen
	intent.Origin, intent.Reference = d.Origin, referenceFor(pkg, d.Origin)
	if need := manifest.ImpliedNeed(d.Origin); need != "" {
		it.Needs = append(append([]string(nil), pkg.Needs...), need)
	}
	for i, c := range pkg.Commands {
		export := c.Name
		if i == 0 {
			export = ""
		}
		intent.Commands = append(intent.Commands, diff.CommandMaterialization{Package: pkg.Name, Export: export, Pending: true})
	}
	intent.Advisories = advisories(pkg, d.Origin)
	for _, c := range sel.Overridden {
		it.Warnings = append(it.Warnings, fmt.Sprintf("package %s: %s selects %s, overriding %s (%s)", pkg.Name, d.Chosen.Owner, d.Origin, c.Owner, c.Origin))
	}
	for _, o := range sel.Blocked {
		it.Warnings = append(it.Warnings, fmt.Sprintf("package %s: skipped origin %s (host tool %s absent)", pkg.Name, o, manifest.ImpliedNeed(o)))
	}
	if sel.Switch {
		it.Warnings = append(it.Warnings, fmt.Sprintf("package %s: origin switch from %s (recorded) to %s selected by %s; a switch needs explicit confirmation beyond --deploy", pkg.Name, req.Recorded[pkg.Name], d.Origin, d.Chosen.Owner))
	}
	return nil
}

func absent(tools []string, present func(string) bool) []string {
	var out []string
	for _, t := range tools {
		if !present(t) {
			out = append(out, t)
		}
	}
	return out
}

func platformCovered(declared []string, host string) bool {
	for _, d := range declared {
		if manifest.PlatformCovers(d, host) {
			return true
		}
	}
	return len(declared) == 0
}

func placementMode(pkg manifest.Package) string {
	switch {
	case pkg.Placement != nil && pkg.Placement.Mode != "":
		return pkg.Placement.Mode
	case pkg.From.Patronus != nil:
		return manifest.PlacementTree
	case pkg.From.Github != nil:
		return manifest.PlacementBinary
	}
	return ""
}

// referenceFor renders the origin reference the plan and lock record for a
// package under the selected origin.
func referenceFor(pkg manifest.Package, origin string) string {
	f := pkg.From
	switch origin {
	case manifest.OriginPatronus:
		return f.Patronus.Reference
	case manifest.OriginGithub:
		if f.Github.Path != "" {
			return f.Github.Repository + "@" + f.Github.Commit
		}
		return f.Github.Repository + "@" + f.Github.Release
	case manifest.OriginNpm:
		return f.Npm.Reference + "@" + f.Npm.Version
	case manifest.OriginUv:
		return f.Uv.Reference + "@" + f.Uv.Version
	case manifest.OriginMise:
		return f.Mise.Reference + "@" + f.Mise.Version
	case manifest.OriginBrew:
		if f.Brew.Tap != "" {
			return f.Brew.Tap + "/" + f.Brew.Formula
		}
		return f.Brew.Formula
	case manifest.OriginPi:
		return f.Pi.Reference
	}
	return ""
}

// pinDigestFor is the host platform's pin digest for a placed origin, or
// the single universal pin's.
func pinDigestFor(pkg manifest.Package, origin, platform string) string {
	var set *pins.PinSet
	switch origin {
	case manifest.OriginGithub:
		if pkg.From.Github != nil {
			set = pkg.From.Github.Pins
		}
	case manifest.OriginPatronus:
		if pkg.From.Patronus != nil {
			set = pkg.From.Patronus.Pins
		}
	}
	if set == nil {
		return ""
	}
	for _, p := range set.Pins {
		if p.Platform == "" || p.Platform == platform {
			return p.SHA256
		}
	}
	return ""
}

// advisories collects the display-only texts for the selected origin.
func advisories(pkg manifest.Package, origin string) []diff.Advisory {
	var out []diff.Advisory
	if pkg.Usage != "" {
		out = append(out, diff.Advisory{Kind: diff.AdvisoryUsage, Text: string(pkg.Usage)})
	}
	if w := pkg.ExternalWiring; w != nil {
		out = append(out, diff.Advisory{Kind: diff.AdvisoryExternalWiring, Text: string(w.Command)})
		if w.Cleanup != "" {
			out = append(out, diff.Advisory{Kind: diff.AdvisoryCleanup, Text: string(w.Cleanup)})
		}
	}
	if text, ok := pkg.Uninstall[origin]; ok && text != "" {
		out = append(out, diff.Advisory{Kind: diff.AdvisoryUninstall, Text: string(text)})
	}
	return out
}

// lockSelections carries every closure member into the lock selection data.
func lockSelections(cat *registry.InstallModelCatalog, items []Item, req Request) []LockSelection {
	out := make([]LockSelection, 0, len(items))
	for _, it := range items {
		ls := LockSelection{Name: it.Member.Name, Family: it.Member.Family, Source: "registry"}
		if it.Member.Family == manifest.FamilyPackage && it.Selection != nil {
			pkg := *cat.FindPackage(it.Member.Name).Manifest
			ls.Origin, ls.Reference = it.Selection.Origin, referenceFor(pkg, it.Selection.Origin)
			if manifest.PlacedOrigin(ls.Origin) {
				ls.PinDigest = pinDigestFor(pkg, ls.Origin, req.Platform)
			}
		}
		out = append(out, ls)
	}
	return out
}

// effects lists the explicit effects in closure order: for a package its
// machine-wide (or Pi-scoped) install or existing record plus one dependent
// registration per artifact that requires it directly; for an artifact its
// effect in the request scope.
func effects(items []Item, req Request) []Effect {
	var out []Effect
	for _, it := range items {
		m := it.Member
		switch m.Family {
		case manifest.FamilyPackage:
			scope := ScopeGlobal
			if it.Selection != nil && it.Selection.Origin == manifest.OriginPi {
				scope = req.Scope
			}
			action := EffectInstall
			if _, installed := req.Recorded[m.Name]; installed {
				action = EffectExisting
			}
			out = append(out, Effect{Scope: scope, Family: m.Family, Name: m.Name, Action: action})
			for _, e := range m.RequiredBy {
				if e.Family == manifest.FamilyArtifact {
					out = append(out, Effect{Scope: scope, Family: m.Family, Name: m.Name, Action: EffectRegisterDependent, Dependent: e.Requirer})
				}
			}
		case manifest.FamilyArtifact:
			out = append(out, Effect{Scope: req.Scope, Family: m.Family, Name: m.Name, Action: EffectInstall})
		}
	}
	return out
}
