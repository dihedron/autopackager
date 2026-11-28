// Package source discovers upstream releases and downloads their files,
// refusing anything that fails verification (SPEC-001 §4).
package source

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"slices"

	"github.com/dihedron/autopackager/internal/descriptor"
	"github.com/dihedron/autopackager/internal/version"
)

const (
	maxDownload = 4 << 30  // largest upstream file
	maxDocument = 64 << 20 // largest feed, API answer or checksums file
)

var sha256RE = regexp.MustCompile(`^[0-9a-f]{64}$`)

// Source is where the releases of one product come from.
type Source interface {
	// Latest returns the highest release that is ready to be packaged.
	Latest(ctx context.Context) (Release, error)
	// Version returns the given release, however old. Targets named in omit are
	// left out; any other missing file fails the release.
	Version(ctx context.Context, v version.Version, omit ...Target) (Release, error)
	// Fetch downloads f into dir and verifies it; on failure no file is left.
	Fetch(ctx context.Context, f File, dir string) (string, error)
}

// Target is an operating system and a package architecture.
type Target struct{ OS, Arch string }

// Release is one upstream version and its file for every target.
type Release struct {
	Version version.Version
	Files   map[Target]File
}

// File is one upstream download and what it must match.
type File struct {
	Name, URL string

	digests   []string // expected SHA-256
	checksums []File   // files listing further expected digests
	module    string   // golang.org/toolchain module holding the same content
}

// targets lists what the descriptor's formats and architectures need, minus the
// omitted ones, which must be among them and must not be all of them.
func targets(d *descriptor.Descriptor, omit []Target) ([]Target, error) {
	var out []Target
	for arch := range d.Architectures {
		for _, format := range d.Release.Formats {
			t := Target{"linux", arch}
			if format == "msi" {
				t.OS = "windows"
			}
			if !slices.Contains(out, t) {
				out = append(out, t)
			}
		}
	}
	for _, o := range omit {
		if !slices.Contains(out, o) {
			return nil, fmt.Errorf("cannot omit %s/%s: the descriptor does not build it", o.OS, o.Arch)
		}
	}
	out = slices.DeleteFunc(out, func(t Target) bool { return slices.Contains(omit, t) })
	if len(out) == 0 {
		return nil, errors.New("every target is omitted")
	}
	return out, nil
}

// get requests url, following redirects only to HTTPS.
func get(ctx context.Context, c *http.Client, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("building request: %w", err)
	}
	if req.URL.Scheme != "https" {
		return nil, fmt.Errorf("%s: only HTTPS is allowed", url)
	}
	strict := *c
	strict.CheckRedirect = func(r *http.Request, via []*http.Request) error {
		if r.URL.Scheme != "https" {
			return errors.New("redirect leaves HTTPS")
		}
		if len(via) >= 10 {
			return errors.New("too many redirects")
		}
		return nil
	}
	resp, err := strict.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetching %s: %w", url, err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("fetching %s: HTTP %d", url, resp.StatusCode)
	}
	return resp, nil
}

// document reads a small remote file into memory.
func document(ctx context.Context, c *http.Client, url string) ([]byte, error) {
	resp, err := get(ctx, c, url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxDocument+1))
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", url, err)
	}
	if len(b) > maxDocument {
		return nil, fmt.Errorf("%s is larger than %d bytes", url, maxDocument)
	}
	return b, nil
}

// download saves url as the new file path and returns its SHA-256.
func download(ctx context.Context, c *http.Client, url, path string) (digest string, err error) {
	resp, err := get(ctx, c, url)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", fmt.Errorf("creating download: %w", err)
	}
	defer func() {
		if cerr := f.Close(); err == nil && cerr != nil {
			err = fmt.Errorf("writing download: %w", cerr)
		}
		if err != nil {
			err = errors.Join(err, os.Remove(path))
		}
	}()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, maxDownload+1))
	if err != nil {
		return "", fmt.Errorf("downloading %s: %w", url, err)
	}
	if n > maxDownload {
		return "", fmt.Errorf("%s is larger than %d bytes", url, int64(maxDownload))
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// fetch downloads name into path and requires every digest to match.
func fetch(ctx context.Context, c *http.Client, url, path string, digests []string) error {
	if len(digests) == 0 {
		return fmt.Errorf("%s: nothing to verify it against", url)
	}
	got, err := download(ctx, c, url, path)
	if err != nil {
		return err
	}
	for _, want := range digests {
		if got != want {
			return errors.Join(fmt.Errorf("%s: sha256 mismatch: got %s, want %s", url, got, want), os.Remove(path))
		}
	}
	return nil
}
