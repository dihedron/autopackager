package keys

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ProtonMail/go-crypto/openpgp"

	"github.com/dihedron/autopackager/internal/descriptor"
	"github.com/dihedron/autopackager/internal/packaging"
	"github.com/dihedron/autopackager/internal/release"
)

const maintainer = "Andrea Funtò <test@invalid>"

// generated returns one key directory shared by the tests: RSA 4096 is slow.
func generated(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "keys")
	if err := Generate(dir, "gitleaks", maintainer); err != nil {
		t.Fatal(err)
	}
	return dir
}

// AC9, T18
func TestGenerate(t *testing.T) {
	dir := generated(t)
	for _, name := range []string{GPGKey, Passphrase, Revocation, APKKey, "gitleaks.gpg.pub", "gitleaks.rsa.pub"} {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Errorf("%s has mode %v", name, info.Mode().Perm())
		}
	}
	if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("directory: %v %v", info.Mode(), err)
	}
	f, err := os.Open(filepath.Join(dir, GPGKey))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	ring, err := openpgp.ReadArmoredKeyRing(f)
	if err != nil || len(ring) != 1 {
		t.Fatal(ring, err)
	}
	e := ring[0]
	bits, _ := e.PrimaryKey.BitLength()
	if !e.PrivateKey.Encrypted || len(e.Subkeys) != 0 || bits != 4096 {
		t.Errorf("encrypted %v, subkeys %d, bits %d", e.PrivateKey.Encrypted, len(e.Subkeys), bits)
	}
	id := e.PrimaryIdentity()
	if life := id.SelfSignature.KeyLifetimeSecs; life == nil || *life != 2*365*24*60*60 {
		t.Errorf("lifetime %v", life)
	}
	if id.SelfSignature.FlagEncryptCommunications || !id.SelfSignature.FlagSign || len(e.Revocations) != 0 {
		t.Error("key must sign only and not be revoked")
	}

	// the keys sign every signed format
	b, err := os.ReadFile("../descriptor/testdata/gitleaks.yaml")
	if err != nil {
		t.Fatal(err)
	}
	d, err := descriptor.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	upstream := t.TempDir()
	for _, name := range []string{"gitleaks", "LICENSE"} {
		if err := os.WriteFile(filepath.Join(upstream, name), []byte("x"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	passphrase, err := os.ReadFile(filepath.Join(dir, Passphrase))
	if err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"deb", "rpm", "apk"} {
		err := packaging.Build(packaging.Job{Descriptor: d, Version: "8.30.1", Revision: 1, Arch: "amd64",
			Format: format, Upstream: upstream, Repo: t.TempDir(), Output: filepath.Join(t.TempDir(), "p."+format),
			Keys: packaging.Keys{GPG: filepath.Join(dir, GPGKey), Passphrase: string(passphrase), APK: filepath.Join(dir, APKKey)}})
		if err != nil {
			t.Errorf("%s: %v", format, err)
		}
	}

	if gpg, err := exec.LookPath("gpg"); err == nil { // the revocation certificate works with the real tool
		home := t.TempDir()
		for _, name := range []string{"gitleaks.gpg.pub", Revocation} {
			cmd := exec.Command(gpg, "--homedir", home, "--batch", "--import", filepath.Join(dir, name))
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("gpg import %s: %v: %s", name, err, out)
			}
		}
		out, err := exec.Command(gpg, "--homedir", home, "--batch", "--with-colons", "--list-keys").Output()
		if err != nil || !strings.Contains(string(out), "\npub:r:") {
			t.Errorf("key not revoked after importing the certificate: %v\n%s", err, out)
		}
		_ = exec.Command("gpgconf", "--homedir", home, "--kill", "all").Run()
	}
}

