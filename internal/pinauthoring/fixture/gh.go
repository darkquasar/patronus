package fixture

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The GitHub CLI double (plan T2b): tests never invoke the real gh. A test
// puts an executable named gh first on PATH that re-executes its own test
// binary; TestMain hands control to GhDoubleMain, which records the exact
// argv it was called with, hashes the files it was pointed at, prints the
// configured output and exits with the configured status. Everything is
// configured through the environment the test sets, so the production
// adapter's PATH lookup and process spawn are exercised unchanged.

// Environment the double reads. The test sets them with t.Setenv; the adapter
// passes its environment through, so they reach the re-executed binary.
const (
	ghDoubleEnv           = "PATRONUS_FIXTURE_GH"
	ghDoubleTranscriptEnv = "PATRONUS_FIXTURE_GH_TRANSCRIPT"
	ghDoubleExitEnv       = "PATRONUS_FIXTURE_GH_EXIT"
	ghDoubleStdoutEnv     = "PATRONUS_FIXTURE_GH_STDOUT"
	ghDoubleStdoutRepeat  = "PATRONUS_FIXTURE_GH_STDOUT_REPEAT"
	ghDoubleStderrEnv     = "PATRONUS_FIXTURE_GH_STDERR"
	ghDoubleSleepEnv      = "PATRONUS_FIXTURE_GH_SLEEP_MS"
)

// GhInvocation is one recorded call of the double: the argument list after
// the program name, exactly as the operating system delivered it, and the
// SHA-256 of the file-path positional and of the --bundle file when readable.
type GhInvocation struct {
	Args          []string `json:"args"`
	PayloadSHA256 string   `json:"payloadSha256,omitempty"`
	BundleSHA256  string   `json:"bundleSha256,omitempty"`
}

// GhDoubleMain runs the double and exits when this process was re-executed
// as gh; it returns at once otherwise. Call it first in TestMain.
func GhDoubleMain() {
	if os.Getenv(ghDoubleEnv) == "" {
		return
	}
	os.Exit(ghDoubleRun(os.Args[1:], os.Stdout, os.Stderr))
}

func ghDoubleRun(args []string, stdout, stderr io.Writer) int {
	inv := GhInvocation{Args: args}
	for i, a := range args {
		switch {
		case i == 2 && len(args) > 2 && args[0] == "attestation" && args[1] == "verify":
			inv.PayloadSHA256 = fileDigest(a)
		case a == "--bundle" && i+1 < len(args):
			inv.BundleSHA256 = fileDigest(args[i+1])
		}
	}
	if path := os.Getenv(ghDoubleTranscriptEnv); path != "" {
		line, _ := json.Marshal(inv)
		f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			fmt.Fprintf(stderr, "gh double: transcript: %v\n", err)
			return 97
		}
		f.Write(append(line, '\n'))
		f.Close()
	}
	if ms, _ := strconv.Atoi(os.Getenv(ghDoubleSleepEnv)); ms > 0 {
		time.Sleep(time.Duration(ms) * time.Millisecond)
	}
	repeat, _ := strconv.Atoi(os.Getenv(ghDoubleStdoutRepeat))
	if repeat < 1 {
		repeat = 1
	}
	out := os.Getenv(ghDoubleStdoutEnv)
	for i := 0; i < repeat; i++ {
		io.WriteString(stdout, out)
	}
	io.WriteString(stderr, os.Getenv(ghDoubleStderrEnv))
	code, _ := strconv.Atoi(os.Getenv(ghDoubleExitEnv))
	return code
}

func fileDigest(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// GhDouble is the double installed on PATH for one test.
type GhDouble struct {
	transcript string
}

// InstallGhDouble puts a gh first on PATH that re-executes the test binary
// as the double, configured to print stdout and stderr and exit with code.
// The caller's test package must call GhDoubleMain from TestMain.
func InstallGhDouble(t *testing.T, code int, stdout, stderr string) *GhDouble {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	name := "gh"
	if runtime.GOOS == "windows" {
		name = "gh.exe"
	}
	link := filepath.Join(dir, name)
	if err := os.Symlink(exe, link); err != nil {
		data, readErr := os.ReadFile(exe)
		if readErr != nil {
			t.Fatalf("gh double: %v; %v", err, readErr)
		}
		if err := os.WriteFile(link, data, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	transcript := filepath.Join(t.TempDir(), "gh-transcript.jsonl")
	t.Setenv(ghDoubleEnv, "1")
	t.Setenv(ghDoubleTranscriptEnv, transcript)
	t.Setenv(ghDoubleExitEnv, strconv.Itoa(code))
	t.Setenv(ghDoubleStdoutEnv, stdout)
	t.Setenv(ghDoubleStdoutRepeat, "")
	t.Setenv(ghDoubleStderrEnv, stderr)
	t.Setenv(ghDoubleSleepEnv, "")
	return &GhDouble{transcript: transcript}
}

// RepeatStdout makes the double print its stdout n times (large-output
// bounds).
func (d *GhDouble) RepeatStdout(t *testing.T, n int) {
	t.Helper()
	t.Setenv(ghDoubleStdoutRepeat, strconv.Itoa(n))
}

// Sleep makes the double sleep before answering (timeout bounds).
func (d *GhDouble) Sleep(t *testing.T, dur time.Duration) {
	t.Helper()
	t.Setenv(ghDoubleSleepEnv, strconv.FormatInt(dur.Milliseconds(), 10))
}

// Invocations reads every recorded call, in order. None recorded is nil.
func (d *GhDouble) Invocations(t *testing.T) []GhInvocation {
	t.Helper()
	data, err := os.ReadFile(d.transcript)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var out []GhInvocation
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line == "" {
			continue
		}
		var inv GhInvocation
		if err := json.Unmarshal([]byte(line), &inv); err != nil {
			t.Fatalf("gh double transcript %q: %v", line, err)
		}
		out = append(out, inv)
	}
	return out
}

// RemoveGh leaves PATH holding no gh at all: an empty directory is the whole
// search path for the rest of the test.
func RemoveGh(t *testing.T) {
	t.Helper()
	t.Setenv("PATH", t.TempDir())
}

// GhSuccessJSON is a --format json success body shaped as gh documents it: a
// JSON array with one entry per verified attestation, each carrying the
// attestation and a verificationResult whose statement names the subject
// digest. Every value is invented.
func GhSuccessJSON(repository, workflow, sha256Hex string) string {
	entry := map[string]any{
		"attestation": map[string]any{"bundle": map[string]any{"mediaType": "application/vnd.dev.sigstore.bundle.v0.3+json"}},
		"verificationResult": map[string]any{
			"signature": map[string]any{"certificate": map[string]any{
				"sourceRepositoryURI":    "https://github.com/" + repository,
				"subjectAlternativeName": "https://github.com/" + repository + "/" + workflow + "@refs/tags/v1.0.0",
				"issuer":                 "https://token.actions.githubusercontent.com",
			}},
			"verifiedTimestamps": []map[string]any{{"type": "Tlog", "uri": "https://rekor.fixture.invalid", "timestamp": "2026-11-21T10:00:00Z"}},
			"statement": map[string]any{
				"predicateType": "https://slsa.dev/provenance/v1",
				"subject":       []map[string]any{{"name": "payload", "digest": map[string]string{"sha256": sha256Hex}}},
			},
		},
	}
	data, err := json.Marshal([]any{entry})
	if err != nil {
		panic(err) // invented plain data; a failure is a programming error
	}
	return string(data) + "\n"
}
