// Command autopackager repackages upstream releases as deb, rpm, apk and MSI.
package main

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"os/exec"
	"os/signal"
	"regexp"
	"runtime"
	"slices"
	"strings"

	flags "github.com/jessevdk/go-flags"

	"github.com/dihedron/autopackager/internal/build"
	"github.com/dihedron/autopackager/internal/descriptor"
	"github.com/dihedron/autopackager/internal/installtest"
	"github.com/dihedron/autopackager/internal/keys"
	"github.com/dihedron/autopackager/internal/packaging"
	"github.com/dihedron/autopackager/internal/release"
	"github.com/dihedron/autopackager/internal/scaffold"
	"github.com/dihedron/autopackager/internal/source"
	"github.com/dihedron/autopackager/internal/version"
	"github.com/dihedron/autopackager/pkg/metadata"
)

var ctx = context.Background()

type options struct {
	Descriptor struct {
		Validate validateCmd `command:"validate" description:"Check autopackage.yaml"`
	} `command:"descriptor" description:"The autopackage.yaml of a repository"`
	Release struct {
		Show    showCmd    `command:"show" description:"Show an upstream release and what would be built"`
		Plan    planCmd    `command:"plan" description:"Print the JSON build matrix of what is missing"`
		Build   buildCmd   `command:"build" description:"Download, verify and package one architecture"`
		Test    testCmd    `command:"test" description:"Install the built packages and check them"`
		Publish publishCmd `command:"publish" description:"Publish the built packages as a GitHub release"`
	} `command:"release" description:"Upstream releases and their packages"`
	Repository struct {
		Init repositoryInitCmd `command:"init" description:"Write autopackage.yaml and the workflow of a new packaging repository"`
	} `command:"repository" description:"A packaging repository"`
	Key struct {
		Generate keyGenerateCmd `command:"generate" description:"Create the signing keys in a new directory"`
		Publish  keyPublishCmd  `command:"publish" description:"Copy the public keys to keys/"`
		Upload   keyUploadCmd   `command:"upload" description:"Store the private keys in the GitHub release environment"`
	} `command:"key" description:"Signing keys of a packaging repository"`
	Version versionCmd `command:"version" description:"Show version information"`
}

type common struct {
	File string `short:"f" long:"file" default:"autopackage.yaml" description:"Descriptor"`
}

func (c common) load() (*descriptor.Descriptor, error) {
	b, err := os.ReadFile(c.File)
	if err != nil {
		return nil, fmt.Errorf("reading descriptor: %w", err)
	}
	return descriptor.Parse(b)
}

type validateCmd struct{ common }

func (c *validateCmd) Execute([]string) error {
	if _, err := c.load(); err != nil {
		return err
	}
	fmt.Println(c.File, "is valid")
	return nil
}

// selection picks the upstream release a command works on.
type selection struct {
	common
	Version string   `long:"version" description:"Upstream version (default: the latest)"`
	Omit    []string `long:"omit" value-name:"OS/ARCH" description:"Leave a target out; only with --version"`
}

func (c selection) resolve() (*descriptor.Descriptor, source.Source, source.Release, error) {
	d, err := c.load()
	if err != nil {
		return nil, nil, source.Release{}, err
	}
	src := source.New(d, ".")
	if c.Version == "" {
		if len(c.Omit) > 0 {
			return nil, nil, source.Release{}, errors.New("--omit requires --version")
		}
		rel, err := src.Latest(ctx)
		return d, src, rel, err
	}
	v, err := version.Parse(c.Version)
	if err != nil {
		return nil, nil, source.Release{}, err
	}
	var omit []source.Target
	for _, o := range c.Omit {
		system, arch, ok := strings.Cut(o, "/")
		if !ok {
			return nil, nil, source.Release{}, fmt.Errorf("--omit %q: expected OS/ARCH", o)
		}
		omit = append(omit, source.Target{OS: system, Arch: arch})
	}
	rel, err := src.Version(ctx, v, omit...)
	return d, src, rel, err
}

func plan(d *descriptor.Descriptor, rel source.Release, revision int) (release.Plan, error) {
	tags, err := release.PublishedTags(ctx, release.RunGH)
	if err != nil {
		return release.Plan{}, err
	}
	return release.NewPlan(d, rel, tags, revision)
}

type showCmd struct{ selection }

func (c *showCmd) Execute([]string) error {
	d, _, rel, err := c.resolve()
	if err != nil {
		return err
	}
	fmt.Printf("%s %s\n", d.Package.Name, rel.Version)
	return listFiles(os.Stdout, rel.Files)
}

// listFiles prints the file of every target, sorted by target.
func listFiles(w io.Writer, files map[source.Target]source.File) error {
	for _, t := range slices.SortedFunc(maps.Keys(files), func(a, b source.Target) int {
		return cmp.Or(strings.Compare(a.OS, b.OS), strings.Compare(a.Arch, b.Arch))
	}) {
		if _, err := fmt.Fprintf(w, "  %s/%s: %s\n", t.OS, t.Arch, files[t].Name); err != nil {
			return fmt.Errorf("listing the files: %w", err)
		}
	}
	return nil
}

