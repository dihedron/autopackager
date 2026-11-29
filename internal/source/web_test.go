package source

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha512"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/armor"
	"github.com/ProtonMail/go-crypto/openpgp/packet"

	"github.com/dihedron/autopackager/internal/descriptor"
)

// webServer serves files whose Last-Modified is two days old unless said otherwise;
// an empty date leaves the header out.
type webServer struct {
	*httptest.Server
	files    map[string][]byte
	modified map[string]string
	broken   string // path answering 500
	absent   int    // status of a missing file; 404 if unset
}

func newWebServer(t *testing.T) *webServer {
	w := &webServer{files: map[string][]byte{}, modified: map[string]string{}}
	w.Server = httptest.NewTLSServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.URL.Path == w.broken {
			http.Error(rw, "broken", http.StatusInternalServerError)
			return
		}
		b, ok := w.files[r.URL.Path]
		if !ok {
			rw.WriteHeader(cmp.Or(w.absent, http.StatusNotFound))
			return
		}
		date, set := w.modified[r.URL.Path]
		if !set {
			date = now.Add(-48 * time.Hour).Format(http.TimeFormat)
		}
		if date != "" {
			rw.Header().Set("Last-Modified", date)
		}
		if r.Method != http.MethodHead {
			_, _ = rw.Write(b)
		}
	}))
	t.Cleanup(w.Close)
	return w
}

func (w *webServer) release(v string, content []byte) {
	base := "/zk/zookeeper-" + v + "/zk-" + v + "-x86_64.tar.gz"
	w.files[base] = content
	h := sha512.Sum512(content)
	w.files[base+".sha512"] = []byte(hex.EncodeToString(h[:]) + "  zk-" + v + "-x86_64.tar.gz\n")
}

func (w *webServer) index(path string, entries ...string) {
	var b strings.Builder
	for _, e := range entries {
		b.WriteString(`<a href="` + e + `">` + e + "</a>\n")
	}
	w.files[path] = []byte(b.String())
}

// source reads a descriptor for the server; extra is added to the upstream section.
func (w *webServer) source(t *testing.T, dir, verify, extra string) *Web {
	t.Helper()
	text := `apiVersion: autopackager/v1
upstream:
  type: web
  index: ` + w.URL + `/zk/
  version: 'href="zookeeper-(?P<version>[^"]+)/"'
  url: { linux: "` + w.URL + `/zk/zookeeper-{version}/zk-{version}-{arch}.tar.gz" }
` + extra + `  verify:
` + verify + `
architectures:
  amd64: { upstream: { linux: x86_64 }, name: x86-64 }
release: { tag: "v{version}", asset: "zk-{arch_name}-{version}", formats: [deb] }
package: { name: zk, maintainer: "A <a@example.org>", contents: [ { src: "upstream:zk", dst: /usr/bin/zk } ] }
test: { command: [zk] }
`
	d, err := descriptor.Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	s := NewWeb(d, dir)
	s.Client, s.Now = w.Client(), func() time.Time { return now }
	return s
}

const checksums = `    - { type: checksums-file, url: "{url}.sha512" }`

var linux = Target{"linux", "amd64"}

func TestWebLatest(t *testing.T) {
	w := newWebServer(t)
	w.release("3.8.8", []byte("old"))
	w.release("3.9.7", []byte("current"))
	w.release("3.10.0", []byte("young"))
	w.modified["/zk/zookeeper-3.10.0/zk-3.10.0-x86_64.tar.gz.sha512"] = now.Add(-time.Hour).Format(http.TimeFormat)
	// 4.0.0 holds no files yet; the others are not versions
	w.index("/zk/", "zookeeper-3.8.8/", "zookeeper-3.10.0/", "zookeeper-4.0.0/", "zookeeper-3.9.7/",
		"zookeeper-9.0.0-rc1/", "zookeeper-../../etc/", "zookeeper-$(id)/", "zookeeper-3.9.7/")
	latest := func(extra string) (Release, error) {
		return w.source(t, ".", checksums, extra).Latest(context.Background())
	}
	for extra, want := range map[string]string{"": "3.10.0", "  minAge: 24h\n": "3.9.7"} {
		r, err := latest(extra)
		if err != nil || r.Version.String() != want || r.Files[linux].Name != "zk-"+want+"-x86_64.tar.gz" {
			t.Errorf("%q: got %v %v, want %s", extra, r.Version, err, want)
		}
	}
	// a file without a date cannot be aged
	w.modified["/zk/zookeeper-3.10.0/zk-3.10.0-x86_64.tar.gz"] = ""
	if _, err := latest("  minAge: 24h\n"); err == nil || !strings.Contains(err.Error(), "Last-Modified") {
		t.Error("missing date:", err)
	}
	// only a missing file skips a version
	w.broken = "/zk/zookeeper-4.0.0/zk-4.0.0-x86_64.tar.gz"
	if _, err := latest(""); err == nil || !strings.Contains(err.Error(), "500") {
		t.Error("server error:", err)
	}
	w.broken = ""
	if _, err := latest("  minAge: 72h\n"); err == nil {
		t.Error("nothing old enough, yet no error")
	}
	// no more than ten versions are tried
	var many []string
	for i := range 11 {
		many = append(many, "zookeeper-5."+string(rune('0'+i%10))+"."+string(rune('0'+i/10))+"/")
	}
	w.index("/zk/", append(many, "zookeeper-3.9.7/")...)
	if _, err := latest(""); err == nil {
		t.Error("more than ten versions tried")
	}
	w.index("/zk/", "other/")
	if _, err := latest(""); err == nil {
		t.Error("empty index accepted")
	}
}

