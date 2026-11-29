package descriptor

import (
	"os"
	"strings"
	"testing"
	"time"
)

func read(t testing.TB, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// AC1
func TestParseExamples(t *testing.T) {
	g, err := Parse([]byte(read(t, "gitleaks.yaml")))
	if err != nil {
		t.Fatal(err)
	}
	if g.Upstream.Repo != "gitleaks/gitleaks" || g.MinAge() != 24*time.Hour || g.Package.Name != "gitleaks" {
		t.Errorf("unexpected descriptor: %+v", g.Upstream)
	}
	if got := Expand(g.Upstream.Asset["linux"], Values{Version: "8.30.1", Arch: "x64"}); got != "gitleaks_8.30.1_linux_x64.tar.gz" {
		t.Errorf("Expand = %q", got)
	}
	d, err := Parse([]byte(read(t, "golang.yaml")))
	if err != nil {
		t.Fatal(err)
	}
	if d.MinAge() != 0 {
		t.Errorf("golang MinAge = %v, want 0", d.MinAge())
	}
}

func TestMinAge(t *testing.T) {
	for value, want := range map[string]time.Duration{"0s": 0, "72h": 72 * time.Hour} {
		d, err := Parse([]byte(strings.Replace(read(t, "gitleaks.yaml"), "minAge: 24h", "minAge: "+value, 1)))
		if err != nil || d.MinAge() != want {
			t.Errorf("minAge %s: %v %v", value, d, err)
		}
	}
	d, err := Parse([]byte(strings.Replace(read(t, "gitleaks.yaml"), "  minAge: 24h\n", "", 1)))
	if err != nil || d.MinAge() != 24*time.Hour {
		t.Errorf("default github minAge: %v", err)
	}
}

// AC1, T3, T5: every mutation of a valid descriptor must be rejected.
func TestParseRejects(t *testing.T) {
	cases := []struct{ name, file, old, new, want string }{
		{"unknown key", "gitleaks", "release:\n", "bogus: 1\nrelease:\n", "bogus"},
		{"unknown nested key", "gitleaks", "  repo:", "  command: x\n  repo:", "command"},
		{"unknown package key", "gitleaks", "  vendor:", "  vendorr:", "vendorr"},
		{"api version", "gitleaks", "autopackager/v1", "autopackager/v2", "apiVersion"},
		{"second document", "gitleaks", "test:\n", "---\ntest:\n", "document"},
		{"source type", "gitleaks", "type: github\n", "type: ftp\n", "upstream.type"},
		{"repo", "gitleaks", "repo: gitleaks/gitleaks", "repo: https://evil/x", "upstream.repo"},
		{"repo traversal", "gitleaks", "repo: gitleaks/gitleaks", "repo: ../..", "upstream.repo"},
		{"unknown placeholder", "gitleaks", `linux_{arch}`, `linux_{os}`, "placeholder"},
		{"stray brace", "gitleaks", `linux_{arch}`, `linux_{arch`, "upstream.asset"},
		{"asset path", "gitleaks", `"gitleaks_{version}_linux`, `"../gitleaks_{version}_linux`, "upstream.asset"},
		{"asset glob", "gitleaks", `"gitleaks_{version}_linux`, `"*_{version}_linux`, "upstream.asset"},
		{"upstream tag without version", "gitleaks", "  tag: \"v{version}\"\n  asset", "  tag: latest\n  asset", "upstream.tag"},
		{"windows asset missing", "gitleaks", "    windows: \"gitleaks_{version}_windows_{arch}.zip\"\n", "", "windows"},
		{"no verification", "gitleaks", "  verify:\n    - type: checksums-file\n      asset: \"gitleaks_{version}_checksums.txt\"\n    - type: github-digest\n", "", "verify"},
		{"unknown verification", "gitleaks", "type: github-digest", "type: none", "verify"},
		{"checksums without asset", "gitleaks", "      asset: \"gitleaks_{version}_checksums.txt\"\n", "", "verify"},
		{"negative age", "gitleaks", "minAge: 24h", "minAge: -1h", "minAge"},
		{"golang with repo", "golang", "  type: golang\n", "  type: golang\n  repo: a/b\n", "golang"},
		{"architecture", "gitleaks", "  arm64: {", "  mips: {", "mips"},
		{"architecture name", "gitleaks", "name: x86-64", "name: ../x", "name"},
		{"upstream arch invalid", "gitleaks", "linux: x64, windows: x64", "linux: x64, windows: ../x", "windows"},
		{"format", "gitleaks", "apk, msi]", "apk, exe]", "exe"},
		{"duplicate format", "gitleaks", "[deb, rpm,", "[deb, deb, rpm,", "deb"},
		{"release tag", "gitleaks", "release:\n  tag: \"v{version}\"", "release:\n  tag: \"v {version}\"", "release.tag"},
		{"release asset without arch", "gitleaks", "gitleaks-{arch_name}-", "gitleaks-", "release.asset"},
		{"package name", "gitleaks", "  name: gitleaks\n", "  name: ../x\n", "package.name"},
		{"version set", "gitleaks", "  vendor:", "  version: \"1\"\n  vendor:", "version"},
		{"signature set", "gitleaks", "  msi:\n    upgrade_code", "  deb:\n    signature: { key_file: /etc/passwd }\n  msi:\n    upgrade_code", "signature"},
		{"other format section", "gitleaks", "  overrides:\n", "  overrides:\n    ipk: {}\n", "ipk"},
		{"environment", "gitleaks", "vendor: gitleaks", "vendor: ${GPG_PASSPHRASE}", "$"},
		{"expand", "gitleaks", "      dst: /usr/bin/gitleaks\n", "      dst: /usr/bin/gitleaks\n      expand: true\n", "expand"},
		{"absolute src", "golang", "src: etc/google-golang.sh", "src: /etc/shadow", "src"},
		{"parent src", "golang", "src: etc/google-golang.sh", "src: etc/../../x", "src"},
		{"upstream tag in src", "gitleaks", "src: upstream:LICENSE\n      dst: /usr", "src: upstream:d_{tag}/LICENSE\n      dst: /usr", "src"},
		{"placeholder in repository src", "golang", "src: etc/google-golang.sh", "src: etc/{version}.sh", "src"},
		{"golang upstream arch in src", "golang", "src: upstream:go/", "src: upstream:go_{arch}/", "src"},
		{"upstream escape", "gitleaks", "src: upstream:LICENSE\n      dst: /usr", "src: upstream:../x\n      dst: /usr", "src"},
		{"override src", "gitleaks", "src: upstream:gitleaks.exe", "src: /etc/shadow", "src"},
		{"absolute script", "golang", "  contents:\n", "  scripts: { postinstall: /bin/sh }\n  contents:\n", "script"},
		{"upstream script", "golang", "  contents:\n", "  scripts: { postinstall: \"upstream:x.sh\" }\n  contents:\n", "script"},
		{"rpm script", "golang", "  contents:\n", "  rpm: { scripts: { pretrans: ../x } }\n  contents:\n", "script"},
		{"changelog", "golang", "  contents:\n", "  changelog: /etc/shadow\n  contents:\n", "changelog"},
		{"msi scripts", "gitleaks", "  msi:\n    upgrade_code", "  scripts: { postinstall: s.sh }\n  msi:\n    upgrade_code", "MSI"},
		{"msi override scripts", "gitleaks", "    msi:\n      contents:", "    msi:\n      scripts: { postinstall: s.bat }\n      contents:", "MSI"},
		{"upgrade code missing", "gitleaks", "    upgrade_code: \"{6F1C2B7A-3D54-4E8B-9A10-2C7D5E9F4B31}\"\n", "", "upgrade_code"},
		{"upgrade code", "gitleaks", "{6F1C2B7A-3D54-4E8B-9A10-2C7D5E9F4B31}", "abc", "upgrade_code"},
		{"path replaced", "gitleaks", "mode: append", "mode: set", "PATH"},
		{"path mode missing", "gitleaks", ", mode: append", "", "PATH"},
		{"path outside install folder", "gitleaks", "value: \"[INSTALLFOLDER]\"", "value: \"C:/Temp\"", "PATH"},
		{"path escapes install folder", "gitleaks", "value: \"[INSTALLFOLDER]\"", "value: \"[INSTALLFOLDER]../Temp\"", "PATH"},
		{"path other property", "gitleaks", "value: \"[INSTALLFOLDER]\"", "value: \"[INSTALLFOLDER][TempFolder]\"", "PATH"},
		{"path in override", "gitleaks", "    msi:\n      contents:", "    msi:\n      msi: { environment: [{ name: Path, value: x }] }\n      contents:", "PATH"},
		{"msi contents", "golang", "[deb, rpm, apk]", "[deb, msi]", "msi"},
		{"icon outside", "gitleaks", "  msi:\n    upgrade_code", "  msi:\n    shortcuts: [{ name: g, target: /gitleaks.exe, icon: /etc/hostname }]\n    upgrade_code", "icon"},
		{"icon escapes download", "gitleaks", "  msi:\n    upgrade_code", "  msi:\n    shortcuts: [{ name: g, target: /gitleaks.exe, icon: upstream:../x.exe }]\n    upgrade_code", "icon"},
		{"icon outside in override", "gitleaks", "    msi:\n      contents:", "    msi:\n      msi: { shortcuts: [{ name: g, target: /gitleaks.exe, icon: ../x.exe }] }\n      contents:", "icon"},
		{"no test", "gitleaks", "  command: [gitleaks, version]\n", "", "test.command"},
		// bypasses of the checks above
		{"alias", "golang", "  description: The Go programming language.\n", "  description: &p /etc/shadow\n  changelog: *p\n", "alias"},
		{"merge key", "golang", "  vendor:", "  <<: { version: \"9\" }\n  vendor:", "merge"},
		{"binary value", "golang", "  contents:\n", "  changelog: !!binary L2V0Yy9zaGFkb3c=\n  contents:\n", "tag"},
		{"binary key", "golang", "  vendor:", "  !!binary dmVyc2lvbg==: \"9\"\n  vendor:", "tag"},
		{"brace glob src", "golang", "src: etc/google-golang.sh", "src: \"x/{..,y}/{..,y}/etc/shadow\"", "src"},
		{"class glob src", "golang", "src: etc/google-golang.sh", "src: \"x/[.][.]/y\"", "src"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := read(t, c.file+".yaml")
			if !strings.Contains(in, c.old) {
				t.Fatalf("broken case: %q not in %s", c.old, c.file)
			}
			_, err := Parse([]byte(strings.Replace(in, c.old, c.new, 1)))
			if err == nil {
				t.Fatal("accepted")
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Fatalf("error %q does not mention %q", err, c.want)
			}
		})
	}
}

