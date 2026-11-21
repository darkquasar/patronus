// Package pinauthoring is the explicitly networked authoring-time pin
// resolver (IM-16, plan "Pins"): it reads one package manifest directly
// through the T1 codecs, resolves its placed-origin pins, marks them with the
// T1 integrity mark and previews or, with Deploy, writes the manifest. It is
// a source-authoring tool, never part of the install path and never run in CI.
package pinauthoring

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
	"znkr.io/diff/textdiff"

	"github.com/darkquasar/patronus/internal/manifest"
	"github.com/darkquasar/patronus/internal/pins"
	"github.com/darkquasar/patronus/internal/provision"
	"github.com/darkquasar/patronus/internal/registry"
)

// Endpoints are the upstream bases the GitHub resolver talks to; tests point
// them at a local TLS server.
type Endpoints struct {
	API string // release metadata and attestations: https://api.github.com
	Web string // release asset downloads: https://github.com
	Raw string // repository files at a commit: https://raw.githubusercontent.com
}

// DefaultEndpoints are the public GitHub hosts.
var DefaultEndpoints = Endpoints{API: "https://api.github.com", Web: "https://github.com", Raw: "https://raw.githubusercontent.com"}

// Options bind the catalogue root, the package name and the deploy decision,
// with injected transport and clock for tests.
type Options struct {
	CatalogRoot string
	Package     string
	Deploy      bool

	// Transport is the HTTPS round tripper (nil: proxy-aware default); Now is
	// the clock the retrieval date is recorded from (nil: time.Now).
	Transport http.RoundTripper
	Now       func() time.Time

	// Endpoints default to the public GitHub hosts. Token, when set, is sent
	// as a bearer token to the API (rate limits); it never reaches downloads.
	Endpoints Endpoints
	Token     string

	// BuildOut is the `patronus build` output tree holding first-party kit
	// tarballs and .sha256 sidecars (default <CatalogRoot>/registry); BaseURL
	// is the published base the patronus-origin pin URL is formed from
	// (default the official registry).
	BuildOut string
	BaseURL  string

	// Attest verifies a declared attestation bundle at authoring time (nil:
	// the embedded trust material through provision.AttestationVerifier).
	Attest provision.AttestationChecker
}

// ResolutionError is a pin that could not be resolved. Nothing is written
// when it is returned. It unwraps the underlying failure.
type ResolutionError struct {
	Package string
	Origin  string
	Pin     string // platform or location, "" when the whole origin failed
	Reason  string
	Err     error
}

func (e *ResolutionError) Error() string {
	where := fmt.Sprintf("package %s (%s)", e.Package, e.Origin)
	if e.Pin != "" {
		where += " pin " + e.Pin
	}
	if e.Err != nil {
		return fmt.Sprintf("%s: %s: %v", where, e.Reason, e.Err)
	}
	return fmt.Sprintf("%s: %s", where, e.Reason)
}

// Unwrap exposes the underlying failure.
func (e *ResolutionError) Unwrap() error { return e.Err }

const (
	retrievedLayout = "2006-01-02"
	manifestFile    = "patronus.yaml"
	packagesDir     = "packages"
	defaultBuildOut = "registry"
)

