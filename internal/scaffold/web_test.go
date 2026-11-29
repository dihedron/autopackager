package scaffold

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dihedron/autopackager/internal/descriptor"
	"github.com/dihedron/autopackager/internal/source"
)

// site serves directory listings: a path ending in "/" lists the links of its entry,
// every other listed file exists and is empty.
func site(t *testing.T, pages map[string][]string) *httptest.Server {
	t.Helper()
	var s *httptest.Server
	s = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if links, ok := pages[r.URL.Path]; ok {
			for _, l := range links {
				_, _ = w.Write([]byte(`<a href="` + strings.ReplaceAll(l, "SERVER", s.URL) + `">x</a>` + "\n"))
			}
			return
		}
		dir, name := r.URL.Path[:strings.LastIndex(r.URL.Path, "/")+1], r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		for _, l := range pages[dir] {
			if l == name || strings.HasSuffix(l, "/"+name) {
				return
			}
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(s.Close)
	return s
}

// SPEC-004 AC4
func TestWebInit(t *testing.T) {
	cases := map[string]struct {
		pages   map[string][]string
		want    []string // lines of the descriptor, quotes removed; S is the server
		without []string
		version string
		key     bool
	}{
		"folders": {
			pages: map[string][]string{
				"/d/": {"?C=N;O=D", "../", "tool-1.2.0/", "tool-1.10.0/", "tool-2.0.0-rc1/", "KEYS"},
				"/d/tool-1.10.0/": {
					"tool-1.10.0-linux-x86_64.tar.gz", "tool-1.10.0-linux-x86_64.tar.gz.asc", "tool-1.10.0-linux-x86_64.tar.gz.sha512",
					"tool-1.10.0-linux-aarch64.tar.gz", "tool-1.10.0-linux-aarch64.tar.gz.asc", "tool-1.10.0-linux-aarch64.tar.gz.sha512",
					"tool-1.10.0-windows-x86_64.zip", "tool-1.10.0-windows-x86_64.zip.asc", "tool-1.10.0-windows-x86_64.zip.sha512",
					"tool-1.10.0-windows-aarch64.zip", "tool-1.10.0-windows-aarch64.zip.asc", "tool-1.10.0-windows-aarch64.zip.sha512",
				},
			},
			want: []string{
				`version: href=\\x22`, "index: S/d/\n",
				"linux: S/d/tool-{version}/tool-{version}-linux-{arch}.tar.gz\n",
				"windows: S/d/tool-{version}/tool-{version}-windows-{arch}.zip\n",
				"url: {url}.asc\n", "key: upstream.asc\n", "url: {url}.sha512\n",
				"upstream: { linux: aarch64",
			},
			without: []string{"series:"},
			version: "1.10.0", key: true,
		},
		"signed list": {
			pages: map[string][]string{
				"/tf/": {"/tf/1.17.1/", "/tf/1.17.2/"},
				"/tf/1.17.2/": {
					"SERVER/tf/1.17.2/tf_1.17.2_SHA256SUMS", "SERVER/tf/1.17.2/tf_1.17.2_SHA256SUMS.sig",
					"SERVER/tf/1.17.2/tf_1.17.2_linux_amd64.zip", "SERVER/tf/1.17.2/tf_1.17.2_linux_arm64.zip",
				},
			},
			want: []string{
				"linux: S/tf/{version}/tf_{version}_linux_{arch}.zip\n",
				"url: S/tf/{version}/tf_{version}_SHA256SUMS\n",
				"signature: S/tf/{version}/tf_{version}_SHA256SUMS.sig\n", "key: upstream.asc\n",
			},
			without: []string{"windows:", "type: signature"},
			version: "1.17.2", key: true,
		},
		"two levels": {
			pages: map[string][]string{
				"/files/": {"v3.10/", "v4.4/", "v4.5/"},
				"/files/v4.5/": {
					"cmake-4.5.0-linux-x86_64.tar.gz", "cmake-4.5.1-linux-x86_64.tar.gz", "cmake-4.5.1-linux-aarch64.tar.gz",
					"cmake-4.5.2-rc1-linux-x86_64.tar.gz", "cmake-4.5.0-SHA-256.txt", "cmake-4.5.1-SHA-256.txt",
				},
			},
			want: []string{
				"series: href=", "(?P<series>", "folder: S/files/v{series}/\n", "(?P<version>",
				"linux: S/files/v{major}.{minor}/cmake-{version}-linux-{arch}.tar.gz\n",
				"url: S/files/v{major}.{minor}/cmake-{version}-SHA-256.txt\n",
			},
			without: []string{"key:", "signature"},
			version: "4.5.1",
		},
		"flat": {
			pages: map[string][]string{"/hello/": {
				"hello-2.12.2.tar.gz", "hello-2.12.2.tar.gz.sig", "hello-2.12.3.tar.gz", "hello-2.12.3.tar.gz.sig"}},
			want: []string{
				"linux: S/hello/hello-{version}.tar.gz\n", "url: {url}.sig\n",
				"upstream: { linux: amd64 }",
			},
			without: []string{"checksums-file"},
			version: "2.12.3", key: true,
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			s := site(t, c.pages)
			var index string
			for path := range c.pages {
				if index == "" || len(path) < len(index) {
					index = path
				}
			}
			o := options(t, "autopackager-tool")
			o.Upstream, o.Client = "web:"+s.URL+index, s.Client()
			var out strings.Builder
			o.Out = &out
			if _, err := Run(context.Background(), o); err != nil {
				t.Fatal(err)
			}
			text := read(t, filepath.Join(o.Dir, "autopackage.yaml"))
			plain := strings.ReplaceAll(strings.ReplaceAll(text, `\"`, `\\x22`), `"`, "")
			for _, w := range c.want {
				if !strings.Contains(plain, strings.ReplaceAll(w, "S/", s.URL+"/")) {
					t.Errorf("descriptor lacks %q:\n%s", w, text)
				}
			}
			for _, w := range c.without {
				if strings.Contains(plain, w) {
					t.Errorf("descriptor holds %q:\n%s", w, text)
				}
			}
			if strings.Contains(out.String(), "fingerprint") != c.key {
				t.Error("key advice:", out.String())
			}
			filled := text
			for _, p := range descriptor.Placeholders {
				filled = strings.ReplaceAll(filled, p, valid[p])
			}
			d, err := descriptor.Parse([]byte(filled))
			if err != nil {
				t.Fatal(err, text)
			}
			// the generated patterns and addresses find the release on the same pages
			web := source.NewWeb(d, o.Dir)
			web.Client = s.Client()
			r, err := web.Latest(context.Background())
			wantVersion := c.version
			if err != nil || r.Version.String() != wantVersion {
				t.Errorf("latest: %v %v, want %s\n%s", r.Version, err, wantVersion, text)
			}
		})
	}
}

