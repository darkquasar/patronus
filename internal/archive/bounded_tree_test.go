package archive

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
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
