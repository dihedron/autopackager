// Package descriptor loads and validates autopackage.yaml (SPEC-001 §3).
// The file steers what ends up in packages installed as root, so anything not
// explicitly allowed is rejected.
package descriptor

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/goreleaser/nfpm/v2"
	"go.yaml.in/yaml/v3"
)

const (
	// APIVersion is the only supported descriptor version.
	APIVersion = "autopackager/v1"
	// UpstreamPrefix marks a content source inside the extracted download.
	UpstreamPrefix = "upstream:"

	maxSize = 1 << 20
)

// Descriptor is a validated autopackage.yaml.
type Descriptor struct {
	APIVersion    string                  `yaml:"apiVersion"`
	Upstream      Upstream                `yaml:"upstream"`
	Architectures map[string]Architecture `yaml:"architectures"`
	Release       Release                 `yaml:"release"`
	PackageNode   yaml.Node               `yaml:"package"`
	Test          Test                    `yaml:"test"`

	// Package is PackageNode in nFPM's own schema.
	Package *nfpm.Config `yaml:"-"`
}

// Upstream tells where releases come from and how to verify them.
type Upstream struct {
	Type  string            `yaml:"type"`
	Repo  string            `yaml:"repo"`
	Tag   string            `yaml:"tag"`
	Asset map[string]string `yaml:"asset"` // by operating system

	// the web source (SPEC-004)
	Index   string            `yaml:"index"`
	Series  string            `yaml:"series"`
	Folder  string            `yaml:"folder"`
	Version string            `yaml:"version"`
	URL     map[string]string `yaml:"url"` // by operating system

	Age    *time.Duration `yaml:"minAge"`
	Verify []Verification `yaml:"verify"`
}

// Verification is one check every downloaded file must pass.
type Verification struct {
	Type  string `yaml:"type"`
	Asset string `yaml:"asset"` // github

	// web: the checksums file or signature, the signature of a checksums file, and
	// the file of the packaging repository holding the signer's public key
	URL       string `yaml:"url"`
	Signature string `yaml:"signature"`
	Key       string `yaml:"key"`
}

// Architecture maps a package architecture to upstream and file names.
type Architecture struct {
	Upstream map[string]string `yaml:"upstream"` // by operating system
	Name     string            `yaml:"name"`
}

// Release describes what the packaging repository publishes.
type Release struct {
	Tag     string   `yaml:"tag"`
	Asset   string   `yaml:"asset"`
	Formats []string `yaml:"formats"`
}

// Test is the command run after installing a package.
type Test struct {
	Command []string `yaml:"command"`
	Expect  string   `yaml:"expect"`
}

// Values replace the placeholders of a template.
type Values struct{ Version, Tag, Arch, ArchName, Major, Minor, URL, Series string }

// Expand replaces the placeholders of an already validated template.
func Expand(template string, v Values) string {
	return strings.NewReplacer("{version}", v.Version, "{tag}", v.Tag,
		"{arch}", v.Arch, "{arch_name}", v.ArchName, "{major}", v.Major, "{minor}", v.Minor,
		"{url}", v.URL, "{series}", v.Series).Replace(template)
}

// MinAge is how old an upstream release must be before it is packaged.
func (d *Descriptor) MinAge() time.Duration {
	switch {
	case d.Upstream.Age != nil:
		return *d.Upstream.Age
	case d.Upstream.Type == "github":
		return 24 * time.Hour
	}
	return 0
}

// Parse decodes and validates a descriptor.
func Parse(b []byte) (*Descriptor, error) {
	if len(b) > maxSize {
		return nil, fmt.Errorf("descriptor larger than %d bytes", maxSize)
	}
	var raw yaml.Node
	if err := yaml.Unmarshal(b, &raw); err == nil { // decoding errors are reported below
		if err := unfilled(&raw); err != nil {
			return nil, err
		}
	}
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	var d Descriptor
	if err := dec.Decode(&d); err != nil {
		return nil, fmt.Errorf("decoding descriptor: %w", err)
	}
	if err := dec.Decode(new(yaml.Node)); !errors.Is(err, io.EOF) {
		return nil, errors.New("descriptor must hold exactly one YAML document")
	}
	if d.APIVersion != APIVersion {
		return nil, fmt.Errorf("apiVersion must be %q", APIVersion)
	}
	systems, err := d.checkRelease()
	if err != nil {
		return nil, err
	}
	if err := d.checkUpstream(systems); err != nil {
		return nil, err
	}
	if err := d.checkPackage(); err != nil {
		return nil, err
	}
	if len(d.Test.Command) == 0 || d.Test.Command[0] == "" {
		return nil, errors.New("test.command is required")
	}
	if strings.ContainsAny(placeholders.Replace(d.Test.Expect), "{}") {
		return nil, errors.New("test.expect: unknown placeholder")
	}
	return &d, nil
}