// An unreadable page leaves placeholders; nothing is guessed.
func TestWebInitOffline(t *testing.T) {
	s := site(t, nil)
	o := options(t, "autopackager-tool")
	o.Upstream, o.Client = "web:"+s.URL+"/missing/", s.Client()
	r, err := Run(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"<version pattern>", "<linux address>", "<checksums address>", "<executable path>"} {
		if !slices.Contains(r.Placeholders, p) {
			t.Errorf("%s not reported in %v", p, r.Placeholders)
		}
	}
	if _, err := os.Stat(filepath.Join(o.Dir, "upstream.asc")); err == nil {
		t.Error("init wrote a key")
	}
}

// Interactively the guesses are the defaults.
func TestWebInitInteractive(t *testing.T) {
	s := site(t, map[string][]string{"/hello/": {"hello-2.12.3.tar.gz", "hello-2.12.3.tar.gz.sig"}})
	o := options(t, "autopackager-hello")
	o.Upstream, o.Client = "web:"+s.URL+"/hello/", s.Client()
	interactive(&o, map[string][]string{
		"Signature address": {"nonsense", "{url}.sig"}, "Upstream key file": {"../x", "gnu.gpg"},
		"Checksums file address": {"{url}.sha256"}, "Write these files?": {"y"},
		"Description": {"d"}, "Vendor": {"v"}, "License:": {"MIT"}, "License [": {"MIT"}, "Executable inside": {"bin/hello"},
		"License file": {"none"},
	})
	if _, err := Run(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(read(t, filepath.Join(o.Dir, "autopackage.yaml")), `"`, "")
	for _, want := range []string{"url: {url}.sig\n", "key: gnu.gpg\n", "url: {url}.sha256\n"} {
		if !strings.Contains(text, want) {
			t.Errorf("descriptor lacks %q:\n%s", want, text)
		}
	}
}
