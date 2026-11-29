package packaging

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.digitalxero.dev/go-msi"

	"github.com/dihedron/autopackager/internal/descriptor"
)

func load(t *testing.T, edit ...string) *descriptor.Descriptor {
	t.Helper()
	b, err := os.ReadFile("../descriptor/testdata/gitleaks.yaml")
	if err != nil {
		t.Fatal(err)
	}
	d, err := descriptor.Parse([]byte(strings.NewReplacer(edit...).Replace(string(b))))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func tree(t *testing.T, files ...string) string {
	t.Helper()
	d := t.TempDir()
	for _, f := range files {
		if err := os.WriteFile(filepath.Join(d, f), []byte("content of "+f), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

// control returns the control file of a deb.
func control(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	at := bytes.Index(b, []byte("control.tar.gz"))
	if at < 0 {
		t.Fatal("no control member")
	}
	gz, err := gzip.NewReader(bytes.NewReader(b[at+60:]))
	if err != nil {
		t.Fatal(err)
	}
	gz.Multistream(false)
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err != nil {
			t.Fatal(err)
		}
		if strings.TrimPrefix(h.Name, "./") == "control" {
			c, _ := io.ReadAll(tr)
			return string(c)
		}
	}
}

// AC7
func TestBuild(t *testing.T) {
	upstream := tree(t, "gitleaks", "gitleaks.exe", "LICENSE")
	job := Job{Descriptor: load(t), Version: "8.30.1", Revision: 1, Arch: "arm64", Upstream: upstream, Repo: t.TempDir()}
	out := t.TempDir()
	for _, format := range []string{"deb", "rpm", "apk", "msi"} {
		job.Format, job.Output = format, filepath.Join(out, "p."+format)
		if err := Build(job); err != nil {
			t.Fatalf("%s: %v", format, err)
		}
	}
	c := control(t, filepath.Join(out, "p.deb"))
	for _, want := range []string{"Package: gitleaks\n", "Version: 1:8.30.1\n", "Architecture: arm64\n"} {
		if !strings.Contains(c, want) {
			t.Errorf("control lacks %q:\n%s", want, c)
		}
	}
	f, err := os.Open(filepath.Join(out, "p.msi"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	db, err := msi.Open(f)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := db.Table("Property")
	if err != nil {
		t.Fatal(err)
	}
	properties := map[any]any{}
	for _, r := range rows {
		properties[r["Property"]] = r["Value"]
	}
	if properties["UpgradeCode"] != "{6F1C2B7A-3D54-4E8B-9A10-2C7D5E9F4B31}" || properties["ProductVersion"] != "8.30.1" {
		t.Errorf("properties %v", properties)
	}
	env, err := db.Table("Environment")
	if err != nil || len(env) != 1 || env[0]["Name"] != "=-*PATH" || env[0]["Value"] != "[~];[INSTALLFOLDER]" {
		t.Errorf("environment %v %v", env, err)
	}
	files, err := db.Table("File")
	if err != nil || len(files) != 2 {
		t.Errorf("files %v %v", files, err)
	}

	// two-part versions are not padded, revisions are the package release
	job.Format, job.Version, job.Revision, job.Output = "deb", "0.12", 2, filepath.Join(out, "r.deb")
	if err := Build(job); err != nil {
		t.Fatal(err)
	}
	if c := control(t, job.Output); !strings.Contains(c, "Version: 1:0.12-2\n") {
		t.Error(c)
	}
}

// Upstream archives may name their folders after the version and the architecture,
// which differs between operating systems.
func TestBuildSourcePlaceholders(t *testing.T) {
	d := load(t, "linux: x64, windows: x64", "linux: x64, windows: win64",
		"src: upstream:gitleaks\n", "src: upstream:g_{version}_{arch}/gitleaks\n",
		"src: upstream:gitleaks.exe", "src: upstream:g_{version}_{arch}/gitleaks.exe")
	upstream := tree(t, "LICENSE")
	for dir, file := range map[string]string{"g_1.2.3_x64": "gitleaks", "g_1.2.3_win64": "gitleaks.exe"} {
		if err := os.Mkdir(filepath.Join(upstream, dir), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(upstream, dir, file), []byte("x"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, format := range []string{"deb", "msi"} {
		job := Job{Descriptor: d, Version: "1.2.3", Revision: 1, Arch: "amd64", Format: format,
			Upstream: upstream, Repo: t.TempDir(), Output: filepath.Join(t.TempDir(), "p")}
		if err := Build(job); err != nil {
			t.Errorf("%s: %v", format, err)
		}
	}
}

func TestBuildSigned(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "apk.key")
	block := &pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}
	if err := os.WriteFile(path, pem.EncodeToMemory(block), 0o600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "p.apk")
	job := Job{Descriptor: load(t), Version: "1.0", Revision: 1, Arch: "amd64", Format: "apk",
		Upstream: tree(t, "gitleaks", "LICENSE"), Repo: t.TempDir(), Output: out, Keys: Keys{APK: path}}
	if err := Build(job); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(out)
	gz, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	h, err := tar.NewReader(gz).Next()
	if err != nil || h.Name != ".SIGN.RSA.gitleaks.rsa.pub" {
		t.Fatal(h, err)
	}
	job.Keys.APK, job.Output = "/does/not/exist", out+"2"
	if err := Build(job); err == nil {
		t.Error("missing key accepted")
	}
	if _, err := os.Stat(job.Output); err == nil {
		t.Error("partial package left behind")
	}
}

// AC6, T5
// SPEC-005 fix 5: a shortcut icon is read like a content source.
func TestShortcutIcon(t *testing.T) {
	outside := tree(t, "secret")
	job := func(icon string) Job {
		return Job{Descriptor: load(t, "  msi:\n    upgrade_code", "  msi:\n    shortcuts: [{ name: g, target: /gitleaks.exe, icon: \""+icon+"\" }]\n    upgrade_code"),
			Version: "1.2.3", Revision: 1, Arch: "amd64", Format: "msi", Repo: tree(t, "own.exe"),
			Upstream: tree(t, "gitleaks", "gitleaks.exe", "LICENSE"), Output: filepath.Join(t.TempDir(), "p")}
	}
	for icon, root := range map[string]func(Job) string{
		"upstream:gitleaks.exe": func(j Job) string { return j.Upstream },
		"own.exe":               func(j Job) string { return j.Repo },
	} {
		j := job(icon)
		config, err := j.Descriptor.Config()
		if err != nil {
			t.Fatal(err)
		}
		info, err := config.Get("msi")
		if err != nil {
			t.Fatal(err)
		}
		info.Version = j.Version
		if err := resolve(info, j); err != nil {
			t.Fatal(icon, err)
		}
		want, err := filepath.EvalSymlinks(root(j))
		if err != nil {
			t.Fatal(err)
		}
		if got := info.MSI.Shortcuts[0].Icon; filepath.Dir(got) != want {
			t.Errorf("%s resolved to %s, want a file of %s", icon, got, want)
		}
	}
	linked := job("l.exe")
	if err := os.Symlink(filepath.Join(outside, "secret"), filepath.Join(linked.Repo, "l.exe")); err != nil {
		t.Fatal(err)
	}
	for name, j := range map[string]Job{"link": linked, "missing": job("upstream:none.exe")} {
		if err := Build(j); err == nil || !strings.Contains(err.Error(), "icon") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestBuildRejects(t *testing.T) {
	outside := tree(t, "secret")
	secret := filepath.Join(outside, "secret")
	base := func() Job {
		return Job{Descriptor: load(t), Version: "1.2.3", Revision: 1, Arch: "amd64", Format: "deb",
			Upstream: tree(t, "gitleaks", "gitleaks.exe", "LICENSE"), Repo: t.TempDir(), Output: filepath.Join(t.TempDir(), "p")}
	}
	local := []string{"upstream:LICENSE\n      dst: /usr", "local\n      dst: /usr"}
	for name, spoil := range map[string]func(*Job){
		"missing source": func(j *Job) { _ = os.Remove(filepath.Join(j.Upstream, "gitleaks")) },
		"upstream link": func(j *Job) {
			_ = os.Remove(filepath.Join(j.Upstream, "gitleaks"))
			_ = os.Symlink(secret, filepath.Join(j.Upstream, "gitleaks"))
		},
		"repository link": func(j *Job) {
			j.Descriptor = load(t, local...)
			_ = os.Symlink(secret, filepath.Join(j.Repo, "local"))
		},
		"link inside directory": func(j *Job) {
			j.Descriptor = load(t, local...)
			_ = os.Mkdir(filepath.Join(j.Repo, "local"), 0o755)
			_ = os.Symlink(secret, filepath.Join(j.Repo, "local", "l"))
		},
		"linked parent": func(j *Job) {
			j.Descriptor = load(t, "upstream:LICENSE\n      dst: /usr", "d/secret\n      dst: /usr")
			_ = os.Symlink(outside, filepath.Join(j.Repo, "d"))
		},
		"script link": func(j *Job) {
			j.Descriptor = load(t, "  overrides:\n    msi:", "  overrides:\n    deb: { scripts: { postinstall: s.sh } }\n    msi:")
			_ = os.Symlink(secret, filepath.Join(j.Repo, "s.sh"))
		},
		"msi version too long":  func(j *Job) { j.Format, j.Version = "msi", "1.2.3.4" },
		"msi version too large": func(j *Job) { j.Format, j.Version = "msi", "2024.1.1" },
		"format not listed":     func(j *Job) { j.Format = "ipk" },
		"unknown arch":          func(j *Job) { j.Arch = "mips" },
		"bad version":           func(j *Job) { j.Version = "1;rm" },
	} {
		j := base()
		spoil(&j)
		if err := Build(j); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if err := Build(base()); err != nil {
		t.Fatal(err)
	}
}