// S3 and CloudFront answer 403 for a file that is not there.
func TestWebForbiddenIsMissing(t *testing.T) {
	w := newWebServer(t)
	w.absent = http.StatusForbidden
	w.release("3.9.7", []byte("current"))
	w.index("/zk/", "zookeeper-3.9.7/", "zookeeper-3.10.0/")
	s := w.source(t, ".", checksums, "")
	if r, err := s.Latest(context.Background()); err != nil || r.Version.String() != "3.9.7" {
		t.Fatal(r.Version, err)
	}
	w.index("/zk/", "zookeeper-3.10.0/")
	if _, err := s.Latest(context.Background()); err == nil {
		t.Error("everything forbidden, yet no error")
	}
}

func TestWebSeries(t *testing.T) {
	w := newWebServer(t)
	w.release("3.9.7", []byte("current"))
	w.index("/series/", "v3.9/", "v3.10/", "v3.8/")
	w.index("/series/v3.10/", "zookeeper-3.10.0-rc1/")
	w.index("/series/v3.9/", "zookeeper-3.9.0/", "zookeeper-3.9.7/")
	s := w.source(t, ".", checksums, "  series: 'href=\"v(?P<series>[^\"]+)/\"'\n  folder: "+w.URL+"/series/v{series}/\n")
	s.d.Upstream.Index = w.URL + "/series/"
	r, err := s.Latest(context.Background())
	if err != nil || r.Version.String() != "3.9.7" {
		t.Fatal(r.Version, err)
	}
}

func TestWebVersion(t *testing.T) {
	w := newWebServer(t) // no index: old versions are not listed any more
	w.release("3.8.8", []byte("old"))
	s := w.source(t, ".", checksums, "  minAge: 8760h\n")
	r, err := s.Version(context.Background(), ver(t, "3.8.8"))
	if err != nil || r.Files[linux].URL != w.URL+"/zk/zookeeper-3.8.8/zk-3.8.8-x86_64.tar.gz" {
		t.Fatal(r, err)
	}
	if _, err := s.Version(context.Background(), ver(t, "3.8.9")); err == nil {
		t.Error("missing version accepted")
	}
	if _, err := s.Version(context.Background(), ver(t, "3.8.8"), linux); err == nil {
		t.Error("everything omitted")
	}
}

type signer struct {
	entity *openpgp.Entity
	config *packet.Config
}

func newSigner(t *testing.T, created time.Time, lifetime uint32) signer {
	t.Helper()
	c := &packet.Config{Algorithm: packet.PubKeyAlgoEdDSA, KeyLifetimeSecs: lifetime}
	if !created.IsZero() {
		c.Time = func() time.Time { return created }
	}
	e, err := openpgp.NewEntity("upstream", "", "u@example.org", c)
	if err != nil {
		t.Fatal(err)
	}
	return signer{e, c}
}

