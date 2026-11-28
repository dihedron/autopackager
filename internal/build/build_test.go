package build

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dihedron/autopackager/internal/descriptor"
	"github.com/dihedron/autopackager/internal/source"
	"github.com/dihedron/autopackager/internal/version"
)

type fake struct {
	t       *testing.T
	fetched []string
	fail    bool
}

func (f *fake) Latest(context.Context) (source.Release, error) { return source.Release{}, nil }
func (f *fake) Version(context.Context, version.Version, ...source.Target) (source.Release, error) {
	return source.Release{}, nil
}

// Fetch "downloads" a zip or tar.gz prepared in testdata form.
func (f *fake) Fetch(_ context.Context, file source.File, dir string) (string, error) {
	if f.fail {
		return "", errors.New("verification failed")
	}
	f.fetched = append(f.fetched, file.Name)
	p := filepath.Join(dir, file.Name)
	return p, os.WriteFile(p, upstream(f.t, file.Name), 0o600)
}

// AC5, AC7
func TestRun(t *testing.T) {
	b, err := os.ReadFile("../descriptor/testdata/gitleaks.yaml")
	if err != nil {
		t.Fatal(err)
	}
	d, err := descriptor.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	v, _ := version.Parse("8.30.1")
	rel := source.Release{Version: v, Files: map[source.Target]source.File{
		{OS: "linux", Arch: "amd64"}:   {Name: "l.tar.gz"},
		{OS: "windows", Arch: "amd64"}: {Name: "w.zip"},
	}}
	src := &fake{t: t}
	out := t.TempDir()
	got, err := Run(context.Background(), Options{Descriptor: d, Source: src, Release: rel, Arch: "amd64", Revision: 1, Repo: t.TempDir(), Output: out})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 || strings.Join(src.fetched, " ") != "l.tar.gz w.zip" {
		t.Fatal(got, src.fetched)
	}
	for _, p := range got {
		if info, err := os.Stat(p); err != nil || info.Size() == 0 {
			t.Error(p, err)
		}
	}
	for name, o := range map[string]Options{
		"verification":     {Descriptor: d, Source: &fake{t: t, fail: true}, Release: rel, Arch: "amd64"},
		"nothing for arch": {Descriptor: d, Source: src, Release: rel, Arch: "arm64"},
	} {
		o.Revision, o.Repo, o.Output = 1, t.TempDir(), t.TempDir()
		if _, err := Run(context.Background(), o); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
