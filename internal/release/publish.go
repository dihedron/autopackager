package release

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/ProtonMail/go-crypto/openpgp"

	"github.com/dihedron/autopackager/internal/descriptor"
)

// GH runs the GitHub CLI against the packaging repository.
type GH func(ctx context.Context, args ...string) ([]byte, error)

// RunGH is the real GitHub CLI.
func RunGH(ctx context.Context, args ...string) ([]byte, error) {
	return RunGHInput(ctx, nil, args...)
}

// RunGHInput is RunGH with a standard input, the only way secrets are passed.
func RunGHInput(ctx context.Context, stdin io.Reader, args ...string) ([]byte, error) {
	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "gh", args...)
	cmd.Stdin, cmd.Stderr = stdin, &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("gh %s: %w: %s", strings.Join(args[:2], " "), err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

type listed struct {
	Tag   string `json:"tagName"`
	Draft bool   `json:"isDraft"`
}

func releases(ctx context.Context, gh GH) ([]listed, error) {
	out, err := gh(ctx, "release", "list", "--limit", "1000", "--json", "tagName,isDraft")
	if err != nil {
		return nil, err
	}
	var all []listed
	if err := json.Unmarshal(out, &all); err != nil {
		return nil, fmt.Errorf("decoding gh output: %w", err)
	}
	return all, nil
}

// PublishedTags lists the tags of releases that are not drafts.
func PublishedTags(ctx context.Context, gh GH) ([]string, error) {
	all, err := releases(ctx, gh)
	if err != nil {
		return nil, err
	}
	var tags []string
	for _, r := range all {
		if !r.Draft {
			tags = append(tags, r.Tag)
		}
	}
	return tags, nil
}

// Publication is a built release ready to be published.
type Publication struct {
	Descriptor *descriptor.Descriptor
	Plan       Plan
	Repo       string // packaging repository, holding keys/
	Dir        string // the built packages
	GPGKey     string // armored private key file
	Passphrase string
	GH         GH
}

// Publish uploads a draft with every planned asset and makes it public only when
// all of them arrived. Published releases are never touched.
func Publish(ctx context.Context, p Publication) error {
	if len(p.Plan.Include) == 0 {
		return errors.New("nothing to publish")
	}
	var assets []string
	sums := &strings.Builder{}
	for _, e := range p.Plan.Include {
		for _, name := range e.Packages {
			path := filepath.Join(p.Dir, name)
			f, err := os.Open(path)
			if err != nil {
				return fmt.Errorf("planned package missing: %w", err)
			}
			h := sha256.New()
			_, err = io.Copy(h, f)
			if err := errors.Join(err, f.Close()); err != nil {
				return fmt.Errorf("hashing %s: %w", name, err)
			}
			fmt.Fprintf(sums, "%x  %s\n", h.Sum(nil), name)
			assets = append(assets, path)
		}
	}
	signature, err := sign(p.GPGKey, p.Passphrase, sums.String())
	if err != nil {
		return err
	}
	extra := map[string][]byte{"SHA256SUMS": []byte(sums.String()), "SHA256SUMS.asc": signature}
	for _, ext := range []string{".gpg.pub", ".rsa.pub"} {
		name := p.Descriptor.Package.Name + ext
		b, err := os.ReadFile(filepath.Join(p.Repo, "keys", name))
		if err != nil {
			return fmt.Errorf("public key: %w", err)
		}
		extra[name] = b
	}
	for name, content := range extra {
		path := filepath.Join(p.Dir, name)
		if err := os.WriteFile(path, content, 0o644); err != nil {
			return fmt.Errorf("writing %s: %w", name, err)
		}
		assets = append(assets, path)
	}

	existing, err := releases(ctx, p.GH)
	if err != nil {
		return err
	}
	for _, r := range existing {
		if r.Tag != p.Plan.Tag {
			continue
		}
		if !r.Draft {
			return fmt.Errorf("release %s is already published", r.Tag)
		}
		if _, err := p.GH(ctx, "release", "delete", r.Tag, "--yes"); err != nil {
			return err
		}
	}
	title := p.Descriptor.Package.Name + " " + p.Plan.Version
	notes := fmt.Sprintf("Upstream %s %s repackaged by autopackager. SHA256SUMS is signed with %s.gpg.pub.",
		p.Descriptor.Package.Name, p.Plan.Version, p.Descriptor.Package.Name)
	if !p.Plan.Latest {
		notes += "\n\nThis is not the latest version: it was released on request."
	}
	if len(p.Plan.Omitted) > 0 {
		notes += "\n\nNot included: " + strings.Join(p.Plan.Omitted, ", ") + "."
	}
	args := append([]string{"release", "create", p.Plan.Tag, "--draft", "--title", title, "--notes", notes}, assets...)
	if _, err := p.GH(ctx, args...); err != nil {
		return err
	}
	out, err := p.GH(ctx, "release", "view", p.Plan.Tag, "--json", "assets", "--jq", ".assets[].name")
	if err != nil {
		return err
	}
	if n := len(strings.Fields(string(out))); n != len(assets) {
		return fmt.Errorf("%d assets uploaded, expected %d: release %s left as a draft", n, len(assets), p.Plan.Tag)
	}
	_, err = p.GH(ctx, "release", "edit", p.Plan.Tag, "--draft=false", fmt.Sprintf("--latest=%t", p.Plan.Latest))
	return err
}

// sign returns the armored detached signature of content.
func sign(keyFile, passphrase, content string) ([]byte, error) {
	if keyFile == "" {
		return nil, errors.New("no GPG key to sign SHA256SUMS with")
	}
	f, err := os.Open(keyFile)
	if err != nil {
		return nil, fmt.Errorf("opening GPG key: %w", err)
	}
	defer f.Close()
	ring, err := openpgp.ReadArmoredKeyRing(f)
	if err != nil || len(ring) != 1 || ring[0].PrivateKey == nil {
		return nil, fmt.Errorf("GPG key file must hold one private key: %w", err)
	}
	if ring[0].PrivateKey.Encrypted {
		if err := ring[0].DecryptPrivateKeys([]byte(passphrase)); err != nil {
			return nil, fmt.Errorf("decrypting GPG key: %w", err)
		}
	}
	var out bytes.Buffer
	if err := openpgp.ArmoredDetachSign(&out, ring[0], strings.NewReader(content), nil); err != nil {
		return nil, fmt.Errorf("signing: %w", err)
	}
	return out.Bytes(), nil
}