func TestParseSourcePlaceholders(t *testing.T) {
	for file, edit := range map[string][2]string{
		"gitleaks": {"src: upstream:LICENSE", "src: upstream:gitleaks_{version}_{arch}/LICENSE"},
		"golang":   {"src: upstream:go/", "src: upstream:go-{version}/"},
	} {
		if _, err := Parse([]byte(strings.Replace(read(t, file+".yaml"), edit[0], edit[1], 1))); err != nil {
			t.Error(file, err)
		}
	}
	if !ValidPath("d_{version}_{arch}/tool") || ValidPath("d_{tag}/tool") {
		t.Error("ValidPath: only {version} and {arch} are placeholders")
	}
}

func TestParseTooLarge(t *testing.T) {
	if _, err := Parse(make([]byte, maxSize+1)); err == nil {
		t.Fatal("accepted")
	}
}

func FuzzParse(f *testing.F) {
	f.Add([]byte(read(f, "gitleaks.yaml")))
	f.Add([]byte(read(f, "golang.yaml")))
	f.Add([]byte(read(f, "web.yaml")))
	f.Add([]byte("package: {overrides: {msi: null}}"))
	f.Fuzz(func(t *testing.T, b []byte) {
		d, err := Parse(b)
		if (err == nil) == (d == nil) {
			t.Fatalf("descriptor %v with error %v", d, err)
		}
	})
}

