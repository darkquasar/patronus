package provision

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/x509"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/darkquasar/patronus/internal/manifest"
	"github.com/darkquasar/patronus/internal/pins"
)

func placedFixturePool(t *testing.T, srv *httptest.Server) *x509.CertPool {
	t.Helper()
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	return pool
}

// placedFixtureFetcher is the transport double: it serves invented bytes by
// exact location, records every call and honours cancellation. Any location
// it does not know answers 404, which is how a missing bundle looks.
type placedFixtureFetcher struct {
	bodies map[string][]byte
	calls  []string
}

func (f *placedFixtureFetcher) Fetch(ctx context.Context, location string, limit int64) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("fetch %s: %w", location, err)
	}
	f.calls = append(f.calls, location)
	if err := pins.ValidLocation(location); err != nil {
		return nil, fmt.Errorf("fetch: %w", err)
	}
	body, ok := f.bodies[location]
	if !ok {
		return nil, fmt.Errorf("fetch %s: status 404 Not Found", location)
	}
	if int64(len(body)) > limit {
		return nil, fmt.Errorf("fetch %s: byte limit %d exceeded", location, limit)
	}
	return body, nil
}

// tar member kinds for fixtures.
const (
	placedFixtureDir     = tar.TypeDir
	placedFixtureSymlink = tar.TypeSymlink
	placedFixtureLink    = tar.TypeLink
)

type placedFixtureMember struct {
	name string
	mode int64
	kind byte
	body string
}

