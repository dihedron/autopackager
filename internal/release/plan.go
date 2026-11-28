// Package release plans and publishes the releases of a packaging repository.
package release

import (
	"fmt"
	"slices"
	"strings"

	"github.com/dihedron/autopackager/internal/descriptor"
	"github.com/dihedron/autopackager/internal/source"
	"github.com/dihedron/autopackager/internal/version"
)

const maxRevision = 999

// Entry is one build-matrix row: every package of one architecture.
type Entry struct {
	Arch     string   `json:"arch"`
	Packages []string `json:"packages"`
}

// Plan is what has to be built; an empty Include means nothing to do.
type Plan struct {
	Version  string   `json:"version"`
	Revision int      `json:"revision"`
	Tag      string   `json:"tag"`
	Latest   bool     `json:"latest"` // no published version is higher
	Omitted  []string `json:"omitted,omitempty"`
	Include  []Entry  `json:"include"`
}

// OS is the operating system whose files a format packages.
func OS(format string) string {
	if format == "msi" {
		return "windows"
	}
	return "linux"
}

// PackageName is the asset name; revision 1 carries no suffix.
func PackageName(d *descriptor.Descriptor, arch, v string, revision int, format string) string {
	name := descriptor.Expand(d.Release.Asset, descriptor.Values{Version: v, ArchName: d.Architectures[arch].Name})
	if revision > 1 {
		name = fmt.Sprintf("%s-%d", name, revision)
	}
	return name + "." + format
}

// NewPlan computes the work for rel given the tags of published releases.
// revision 0 means automatic: revision 1, only if the version was never released.
// revision 2 or more is a packaging re-release whose tag must not exist.
// Targets absent from rel were omitted on purpose by whoever resolved it.
func NewPlan(d *descriptor.Descriptor, rel source.Release, published []string, revision int) (Plan, error) {
	if revision < 0 || revision > maxRevision {
		return Plan{}, fmt.Errorf("invalid revision %d", revision)
	}
	v := rel.Version.String()
	base := descriptor.Expand(d.Release.Tag, descriptor.Values{Version: v})
	p := Plan{Version: v, Revision: 1, Tag: base, Latest: true, Include: []Entry{}}
	if revision > 1 {
		p.Revision, p.Tag = revision, fmt.Sprintf("%s-%d", base, revision)
	}
	prefix, suffix, _ := strings.Cut(d.Release.Tag, "{version}")
	done := false
	for _, tag := range published {
		if tag == p.Tag && revision > 1 {
			return Plan{}, fmt.Errorf("release %s already exists", tag)
		}
		done = done || (revision < 2 && (tag == base || strings.HasPrefix(tag, base+"-")))
		if rest, ok := strings.CutPrefix(tag, prefix); ok {
			rest, _, _ = strings.Cut(rest, "-") // drop a revision
			if other, err := version.Parse(strings.TrimSuffix(rest, suffix)); err == nil && other.Compare(rel.Version) > 0 {
				p.Latest = false
			}
		}
	}
	if done {
		return p, nil
	}
	arches := make([]string, 0, len(d.Architectures))
	for a := range d.Architectures {
		arches = append(arches, a)
	}
	slices.Sort(arches)
	for _, arch := range arches {
		e := Entry{Arch: arch}
		for _, format := range d.Release.Formats {
			if _, ok := rel.Files[source.Target{OS: OS(format), Arch: arch}]; ok {
				e.Packages = append(e.Packages, PackageName(d, arch, v, p.Revision, format))
			} else if gap := OS(format) + "/" + arch; !slices.Contains(p.Omitted, gap) {
				p.Omitted = append(p.Omitted, gap)
			}
		}
		if len(e.Packages) > 0 {
			p.Include = append(p.Include, e)
		}
	}
	return p, nil
}
