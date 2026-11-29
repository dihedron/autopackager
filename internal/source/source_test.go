package source

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dihedron/autopackager/internal/descriptor"
	"github.com/dihedron/autopackager/internal/version"
)

var now = time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)

func load(t *testing.T, name string) *descriptor.Descriptor {
	t.Helper()
	b, err := os.ReadFile("../descriptor/testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	d, err := descriptor.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func ver(t *testing.T, s string) version.Version {
	t.Helper()
	v, err := version.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func sum(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

// serve returns a TLS server for the files; the map may be filled afterwards.
func serve(t *testing.T, files map[string][]byte) *httptest.Server {
	t.Helper()
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/plain" {
			http.Redirect(w, r, "http://example.invalid/x", http.StatusFound)
			return
		}
		b, ok := files[r.URL.RequestURI()]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(b)
	}))
	t.Cleanup(s.Close)
	return s
}

// fakeGitHub publishes gitleaks releases whose assets live on a test server.
type fakeGitHub struct {
	t        *testing.T
	server   *httptest.Server
	files    map[string][]byte
	releases []map[string]any
}

func newFakeGitHub(t *testing.T) *fakeGitHub {
	files := map[string][]byte{}
	return &fakeGitHub{t: t, files: files, server: serve(t, files)}
}

func (f *fakeGitHub) add(v string, age time.Duration, draft, pre bool) map[string]any {
	var assets []map[string]any
	var checksums strings.Builder
	path := "/gitleaks/gitleaks/releases/download/v" + v + "/"
	asset := func(name string, content []byte) {
		f.files[path+name] = content
		assets = append(assets, map[string]any{"name": name, "digest": "sha256:" + sum(content),
			"browser_download_url": f.server.URL + path + name})
	}
	for _, n := range []string{"linux_x64.tar.gz", "linux_arm64.tar.gz", "windows_x64.zip", "windows_arm64.zip"} {
		name := "gitleaks_" + v + "_" + n
		asset(name, []byte("content of "+name))
		checksums.WriteString(sum([]byte("content of "+name)) + "  " + name + "\n")
	}
	asset("gitleaks_"+v+"_checksums.txt", []byte(checksums.String()))
	r := map[string]any{"tag_name": "v" + v, "draft": draft, "prerelease": pre,
		"published_at": now.Add(-age).Format(time.RFC3339), "assets": assets}
	f.releases = append(f.releases, r)
	return r
}

func (f *fakeGitHub) source() *GitHub {
	g := NewGitHub(load(f.t, "gitleaks.yaml"))
	g.Client = f.server.Client()
	g.DownloadBase = f.server.URL + "/"
	g.Now = func() time.Time { return now }
	g.API = func(_ context.Context, path string) ([]byte, error) {
		if tag, ok := strings.CutPrefix(path, "repos/gitleaks/gitleaks/releases/tags/"); ok {
			for _, r := range f.releases {
				if r["tag_name"] == tag {
					return json.Marshal(r)
				}
			}
			return nil, errors.New("HTTP 404")
		}
		if path != "repos/gitleaks/gitleaks/releases?per_page=100" {
			return nil, errors.New("unexpected path " + path)
		}
		return json.Marshal(f.releases)
	}
	return g
}

