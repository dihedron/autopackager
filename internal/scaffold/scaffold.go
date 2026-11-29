// Package scaffold writes the descriptor and the workflow of a new packaging
// repository from what it can find about the upstream project (SPEC-003).
package scaffold

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/mail"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"text/template"

	"go.yaml.in/yaml/v3"

	"github.com/dihedron/autopackager/internal/archive"
	"github.com/dihedron/autopackager/internal/descriptor"
	"github.com/dihedron/autopackager/internal/source"
	"github.com/dihedron/autopackager/internal/version"
)

//go:embed templates
var files embed.FS

const (
	workflow = ".github/workflows/package.yml"
	profile  = "etc/google-golang.sh"
	none     = "none"
)

var shaRE = regexp.MustCompile(`^[0-9a-f]{40}$`)

// Keys is the key setup that may end an interactive run.
type Keys interface {
	Generate(dir, name, maintainer string) error
	Publish(from, repo, name string) error
	Upload(ctx context.Context, from, name string, confirm func(repo string) bool) error
}

// Options say where to write and where to look.
type Options struct {
	Dir      string // packaging repository
	File     string // descriptor, relative to Dir
	Upstream string // as ParseUpstream accepts it; guessed from the directory name if empty
	Pin      string // commit of autopackager the workflow calls, if known
	// PinVersion is the release of Pin, written as a comment.
	PinVersion string
	Replace    bool
	Client     *http.Client // reads web upstreams; nil means the default one

	GitName, GitEmail string
	GH                func(ctx context.Context, args ...string) ([]byte, error)
	Source            func(d *descriptor.Descriptor, dir string) source.Source

	In       io.Reader // nil: not interactive
	Out      io.Writer
	WithKeys bool // set up the signing keys at the end; interactive only
	Keys     Keys
	Home     string // where the key directory is proposed
}

// Result lists what was written and what is left to fill in.
type Result struct {
	Files        []string
	Placeholders []string
}

type architecture struct{ Arch, Linux, Windows, Name string }

// values fill the templates.
type values struct {
	Name, Command                   string
	Golang, Windows, Digest         bool
	Repo, Tag                       string
	LinuxAsset, WindowsAsset        string
	Checksums                       string
	Web                             bool
	Index, Series, Folder, Pattern  string
	Signature, SumsSignature, Key   string
	Architectures                   []architecture
	ReleaseTag, ReleaseAsset        string
	Formats                         []string
	Maintainer                      string
	Description, Vendor             string
	Homepage, License               string
	Binary, WindowsBinary           string
	LicenseFile, WindowsLicense     string
	UpgradeCode                     string
	TestCommand                     []string
	Expect, Pin, PinVersion, Minute string
}

type run struct {
	Options
	in   *bufio.Reader
	code string // upgrade code of the descriptor being replaced
}

// ask returns the value of one field. Without interaction it is the guess, or the
// placeholder if the guess is not valid. Interactively the user is asked until the
// answer is valid, the guess being the default.
func (r *run) ask(label, guess, placeholder string, valid func(string) bool) (string, error) {
	ok := guess != "" && valid(guess)
	if r.In == nil {
		if ok {
			return guess, nil
		}
		return placeholder, nil
	}
	for {
		if ok {
			fmt.Fprintf(r.Out, "%s [%s]: ", label, guess)
		} else {
			fmt.Fprintf(r.Out, "%s: ", label)
		}
		answer, err := r.line()
		if err != nil {
			return "", err
		}
		if answer == "" && ok {
			return guess, nil
		}
		if answer != "" && valid(answer) {
			return answer, nil
		}
		fmt.Fprintln(r.Out, "not a valid value")
	}
}

func (r *run) line() (string, error) {
	s, err := r.in.ReadString('\n')
	if err != nil {
		return "", fmt.Errorf("reading the answer: %w", err)
	}
	return strings.TrimSpace(s), nil
}

// yes asks a question whose default answer is no.
func (r *run) yes(question string) (bool, error) {
	fmt.Fprintf(r.Out, "%s [y/N]: ", question)
	answer, err := r.line()
	return strings.EqualFold(answer, "y"), err
}

func text(s string) bool { return s == clean(s) && s != "" }

func pattern_(allowed, required []string) func(string) bool {
	return func(s string) bool { return descriptor.ValidTemplate(s, allowed, required) }
}

