package pinauthoring

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/darkquasar/patronus/internal/manifest"
	"github.com/darkquasar/patronus/internal/pins"
	"github.com/darkquasar/patronus/internal/provision"
)

// GitHub resolution (IM-16): per declared platform, the digest comes from the
// publisher's checksums file first, then the release metadata digest, then a
// hash of the downloaded bytes. Checksums and metadata that disagree are
// rejected. Locations are built from the exact configured repository, tag and
// asset names, never from upstream-provided URLs.

const (
	githubAcceptHeader  = "application/vnd.github+json"
	githubAPIVersion    = "2022-11-28"
	githubUserAgent     = "patronus-pin"
	githubMetadataLimit = int64(4 << 20)
	githubChecksumLimit = int64(1 << 20)
	githubAssetLimit    = int64(32 << 20)
	githubBundleLimit   = int64(8 << 20)
)

var hexDigestPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

type githubRelease struct {
	TagName string        `json:"tag_name"`
	Assets  []githubAsset `json:"assets"`
}

type githubAsset struct {
	Name   string `json:"name"`
	Digest string `json:"digest"`
}

type githubAttestations struct {
	Attestations []githubAttestationEntry `json:"attestations"`
}

func (r *resolver) apiHeader() http.Header {
	h := http.Header{}
	h.Set("Accept", githubAcceptHeader)
	h.Set("X-GitHub-Api-Version", githubAPIVersion)
	h.Set("User-Agent", githubUserAgent)
	if r.opts.Token != "" {
		h.Set("Authorization", "Bearer "+r.opts.Token)
	}
	return h
}

func (r *resolver) downloadHeader() http.Header {
	h := http.Header{}
	h.Set("User-Agent", githubUserAgent)
	return h
}

func (r *resolver) resolveGithub(ctx context.Context, pkg *manifest.Package, existing *pins.PinSet) (pins.PinSet, error) {
	g := pkg.From.Github
	fail := func(pin, reason string, err error) (pins.PinSet, error) {
		return pins.PinSet{}, &ResolutionError{Package: pkg.Name, Origin: manifest.OriginGithub, Pin: pin, Reason: reason, Err: err}
	}
	platforms, err := manifest.ExpandPlatforms(pkg.Platforms)
	if err != nil {
		return fail("", "platforms", err)
	}
	set := pins.PinSet{Encoding: pins.EncodingVersion, Origin: manifest.OriginGithub, Identity: g.Repository, Platforms: platforms}
	switch {
	case g.Path != "":
		location := r.opts.Endpoints.Raw + "/" + escapeSegments(g.Repository) + "/" + url.PathEscape(g.Commit) + "/" + escapeSegments(g.Path)
		data, err := r.fetch.FetchWithHeader(ctx, location, r.downloadHeader(), githubAssetLimit)
		if err != nil {
			return fail(location, "download repository file", err)
		}
		set.Pins = []pins.Pin{{URL: location, SHA256: pins.Sum(data), Provenance: pins.Provenance{Method: pins.MethodComputed, Ref: g.Commit, Retrieved: r.retrieved()}}}
	default:
		release, err := r.githubRelease(ctx, g.Repository, g.Release)
		if err != nil {
			return fail("", fmt.Sprintf("release %s of %s", g.Release, g.Repository), err)
		}
		checksums, err := r.githubChecksums(ctx, g.Repository, g.Release, release)
		if err != nil {
			return fail("", "publisher checksums", err)
		}
		if g.Asset != "" {
			pin, err := r.githubAssetPin(ctx, g, "", g.Asset, g.Member, release, checksums)
			if err != nil {
				return fail(pin.URL, "resolve asset", err)
			}
			set.Pins = []pins.Pin{pin}
			break
		}
		set.Pins = make([]pins.Pin, 0, len(platforms))
		for _, platform := range platforms {
			asset, ok := g.Assets[platform]
			if !ok {
				return fail(platform, "no declared asset", nil)
			}
			pin, err := r.githubAssetPin(ctx, g, platform, asset, g.MemberFor(platform), release, checksums)
			if err != nil {
				return fail(platform, "resolve asset "+asset, err)
			}
			set.Pins = append(set.Pins, pin)
		}
	}
	declared := g.Attestations != nil && g.Attestations.Declared
	discovered := false
	for i := range set.Pins {
		pin := &set.Pins[i]
		found, locator, err := r.githubAttestation(ctx, pkg.Name, g, pin, declared)
		switch {
		case err != nil && declared:
			return fail(pin.Name(), "declared attestation", err)
		case err != nil && knownDiscovery(existing, pin.SHA256):
			// Indeterminate lookup: the discovery recorded earlier for this very
			// digest stands rather than being erased by a transient failure.
			discovered = true
			r.warnf("package %s: could not check publisher attestations for %s: %v; keeping the discovery recorded earlier for this digest", pkg.Name, path.Base(pin.URL), err)
		case err != nil:
			r.warnf("package %s: could not check publisher attestations for %s: %v", pkg.Name, path.Base(pin.URL), err)
		case found && declared:
			pin.Attestation = locator
			discovered = true
		case found:
			discovered = true
			r.warnf("package %s: publisher attestations exist for %s but the manifest does not declare them; add from.github.attestations to require verification (install follows the manifest)", pkg.Name, path.Base(pin.URL))
		case declared:
			return fail(pin.Name(), "declared attestation", errors.New("no publisher attestation is published for this artifact digest"))
		}
	}
	switch {
	case declared:
		// The effective requirement is written (optional when omitted) so the
		// marked set and the manifest compare equal (IM-18).
		set.Attestations = &pins.AttestationDeclaration{Declared: true, Discovered: discovered, Repository: g.Attestations.Repository, Workflow: g.Attestations.Workflow, Requirement: g.Attestations.EffectiveRequirement()}
	case discovered:
		set.Attestations = &pins.AttestationDeclaration{Declared: false, Discovered: true}
	}
	return set, nil
}

