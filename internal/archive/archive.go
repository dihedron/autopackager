// Package archive unpacks upstream downloads, which are hostile until proven
// otherwise (SPEC-001 §7, T4).
package archive

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/xi2/xz"
)

const (
	maxEntries = 200_000
	// twice the dictionary of "xz -9"
	maxDictionary = 128 << 20
)

var maxBytes int64 = 8 << 30 // total unpacked size

// Extract unpacks a .tar.gz, .tgz, .tar.xz, .txz or .zip into the new directory dir. It accepts
// only directories, plain files and symbolic links resolving inside dir.
func Extract(archive, dir string) error {
	walk, err := walker(archive)
	if err != nil {
		return err
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		return fmt.Errorf("creating %s: %w", dir, err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return fmt.Errorf("opening %s: %w", dir, err)
	}
	defer root.Close()

	var links []string
	var total int64
	entries := 0
	err = walk(archive, func(name string, mode fs.FileMode, link string, content io.Reader) error {
		if entries++; entries > maxEntries {
			return errors.New("too many entries")
		}
		clean := filepath.Clean(name)
		if !filepath.IsLocal(clean) {
			return fmt.Errorf("entry %q leaves the archive", name)
		}
		if mode.IsDir() {
			return root.MkdirAll(clean, 0o755)
		}
		if err := root.MkdirAll(filepath.Dir(clean), 0o755); err != nil {
			return err
		}
		switch {
		case mode&fs.ModeSymlink != 0:
			if filepath.IsAbs(link) || !filepath.IsLocal(filepath.Join(filepath.Dir(clean), link)) {
				return fmt.Errorf("link %q points outside the archive", name)
			}
			links = append(links, clean)
			return root.Symlink(link, clean)
		case mode.IsRegular():
			// only permission bits survive: no setuid, setgid or sticky
			f, err := root.OpenFile(clean, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode.Perm()|0o400)
			if err != nil {
				return err
			}
			n, err := io.Copy(f, io.LimitReader(content, maxBytes-total+1))
			total += n
			if err == nil && total > maxBytes {
				err = errors.New("archive unpacks to too much data")
			}
			if err == nil {
				err = f.Chmod(mode.Perm() | 0o400) // regardless of the umask
			}
			return errors.Join(err, f.Close())
		}
		return fmt.Errorf("entry %q has an unsupported type", name)
	})
	if err != nil {
		return fmt.Errorf("unpacking %s: %w", filepath.Base(archive), err)
	}
	// chains of links can leave dir although each looks local: resolve them all
	for _, l := range links {
		if _, err := root.Stat(l); err != nil {
			return fmt.Errorf("unpacking %s: link %q does not resolve inside the archive: %w", filepath.Base(archive), l, err)
		}
	}
	return nil
}

// Visit is called for one entry of an archive; link is the target of a symbolic link.
// content is valid during the call only.
type Visit func(name string, mode fs.FileMode, link string, content io.Reader) error

// Walk calls fn for every entry of the archive, in its order, without unpacking it.
func Walk(archive string, fn Visit) error {
	walk, err := walker(archive)
	if err != nil {
		return err
	}
	return walk(archive, fn)
}

// walker picks the reader of an archive by its name.
func walker(archive string) (func(string, Visit) error, error) {
	switch {
	case strings.HasSuffix(archive, ".tar.gz"), strings.HasSuffix(archive, ".tgz"):
		return walkTarGz, nil
	case strings.HasSuffix(archive, ".tar.xz"), strings.HasSuffix(archive, ".txz"):
		return walkTarXz, nil
	case strings.HasSuffix(archive, ".zip"):
		return walkZip, nil
	}
	return nil, fmt.Errorf("%s: unsupported archive type", filepath.Base(archive))
}

func walkTarGz(archive string, fn Visit) error {
	return walkTar(archive, func(r io.Reader) (io.Reader, error) { return gzip.NewReader(r) }, fn)
}

func walkTarXz(archive string, fn Visit) error {
	// the decoder refuses a dictionary larger than maxDictionary
	return walkTar(archive, func(r io.Reader) (io.Reader, error) { return xz.NewReader(r, maxDictionary) }, fn)
}

func walkTar(archive string, decompress func(io.Reader) (io.Reader, error), fn Visit) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	stream, err := decompress(f)
	if err != nil {
		return err
	}
	tr := tar.NewReader(stream)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		mode := h.FileInfo().Mode()
		switch h.Typeflag {
		case tar.TypeXGlobalHeader:
			continue
		case tar.TypeLink: // FileInfo reports it as a plain file
			mode = fs.ModeIrregular
		}
		if err := fn(h.Name, mode, h.Linkname, tr); err != nil {
			return err
		}
	}
}

func walkZip(archive string, fn Visit) error {
	z, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer z.Close()
	for _, e := range z.File {
		if err := zipEntry(e, fn); err != nil {
			return err
		}
	}
	return nil
}

func zipEntry(e *zip.File, fn Visit) (err error) {
	r, err := e.Open()
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, r.Close()) }()
	link := ""
	if e.Mode()&fs.ModeSymlink != 0 { // the target is the content
		b, err := io.ReadAll(io.LimitReader(r, 4096))
		if err != nil {
			return err
		}
		link = string(b)
	}
	return fn(e.Name, e.Mode(), link, r)
}