// ParseUpstream reads TYPE[:SPEC] and returns "golang", the GitHub "owner/name" or
// the address of the web page.
func ParseUpstream(s string) (string, error) {
	kind, spec, found := strings.Cut(s, ":")
	switch {
	case s == "golang":
		return s, nil
	case kind == "github" && descriptor.ValidRepo(spec):
		return spec, nil
	case kind == "web" && descriptor.ValidURL(spec):
		return spec, nil
	case found && kind == "gitlab":
		return "", fmt.Errorf("upstream %q: %s is not supported yet", s, kind)
	}
	return "", fmt.Errorf("upstream %q: expected github:OWNER/NAME, golang or web:https://...", s)
}

// Run generates the files of a packaging repository in o.Dir.
func Run(ctx context.Context, o Options) (Result, error) {
	r := &run{Options: o}
	if o.In != nil {
		r.in = bufio.NewReader(o.In)
	}
	if err := r.writable(o.File, workflow); err != nil {
		return Result{}, err
	}
	var err error
	if r.code, err = upgradeCode(filepath.Join(o.Dir, o.File)); err != nil {
		return Result{}, err
	}
	v, err := r.collect(ctx)
	if err != nil {
		return Result{}, err
	}
	out, err := r.render(v)
	if err != nil {
		return Result{}, err
	}
	names := []string{o.File, workflow}
	if v.Golang {
		// the package adds this file of ours; an existing one is the user's
		if _, err := os.Lstat(filepath.Join(o.Dir, profile)); errors.Is(err, fs.ErrNotExist) {
			if err := r.writable(profile); err != nil {
				return Result{}, err
			}
			script, err := files.ReadFile("templates/golang.sh")
			if err != nil {
				return Result{}, err
			}
			names, out[profile] = append(names, profile), script
		}
	}
	var result Result
	for _, name := range names {
		for _, p := range descriptor.Placeholders {
			if bytes.Contains(out[name], []byte(p)) && !slices.Contains(result.Placeholders, p) {
				result.Placeholders = append(result.Placeholders, p)
			}
		}
	}
	if o.In != nil {
		for _, name := range names {
			fmt.Fprintf(o.Out, "\n--- %s\n%s", name, out[name])
		}
		ok, err := r.yes("Write these files?")
		if err != nil {
			return Result{}, err
		}
		if !ok {
			return Result{}, errors.New("nothing written")
		}
	}
	for _, name := range names {
		if err := write(filepath.Join(o.Dir, name), out[name]); err != nil {
			return result, err
		}
		result.Files = append(result.Files, name)
	}
	if v.Key != "" {
		if _, err := os.Stat(filepath.Join(o.Dir, v.Key)); errors.Is(err, fs.ErrNotExist) {
			fmt.Fprintf(o.Out, "\nSave the public key upstream signs with as %s, check its fingerprint and commit it.\n", v.Key)
		}
	}
	if o.In != nil && o.WithKeys {
		return result, r.keys(ctx, v)
	}
	return result, nil
}

// upgradeCode returns the code of an existing descriptor, empty if there is none:
// changing it would install the next release beside the previous one.
func upgradeCode(path string) (string, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	var document yaml.Node
	if err == nil {
		err = yaml.Unmarshal(b, &document)
	}
	if err != nil {
		return "", fmt.Errorf("%s: cannot keep its upgrade_code: %w", path, err)
	}
	var old struct {
		Package struct {
			MSI struct {
				Code string `yaml:"upgrade_code"`
			}
		}
	}
	// YAML of another shape holds no code to keep
	if err := document.Decode(&old); err != nil {
		slog.Warn("no upgrade_code found in the replaced file", "path", path, "error", err)
	}
	if !descriptor.ValidGUID(old.Package.MSI.Code) {
		return "", nil
	}
	return old.Package.MSI.Code, nil
}

// writable refuses existing files unless they may be replaced, and directories that
// are links, which would lead the files elsewhere.
func (r *run) writable(names ...string) error {
	for _, name := range names {
		if !filepath.IsLocal(name) {
			return fmt.Errorf("%s: not a path inside the repository", name)
		}
		for dir := filepath.Dir(name); dir != "."; dir = filepath.Dir(dir) {
			info, err := os.Lstat(filepath.Join(r.Dir, dir))
			if err == nil && !info.IsDir() {
				return fmt.Errorf("%s is not a directory", dir)
			}
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
		info, err := os.Lstat(filepath.Join(r.Dir, name))
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			return err
		case info.IsDir():
			return fmt.Errorf("%s is a directory", name)
		case !r.Replace:
			return fmt.Errorf("%s exists: use --replace to overwrite it", name)
		}
	}
	return nil
}

