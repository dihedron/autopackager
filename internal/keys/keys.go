// Package keys creates the signing keys of a packaging repository and puts them in
// place (SPEC-001 §6.1). Private values never go into arguments, logs or the repository.
package keys

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/mail"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/armor"
	"github.com/ProtonMail/go-crypto/openpgp/packet"
)

// Files of a key directory, besides <package>.gpg.pub and <package>.rsa.pub.
const (
	GPGKey     = "gpg.key"
	Passphrase = "gpg.passphrase"
	Revocation = "gpg.revoke.asc"
	APKKey     = "apk.key"

	bits        = 4096
	lifetime    = 2 * 365 * 24 * 60 * 60 // seconds
	environment = "release"
	branch      = "main"
)

// secrets maps the environment secrets to the files holding them.
var secrets = []struct{ name, file string }{
	{"GPG_PRIVATE_KEY", GPGKey}, {"GPG_PASSPHRASE", Passphrase}, {"APK_PRIVATE_KEY", APKKey},
}

// Runner runs the GitHub CLI in the packaging repository, with an optional standard input.
type Runner func(ctx context.Context, stdin io.Reader, args ...string) ([]byte, error)

func publicNames(name string) []string { return []string{name + ".gpg.pub", name + ".rsa.pub"} }

// Generate creates the keys of package name in dir, which must be new or empty and
// outside any git work tree.
func Generate(dir, name, maintainer string) error {
	if err := prepare(dir); err != nil {
		return err
	}
	address, err := mail.ParseAddress(maintainer)
	if err != nil {
		return fmt.Errorf("package.maintainer %q: %w", maintainer, err)
	}
	config := &packet.Config{Algorithm: packet.PubKeyAlgoRSA, RSABits: bits, KeyLifetimeSecs: lifetime, DefaultHash: crypto.SHA256}
	entity, err := openpgp.NewEntity(name+" packages", "", address.Address, config)
	if err != nil {
		return fmt.Errorf("creating GPG key: %w", err)
	}
	entity.Subkeys = nil // signing only: no encryption subkey
	for _, id := range entity.Identities {
		id.SelfSignature.FlagEncryptCommunications, id.SelfSignature.FlagEncryptStorage = false, false
		if err := id.SelfSignature.SignUserId(id.UserId.Id, entity.PrimaryKey, entity.PrivateKey, config); err != nil {
			return fmt.Errorf("signing the user id: %w", err)
		}
	}
	var public bytes.Buffer
	if err := armored(&public, openpgp.PublicKeyType, entity.Serialize); err != nil {
		return fmt.Errorf("exporting GPG public key: %w", err)
	}

	if err := entity.RevokeKey(packet.NoReason, "", config); err != nil {
		return fmt.Errorf("creating the revocation certificate: %w", err)
	}
	var revocation bytes.Buffer
	if err := armored(&revocation, openpgp.PublicKeyType, entity.Revocations[0].Serialize); err != nil {
		return fmt.Errorf("exporting the revocation certificate: %w", err)
	}
	entity.Revocations = nil

	random := make([]byte, 32)
	if _, err := rand.Read(random); err != nil {
		return fmt.Errorf("creating passphrase: %w", err)
	}
	passphrase := fmt.Sprintf("%x", random)
	if err := entity.EncryptPrivateKeys([]byte(passphrase), config); err != nil {
		return fmt.Errorf("encrypting GPG key: %w", err)
	}
	var private bytes.Buffer
	err = armored(&private, openpgp.PrivateKeyType, func(w io.Writer) error {
		return entity.SerializePrivateWithoutSigning(w, config)
	})
	if err != nil {
		return fmt.Errorf("exporting GPG private key: %w", err)
	}

	apk, err := rsa.GenerateKey(rand.Reader, bits)
	if err != nil {
		return fmt.Errorf("creating apk key: %w", err)
	}
	apkPrivate, err := x509.MarshalPKCS8PrivateKey(apk)
	if err != nil {
		return fmt.Errorf("exporting apk key: %w", err)
	}
	apkPublic, err := x509.MarshalPKIXPublicKey(&apk.PublicKey)
	if err != nil {
		return fmt.Errorf("exporting apk public key: %w", err)
	}
	pubs := publicNames(name)
	for file, content := range map[string][]byte{
		GPGKey:     private.Bytes(),
		Passphrase: []byte(passphrase),
		Revocation: revocation.Bytes(),
		APKKey:     pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: apkPrivate}),
		pubs[0]:    public.Bytes(),
		pubs[1]:    pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: apkPublic}),
	} {
		if err := create(filepath.Join(dir, file), content, 0o600); err != nil {
			return err
		}
	}
	return nil
}