// knownDiscovery reports whether the manifest's current pin set recorded a
// publisher attestation discovery and still pins this exact digest.
func knownDiscovery(existing *pins.PinSet, digest string) bool {
	if existing == nil || existing.Attestations == nil || !existing.Attestations.Discovered {
		return false
	}
	for _, p := range existing.Pins {
		if p.SHA256 == digest {
			return true
		}
	}
	return false
}

// githubRelease fetches the release metadata for the exact tag.
func (r *resolver) githubRelease(ctx context.Context, repo, tag string) (*githubRelease, error) {
	location := r.opts.Endpoints.API + "/repos/" + escapeSegments(repo) + "/releases/tags/" + url.PathEscape(tag)
	data, err := r.fetch.FetchWithHeader(ctx, location, r.apiHeader(), githubMetadataLimit)
	if err != nil {
		return nil, err
	}
	var rel githubRelease
	if err := json.Unmarshal(data, &rel); err != nil {
		return nil, fmt.Errorf("release metadata: %w", err)
	}
	if rel.TagName != tag {
		return nil, fmt.Errorf("release metadata names tag %q, want %q", rel.TagName, tag)
	}
	return &rel, nil
}

func (rel *githubRelease) asset(name string) (githubAsset, bool) {
	for _, a := range rel.Assets {
		if a.Name == name {
			return a, true
		}
	}
	return githubAsset{}, false
}

// checksumAsset reports whether a release asset is a publisher checksum file
// by its name: the conventional checksums.txt / SHA256SUMS families and
// per-asset .sha256 sidecars. Any other shape is not guessed at.
func checksumAsset(name string) bool {
	n := strings.ToLower(name)
	switch {
	case strings.HasSuffix(n, "checksums.txt"), strings.HasSuffix(n, "checksums.sha256"), strings.HasSuffix(n, "checksums-sha256.txt"):
		return true
	case strings.HasSuffix(n, "sha256sums"), strings.HasSuffix(n, "sha256sums.txt"), n == "sha256sum.txt":
		return true
	case strings.HasSuffix(n, ".sha256"), strings.HasSuffix(n, ".sha256sum"):
		return true
	}
	return false
}

