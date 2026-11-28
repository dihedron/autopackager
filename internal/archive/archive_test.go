package archive

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

type e struct {
	name, content, link string
	typ                 byte
	mode                int64
}

func tarGz(t testing.TB, es []e) []byte {
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	w := tar.NewWriter(gz)
	for _, x := range es {
		if x.typ == 0 {
			x.typ = tar.TypeReg
		}
		if x.mode == 0 {
			x.mode = 0o644
		}
		if err := w.WriteHeader(&tar.Header{Name: x.name, Typeflag: x.typ, Linkname: x.link, Mode: x.mode, Size: int64(len(x.content))}); err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(x.content))
	}
	_ = w.Close()
	_ = gz.Close()
	return b.Bytes()
}

func extract(t testing.TB, name string, data []byte) (string, error) {
	base := t.TempDir()
	archive := filepath.Join(base, name)
	if err := os.WriteFile(archive, data, 0o600); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, "out")
	return dir, Extract(archive, dir)
}

func TestExtract(t *testing.T) {
	dir, err := extract(t, "a.tar.gz", tarGz(t, []e{
		{name: "./", typ: tar.TypeDir}, {name: "d/", typ: tar.TypeDir},
		{name: "d/bin", content: "B", mode: 0o4755}, {name: "deep/er/file", content: "F"},
		{name: "d/link", typ: tar.TypeSymlink, link: "../deep/er/file"},
	}))
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(dir, "d/bin"))
	if err != nil || info.Mode()&fs.ModeSetuid != 0 || info.Mode().Perm() != 0o755 {
		t.Fatalf("mode %v %v", info.Mode(), err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "d/link")); err != nil || string(b) != "F" {
		t.Fatalf("link: %q %v", b, err)
	}
	var z bytes.Buffer
	w := zip.NewWriter(&z)
	f, _ := w.Create("x/y.exe")
	_, _ = f.Write([]byte("Y"))
	_ = w.Close()
	dir, err = extract(t, "a.zip", z.Bytes())
	if b, rerr := os.ReadFile(filepath.Join(dir, "x/y.exe")); err != nil || rerr != nil || string(b) != "Y" {
		t.Fatal(err, rerr)
	}
}

// AC6, T4
func TestExtractRejects(t *testing.T) {
	link := func(name, target string) e { return e{name: name, typ: tar.TypeSymlink, link: target} }
	for name, es := range map[string][]e{
		"traversal":       {{name: "../x", content: "x"}},
		"inner traversal": {{name: "a/../../x", content: "x"}},
		"absolute":        {{name: "/etc/x", content: "x"}},
		"absolute link":   {link("l", "/etc/passwd")},
		"escaping link":   {link("l", "../x")},
		"chained escape":  {link("a", "."), link("b", "a/.."), {name: "c", content: "c"}},
		"write through":   {link("a", "."), link("b", "a/.."), {name: "b/x", content: "x"}},
		"dangling link":   {link("l", "nothing")},
		"hard link":       {{name: "f", content: "f"}, {name: "h", typ: tar.TypeLink, link: "f"}},
		"device":          {{name: "dev", typ: tar.TypeChar}},
		"fifo":            {{name: "p", typ: tar.TypeFifo}},
		"duplicate":       {{name: "f", content: "1"}, {name: "f", content: "2"}},
	} {
		if _, err := extract(t, "a.tar.gz", tarGz(t, es)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := extract(t, "a.rar", nil); err == nil {
		t.Error("unknown type accepted")
	}
	if _, err := extract(t, "a.tar.gz", []byte("junk")); err == nil {
		t.Error("junk accepted")
	}
	old := maxBytes
	maxBytes = 3
	defer func() { maxBytes = old }()
	if _, err := extract(t, "a.tar.gz", tarGz(t, []e{{name: "f", content: "1234"}})); err == nil {
		t.Error("bomb accepted")
	}
}

func FuzzExtractTarGz(f *testing.F) {
	f.Add(tarGz(f, []e{{name: "a/b", content: "c"}, {name: "l", typ: tar.TypeSymlink, link: "a/b"}}))
	f.Fuzz(func(t *testing.T, b []byte) {
		dir, err := extract(t, "a.tar.gz", b)
		if err != nil {
			return
		}
		// nothing may appear next to the output directory
		all, err := os.ReadDir(filepath.Dir(dir))
		if err != nil || len(all) > 2 {
			t.Fatal(all, err)
		}
	})
}
