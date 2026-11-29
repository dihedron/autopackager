// Package source discovers upstream releases and downloads their files,
// refusing anything that fails verification (SPEC-001 §4).
package source

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/dihedron/autopackager/internal/descriptor"
	"github.com/dihedron/autopackager/internal/version"
)

const (
	maxDownload = 4 << 30  // largest upstream file
	maxDocument = 64 << 20 // largest feed, API answer or checksums file
)

var (
	sha256RE = regexp.MustCompile(`^[0-9a-f]{64}$`)
	digestRE = regexp.MustCompile(`^([0-9a-f]{64}|[0-9a-f]{128})$`) // SHA-256 or SHA-512
)

// stallLimit is how long a server may send nothing before the request is cancelled.
var stallLimit = 2 * time.Minute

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

	digests    []string    // expected SHA-256 or SHA-512
	checksums  []File      // files listing further expected digests
	signatures []signature // all must cover the content
	module     string      // golang.org/toolchain module holding the same content
}

// targets lists what upstream builds of the descriptor's formats and architectures, minus the
// omitted ones, which must be among them and must not be all of them.
func targets(d *descriptor.Descriptor, omit []Target) ([]Target, error) {
	var out []Target
	for arch := range d.Architectures {
		for _, format := range d.Release.Formats {
			t := Target{"linux", arch}
			if format == "msi" {
				t.OS = "windows"
			}
			if d.Builds(t.OS, arch) && !slices.Contains(out, t) {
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

// statusError is an HTTP answer other than success.
type statusError struct {
	url  string
	code int
}

func (e statusError) Error() string { return fmt.Sprintf("fetching %s: HTTP %d", e.url, e.code) }

// get requests url, following redirects only to HTTPS.
func get(ctx context.Context, c *http.Client, url string) (*http.Response, error) {
	return request(ctx, c, http.MethodGet, url)
}

// watched is a response body that cancels its request when no data arrives.
type watched struct {
	io.ReadCloser
	ctx    context.Context
	cancel context.CancelCauseFunc
	timer  *time.Timer
}

func (w watched) Read(p []byte) (int, error) {
	n, err := w.ReadCloser.Read(p)
	if n > 0 {
		w.timer.Reset(stallLimit)
	}
	if err != nil && !errors.Is(err, io.EOF) {
		err = cmp.Or(context.Cause(w.ctx), err) // say why it was cancelled
	}
	return n, err
}

func (w watched) Close() error {
	w.timer.Stop()
	defer w.cancel(nil)
	return w.ReadCloser.Close()
}

// request is get with another method. The caller must close the body.
func request(ctx context.Context, c *http.Client, method, url string) (_ *http.Response, err error) {
	ctx, cancel := context.WithCancelCause(ctx)
	limit := stallLimit
	timer := time.AfterFunc(limit, func() { cancel(fmt.Errorf("no data for %s", limit)) })
	defer func() {
		if err != nil {
			timer.Stop()
			cancel(nil)
		}
	}()
	req, err := http.NewRequestWithContext(ctx, method, url, nil)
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
		if cause := context.Cause(ctx); cause != nil {
			err = fmt.Errorf("%w: %w", cause, err)
		}
		return nil, fmt.Errorf("fetching %s: %w", url, err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, statusError{url, resp.StatusCode}
	}
	resp.Body = watched{resp.Body, ctx, cancel, timer}
	return resp, nil
}

// Document reads a small page over HTTPS; c nil means the default client.
func Document(ctx context.Context, c *http.Client, url string) ([]byte, error) {
	if c == nil {
		c = http.DefaultClient
	}
	return document(ctx, c, url)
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

// download saves url as the new file path and returns its SHA-256 and SHA-512.
func download(ctx context.Context, c *http.Client, url, path string) (digests []string, err error) {
	resp, err := get(ctx, c, url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, fmt.Errorf("creating download: %w", err)
	}
	defer func() {
		if cerr := f.Close(); err == nil && cerr != nil {
			err = fmt.Errorf("writing download: %w", cerr)
		}
		if err != nil {
			err = errors.Join(err, os.Remove(path))
		}
	}()
	short, long := sha256.New(), sha512.New()
	n, err := io.Copy(io.MultiWriter(f, short, long), io.LimitReader(resp.Body, maxDownload+1))
	if err != nil {
		return nil, fmt.Errorf("downloading %s: %w", url, err)
	}
	if n > maxDownload {
		return nil, fmt.Errorf("%s is larger than %d bytes", url, int64(maxDownload))
	}
	return []string{hex.EncodeToString(short.Sum(nil)), hex.EncodeToString(long.Sum(nil))}, nil
}

// fetch downloads url into path and requires every digest and signature to hold.
func fetch(ctx context.Context, c *http.Client, url, path string, digests []string, signatures ...signature) (err error) {
	if len(digests) == 0 && len(signatures) == 0 {
		return fmt.Errorf("%s: nothing to verify it against", url)
	}
	got, err := download(ctx, c, url, path)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.Remove(path))
		}
	}()
	for _, want := range digests {
		if !slices.Contains(got, want) {
			return fmt.Errorf("%s: checksum mismatch: got %s, want %s", url, got[len(want)/128], want)
		}
	}
	for _, s := range signatures {
		if err := checkFile(ctx, c, s, path); err != nil {
			return err
		}
	}
	return nil
}

// checkFile verifies signature s of the file at path.
func checkFile(ctx context.Context, c *http.Client, s signature, path string) (err error) {
	sig, err := document(ctx, c, s.url)
	if err != nil {
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("opening the download: %w", err)
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	return s.check(f, sig)
}

// fetchVerified downloads f into dir after reading, and verifying, its checksums files.
func fetchVerified(ctx context.Context, c *http.Client, f File, dir string) (string, error) {
	digests := slices.Clone(f.digests)
	for _, list := range f.checksums {
		b, err := document(ctx, c, list.URL)
		if err != nil {
			return "", err
		}
		for _, s := range list.signatures {
			sig, err := document(ctx, c, s.url)
			if err != nil {
				return "", err
			}
			if err := s.check(bytes.NewReader(b), sig); err != nil {
				return "", err
			}
		}
		names := []string{f.Name}
		// some lists name files by their path below the list's own folder
		if rel, ok := strings.CutPrefix(f.URL, list.URL[:strings.LastIndex(list.URL, "/")+1]); ok {
			names = append(names, rel)
		}
		digest, err := checksum(b, names...)
		if err != nil {
			return "", fmt.Errorf("%s: %w", list.Name, err)
		}
		digests = append(digests, digest)
	}
	path := filepath.Join(dir, filepath.Base(f.Name))
	if err := fetch(ctx, c, f.URL, path, digests, f.signatures...); err != nil {
		return "", err
	}
	return path, nil
}

// checksum finds a file, known by any of names, in a sha256sum or sha512sum style
// list; a list holding one digest and nothing else belongs to the file.
func checksum(list []byte, names ...string) (string, error) {
	if fields := strings.Fields(string(list)); len(fields) == 1 {
		if d := strings.ToLower(fields[0]); digestRE.MatchString(d) {
			return d, nil
		}
	}
	for line := range strings.Lines(string(list)) {
		fields := strings.Fields(line)
		if len(fields) == 2 && slices.Contains(names, strings.TrimPrefix(strings.TrimPrefix(fields[1], "*"), "./")) {
			if d := strings.ToLower(fields[0]); digestRE.MatchString(d) {
				return d, nil
			}
		}
	}
	return "", fmt.Errorf("no checksum for %q", names[0])
}
