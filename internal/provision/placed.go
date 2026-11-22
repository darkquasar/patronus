package provision

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/darkquasar/patronus/internal/archive"
	"github.com/darkquasar/patronus/internal/diff"
	"github.com/darkquasar/patronus/internal/manifest"
	"github.com/darkquasar/patronus/internal/packagebundle"
	"github.com/darkquasar/patronus/internal/pins"
)

// Placed is the Obtainer for the github and patronus origins (IM-11, IM-15,
// IM-17, IM-18): select the pin for the host platform, fetch over hardened
// HTTPS, verify the digest, have gh verify the declared attestation, then
// decode within bounds. Any failure before decode yields zero files and a
// typed error naming the pin. It ignores ManagerConsent and writes no
// destination; attestation inputs are staged in a temporary directory that
// is removed after the run.
type Placed struct {
	Fetch  Fetcher            // nil: DefaultPlacedFetcher()
	Attest AttestationChecker // nil: GhAttestationChecker resolving gh on PATH
	Limits archive.Limits     // zero: PlacedLimits
}

var _ Obtainer = (*Placed)(nil)

// PlacedLimits are the acquisition and decode ceilings for placed payloads:
// the directory-package ceilings with the 32 MiB executable member allowance
// the FETCH path already grants.
var PlacedLimits = archive.Limits{
	CompressedBytes: packagebundle.DefaultLimits.CompressedBytes,
	DecodedBytes:    packagebundle.DefaultLimits.DecodedBytes,
	ExpandedBytes:   packagebundle.DefaultLimits.ExpandedBytes,
	FileBytes:       32 << 20,
	Entries:         packagebundle.DefaultLimits.Entries,
	PathBytes:       packagebundle.DefaultLimits.PathBytes,
	Components:      packagebundle.DefaultLimits.Components,
}

// PlacedBundleLimit bounds an attestation bundle download.
const PlacedBundleLimit int64 = 8 << 20

// Placed failure stages, in order of occurrence. Every stage before
// StageDecode fails before any payload decode; StageDecode fails before any
// file is returned.
const (
	StageOrigin      = "origin"      // the selection is not a declared placed origin
	StagePlatform    = "platform"    // host outside the declared platforms: a blocked intent
	StagePins        = "pins"        // no generated pins, or none for the host platform
	StageIntegrity   = "integrity"   // the pin set's integrity mark is missing or does not match
	StageFetch       = "fetch"       // the hardened download failed (scheme, redirect, status, bound, cancellation)
	StageDigest      = "digest"      // the bytes are not the pinned bytes
	StageAttestation = "attestation" // gh absent for a required attestation, the bundle missing or altered, or gh did not establish verification
	StageDecode      = "decode"      // bounded decode or inventory rules rejected the payload
)

// PlacedError is a placed acquisition failure. Pin names the pin involved
// (platform, or locator for a single pin) once one is selected; Block carries
// the plan block for a platform failure so the planner shows it instead of
// fetching. It unwraps the underlying error (IntegrityError,
// DigestMismatchError, AttestationError, context errors).
type PlacedError struct {
	Package string
	Origin  string
	Pin     string
	Stage   string
	Block   *diff.Block
	Err     error
}

func (e *PlacedError) Error() string {
	where := fmt.Sprintf("package %s (%s)", e.Package, e.Origin)
	if e.Pin != "" {
		where += " pin " + e.Pin
	}
	return fmt.Sprintf("%s: %s: %v", where, e.Stage, e.Err)
}

// Unwrap exposes the underlying failure.
func (e *PlacedError) Unwrap() error { return e.Err }

// DigestMismatchError names the expected and observed digests of a pinned
// download (IM-17).
type DigestMismatchError struct {
	Pin      string
	Location string
	Expected string
	Observed string
}

func (e *DigestMismatchError) Error() string {
	return fmt.Sprintf("download %s does not match pin %s: expected %s, observed %s; nothing was decoded or placed", e.Location, e.Pin, e.Expected, e.Observed)
}

// PlatformBlock reports why a host cannot install the package: nil when the
// host os/arch is one Patronus supports and the package declares it, else a
// platform block naming the declared platforms (IM-11). It is pure, so the
// planner can show the block without any acquisition.
func PlatformBlock(pkg *manifest.Package, goos, goarch string) *diff.Block {
	platform := goos + "/" + goarch
	if _, _, err := manifest.ParsePlatform(platform); err != nil || goarch == "" {
		return &diff.Block{Reason: diff.BlockPlatform, Detail: fmt.Sprintf("package %s: host platform %s is not one Patronus supports (%s)", pkg.Name, platform, strings.Join(manifest.PlatformList(), ", ")), Tried: append([]string(nil), pkg.Platforms...)}
	}
	for _, declared := range pkg.Platforms {
		if manifest.PlatformCovers(declared, platform) {
			return nil
		}
	}
	return &diff.Block{Reason: diff.BlockPlatform, Detail: fmt.Sprintf("package %s declares platforms %s; host %s is not among them, so nothing is placed", pkg.Name, strings.Join(pkg.Platforms, ", "), platform), Tried: append([]string(nil), pkg.Platforms...)}
}

