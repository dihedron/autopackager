package scaffold

import (
	"cmp"
	"context"
	"io/fs"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/dihedron/autopackager/internal/descriptor"
	"github.com/dihedron/autopackager/internal/source"
	"github.com/dihedron/autopackager/internal/version"
)

const defaultKey = "upstream.asc"

var (
	// shortcut: double quoted links only, no <base href>; interactive users can correct
	hrefRE   = regexp.MustCompile(`href="([^"]*)"`)
	dottedRE = regexp.MustCompile(`[0-9]+(?:\.[0-9]+)+`)
	// names of lists covering several downloads
	sumsRE = regexp.MustCompile(`(?i)((checksums?|sha-?(256|512)(sums?)?|shasums(256|512)?)(\.txt)?|\.sha(256|512))$`)
)

type link struct {
	href string // as the page writes it, which patterns must match
	url  *url.URL
	name string // last element of the path
}

// links returns the HTTPS links of a page.
func (r *run) links(ctx context.Context, page string) []link {
	base, err := url.Parse(page)
	var b []byte
	if err == nil {
		b, err = source.Document(ctx, r.Client, page)
	}
	if err != nil {
		slog.Warn("upstream not readable: its values must be filled in", "url", page, "error", err)
		return nil
	}
	var out []link
	for _, m := range hrefRE.FindAllSubmatch(b, -1) {
		ref, err := url.Parse(string(m[1]))
		if err != nil {
			continue
		}
		u := base.ResolveReference(ref)
		if u.Scheme != "https" || u.RawQuery != "" {
			continue
		}
		p := u.EscapedPath()
		trimmed := strings.TrimSuffix(p, "/")
		out = append(out, link{string(m[1]), u, trimmed[strings.LastIndex(trimmed, "/")+1:]})
	}
	return out
}

// shape is a kind of link differing from its siblings only by the version.
type shape struct {
	text     string // the link with the version cut out
	pattern  string // expression finding the version of such links in a page
	versions map[string]link
	highest  version.Version
}

// shapes groups the links holding a version, the group with most versions first.
func shapes(links []link) []*shape {
	found := map[string]*shape{}
	for _, l := range links {
		all := dottedRE.FindAllString(l.href, -1)
		if len(all) == 0 {
			continue
		}
		s := all[len(all)-1] // names such as kafka_2.13-4.4.0 end with the release
		v, err := version.Parse(s)
		if err != nil {
			continue
		}
		parts := strings.Split(l.href, s)
		text := strings.Join(parts, "\x00")
		g := found[text]
		if g == nil {
			expression := `href="`
			for i, p := range parts {
				switch i {
				case 0:
				case 1:
					expression += `(?P<version>[0-9.]+)`
				default:
					expression += `[0-9.]+`
				}
				expression += regexp.QuoteMeta(p)
			}
			g = &shape{text: text, pattern: expression + `"`, versions: map[string]link{}, highest: v}
			found[text] = g
		}
		g.versions[s] = l
		if v.Compare(g.highest) > 0 {
			g.highest = v
		}
	}
	var out []*shape
	for _, g := range found {
		out = append(out, g)
	}
	slices.SortFunc(out, func(a, b *shape) int {
		return cmp.Or(cmp.Compare(len(b.versions), len(a.versions)),
			cmp.Compare(len(a.text), len(b.text)), strings.Compare(a.text, b.text))
	})
	return out
}

func isArchive(name string) bool {
	return descriptor.ValidDownload("https://host/" + name)
}

// webGuess is what the pages tell about a web upstream.
type webGuess struct {
	pattern, series, folder, release string
	linux, windows                   assets // templates are download addresses
	signature, checksums, sumsSigned string
	names                            []string // files of the highest version
}

