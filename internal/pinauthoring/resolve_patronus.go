package pinauthoring

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/darkquasar/patronus/internal/manifest"
	"github.com/darkquasar/patronus/internal/pins"
)

// The patronus origin needs no upstream resolver (IM-16): its pin is the
// published tarball digest the existing build produced. The resolver reads
// the kit descriptor for the version, then the build output's tarball and its
// .sha256 sidecar, checks they agree, and forms the published location.

type kitDescriptor struct {
	SchemaVersion int    `yaml:"schemaVersion"`
	Name          string `yaml:"name"`
	Version       string `yaml:"version"`
	Platforms     []struct {
		OS   string `yaml:"os"`
		Arch string `yaml:"arch"`
	} `yaml:"platforms"`
}

func (r *resolver) resolvePatronus(pkg *manifest.Package) (pins.PinSet, error) {
	ref := pkg.From.Patronus.Reference
	fail := func(reason string, err error) (pins.PinSet, error) {
		return pins.PinSet{}, &ResolutionError{Package: pkg.Name, Origin: manifest.OriginPatronus, Pin: ref, Reason: reason, Err: err}
	}
	if !manifest.ValidCatalogName(ref) {
		return fail("reference", fmt.Errorf("%q is not a valid catalogue name", ref))
	}
	platforms, err := manifest.ExpandPlatforms(pkg.Platforms)
	if err != nil {
		return fail("platforms", err)
	}
	if len(platforms) != 1 {
		return fail("platforms", fmt.Errorf("the patronus origin takes exactly one platform-independent pin, but the declaration expands to %d platforms (%s); one tarball is pinned per package", len(platforms), strings.Join(platforms, ", ")))
	}
	goos, goarch, _ := manifest.ParsePlatform(platforms[0])
	descriptorPath := filepath.Join(r.opts.CatalogRoot, packagesDir, ref, "package.yaml")
	raw, err := os.ReadFile(descriptorPath)
	if err != nil {
		return fail("kit descriptor", err)
	}
	var d kitDescriptor
	if err := yaml.Unmarshal(raw, &d); err != nil {
		return fail("kit descriptor", err)
	}
	if d.SchemaVersion != 1 || d.Name != ref || !manifest.ValidPackageVersion(d.Version) {
		return fail("kit descriptor", fmt.Errorf("%s does not describe %s with a valid version (schema %d, name %q, version %q)", descriptorPath, ref, d.SchemaVersion, d.Name, d.Version))
	}
	listed := false
	for _, p := range d.Platforms {
		if p.OS == goos && p.Arch == goarch {
			listed = true
		}
	}
	if !listed {
		return fail("platforms", fmt.Errorf("kit descriptor %s does not build %s", descriptorPath, platforms[0]))
	}
	key := fmt.Sprintf("packages/%s/%s/%s-%s-%s-%s.tar.gz", ref, d.Version, ref, d.Version, goos, goarch)
	tarball := filepath.Join(r.opts.BuildOut, filepath.FromSlash(key))
	data, err := os.ReadFile(tarball)
	if err != nil {
		return fail("build output", fmt.Errorf("%w; run `patronus build --package %s --out %s` first", err, ref, r.opts.BuildOut))
	}
	sidecar, err := os.ReadFile(tarball + ".sha256")
	if err != nil {
		return fail("build output", fmt.Errorf("%w; run `patronus build --package %s --out %s` first", err, ref, r.opts.BuildOut))
	}
	digest := pins.Sum(data)
	recorded := strings.TrimSpace(string(sidecar))
	if !strings.HasPrefix(recorded, "sha256:") {
		recorded = "sha256:" + recorded
	}
	if strings.ToLower(recorded) != digest {
		return fail("build output", errors.New("the .sha256 sidecar disagrees with the tarball bytes; rebuild the package"))
	}
	return pins.PinSet{
		Encoding: pins.EncodingVersion, Origin: manifest.OriginPatronus, Identity: ref, Platforms: platforms,
		Pins: []pins.Pin{{URL: r.opts.BaseURL + "/" + key, SHA256: digest, Provenance: pins.Provenance{Method: pins.MethodCatalog, Retrieved: r.retrieved()}}},
	}, nil
}