// Obtain acquires the verified payload for the selected placed origin.
func (p *Placed) Obtain(ctx context.Context, req ObtainRequest) (Acquired, error) {
	pkg := req.Package
	origin := req.Selection.Origin
	fail := func(pin, stage string, err error) (Acquired, error) {
		return Acquired{}, &PlacedError{Package: pkg.Name, Origin: origin, Pin: pin, Stage: stage, Err: err}
	}
	if !manifest.PlacedOrigin(origin) || !pkg.From.Has(origin) {
		return fail("", StageOrigin, fmt.Errorf("origin %q is not a declared placed origin (declared: %s)", origin, strings.Join(pkg.From.Declared(), ", ")))
	}
	if block := PlatformBlock(&pkg, req.GOOS, req.GOARCH); block != nil {
		return Acquired{}, &PlacedError{Package: pkg.Name, Origin: origin, Stage: StagePlatform, Block: block, Err: errors.New(block.Detail)}
	}
	platform := req.GOOS + "/" + req.GOARCH
	var set *pins.PinSet
	var reference string
	switch origin {
	case manifest.OriginGithub:
		set = pkg.From.Github.Pins
		reference = pkg.From.Github.Repository + "@" + pkg.From.Github.Release
		if pkg.From.Github.Path != "" {
			reference = pkg.From.Github.Repository + "@" + pkg.From.Github.Commit
		}
	case manifest.OriginPatronus:
		set = pkg.From.Patronus.Pins
		reference = pkg.From.Patronus.Reference
	}
	if set == nil {
		return fail("", StagePins, fmt.Errorf("no generated pins for origin %s; run `patronus package pin %s --deploy`", origin, pkg.Name))
	}
	if err := set.Validate(); err != nil {
		return fail("", StagePins, err)
	}
	if err := pins.ValidateIntegrity(*set); err != nil {
		var ie *pins.IntegrityError
		pin := ""
		if errors.As(err, &ie) && len(ie.Pins) == 1 {
			pin = ie.Pins[0]
		}
		return fail(pin, StageIntegrity, err)
	}
	// The selected set must be the one this declaration generated: platforms,
	// members, refs and the attestation policy (IM-18) are checked through the
	// publication validator before any fetch, so a caller cannot pair a
	// digest-only set with a declaration that requires attestations.
	if err := pkg.ValidatePublished(); err != nil {
		return fail("", StagePins, fmt.Errorf("pins do not match the package declaration: %w", err))
	}
	pin, err := pins.ForPlatform(*set, platform)
	if err != nil {
		return fail("", StagePins, err)
	}
	name := pin.Name()
	limits := p.Limits
	if limits == (archive.Limits{}) {
		limits = PlacedLimits
	}
	fetcher := p.Fetch
	if fetcher == nil {
		fetcher = DefaultPlacedFetcher()
	}
	mode := manifest.PlacementBinary
	if pkg.Placement != nil && pkg.Placement.Mode != "" {
		mode = pkg.Placement.Mode
	}
	raw := mode == manifest.PlacementBinary && pin.Member == ""
	limit := limits.CompressedBytes
	if raw {
		limit = limits.FileBytes
	}
	// Attestation preflight (IM-18, IM-22): a required attestation needs gh,
	// and the plan blocks the item before this point when gh is absent; if
	// the obtainer is reached anyway it fails closed here, before any fetch.
	// An optional attestation without gh continues to digest-only placement.
	declared := set.Attestations != nil && set.Attestations.Declared
	checker := p.Attest
	if checker == nil {
		checker = &GhAttestationChecker{}
	}
	ghPresent := declared && checker.Available()
	outcome := AttestationNotDeclared
	if declared && !ghPresent {
		if set.Attestations.EffectiveRequirement() == pins.RequirementRequired {
			return fail(name, StageAttestation, &AttestationError{Stage: StageGhAbsent, Err: errors.New("the attestation is required and gh is absent on this host; nothing is fetched or placed (the plan blocks this item as a missing need)")})
		}
		outcome = AttestationUnverifiedGhAbsent
	}
	data, err := fetcher.Fetch(ctx, pin.URL, limit)
	if err != nil {
		return fail(name, StageFetch, err)
	}
	if observed := pins.Sum(data); observed != pin.SHA256 {
		return fail(name, StageDigest, &DigestMismatchError{Pin: name, Location: pin.URL, Expected: pin.SHA256, Observed: observed})
	}
	var ghRun *GhRun
	if ghPresent {
		// After the digest match and before decode (I-6): fetch the pinned
		// bundle through the same transport, check it against the pin, stage
		// both in a run-scoped temporary directory and let gh verify.
		if pin.Attestation == nil {
			return fail(name, StageAttestation, errors.New("attestations are declared but the pin carries no bundle locator; regenerate the pins"))
		}
		bundleBytes, err := fetcher.Fetch(ctx, pin.Attestation.BundleURL, PlacedBundleLimit)
		if err != nil {
			return fail(name, StageAttestation, fmt.Errorf("declared attestation bundle unavailable: %w", err))
		}
		dir, err := os.MkdirTemp("", "patronus-attestation-")
		if err != nil {
			return fail(name, StageAttestation, err)
		}
		defer os.RemoveAll(dir)
		in, err := PrepareAttestationInput(dir, data, pin.SHA256, bundleBytes, *pin.Attestation)
		if err != nil {
			return fail(name, StageAttestation, err)
		}
		res, err := checker.Verify(ctx, in)
		if err != nil {
			return fail(name, StageAttestation, err)
		}
		outcome, ghRun = AttestationVerifiedByGh, &res.Run
	}
	var files []File
	switch mode {
	case manifest.PlacementBinary:
		files, err = p.decodeBinary(&pkg, pin, data, raw, req.GOOS, limits)
	case manifest.PlacementTree:
		files, err = p.decodeTree(&pkg, origin, pin, data, req.GOOS, req.GOARCH, limits)
	default:
		err = fmt.Errorf("unknown placement mode %q", mode)
	}
	if err != nil {
		return fail(name, StageDecode, err)
	}
	acq := Acquired{Files: files, Observation: Observation{Origin: origin, Reference: reference, Attestation: outcome, GhRun: ghRun}}
	if err := acq.Validate(); err != nil {
		return fail(name, StageDecode, err)
	}
	return acq, nil
}