// guessWeb reads the index and, when it lists folders, the one of the highest version.
func (r *run) guessWeb(ctx context.Context, index string) (g webGuess) {
	top := r.links(ctx, index)
	groups := shapes(top)
	if len(groups) == 0 {
		return g
	}
	first := groups[0]
	highest := first.highest.String()
	g.pattern, g.release = first.pattern, highest
	files, series := top, ""
	if l := first.versions[highest]; strings.HasSuffix(l.url.Path, "/") {
		files = r.links(ctx, l.url.String())
		// longer versions in the folder: it holds one series of releases
		var inner []*shape
		for _, s := range shapes(files) {
			if strings.HasPrefix(s.highest.String(), highest+".") {
				inner = append(inner, s)
			}
		}
		if len(inner) > 0 {
			rank := func(s *shape) int {
				name := s.versions[s.highest.String()].name
				switch {
				case isArchive(name) && strings.Contains(strings.ToLower(name), "linux"):
					return 0
				case isArchive(name):
					return 1
				}
				return 2
			}
			slices.SortStableFunc(inner, func(a, b *shape) int { return cmp.Compare(rank(a), rank(b)) })
			series = highest
			g.series = strings.Replace(first.pattern, "(?P<version>", "(?P<series>", 1)
			g.folder = strings.Replace(l.url.String(), highest, "{series}", 1)
			g.pattern, g.release = inner[0].pattern, inner[0].highest.String()
		}
	}
	byName := map[string]string{} // file name -> address
	for _, l := range files {
		if _, seen := byName[l.name]; !seen && l.name != "" && !strings.HasSuffix(l.url.Path, "/") {
			byName[l.name] = l.url.String()
			if strings.Contains(l.name, g.release) {
				g.names = append(g.names, l.name)
			}
		}
	}
	sample := ""
	address := func(system string) assets {
		found := pickAssets(g.names, g.release, system)
		if found.template == "" && system == "linux" { // some ship zip files there too
			found = pickExtension(g.names, g.release, system, ".zip")
		}
		if found.template == "" && system == "linux" {
			found.template = strings.ReplaceAll(portable(g.names), g.release, "{version}")
		}
		if found.template == "" {
			return assets{}
		}
		arch := ""
		for _, a := range architectures {
			if found.arch[a] != "" {
				arch = found.arch[a]
				break
			}
		}
		name := descriptor.Expand(found.template, descriptor.Values{Version: g.release, Arch: arch})
		full, ok := byName[name]
		if !ok {
			return assets{}
		}
		if sample == "" {
			sample = name
		}
		return assets{addressTemplate(full, g.release, series, found.template), found.arch}
	}
	g.linux, g.windows = address("linux"), address("windows")
	if sample == "" {
		return g
	}
	for _, extension := range []string{".asc", ".sig"} {
		if _, ok := byName[sample+extension]; ok && g.signature == "" {
			g.signature = "{url}" + extension
		}
	}
	for _, extension := range []string{".sha512", ".sha256", ".sha256sum"} {
		if _, ok := byName[sample+extension]; ok && g.checksums == "" {
			g.checksums = "{url}" + extension
		}
	}
	if g.checksums != "" {
		return g
	}
	var lists []string
	for name := range byName {
		if sumsRE.MatchString(name) && !strings.HasPrefix(name, sample) {
			lists = append(lists, name)
		}
	}
	// prefer the list of this release, then the shortest name
	slices.SortFunc(lists, func(a, b string) int {
		other := func(s string) int {
			if strings.Contains(s, g.release) {
				return 0
			}
			return 1
		}
		return cmp.Or(cmp.Compare(other(a), other(b)), cmp.Compare(len(a), len(b)), strings.Compare(a, b))
	})
	if len(lists) == 0 {
		return g
	}
	list := lists[0]
	g.checksums = addressTemplate(byName[list], g.release, series, strings.ReplaceAll(list, g.release, "{version}"))
	// .sig first: an .asc beside a list is often a clear signed copy
	for _, extension := range []string{".sig", ".asc"} {
		if full, ok := byName[list+extension]; ok && g.sumsSigned == "" {
			g.sumsSigned = addressTemplate(full, g.release, series, strings.ReplaceAll(list+extension, g.release, "{version}"))
		}
	}
	return g
}

// portable picks the one archive of a release that names no operating system, as Java
// programs ship; a binary distribution is preferred over sources.
func portable(names []string) string {
	var all, bin []string
	for _, n := range names {
		if !isArchive(n) || systems["windows"].name.MatchString(n) || otherSystemRE.MatchString(n) {
			continue
		}
		all = append(all, n)
		if strings.Contains(n, "-bin") {
			bin = append(bin, n)
		}
	}
	switch {
	case len(bin) == 1:
		return bin[0]
	case len(all) == 1:
		return all[0]
	}
	return ""
}

var otherSystemRE = regexp.MustCompile(`(?i)(darwin|macos|osx|freebsd|netbsd|openbsd|aix|sunos|solaris)`)