// AC2
func TestGitHubLatest(t *testing.T) {
	f := newFakeGitHub(t)
	f.add("8.9.0", 900*time.Hour, false, false)
	f.add("8.30.1", 25*time.Hour, false, false)
	f.add("8.31.0", 23*time.Hour, false, false)     // too young
	f.add("8.32.0", 100*time.Hour, true, false)     // draft
	f.add("8.33.0", 100*time.Hour, false, true)     // pre-release
	f.add("9.0.0-rc1", 100*time.Hour, false, false) // not a version
	r, err := f.source().Latest(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if r.Version.String() != "8.30.1" || len(r.Files) != 4 {
		t.Fatalf("got %s with %d files", r.Version, len(r.Files))
	}
	if got := r.Files[Target{"windows", "amd64"}].Name; got != "gitleaks_8.30.1_windows_x64.zip" {
		t.Errorf("windows file = %q", got)
	}
}

// AC10
func TestGitHubVersion(t *testing.T) {
	f := newFakeGitHub(t)
	f.add("8.29.0", time.Hour, false, false) // minAge does not apply
	f.add("8.30.1", 900*time.Hour, false, false)
	f.add("8.32.0", 100*time.Hour, true, false)
	f.add("8.33.0", 100*time.Hour, false, true)
	r, err := f.source().Version(context.Background(), ver(t, "8.29.0"))
	if err != nil || r.Version.String() != "8.29.0" {
		t.Fatal(r.Version, err)
	}
	for _, v := range []string{"1.0.0", "8.32.0", "8.33.0"} {
		if _, err := f.source().Version(context.Background(), ver(t, v)); err == nil {
			t.Errorf("%s accepted", v)
		}
	}
}

// AC2, T3, T13
func TestGitHubBadRelease(t *testing.T) {
	assets := func(r map[string]any) []map[string]any { return r["assets"].([]map[string]any) }
	for name, spoil := range map[string]func(map[string]any){
		"missing asset":     func(r map[string]any) { r["assets"] = assets(r)[1:] },
		"missing checksums": func(r map[string]any) { r["assets"] = assets(r)[:4] },
		"missing digest":    func(r map[string]any) { delete(assets(r)[0], "digest") },
		"short digest":      func(r map[string]any) { assets(r)[0]["digest"] = "sha256:abc" },
		"foreign url":       func(r map[string]any) { assets(r)[0]["browser_download_url"] = "https://evil.invalid/x" },
	} {
		f := newFakeGitHub(t)
		spoil(f.add("8.30.1", 900*time.Hour, false, false))
		if _, err := f.source().Latest(context.Background()); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := newFakeGitHub(t).source().Latest(context.Background()); err == nil {
		t.Error("no release accepted")
	}
}

// AC5
func TestGitHubFetch(t *testing.T) {
	ctx := context.Background()
	target := Target{"linux", "amd64"}
	const path = "/gitleaks/gitleaks/releases/download/v8.30.1/gitleaks_8.30.1_"
	fetch := func(spoil func(*fakeGitHub, map[string]any)) (string, string, error) {
		f := newFakeGitHub(t)
		r := f.add("8.30.1", 900*time.Hour, false, false)
		spoil(f, r)
		s := f.source()
		rel, err := s.Latest(ctx)
		if err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		p, err := s.Fetch(ctx, rel.Files[target], dir)
		return p, dir, err
	}
	p, _, err := fetch(func(*fakeGitHub, map[string]any) {})
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != "content of gitleaks_8.30.1_linux_x64.tar.gz" {
		t.Errorf("content %q", b)
	}
	for name, spoil := range map[string]func(*fakeGitHub, map[string]any){
		"tampered file":    func(f *fakeGitHub, _ map[string]any) { f.files[path+"linux_x64.tar.gz"] = []byte("evil") },
		"no checksum line": func(f *fakeGitHub, _ map[string]any) { f.files[path+"checksums.txt"] = []byte("") },
		"wrong checksum line": func(f *fakeGitHub, _ map[string]any) {
			f.files[path+"checksums.txt"] = []byte(sum([]byte("x")) + "  gitleaks_8.30.1_linux_x64.tar.gz\n")
		},
		"wrong api digest": func(_ *fakeGitHub, r map[string]any) {
			r["assets"].([]map[string]any)[0]["digest"] = "sha256:" + sum([]byte("x"))
		},
		"not found": func(f *fakeGitHub, _ map[string]any) { delete(f.files, path+"linux_x64.tar.gz") },
	} {
		_, dir, err := fetch(spoil)
		if err == nil {
			t.Errorf("%s: accepted", name)
		}
		if left, _ := filepath.Glob(dir + "/*"); len(left) != 0 {
			t.Errorf("%s: left %v behind", name, left)
		}
	}
}

// T13
func TestDownloadRefusesPlainRedirect(t *testing.T) {
	s := serve(t, nil)
	_, err := download(context.Background(), s.Client(), s.URL+"/plain", filepath.Join(t.TempDir(), "f"))
	if err == nil || !strings.Contains(err.Error(), "HTTPS") {
		t.Fatalf("err = %v", err)
	}
}

type entry struct {
	name, content string
	link          bool
}

func good() []entry {
	return []entry{{name: "go/bin/go", content: "BIN"}, {name: "go/src/a.go", content: "A"},
		{name: "go/src/go.mod", content: "M"}, {name: "go/test/x.go", content: "only in archive"}}
}

func mkTarGz(t *testing.T, es []entry) []byte {
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	w := tar.NewWriter(gz)
	for _, e := range es {
		h := &tar.Header{Name: e.name, Mode: 0o644, Size: int64(len(e.content)), Typeflag: tar.TypeReg}
		if e.link {
			h.Typeflag, h.Linkname, h.Size = tar.TypeSymlink, e.content, 0
		}
		if err := w.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if !e.link {
			_, _ = w.Write([]byte(e.content))
		}
	}
	_ = w.Close()
	_ = gz.Close()
	return b.Bytes()
}

func mkZip(t *testing.T, es []entry) []byte {
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, e := range es {
		h := &zip.FileHeader{Name: e.name}
		h.SetMode(0o644)
		if e.link {
			h.SetMode(os.ModeSymlink | 0o777)
		}
		f, err := w.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.Write([]byte(e.content))
	}
	_ = w.Close()
	return b.Bytes()
}

func mkModule(t *testing.T) string {
	d := t.TempDir()
	for n, c := range map[string]string{"bin/go": "BIN", "src/a.go": "A", "src/_go.mod": "M"} {
		p := filepath.Join(d, n)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

// AC5
func TestVerifyContent(t *testing.T) {
	with := func(e ...entry) []entry { return append(good(), e...) }
	replace := func(i int, content string) []entry { es := good(); es[i].content = content; return es }
	cases := map[string][]entry{
		"flipped byte":        replace(0, "BIX"),
		"module file missing": good()[1:],
		"extra bin file":      with(entry{name: "go/bin/evil", content: "E"}),
		"extra pkg file":      with(entry{name: "go/pkg/evil", content: "E"}),
		"extra source file":   with(entry{name: "go/src/fmt/evil.go", content: "E"}),
		"extra top file":      with(entry{name: "go/evil", content: "E"}),
		"look-alike folder":   with(entry{name: "go/testing/evil", content: "E"}),
		"go.mod changed":      replace(2, "X"),
		"extra symlink":       with(entry{name: "go/bin/evil", content: "/bin/sh", link: true}),
		"duplicate entry":     with(entry{name: "go/src/a.go", content: "evil"}),
		"unclean path":        with(entry{name: "go/src/../bin/evil", content: "E"}),
		"outside go/":         with(entry{name: "etc/passwd", content: "E"}),
	}
	module := mkModule(t)
	for _, format := range []struct {
		ext string
		mk  func(*testing.T, []entry) []byte
	}{{".tar.gz", mkTarGz}, {".zip", mkZip}} {
		check := func(es []entry) error {
			p := filepath.Join(t.TempDir(), "go"+format.ext)
			if err := os.WriteFile(p, format.mk(t, es), 0o600); err != nil {
				t.Fatal(err)
			}
			return verifyContent(p, module)
		}
		if err := check(good()); err != nil {
			t.Fatalf("%s: good archive rejected: %v", format.ext, err)
		}
		for name, es := range cases {
			if err := check(es); err == nil {
				t.Errorf("%s %s: accepted", format.ext, name)
			}
		}
		if err := verifyContent(filepath.Join(t.TempDir(), "missing"+format.ext), module); err == nil {
			t.Error("missing archive accepted")
		}
	}
}

func goFeed(t *testing.T, versions map[string]bool, archive []byte) []byte {
	var feed []map[string]any
	for v, stable := range versions {
		var files []map[string]any
		for _, arch := range []string{"amd64", "arm64"} {
			files = append(files, map[string]any{"filename": v + ".linux-" + arch + ".tar.gz", "os": "linux",
				"arch": arch, "kind": "archive", "sha256": sum(archive)})
		}
		feed = append(feed, map[string]any{"version": v, "stable": stable, "files": files})
	}
	b, err := json.Marshal(feed)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// AC2, AC5, AC10
func TestGolang(t *testing.T) {
	ctx := context.Background()
	archive := mkTarGz(t, good())
	files := map[string][]byte{
		"/dl/?mode=json": goFeed(t, map[string]bool{"go1.27.4": true, "go1.26.11": true, "go1.28rc1": false}, archive),
		"/dl/?mode=json&include=all": goFeed(t, map[string]bool{"go1.27.4": true, "go1.26.11": true,
			"go1.20.1": true, "go1.28rc1": false}, archive),
		"/dl/go1.26.11.linux-amd64.tar.gz": archive,
	}
	server := serve(t, files)
	g := NewGolang(load(t, "golang.yaml"))
	g.Client, g.Base = server.Client(), server.URL+"/dl/"
	module, asked := mkModule(t), ""
	g.Module = func(_ context.Context, m, _ string) (string, error) { asked = m; return module, nil }

	latest, err := g.Latest(ctx)
	if err != nil || latest.Version.String() != "1.27.4" || len(latest.Files) != 2 {
		t.Fatal(latest, err)
	}
	old, err := g.Version(ctx, ver(t, "1.26.11"))
	if err != nil || old.Version.String() != "1.26.11" {
		t.Fatal(old, err)
	}
	for _, v := range []string{"1.28", "1.99.0", "1.20.1"} { // unstable, unknown, no module to check against
		if _, err := g.Version(ctx, ver(t, v)); err == nil {
			t.Errorf("%s accepted", v)
		}
	}
	f := old.Files[Target{"linux", "amd64"}]
	if _, err := g.Fetch(ctx, f, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if asked != "golang.org/toolchain@v0.0.1-go1.26.11.linux-amd64" {
		t.Errorf("module %q", asked)
	}
	g.Module = func(context.Context, string, string) (string, error) { return "", errors.New("sumdb mismatch") }
	dir := t.TempDir()
	if _, err := g.Fetch(ctx, f, dir); err == nil {
		t.Error("module failure ignored")
	}
	if left, _ := filepath.Glob(dir + "/go*.tar.gz"); len(left) != 0 {
		t.Errorf("left %v behind", left)
	}
	files["/dl/go1.26.11.linux-amd64.tar.gz"] = []byte("evil")
	if _, err := g.Fetch(ctx, f, t.TempDir()); err == nil {
		t.Error("digest mismatch accepted")
	}
	files["/dl/?mode=json"] = bytes.ReplaceAll(files["/dl/?mode=json"], []byte(".linux-arm64.tar.gz"), []byte(".evil"))
	if _, err := g.Latest(ctx); err == nil {
		t.Error("unexpected file name accepted")
	}
}

// the message of gh explains a failure; its exit status does not
func TestGHAPIReportsStderr(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte("#!/bin/sh\necho 'set GH_TOKEN' >&2\nexit 4\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	if _, err := ghAPI(t.Context(), "repos/o/r"); err == nil || !strings.Contains(err.Error(), "set GH_TOKEN") {
		t.Errorf("error %v", err)
	}
}