// decodeBinary yields the one executable under the declared export name, with
// the Windows suffix where the host needs it.
func (p *Placed) decodeBinary(pkg *manifest.Package, pin pins.Pin, data []byte, raw bool, goos string, limits archive.Limits) ([]File, error) {
	if len(pkg.Commands) != 1 {
		return nil, fmt.Errorf("binary placement exports exactly one command, got %d", len(pkg.Commands))
	}
	var content []byte
	executable := true // a raw repository file carries no mode; the command declaration is its intent
	if raw {
		if int64(len(data)) > limits.FileBytes {
			return nil, fmt.Errorf("file exceeds the %d byte ceiling", limits.FileBytes)
		}
		content = data
	} else {
		format := archive.DetectFormat(pin.URL)
		if format == "" {
			return nil, fmt.Errorf("pin %s names member %q but %s is not a tar.gz, tgz or zip archive", pin.Name(), pin.Member, pin.URL)
		}
		m, err := archive.ExtractMemberBounded(bytes.NewReader(data), format, pin.Member, limits)
		if err != nil {
			return nil, err
		}
		content, executable = m.Data, m.Executable
	}
	name := pkg.Commands[0].Name
	if err := checkExecutableFormat(name, content, executable, goos); err != nil {
		return nil, err
	}
	if goos == "windows" && !strings.HasSuffix(strings.ToLower(name), ".exe") {
		name += ".exe"
	}
	return []File{{Path: name, SHA256: pins.Sum(content), Executable: true, Data: content}}, nil
}

// isPEImage reports the Windows executable (MZ) header.
func isPEImage(content []byte) bool {
	return len(content) >= 2 && content[0] == 'M' && content[1] == 'Z'
}

// checkExecutableFormat refuses to advertise bytes as a command the host
// cannot run (IM-11): Windows needs a PE image (only then is .exe appended);
// a POSIX host refuses a PE image and an archive member that carries no
// executable intent.
func checkExecutableFormat(name string, content []byte, executable bool, goos string) error {
	switch {
	case goos == "windows" && !isPEImage(content):
		return fmt.Errorf("command %s: the pinned bytes are not a Windows executable (no PE header), so nothing is advertised as %s.exe; the declaration covers windows with an incompatible asset", name, name)
	case goos != "windows" && isPEImage(content):
		return fmt.Errorf("command %s: the pinned bytes are a Windows executable (PE image), which cannot run on %s", name, goos)
	case goos != "windows" && !executable:
		return fmt.Errorf("command %s: the archive member carries no executable intent (no execute bit), so it is not advertised as a command", name)
	}
	return nil
}

