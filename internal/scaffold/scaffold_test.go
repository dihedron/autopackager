package scaffold

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/dihedron/autopackager/internal/descriptor"
	"github.com/dihedron/autopackager/internal/source"
	"github.com/dihedron/autopackager/internal/version"
)

const pin = "b2e25bcc5d97f2f09c735e1264e53ac76d5cf322"

var gitleaksAssets = []string{
	"gitleaks_8.30.1_checksums.txt",
	"gitleaks_8.30.1_darwin_arm64.tar.gz",
	"gitleaks_8.30.1_darwin_x64.tar.gz",
	"gitleaks_8.30.1_linux_arm64.tar.gz",
	"gitleaks_8.30.1_linux_armv6.tar.gz",
	"gitleaks_8.30.1_linux_armv7.tar.gz",
	"gitleaks_8.30.1_linux_x32.tar.gz",
	"gitleaks_8.30.1_linux_x64.tar.gz",
	"gitleaks_8.30.1_windows_arm64.zip",
	"gitleaks_8.30.1_windows_armv7.zip",
	"gitleaks_8.30.1_windows_x32.zip",
	"gitleaks_8.30.1_windows_x64.zip",
}

// fakeGH answers the two API calls with the given repository description.
func fakeGH(description string, assets []string) func(context.Context, ...string) ([]byte, error) {
	return func(_ context.Context, args ...string) ([]byte, error) {
		switch args[len(args)-1] {
		case "repos/gitleaks/gitleaks":
			return json.Marshal(map[string]any{"description": description, "homepage": "",
				"html_url": "https://github.com/gitleaks/gitleaks",
				"license":  map[string]any{"spdx_id": "MIT"}, "owner": map[string]any{"login": "gitleaks"}})
		case "repos/gitleaks/gitleaks/releases/latest":
			var list []map[string]any
			for _, a := range assets {
				list = append(list, map[string]any{"name": a, "digest": "sha256:" + strings.Repeat("a", 64)})
			}
			return json.Marshal(map[string]any{"tag_name": "v8.30.1", "assets": list})
		}
		return nil, errors.New("unknown path " + args[len(args)-1])
	}
}

// fakeSource serves a Linux archive holding the given files as executables or text.
type fakeSource struct {
	source.Source
	files map[string]string
}

func (f fakeSource) Version(_ context.Context, v version.Version, _ ...source.Target) (source.Release, error) {
	return source.Release{Version: v, Files: map[source.Target]source.File{
		{OS: "linux", Arch: "amd64"}: {Name: "a.tar.gz"}, {OS: "windows", Arch: "amd64"}: {Name: "a.zip"}}}, nil
}

func (f fakeSource) Fetch(_ context.Context, file source.File, dir string) (string, error) {
	var b bytes.Buffer
	if strings.HasSuffix(file.Name, ".zip") {
		w := zip.NewWriter(&b)
		for name, content := range f.files {
			if content == elf {
				name, content = name+".exe", "MZ binary"
			}
			e, err := w.Create(name)
			if err != nil {
				return "", err
			}
			if _, err := e.Write([]byte(content)); err != nil {
				return "", err
			}
		}
		if err := w.Close(); err != nil {
			return "", err
		}
		path := filepath.Join(dir, file.Name)
		return path, os.WriteFile(path, b.Bytes(), 0o600)
	}
	z := gzip.NewWriter(&b)
	w := tar.NewWriter(z)
	for name, content := range f.files {
		if err := w.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(content)), Typeflag: tar.TypeReg}); err != nil {
			return "", err
		}
		if _, err := w.Write([]byte(content)); err != nil {
			return "", err
		}
	}
	if err := errors.Join(w.Close(), z.Close()); err != nil {
		return "", err
	}
	path := filepath.Join(dir, file.Name)
	return path, os.WriteFile(path, b.Bytes(), 0o600)
}

var elf = "\x7fELF binary"

