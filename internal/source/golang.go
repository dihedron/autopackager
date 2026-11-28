package source

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/dihedron/autopackager/internal/descriptor"
	"github.com/dihedron/autopackager/internal/version"
)

// firstToolchain is the first Go version published as a golang.org/toolchain module.
const firstToolchain = "1.21"

// Golang is the "golang" source: the official feed of go.dev.
type Golang struct {
	Client *http.Client
	Base   string // feed and downloads
	// Module downloads a module, verified by the checksum database, below cache.
	Module func(ctx context.Context, module, cache string) (string, error)

	d *descriptor.Descriptor
}

// NewGolang uses go.dev and the local go command.
func NewGolang(d *descriptor.Descriptor) *Golang {
	return &Golang{Client: http.DefaultClient, Base: "https://go.dev/dl/", Module: goModDownload, d: d}
}

type goRelease struct {
	Version string `json:"version"`
	Stable  bool   `json:"stable"`
	Files   []struct {
		Filename string `json:"filename"`
		OS       string `json:"os"`
		Arch     string `json:"arch"`
		SHA256   string `json:"sha256"`
		Kind     string `json:"kind"`
	} `json:"files"`
}

func (g *Golang) feed(ctx context.Context, query string) ([]goRelease, error) {
	b, err := document(ctx, g.Client, g.Base+query)
	if err != nil {
		return nil, err
	}
	var all []goRelease
	if err := json.Unmarshal(b, &all); err != nil {
		return nil, fmt.Errorf("decoding Go feed: %w", err)
	}
	return all, nil
}

// Latest implements Source: the highest stable release.
func (g *Golang) Latest(ctx context.Context) (Release, error) {
	all, err := g.feed(ctx, "?mode=json")
	if err != nil {
		return Release{}, err
	}
	var best *goRelease
	var bestV version.Version
	for i, r := range all {
		if !r.Stable {
			continue
		}
		v, err := version.Parse(strings.TrimPrefix(r.Version, "go"))
		if err != nil {
			return Release{}, fmt.Errorf("Go feed: %w", err)
		}
		if best == nil || v.Compare(bestV) > 0 {
			best, bestV = &all[i], v
		}
	}
	if best == nil {
		return Release{}, fmt.Errorf("Go feed lists no stable release")
	}
	return g.release(*best, bestV, nil)
}

// Version implements Source.
func (g *Golang) Version(ctx context.Context, v version.Version, omit ...Target) (Release, error) {
	all, err := g.feed(ctx, "?mode=json&include=all")
	if err != nil {
		return Release{}, err
	}
	for _, r := range all {
		found, err := version.Parse(strings.TrimPrefix(r.Version, "go"))
		if err == nil && r.Stable && found.Compare(v) == 0 {
			return g.release(r, found, omit)
		}
	}
	return Release{}, fmt.Errorf("no stable Go release %s", v)
}

func (g *Golang) release(r goRelease, v version.Version, omit []Target) (Release, error) {
	wanted, err := targets(g.d, omit)
	if err != nil {
		return Release{}, err
	}
	first, err := version.Parse(firstToolchain)
	if err != nil {
		return Release{}, err
	}
	if v.Compare(first) < 0 {
		return Release{}, fmt.Errorf("go%s: verification needs Go %s or later", v, firstToolchain)
	}
	out := Release{Version: v, Files: map[Target]File{}}
	for _, t := range wanted {
		ext := "tar.gz"
		if t.OS == "windows" {
			ext = "zip"
		}
		// we build the name ourselves; only the one upstream scheme is accepted
		name := fmt.Sprintf("go%s.%s-%s.%s", v, t.OS, t.Arch, ext)
		for _, f := range r.Files {
			if f.Filename == name && f.OS == t.OS && f.Arch == t.Arch && f.Kind == "archive" && sha256RE.MatchString(f.SHA256) {
				out.Files[t] = File{Name: name, URL: g.Base + name, digests: []string{f.SHA256},
					module: fmt.Sprintf("golang.org/toolchain@v0.0.1-go%s.%s-%s", v, t.OS, t.Arch)}
			}
		}
		if _, ok := out.Files[t]; !ok {
			return Release{}, fmt.Errorf("go%s: no %s/%s archive in the feed", v, t.OS, t.Arch)
		}
	}
	return out, nil
}

// Fetch implements Source: the feed digest, then a comparison with the module.
func (g *Golang) Fetch(ctx context.Context, f File, dir string) (path string, err error) {
	path = filepath.Join(dir, filepath.Base(f.Name))
	if err := fetch(ctx, g.Client, f.URL, path, f.digests); err != nil {
		return "", err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(path)
			path = ""
		}
	}()
	cache, err := os.MkdirTemp("", "autopackager-modules-")
	if err != nil {
		return path, fmt.Errorf("creating module cache: %w", err)
	}
	defer os.RemoveAll(cache)
	module, err := g.Module(ctx, f.module, cache)
	if err != nil {
		return path, err
	}
	if err := verifyContent(path, module); err != nil {
		return path, fmt.Errorf("%s: %w", f.Name, err)
	}
	return path, nil
}

// goModDownload relies on the go command to check the module against sum.golang.org,
// so every setting that could switch that off is overridden.
func goModDownload(ctx context.Context, module, cache string) (string, error) {
	cmd := exec.CommandContext(ctx, "go", "mod", "download", "-json", module)
	cmd.Dir = cache
	cmd.Env = append(os.Environ(), "GOMODCACHE="+cache, "GOFLAGS=-modcacherw", "GOWORK=off", "GOENV=off",
		"GOTOOLCHAIN=local", "GOPROXY=https://proxy.golang.org", "GOSUMDB=sum.golang.org",
		"GONOSUMDB=", "GONOSUMCHECK=", "GOPRIVATE=", "GOINSECURE=")
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("go mod download %s: %w: %s", module, err, out)
	}
	var m struct{ Dir string }
	if err := json.Unmarshal(out, &m); err != nil || m.Dir == "" {
		return "", fmt.Errorf("go mod download %s: unexpected output %q", module, out)
	}
	return m.Dir, nil
}
