package source

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/dihedron/autopackager/internal/descriptor"
	"github.com/dihedron/autopackager/internal/version"
)

// GitHub is the "github" source: the releases of a repository.
type GitHub struct {
	Client       *http.Client
	API          func(ctx context.Context, path string) ([]byte, error)
	DownloadBase string // every asset URL must live below it
	Now          func() time.Time

	d *descriptor.Descriptor
}

// NewGitHub reads releases through the GitHub CLI.
func NewGitHub(d *descriptor.Descriptor) *GitHub {
	return &GitHub{Client: http.DefaultClient, API: ghAPI, DownloadBase: "https://github.com/", Now: time.Now, d: d}
}

func ghAPI(ctx context.Context, path string) ([]byte, error) {
	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "gh", "api", path)
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("gh api %s: %w: %s", path, err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

type ghRelease struct {
	Tag        string    `json:"tag_name"`
	Draft      bool      `json:"draft"`
	Prerelease bool      `json:"prerelease"`
	Published  time.Time `json:"published_at"`
	Assets     []ghAsset `json:"assets"`
}

type ghAsset struct {
	Name   string `json:"name"`
	URL    string `json:"browser_download_url"`
	Digest string `json:"digest"`
}

func (g *GitHub) query(ctx context.Context, path string, into any) error {
	b, err := g.API(ctx, "repos/"+g.d.Upstream.Repo+"/"+path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, into); err != nil {
		return fmt.Errorf("decoding GitHub answer: %w", err)
	}
	return nil
}

// version extracts the version from a tag following upstream.tag.
func (g *GitHub) version(tag string) (version.Version, bool) {
	prefix, suffix, _ := strings.Cut(g.d.Upstream.Tag, "{version}")
	s, ok := strings.CutPrefix(tag, prefix)
	if ok {
		s, ok = strings.CutSuffix(s, suffix)
	}
	v, err := version.Parse(s)
	return v, ok && err == nil
}

// Latest implements Source: the highest final release older than minAge.
func (g *GitHub) Latest(ctx context.Context) (Release, error) {
	// shortcut: one page; paginate if a project publishes 100 releases newer than its highest version.
	var all []ghRelease
	if err := g.query(ctx, "releases?per_page=100", &all); err != nil {
		return Release{}, err
	}
	var best *ghRelease
	var bestV version.Version
	for i, r := range all {
		v, ok := g.version(r.Tag)
		if !ok || r.Draft || r.Prerelease || g.Now().Sub(r.Published) < g.d.MinAge() {
			continue
		}
		if best == nil || v.Compare(bestV) > 0 {
			best, bestV = &all[i], v
		}
	}
	if best == nil {
		return Release{}, fmt.Errorf("%s: no release ready to be packaged", g.d.Upstream.Repo)
	}
	return g.release(*best, bestV, nil)
}

// Version implements Source.
func (g *GitHub) Version(ctx context.Context, v version.Version, omit ...Target) (Release, error) {
	tag := descriptor.Expand(g.d.Upstream.Tag, descriptor.Values{Version: v.String()})
	var r ghRelease
	if err := g.query(ctx, "releases/tags/"+tag, &r); err != nil {
		return Release{}, fmt.Errorf("release %s: %w", tag, err)
	}
	if r.Tag != tag || r.Draft || r.Prerelease {
		return Release{}, fmt.Errorf("release %s is a draft, a pre-release or not the one asked for", tag)
	}
	return g.release(r, v, omit)
}

// release picks the files of every wanted target; any missing one fails the whole release.
func (g *GitHub) release(r ghRelease, v version.Version, omit []Target) (Release, error) {
	wanted, err := targets(g.d, omit)
	if err != nil {
		return Release{}, err
	}
	assets := map[string]ghAsset{}
	for _, a := range r.Assets {
		assets[a.Name] = a
	}
	base := g.DownloadBase + g.d.Upstream.Repo + "/releases/download/"
	find := func(name string) (ghAsset, error) {
		a, ok := assets[name]
		if !ok {
			return a, fmt.Errorf("release %s has no asset %q", r.Tag, name)
		}
		// GitHub may answer with its own capitalisation of the repository
		if len(a.URL) < len(base) || !strings.EqualFold(a.URL[:len(base)], base) {
			return a, fmt.Errorf("asset %q has an unexpected URL %q", name, a.URL)
		}
		return a, nil
	}
	out := Release{Version: v, Files: map[Target]File{}}
	for _, t := range wanted {
		arch := g.d.Architectures[t.Arch]
		values := descriptor.Values{Version: v.String(), Tag: r.Tag, Arch: arch.Upstream[t.OS], ArchName: arch.Name}
		a, err := find(descriptor.Expand(g.d.Upstream.Asset[t.OS], values))
		if err != nil {
			return Release{}, err
		}
		f := File{Name: a.Name, URL: a.URL}
		for _, check := range g.d.Upstream.Verify {
			switch check.Type {
			case "github-digest":
				digest, ok := strings.CutPrefix(a.Digest, "sha256:")
				if !ok || !sha256RE.MatchString(digest) {
					return Release{}, fmt.Errorf("asset %q has no sha256 digest", a.Name)
				}
				f.digests = append(f.digests, digest)
			case "checksums-file":
				list, err := find(descriptor.Expand(check.Asset, values))
				if err != nil {
					return Release{}, err
				}
				f.checksums = append(f.checksums, File{Name: list.Name, URL: list.URL})
			}
		}
		out.Files[t] = f
	}
	return out, nil
}

// Fetch implements Source.
func (g *GitHub) Fetch(ctx context.Context, f File, dir string) (string, error) {
	digests := f.digests
	for _, list := range f.checksums {
		b, err := document(ctx, g.Client, list.URL)
		if err != nil {
			return "", err
		}
		digest, err := checksum(b, f.Name)
		if err != nil {
			return "", fmt.Errorf("%s: %w", list.Name, err)
		}
		digests = append(digests[:len(digests):len(digests)], digest)
	}
	path := filepath.Join(dir, filepath.Base(f.Name))
	if err := fetch(ctx, g.Client, f.URL, path, digests); err != nil {
		return "", err
	}
	return path, nil
}

// checksum finds name in a sha256sum style list.
func checksum(list []byte, name string) (string, error) {
	for line := range strings.Lines(string(list)) {
		fields := strings.Fields(line)
		if len(fields) == 2 && strings.TrimPrefix(fields[1], "*") == name {
			if d := strings.ToLower(fields[0]); sha256RE.MatchString(d) {
				return d, nil
			}
		}
	}
	return "", fmt.Errorf("no sha256 for %q", name)
}