func options(t *testing.T, dirName string) Options {
	t.Helper()
	dir := filepath.Join(t.TempDir(), dirName)
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return Options{Dir: dir, File: "autopackage.yaml", Pin: pin, PinVersion: "v0.2.0",
		GitName: "Andrea Funtò", GitEmail: "dev@example.com",
		GH: fakeGH("Find secrets", gitleaksAssets),
		Source: func(*descriptor.Descriptor, string) source.Source {
			return fakeSource{files: map[string]string{"gitleaks": elf, "LICENSE": "MIT", "README.md": "r"}}
		},
		Out: &bytes.Buffer{}, Home: "/home/x"}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// generic drops what a fresh descriptor cannot share with the committed one.
func generic(t *testing.T, text string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := yaml.Unmarshal([]byte(text), &m); err != nil {
		t.Fatal(err, text)
	}
	p := m["package"].(map[string]any)
	delete(p, "description")
	delete(p, "maintainer")
	delete(p, "rpm")
	delete(p, "section")
	if msi, ok := p["msi"].(map[string]any); ok {
		delete(msi, "upgrade_code")
	}
	delete(m, "test")
	return m
}

// AC1
func TestGitHubMatchesCommitted(t *testing.T) {
	o := options(t, "autopackager-gitleaks")
	r, err := Run(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Placeholders) != 0 {
		t.Fatal("placeholders", r.Placeholders)
	}
	got := read(t, filepath.Join(o.Dir, "autopackage.yaml"))
	if _, err := descriptor.Parse([]byte(got)); err != nil {
		t.Fatal(err, got)
	}
	want := generic(t, read(t, "../descriptor/testdata/gitleaks.yaml"))
	if g := generic(t, got); !reflect.DeepEqual(g, want) {
		a, _ := yaml.Marshal(g)
		b, _ := yaml.Marshal(want)
		t.Errorf("got:\n%s\nwant:\n%s", a, b)
	}
	w := read(t, filepath.Join(o.Dir, ".github/workflows/package.yml"))
	for _, s := range []string{"dihedron/autopackager/.github/workflows/package.yml@" + pin + " # v0.2.0", "secrets: inherit", "cron:"} {
		if !strings.Contains(w, s) {
			t.Errorf("workflow lacks %q:\n%s", s, w)
		}
	}
	var any map[string]any
	if err := yaml.Unmarshal([]byte(w), &any); err != nil {
		t.Error(err)
	}
}

// AC1
func TestGolangMatchesCommitted(t *testing.T) {
	o := options(t, "autopackager-golang")
	if _, err := Run(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	got := read(t, filepath.Join(o.Dir, "autopackage.yaml"))
	if _, err := descriptor.Parse([]byte(got)); err != nil {
		t.Fatal(err, got)
	}
	g, want := generic(t, got), generic(t, read(t, "../descriptor/testdata/golang.yaml"))
	if !reflect.DeepEqual(g, want) {
		t.Errorf("got %v\nwant %v", g, want)
	}
	if !strings.Contains(read(t, filepath.Join(o.Dir, "etc/google-golang.sh")), "/opt/go/bin") {
		t.Error("profile script missing")
	}
}

// Folders named after the version and the architecture are written as placeholders,
// so the descriptor keeps working for the next release.
func TestVersionedArchiveFolder(t *testing.T) {
	o := options(t, "autopackager-gitleaks")
	o.Source = func(*descriptor.Descriptor, string) source.Source {
		return fakeSource{files: map[string]string{"gitleaks_8.30.1_x64/gitleaks": elf, "gitleaks_8.30.1_x64/LICENSE": "MIT"}}
	}
	r, err := Run(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	got := read(t, filepath.Join(o.Dir, "autopackage.yaml"))
	if _, err := descriptor.Parse([]byte(got)); err != nil || len(r.Placeholders) != 0 {
		t.Fatal(err, r.Placeholders, got)
	}
	for _, want := range []string{
		"upstream:gitleaks_{version}_{arch}/gitleaks\n", "upstream:gitleaks_{version}_{arch}/LICENSE",
		"upstream:gitleaks_{version}_{arch}/gitleaks.exe", "/usr/bin/gitleaks\n", "command: [gitleaks, --version]",
	} {
		if !strings.Contains(strings.ReplaceAll(got, `"`, ""), want) {
			t.Errorf("descriptor lacks %q:\n%s", want, got)
		}
	}
}

// AC2
func TestPlaceholders(t *testing.T) {
	offline := func(context.Context, ...string) ([]byte, error) { return nil, errors.New("offline") }
	cases := map[string]struct {
		change func(*Options)
		want   []string
	}{
		"maintainer": {func(o *Options) { o.GitName, o.GitEmail = "", "" }, []string{"<maintainer name>", "<maintainer email>"}},
		"pin":        {func(o *Options) { o.Pin = "" }, []string{"<autopackager commit SHA>"}},
		"offline": {func(o *Options) { o.GH = offline },
			[]string{"<upstream tag>", "<linux asset>", "<checksums file>", "<description>", "<license>", "<executable path>"}},
		"no verification": {func(o *Options) {
			o.GH = func(ctx context.Context, args ...string) ([]byte, error) {
				b, err := fakeGH("d", []string{"gitleaks_8.30.1_linux_x64.tar.gz"})(ctx, args...)
				return bytes.ReplaceAll(b, []byte("sha256:"), []byte("md5:")), err
			}
		}, []string{"<checksums file>"}},
		"two executables": {func(o *Options) {
			o.Source = func(*descriptor.Descriptor, string) source.Source {
				return fakeSource{files: map[string]string{"one": elf, "two": elf}}
			}
		}, []string{"<executable path>"}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			o := options(t, "autopackager-gitleaks")
			c.change(&o)
			r, err := Run(context.Background(), o)
			if err != nil {
				t.Fatal(err)
			}
			for _, p := range c.want {
				if !slices.Contains(r.Placeholders, p) {
					t.Errorf("%s not reported in %v", p, r.Placeholders)
				}
			}
			d := read(t, filepath.Join(o.Dir, "autopackage.yaml"))
			// an unknown executable does not spread its placeholder
			for _, s := range []string{`dst: "/usr/bin/gitleaks"`, `command: ["gitleaks", "--version"]`} {
				if !strings.Contains(d, s) {
					t.Errorf("descriptor lacks %q:\n%s", s, d)
				}
			}
			w := read(t, filepath.Join(o.Dir, ".github/workflows/package.yml"))
			if _, err := descriptor.Parse([]byte(d)); name != "pin" && (err == nil || !strings.Contains(err.Error(), "placeholder")) {
				t.Errorf("descriptor must be refused for its placeholders, got %v\n%s", err, d)
			}
			if err := yaml.Unmarshal([]byte(w), new(map[string]any)); err != nil {
				t.Error(err)
			}
		})
	}
}

// AC2, I5
func TestExistingFiles(t *testing.T) {
	for _, existing := range []string{"autopackage.yaml", ".github/workflows/package.yml"} {
		o := options(t, "autopackager-gitleaks")
		path := filepath.Join(o.Dir, existing)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		outside := filepath.Join(t.TempDir(), "victim")
		if err := os.WriteFile(outside, []byte("keep"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, path); err != nil {
			t.Fatal(err)
		}
		if _, err := Run(context.Background(), o); err == nil {
			t.Fatal("existing file accepted")
		}
		entries, _ := os.ReadDir(o.Dir)
		if len(entries) != 1 {
			t.Error("something was written", entries)
		}
		o.Replace = true
		if _, err := Run(context.Background(), o); err != nil {
			t.Fatal(err)
		}
		if read(t, outside) != "keep" || read(t, path) == "keep" {
			t.Error("link followed")
		}
	}
	o := options(t, "autopackager-gitleaks")
	if err := os.Symlink(t.TempDir(), filepath.Join(o.Dir, ".github")); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(context.Background(), o); err == nil {
		t.Error("linked directory accepted")
	}
}

type recorder struct{ calls []string }

func (r *recorder) Generate(dir, name, maintainer string) error {
	r.calls = append(r.calls, "generate "+dir)
	return nil
}
func (r *recorder) Publish(from, repo, name string) error {
	r.calls = append(r.calls, "publish")
	return nil
}
func (r *recorder) Upload(_ context.Context, from, name string, confirm func(string) bool) error {
	if confirm("me/repo") {
		r.calls = append(r.calls, "upload")
	}
	return nil
}

// answers builds the input: one line per question, empty unless named.
type answerer struct {
	out     *bytes.Buffer
	answers map[string][]string // by question prefix, consumed in order
	pending []byte
	seen    int
	asked   int
}

func (a *answerer) Read(p []byte) (int, error) {
	if len(a.pending) == 0 {
		if a.asked++; a.asked > 100 {
			return 0, errors.New("a question has no acceptable answer: " + a.out.String()[max(0, a.out.Len()-300):])
		}
		text := a.out.String()[a.seen:]
		a.seen = a.out.Len()
		question := text[strings.LastIndexByte(text, '\n')+1:]
		answer := ""
		for prefix, list := range a.answers {
			if strings.HasPrefix(question, prefix) && len(list) > 0 {
				answer, a.answers[prefix] = list[0], list[1:]
				if answer == "EOF" {
					return 0, errors.New("EOF")
				}
			}
		}
		a.pending = []byte(answer + "\n")
	}
	n := copy(p, a.pending)
	a.pending = a.pending[n:]
	return n, nil
}

func interactive(o *Options, answers map[string][]string) *recorder {
	out := o.Out.(*bytes.Buffer)
	o.In = &answerer{out: out, answers: answers}
	r := &recorder{}
	o.Keys = r
	return r
}

// AC3
func TestInteractive(t *testing.T) {
	o := options(t, "autopackager-gitleaks")
	o.WithKeys = true
	r := interactive(&o, map[string][]string{
		"Description":        {"My own words"},
		"Package name":       {"Not Valid", "leaks"},
		"Upstream":           {"gitleaks/gitleaks", "gitlab:g/p", ""},
		"Write these files":  {"y"},
		"New key directory":  {"~/autopackager-keys/leaks"},
		"Publish the public": {"y"},
		"Upload the private": {"y"},
	})
	if _, err := Run(context.Background(), o); err != nil {
		t.Fatal(err, o.Out)
	}
	d, err := descriptor.Parse([]byte(read(t, filepath.Join(o.Dir, "autopackage.yaml"))))
	if err != nil {
		t.Fatal(err)
	}
	if d.Package.Name != "leaks" || d.Package.Description != "My own words" || d.Upstream.Repo != "gitleaks/gitleaks" {
		t.Error(d.Package.Name, d.Package.Description, d.Upstream.Repo)
	}
	if !strings.Contains(o.Out.(*bytes.Buffer).String(), "gitleaks_8.30.1_linux_x32.tar.gz") {
		t.Error("the assets of the release are not shown")
	}
	want := []string{"generate /home/x/autopackager-keys/leaks", "publish", "upload"}
	if !slices.Equal(r.calls, want) {
		t.Error(r.calls)
	}
}

// AC3, I6: keys are touched only when asked for, and published or uploaded only on "y"
func TestInteractiveDeclines(t *testing.T) {
	for _, withKeys := range []bool{false, true} {
		o := options(t, "autopackager-gitleaks")
		o.WithKeys = withKeys
		r := interactive(&o, map[string][]string{"Write these files": {"y"}})
		if _, err := Run(context.Background(), o); err != nil {
			t.Fatal(err)
		}
		var want []string
		if withKeys {
			want = []string{"generate /home/x/autopackager-keys/gitleaks"}
		}
		if !slices.Equal(r.calls, want) {
			t.Error(withKeys, r.calls)
		}
		if asked := strings.Contains(o.Out.(*bytes.Buffer).String(), "New key directory"); asked != withKeys {
			t.Error(withKeys, o.Out)
		}
	}
	for _, answers := range []map[string][]string{{"Description": {"EOF"}}, {"Write these files": {"n"}}} {
		o := options(t, "autopackager-gitleaks")
		o.WithKeys = true
		r := interactive(&o, answers)
		if _, err := Run(context.Background(), o); err == nil {
			t.Error("accepted", answers)
		}
		if entries, _ := os.ReadDir(o.Dir); len(entries) != 0 || len(r.calls) != 0 {
			t.Error("written", entries, r.calls)
		}
	}
}

func TestParseUpstream(t *testing.T) {
	for in, want := range map[string]string{"golang": "golang", "github:gitleaks/gitleaks": "gitleaks/gitleaks",
		"web:https://example.org/dl/": "https://example.org/dl/"} {
		if got, err := ParseUpstream(in); err != nil || got != want {
			t.Error(in, got, err)
		}
	}
	for in, message := range map[string]string{
		"": "expected", "gitleaks/gitleaks": "expected", "golang:x": "expected", "golang:": "expected",
		"github": "expected", "github:": "expected", "github:o": "expected", "github:golang": "expected",
		"GitHub:o/n": "expected", "nexus:x": "expected",
		"gitlab:g/p": "not supported yet", "web:": "expected", "web:http://example.com/": "expected",
		"web:https://u@example.com/": "expected", "web:https://example.com/{version}": "expected",
	} {
		if got, err := ParseUpstream(in); err == nil || !strings.Contains(err.Error(), message) {
			t.Error(in, got, err)
		}
	}
}

// I2
func TestNoControlCharacters(t *testing.T) {
	o := options(t, "autopackager-gitleaks")
	o.GH = fakeGH("evil\x1b[2J ${HOME}\ntext", gitleaksAssets)
	interactive(&o, map[string][]string{"Write these files": {"y"}})
	if _, err := Run(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	if strings.ContainsRune(o.Out.(*bytes.Buffer).String(), 0x1b) {
		t.Error("escape sequence printed")
	}
}

func TestPickAssets(t *testing.T) {
	got := pickAssets([]string{
		"tool-1.2.0-x86_64-unknown-linux-gnu.tar.gz", "tool-1.2.0-x86_64-unknown-linux-musl.tar.gz",
		"tool-1.2.0-aarch64-unknown-linux-musl.tar.gz", "tool-1.2.0-x86_64-apple-darwin.tar.gz",
	}, "1.2.0", "linux")
	if got.template != "tool-{version}-{arch}-unknown-linux-musl.tar.gz" || got.arch["amd64"] != "x86_64" || got.arch["arm64"] != "aarch64" {
		t.Error(got)
	}
	// xz is accepted, gzip preferred when both are published
	if got := pickAssets([]string{"a-1.0-linux-amd64.tar.xz"}, "1.0", "linux"); got.template != "a-{version}-linux-{arch}.tar.xz" {
		t.Error(got)
	}
	if got := pickAssets([]string{"a-1.0-linux-amd64.tar.xz", "a-1.0-linux-amd64.tar.gz"}, "1.0", "linux"); got.template != "a-{version}-linux-{arch}.tar.gz" {
		t.Error(got)
	}
	if got := pickAssets([]string{"a-1.0-linux-amd64.tar.gz", "a-1.0-linux-amd64.tar.xz", "a-1.0-linux-arm64.tar.xz"}, "1.0", "linux"); got.template != "a-{version}-linux-{arch}.tar.xz" {
		t.Error("coverage first:", got)
	}
	// two equally good names: ambiguous
	if got := pickAssets([]string{"a-1.0-linux-amd64-aaa.tar.gz", "a-1.0-linux-amd64-bbb.tar.gz"}, "1.0", "linux"); got.template != "" {
		t.Error(got)
	}
}

// AC4
func FuzzHostileMetadata(f *testing.F) {
	f.Add("d", "gitleaks_8.30.1_linux_x64.tar.gz", "Jane", "j@example.com", "autopackager-x", "gitleaks")
	f.Add("\"}\n signature: {", "a\"_8.30.1_linux_amd64.tar.gz", "$(x)", "<a>", "autopackager-A B", "../x")
	f.Fuzz(func(t *testing.T, description, asset, gitName, email, dir, binary string) {
		if dir != filepath.Base(dir) || dir == "." || dir == ".." || len(dir) > 100 || strings.ContainsRune(dir, 0) {
			t.Skip()
		}
		o := Options{Dir: filepath.Join(t.TempDir(), dir), File: "autopackage.yaml", Pin: pin,
			GitName: gitName, GitEmail: email, Upstream: "github:gitleaks/gitleaks", Out: &bytes.Buffer{},
			GH: fakeGH(description, []string{asset, "checksums.txt"}),
			Source: func(*descriptor.Descriptor, string) source.Source {
				return fakeSource{files: map[string]string{"gitleaks": elf}}
			}}
		if os.Mkdir(o.Dir, 0o755) != nil {
			t.Skip()
		}
		if _, err := Run(context.Background(), o); err != nil {
			t.Fatal(err)
		}
		text := read(t, filepath.Join(o.Dir, "autopackage.yaml"))
		for _, p := range descriptor.Placeholders {
			text = strings.ReplaceAll(text, p, valid[p])
		}
		if _, err := descriptor.Parse([]byte(text)); err != nil {
			t.Fatalf("%v\n%s", err, text)
		}
	})
}

// valid replaces each placeholder with an acceptable value.
var valid = map[string]string{
	"<package name>": "pkg", "<maintainer name>": "N", "<maintainer email>": "n@example.com",
	"<upstream repository>": "o/r", "<upstream tag>": "v{version}", "<linux asset>": "l.tar.gz",
	"<windows asset>": "w.zip", "<upstream architecture>": "x64", "<checksums file>": "sums",
	"<description>": "d", "<vendor>": "v", "<homepage>": "h", "<license>": "MIT",
	"<executable path>": "bin", "<license path>": "LICENSE", "<autopackager commit SHA>": pin,
	"<index address>": "https://h/{series}/", "<version pattern>": "(?P<version>x)",
	"<linux address>": "https://h/l.tar.gz", "<windows address>": "https://h/w.zip",
	"<checksums address>": "{url}.sha256", "<signature address>": "{url}.asc", "<key file>": "k.asc",
}

// SPEC-005 fix 2: Windows ties the versions of a product by the upgrade code.
func TestReplaceKeepsUpgradeCode(t *testing.T) {
	o := options(t, "autopackager-gitleaks")
	file := filepath.Join(o.Dir, "autopackage.yaml")
	code := func() string {
		t.Helper()
		if _, err := Run(context.Background(), o); err != nil {
			t.Fatal(err)
		}
		d, err := descriptor.Parse([]byte(read(t, file)))
		if err != nil {
			t.Fatal(err)
		}
		return d.Package.MSI.UpgradeCode
	}
	first := code()
	o.Replace = true
	if again := code(); again != first {
		t.Errorf("upgrade code changed from %s to %s", first, again)
	}
	const broken = "package: [unclosed"
	if err := os.WriteFile(file, []byte(broken), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(context.Background(), o); err == nil || !strings.Contains(err.Error(), "upgrade_code") {
		t.Errorf("unreadable descriptor: %v", err)
	}
	if read(t, file) != broken {
		t.Error("unreadable descriptor overwritten")
	}
	if err := os.WriteFile(file, []byte("package: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if fresh := code(); fresh == first || !descriptor.ValidGUID(fresh) {
		t.Errorf("new code %q", fresh)
	}
}

// SPEC-005 fix 6: a tag without a number leaves the checksums file name as it is.
func TestChecksumsWithoutVersion(t *testing.T) {
	var v values
	var guess string
	ask := func(_, g, _ string, _ func(string) bool) string { guess = g; return g }
	(&run{}).githubChecksums(ask, &v, "", []asset{{Name: "checksums.txt"}})
	if guess != "checksums.txt" {
		t.Errorf("guess %q", guess)
	}
}

// SPEC-006: upstream without a Windows arm64 build gets no key for it.
func TestPartialTargets(t *testing.T) {
	assets := slices.DeleteFunc(slices.Clone(gitleaksAssets), func(a string) bool { return a == "gitleaks_8.30.1_windows_arm64.zip" })
	for _, asked := range []bool{false, true} {
		o := options(t, "autopackager-gitleaks")
		o.GH = fakeGH("Find secrets", assets)
		if asked {
			interactive(&o, map[string][]string{"Write these files": {"y"}})
		}
		if _, err := Run(context.Background(), o); err != nil {
			t.Fatal(err, o.Out)
		}
		d, err := descriptor.Parse([]byte(read(t, filepath.Join(o.Dir, "autopackage.yaml"))))
		if err != nil {
			t.Fatal(asked, err)
		}
		if !d.Builds("linux", "arm64") || d.Builds("windows", "arm64") || !d.Builds("windows", "amd64") {
			t.Error(asked, d.Architectures)
		}
	}
}