func (s signer) sign(t *testing.T, content []byte, armored bool) []byte {
	t.Helper()
	sign := openpgp.DetachSign
	if armored {
		sign = openpgp.ArmoredDetachSign
	}
	var b bytes.Buffer
	if err := sign(&b, s.entity, bytes.NewReader(content), s.config); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func (s signer) public(t *testing.T, armored bool) []byte {
	t.Helper()
	var b bytes.Buffer
	if !armored {
		if err := s.entity.Serialize(&b); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	a, err := armor.Encode(&b, openpgp.PublicKeyType, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.entity.Serialize(a); err != nil {
		t.Fatal(err)
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestWebFetch(t *testing.T) {
	good, other := newSigner(t, time.Time{}, 0), newSigner(t, time.Time{}, 0)
	expired := newSigner(t, time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC), 3600)
	content := []byte("archive")
	const (
		signature = `    - { type: signature, url: "{url}.asc", key: upstream.asc }`
		file      = "/zk/zookeeper-1.0/zk-1.0-x86_64.tar.gz"
	)
	list := []byte(strings.Repeat("0", 64) + "  other\n" + sum(content) + "  ./zookeeper-1.0/zk-1.0-x86_64.tar.gz\n")
	signedList := func(w *webServer) string {
		return `    - { type: checksums-file, url: "` + w.URL + `/zk/SUMS", signature: "` + w.URL + `/zk/SUMS.sig", key: upstream.asc }`
	}
	both := append(append(other.public(t, true), "\ncomment between blocks\n"...), good.public(t, true)...)
	for name, c := range map[string]struct {
		verify string // empty: the signed checksums list
		keys   []byte
		change func(w *webServer, dir string)
		want   string // error; empty: success
	}{
		"armored signature":      {verify: signature, keys: good.public(t, true)},
		"binary signature":       {verify: signature, keys: good.public(t, false), change: func(w *webServer, _ string) { w.files[file+".asc"] = good.sign(t, content, false) }},
		"several key blocks":     {verify: signature, keys: both},
		"signature and checksum": {verify: signature + "\n" + checksums, keys: good.public(t, true)},
		"signed list":            {keys: good.public(t, true)},
		"tampered download":      {verify: signature, keys: good.public(t, true), change: func(w *webServer, _ string) { w.files[file] = []byte("evil") }, want: "signature"},
		"foreign key":            {verify: signature, keys: other.public(t, true), want: "signature"},
		"expired key":            {verify: signature, keys: expired.public(t, true), change: func(w *webServer, _ string) { w.files[file+".asc"] = expired.sign(t, content, true) }, want: "expired"},
		"wrong digest":           {verify: checksums, change: func(w *webServer, _ string) { w.files[file] = []byte("evil") }, want: "mismatch"},
		"list signed by others":  {keys: other.public(t, true), want: "signature"},
		"list altered":           {keys: good.public(t, true), change: func(w *webServer, _ string) { w.files["/zk/SUMS"] = append(list, '\n') }, want: "signature"},
		"no key file":            {verify: signature, want: "upstream.asc"},
		"not a key":              {verify: signature, keys: []byte("hello"), want: "upstream.asc"},
		"linked key file": {verify: signature, change: func(_ *webServer, dir string) {
			outside := filepath.Join(t.TempDir(), "k")
			if err := os.WriteFile(outside, good.public(t, true), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, filepath.Join(dir, "upstream.asc")); err != nil {
				t.Fatal(err)
			}
		}, want: "upstream.asc"},
	} {
		t.Run(name, func(t *testing.T) {
			w, repo, out := newWebServer(t), t.TempDir(), t.TempDir()
			w.release("1.0", content)
			w.files[file+".asc"] = good.sign(t, content, true)
			w.files["/zk/SUMS"] = list
			w.files["/zk/SUMS.sig"] = good.sign(t, list, false)
			if c.keys != nil {
				if err := os.WriteFile(filepath.Join(repo, "upstream.asc"), c.keys, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if c.change != nil {
				c.change(w, repo)
			}
			verify := c.verify
			if verify == "" {
				verify = signedList(w)
			}
			s := w.source(t, repo, verify, "")
			r, err := s.Version(context.Background(), ver(t, "1.0"))
			if err != nil {
				t.Fatal(err)
			}
			path, err := s.Fetch(context.Background(), r.Files[linux], out)
			if c.want == "" {
				if got, rerr := os.ReadFile(path); err != nil || rerr != nil || !bytes.Equal(got, content) {
					t.Fatal(err, rerr)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("got %v, want an error mentioning %q", err, c.want)
			}
			if left, _ := os.ReadDir(out); len(left) != 0 {
				t.Errorf("%d files left", len(left))
			}
		})
	}
}

func TestChecksumLayouts(t *testing.T) {
	d256, d512 := sum([]byte("a")), strings.Repeat("ab", 64)
	for list, want := range map[string]string{
		d256 + "\n":                   d256,
		strings.ToUpper(d512) + "\n":  d512,
		d256 + "  f\n":                d256,
		d512 + " *f\n":                d512,
		d256 + "  ./f\n":              d256,
		d256 + "  sub/f\n":            d256,
		d256 + "  g\n":                "",
		d256 + "\n" + d256 + "\n":     "",
		"f: ABCD EF01\n   2345\n":     "",
		d256[:40] + "  f\n":           "",
		"<html>" + d256 + "</html>\n": "",
	} {
		got, err := checksum([]byte(list), "f", "sub/f")
		if got != want || (err == nil) != (want != "") {
			t.Errorf("%q: got %q %v", list, got, err)
		}
	}
}

func FuzzVersions(f *testing.F) {
	f.Add([]byte(`href="zookeeper-3.9.7/"`))
	re := regexp.MustCompile(`href="zookeeper-(?P<version>[^"]*)/"`)
	f.Fuzz(func(t *testing.T, page []byte) {
		for _, v := range versions(re, page) {
			if strings.Trim(v.String(), "0123456789.") != "" {
				t.Fatalf("version %q", v)
			}
		}
	})
}

func FuzzChecksum(f *testing.F) {
	f.Add([]byte(sum(nil)+"  f\n"), "f")
	f.Fuzz(func(t *testing.T, list []byte, name string) {
		if d, err := checksum(list, name); err == nil && !digestRE.MatchString(d) {
			t.Fatalf("digest %q", d)
		}
	})
}

func FuzzKeys(f *testing.F) {
	f.Add([]byte("-----BEGIN PGP PUBLIC KEY BLOCK-----\n\nAAAA\n-----END PGP PUBLIC KEY BLOCK-----\n"))
	f.Add([]byte{0x99, 0x01, 0x0d})
	f.Fuzz(func(t *testing.T, b []byte) {
		if ring, err := parseKeys(b); err == nil && len(ring) == 0 {
			t.Fatal("no key and no error")
		}
	})
}