// write replaces the directory entry path with a new file, never writing through it.
func write(path string, content []byte) (err error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("creating directory: %w", err)
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("replacing %s: %w", path, err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return fmt.Errorf("creating %s: %w", path, err)
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	if _, err := f.Write(content); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	return nil
}

// api reads a GitHub API path into v; a failure only means the values stay unknown.
func (r *run) api(ctx context.Context, path string, v any) bool {
	b, err := r.GH(ctx, "api", path)
	if err == nil {
		err = json.Unmarshal(b, v)
	}
	if err != nil {
		slog.Warn("upstream not readable: its values must be filled in", "path", path, "error", err)
		return false
	}
	return true
}

func (r *run) collect(ctx context.Context) (values, error) {
	var v values
	var err error
	// ask only until the first failure
	ask := func(label, guess, placeholder string, valid func(string) bool) string {
		if err != nil {
			return ""
		}
		var s string
		s, err = r.ask(label, guess, placeholder, valid)
		return s
	}
	abs, absErr := filepath.Abs(r.Dir)
	if absErr != nil {
		return v, absErr
	}
	name := strings.ToLower(strings.TrimPrefix(filepath.Base(abs), "autopackager-"))
	upstream := r.Upstream
	if upstream == "" && name == "golang" {
		upstream = "golang"
	}
	if upstream == "" && descriptor.ValidPackageName(name) {
		upstream = "github:" + name + "/" + name
	}
	upstream = ask("Upstream (github:OWNER/NAME, golang or web:https://...)", upstream, "<upstream repository>",
		func(s string) bool { _, err := ParseUpstream(s); return err == nil })
	if repo, parseErr := ParseUpstream(upstream); parseErr == nil {
		upstream = repo
	}
	v.Golang = upstream == "golang"
	v.Web = strings.HasPrefix(upstream, "https://")
	if v.Golang {
		name = "google-golang"
	}
	v.Name = ask("Package name", name, "<package name>", descriptor.ValidPackageName)
	if err != nil {
		return v, err
	}

	var repo struct {
		Description, Homepage string
		HTML                  string `json:"html_url"`
		License               struct {
			ID string `json:"spdx_id"`
		}
		Owner struct{ Login string }
	}
	var latest struct {
		Tag    string `json:"tag_name"`
		Assets []asset
	}
	switch {
	case v.Web:
		v.Index, repo.Homepage = upstream, upstream
	case !v.Golang:
		v.Repo = upstream
		if descriptor.ValidRepo(upstream) {
			fmt.Fprintf(r.Out, "reading github.com/%s\n", upstream)
			if r.api(ctx, "repos/"+upstream, &repo) {
				r.api(ctx, "repos/"+upstream+"/releases/latest", &latest)
			}
		}
		if repo.Homepage == "" {
			repo.Homepage = repo.HTML
		}
		if repo.License.ID == "NOASSERTION" {
			repo.License.ID = ""
		}
	default:
		repo.Description, repo.Homepage = "The Go programming language.", "https://go.dev"
		repo.License.ID, repo.Owner.Login = "https://go.dev/LICENSE", "Google Inc."
	}

	gitName := ask("Maintainer name", clean(strings.NewReplacer("<", "", ">", "").Replace(r.GitName)), "<maintainer name>", text)
	email := ask("Maintainer email", r.GitEmail, "<maintainer email>", func(s string) bool {
		a, err := mail.ParseAddress("<" + s + ">")
		return err == nil && a.Address == s && text(s)
	})
	v.Maintainer = gitName + " <" + email + ">"
	v.Description = ask("Description", clean(repo.Description), "<description>", text)
	v.Vendor = ask("Vendor", clean(repo.Owner.Login), "<vendor>", text)
	v.Homepage = ask("Homepage", clean(repo.Homepage), "<homepage>", text)
	v.License = ask("License", clean(repo.License.ID), "<license>", text)

	release := versionInTag.FindString(latest.Tag)
	if v.Golang {
		v.ReleaseTag, v.Formats = "go{version}", []string{"deb", "rpm", "apk"}
		for _, a := range architectures {
			v.Architectures = append(v.Architectures, architecture{Arch: a, Name: archName(a)})
		}
		v.TestCommand, v.Expect = []string{"/opt/go/bin/go", "version"}, "go{version}"
	} else {
		v.ReleaseTag, v.Expect = "v{version}", "{version}"
	}
	v.ReleaseAsset = v.Name + "-{arch_name}-{version}"
	if !v.Golang {
		var linux, windows assets
		if v.Web {
			release, linux, windows = r.web(ctx, ask, &v)
		} else {
			linux, windows = r.github(ask, &v, release, latest.Tag, latest.Assets)
		}
		v.Formats = []string{"deb", "rpm", "apk"}
		if v.Windows {
			v.Formats = append(v.Formats, "msi")
		}
		for _, a := range architectures {
			if len(linux.arch) > 0 && linux.arch[a] == "" {
				continue // upstream has no build for it
			}
			entry := architecture{Arch: a}
			entry.Linux = ask("Upstream name of "+a+" on Linux", linux.arch[a], "<upstream architecture>", descriptor.ValidName)
			if v.Windows {
				guess := windows.arch[a]
				if guess == "" && len(windows.arch) > 0 {
					guess = none // upstream builds Windows, but not for this architecture
				}
				entry.Windows = ask("Upstream name of "+a+` on Windows, or "none"`, guess, "<upstream architecture>", descriptor.ValidName)
				if entry.Windows == none {
					entry.Windows = ""
				}
			}
			entry.Name = ask("Name of "+a+" in your file names", archName(a), "", descriptor.ValidName)
			v.Architectures = append(v.Architectures, entry)
		}
		if !v.Web {
			r.githubChecksums(ask, &v, release, latest.Assets)
		}
		if err != nil {
			return v, err
		}

		linuxDir, windowsDir, cleanup := r.download(ctx, v, release)
		defer cleanup()
		var first architecture // the one whose archives were unpacked
		if len(v.Architectures) > 0 {
			first = v.Architectures[0]
		}
		binary := ""
		if linuxDir != "" {
			binary = placeholders(executable(linuxDir, v.Name, []byte("\x7fELF")), release, first.Linux)
		}
		v.Binary = ask("Executable inside the Linux archive", binary, "<executable path>", descriptor.ValidPath)
		v.Command = v.Name
		if v.Binary != "<executable path>" && !strings.Contains(filepath.Base(v.Binary), "{") {
			v.Command = filepath.Base(v.Binary)
		}
		v.LicenseFile = r.askLicense(ask, "License file inside the Linux archive", linuxDir, release, first.Linux)
		if v.Windows {
			binary = ""
			if windowsDir != "" {
				binary = placeholders(executable(windowsDir, v.Command, []byte("MZ")), release, first.Windows)
			} else if descriptor.ValidPath(v.Binary) && linuxDir != "" {
				binary = v.Binary + ".exe"
			}
			v.WindowsBinary = ask("Executable inside the Windows archive", binary, "<executable path>", descriptor.ValidPath)
			v.WindowsLicense = r.askLicense(ask, "License file inside the Windows archive", windowsDir, release, first.Windows)
			if v.UpgradeCode = r.code; v.UpgradeCode == "" {
				v.UpgradeCode, err = guid(err)
			}
		}
		suggested := v.Command + " --version"
		v.TestCommand = []string{v.Command, "--version"} // the name may be a placeholder with a space
		if command := ask("Test command", suggested, suggested, text); command != suggested {
			v.TestCommand = strings.Fields(command)
		}
		v.Expect = ask("Text its output must contain", v.Expect, v.Expect, text)
	}

	pin := ask("Commit SHA of autopackager the workflow calls", r.Pin, "<autopackager commit SHA>", shaRE.MatchString)
	v.Pin, v.PinVersion = pin, ""
	if pin == r.Pin {
		v.PinVersion = r.PinVersion
	}
	h := fnv.New32a()
	h.Write([]byte(v.Name))
	v.Minute = fmt.Sprint(h.Sum32() % 60)
	return v, err
}

// asker asks for one value, as run.ask, remembering the first failure.
type asker func(label, guess, placeholder string, valid func(string) bool) string

// asset is a file of a GitHub release.
type asset struct{ Name, Digest string }

// show lists the upstream files to choose from.
func (r *run) show(title string, names []string) {
	fmt.Fprintln(r.Out, "\n"+title)
	for _, n := range names {
		fmt.Fprintln(r.Out, "  "+clean(n))
	}
}

// github asks for the tag and asset patterns of a GitHub upstream.
func (r *run) github(ask asker, v *values, release, latestTag string, list []asset) (linux, windows assets) {
	tag := ""
	if release != "" {
		tag = strings.Replace(latestTag, release, "{version}", 1)
	}
	v.Tag = ask("Upstream tag pattern", tag, "<upstream tag>", pattern_([]string{"version"}, []string{"version"}))
	var names []string
	for _, a := range list {
		if release != "" {
			names = append(names, a.Name)
		}
	}
	pattern := pattern_([]string{"version", "tag", "arch", "arch_name"}, nil)
	if r.In != nil && len(names) > 0 {
		r.show(fmt.Sprintf("Assets of %s (Linux must be .tar.gz or .tar.xz, Windows .zip; write the version\nas {version} and the architecture as {arch}):", clean(latestTag)), names)
	}
	linux, windows = pickAssets(names, release, "linux"), pickAssets(names, release, "windows")
	v.LinuxAsset = ask("Linux asset pattern (.tar.gz or .tar.xz)", linux.template, "<linux asset>", pattern)
	guess := windows.template
	if guess == "" {
		guess = none
	}
	v.WindowsAsset = ask(`Windows asset pattern (.zip), or "none" for no MSI`, guess, "<windows asset>",
		func(s string) bool { return s == none || pattern(s) })
	v.Windows = v.WindowsAsset != none
	return linux, windows
}

// githubChecksums asks how GitHub downloads are verified.
func (r *run) githubChecksums(ask asker, v *values, release string, list []asset) {
	pattern := pattern_([]string{"version", "tag", "arch", "arch_name"}, nil)
	checksums := ""
	digest := false
	for _, a := range list {
		if checksums == "" && checksumsRE.MatchString(a.Name) {
			checksums = a.Name
			if release != "" { // replacing nothing would put {version} everywhere
				checksums = strings.ReplaceAll(a.Name, release, "{version}")
			}
		}
		digest = digest || strings.HasPrefix(a.Digest, "sha256:")
	}
	if checksums == "" && digest {
		checksums = none
	}
	v.Checksums = ask(`Checksums file, or "none"`, checksums, "<checksums file>",
		func(s string) bool { return (s == none && digest) || (s != none && pattern(s)) })
	if v.Checksums == none {
		v.Checksums = ""
	}
	v.Digest = digest
}

// askLicense proposes the license file of an unpacked archive. An archive without one
// is known to need no entry; an archive not seen leaves the question open.
func (r *run) askLicense(ask func(string, string, string, func(string) bool) string, label, dir, release, arch string) string {
	guess := ""
	if dir != "" {
		if guess = placeholders(license(dir), release, arch); guess == "" {
			guess = none
		}
	}
	s := ask(label+`, or "none"`, guess, "<license path>", descriptor.ValidPath)
	if s == none {
		return ""
	}
	return s
}

// download fetches, verifies and unpacks the archives of the first architecture, to
// look at the file names inside. Directories are empty when that is not possible.
func (r *run) download(ctx context.Context, v values, release string) (linux, windows string, cleanup func()) {
	cleanup = func() {}
	number, err := version.Parse(release)
	if err != nil || len(v.Architectures) == 0 {
		return
	}
	first := v.Architectures[0]
	upstream := descriptor.Upstream{Type: "github", Repo: v.Repo, Tag: v.Tag,
		Asset: map[string]string{"linux": v.LinuxAsset, "windows": v.WindowsAsset}}
	if v.Checksums != "" {
		upstream.Verify = append(upstream.Verify, descriptor.Verification{Type: "checksums-file", Asset: v.Checksums})
	}
	if v.Digest {
		upstream.Verify = append(upstream.Verify, descriptor.Verification{Type: "github-digest"})
	}
	verifiable := len(upstream.Verify) > 0 && !slices.Contains(descriptor.Placeholders, v.Checksums)
	if v.Web {
		upstream, verifiable = r.webUpstream(v)
	}
	if !verifiable {
		return // never download what cannot be verified
	}
	names := map[string]string{"linux": first.Linux}
	if first.Windows != "" {
		names["windows"] = first.Windows
	}
	d := &descriptor.Descriptor{
		Upstream:      upstream,
		Architectures: map[string]descriptor.Architecture{first.Arch: {Name: first.Name, Upstream: names}},
		Release:       descriptor.Release{Formats: v.Formats},
	}
	src := r.Source(d, r.Dir)
	rel, err := src.Version(ctx, number)
	if err != nil {
		slog.Warn("cannot inspect the upstream archives", "error", err)
		return
	}
	work, err := os.MkdirTemp("", "autopackager-")
	if err != nil {
		slog.Warn("cannot inspect the upstream archives", "error", err)
		return
	}
	cleanup = func() {
		if err := os.RemoveAll(work); err != nil {
			slog.Warn("removing the work directory", "error", err)
		}
	}
	for target, file := range rel.Files {
		fmt.Fprintf(r.Out, "inspecting %s\n", clean(file.Name))
		dir := filepath.Join(work, target.OS)
		err := os.Mkdir(dir, 0o700)
		var path string
		if err == nil {
			path, err = src.Fetch(ctx, file, dir)
		}
		if err == nil {
			err = archive.Extract(path, filepath.Join(dir, "unpacked"))
		}
		if err != nil {
			slog.Warn("cannot inspect the upstream archive", "file", file.Name, "error", err)
			continue
		}
		if target.OS == "linux" {
			linux = filepath.Join(dir, "unpacked")
		} else {
			windows = filepath.Join(dir, "unpacked")
		}
	}
	return
}

func archName(arch string) string {
	if arch == "amd64" {
		return "x86-64"
	}
	return arch
}

// guid returns a new random upgrade code, keeping an earlier error.
func guid(earlier error) (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", errors.Join(earlier, fmt.Errorf("creating the upgrade code: %w", err))
	}
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("{%X-%X-%X-%X-%X}", b[:4], b[4:6], b[6:8], b[8:10], b[10:]), earlier
}