// placedFixtureTarGz builds an invented tar.gz tree.
func placedFixtureTarGz(t *testing.T, members []placedFixtureMember) []byte {
	t.Helper()
	var out bytes.Buffer
	gz := gzip.NewWriter(&out)
	tw := tar.NewWriter(gz)
	for _, m := range members {
		h := &tar.Header{Name: m.name, Mode: m.mode, Typeflag: m.kind, Size: int64(len(m.body))}
		if m.kind == 0 {
			h.Typeflag = tar.TypeReg
		}
		if m.kind == tar.TypeSymlink || m.kind == tar.TypeLink {
			h.Linkname = "target"
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(m.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// placedFixtureZip builds an invented zip with one regular member.
func placedFixtureZip(t *testing.T, name, body string) []byte {
	t.Helper()
	var out bytes.Buffer
	zw := zip.NewWriter(&out)
	w, err := zw.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte(body)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

const placedFixtureRetrieved = "2026-11-21"

// placedFixtureBinaryYAML declares an invented two-platform release binary.
const placedFixtureBinaryYAML = `apiVersion: patronus/v4
family: package
role: tool
name: fixture-cli
version: 1.0.0
description: invented binary package
from:
  github:
    repository: fixture-org/fixture-cli
    release: v1.0.0
    assets:
      linux/amd64: fixture-cli-linux-amd64.tar.gz
      windows/amd64: fixture-cli-windows-amd64.zip
    member: fixture-cli
    members:
      windows/amd64: fixture-cli.exe
platforms: [linux/amd64, windows/amd64]
commands:
  - name: fixture-cli
`

// placedFixtureScriptYAML declares an invented repository file (raw script).
const placedFixtureScriptYAML = `apiVersion: patronus/v4
family: package
role: tool
name: fixture-tk
version: 1.0.0
description: invented raw script package
from:
  github:
    repository: fixture-org/fixture-tk
    path: tk
    commit: 0123456789abcdef0123456789abcdef01234567
platforms: [linux, darwin, windows]
commands:
  - name: tk
`

// placedFixtureTreeYAML declares an invented GitHub tree package.
const placedFixtureTreeYAML = `apiVersion: patronus/v4
family: package
role: tool
name: fixture-tree
version: 1.0.0
description: invented github tree package
from:
  github:
    repository: fixture-org/fixture-tree
    release: v1.0.0
    asset: fixture-tree.tar.gz
platforms: [linux/amd64]
placement:
  mode: tree
  destination: ~/.patronus/trees/fixture-tree
commands:
  - name: fixture-tree
    path: bin/fixture-tree
`

// placedFixtureKitYAML declares an invented first-party kit (patronus origin).
const placedFixtureKitYAML = `apiVersion: patronus/v4
family: package
role: sandbox
name: fixture-kit
version: 1.0.0
description: invented tree package
from:
  patronus:
    reference: fixture-kit
platforms: [darwin/arm64]
placement:
  mode: tree
  destination: ~/.patronus/kits/fixture-kit
commands:
  - name: fixture-kit
    path: bin/fixture-kit
`

// placedFixturePackage decodes a package through the T1 codec, attaches the
// marked pin set to its placed origin and checks the result as a published
// manifest, so every fixture is one the catalogue would accept.
func placedFixturePackage(t *testing.T, yaml string, set pins.PinSet) manifest.Package {
	t.Helper()
	pkg, err := manifest.DecodePackage([]byte(yaml))
	if err != nil {
		t.Fatalf("fixture package: %v", err)
	}
	marked, err := pins.Mark(set)
	if err != nil {
		t.Fatal(err)
	}
	switch set.Origin {
	case manifest.OriginGithub:
		pkg.From.Github.Pins = &marked
	case manifest.OriginPatronus:
		pkg.From.Patronus.Pins = &marked
	}
	if err := pkg.ValidatePublished(); err != nil {
		t.Fatalf("fixture package with pins: %v", err)
	}
	return *pkg
}

func placedFixtureAssetURL(repo, tag, asset string) string {
	return "https://github.com/" + repo + "/releases/download/" + tag + "/" + asset
}

// placedFixtureBinaryPins pins the two-platform release binary over the given
// archive bytes.
func placedFixtureBinaryPins(linuxTarGz, windowsZip []byte) pins.PinSet {
	return pins.PinSet{
		Encoding: pins.EncodingVersion, Origin: "github", Identity: "fixture-org/fixture-cli",
		Platforms: []string{"linux/amd64", "windows/amd64"},
		Pins: []pins.Pin{
			{Platform: "linux/amd64", URL: placedFixtureAssetURL("fixture-org/fixture-cli", "v1.0.0", "fixture-cli-linux-amd64.tar.gz"), Member: "fixture-cli", SHA256: pins.Sum(linuxTarGz), Provenance: pins.Provenance{Method: pins.MethodChecksums, Ref: "v1.0.0", Retrieved: placedFixtureRetrieved}},
			{Platform: "windows/amd64", URL: placedFixtureAssetURL("fixture-org/fixture-cli", "v1.0.0", "fixture-cli-windows-amd64.zip"), Member: "fixture-cli.exe", SHA256: pins.Sum(windowsZip), Provenance: pins.Provenance{Method: pins.MethodChecksums, Ref: "v1.0.0", Retrieved: placedFixtureRetrieved}},
		},
	}
}

func placedFixtureRequest(pkg manifest.Package, origin, goos, goarch string) ObtainRequest {
	return ObtainRequest{Package: pkg, Selection: Selection{Origin: origin}, GOOS: goos, GOARCH: goarch, ManagerConsent: false}
}

// placedFixtureError asserts a typed PlacedError at the stage, naming the pin
// when one is given, and that nothing was acquired.
func placedFixtureError(t *testing.T, acq Acquired, err error, stage, pin string) *PlacedError {
	t.Helper()
	if err == nil {
		t.Fatalf("obtain succeeded with %d files", len(acq.Files))
	}
	if len(acq.Files) != 0 {
		t.Fatalf("failure returned %d files", len(acq.Files))
	}
	pe, ok := asPlacedError(err)
	if !ok {
		t.Fatalf("error %T %v is not a PlacedError", err, err)
	}
	if pe.Stage != stage {
		t.Fatalf("stage = %s (%v), want %s", pe.Stage, err, stage)
	}
	if pin != "" && (pe.Pin != pin || !strings.Contains(err.Error(), pin)) {
		t.Fatalf("error %v does not name pin %q (got %q)", err, pin, pe.Pin)
	}
	return pe
}
