package descriptor

import (
	"os"
	"strings"
	"testing"
)

func TestPlaceholderRefused(t *testing.T) {
	b, err := os.ReadFile("testdata/gitleaks.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{
		strings.Replace(string(b), "license: MIT", `license: "<license>"`, 1),
		strings.Replace(string(b), "<dihedron.dev@gmail.com>", "<<maintainer email>>", 1),
	} {
		if _, err := Parse([]byte(text)); err == nil || !strings.Contains(err.Error(), "placeholder") {
			t.Error("placeholder accepted:", err)
		}
	}
	// a comment mentioning one is fine
	if _, err := Parse(append([]byte("# <license>\n"), b...)); err != nil {
		t.Error(err)
	}
}
