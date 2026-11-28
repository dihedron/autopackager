// Command autopackager repackages upstream releases as deb, rpm, apk and MSI.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"runtime"
	"strings"

	flags "github.com/jessevdk/go-flags"

	"github.com/dihedron/autopackager/internal/build"
	"github.com/dihedron/autopackager/internal/descriptor"
	"github.com/dihedron/autopackager/internal/installtest"
	"github.com/dihedron/autopackager/internal/keys"
	"github.com/dihedron/autopackager/internal/packaging"
	"github.com/dihedron/autopackager/internal/release"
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
	src := source.New(d)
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
	for target, f := range rel.Files {
		fmt.Printf("  %s/%s: %s\n", target.OS, target.Arch, f.Name)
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