// SPEC-006: upstream may build a system for only some architectures.
func TestPartialTargets(t *testing.T) {
	full := read(t, "gitleaks.yaml")
	parse := func(old, new string) (*Descriptor, error) {
		if !strings.Contains(full, old) {
			t.Fatalf("%q is not in the example", old)
		}
		return Parse([]byte(strings.Replace(full, old, new, 1)))
	}
	d, err := parse("linux: arm64, windows: arm64", "linux: arm64")
	if err != nil {
		t.Fatal(err)
	}
	if !d.Builds("linux", "arm64") || d.Builds("windows", "arm64") || !d.Builds("windows", "amd64") || d.Builds("linux", "mips") {
		t.Error("wrong targets")
	}
	g, err := Parse([]byte(read(t, "golang.yaml")))
	if err != nil || !g.Builds("linux", "arm64") {
		t.Error("golang builds every system", err)
	}
	for name, c := range map[string][3]string{
		"misspelled key":        {"linux: arm64, windows: arm64", "linux: arm64, windos: arm64", "windos"},
		"empty value":           {"linux: arm64, windows: arm64", `linux: arm64, windows: ""`, "windows"},
		"architecture, nothing": {"upstream: { linux: arm64, windows: arm64 }, ", "", "arm64"},
	} {
		if _, err := parse(c[0], c[1]); err == nil || !strings.Contains(err.Error(), c[2]) {
			t.Errorf("%s: %v", name, err)
		}
	}
	none := strings.NewReplacer("linux: x64, windows: x64", "linux: x64",
		"linux: arm64, windows: arm64", "linux: arm64").Replace(full)
	if _, err := Parse([]byte(none)); err == nil || !strings.Contains(err.Error(), "windows") {
		t.Errorf("system without architecture: %v", err)
	}
}
