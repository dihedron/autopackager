package archive

import (
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// xzTar compresses the tar of es with the xz command and the given options.
func xzTar(t testing.TB, es []e, options ...string) []byte {
	t.Helper()
	if _, err := exec.LookPath("xz"); err != nil {
		t.Skip("xz is not installed")
	}
	gz, err := gzip.NewReader(bytes.NewReader(tarGz(t, es)))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("xz", append(options, "-c")...)
	cmd.Stdin = io.Reader(gz)
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestExtractXz(t *testing.T) {
	files := []e{{name: "d/bin", content: "B", mode: 0o755}, {name: "d/link", typ: '2', link: "bin"}}
	// the default settings and the strongest preset, whose dictionary is the largest common one
	for _, c := range []struct{ name, level string }{{"a.tar.xz", "-6"}, {"a.txz", "-9"}} {
		dir, err := extract(t, c.name, xzTar(t, files, c.level))
		if err != nil {
			t.Fatal(c, err)
		}
		if b, err := os.ReadFile(filepath.Join(dir, "d/link")); err != nil || string(b) != "B" {
			t.Fatal(c, string(b), err)
		}
	}
}

// the rules of the other formats apply
func TestExtractXzRejects(t *testing.T) {
	if _, err := extract(t, "a.tar.xz", xzTar(t, []e{{name: "../evil", content: "x"}})); err == nil {
		t.Error("escape accepted")
	}
	if _, err := extract(t, "a.tar.xz", []byte("not xz")); err == nil {
		t.Error("garbage accepted")
	}
	whole := xzTar(t, []e{{name: "f", content: strings.Repeat("x", 100000)}})
	if _, err := extract(t, "a.tar.xz", whole[:len(whole)/2]); err == nil {
		t.Error("truncated archive accepted")
	}
	// a header asking for a larger dictionary than allowed
	greedy := xzTar(t, []e{{name: "f", content: "x"}}, "--lzma2=preset=0,dict=192MiB")
	if _, err := extract(t, "a.tar.xz", greedy); err == nil || !strings.Contains(err.Error(), "dictionary size exceeds max") {
		t.Error("oversized dictionary:", err)
	}
}

func FuzzExtractTarXz(f *testing.F) {
	f.Add(xzTar(f, []e{{name: "a/b", content: "c"}}))
	f.Fuzz(func(t *testing.T, b []byte) {
		dir, err := extract(t, "a.tar.xz", b)
		if err != nil {
			return
		}
		all, err := os.ReadDir(filepath.Dir(dir))
		if err != nil || len(all) > 2 {
			t.Fatal(all, err)
		}
	})
}
