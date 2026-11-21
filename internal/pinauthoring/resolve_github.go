package pinauthoring

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path"
	"regexp"
	"strings"

	"github.com/darkquasar/patronus/internal/manifest"
	"github.com/darkquasar/patronus/internal/pins"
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
	Attestations []struct {
		BundleURL string          `json:"bundle_url"`
		Bundle    json.RawMessage `json:"bundle"`
	} `json:"attestations"`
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

func (r *resolver) resolveGithub(ctx context.Context, pkg *manifest.Package) (pins.PinSet, error) {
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
		location := r.opts.Endpoints.Raw + "/" + g.Repository + "/" + g.Commit + "/" + g.Path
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
		found, locator, err := r.githubAttestation(ctx, g, pin, declared)
		switch {
		case err != nil && declared:
			return fail(pin.Name(), "declared attestation", err)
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
		set.Attestations = &pins.AttestationDeclaration{Declared: true, Discovered: discovered, Repository: g.Attestations.Repository, Workflow: g.Attestations.Workflow}
	case discovered:
		set.Attestations = &pins.AttestationDeclaration{Declared: false, Discovered: true}
	}
	return set, nil
}

// githubRelease fetches the release metadata for the exact tag.
func (r *resolver) githubRelease(ctx context.Context, repo, tag string) (*githubRelease, error) {
	location := r.opts.Endpoints.API + "/repos/" + repo + "/releases/tags/" + tag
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
// <hex>" and, for a sidecar named <asset>.sha256, a bare "<hex>".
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
		fields := strings.Fields(line)
		var name, sum string
		switch {
		case len(fields) >= 4 && strings.EqualFold(fields[0], "SHA256") && fields[2] == "=":
			name, sum = strings.Trim(fields[1], "()"), fields[3]
		case len(fields) >= 2:
			sum, name = fields[0], strings.TrimPrefix(fields[1], "*")
		case len(fields) == 1 && sidecar != "":
			sum, name = fields[0], sidecar
		default:
			return nil, fmt.Errorf("checksum file %s: unrecognised line %q", fileName, line)
		}
		sum = strings.ToLower(strings.TrimPrefix(sum, "sha256:"))
		if !hexDigestPattern.MatchString(sum) {
			continue // another algorithm (md5, sha512) or prose: not a sha256 claim
		}
		name = path.Base(strings.ReplaceAll(name, "\\", "/"))
		if prev, ok := out[name]; ok && prev != sum {
			return nil, fmt.Errorf("checksum file %s: conflicting entries for %s", fileName, name)
		}
		out[name] = sum
	}
	return out, nil
}

func (r *resolver) assetLocation(repo, tag, asset string) string {
	return r.opts.Endpoints.Web + "/" + repo + "/releases/download/" + tag + "/" + asset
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

// githubAttestation queries the attestations API for the pin's digest. For a
// declared attestation it fetches the bundle through the hardened transport,
// records its locator and verifies it against the declared identity before it
// is pinned. For an undeclared package it only reports discovery.
func (r *resolver) githubAttestation(ctx context.Context, g *manifest.GithubOrigin, pin *pins.Pin, declared bool) (bool, *pins.Attestation, error) {
	location := r.opts.Endpoints.API + "/repos/" + g.Repository + "/attestations/" + pin.SHA256
	data, err := r.fetch.FetchWithHeader(ctx, location, r.apiHeader(), githubMetadataLimit)
	if err != nil {
		if strings.Contains(err.Error(), "status 404") {
			return false, nil, nil
		}
		return false, nil, err
	}
	var resp githubAttestations
	if err := json.Unmarshal(data, &resp); err != nil {
		return false, nil, fmt.Errorf("attestations metadata: %w", err)
	}
	if len(resp.Attestations) == 0 {
		return false, nil, nil
	}
	if !declared {
		return true, nil, nil
	}
	var lastErr error
	for _, entry := range resp.Attestations {
		if entry.BundleURL == "" {
			lastErr = errors.New("attestation entry carries no bundle_url to pin")
			continue
		}
		if err := pins.ValidLocation(entry.BundleURL); err != nil {
			lastErr = err
			continue
		}
		bundle, err := r.fetch.FetchWithHeader(ctx, entry.BundleURL, r.downloadHeader(), githubBundleLimit)
		if err != nil {
			lastErr = err
			continue
		}
		var header struct {
			MediaType string `json:"mediaType"`
		}
		if err := json.Unmarshal(bundle, &header); err != nil || header.MediaType == "" {
			lastErr = fmt.Errorf("bundle at %s has no mediaType", entry.BundleURL)
			continue
		}
		locator := &pins.Attestation{BundleURL: entry.BundleURL, BundleSHA256: pins.Sum(bundle), Format: header.MediaType, Repository: g.Attestations.Repository, Workflow: g.Attestations.Workflow}
		if _, err := r.attest.Verify(bundle, pin.SHA256, *locator); err != nil {
			lastErr = err
			continue
		}
		return true, locator, nil
	}
	return true, nil, fmt.Errorf("no published attestation verifies for %s %s: %w", g.Attestations.Repository, g.Attestations.Workflow, lastErr)
}
