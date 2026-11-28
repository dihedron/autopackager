// Package build downloads, verifies, unpacks and packages one architecture.
package build

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/dihedron/autopackager/internal/archive"
	"github.com/dihedron/autopackager/internal/descriptor"
	"github.com/dihedron/autopackager/internal/packaging"
	"github.com/dihedron/autopackager/internal/release"
	"github.com/dihedron/autopackager/internal/source"
)

// Options say what to build and where.
type Options struct {
	Descriptor *descriptor.Descriptor
	Source     source.Source
	Release    source.Release
	Arch       string
	Revision   int
	Repo       string // packaging repository
	Output     string // directory for the packages
	Keys       packaging.Keys
}

// Run builds every package of the architecture the release has files for and
// returns their paths.
func Run(ctx context.Context, o Options) ([]string, error) {
	work, err := os.MkdirTemp("", "autopackager-")
	if err != nil {
		return nil, fmt.Errorf("creating work directory: %w", err)
	}
	defer os.RemoveAll(work)
	if err := os.MkdirAll(o.Output, 0o755); err != nil {
		return nil, fmt.Errorf("creating output directory: %w", err)
	}
	unpacked := map[string]string{} // by operating system
	var built []string
	for _, format := range o.Descriptor.Release.Formats {
		target := source.Target{OS: release.OS(format), Arch: o.Arch}
		file, ok := o.Release.Files[target]
		if !ok {
			continue // omitted on request
		}
		dir := unpacked[target.OS]
		if dir == "" {
			downloads := filepath.Join(work, target.OS)
			if err := os.Mkdir(downloads, 0o700); err != nil {
				return nil, err
			}
			path, err := o.Source.Fetch(ctx, file, downloads)
			if err != nil {
				return nil, fmt.Errorf("fetching %s: %w", file.Name, err)
			}
			dir = filepath.Join(downloads, "unpacked")
			if err := archive.Extract(path, dir); err != nil {
				return nil, err
			}
			unpacked[target.OS] = dir
		}
		v := o.Release.Version.String()
		out := filepath.Join(o.Output, release.PackageName(o.Descriptor, o.Arch, v, o.Revision, format))
		err := packaging.Build(packaging.Job{Descriptor: o.Descriptor, Version: v, Revision: o.Revision, Arch: o.Arch,
			Format: format, Upstream: dir, Repo: o.Repo, Output: out, Keys: o.Keys})
		if err != nil {
			return nil, err
		}
		built = append(built, out)
	}
	if len(built) == 0 {
		return nil, fmt.Errorf("the release has no file for %s", o.Arch)
	}
	return built, nil
}
