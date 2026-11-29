package release

import (
	"os"
	"strings"
	"testing"

	"github.com/dihedron/autopackager/internal/descriptor"
	"github.com/dihedron/autopackager/internal/source"
	"github.com/dihedron/autopackager/internal/version"
)

func load(t testing.TB, name string) *descriptor.Descriptor {
	t.Helper()
	b, err := os.ReadFile("../descriptor/testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	d, err := descriptor.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func rel(t testing.TB, v string, targets ...source.Target) source.Release {
	t.Helper()
	parsed, err := version.Parse(v)
	if err != nil {
		t.Fatal(err)
	}
	r := source.Release{Version: parsed, Files: map[source.Target]source.File{}}
	for _, x := range targets {
		r.Files[x] = source.File{Name: x.OS + x.Arch}
	}
	return r
}

var everything = []source.Target{{OS: "linux", Arch: "amd64"}, {OS: "linux", Arch: "arm64"}, {OS: "windows", Arch: "amd64"}, {OS: "windows", Arch: "arm64"}}

// AC3
func TestPlan(t *testing.T) {
	d := load(t, "gitleaks.yaml")
	r := rel(t, "8.30.1", everything...)
	p, err := NewPlan(d, r, []string{"v8.29.0"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if p.Tag != "v8.30.1" || p.Revision != 1 || !p.Latest || len(p.Include) != 2 || p.Include[0].Arch != "amd64" {
		t.Fatalf("%+v", p)
	}
	want := "gitleaks-x86-64-8.30.1.deb gitleaks-x86-64-8.30.1.rpm gitleaks-x86-64-8.30.1.apk gitleaks-x86-64-8.30.1.msi"
	if got := strings.Join(p.Include[0].Packages, " "); got != want {
		t.Errorf("packages %q", got)
	}
	for _, published := range [][]string{{"v8.30.1"}, {"v8.30.1-2"}} {
		if p, err := NewPlan(d, r, published, 0); err != nil || len(p.Include) != 0 {
			t.Errorf("%v: %+v %v", published, p, err)
		}
	}
	p, err = NewPlan(d, r, []string{"v8.30.1"}, 2)
	if err != nil || p.Tag != "v8.30.1-2" || p.Include[0].Packages[0] != "gitleaks-x86-64-8.30.1-2.deb" {
		t.Errorf("revision: %+v %v", p, err)
	}
	if _, err := NewPlan(d, r, []string{"v8.30.1-2"}, 2); err == nil {
		t.Error("existing revision accepted")
	}
	for _, bad := range []int{-1, 1000000} {
		if _, err := NewPlan(d, r, nil, bad); err == nil {
			t.Errorf("revision %d accepted", bad)
		}
	}
}

// AC10, T20
func TestPlanOlderAndOmitted(t *testing.T) {
	d := load(t, "gitleaks.yaml")
	p, err := NewPlan(d, rel(t, "8.29.0", everything[:3]...), []string{"v8.30.1", "other"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if p.Latest {
		t.Error("an older version must not be latest")
	}
	if strings.Join(p.Omitted, " ") != "windows/arm64" || len(p.Include) != 2 || len(p.Include[1].Packages) != 3 {
		t.Errorf("%+v", p)
	}
	// only windows left for arm64: msi alone
	p, err = NewPlan(d, rel(t, "8.29.0", everything[0], everything[3]), nil, 0)
	if err != nil || strings.Join(p.Include[1].Packages, " ") != "gitleaks-arm64-8.29.0.msi" {
		t.Errorf("%+v %v", p, err)
	}
}

// SPEC-006: the gap of a resolved release is listed and gets no package.
func TestPlanPartialTargets(t *testing.T) {
	d := load(t, "gitleaks.yaml")
	delete(d.Architectures["arm64"].Upstream, "windows")
	p, err := NewPlan(d, rel(t, "8.30.1", everything[:3]...), nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !p.Latest || strings.Join(p.Omitted, " ") != "windows/arm64" || len(p.Include) != 2 || len(p.Include[1].Packages) != 3 {
		t.Errorf("%+v", p)
	}
}
