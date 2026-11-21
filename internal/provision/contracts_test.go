package provision

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"

	"github.com/darkquasar/patronus/internal/manifest"
)

// digestOf is the recorded digest of invented bytes (ADR-0002).
func digestOf(data []byte) string {
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// TestFilePathIsDestinationRelative: adapters return destination-relative,
// normalised paths only; anything that could escape or alias the destination
// is rejected before the applier sees it.
func TestFilePathIsDestinationRelative(t *testing.T) {
	good := File{Path: "bin/engram-fixture", SHA256: digestOf([]byte("#!/bin/sh\n")), Executable: true, Data: []byte("#!/bin/sh\n")}
	if err := good.Validate(); err != nil {
		t.Fatalf("valid file rejected: %v", err)
	}
	for _, bad := range []string{"", "/abs/path", "../up", "a/../b", "a/./b", "./a", "a//b", "a/", "a\\b", "C:\\x", "a\x00b"} {
		f := good
		f.Path = bad
		if err := f.Validate(); err == nil {
			t.Errorf("path %q accepted", bad)
		}
	}
	noDigest := good
	noDigest.SHA256 = ""
	if err := noDigest.Validate(); err == nil {
		t.Error("file without a verified digest accepted")
	}
}

// TestAcquiredRejectsDuplicateAndCollidingPaths: an acquired payload is one
// complete verified set; duplicate or case-colliding members are rejected.
func TestAcquiredRejectsDuplicateAndCollidingPaths(t *testing.T) {
	file := func(p string) File {
		return File{Path: p, SHA256: digestOf([]byte("x")), Data: []byte("x")}
	}
	ok := Acquired{Files: []File{file("a"), file("dir/b")}, Observation: Observation{Origin: manifest.OriginGithub, Reference: "fixture-org/x@v1"}}
	if err := ok.Validate(); err != nil {
		t.Fatalf("valid payload rejected: %v", err)
	}
	dup := Acquired{Files: []File{file("a"), file("a")}, Observation: ok.Observation}
	if err := dup.Validate(); err == nil || !strings.Contains(err.Error(), `"a"`) {
		t.Fatalf("duplicate path accepted: %v", err)
	}
	collide := Acquired{Files: []File{file("Readme"), file("readme")}, Observation: ok.Observation}
	if err := collide.Validate(); err == nil || !strings.Contains(err.Error(), "readme") {
		t.Fatalf("case-colliding paths accepted: %v", err)
	}
	delegated := Acquired{Files: []File{file("a")}, Observation: Observation{Origin: manifest.OriginBrew, Reference: "engram-fixture", Version: "1.0.0", Executed: []string{"brew", "install", "engram-fixture"}, Commands: []Command{{Name: "engram-fixture", Path: "/opt/homebrew/bin/engram-fixture"}}}}
	if err := delegated.Validate(); err == nil || !strings.Contains(err.Error(), "brew") {
		t.Fatalf("delegated origin returning files accepted: %v", err)
	}
	unknown := Acquired{Observation: Observation{Origin: "cargo"}}
	if err := unknown.Validate(); err == nil || !strings.Contains(err.Error(), "cargo") {
		t.Fatalf("unknown origin accepted: %v", err)
	}
	dupCommand := Acquired{Observation: Observation{Origin: manifest.OriginNpm, Reference: "@fixture/cli", Version: "2.0.0", Executed: []string{"npm", "install", "-g", "@fixture/cli@2.0.0"}, Commands: []Command{{Name: "fixture-cli", Path: "/x/fixture-cli"}, {Name: "fixture-cli", Path: "/y/fixture-cli"}}}}
	if err := dupCommand.Validate(); err == nil || !strings.Contains(err.Error(), "fixture-cli") {
		t.Fatalf("duplicate command export accepted: %v", err)
	}
}

// TestTypedErrorsCarrySourceLabels: requirement and selection failures are
// typed values naming their source (the artifact, profile or flag that made
// the choice), so callers never match on message text.
func TestTypedErrorsCarrySourceLabels(t *testing.T) {
	_, parseErr := manifest.ParseRequirement("engram-fixture")
	err := error(&RequirementError{Source: "artifact fixture-hook", Requirement: "engram-fixture", Err: parseErr})
	var re *RequirementError
	if !errors.As(err, &re) || re.Source != "artifact fixture-hook" {
		t.Fatalf("RequirementError not addressable: %v", err)
	}
	var ie *manifest.InvalidRequirementError
	if !errors.As(err, &ie) {
		t.Fatalf("RequirementError does not unwrap the parse failure: %v", err)
	}
	if !strings.Contains(err.Error(), "artifact fixture-hook") || !strings.Contains(err.Error(), "engram-fixture") {
		t.Fatalf("message lacks source or requirement: %v", err)
	}

	conflict := &SelectionError{
		Package: "engram-fixture",
		Level:   LevelRequires,
		Reason:  ReasonConflict,
		Choices: []Choice{
			{Package: "engram-fixture", Origin: manifest.OriginBrew, Level: LevelRequires, Owner: "artifact memory-engram-fixture"},
			{Package: "engram-fixture", Origin: manifest.OriginMise, Level: LevelRequires, Owner: "artifact fixture-hook"},
		},
	}
	msg := conflict.Error()
	for _, want := range []string{"engram-fixture", "artifact memory-engram-fixture", "artifact fixture-hook", "brew", "mise"} {
		if !strings.Contains(msg, want) {
			t.Errorf("conflict message lacks %q: %s", want, msg)
		}
	}
	undeclared := &SelectionError{
		Package:  "engram-fixture",
		Level:    LevelProfile,
		Reason:   ReasonUndeclared,
		Choices:  []Choice{{Package: "engram-fixture", Origin: manifest.OriginNpm, Level: LevelProfile, Owner: "profile fixture-profile"}},
		Declared: []string{manifest.OriginGithub, manifest.OriginBrew},
	}
	msg = undeclared.Error()
	for _, want := range []string{"npm", "profile fixture-profile", "github, brew"} {
		if !strings.Contains(msg, want) {
			t.Errorf("undeclared message lacks %q: %s", want, msg)
		}
	}
	var se *SelectionError
	if !errors.As(error(undeclared), &se) || se.Reason != ReasonUndeclared {
		t.Fatal("SelectionError not addressable")
	}
	blocked := &SelectionError{Package: "engram-fixture", Reason: ReasonBlocked, Tried: []string{manifest.OriginGithub, manifest.OriginBrew}}
	if msg := blocked.Error(); !strings.Contains(msg, "github") || !strings.Contains(msg, "brew") {
		t.Fatalf("blocked message does not name the origins tried: %s", msg)
	}
}

type fakeObtainer struct{ got ObtainRequest }

func (f *fakeObtainer) Obtain(_ context.Context, req ObtainRequest) (Acquired, error) {
	f.got = req
	return Acquired{Observation: Observation{Origin: req.Selection.Origin, Reference: "fixture", Executed: []string{"brew", "install", "engram fixture"}}}, nil
}

// TestObtainerSeamCarriesConsentAsCheckedInput: the request's consent field
// defaults to false and travels unchanged; Executed is argv, never shell-joined.
func TestObtainerSeamCarriesConsentAsCheckedInput(t *testing.T) {
	var o Obtainer = &fakeObtainer{}
	req := ObtainRequest{
		Package:   manifest.Package{Meta: manifest.Meta{Name: "engram-fixture"}},
		Selection: Selection{Origin: manifest.OriginBrew, Overridden: []Choice{{Package: "engram-fixture", Origin: manifest.OriginMise, Level: LevelRequires, Owner: "artifact fixture-hook"}}},
		GOOS:      "darwin",
		GOARCH:    "arm64",
	}
	if req.ManagerConsent {
		t.Fatal("consent must default to false")
	}
	got, err := o.Obtain(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if got.Observation.Origin != manifest.OriginBrew || len(got.Observation.Executed) != 3 || got.Observation.Executed[2] != "engram fixture" {
		t.Fatalf("observation = %+v", got.Observation)
	}
	if o.(*fakeObtainer).got.ManagerConsent || o.(*fakeObtainer).got.Selection.Overridden[0].Owner != "artifact fixture-hook" {
		t.Fatalf("request altered in transit: %+v", o.(*fakeObtainer).got)
	}
}

// TestVerifiedFileDigestMatchesData (finding 28): a File is verified only when
// its recorded digest is the digest of its bytes, and an acquisition carries
// the applicable observation fields (reference, version and argv for a
// delegated manager; at least one verified file for a placed origin).
func TestVerifiedFileDigestMatchesData(t *testing.T) {
	data := []byte("#!/bin/sh\necho fixture\n")
	good := File{Path: "bin/engram-fixture", SHA256: digestOf(data), Executable: true, Data: data}
	if err := good.Validate(); err != nil {
		t.Fatalf("verified file rejected: %v", err)
	}
	wrong := good
	wrong.SHA256 = "sha256:" + strings.Repeat("ab", 32)
	if err := wrong.Validate(); err == nil || !strings.Contains(err.Error(), "bin/engram-fixture") {
		t.Fatalf("file whose digest is unrelated to its bytes accepted: %v", err)
	}
	placedEmpty := Acquired{Observation: Observation{Origin: manifest.OriginGithub, Reference: "fixture-org/x@v1"}}
	if err := placedEmpty.Validate(); err == nil || !strings.Contains(err.Error(), "github") {
		t.Fatalf("placed acquisition without files accepted: %v", err)
	}
	full := Observation{Origin: manifest.OriginBrew, Reference: "fixture-cli", Version: "2.0.1", Executed: []string{"brew", "install", "fixture-cli"}, Commands: []Command{{Name: "fixture-cli", Path: "/opt/homebrew/bin/fixture-cli"}}}
	if err := (Acquired{Observation: full}).Validate(); err != nil {
		t.Fatalf("complete delegated observation rejected: %v", err)
	}
	for name, edit := range map[string]func(*Observation){
		"origin-only":      func(o *Observation) { *o = Observation{Origin: manifest.OriginBrew} },
		"missing-version":  func(o *Observation) { o.Version = "" },
		"missing-argv":     func(o *Observation) { o.Executed = nil },
		"empty-argument":   func(o *Observation) { o.Executed = []string{"brew", ""} },
		"relative-command": func(o *Observation) { o.Commands[0].Path = "bin/fixture-cli" },
	} {
		t.Run(name, func(t *testing.T) {
			o := full
			o.Commands = append([]Command(nil), full.Commands...)
			edit(&o)
			if err := (Acquired{Observation: o}).Validate(); err == nil || !strings.Contains(err.Error(), "brew") {
				t.Fatalf("incomplete delegated observation accepted: %v", err)
			}
		})
	}
}

// TestInventoryPathsSharePortableRules (finding 24): acquisition inventories
// follow the shared component-based rules: no file beneath another file, no
// case-only duplicates, no Windows-reserved or unportable component, while a
// legal basename such as tool..old is accepted.
func TestInventoryPathsSharePortableRules(t *testing.T) {
	file := func(p string) File {
		data := []byte("x " + p)
		return File{Path: p, SHA256: digestOf(data), Data: data}
	}
	obs := Observation{Origin: manifest.OriginGithub, Reference: "fixture-org/x@v1"}
	if err := (Acquired{Files: []File{file("tool..old"), file("dir/a"), file("dir/b.txt")}, Observation: obs}).Validate(); err != nil {
		t.Fatalf("legal inventory rejected: %v", err)
	}
	for name, paths := range map[string][]string{
		"file-under-file":       {"a", "a/b"},
		"case-only-directories": {"Dir/a", "dir/b"},
		"reserved-basename":     {"bin/aux"},
		"reserved-with-suffix":  {"bin/con.txt"},
		"trailing-dot":          {"tool."},
		"trailing-space":        {"tool "},
		"angle-bracket":         {"a<b"},
		"colon":                 {"c:tool"},
		"control-character":     {"a\x01b"},
	} {
		t.Run(name, func(t *testing.T) {
			var files []File
			for _, p := range paths {
				files = append(files, file(p))
			}
			if err := (Acquired{Files: files, Observation: obs}).Validate(); err == nil {
				t.Fatalf("unportable inventory %v accepted", paths)
			}
		})
	}
}