type planCmd struct {
	selection
	Revision        int  `long:"revision" description:"Packaging revision (2 or more), manual re-release"`
	IgnorePublished bool `long:"ignore-published" description:"Plan even what is already released, for dry runs"`
}

func (c *planCmd) Execute([]string) error {
	if c.Revision != 0 && c.Version == "" {
		return errors.New("--revision requires --version")
	}
	d, _, rel, err := c.resolve()
	if err != nil {
		return err
	}
	var p release.Plan
	if c.IgnorePublished {
		p, err = release.NewPlan(d, rel, nil, c.Revision)
	} else {
		p, err = plan(d, rel, c.Revision)
	}
	if err != nil {
		return err
	}
	slog.Info("plan computed", "version", p.Version, "tag", p.Tag, "builds", len(p.Include))
	return json.NewEncoder(os.Stdout).Encode(p)
}

type buildCmd struct {
	selection
	Arch     string `long:"arch" required:"true" description:"amd64 or arm64"`
	Revision int    `long:"revision" default:"1" description:"Packaging revision"`
	Output   string `short:"o" long:"output" default:"dist" description:"Directory for the packages"`
}

func (c *buildCmd) Execute([]string) error {
	if c.Revision < 1 {
		return errors.New("--revision must be 1 or more")
	}
	d, src, rel, err := c.resolve()
	if err != nil {
		return err
	}
	keys := packaging.Keys{GPG: os.Getenv("NFPM_SIGN_KEY"), Passphrase: os.Getenv("NFPM_PASSPHRASE"), APK: os.Getenv("NFPM_APK_SIGN_KEY")}
	if keys.GPG == "" || keys.APK == "" {
		slog.Warn("signing keys not set: some packages will be unsigned")
	}
	built, err := build.Run(ctx, build.Options{Descriptor: d, Source: src, Release: rel, Arch: c.Arch,
		Revision: c.Revision, Repo: ".", Output: c.Output, Keys: keys})
	if err != nil {
		return err
	}
	for _, p := range built {
		fmt.Println(p)
	}
	return nil
}

type testCmd struct {
	common
	Version  string `long:"version" required:"true" description:"Version of the built packages"`
	Arch     string `long:"arch" required:"true" description:"amd64 or arm64"`
	Revision int    `long:"revision" default:"1" description:"Packaging revision"`
	Dir      string `long:"dir" default:"dist" description:"Directory holding the packages"`
	Keys     string `long:"keys" default:"keys" description:"Directory holding the public keys"`
	Previous string `long:"previous" value-name:"FILE" description:"Earlier package to upgrade from"`
}

func (c *testCmd) Execute([]string) error {
	v, err := version.Parse(c.Version)
	if err != nil {
		return err
	}
	d, err := c.load()
	if err != nil {
		return err
	}
	return installtest.Run(ctx, installtest.Options{Descriptor: d, Version: v.String(), Revision: c.Revision, Arch: c.Arch,
		Dir: c.Dir, Keys: c.Keys, Previous: c.Previous, OS: runtime.GOOS, Run: installtest.Exec, Log: os.Stderr})
}

type keyGenerateCmd struct {
	common
	Out string `long:"out" required:"true" value-name:"DIR" description:"New or empty directory outside git work trees"`
}

func (c *keyGenerateCmd) Execute([]string) error {
	d, err := c.load()
	if err != nil {
		return err
	}
	if err := keys.Generate(c.Out, d.Package.Name, d.Package.Maintainer); err != nil {
		return err
	}
	fmt.Printf("Keys of %s written to %s. After \"key publish\" and \"key upload\",\n"+
		"move the directory to offline storage or delete it.\n", d.Package.Name, c.Out)
	return nil
}

type keyPublishCmd struct {
	common
	From    string `long:"from" required:"true" value-name:"DIR" description:"Key directory"`
	Replace bool   `long:"replace" description:"Replace existing keys (rotation)"`
}

func (c *keyPublishCmd) Execute([]string) error {
	d, err := c.load()
	if err != nil {
		return err
	}
	return keys.Publish(c.From, ".", d.Package.Name, c.Replace)
}

type keyUploadCmd struct {
	common
	From    string `long:"from" required:"true" value-name:"DIR" description:"Key directory"`
	Replace bool   `long:"replace" description:"Replace existing secrets (rotation)"`
	Yes     bool   `long:"yes" description:"Do not ask for confirmation"`
}

func (c *keyUploadCmd) Execute([]string) error {
	d, err := c.load()
	if err != nil {
		return err
	}
	return keys.Upload(ctx, release.RunGHInput, c.From, d.Package.Name, c.Replace, func(repo string) bool {
		fmt.Printf("Upload the private keys of %s to the \"release\" environment of %s? [y/N] ", d.Package.Name, repo)
		if c.Yes {
			fmt.Println("y (--yes)")
			return true
		}
		answer, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil {
			slog.Error("reading the answer", "error", err)
			return false
		}
		return strings.EqualFold(strings.TrimSpace(answer), "y")
	})
}

