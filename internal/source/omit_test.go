package source

import (
	"context"
	"testing"
	"time"
)

// AC10: an older release may lack a target; only an explicit omission accepts that.
func TestGitHubOmit(t *testing.T) {
	ctx := context.Background()
	f := newFakeGitHub(t)
	r := f.add("8.29.0", time.Hour, false, false)
	var kept []map[string]any
	for _, a := range r["assets"].([]map[string]any) {
		if a["name"] != "gitleaks_8.29.0_windows_arm64.zip" {
			kept = append(kept, a)
		}
	}
	r["assets"] = kept
	v, gap := ver(t, "8.29.0"), Target{"windows", "arm64"}

	if _, err := f.source().Version(ctx, v); err == nil {
		t.Fatal("missing asset accepted without omission")
	}
	rel, err := f.source().Version(ctx, v, gap)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := rel.Files[gap]; ok || len(rel.Files) != 3 {
		t.Fatalf("files %v", rel.Files)
	}
	all := []Target{gap, {"windows", "amd64"}, {"linux", "arm64"}, {"linux", "amd64"}}
	for name, omit := range map[string][]Target{
		"unknown target":  {gap, {"darwin", "arm64"}},
		"nothing left":    all,
		"gap not omitted": {{"linux", "arm64"}},
	} {
		if _, err := f.source().Version(ctx, v, omit...); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestGolangOmit(t *testing.T) {
	archive := mkTarGz(t, good())
	server := serve(t, map[string][]byte{"/dl/?mode=json&include=all": goFeed(t, map[string]bool{"go1.26.11": true}, archive)})
	d := load(t, "golang.yaml")
	d.Release.Formats = []string{"deb", "msi"} // the fake feed has no windows archive
	g := NewGolang(d)
	g.Client, g.Base = server.Client(), server.URL+"/dl/"
	rel, err := g.Version(context.Background(), ver(t, "1.26.11"), Target{"windows", "amd64"}, Target{"windows", "arm64"})
	if err != nil || len(rel.Files) != 2 {
		t.Fatal(rel, err)
	}
}

// SPEC-006: a target the descriptor does not declare needs no file and cannot be omitted.
func TestGitHubPartialTargets(t *testing.T) {
	ctx := context.Background()
	f := newFakeGitHub(t)
	r := f.add("8.29.0", time.Hour, false, false)
	var kept []map[string]any
	for _, a := range r["assets"].([]map[string]any) {
		if a["name"] != "gitleaks_8.29.0_windows_arm64.zip" {
			kept = append(kept, a)
		}
	}
	r["assets"] = kept
	s, v, gap := f.source(), ver(t, "8.29.0"), Target{"windows", "arm64"}
	delete(s.d.Architectures["arm64"].Upstream, "windows")
	rel, err := s.Version(ctx, v)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := rel.Files[gap]; ok || len(rel.Files) != 3 {
		t.Fatalf("files %v", rel.Files)
	}
	if _, err := s.Version(ctx, v, gap); err == nil {
		t.Error("omitting an undeclared target accepted")
	}
}