// prepare creates dir with mode 0700 after checking it is a safe place for keys.
func prepare(dir string) error {
	if dir == "" {
		return errors.New("a key directory is required")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return fmt.Errorf("key directory: %w", err)
	}
	// walk up from the deepest existing parent, with symlinks resolved
	existing := abs
	for {
		real, err := filepath.EvalSymlinks(existing)
		if err == nil {
			existing = real
			break
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("key directory: %w", err)
		}
		existing = filepath.Dir(existing)
	}
	for p := existing; ; p = filepath.Dir(p) {
		if _, err := os.Lstat(filepath.Join(p, ".git")); err == nil {
			return fmt.Errorf("%s is inside the git work tree %s: private keys could be committed", dir, p)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("key directory: %w", err)
		}
		if p == filepath.Dir(p) {
			break
		}
	}
	if err := os.MkdirAll(abs, 0o700); err != nil {
		return fmt.Errorf("creating key directory: %w", err)
	}
	entries, err := os.ReadDir(abs)
	if err != nil {
		return fmt.Errorf("key directory: %w", err)
	}
	if len(entries) > 0 {
		return fmt.Errorf("%s is not empty", dir)
	}
	if err := os.Chmod(abs, 0o700); err != nil {
		return fmt.Errorf("restricting key directory: %w", err)
	}
	return nil
}

func armored(w io.Writer, kind string, serialize func(io.Writer) error) error {
	a, err := armor.Encode(w, kind, nil)
	if err != nil {
		return err
	}
	if err := errors.Join(serialize(a), a.Close()); err != nil {
		return err
	}
	_, err = io.WriteString(w, "\n")
	return err
}

func create(path string, content []byte, mode os.FileMode) (err error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return fmt.Errorf("creating %s: %w", path, err)
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	if _, err := f.Write(content); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	return nil
}

// Publish copies the public keys of package name from the key directory to repo/keys.
func Publish(from, repo, name string, replace bool) error {
	content := map[string][]byte{}
	for _, file := range publicNames(name) {
		b, err := os.ReadFile(filepath.Join(from, file))
		if err != nil {
			return fmt.Errorf("public key: %w", err)
		}
		target := filepath.Join(repo, "keys", file)
		if _, err := os.Lstat(target); err == nil && !replace {
			return fmt.Errorf("%s exists: use --replace to rotate the keys", target)
		} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("public key: %w", err)
		}
		content[target] = b
	}
	if err := os.MkdirAll(filepath.Join(repo, "keys"), 0o755); err != nil {
		return fmt.Errorf("creating keys/: %w", err)
	}
	for target, b := range content {
		if err := os.Remove(target); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("replacing %s: %w", target, err)
		}
		if err := create(target, b, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// Upload creates the release environment, restricted to main, and stores the private
// keys in it. confirm is asked with the target repository before anything changes.
func Upload(ctx context.Context, gh Runner, from, name string, replace bool, confirm func(repo string) bool) error {
	values := map[string][]byte{}
	for _, file := range publicNames(name) { // proves the directory belongs to this package
		if _, err := os.Stat(filepath.Join(from, file)); err != nil {
			return fmt.Errorf("key directory of %s: %w", name, err)
		}
	}
	for _, s := range secrets {
		b, err := os.ReadFile(filepath.Join(from, s.file))
		if err != nil {
			return fmt.Errorf("private key: %w", err)
		}
		values[s.name] = b
	}
	out, err := gh(ctx, nil, "repo", "view", "--json", "nameWithOwner", "--jq", ".nameWithOwner")
	if err != nil {
		return err
	}
	repo := strings.TrimSpace(string(out))
	base := "repos/" + repo + "/environments"
	if out, err = gh(ctx, nil, "api", base, "--jq", ".environments[].name"); err != nil {
		return err
	}
	exists := slices.Contains(strings.Fields(string(out)), environment)
	var branches []string
	if exists {
		if out, err = gh(ctx, nil, "secret", "list", "--repo", repo, "--env", environment, "--json", "name"); err != nil {
			return err
		}
		var present []struct{ Name string }
		if err := json.Unmarshal(out, &present); err != nil {
			return fmt.Errorf("decoding gh output: %w", err)
		}
		for _, p := range present {
			if _, ok := values[p.Name]; ok && !replace {
				return fmt.Errorf("secret %s exists in %s: use --replace to rotate the keys", p.Name, repo)
			}
		}
		// fails when the environment has no custom branch policy, which the PUT below sets
		if out, err = gh(ctx, nil, "api", base+"/"+environment+"/deployment-branch-policies", "--jq", ".branch_policies[].name"); err == nil {
			branches = strings.Fields(string(out))
		}
		if slices.ContainsFunc(branches, func(b string) bool { return b != branch }) {
			return fmt.Errorf("environment %s of %s also allows branches %v: restrict it to %s first", environment, repo, branches, branch)
		}
	}
	if !confirm(repo) {
		return errors.New("upload not confirmed")
	}
	if !slices.Contains(branches, branch) {
		policy := strings.NewReader(`{"deployment_branch_policy":{"protected_branches":false,"custom_branch_policies":true}}`)
		if _, err := gh(ctx, policy, "api", "-X", "PUT", base+"/"+environment, "--input", "-"); err != nil {
			return err
		}
		if _, err := gh(ctx, nil, "api", "-X", "POST", base+"/"+environment+"/deployment-branch-policies",
			"-f", "name="+branch, "-f", "type=branch"); err != nil {
			return err
		}
	}
	for _, s := range secrets {
		if _, err := gh(ctx, bytes.NewReader(values[s.name]), "secret", "set", s.name, "--repo", repo, "--env", environment); err != nil {
			return err
		}
	}
	return nil
}
