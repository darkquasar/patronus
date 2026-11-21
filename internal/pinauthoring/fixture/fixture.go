// Package fixture serves an invented GitHub (releases, downloads, raw files,
// attestations) over TLS for pin-authoring tests, plus helpers that copy the
// fixture catalogue to a scratch directory and build a first-party kit output.
// Every byte is invented in the test (ADR-0002); nothing reaches the network.
package fixture

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/darkquasar/patronus/internal/packagebundle"
)

// GitHub is the fake upstream. Assets, Checksums, Metadata and Attestations
// are keyed by repository and release tag; Raw by repository, commit and path.
type GitHub struct {
	Server    *httptest.Server
	Transport *http.Transport

	mu       sync.Mutex
	requests []string

	// per release: asset name -> bytes
	assets map[string]map[string][]byte
	// per release: digest asset names listed with release metadata "digest"
	metadata map[string]map[string]string
	// per release: checksum file name -> content
	checksums map[string]map[string][]byte
	// per repository and commit: path -> bytes
	raw map[string][]byte
	// attestations: "repo|sha256:hex" -> API response
	attestations map[string][]byte
	// bundles by path
	bundles map[string][]byte
	// statuses forces an HTTP status for a path
	statuses map[string]int
}

// New starts the fake GitHub.
func New(t *testing.T) *GitHub {
	t.Helper()
	g := &GitHub{
		assets: map[string]map[string][]byte{}, metadata: map[string]map[string]string{}, checksums: map[string]map[string][]byte{},
		raw: map[string][]byte{}, attestations: map[string][]byte{}, bundles: map[string][]byte{}, statuses: map[string]int{},
	}
	g.Server = httptest.NewTLSServer(http.HandlerFunc(g.serve))
	t.Cleanup(g.Server.Close)
	pool := x509.NewCertPool()
	pool.AddCert(g.Server.Certificate())
	g.Transport = &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}
	return g
}

// URL is the base every endpoint (API, web downloads, raw files) is served at.
func (g *GitHub) URL() string { return g.Server.URL }

// Requests returns the paths requested so far.
func (g *GitHub) Requests() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.requests...)
}

func releaseKey(repo, tag string) string { return repo + "@" + tag }

// Asset publishes release asset bytes; withMetadataDigest also lists its
// sha256 digest in the release metadata.
func (g *GitHub) Asset(repo, tag, name string, data []byte, withMetadataDigest bool) {
	if g.assets[releaseKey(repo, tag)] == nil {
		g.assets[releaseKey(repo, tag)] = map[string][]byte{}
		g.metadata[releaseKey(repo, tag)] = map[string]string{}
	}
	g.assets[releaseKey(repo, tag)][name] = data
	if withMetadataDigest {
		g.metadata[releaseKey(repo, tag)][name] = Digest(data)
	}
}

// Checksums publishes a checksum file as a release asset with the given
// name and content (lines of "<hex>  <asset>").
func (g *GitHub) Checksums(repo, tag, name string, content []byte) {
	g.Asset(repo, tag, name, content, false)
}

// Raw publishes a file in the repository tree at a commit.
func (g *GitHub) Raw(repo, commit, path string, data []byte) {
	g.raw[repo+"/"+commit+"/"+path] = data
}

// Attestation publishes an attestations API answer for an artifact digest:
// bundle_url points at bundlePath served with bundle bytes.
func (g *GitHub) Attestation(t *testing.T, repo, digest, bundlePath string, bundle []byte) {
	t.Helper()
	resp, err := json.Marshal(map[string]any{"attestations": []map[string]any{{
		"repository_id": 42,
		"bundle_url":    g.URL() + bundlePath,
		"bundle":        json.RawMessage(bundle),
	}}})
	if err != nil {
		t.Fatal(err)
	}
	g.attestations[repo+"|"+digest] = resp
	g.bundles[bundlePath] = bundle
}

// Status forces a status for a path (e.g. 500 on the attestations endpoint).
func (g *GitHub) Status(path string, status int) { g.statuses[path] = status }

