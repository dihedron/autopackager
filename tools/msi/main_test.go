package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.digitalxero.dev/go-msi"
)

func table(t *testing.T, path, name string) []map[string]any {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	db, err := msi.Open(f)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := db.Table(name)
	if err != nil {
		t.Fatal(err)
	}
	var out []map[string]any
	for _, r := range rows {
		out = append(out, r)
	}
	return out
}

// SPEC-002 §3
func TestBuild(t *testing.T) {
	t.Chdir("../..") // LICENSE and README.md are taken from the repository
	exe := filepath.Join(t.TempDir(), "autopackager.exe")
	if err := os.WriteFile(exe, []byte("MZ"), 0o755); err != nil {
		t.Fatal(err)
	}
	codes := map[any]bool{}
	for _, arch := range []string{"amd64", "arm64"} {
		path, err := build(arch, "0.1.0-rc.1", exe, t.TempDir())
		if err != nil {
			t.Fatalf("%s: %v", arch, err)
		}
		if want := "autopackager_0.1.0-rc.1_windows_" + arch + ".msi"; filepath.Base(path) != want {
			t.Errorf("name %s", path)
		}
		properties := map[any]any{}
		for _, r := range table(t, path, "Property") {
			properties[r["Property"]] = r["Value"]
		}
		if properties["ProductVersion"] != "0.1.0" || codes[properties["UpgradeCode"]] || properties["ALLUSERS"] != "1" {
			t.Errorf("%s: properties %v", arch, properties)
		}
		codes[properties["UpgradeCode"]] = true
		env := table(t, path, "Environment")
		if len(env) != 1 || env[0]["Name"] != "=-*PATH" || env[0]["Value"] != "[~];[INSTALLFOLDER]" {
			t.Errorf("%s: environment %v", arch, env)
		}
		var files []string
		for _, r := range table(t, path, "File") {
			name, _ := r["FileName"].(string)
			files = append(files, name[strings.LastIndexByte(name, '|')+1:])
		}
		if len(files) != 3 {
			t.Errorf("%s: files %v", arch, files)
		}
	}
	for _, bad := range [][2]string{{"386", "0.1.0"}, {"amd64", "x"}, {"amd64", "256.0.0"}} {
		if _, err := build(bad[0], bad[1], exe, t.TempDir()); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}

func TestVersionOfFile(t *testing.T) {
	v, err := versionOf(`C:/x/autopackager_0.1.0-SNAPSHOT-abc_windows_arm64.msi`)
	if err != nil || v != "0.1.0-SNAPSHOT-abc" {
		t.Error(v, err)
	}
	if _, err := versionOf("other.msi"); err == nil {
		t.Error("foreign file accepted")
	}
}
