package main

import (
	"strings"
	"testing"

	"github.com/dihedron/autopackager/internal/source"
)

// SPEC-005 fix 8: two runs print the same order.
func TestListFiles(t *testing.T) {
	files := map[source.Target]source.File{}
	for _, system := range []string{"windows", "linux"} {
		for _, arch := range []string{"arm64", "amd64"} {
			files[source.Target{OS: system, Arch: arch}] = source.File{Name: system + "-" + arch}
		}
	}
	var out strings.Builder
	for range 20 {
		out.Reset()
		if err := listFiles(&out, files); err != nil {
			t.Fatal(err)
		}
		want := "  linux/amd64: linux-amd64\n  linux/arm64: linux-arm64\n" +
			"  windows/amd64: windows-amd64\n  windows/arm64: windows-arm64\n"
		if out.String() != want {
			t.Fatalf("got:\n%s", out.String())
		}
	}
}
