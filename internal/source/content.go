package source

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// unverified are the folders of a Go archive that its module leaves out; Go compiles
// nothing in them (SPEC-005).
var unverified = []string{"api", "doc", "misc", "test"}

// verifyContent cross-checks a Go archive (.tar.gz or .zip) against the module
// directory vouched for by the checksum database. Every module file must be
// byte-identical in the archive (the module stores go.mod as _go.mod), only the
// folders of unverified may hold further files, and the archive may only hold plain
// files and directories, each once, below go/.
func verifyContent(archive, moduleDir string) error {
	want, err := hashTree(moduleDir)
	if err != nil {
		return fmt.Errorf("reading module: %w", err)
	}
	if len(want) == 0 {
		return fmt.Errorf("module directory %s holds no files", moduleDir)
	}
	seen := map[string]bool{}
	check := func(name string, mode fs.FileMode, content io.Reader) error {
		clean := strings.TrimSuffix(name, "/")
		rel, below := strings.CutPrefix(clean, "go/")
		if clean != "go" && (!below || path.Clean(clean) != clean) {
			return fmt.Errorf("unexpected entry %q", name)
		}
		if mode.IsDir() {
			return nil
		}
		if !mode.IsRegular() || !below {
			return fmt.Errorf("%q is not a plain file", name)
		}
		if seen[rel] {
			return fmt.Errorf("%q appears twice", name)
		}
		seen[rel] = true
		expected, inModule := want[rel]
		if !inModule {
			if top, _, nested := strings.Cut(rel, "/"); !nested || !slices.Contains(unverified, top) {
				return fmt.Errorf("%s is in the archive but not in the verified module", rel)
			}
			return nil
		}
		got, err := hash(content)
		if err != nil {
			return fmt.Errorf("reading %s: %w", name, err)
		}
		if got != expected {
			return fmt.Errorf("%s differs from the verified module", rel)
		}
		return nil
	}
	walk := walkTarGz
	if strings.HasSuffix(archive, ".zip") {
		walk = walkZip
	}
	if err := walk(archive, check); err != nil {
		return err
	}
	for rel := range want {
		if !seen[rel] {
			return fmt.Errorf("%s is in the verified module but not in the archive", rel)
		}
	}
	return nil
}

type visit func(name string, mode fs.FileMode, content io.Reader) error

func walkTarGz(archive string, fn visit) error {
	f, err := os.Open(archive)
	if err != nil {
		return fmt.Errorf("opening archive: %w", err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("reading archive: %w", err)
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("reading archive: %w", err)
		}
		mode := h.FileInfo().Mode()
		if h.Typeflag == tar.TypeLink { // reported as regular by FileInfo
			mode = fs.ModeIrregular
		}
		if err := fn(h.Name, mode, tr); err != nil {
			return err
		}
	}
}

func walkZip(archive string, fn visit) error {
	z, err := zip.OpenReader(archive)
	if err != nil {
		return fmt.Errorf("reading archive: %w", err)
	}
	defer z.Close()
	for _, e := range z.File {
		r, err := e.Open()
		if err != nil {
			return fmt.Errorf("reading %s: %w", e.Name, err)
		}
		err = fn(e.Name, e.Mode(), r)
		if cerr := r.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func hash(r io.Reader) (string, error) {
	h := sha256.New()
	if _, err := io.Copy(h, r); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// hashTree maps the archive path of every module file to its digest.
func hashTree(dir string) (map[string]string, error) {
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if path.Base(rel) == "_go.mod" {
			rel = strings.TrimSuffix(rel, "_go.mod") + "go.mod"
		}
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		defer f.Close()
		out[rel], err = hash(f)
		return err
	})
	return out, err
}
