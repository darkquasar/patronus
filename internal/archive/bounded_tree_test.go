package archive

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"reflect"
	"strings"
	"testing"
)

type treeMember struct {
	name string
	mode int64
	kind byte
	body string
}

func treeArchive(t *testing.T, format string, members []treeMember) []byte {
	t.Helper()
	var out bytes.Buffer
	if format == FormatZip {
		zw := zip.NewWriter(&out)
		for _, m := range members {
			h := &zip.FileHeader{Name: m.name, Method: zip.Deflate}
			switch m.kind {
			case tar.TypeDir:
				h.SetMode(0755 | fsModeDir)
			case tar.TypeSymlink:
				h.SetMode(0777 | fsModeSymlink)
			default:
				h.SetMode(fsMode(m.mode))
			}
			w, err := zw.CreateHeader(h)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := w.Write([]byte(m.body)); err != nil {
				t.Fatal(err)
			}
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		return out.Bytes()
	}
	gz := gzip.NewWriter(&out)
	tw := tar.NewWriter(gz)
	for _, m := range members {
		h := &tar.Header{Name: m.name, Mode: m.mode, Typeflag: m.kind, Size: int64(len(m.body))}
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

func TestExtractAllBoundedReturnsTreeWithExecutableIntent(t *testing.T) {
	for _, format := range []string{FormatTarGz, FormatZip} {
		t.Run(format, func(t *testing.T) {
			data := treeArchive(t, format, []treeMember{
				{"fixture-kit/", 0755, tar.TypeDir, ""},
				{"fixture-kit/bin/", 0755, tar.TypeDir, ""},
				{"fixture-kit/bin/fixture", 0755, tar.TypeReg, "#!/bin/sh\necho fixture\n"},
				{"fixture-kit/README.md", 0644, tar.TypeReg, "invented\n"},
			})
			members, err := ExtractAllBounded(bytes.NewReader(data), format, dp06Limits())
			if err != nil {
				t.Fatal(err)
			}
			if len(members) != 2 {
				t.Fatalf("members = %+v", members)
			}
			byPath := map[string]Member{}
			for _, m := range members {
				byPath[m.Path] = m
			}
			if bin := byPath["fixture-kit/bin/fixture"]; !bin.Executable || string(bin.Data) != "#!/bin/sh\necho fixture\n" {
				t.Fatalf("binary member = %+v", bin)
			}
			if doc := byPath["fixture-kit/README.md"]; doc.Executable || string(doc.Data) != "invented\n" {
				t.Fatalf("doc member = %+v", doc)
			}
		})
	}
}

func TestExtractAllBoundedKeepsProtections(t *testing.T) {
	cases := []struct {
		name    string
		format  string
		members []treeMember
		want    string
	}{
		{"traversal", FormatTarGz, []treeMember{{"../escape", 0644, tar.TypeReg, "x"}}, "unsafe"},
		{"absolute", FormatZip, []treeMember{{"/etc/passwd", 0644, tar.TypeReg, "x"}}, "unsafe"},
		{"symlink", FormatTarGz, []treeMember{{"link", 0777, tar.TypeSymlink, ""}}, "type"},
		{"zip symlink", FormatZip, []treeMember{{"link", 0777, tar.TypeSymlink, "target"}}, "nonregular"},
		{"duplicate", FormatTarGz, []treeMember{{"a", 0644, tar.TypeReg, "x"}, {"a", 0644, tar.TypeReg, "y"}}, "duplicate"},
		{"member too large", FormatTarGz, []treeMember{{"big", 0644, tar.TypeReg, strings.Repeat("x", 101)}}, "limit"},
		{"too many entries", FormatTarGz, func() []treeMember {
			var ms []treeMember
			for i := 0; i < 11; i++ {
				ms = append(ms, treeMember{"f" + strings.Repeat("a", i), 0644, tar.TypeReg, "x"})
			}
			return ms
		}(), "limit"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ExtractAllBounded(bytes.NewReader(treeArchive(t, tc.format, tc.members)), tc.format, dp06Limits())
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want mention of %q", err, tc.want)
			}
		})
	}
	if _, err := ExtractAllBounded(bytes.NewReader(nil), "rar", dp06Limits()); err == nil {
		t.Fatal("unsupported format accepted")
	}
}

// TestExtractAllBoundedEnforcesPathCeilings (F04): every entry's path is held
// to the directory-package ceilings (512 bytes, 16 components) before any
// other processing, and a caller may only tighten them. A single deep or long
// name is refused even when the archive is tiny.
func TestExtractAllBoundedEnforcesPathCeilings(t *testing.T) {
	long := strings.Repeat("a", 600)
	deep := strings.TrimSuffix(strings.Repeat("d/", 17), "/")
	// Roomy byte limits: a long tar name travels as a PAX record, which the
	// member bound would otherwise refuse first; this test is about the path.
	roomy := func(mutate func(*Limits)) Limits {
		l := dp06Limits()
		l.FileBytes, l.ExpandedBytes = 4096, 8192
		mutate(&l)
		return l
	}
	cases := []struct {
		name   string
		member string
		limits Limits
		want   string
	}{
		{"path bytes at the format ceiling", long, roomy(func(*Limits) {}), "path"},
		{"components at the format ceiling", deep, roomy(func(*Limits) {}), "components"},
		{"caller-tightened path bytes", "dir/" + strings.Repeat("b", 30), roomy(func(l *Limits) { l.PathBytes = 20 }), "path"},
		{"caller-tightened components", "a/b/c/d", roomy(func(l *Limits) { l.Components = 3 }), "components"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, format := range []string{FormatTarGz, FormatZip} {
				data := treeArchive(t, format, []treeMember{{tc.member, 0644, tar.TypeReg, "x"}})
				_, err := ExtractAllBounded(bytes.NewReader(data), format, tc.limits)
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("%s: err = %v, want mention of %q", format, err, tc.want)
				}
			}
		})
	}
	// Limits above the format ceilings are invalid, not a loosening.
	loose := dp06Limits()
	loose.PathBytes = 4096
	if _, err := ExtractAllBounded(bytes.NewReader(treeArchive(t, FormatTarGz, []treeMember{{"a", 0644, tar.TypeReg, "x"}})), FormatTarGz, loose); err == nil {
		t.Fatal("path ceiling above the format maximum accepted")
	}
}

// TestExtractTreeBoundedReturnsExplicitDirectories (F04): tree extraction
// hands back the archive's explicit directory entries beside its files so the
// caller validates both under one inventory rule.
func TestExtractTreeBoundedReturnsExplicitDirectories(t *testing.T) {
	for _, format := range []string{FormatTarGz, FormatZip} {
		t.Run(format, func(t *testing.T) {
			data := treeArchive(t, format, []treeMember{
				{"fixture-kit/", 0755, tar.TypeDir, ""},
				{"fixture-kit/bin/", 0755, tar.TypeDir, ""},
				{"fixture-kit/bin/fixture", 0755, tar.TypeReg, "x"},
			})
			files, dirs, err := ExtractTreeBounded(bytes.NewReader(data), format, dp06Limits())
			if err != nil {
				t.Fatal(err)
			}
			if len(files) != 1 || files[0].Path != "fixture-kit/bin/fixture" {
				t.Fatalf("files = %+v", files)
			}
			if want := []string{"fixture-kit", "fixture-kit/bin"}; !reflect.DeepEqual(dirs, want) {
				t.Fatalf("dirs = %v, want %v", dirs, want)
			}
		})
	}
}