// githubChecksums downloads every checksum asset of the release and returns
// asset name to lowercase hex digest, rejecting two files that disagree.
func (r *resolver) githubChecksums(ctx context.Context, repo, tag string, rel *githubRelease) (map[string]string, error) {
	out := map[string]string{}
	for _, a := range rel.Assets {
		if !checksumAsset(a.Name) {
			continue
		}
		location := r.assetLocation(repo, tag, a.Name)
		data, err := r.fetch.FetchWithHeader(ctx, location, r.downloadHeader(), githubChecksumLimit)
		if err != nil {
			return nil, err
		}
		entries, err := parseChecksums(a.Name, data)
		if err != nil {
			return nil, err
		}
		for name, sum := range entries {
			if prev, ok := out[name]; ok && prev != sum {
				return nil, fmt.Errorf("conflicting publisher checksums for %s (%s vs %s)", name, prev, sum)
			}
			out[name] = sum
		}
	}
	return out, nil
}

// parseChecksums reads "<hex>  <name>", "<hex> *<name>", "SHA256 (<name>) =
// <hex>" and, for a sidecar named <asset>.sha256, a bare "<hex>". The file
// name is the whole remainder of the line (spaces included). A digest of
// another algorithm's length (MD5, SHA-1, SHA-384, SHA-512) is not a SHA-256
// claim and is skipped; a malformed SHA-256 claim is an error, so a publisher
// typo never becomes a silently computed pin.
func parseChecksums(fileName string, data []byte) (map[string]string, error) {
	out := map[string]string{}
	sidecar := ""
	lower := strings.ToLower(fileName)
	for _, suffix := range []string{".sha256sum", ".sha256"} {
		if strings.HasSuffix(lower, suffix) {
			sidecar = fileName[:len(fileName)-len(suffix)]
			break
		}
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, sum, ok := checksumLine(line, sidecar)
		if !ok {
			return nil, fmt.Errorf("checksum file %s: unrecognised line %q", fileName, line)
		}
		if sum == "" {
			continue // another algorithm, stated explicitly
		}
		sum = strings.ToLower(strings.TrimPrefix(strings.ToLower(sum), "sha256:"))
		if !hexDigestPattern.MatchString(sum) {
			if otherDigestPattern.MatchString(sum) {
				continue // MD5, SHA-1, SHA-384 or SHA-512: not a SHA-256 claim
			}
			return nil, fmt.Errorf("checksum file %s: malformed SHA-256 claim %q for %s", fileName, sum, name)
		}
		name = path.Base(strings.ReplaceAll(name, "\\", "/"))
		if prev, ok := out[name]; ok && prev != sum {
			return nil, fmt.Errorf("checksum file %s: conflicting entries for %s", fileName, name)
		}
		out[name] = sum
	}
	return out, nil
}

// otherDigestPattern matches hex digests of the other common lengths.
var otherDigestPattern = regexp.MustCompile(`^([0-9a-f]{32}|[0-9a-f]{40}|[0-9a-f]{96}|[0-9a-f]{128})$`)

// checksumLine splits one checksum line into file name and digest text. For
// a BSD-style line naming another algorithm, sum is "" (skip); ok is false
// for a line of no recognised shape.
func checksumLine(line, sidecar string) (name, sum string, ok bool) {
	if algo, rest, found := strings.Cut(line, " ("); found && strings.Contains(rest, ") = ") {
		inner, digest, _ := strings.Cut(rest, ") = ")
		if !strings.EqualFold(strings.TrimSpace(algo), "SHA256") {
			return inner, "", true
		}
		return inner, strings.TrimSpace(digest), true
	}
	i := strings.IndexAny(line, " \t")
	if i < 0 {
		if sidecar == "" {
			return "", "", false
		}
		return sidecar, line, true
	}
	rest := strings.TrimLeft(line[i:], " \t")
	return strings.TrimPrefix(rest, "*"), line[:i], true
}