type repositoryInitCmd struct {
	common
	Interactive bool   `long:"interactive" description:"Ask for every value"`
	WithKeys    bool   `long:"with-keys" description:"Also set up the signing keys; implies --interactive"`
	Upstream    string `long:"upstream" value-name:"TYPE[:SPEC]" description:"Where the releases come from: github:OWNER/NAME, golang or web:https://... (default: guessed from the directory name)"`
	Pin         string `long:"pin" value-name:"SHA" description:"Commit of autopackager the workflow calls (default: the one this binary was built from)"`
	Replace     bool   `long:"replace" description:"Overwrite existing files"`
}

var (
	commitRE  = regexp.MustCompile(`^[0-9a-f]{40}$`)
	releaseRE = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(-rc\.[0-9]+)?$`)
)

func (c *repositoryInitCmd) Execute([]string) error {
	if c.Upstream != "" {
		if _, err := scaffold.ParseUpstream(c.Upstream); err != nil {
			return fmt.Errorf("--upstream: %w", err)
		}
	}
	if c.Pin != "" && !commitRE.MatchString(c.Pin) {
		return fmt.Errorf("--pin %q: expected a full commit SHA", c.Pin)
	}
	o := scaffold.Options{Dir: ".", File: c.File, Upstream: c.Upstream, Pin: c.Pin, Replace: c.Replace, WithKeys: c.WithKeys,
		GitName: gitConfig("user.name"), GitEmail: gitConfig("user.email"),
		GH: release.RunGH, Source: source.New, Out: os.Stdout, Keys: keySetup{}}
	if o.Pin == "" && commitRE.MatchString(metadata.Commit) {
		o.Pin = metadata.Commit
		if releaseRE.MatchString(metadata.Version) {
			o.PinVersion = "v" + metadata.Version
		}
	}
	if c.Interactive || c.WithKeys {
		o.In = os.Stdin
		signal.Reset(os.Interrupt) // Ctrl-C must end a waiting prompt
		home, err := os.UserHomeDir()
		if err != nil {
			return fmt.Errorf("home directory: %w", err)
		}
		o.Home = home
	}
	result, err := scaffold.Run(ctx, o)
	for _, f := range result.Files {
		fmt.Println("written:", f)
	}
	if err != nil {
		return err
	}
	if len(result.Placeholders) > 0 {
		fmt.Println("fill in these placeholders:", strings.Join(result.Placeholders, ", "))
	}
	fmt.Println(`next:
  autopackager descriptor validate
  autopackager release build --arch amd64
  commit and push, then run the "package" workflow with dry_run`)
	if !c.WithKeys {
		fmt.Println(`  autopackager key generate --out DIR, then key publish and key upload --from DIR`)
	}
	return nil
}

// gitConfig returns a git setting, empty if git cannot tell.
func gitConfig(key string) string {
	out, err := exec.CommandContext(ctx, "git", "config", "--get", key).Output()
	if err != nil {
		slog.Warn("git setting not available", "key", key, "error", err)
		return ""
	}
	return strings.TrimSpace(string(out))
}

// keySetup runs the key commands on behalf of "repository init"; it replaces nothing.
type keySetup struct{}

func (keySetup) Generate(dir, name, maintainer string) error {
	return keys.Generate(dir, name, maintainer)
}

func (keySetup) Publish(from, repo, name string) error { return keys.Publish(from, repo, name, false) }

func (keySetup) Upload(ctx context.Context, from, name string, confirm func(string) bool) error {
	return keys.Upload(ctx, release.RunGHInput, from, name, false, confirm)
}

type publishCmd struct {
	selection
	Revision int    `long:"revision" description:"Packaging revision (2 or more)"`
	Dir      string `long:"dir" default:"dist" description:"Directory holding the packages"`
}

func (c *publishCmd) Execute([]string) error {
	if c.Version == "" {
		return errors.New("--version is required: publish exactly what was built")
	}
	d, _, rel, err := c.resolve()
	if err != nil {
		return err
	}
	p, err := plan(d, rel, c.Revision)
	if err != nil {
		return err
	}
	return release.Publish(ctx, release.Publication{Descriptor: d, Plan: p, Repo: ".", Dir: c.Dir,
		GPGKey: os.Getenv("NFPM_SIGN_KEY"), Passphrase: os.Getenv("NFPM_PASSPHRASE"), GH: release.RunGH})
}

type versionCmd struct {
	Verbose bool `short:"v" long:"verbose" description:"Show detailed build information"`
}

func (c *versionCmd) Execute([]string) error {
	if c.Verbose {
		fmt.Print(metadata.Long())
	} else {
		fmt.Println(metadata.Short())
	}
	return nil
}

func main() {
	var stop context.CancelFunc
	ctx, stop = signal.NotifyContext(ctx, os.Interrupt)
	defer stop()
	var o options
	if _, err := flags.NewParser(&o, flags.Default).Parse(); err != nil {
		var fe *flags.Error
		if errors.As(err, &fe) && fe.Type == flags.ErrHelp {
			return
		}
		slog.Error("command failed", "error", err)
		stop()
		os.Exit(1)
	}
}
