package source

import "github.com/dihedron/autopackager/internal/descriptor"

// New returns the source a validated descriptor asks for.
func New(d *descriptor.Descriptor) Source {
	if d.Upstream.Type == "golang" {
		return NewGolang(d)
	}
	return NewGitHub(d)
}