// addressTemplate writes the release, and the series folder, of the address full as
// placeholders; name is the template of its last element.
func addressTemplate(full, release, series, name string) string {
	folder := full[:strings.LastIndex(full, "/")+1]
	start := len("https://")
	i := strings.Index(folder[start:], "/")
	if i < 0 {
		return full
	}
	host, path := folder[:start+i], folder[start+i:]
	path = strings.ReplaceAll(path, release, "{version}")
	if series != "" {
		parts := append(strings.Split(release, "."), "0")
		switch series {
		case parts[0] + "." + parts[1]:
			path = strings.ReplaceAll(path, series, "{major}.{minor}")
		case parts[0]:
			path = strings.ReplaceAll(path, series, "{major}")
		}
	}
	return host + path + name
}

// web asks for the values of a web upstream, guessed from its pages.
func (r *run) web(ctx context.Context, ask asker, v *values) (release string, linux, windows assets) {
	var g webGuess
	if descriptor.ValidURL(v.Index) {
		g = r.guessWeb(ctx, v.Index)
	}
	pattern := func(group string) func(string) bool {
		return func(s string) bool { return descriptor.ValidPattern(s, group) }
	}
	optional := func(valid func(string) bool) func(string) bool {
		return func(s string) bool { return s == none || valid(s) }
	}
	orNone := func(s string) string { return cmp.Or(s, none) }
	empty := func(s string) string {
		if s == none {
			return ""
		}
		return s
	}
	if g.series != "" {
		v.Series = ask("Pattern finding the series folders on the index", g.series, "<version pattern>", pattern("series"))
		v.Folder = ask("Folder address, with {series}", g.folder, "<index address>", descriptor.ValidFolder)
	}
	v.Pattern = ask("Pattern finding the versions", g.pattern, "<version pattern>", pattern("version"))
	if r.In != nil && len(g.names) > 0 {
		r.show("Files of "+g.release+" (write the version as {version} and the architecture as {arch}):", g.names)
	}
	v.LinuxAsset = ask("Linux download address (.tar.gz, .tar.xz or .zip)", g.linux.template, "<linux address>", descriptor.ValidDownload)
	v.WindowsAsset = ask(`Windows download address (.zip), or "none" for no MSI`, orNone(g.windows.template), "<windows address>",
		optional(descriptor.ValidDownload))
	v.Windows = v.WindowsAsset != none
	v.Signature = empty(ask(`Signature address ({url} is the download), or "none"`, orNone(g.signature), "<signature address>",
		optional(descriptor.ValidVerification)))
	// without a signature a checksums file is the only verification
	suggested := g.checksums
	if suggested == "" && v.Signature != "" {
		suggested = none
	}
	v.Checksums = empty(ask(`Checksums file address, or "none"`, suggested, "<checksums address>", func(s string) bool {
		return (s == none && v.Signature != "") || descriptor.ValidVerification(s)
	}))
	if v.Checksums != "" && !strings.HasPrefix(v.Checksums, "{url}") {
		v.SumsSignature = empty(ask(`Signature of the checksums file, or "none"`, orNone(g.sumsSigned), "<signature address>",
			optional(descriptor.ValidVerification)))
	}
	if v.Signature != "" || v.SumsSignature != "" {
		v.Key = ask("Upstream key file in this repository", defaultKey, "<key file>", descriptor.ValidPath)
	}
	// an address without {arch} serves every architecture: keep both
	for _, a := range []*assets{&g.linux, &g.windows} {
		if !strings.Contains(a.template, "{arch}") && a.template != "" {
			a.arch = map[string]string{"amd64": "amd64", "arm64": "arm64"}
		}
	}
	return g.release, g.linux, g.windows
}

// webUpstream is the upstream section used to inspect the archives: only what can be
// verified now. A signature counts once its key file is there.
func (r *run) webUpstream(v values) (descriptor.Upstream, bool) {
	u := descriptor.Upstream{Type: "web", Index: v.Index, Version: v.Pattern,
		URL: map[string]string{"linux": v.LinuxAsset, "windows": v.WindowsAsset}}
	_, err := fs.Stat(os.DirFS(r.Dir), filepath.ToSlash(v.Key))
	key := v.Key != "" && err == nil
	if v.Signature != "" && key {
		u.Verify = append(u.Verify, descriptor.Verification{Type: "signature", URL: v.Signature, Key: v.Key})
	}
	if v.Checksums != "" && !slices.Contains(descriptor.Placeholders, v.Checksums) {
		check := descriptor.Verification{Type: "checksums-file", URL: v.Checksums}
		if v.SumsSignature != "" && key {
			check.Signature, check.Key = v.SumsSignature, v.Key
		}
		u.Verify = append(u.Verify, check)
	}
	return u, len(u.Verify) > 0 && !slices.Contains(descriptor.Placeholders, v.LinuxAsset)
}
