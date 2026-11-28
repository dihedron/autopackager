// Package version parses the upstream version numbers autopackager accepts.
package version

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// versionRE is the only shape allowed to reach tags, file names and workflow steps.
var versionRE = regexp.MustCompile(`^[0-9]{1,9}(\.[0-9]{1,9}){0,3}$`)

// Version is one to four dot-separated integers.
type Version struct {
	text  string
	parts [4]int
}

// Parse accepts versions such as "1", "0.12" or "8.30.1", without prefix or suffix.
func Parse(s string) (Version, error) {
	if !versionRE.MatchString(s) {
		return Version{}, fmt.Errorf("invalid version %q", s)
	}
	v := Version{text: s}
	for i, p := range strings.Split(s, ".") {
		n, err := strconv.Atoi(p)
		if err != nil {
			return Version{}, fmt.Errorf("invalid version %q: %w", s, err)
		}
		v.parts[i] = n
	}
	return v, nil
}

// String returns the version exactly as upstream wrote it.
func (v Version) String() string { return v.text }

// Compare returns -1, 0 or 1; missing parts count as zero.
func (v Version) Compare(o Version) int {
	return cmp.Compare(slices.Compare(v.parts[:], o.parts[:]), 0)
}