// render fills the templates. Values are encoded as JSON strings, which are YAML
// strings, so none can add keys.
func (r *run) render(v values) (map[string][]byte, error) {
	quote := func(s string) (string, error) {
		var b bytes.Buffer
		e := json.NewEncoder(&b)
		e.SetEscapeHTML(false)
		err := e.Encode(s)
		return strings.TrimSuffix(b.String(), "\n"), err
	}
	funcs := template.FuncMap{"q": quote, "join": func(list []string) (string, error) {
		quoted := make([]string, len(list))
		for i, s := range list {
			var err error
			if quoted[i], err = quote(s); err != nil {
				return "", err
			}
		}
		return strings.Join(quoted, ", "), nil
	}}
	t, err := template.New("").Funcs(funcs).ParseFS(files, "templates/*.tmpl")
	if err != nil {
		return nil, fmt.Errorf("templates: %w", err)
	}
	out := map[string][]byte{}
	for name, file := range map[string]string{r.File: "autopackage.yaml.tmpl", workflow: "package.yml.tmpl"} {
		var b bytes.Buffer
		if err := t.ExecuteTemplate(&b, file, v); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		out[name] = b.Bytes()
	}
	return out, nil
}

// keys generates the signing keys, then publishes and uploads them, each only on "y".
func (r *run) keys(ctx context.Context, v values) error {
	remaining := func(err error) error {
		fmt.Fprintf(r.Out, "The files are written. Finish with \"autopackager key generate|publish|upload\".\n")
		return err
	}
	suggested := filepath.Join(r.Home, "autopackager-keys", v.Name)
	dir, err := r.ask("New key directory, outside git work trees", suggested, "", text)
	if err != nil {
		return remaining(err)
	}
	if rest, ok := strings.CutPrefix(dir, "~/"); ok { // no shell expands it here
		dir = filepath.Join(r.Home, rest)
	}
	if err := r.Keys.Generate(dir, v.Name, v.Maintainer); err != nil {
		return remaining(fmt.Errorf("generating the keys: %w", err))
	}
	ok, err := r.yes("Publish the public keys to keys/?")
	if err != nil {
		return remaining(err)
	}
	if ok {
		if err := r.Keys.Publish(dir, r.Dir, v.Name); err != nil {
			return remaining(fmt.Errorf("publishing the public keys: %w", err))
		}
		fmt.Fprintln(r.Out, "Commit and push the public keys before the private ones are uploaded.")
	}
	var answerErr error
	declined := false
	err = r.Keys.Upload(ctx, dir, v.Name, func(repo string) bool {
		yes, err := r.yes(fmt.Sprintf("Upload the private keys to the release environment of %s?", clean(repo)))
		answerErr, declined = err, !yes
		return yes
	})
	switch {
	case answerErr != nil:
		return remaining(answerErr)
	case declined:
		return remaining(nil)
	case err != nil:
		return remaining(fmt.Errorf("uploading the private keys: %w", err))
	}
	fmt.Fprintf(r.Out, "Move %s to offline storage.\n", dir)
	return nil
}
