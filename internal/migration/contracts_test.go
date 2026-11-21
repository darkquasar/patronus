package migration

import (
	"errors"
	"strings"
	"testing"
)

// fixtureMapping is an invented translation table (ADR-0002): one row per
// disposition, no real catalogue names.
func fixtureMapping() MappingSet {
	return MappingSet{
		Version: 1,
		Rows: []Row{
			{Legacy: "fx-fetchwire", Evidence: EvidenceFetchWire, Disposition: DispositionSplit, Artifact: "fx-fetchwire", Package: "fx-engine", OriginPolicy: PolicyFixed, Origin: "github"},
			{Legacy: "fx-managerwire", Evidence: EvidenceFetchWire, Disposition: DispositionSplit, Artifact: "fx-managerwire", Package: "fx-cli", OriginPolicy: PolicyPreserve},
			{Legacy: "fx-hosted", Evidence: EvidenceWireOnly, Disposition: DispositionMcp, Artifact: "fx-hosted"},
			{Legacy: "fx-selfwired", Evidence: EvidenceFetchRun, Disposition: DispositionWrapper, Artifact: "fx-selfwired", Package: "fx-wrapper", OriginPolicy: PolicyFixed, Origin: "github"},
			{Legacy: "fx-tool", Evidence: EvidenceInstallOnly, Disposition: DispositionPackage, Package: "fx-tool", OriginPolicy: PolicyPreserve},
			{Legacy: "fx-kit", Evidence: EvidenceDirectory, Disposition: DispositionTree, Package: "fx-kit", OriginPolicy: PolicyFixed, Origin: "patronus"},
			{Legacy: "fx-retired", Evidence: EvidenceInstallOnly, Disposition: DispositionRetired},
			{Legacy: "fx-native", Evidence: EvidenceNative, Disposition: DispositionNative},
		},
	}
}

// TestMappingSetAcceptsCompleteTable: the fixture table validates and rows
// are addressable by legacy identity and evidence class.
func TestMappingSetAcceptsCompleteTable(t *testing.T) {
	m := fixtureMapping()
	if err := m.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	row, ok := m.Lookup("fx-fetchwire", EvidenceFetchWire)
	if !ok || row.Package != "fx-engine" || row.Artifact != "fx-fetchwire" {
		t.Fatalf("lookup = %+v, %v", row, ok)
	}
	if _, ok := m.Lookup("fx-fetchwire", EvidenceInstallOnly); ok {
		t.Fatal("a known name with an incompatible evidence class must not inherit the mapping")
	}
	if _, ok := m.Lookup("fx-unknown", EvidenceWireOnly); ok {
		t.Fatal("unknown legacy identity matched")
	}
	if got := row.Targets(); len(got) != 2 || got[0] != "artifact:fx-fetchwire" || got[1] != "package:fx-engine" {
		t.Fatalf("targets = %v", got)
	}
}

// TestMappingSetValidationRejections: duplicate rows, incomplete or surplus
// targets, unknown dispositions, evidence classes and origin policies.
func TestMappingSetValidationRejections(t *testing.T) {
	cases := map[string]struct {
		edit func(*MappingSet)
		want string
	}{
		"duplicate-row":            {func(m *MappingSet) { m.Rows = append(m.Rows, m.Rows[2]) }, "fx-hosted"},
		"unknown-disposition":      {func(m *MappingSet) { m.Rows[2].Disposition = "bundle" }, "bundle"},
		"unknown-evidence":         {func(m *MappingSet) { m.Rows[2].Evidence = "guess" }, "guess"},
		"split-missing-package":    {func(m *MappingSet) { m.Rows[0].Package = "" }, "fx-fetchwire"},
		"split-same-names":         {func(m *MappingSet) { m.Rows[0].Package = "fx-fetchwire" }, "fx-fetchwire"},
		"mcp-missing-artifact":     {func(m *MappingSet) { m.Rows[2].Artifact = "" }, "fx-hosted"},
		"mcp-with-package":         {func(m *MappingSet) { m.Rows[2].Package = "fx-extra" }, "fx-hosted"},
		"package-missing-target":   {func(m *MappingSet) { m.Rows[4].Package = "" }, "fx-tool"},
		"tree-missing-target":      {func(m *MappingSet) { m.Rows[5].Package = "" }, "fx-kit"},
		"retired-with-target":      {func(m *MappingSet) { m.Rows[6].Package = "fx-retired" }, "fx-retired"},
		"native-with-target":       {func(m *MappingSet) { m.Rows[7].Artifact = "fx-native" }, "fx-native"},
		"wrapper-missing-artifact": {func(m *MappingSet) { m.Rows[3].Artifact = "" }, "fx-selfwired"},
		"fixed-without-origin":     {func(m *MappingSet) { m.Rows[0].Origin = "" }, "fx-fetchwire"},
		"fixed-unknown-origin":     {func(m *MappingSet) { m.Rows[0].Origin = "cargo" }, "cargo"},
		"preserve-with-origin":     {func(m *MappingSet) { m.Rows[1].Origin = "uv" }, "fx-managerwire"},
		"package-without-policy":   {func(m *MappingSet) { m.Rows[4].OriginPolicy = "" }, "fx-tool"},
		"unknown-policy":           {func(m *MappingSet) { m.Rows[4].OriginPolicy = "guess" }, "guess"},
		"mcp-with-policy":          {func(m *MappingSet) { m.Rows[2].OriginPolicy = PolicyPreserve }, "fx-hosted"},
		"target-collision":         {func(m *MappingSet) { m.Rows[4].Package = "fx-engine" }, "fx-engine"},
		// Finding 27: an artifact and a package never share a bare name across rows (I-8).
		"cross-row-artifact-package-name": {func(m *MappingSet) { m.Rows[4].Package = "fx-hosted" }, "fx-hosted"},
		"cross-row-package-artifact-name": {func(m *MappingSet) { m.Rows[2].Artifact = "fx-tool" }, "fx-tool"},
		"empty-legacy":                    {func(m *MappingSet) { m.Rows[4].Legacy = "" }, "legacy"},
		"unversioned":                     {func(m *MappingSet) { m.Version = 0 }, "version"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			m := fixtureMapping()
			tc.edit(&m)
			err := m.Validate()
			var me *MappingError
			if err == nil || !errors.As(err, &me) {
				t.Fatalf("invalid table accepted or untyped error: %v", err)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not name %q", err, tc.want)
			}
		})
	}
}