// Run resolves the package's placed-origin pins and previews the manifest
// change (Deploy false: writes nothing) or writes the manifest (Deploy true).
// A failed resolution writes nothing and returns a *ResolutionError.
func Run(ctx context.Context, opts Options, w io.Writer) error {
	if !manifest.ValidCatalogName(opts.Package) {
		return fmt.Errorf("package name %q is not a valid catalogue name", opts.Package)
	}
	if _, err := os.Stat(opts.CatalogRoot); err != nil {
		return fmt.Errorf("catalogue root %s: %w", opts.CatalogRoot, err)
	}
	// Every read and write goes through a handle rooted at the catalogue: a
	// symlinked ancestor cannot redirect the manifest read or the later
	// replacement outside the tree the operator named.
	catalog, err := os.OpenRoot(opts.CatalogRoot)
	if err != nil {
		return fmt.Errorf("catalogue root %s: %w", opts.CatalogRoot, err)
	}
	defer catalog.Close()
	relPath := filepath.ToSlash(filepath.Join(packagesDir, opts.Package, manifestFile))
	path := filepath.Join(packagesDir, opts.Package, manifestFile)
	original, err := catalog.ReadFile(path)
	if err != nil {
		return fmt.Errorf("package %s: manifest %s: %w", opts.Package, relPath, err)
	}
	// The author declaration is validated with its generated pins stripped
	// (manifest.Package.Validate through DecodePackage): stale pins from an
	// earlier release are regenerated, never a reason to refuse. The proposed
	// output is held to ValidatePublished below.
	declaration, err := stripPins(original)
	if err != nil {
		return fmt.Errorf("package %s: %s: %w", opts.Package, relPath, err)
	}
	pkg, err := manifest.DecodePackage(declaration)
	if err != nil {
		return fmt.Errorf("package %s: %s: %w", opts.Package, relPath, err)
	}
	if pkg.Name != opts.Package {
		return fmt.Errorf("package %s: %s declares name %q", opts.Package, relPath, pkg.Name)
	}
	recorded := recordedPins(original)
	r, err := newResolver(opts, w)
	if err != nil {
		return err
	}
	current := original
	changed := false
	for _, origin := range pkg.From.Declared() {
		if !manifest.PlacedOrigin(origin) {
			continue
		}
		existing := recorded[origin]
		resolved, err := r.resolve(ctx, pkg, origin, existing)
		if err != nil {
			return err
		}
		if sameResolution(existing, resolved) {
			fmt.Fprintf(w, "pins unchanged for %s (%s): resolved identical digests; nothing to write\n", pkg.Name, origin)
			continue
		}
		marked, err := pins.Mark(resolved)
		if err != nil {
			return &ResolutionError{Package: pkg.Name, Origin: origin, Reason: "integrity mark", Err: err}
		}
		current, err = writePins(current, origin, marked)
		if err != nil {
			return &ResolutionError{Package: pkg.Name, Origin: origin, Reason: "render manifest", Err: err}
		}
		changed = true
	}
	if !changed {
		return nil
	}
	published, err := manifest.DecodePackage(current)
	if err != nil {
		return &ResolutionError{Package: pkg.Name, Origin: "pins", Reason: "generated manifest does not decode", Err: err}
	}
	if err := published.ValidatePublished(); err != nil {
		return &ResolutionError{Package: pkg.Name, Origin: "pins", Reason: "generated manifest is not publishable", Err: err}
	}
	fmt.Fprintf(w, "--- a/%s\n+++ b/%s\n%s", relPath, relPath, textdiff.Unified(string(original), string(current)))
	fmt.Fprintf(w, "note: a pin change is a manifest change; bump the version of %s (ADR-0004)\n", pkg.Name)
	if !opts.Deploy {
		fmt.Fprintf(w, "preview: no changes written; run with --deploy to write %s\n", relPath)
		return nil
	}
	if err := replaceSnapshot(catalog, path, original, current); err != nil {
		return fmt.Errorf("package %s: write %s: %w", pkg.Name, relPath, err)
	}
	fmt.Fprintf(w, "wrote %s\n", relPath)
	return nil
}

// resolver holds the resolved options for one run.
type resolver struct {
	opts   Options
	fetch  *provision.PlacedFetcher
	now    time.Time
	attest provision.AttestationChecker
	out    io.Writer
}