func (g *GitHub) serve(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	g.requests = append(g.requests, r.URL.Path)
	g.mu.Unlock()
	if s, ok := g.statuses[r.URL.Path]; ok {
		http.Error(w, http.StatusText(s), s)
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/")
	switch {
	case strings.HasPrefix(path, "repos/"):
		g.serveAPI(w, r, strings.TrimPrefix(path, "repos/"))
	case strings.Contains(path, "/releases/download/"):
		i := strings.Index(path, "/releases/download/")
		repo := path[:i]
		rest := strings.SplitN(path[i+len("/releases/download/"):], "/", 2)
		if len(rest) != 2 {
			http.NotFound(w, r)
			return
		}
		data, ok := g.assets[releaseKey(repo, rest[0])][rest[1]]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Write(data)
	case strings.HasPrefix(path, "bundles/"):
		data, ok := g.bundles["/"+path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Write(data)
	default:
		if data, ok := g.raw[path]; ok {
			w.Write(data)
			return
		}
		http.NotFound(w, r)
	}
}

func (g *GitHub) serveAPI(w http.ResponseWriter, r *http.Request, path string) {
	if r.Header.Get("Accept") != "application/vnd.github+json" {
		http.Error(w, "missing GitHub API accept header", http.StatusNotAcceptable)
		return
	}
	switch {
	case strings.Contains(path, "/releases/tags/"):
		i := strings.Index(path, "/releases/tags/")
		repo, tag := path[:i], path[i+len("/releases/tags/"):]
		assets, ok := g.assets[releaseKey(repo, tag)]
		if !ok {
			http.NotFound(w, r)
			return
		}
		var list []map[string]any
		for name, data := range assets {
			entry := map[string]any{"name": name, "browser_download_url": g.URL() + "/" + repo + "/releases/download/" + tag + "/" + name, "size": len(data)}
			if d, ok := g.metadata[releaseKey(repo, tag)][name]; ok {
				entry["digest"] = d
			}
			list = append(list, entry)
		}
		json.NewEncoder(w).Encode(map[string]any{"tag_name": tag, "assets": list})
	case strings.Contains(path, "/attestations/"):
		i := strings.Index(path, "/attestations/")
		repo, digest := path[:i], path[i+len("/attestations/"):]
		resp, ok := g.attestations[repo+"|"+digest]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Write(resp)
	default:
		http.NotFound(w, r)
	}
}

// Digest returns "sha256:" + hex over data.
func Digest(data []byte) string {
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// Hex returns the bare hex digest over data.
func Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// TarGz builds an invented tar.gz with one executable member.
func TarGz(t *testing.T, member string, body []byte) []byte {
	t.Helper()
	var out bytes.Buffer
	gz := gzip.NewWriter(&out)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: member, Mode: 0755, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// Zip builds an invented zip with one member.
func Zip(t *testing.T, member string, body []byte) []byte {
	t.Helper()
	var out bytes.Buffer
	zw := zip.NewWriter(&out)
	w, err := zw.Create(member)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// CatalogDir returns the static fixture catalogue inside the pinauthoring
// package's testdata.
func CatalogDir(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("caller unavailable")
	}
	return filepath.Join(filepath.Dir(file), "..", "testdata", "catalog")
}

// CatalogCopy copies the fixture catalogue into a scratch directory so a
// deploy can write to it, and returns the copy's root.
func CatalogCopy(t *testing.T) string {
	t.Helper()
	src := CatalogDir(t)
	dst := t.TempDir()
	err := filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	return dst
}

// Manifest reads packages/<name>/patronus.yaml under root.
func Manifest(t *testing.T, root, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, "packages", name, "patronus.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// KitBuild writes a first-party kit build output (tarball plus .sha256
// sidecar) for fixture-kit 2.3.0 darwin/arm64 under out, the layout
// `patronus build --package` produces, and returns the tarball digest.
func KitBuild(t *testing.T, out string) string {
	t.Helper()
	id := packagebundle.Identity{Name: "fixture-kit", Version: "2.3.0", OS: "darwin", Arch: "arm64"}
	data, err := packagebundle.Build(id, Digest([]byte("fixture source")), []packagebundle.File{
		{Path: "bin/fixture-kit", Mode: 0755, Data: []byte("#!/bin/sh\necho fixture kit\n")},
		{Path: "README.md", Mode: 0644, Data: []byte("invented kit\n")},
	})
	if err != nil {
		t.Fatal(err)
	}
	key := fmt.Sprintf("packages/%s/%s/%s-%s-%s-%s.tar.gz", id.Name, id.Version, id.Name, id.Version, id.OS, id.Arch)
	path := filepath.Join(out, filepath.FromSlash(key))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	sum := Digest(data)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".sha256", []byte(sum+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return sum
}

// Standard populates the fake GitHub with the invented releases the fixture
// catalogue refers to and returns the asset bytes by platform for assertions:
// linux/amd64 has a checksums file and a metadata digest that agree,
// darwin/arm64 has a metadata digest only, windows/amd64 has neither. The
// linux asset also has an undeclared publisher attestation (discovery warning).
func Standard(t *testing.T, g *GitHub) map[string][]byte {
	t.Helper()
	const repo, tag = "fixture-org/fixture-cli", "v1.0.0"
	linux := TarGz(t, "fixture-cli", []byte("#!/bin/sh\necho fixture-cli linux\n"))
	darwin := TarGz(t, "fixture-cli", []byte("#!/bin/sh\necho fixture-cli darwin\n"))
	windows := Zip(t, "fixture-cli.exe", []byte("MZ invented windows"))
	g.Asset(repo, tag, "fixture-cli-linux-amd64.tar.gz", linux, true)
	g.Asset(repo, tag, "fixture-cli-darwin-arm64.tar.gz", darwin, true)
	g.Asset(repo, tag, "fixture-cli-windows-amd64.zip", windows, false)
	g.Checksums(repo, tag, "fixture-cli_1.0.0_checksums.txt", []byte(Hex(linux)+"  fixture-cli-linux-amd64.tar.gz\n"))
	g.Attestation(t, repo, Digest(linux), "/bundles/fixture-cli-linux.sigstore.json", []byte(`{"mediaType":"application/vnd.dev.sigstore.bundle.v0.3+json","invented":true}`))
	g.Raw("fixture-org/fixture-tk", "0123456789abcdef0123456789abcdef01234567", "bin/tk", []byte("#!/bin/sh\necho fixture tk\n"))
	return map[string][]byte{"linux/amd64": linux, "darwin/arm64": darwin, "windows/amd64": windows, "tk": []byte("#!/bin/sh\necho fixture tk\n")}
}