func TestGenerateRefusesUnsafeDir(t *testing.T) {
	used := t.TempDir()
	if err := os.WriteFile(filepath.Join(used, "x"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	tree := t.TempDir()
	if err := os.Mkdir(filepath.Join(tree, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(tree, link); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"", used, tree, filepath.Join(tree, "a", "b"), filepath.Join(link, "keys")} {
		if err := Generate(dir, "gitleaks", maintainer); err == nil {
			t.Errorf("%q accepted", dir)
		}
	}
}

// fakeKeys writes the files of a key directory without the cost of generating them.
func fakeKeys(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{GPGKey, Passphrase, APKKey, "gitleaks.gpg.pub", "gitleaks.rsa.pub"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("SECRET "+name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestPublish(t *testing.T) {
	from, repo := fakeKeys(t), t.TempDir()
	if err := Publish(from, repo, "gitleaks", false); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Join(repo, "keys"))
	if err != nil || len(entries) != 2 {
		t.Fatalf("only the two public keys belong in keys/: %v %v", entries, err)
	}
	if err := Publish(from, repo, "gitleaks", false); err == nil {
		t.Error("overwrite without replace accepted")
	}
	if err := Publish(from, repo, "gitleaks", true); err != nil {
		t.Error(err)
	}
	if err := Publish(from, t.TempDir(), "other", false); err == nil {
		t.Error("keys of another package accepted")
	}
}

type fakeGH struct {
	calls       []string
	secrets     string // JSON of `secret list`
	environment bool
	policies    string
	stdin       map[string]string
}

func (g *fakeGH) run(_ context.Context, stdin io.Reader, args ...string) ([]byte, error) {
	line := strings.Join(args, " ")
	g.calls = append(g.calls, line)
	var in []byte
	if stdin != nil {
		in, _ = io.ReadAll(stdin)
	}
	switch {
	case args[0] == "repo":
		return []byte("dihedron/autopackager-gitleaks\n"), nil
	case strings.HasSuffix(line, "environments --jq .environments[].name"):
		if g.environment {
			return []byte("release\n"), nil
		}
		return nil, nil
	case args[0] == "secret" && args[1] == "list":
		if !g.environment {
			return nil, errors.New("HTTP 404")
		}
		return []byte(g.secrets), nil
	case strings.Contains(line, "deployment-branch-policies --jq"):
		return []byte(g.policies), nil
	case args[0] == "secret" && args[1] == "set":
		if g.stdin == nil {
			g.stdin = map[string]string{}
		}
		g.stdin[args[2]] = string(in)
	}
	return nil, nil
}

func (g *fakeGH) wrote() bool {
	return slices.ContainsFunc(g.calls, func(c string) bool { return strings.Contains(c, "-X ") || strings.HasPrefix(c, "secret set") })
}

// AC9, T18, T19
func TestUpload(t *testing.T) {
	dir := fakeKeys(t)
	yes := func(string) bool { return true }

	g := &fakeGH{}
	var shown string
	if err := Upload(t.Context(), g.run, dir, "gitleaks", false, func(repo string) bool { shown = repo; return false }); err == nil || g.wrote() {
		t.Errorf("not confirmed: %v, calls %v", err, g.calls)
	}
	if shown != "dihedron/autopackager-gitleaks" {
		t.Errorf("confirmation showed %q", shown)
	}

	g = &fakeGH{}
	if err := Upload(t.Context(), g.run, dir, "gitleaks", false, yes); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"GPG_PRIVATE_KEY": "SECRET " + GPGKey, "GPG_PASSPHRASE": "SECRET " + Passphrase, "APK_PRIVATE_KEY": "SECRET " + APKKey}
	for name, value := range want {
		if g.stdin[name] != value {
			t.Errorf("%s received %q", name, g.stdin[name])
		}
	}
	all := strings.Join(g.calls, "\n")
	if strings.Contains(all, "SECRET") {
		t.Errorf("secret in arguments:\n%s", all)
	}
	for _, c := range []string{"-X PUT repos/dihedron/autopackager-gitleaks/environments/release", "-f name=main"} {
		if !strings.Contains(all, c) {
			t.Errorf("missing %q:\n%s", c, all)
		}
	}

	g = &fakeGH{environment: true, secrets: `[{"name":"APK_PRIVATE_KEY"}]`}
	if err := Upload(t.Context(), g.run, dir, "gitleaks", false, yes); err == nil || g.wrote() {
		t.Errorf("existing secret overwritten: %v %v", err, g.calls)
	}
	g = &fakeGH{environment: true, secrets: `[{"name":"APK_PRIVATE_KEY"}]`, policies: "main\n"}
	if err := Upload(t.Context(), g.run, dir, "gitleaks", true, yes); err != nil || len(g.stdin) != 3 {
		t.Errorf("replace: %v %v", err, g.stdin)
	}
	if strings.Contains(strings.Join(g.calls, "\n"), "-f name=main") {
		t.Error("existing branch policy added again")
	}
	g = &fakeGH{environment: true, secrets: "[]", policies: "main\ndev\n"}
	if err := Upload(t.Context(), g.run, dir, "gitleaks", false, yes); err == nil || g.wrote() {
		t.Errorf("environment open to another branch accepted: %v", err)
	}
	if err := Upload(t.Context(), (&fakeGH{}).run, dir, "other", false, yes); err == nil {
		t.Error("keys of another package accepted")
	}
}

var _ Runner = release.RunGHInput