var (
	placeholders = strings.NewReplacer("{version}", "")
	// no separators, globs, spaces or shell characters in names and tags
	nameRE = regexp.MustCompile(`^[A-Za-z0-9_+][A-Za-z0-9._+-]*$`)
	repoRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*/[A-Za-z0-9._-]*[A-Za-z0-9_-][A-Za-z0-9._-]*$`)
	pkgRE  = regexp.MustCompile(`^[a-z0-9][a-z0-9+.-]+$`)
	guidRE = regexp.MustCompile(`^\{[0-9A-F]{8}-[0-9A-F]{4}-[0-9A-F]{4}-[0-9A-F]{4}-[0-9A-F]{12}\}$`)
)

// checkTemplate validates a name or tag holding placeholders.
func checkTemplate(field, template string, allowed, required []string) error {
	for _, r := range required {
		if !strings.Contains(template, "{"+r+"}") {
			return fmt.Errorf("%s must contain {%s}", field, r)
		}
	}
	plain := template
	for _, a := range allowed {
		plain = strings.ReplaceAll(plain, "{"+a+"}", "x")
	}
	if strings.ContainsAny(plain, "{}") {
		return fmt.Errorf("%s: unknown placeholder in %q", field, template)
	}
	if !nameRE.MatchString(plain) {
		return fmt.Errorf("%s: invalid value %q", field, template)
	}
	return nil
}

// ValidTemplate reports whether a name or tag holds only the allowed placeholders
// and holds the required ones.
func ValidTemplate(template string, allowed, required []string) bool {
	return checkTemplate("", template, allowed, required) == nil
}

// ValidRepo reports whether s is a GitHub "owner/name".
func ValidRepo(s string) bool { return repoRE.MatchString(s) }

// ValidPackageName reports whether s can name a package.
func ValidPackageName(s string) bool { return pkgRE.MatchString(s) }

// ValidName reports whether s can be an architecture or file name.
func ValidName(s string) bool { return nameRE.MatchString(s) }

// ValidGUID reports whether s can be an MSI upgrade code.
func ValidGUID(s string) bool { return guidRE.MatchString(s) }

// ValidPath reports whether s can be a content source inside a download.
func ValidPath(s string) bool {
	return filepath.IsLocal(s) && !strings.ContainsAny(placeholdersInSource(s, true), `{}[]*?\$`)
}

// placeholdersInSource replaces with a plain letter the placeholders a content source
// inside a download may hold; golang has no upstream architecture names.
func placeholdersInSource(s string, arch bool) string {
	s = strings.ReplaceAll(s, "{version}", "x")
	if arch {
		s = strings.ReplaceAll(s, "{arch}", "x")
	}
	return s
}

// checkRelease validates the release section and returns the operating systems
// whose upstream files the formats need.
func (d *Descriptor) checkRelease() ([]string, error) {
	r := d.Release
	if err := checkTemplate("release.tag", r.Tag, []string{"version"}, []string{"version"}); err != nil {
		return nil, err
	}
	if err := checkTemplate("release.asset", r.Asset, []string{"version", "arch_name"}, []string{"version", "arch_name"}); err != nil {
		return nil, err
	}
	if len(r.Formats) == 0 {
		return nil, errors.New("release.formats is required")
	}
	var systems []string
	for i, f := range r.Formats {
		system := "linux"
		switch f {
		case "deb", "rpm", "apk":
		case "msi":
			system = "windows"
		default:
			return nil, fmt.Errorf("release.formats: unsupported format %q", f)
		}
		if slices.Contains(r.Formats[:i], f) {
			return nil, fmt.Errorf("release.formats: %q listed twice", f)
		}
		if !slices.Contains(systems, system) {
			systems = append(systems, system)
		}
	}
	return systems, nil
}

func (d *Descriptor) checkUpstream(systems []string) error {
	u := d.Upstream
	if d.MinAge() < 0 {
		return errors.New("upstream.minAge must not be negative")
	}
	if len(d.Architectures) == 0 {
		return errors.New("architectures is required")
	}
	for arch, a := range d.Architectures {
		if arch != "amd64" && arch != "arm64" {
			return fmt.Errorf("architectures: unsupported architecture %q", arch)
		}
		if !nameRE.MatchString(a.Name) {
			return fmt.Errorf("architectures.%s.name: invalid value %q", arch, a.Name)
		}
	}
	switch u.Type {
	case "golang":
		if u.Repo != "" || u.Tag != "" || u.Asset != nil || u.Verify != nil || u.hasWeb() {
			return errors.New("upstream: golang takes no repo, tag, asset, verify or web fields (they are built in)")
		}
		for arch, a := range d.Architectures {
			if a.Upstream != nil {
				return fmt.Errorf("architectures.%s.upstream: golang uses its own names", arch)
			}
		}
		return nil
	case "web":
		return d.checkWeb(systems)
	case "github":
	default:
		return fmt.Errorf("upstream.type: unsupported source %q", u.Type)
	}
	if u.hasWeb() {
		return errors.New("upstream: index, series, folder, version and url belong to the web source")
	}
	if !repoRE.MatchString(u.Repo) {
		return fmt.Errorf("upstream.repo: invalid repository %q", u.Repo)
	}
	if err := checkTemplate("upstream.tag", u.Tag, []string{"version"}, []string{"version"}); err != nil {
		return err
	}
	all := []string{"version", "tag", "arch", "arch_name"}
	for system, asset := range u.Asset {
		if system != "linux" && system != "windows" {
			return fmt.Errorf("upstream.asset: unknown operating system %q", system)
		}
		if err := checkTemplate("upstream.asset."+system, asset, all, nil); err != nil {
			return err
		}
	}
	for _, system := range systems {
		if u.Asset[system] == "" {
			return fmt.Errorf("upstream.asset.%s is required by release.formats", system)
		}
	}
	if err := d.checkTargets(systems); err != nil {
		return err
	}
	if len(u.Verify) == 0 {
		return errors.New("upstream.verify: at least one verification is required")
	}
	for _, v := range u.Verify {
		if v.URL != "" || v.Signature != "" || v.Key != "" {
			return errors.New("upstream.verify: url, signature and key belong to the web source")
		}
		switch {
		case v.Type == "github-digest" && v.Asset == "":
		case v.Type == "checksums-file":
			if err := checkTemplate("upstream.verify.asset", v.Asset, all, nil); err != nil {
				return err
			}
		default:
			return fmt.Errorf("upstream.verify: invalid verification %q", v.Type)
		}
	}
	return nil
}

// Builds reports whether there is an upstream build of the system for the architecture.
// golang knows its own builds; the other sources have one per key of
// architectures.<arch>.upstream.
func (d *Descriptor) Builds(system, arch string) bool {
	a, ok := d.Architectures[arch]
	if !ok || d.Upstream.Type == "golang" {
		return ok
	}
	_, ok = a.Upstream[system]
	return ok
}

// checkTargets validates the upstream names of the architectures. A system may be
// missing for some of them, but a misspelled one must not silently drop packages.
func (d *Descriptor) checkTargets(systems []string) error {
	for arch, a := range d.Architectures {
		for system, name := range a.Upstream {
			if system != "linux" && system != "windows" {
				return fmt.Errorf("architectures.%s.upstream: unknown operating system %q", arch, system)
			}
			if !nameRE.MatchString(name) {
				return fmt.Errorf("architectures.%s.upstream.%s: invalid value %q", arch, system, name)
			}
		}
		if !slices.ContainsFunc(systems, func(s string) bool { return d.Builds(s, arch) }) {
			return fmt.Errorf("architectures.%s.upstream: no operating system that release.formats needs", arch)
		}
	}
	for _, system := range systems {
		if !slices.ContainsFunc(slices.Collect(maps.Keys(d.Architectures)), func(a string) bool { return d.Builds(system, a) }) {
			return fmt.Errorf("architectures: none has upstream.%s, required by release.formats", system)
		}
	}
	return nil
}

func (d *Descriptor) checkPackage() error {
	if d.PackageNode.Kind != yaml.MappingNode {
		return errors.New("package is required")
	}
	// checked on the raw tree: nFPM expands the environment while parsing
	if err := checkNode(&d.PackageNode, "package", false); err != nil {
		return err
	}
	c, err := d.Config()
	if err != nil {
		return err
	}
	if !pkgRE.MatchString(c.Name) {
		return fmt.Errorf("package.name: invalid value %q", c.Name)
	}
	d.Package = c
	contents := slices.Clone(c.Contents)
	for format, o := range c.Overrides {
		if !slices.Contains([]string{"deb", "rpm", "apk", "msi"}, format) {
			return fmt.Errorf("package.overrides: unsupported override %q", format)
		}
		contents = append(contents, o.Contents...)
	}
	for _, f := range contents {
		if f.Type == "dir" || f.Type == "ghost" || f.Type == "symlink" {
			continue // nothing is read from src
		}
		if !d.localSource(f.Source) {
			return fmt.Errorf("package.contents: src %q must be a relative path inside the repository or the download", f.Source)
		}
	}
	shortcuts := slices.Clone(c.MSI.Shortcuts)
	for _, o := range c.Overrides {
		shortcuts = append(shortcuts, o.MSI.Shortcuts...)
	}
	for _, s := range shortcuts {
		if s.Icon != "" && !d.localSource(s.Icon) {
			return fmt.Errorf("package.msi.shortcuts: icon %q must be a relative path inside the repository or the download", s.Icon)
		}
	}
	if err := checkPath(c.MSI.Environment); err != nil {
		return err
	}
	for _, o := range c.Overrides {
		if err := checkPath(o.MSI.Environment); err != nil {
			return err
		}
	}
	if !slices.Contains(d.Release.Formats, "msi") {
		return nil
	}
	msi := c.Overrides["msi"]
	if c.Scripts != (nfpm.Scripts{}) || (msi != nil && msi.Scripts != (nfpm.Scripts{})) {
		return errors.New("package: MSI scripts are not supported; put scripts under overrides.deb, rpm or apk")
	}
	if msi == nil || len(msi.Contents) == 0 {
		return errors.New("package.overrides.msi.contents is required for msi")
	}
	if !guidRE.MatchString(c.MSI.UpgradeCode) {
		return errors.New("package.msi.upgrade_code must be a braced uppercase GUID")
	}
	return nil
}

// localSource reports whether a file nFPM reads is named by a path inside the
// repository or the download.
// shortcut: lexical check only; the build must also resolve symlinks (T5).
func (d *Descriptor) localSource(source string) bool {
	path, downloaded := strings.CutPrefix(source, UpstreamPrefix)
	if downloaded { // folders there are often named after what they hold
		path = placeholdersInSource(path, d.Upstream.Type != "golang")
	}
	// braces and classes could glob their way out of a lexically local path
	return filepath.IsLocal(path) && !strings.ContainsAny(path, `{}[]\`)
}

// checkPath allows only appending a folder of the product to the Windows PATH: replacing
// it breaks the machine, and a folder users can write to lets them hijack commands (T16).
func checkPath(vars []nfpm.MSIEnvironment) error {
	for _, v := range vars {
		if !strings.EqualFold(v.Name, "PATH") {
			continue
		}
		sub, ok := strings.CutPrefix(v.Value, "[INSTALLFOLDER]")
		if !strings.EqualFold(v.Mode, "append") || !ok || strings.ContainsAny(sub, "[];%") || strings.Contains(sub, "..") {
			return errors.New("package.msi.environment: PATH can only get [INSTALLFOLDER] or a folder below it, with mode append")
		}
	}
	return nil
}

// Config returns a fresh copy of the package section in nFPM's schema.
func (d *Descriptor) Config() (*nfpm.Config, error) {
	b, err := yaml.Marshal(&d.PackageNode)
	if err != nil {
		return nil, fmt.Errorf("package: %w", err)
	}
	c, err := nfpm.ParseWithEnvMapping(bytes.NewReader(b), func(string) string { return "" })
	if err != nil {
		return nil, fmt.Errorf("package: %w", err)
	}
	return &c, nil
}

// checkNode rejects what only the tool may set and what would read the runner's
// environment or files outside the repository.
func checkNode(n *yaml.Node, path string, isFile bool) error {
	switch n.Kind {
	case yaml.AliasNode: // would move a value past the checks of its new place
		return fmt.Errorf("%s: YAML alias is not allowed", path)
	case yaml.ScalarNode:
		switch n.ShortTag() { // others, e.g. !!binary, decode to something else
		case "!!str", "!!int", "!!float", "!!bool", "!!timestamp":
		case "!!null": // nFPM 2.49.0 panics on empty entries
			return fmt.Errorf("%s: empty value is not allowed", path)
		case "!!merge":
			return fmt.Errorf("%s: YAML merge key is not allowed", path)
		default:
			return fmt.Errorf("%s: YAML tag %s is not allowed", path, n.ShortTag())
		}
		if strings.Contains(n.Value, "$") {
			return fmt.Errorf("%s: \"$\" is not allowed (no environment expansion)", path)
		}
		if isFile && (!filepath.IsLocal(n.Value) || strings.HasPrefix(n.Value, UpstreamPrefix)) {
			return fmt.Errorf("%s: script and changelog files must be inside the repository, not %q", path, n.Value)
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			if err := checkNode(n.Content[i], path, false); err != nil {
				return err
			}
			key := n.Content[i].Value
			switch key {
			case "signature", "arch", "expand":
				return fmt.Errorf("%s.%s is set by autopackager or not allowed", path, key)
			case "version", "release", "platform", "prerelease", "version_metadata":
				if path == "package" || path == "package.msi" {
					return fmt.Errorf("%s.%s is set by autopackager", path, key)
				}
			case "archlinux", "ipk", "msix", "srpm":
				if path == "package" {
					return fmt.Errorf("%s.%s: unsupported format", path, key)
				}
			}
			file := isFile || key == "scripts" || key == "changelog"
			if err := checkNode(n.Content[i+1], path+"."+key, file); err != nil {
				return err
			}
		}
	default:
		for _, c := range n.Content {
			if err := checkNode(c, path, isFile); err != nil {
				return err
			}
		}
	}
	return nil
}
