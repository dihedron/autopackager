package source

import "github.com/dihedron/autopackager/internal/descriptor"

// New returns the source a validated descriptor asks for; dir is the packaging
// repository.
func New(d *descriptor.Descriptor, dir string) Source {
	switch d.Upstream.Type {
	case "golang":
		return NewGolang(d)
	case "web":
		return NewWeb(d, dir)
	}
	return NewGitHub(d)
}