func newResolver(opts Options, w io.Writer) (*resolver, error) {
	if opts.Endpoints == (Endpoints{}) {
		opts.Endpoints = DefaultEndpoints
	}
	for _, base := range []string{opts.Endpoints.API, opts.Endpoints.Web, opts.Endpoints.Raw} {
		if err := pins.ValidLocation(base); err != nil {
			return nil, fmt.Errorf("endpoint: %w", err)
		}
	}
	if opts.BuildOut == "" {
		opts.BuildOut = filepath.Join(opts.CatalogRoot, defaultBuildOut)
	}
	if opts.BaseURL == "" {
		opts.BaseURL = registry.DefaultRegistryURL
	}
	opts.BaseURL = strings.TrimRight(opts.BaseURL, "/")
	if err := pins.ValidLocation(opts.BaseURL); err != nil {
		return nil, fmt.Errorf("base url: %w", err)
	}
	now := time.Now()
	if opts.Now != nil {
		now = opts.Now()
	}
	fetch := provision.DefaultPlacedFetcher()
	if opts.Transport != nil {
		fetch.Transport = opts.Transport
	}
	attest := opts.Attest
	if attest == nil {
		trust, err := provision.EmbeddedTrustMaterial()
		if err != nil {
			return nil, err
		}
		attest = &provision.AttestationVerifier{Trust: trust, Now: func() time.Time { return now }}
	}
	return &resolver{opts: opts, fetch: fetch, now: now, attest: attest, out: w}, nil
}

func (r *resolver) warnf(format string, args ...any) {
	fmt.Fprintf(r.out, "warning: "+format+"\n", args...)
}

func (r *resolver) retrieved() string { return r.now.UTC().Format(retrievedLayout) }

// resolve produces the origin's pin set; existing is the set the manifest
// currently carries (nil when none), consulted only to keep a previously
// recorded attestation discovery when the lookup is indeterminate.
func (r *resolver) resolve(ctx context.Context, pkg *manifest.Package, origin string, existing *pins.PinSet) (pins.PinSet, error) {
	switch origin {
	case manifest.OriginGithub:
		return r.resolveGithub(ctx, pkg, existing)
	case manifest.OriginPatronus:
		return r.resolvePatronus(pkg)
	}
	return pins.PinSet{}, &ResolutionError{Package: pkg.Name, Origin: origin, Reason: "origin has no pins"}
}

// recordedPins reads the pin sets the manifest currently carries without
// validating them against the declaration (they may be stale); only the
// unchanged-resolution comparison consults them. An undecodable document
// yields no recorded pins.
func recordedPins(doc []byte) map[string]*pins.PinSet {
	var raw manifest.Package
	if err := yaml.Unmarshal(doc, &raw); err != nil {
		return nil
	}
	out := map[string]*pins.PinSet{}
	if raw.From.Github != nil {
		out[manifest.OriginGithub] = raw.From.Github.Pins
	}
	if raw.From.Patronus != nil {
		out[manifest.OriginPatronus] = raw.From.Patronus.Pins
	}
	return out
}

// sameResolution reports whether a freshly resolved set carries the same
// locations, digests, members, provenance method/ref and attestation data as
// the recorded one: only the retrieval date and the marks may differ. A
// re-run on unchanged upstream bytes then rewrites nothing.
func sameResolution(existing *pins.PinSet, resolved pins.PinSet) bool {
	if existing == nil {
		return false
	}
	strip := func(s pins.PinSet) ([]byte, error) {
		s.Integrity = ""
		s.Pins = append([]pins.Pin(nil), s.Pins...)
		for i := range s.Pins {
			s.Pins[i].Integrity = ""
			s.Pins[i].Provenance.Retrieved = ""
		}
		return pins.Canonical(s)
	}
	a, err := strip(*existing)
	if err != nil {
		return false
	}
	b, err := strip(resolved)
	if err != nil {
		return false
	}
	return string(a) == string(b)
}

// replaceSnapshot writes data beside path inside the catalogue root and
// renames it into place, but only while the manifest on disk still equals the
// snapshot that was resolved: an author edit made during resolution is kept
// and reported instead of being overwritten. The temporary file is removed on
// any failure.
func replaceSnapshot(catalog *os.Root, path string, snapshot, data []byte) (err error) {
	current, err := catalog.ReadFile(path)
	if err != nil {
		return err
	}
	if !bytes.Equal(current, snapshot) {
		return errors.New("the manifest changed while the pins were being resolved; review the edit and run again")
	}
	var suffix [6]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return err
	}
	tmp := filepath.Join(filepath.Dir(path), "."+filepath.Base(path)+"."+hex.EncodeToString(suffix[:])+".tmp")
	f, err := catalog.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			catalog.Remove(tmp)
		}
	}()
	if _, err = f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return catalog.Rename(tmp, path)
}
