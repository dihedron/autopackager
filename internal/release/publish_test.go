package release

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/armor"
)

func signingKey(t *testing.T, dir string) (string, openpgp.EntityList) {
	t.Helper()
	key, err := openpgp.NewEntity("test", "", "test@invalid", nil)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "gpg.key")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	w, err := armor.Encode(f, openpgp.PrivateKeyType, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := key.SerializePrivate(w, nil); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	_ = f.Close()
	return p, openpgp.EntityList{key}
}

type fakeGH struct {
	calls  []string
	state  string // "", "draft" or "published"
	assets int
	lose   bool
}

func (g *fakeGH) run(_ context.Context, args ...string) ([]byte, error) {
	g.calls = append(g.calls, strings.Join(args, " "))
	switch args[1] {
	case "list":
		if g.state == "" {
			return []byte("[]"), nil
		}
		return []byte(`[{"tagName":"v8.30.1","isDraft":` + map[string]string{"draft": "true", "published": "false"}[g.state] + `}]`), nil
	case "delete":
		g.state = ""
	case "create":
		if g.state != "" {
			return nil, errors.New("exists")
		}
		g.state = "draft"
		for _, a := range args {
			if strings.Contains(a, string(filepath.Separator)) {
				g.assets++
			}
		}
		if g.lose {
			g.assets--
		}
	case "view":
		return []byte(strings.Repeat("x\n", g.assets)), nil
	case "edit":
		g.state = "published"
	}
	return nil, nil
}

// AC8, T10
func TestPublish(t *testing.T) {
	d := load(t, "gitleaks.yaml")
	plan, err := NewPlan(d, rel(t, "8.30.1", everything...), nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	setup := func(skip int) Publication {
		repo, dist := t.TempDir(), t.TempDir()
		_ = os.Mkdir(filepath.Join(repo, "keys"), 0o755)
		for _, k := range []string{"gitleaks.gpg.pub", "gitleaks.rsa.pub"} {
			_ = os.WriteFile(filepath.Join(repo, "keys", k), []byte(k), 0o644)
		}
		n := 0
		for _, e := range plan.Include {
			for _, p := range e.Packages {
				if n++; n != skip {
					_ = os.WriteFile(filepath.Join(dist, p), []byte(p), 0o644)
				}
			}
		}
		key, _ := signingKey(t, t.TempDir())
		return Publication{Descriptor: d, Plan: plan, Repo: repo, Dir: dist, GPGKey: key}
	}
	gh := &fakeGH{}
	pub := setup(0)
	key, ring := signingKey(t, t.TempDir())
	pub.GPGKey, pub.GH = key, gh.run
	if err := Publish(context.Background(), pub); err != nil {
		t.Fatal(err)
	}
	if gh.state != "published" || gh.assets != 12 { // 8 packages, SHA256SUMS(.asc), 2 keys
		t.Fatalf("%s %d %v", gh.state, gh.assets, gh.calls)
	}
	if !strings.Contains(gh.calls[len(gh.calls)-1], "--latest=true") {
		t.Error(gh.calls)
	}
	sums, _ := os.Open(filepath.Join(pub.Dir, "SHA256SUMS"))
	sig, _ := os.Open(filepath.Join(pub.Dir, "SHA256SUMS.asc"))
	if _, err := openpgp.CheckArmoredDetachedSignature(ring, sums, sig, nil); err != nil {
		t.Error("signature:", err)
	}

	for name, c := range map[string]struct {
		gh    *fakeGH
		spoil func(*Publication)
		skip  int
	}{
		"already published": {gh: &fakeGH{state: "published"}},
		"missing package":   {gh: &fakeGH{}, skip: 3},
		"lost asset":        {gh: &fakeGH{lose: true}},
		"no signing key":    {gh: &fakeGH{}, spoil: func(p *Publication) { p.GPGKey = "" }},
		"no public key":     {gh: &fakeGH{}, spoil: func(p *Publication) { p.Repo = t.TempDir() }},
	} {
		p := setup(c.skip)
		p.GH = c.gh.run
		if c.spoil != nil {
			c.spoil(&p)
		}
		was := c.gh.state
		if err := Publish(context.Background(), p); err == nil {
			t.Errorf("%s: accepted", name)
		}
		if c.gh.state == "published" && was != "published" {
			t.Errorf("%s: published anyway", name)
		}
	}
	// a leftover draft is replaced
	gh = &fakeGH{state: "draft"}
	p := setup(0)
	p.GH = gh.run
	if err := Publish(context.Background(), p); err != nil || gh.state != "published" {
		t.Error("draft:", err)
	}
}
