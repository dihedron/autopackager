package installtest

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dihedron/autopackager/internal/descriptor"
)

func load(t *testing.T) *descriptor.Descriptor {
	t.Helper()
	b, err := os.ReadFile("../descriptor/testdata/gitleaks.yaml")
	if err != nil {
		t.Fatal(err)
	}
	d, err := descriptor.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestMatches(t *testing.T) {
	for output, want := range map[string]bool{
		"8.30.1":                   true,
		"8.30.1\n":                 true,
		"gitleaks version 8.30.1.": true,
		"v8.30.1 (x)":              true,
		"8.30.10":                  false,
		"18.30.1":                  false,
		"8.30.1.2":                 false,
		"1.8.30.1":                 false,
		"8x30.1":                   false,
		"":                         false,
		"18.30.1 then 8.30.1":      true,
	} {
		if got := matches(output, "8.30.1"); got != want {
			t.Errorf("%q: %v", output, got)
		}
	}
	if !matches("go version go1.27.4 linux/amd64", "go1.27.4") || matches("anything", "go1.27.4") || !matches("anything", "") {
		t.Error("golang or empty expectation")
	}
}

// dir returns a directory holding the named files.
func dir(t *testing.T, names ...string) string {
	t.Helper()
	d := t.TempDir()
	for _, n := range names {
		if err := os.WriteFile(filepath.Join(d, n), []byte("content of "+n), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

func options(t *testing.T) Options {
	return Options{
		Descriptor: load(t), Version: "8.30.1", Revision: 1, Arch: "amd64",
		Dir: dir(t, "gitleaks-x86-64-8.30.1.deb", "gitleaks-x86-64-8.30.1.rpm", "gitleaks-x86-64-8.30.1.apk",
			"gitleaks-x86-64-8.30.1.msi", "gitleaks.gpg.pub"), // a private key here must never be mounted
		Keys: dir(t, "gitleaks.gpg.pub", "gitleaks.rsa.pub", "gpg.key"),
		Log:  io.Discard,
	}
}

// T6
func TestLinux(t *testing.T) {
	o := options(t)
	o.OS = "linux"
	output := "8.30.1"
	var containers []string
	o.Run = func(_ context.Context, stdin io.Reader, name string, args ...string) ([]byte, error) {
		line := name + " " + strings.Join(args, " ")
		if args[0] == "build" {
			if b, err := io.ReadAll(stdin); err != nil || !bytes.HasPrefix(b, []byte("FROM debian:")) {
				t.Errorf("image: %q %v", b, err)
			}
			return nil, nil
		}
		containers = append(containers, line)
		var mounted string
		for i, a := range args {
			if a == "-v" {
				source, _, _ := strings.Cut(args[i+1], ":")
				if !strings.HasSuffix(args[i+1], ":ro") {
					t.Errorf("writable mount %s", args[i+1])
				}
				mounted = source
			}
		}
		entries, err := os.ReadDir(mounted)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		if slices.Contains(names, "gpg.key") || !slices.Contains(names, "gitleaks.rsa.pub") || len(names) != 5 {
			t.Errorf("mounted %v", names) // script, package, tampered copy and the two public keys
		}
		for _, want := range []string{"--network none", "--platform linux/amd64", "-- gitleaks version"} {
			if !strings.Contains(line, want) {
				t.Errorf("missing %q: %s", want, line)
			}
		}
		return []byte("noise\n" + outputBegin + "\n" + output + "\n" + outputEnd + "\nSMOKE OK\n"), nil
	}
	if err := Run(t.Context(), o); err != nil {
		t.Fatal(err)
	}
	if len(containers) != 3 {
		t.Errorf("containers %v", containers)
	}
	output = "8.30.10"
	if err := Run(t.Context(), o); err == nil {
		t.Error("wrong version accepted")
	}
	o.Dir = t.TempDir()
	if err := Run(t.Context(), o); err == nil {
		t.Error("missing package accepted")
	}
}

type windows struct {
	path, installed []string
	version         string
	leave           bool
	calls           []string
}

func (w *windows) run(_ context.Context, _ io.Reader, name string, args ...string) ([]byte, error) {
	w.calls = append(w.calls, name+" "+strings.Join(args, " "))
	const folder = `C:\Program Files\gitleaks\`
	switch {
	case name == "reg":
		return []byte("\r\nHKEY_LOCAL_MACHINE\\...\r\n    Path    REG_EXPAND_SZ    " + strings.Join(w.path, ";") + "\r\n\r\n"), nil
	case name == "msiexec" && args[0] == "/i":
		if !slices.Contains(w.path, folder) {
			w.path = append(w.path, folder)
		}
	case name == "msiexec" && args[0] == "/x":
		if !w.leave {
			w.path = slices.DeleteFunc(w.path, func(p string) bool { return p == folder })
		}
	case strings.HasPrefix(name, folder):
		return []byte(w.version), nil
	}
	return nil, nil
}

// §9, T16
func TestWindows(t *testing.T) {
	o := options(t)
	o.OS = "windows"
	w := &windows{path: []string{`%SystemRoot%`, `C:\tools`, ""}, version: "8.30.1"}
	o.Run = w.run
	o.Previous = filepath.Join(dir(t, "old.msi"), "old.msi")
	if err := Run(t.Context(), o); err != nil {
		t.Fatal(err)
	}
	var installs []string
	for _, c := range w.calls {
		if strings.HasPrefix(c, "msiexec /i") {
			installs = append(installs, c)
		}
	}
	if len(installs) != 2 || !strings.Contains(installs[0], "old.msi") || !strings.Contains(installs[1], "8.30.1.msi") {
		t.Errorf("installs %v", installs)
	}
	o.Previous = ""
	for name, broken := range map[string]*windows{
		"wrong version": {version: "8.30.0"},
		"PATH left":     {version: "8.30.1", leave: true},
	} {
		o.Run = broken.run
		if err := Run(t.Context(), o); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

// SPEC-006: an architecture without a build for this system has nothing to test.
func TestNothingBuiltHere(t *testing.T) {
	o := options(t)
	delete(o.Descriptor.Architectures["amd64"].Upstream, "windows")
	o.OS = "windows"
	if err := Run(context.Background(), o); err == nil || !strings.Contains(err.Error(), "nothing to test") {
		t.Error(err)
	}
}