// decodeTree yields the complete inventory with executable intent: the
// first-party kit format for the patronus origin, an ordinary tar.gz or zip
// tree for github, both under the shared portable path rules.
func (p *Placed) decodeTree(pkg *manifest.Package, origin string, pin pins.Pin, data []byte, goos, goarch string, limits archive.Limits) ([]File, error) {
	if pin.Member != "" {
		return nil, fmt.Errorf("tree placement takes the whole archive; pin %s names member %q", pin.Name(), pin.Member)
	}
	var files []File
	var dirs []string // explicit directory entries of an ordinary tree, validated with the files
	switch origin {
	case manifest.OriginPatronus:
		b, err := packagebundle.DecodeVerified(bytes.NewReader(data), kitLimitsFrom(limits))
		if err != nil {
			return nil, fmt.Errorf("first-party package: %w", err)
		}
		id := b.Metadata.Identity
		if id.Name != pkg.From.Patronus.Reference || id.OS != goos || id.Arch != goarch {
			return nil, fmt.Errorf("first-party package identity %s %s/%s is not reference %s on %s/%s", id.Name, id.OS, id.Arch, pkg.From.Patronus.Reference, goos, goarch)
		}
		for _, f := range b.Files {
			if f.Path == "package.json" {
				continue // the kit's own inventory; recorded state carries the inventory now
			}
			files = append(files, File{Path: f.Path, SHA256: pins.Sum(f.Data), Executable: f.Mode&0o111 != 0, Data: f.Data})
		}
	default:
		format := archive.DetectFormat(pin.URL)
		if format == "" {
			return nil, fmt.Errorf("tree payload %s is not a tar.gz, tgz or zip archive", pin.URL)
		}
		members, archiveDirs, err := archive.ExtractTreeBounded(bytes.NewReader(data), format, treeLimitsFrom(limits))
		if err != nil {
			return nil, err
		}
		dirs = archiveDirs
		for _, m := range members {
			files = append(files, File{Path: m.Path, SHA256: pins.Sum(m.Data), Executable: m.Executable, Data: m.Data})
		}
	}
	if len(files) == 0 {
		return nil, errors.New("tree payload carries no regular files")
	}
	paths := make([]string, 0, len(files))
	present := make(map[string]bool, len(files))
	for _, f := range files {
		paths = append(paths, f.Path)
		present[f.Path] = true
	}
	if err := manifest.ValidateInventory(paths, dirs); err != nil {
		return nil, fmt.Errorf("tree inventory: %w", err)
	}
	executable := make(map[string]bool, len(files))
	for _, f := range files {
		executable[f.Path] = f.Executable
	}
	for _, c := range pkg.Commands {
		if !present[c.Path] {
			return nil, fmt.Errorf("tree payload lacks the export %q at %q", c.Name, c.Path)
		}
		if goos != "windows" && !executable[c.Path] {
			return nil, fmt.Errorf("tree export %q at %q carries no executable intent (no execute bit), so it is not advertised as a command", c.Name, c.Path)
		}
	}
	return files, nil
}

// kitLimitsFrom maps the caller's archive ceilings onto the first-party kit
// decoder: every bound is the tighter of the caller's and the kit format's.
func kitLimitsFrom(l archive.Limits) packagebundle.Limits {
	d := packagebundle.DefaultLimits
	out := packagebundle.Limits{
		CompressedBytes: min(l.CompressedBytes, d.CompressedBytes),
		ExpandedBytes:   min(l.ExpandedBytes, d.ExpandedBytes),
		FileBytes:       min(l.FileBytes, d.FileBytes),
		DecodedBytes:    min(l.DecodedBytes, d.DecodedBytes),
		Entries:         min(l.Entries, d.Entries),
		Components:      d.Components,
		PathBytes:       d.PathBytes,
	}
	if l.Components > 0 {
		out.Components = min(l.Components, d.Components)
	}
	if l.PathBytes > 0 {
		out.PathBytes = min(l.PathBytes, d.PathBytes)
	}
	return out
}

// treeLimitsFrom bounds an ordinary tree by the caller's ceilings with the
// member allowance capped at the directory-package file ceiling: the 32 MiB
// executable allowance belongs to binary placement only.
func treeLimitsFrom(l archive.Limits) archive.Limits {
	l.FileBytes = min(l.FileBytes, packagebundle.DefaultLimits.FileBytes)
	return l
}
