package scaffold

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"

	"github.com/dihedron/autopackager/internal/descriptor"
)

var (
	architectures = []string{"amd64", "arm64"}
	// upstream spellings of each architecture
	spellings = map[string]*regexp.Regexp{
		"amd64": regexp.MustCompile(`(?i)(?:^|[^a-z0-9])(x86_64|x86-64|amd64|x64)(?:[^a-z0-9]|$)`),
		"arm64": regexp.MustCompile(`(?i)(?:^|[^a-z0-9])(aarch64|arm64)(?:[^a-z0-9]|$)`),
	}
	systems = map[string]struct {
		name *regexp.Regexp
		ext  []string
	}{
		"linux":   {regexp.MustCompile(`(?i)(?:^|[^a-z0-9])linux`), []string{".tar.gz", ".tgz", ".tar.xz", ".txz"}},
		"windows": {regexp.MustCompile(`(?i)(?:^|[^a-z0-9])(windows|win64|win)(?:[^a-z0-9]|$)`), []string{".zip"}},
	}
	versionInTag = regexp.MustCompile(`[0-9]+(\.[0-9]+){0,3}`)
	checksumsRE  = regexp.MustCompile(`(?i)(checksums?|sha256sums?)(\.txt)?$`)
)

// assets is the asset pattern of one operating system and upstream's name of every
// architecture it covers.
type assets struct {
	template string
	arch     map[string]string
}

// pickAssets finds the pattern covering the most architectures; between archive types
// the one listed first wins. Within a type the shortest pattern wins, and two equally
// good ones are ambiguous and give none.
func pickAssets(names []string, release, system string) assets {
	var best assets
	for _, ext := range systems[system].ext {
		if found := pickExtension(names, release, system, ext); len(found.arch) > len(best.arch) {
			best = found
		}
	}
	return best
}

func pickExtension(names []string, release, system, ext string) assets {
	found := map[string]map[string]string{} // template -> architecture -> spelling
	for _, name := range names {
		if !systems[system].name.MatchString(name) || !strings.HasSuffix(name, ext) {
			continue
		}
		for arch, re := range spellings {
			m := re.FindStringSubmatchIndex(name)
			if m == nil {
				continue
			}
			template := name[:m[2]] + "{arch}" + name[m[3]:]
			template = strings.ReplaceAll(template, release, "{version}")
			if found[template] == nil {
				found[template] = map[string]string{}
			}
			found[template][arch] = name[m[2]:m[3]]
		}
	}
	var best assets
	tied := false
	for template, arch := range found {
		better := len(arch) - len(best.arch)
		if better == 0 {
			better = len(best.template) - len(template)
		}
		switch {
		case best.template == "" || better > 0:
			best, tied = assets{template, arch}, false
		case better == 0:
			tied = true
		}
	}
	if tied {
		return assets{}
	}
	return best
}

// clean makes upstream text fit for a terminal and a package: no control characters,
// no "$", one line.
func clean(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case r == '$' || r == unicode.ReplacementChar || !unicode.IsPrint(r):
			return -1
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

// executable finds the program called name, or the only one, among the files of dir
// starting with the magic number; "" when ambiguous.
func executable(dir, name string, magic []byte) string {
	var all, named []string
	walk(dir, func(rel, path string) {
		f, err := os.Open(path)
		if err != nil {
			return
		}
		defer f.Close()
		head := make([]byte, len(magic))
		if _, err := f.Read(head); err != nil || !bytes.Equal(head, magic) {
			return
		}
		all = append(all, rel)
		if base := filepath.Base(rel); base == name || base == name+".exe" {
			named = append(named, rel)
		}
	})
	switch {
	case len(named) == 1:
		return named[0]
	case len(all) == 1:
		return all[0]
	}
	return ""
}

// placeholders writes the version and the upstream architecture found in a path inside an
// archive as placeholders, so that it holds for the next release too.
func placeholders(path, release, arch string) string {
	if release != "" {
		path = strings.ReplaceAll(path, release, "{version}")
	}
	// shortcut: replaces every occurrence of the name; interactive users can correct it
	if descriptor.ValidName(arch) {
		path = strings.ReplaceAll(path, arch, "{arch}")
	}
	return path
}

// license returns the license file closest to the top of dir, if any.
func license(dir string) string {
	var best string
	walk(dir, func(rel, _ string) {
		base := strings.ToUpper(filepath.Base(rel))
		if (strings.HasPrefix(base, "LICENSE") || strings.HasPrefix(base, "COPYING")) &&
			(best == "" || strings.Count(rel, "/") < strings.Count(best, "/")) {
			best = rel
		}
	})
	return best
}

// walk calls fn for every plain file of dir with a usable path, in lexical order.
func walk(dir string, fn func(rel, path string)) {
	// unreadable entries are simply not found
	_ = filepath.WalkDir(dir, func(path string, e os.DirEntry, err error) error {
		if err != nil || !e.Type().IsRegular() {
			return nil
		}
		if rel, err := filepath.Rel(dir, path); err == nil && clean(rel) == rel {
			fn(filepath.ToSlash(rel), path)
		}
		return nil
	})
}