// escapeSegments percent-encodes each slash-separated component of a
// repository-relative path so reserved characters in a file name travel as
// data, never as URL syntax.
func escapeSegments(p string) string {
	parts := strings.Split(p, "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	return strings.Join(parts, "/")
}

// assetLocation forms the release asset URL from the exact configured names:
// the repository's two segments, the tag as one path component (a slash in a
// tag is encoded, as GitHub spells it) and the asset name as one component.
func (r *resolver) assetLocation(repo, tag, asset string) string {
	return r.opts.Endpoints.Web + "/" + escapeSegments(repo) + "/releases/download/" + url.PathEscape(tag) + "/" + url.PathEscape(asset)
}

// githubAssetPin resolves one asset's digest by the IM-16 chain and records
// how it was established.
func (r *resolver) githubAssetPin(ctx context.Context, g *manifest.GithubOrigin, platform, asset, member string, rel *githubRelease, checksums map[string]string) (pins.Pin, error) {
	pin := pins.Pin{Platform: platform, URL: r.assetLocation(g.Repository, g.Release, asset), Member: member, Provenance: pins.Provenance{Ref: g.Release, Retrieved: r.retrieved()}}
	a, ok := rel.asset(asset)
	if !ok {
		return pin, fmt.Errorf("release %s has no asset %q", g.Release, asset)
	}
	fromChecksums, haveChecksum := checksums[asset]
	fromMetadata := ""
	if a.Digest != "" {
		sum := strings.ToLower(strings.TrimPrefix(a.Digest, "sha256:"))
		if !strings.HasPrefix(strings.ToLower(a.Digest), "sha256:") || !hexDigestPattern.MatchString(sum) {
			return pin, fmt.Errorf("release metadata digest %q for %s is not sha256:<64 hex>", a.Digest, asset)
		}
		fromMetadata = sum
	}
	switch {
	case haveChecksum && fromMetadata != "" && fromChecksums != fromMetadata:
		return pin, fmt.Errorf("conflicting authoritative digests for %s: publisher checksums say sha256:%s, release metadata says sha256:%s", asset, fromChecksums, fromMetadata)
	case haveChecksum:
		pin.SHA256, pin.Provenance.Method = "sha256:"+fromChecksums, pins.MethodChecksums
	case fromMetadata != "":
		pin.SHA256, pin.Provenance.Method = "sha256:"+fromMetadata, pins.MethodMetadata
	default:
		data, err := r.fetch.FetchWithHeader(ctx, pin.URL, r.downloadHeader(), githubAssetLimit)
		if err != nil {
			return pin, err
		}
		pin.SHA256, pin.Provenance.Method = pins.Sum(data), pins.MethodComputed
	}
	return pin, nil
}

// Attestations API paging: GitHub returns at most githubAttestationPageSize
// entries per page; the listing is read page by page until a short page, and
// a digest with more than githubAttestationMaxPages pages is refused rather
// than treated as exhaustively read.
const (
	githubAttestationPageSize = 100
	githubAttestationMaxPages = 10
)

// githubAttestationEntry is one entry of the attestations API: a durable
// bundle_url and/or an inline bundle.
type githubAttestationEntry struct {
	BundleURL string          `json:"bundle_url"`
	Bundle    json.RawMessage `json:"bundle"`
}

// githubAttestationEntries reads every page of the attestations listing for a
// digest. A 404 is an empty listing; any other failure is returned so the
// caller treats the lookup as indeterminate rather than empty.
func (r *resolver) githubAttestationEntries(ctx context.Context, repo, digest string) ([]githubAttestationEntry, error) {
	var out []githubAttestationEntry
	for page := 1; ; page++ {
		if page > githubAttestationMaxPages {
			return nil, fmt.Errorf("attestations listing for %s exceeds %d pages of %d; refusing to treat a partial listing as complete", digest, githubAttestationMaxPages, githubAttestationPageSize)
		}
		location := r.opts.Endpoints.API + "/repos/" + escapeSegments(repo) + "/attestations/" + url.PathEscape(digest) + "?per_page=" + strconv.Itoa(githubAttestationPageSize) + "&page=" + strconv.Itoa(page)
		data, err := r.fetch.FetchWithHeader(ctx, location, r.apiHeader(), githubMetadataLimit)
		if err != nil {
			if page == 1 && strings.Contains(err.Error(), "status 404") {
				return nil, nil
			}
			return nil, err
		}
		var resp githubAttestations
		if err := json.Unmarshal(data, &resp); err != nil {
			return nil, fmt.Errorf("attestations metadata (page %d): %w", page, err)
		}
		out = append(out, resp.Attestations...)
		if len(resp.Attestations) < githubAttestationPageSize {
			return out, nil
		}
	}
}

// githubAttestation queries the attestations API for the pin's digest,
// through every page. For a declared attestation it fetches each entry's
// bundle through the hardened transport and records its locator. With gh
// present on the authoring host (IM-16) it downloads the asset, stages it with
// the bundle and has gh verify the pair against the declared identity before
// the locator is pinned, reporting the outcome; with gh absent it records the
// first durable locator without verification and says so (install-time
// verification through gh still applies, IM-18). An entry that only inlines
// its bundle has no durable location to pin; it is never silently skipped:
// the diagnostic names it when no other entry is usable. For an undeclared
// package it only reports discovery.
func (r *resolver) githubAttestation(ctx context.Context, pkgName string, g *manifest.GithubOrigin, pin *pins.Pin, declared bool) (bool, *pins.Attestation, error) {
	entries, err := r.githubAttestationEntries(ctx, g.Repository, pin.SHA256)
	if err != nil {
		return false, nil, err
	}
	if len(entries) == 0 {
		return false, nil, nil
	}
	if !declared {
		return true, nil, nil
	}
	verify := r.attest.Available()
	var payload []byte
	var dir string
	if verify {
		// gh verifies a file: the asset is downloaded through the hardened
		// transport and must hash to the pin before it is staged.
		payload, err = r.fetch.FetchWithHeader(ctx, pin.URL, r.downloadHeader(), githubAssetLimit)
		if err != nil {
			return true, nil, fmt.Errorf("download asset for gh verification: %w", err)
		}
		if got := pins.Sum(payload); got != pin.SHA256 {
			return true, nil, fmt.Errorf("downloaded asset hashes to %s, resolved pin %s; nothing is verified or pinned", got, pin.SHA256)
		}
		dir, err = os.MkdirTemp("", "patronus-pin-attestation-")
		if err != nil {
			return true, nil, err
		}
		defer os.RemoveAll(dir)
	}
	var reasons []string
	inlineOnly := 0
	for i, entry := range entries {
		if entry.BundleURL == "" {
			inlineOnly++
			continue
		}
		if err := pins.ValidLocation(entry.BundleURL); err != nil {
			reasons = append(reasons, fmt.Sprintf("entry %d: %v", i+1, err))
			continue
		}
		bundle, err := r.fetch.FetchWithHeader(ctx, entry.BundleURL, r.downloadHeader(), githubBundleLimit)
		if err != nil {
			reasons = append(reasons, fmt.Sprintf("entry %d: %v", i+1, err))
			continue
		}
		var header struct {
			MediaType string `json:"mediaType"`
		}
		if err := json.Unmarshal(bundle, &header); err != nil || header.MediaType == "" {
			reasons = append(reasons, fmt.Sprintf("entry %d: bundle at %s has no mediaType", i+1, entry.BundleURL))
			continue
		}
		locator := &pins.Attestation{BundleURL: entry.BundleURL, BundleSHA256: pins.Sum(bundle), Format: header.MediaType, Repository: g.Attestations.Repository, Workflow: g.Attestations.Workflow}
		if !verify {
			fmt.Fprintf(r.out, "note: package %s: gh is absent on this host; recorded the attestation locator for %s without verification (install-time verification through gh still applies, IM-18)\n", pkgName, path.Base(pin.URL))
			return true, locator, nil
		}
		in, err := provision.PrepareAttestationInput(dir, payload, pin.SHA256, bundle, *locator)
		if err != nil {
			reasons = append(reasons, fmt.Sprintf("entry %d: %v", i+1, err))
			continue
		}
		res, err := r.attest.Verify(ctx, in)
		if err != nil {
			reasons = append(reasons, fmt.Sprintf("entry %d: %v", i+1, err))
			continue
		}
		fmt.Fprintf(r.out, "package %s: attestation for %s verified through gh (%d verified attestation(s) reported, exit %d; gh's result is an observation, not a Patronus claim)\n", pkgName, path.Base(pin.URL), res.Verified, res.Run.ExitCode)
		return true, locator, nil
	}
	if inlineOnly > 0 {
		reasons = append(reasons, fmt.Sprintf("%d inline-only entries (a bundle without bundle_url) were not considered; Patronus pins a bundle only at a durable location it can re-fetch and re-verify", inlineOnly))
	}
	if !verify {
		return true, nil, fmt.Errorf("no published attestation has a usable bundle for %s %s among %d listed: %s", g.Attestations.Repository, g.Attestations.Workflow, len(entries), strings.Join(reasons, "; "))
	}
	return true, nil, fmt.Errorf("no published attestation verifies through gh for %s %s among %d listed: %s", g.Attestations.Repository, g.Attestations.Workflow, len(entries), strings.Join(reasons, "; "))
}
