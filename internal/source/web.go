package source

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dihedron/autopackager/internal/descriptor"
	"github.com/dihedron/autopackager/internal/version"
)

const (
	maxVersions = 10 // tried before giving up
	maxFolders  = 10 // read before giving up
)

// errNotReady marks a version whose files are missing or too young.
var errNotReady = errors.New("not ready to be packaged")

// Web is the "web" source: versions listed on a web page (SPEC-004).
type Web struct {
	Client *http.Client
	Now    func() time.Time

	d   *descriptor.Descriptor
	dir string // packaging repository, holding the key files
}

// NewWeb reads releases from the pages the descriptor names.
func NewWeb(d *descriptor.Descriptor, dir string) *Web {
	return &Web{Client: http.DefaultClient, Now: time.Now, d: d, dir: dir}
}

// versions returns the dotted numbers the named group of re finds in page, highest
// first. Nothing else of the page is ever used.
func versions(re *regexp.Regexp, page []byte) []version.Version {
	group := slices.IndexFunc(re.SubexpNames(), func(n string) bool { return n != "" })
	var out []version.Version
	for _, m := range re.FindAllSubmatch(page, -1) {
		if v, err := version.Parse(string(m[group])); err == nil {
			out = append(out, v)
		}
	}
	slices.SortFunc(out, func(a, b version.Version) int { return b.Compare(a) })
	return slices.CompactFunc(out, func(a, b version.Version) bool { return a.String() == b.String() })
}

func (w *Web) list(ctx context.Context, url, pattern string) ([]version.Version, error) {
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, fmt.Errorf("pattern %q: %w", pattern, err)
	}
	page, err := document(ctx, w.Client, url)
	if err != nil {
		return nil, err
	}
	return versions(re, page), nil
}

// Latest implements Source: the highest version whose files are all there and old enough.
func (w *Web) Latest(ctx context.Context) (Release, error) {
	u := w.d.Upstream
	pages := []string{u.Index}
	if u.Series != "" {
		series, err := w.list(ctx, u.Index, u.Series)
		if err != nil {
			return Release{}, err
		}
		pages = nil
		for _, s := range series[:min(len(series), maxFolders)] {
			pages = append(pages, descriptor.Expand(u.Folder, descriptor.Values{Series: s.String()}))
		}
	}
	tried := 0
	for _, page := range pages {
		found, err := w.list(ctx, page, u.Version)
		if err != nil {
			return Release{}, err
		}
		for _, v := range found {
			if tried++; tried > maxVersions {
				return Release{}, fmt.Errorf("%s: none of the %d highest versions is ready", u.Index, maxVersions)
			}
			r, err := w.release(ctx, v, nil, w.d.MinAge())
			if errors.Is(err, errNotReady) {
				slog.Warn("version skipped", "version", v.String(), "reason", err)
				continue
			}
			return r, err
		}
	}
	return Release{}, fmt.Errorf("%s: no release ready to be packaged", u.Index)
}

// Version implements Source. The index is not needed: old versions leave it.
func (w *Web) Version(ctx context.Context, v version.Version, omit ...Target) (Release, error) {
	return w.release(ctx, v, omit, 0)
}

// release builds the addresses of version v and checks that every file is there.
func (w *Web) release(ctx context.Context, v version.Version, omit []Target, minAge time.Duration) (Release, error) {
	wanted, err := targets(w.d, omit)
	if err != nil {
		return Release{}, err
	}
	parts := strings.Split(v.String(), ".")
	minor := "0"
	if len(parts) > 1 {
		minor = parts[1]
	}
	out := Release{Version: v, Files: map[Target]File{}}
	for _, t := range wanted {
		arch := w.d.Architectures[t.Arch]
		values := descriptor.Values{Version: v.String(), Major: parts[0], Minor: minor,
			Arch: arch.Upstream[t.OS], ArchName: arch.Name}
		values.URL = descriptor.Expand(w.d.Upstream.URL[t.OS], values)
		named := func(url string) File { return File{Name: path.Base(url), URL: url} }
		f := named(values.URL)
		needed := []string{f.URL}
		for _, check := range w.d.Upstream.Verify {
			address := descriptor.Expand(check.URL, values)
			needed = append(needed, address)
			switch check.Type {
			case "signature":
				f.signatures = append(f.signatures, signature{address, w.dir, check.Key})
			case "checksums-file":
				list := named(address)
				if check.Signature != "" {
					s := descriptor.Expand(check.Signature, values)
					list.signatures = []signature{{s, w.dir, check.Key}}
					needed = append(needed, s)
				}
				f.checksums = append(f.checksums, list)
			}
		}
		for _, url := range needed {
			if err := w.ready(ctx, url, minAge); err != nil {
				return Release{}, fmt.Errorf("version %s: %w", strconv.Quote(v.String()), err)
			}
		}
		out.Files[t] = f
	}
	return out, nil
}

// ready asks for the headers of url: it must exist and be at least minAge old.
func (w *Web) ready(ctx context.Context, url string, minAge time.Duration) error {
	resp, err := request(ctx, w.Client, http.MethodHead, url)
	var status statusError
	// S3 and CloudFront answer 403 for a missing file
	if errors.As(err, &status) && slices.Contains([]int{http.StatusForbidden, http.StatusNotFound, http.StatusGone}, status.code) {
		return fmt.Errorf("%w: %w", errNotReady, err)
	}
	if err != nil {
		return err
	}
	if err := resp.Body.Close(); err != nil {
		return fmt.Errorf("closing %s: %w", url, err)
	}
	if minAge <= 0 {
		return nil
	}
	modified, err := http.ParseTime(resp.Header.Get("Last-Modified"))
	if err != nil {
		return fmt.Errorf("%s: no usable Last-Modified header for minAge: %w", url, err)
	}
	if w.Now().Sub(modified) < minAge {
		return fmt.Errorf("%w: %s is younger than %s", errNotReady, url, minAge)
	}
	return nil
}

// Fetch implements Source.
func (w *Web) Fetch(ctx context.Context, f File, dir string) (string, error) {
	return fetchVerified(ctx, w.Client, f, dir)
}
