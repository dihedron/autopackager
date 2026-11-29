// Package installtest installs built packages and checks that the product works and
// that removal is clean (SPEC-001 §8, §9). It never needs a private key: Linux
// packages run in containers without network that see only the package and the public
// keys; MSI packages run on the (disposable) Windows machine itself.
package installtest

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/dihedron/autopackager/internal/descriptor"
	"github.com/dihedron/autopackager/internal/release"
)

//go:embed smoke.sh
var smoke []byte

const (
	outputBegin = "<<<command output"
	outputEnd   = "command output>>>"
	machineEnv  = `HKLM\SYSTEM\CurrentControlSet\Control\Session Manager\Environment`
)

// images are the distributions each format is tested on. shortcut: no package
// dependencies can be installed without network; add them to the prepared image
// when a descriptor declares some.
var images = map[string]struct{ base, prepare string }{
	"deb": {"debian:stable-slim", "RUN apt-get update && apt-get install -y gnupg binutils\n"},
	"rpm": {base: "almalinux:9"},
	"apk": {base: "alpine:latest"},
}

// Runner runs a program and returns its combined output.
type Runner func(ctx context.Context, stdin io.Reader, name string, args ...string) ([]byte, error)

// Exec is the real Runner.
func Exec(ctx context.Context, stdin io.Reader, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = stdin
	return cmd.CombinedOutput()
}

// Options describe the packages to test.
type Options struct {
	Descriptor *descriptor.Descriptor
	Version    string
	Revision   int
	Arch       string
	Dir        string // the built packages
	Keys       string // the public keys
	Previous   string // package to upgrade from, optional; only its format is upgraded
	OS         string // runtime.GOOS: windows tests the MSI, linux the other formats
	Run        Runner
	Log        io.Writer
}

// Run tests every package of the architecture that this operating system can install.
func Run(ctx context.Context, o Options) error {
	if _, ok := o.Descriptor.Architectures[o.Arch]; !ok {
		return fmt.Errorf("the descriptor does not build %s", o.Arch)
	}
	var formats []string
	for _, f := range o.Descriptor.Release.Formats {
		if release.OS(f) == o.OS && o.Descriptor.Builds(o.OS, o.Arch) {
			formats = append(formats, f)
		}
	}
	if len(formats) == 0 {
		return fmt.Errorf("the descriptor builds nothing to test on %s", o.OS)
	}
	// every package must be there: a skipped test would look like a passed one
	for _, f := range formats {
		if _, err := os.Stat(o.file(f)); err != nil {
			return fmt.Errorf("package to test: %w", err)
		}
	}
	for _, f := range formats {
		slog.Info("testing package", "package", o.file(f))
		var err error
		if f == "msi" {
			previous := ""
			if strings.HasSuffix(o.Previous, ".msi") {
				previous = o.Previous
			}
			err = Windows(ctx, MSI{File: o.file(f), Previous: previous, Command: o.Descriptor.Test.Command,
				Expect: o.expect(), Run: o.Run, Log: o.Log})
		} else {
			err = linuxTest(ctx, o, f)
		}
		if err != nil {
			return fmt.Errorf("testing %s: %w", filepath.Base(o.file(f)), err)
		}
	}
	return nil
}

func (o Options) file(format string) string {
	return filepath.Join(o.Dir, release.PackageName(o.Descriptor, o.Arch, o.Version, o.Revision, format))
}

func (o Options) expect() string {
	return descriptor.Expand(o.Descriptor.Test.Expect, descriptor.Values{Version: o.Version})
}

// matches reports whether output contains want as a whole version: 8.30.1 must not
// be satisfied by 8.30.10 or 18.30.1.
func matches(output, want string) bool {
	if want == "" {
		return true
	}
	digit := func(i int) bool { return i >= 0 && i < len(output) && output[i] >= '0' && output[i] <= '9' }
	for from := 0; ; {
		at := strings.Index(output[from:], want)
		if at < 0 {
			return false
		}
		start := from + at
		end := start + len(want)
		before := digit(start-1) || (start > 0 && output[start-1] == '.' && digit(start-2))
		after := digit(end) || (end < len(output) && output[end] == '.' && digit(end+1))
		if !before && !after {
			return true
		}
		from = start + 1
	}
}

// run runs a program, copying its output to log only when it fails.
func (r Runner) run(ctx context.Context, log io.Writer, stdin io.Reader, name string, args ...string) ([]byte, error) {
	out, err := r(ctx, stdin, name, args...)
	if err != nil {
		_, _ = log.Write(out)
		return out, fmt.Errorf("%s %s: %w", filepath.Base(name), strings.Join(args, " "), err)
	}
	return out, nil
}

func linuxTest(ctx context.Context, o Options, format string) (err error) {
	image := images[format].base
	platform := "linux/" + o.Arch
	if prepare := images[format].prepare; prepare != "" {
		tag := "autopackager-test-" + format + ":" + o.Arch
		dockerfile := "FROM " + image + "\n" + prepare
		if _, err := o.Run.run(ctx, o.Log, strings.NewReader(dockerfile), "docker", "build", "--platform", platform, "-t", tag, "-"); err != nil {
			return err
		}
		image = tag
	}

	// the container sees a fresh directory holding only what the test needs
	work, err := os.MkdirTemp("", "autopackager-test-")
	if err != nil {
		return fmt.Errorf("creating test directory: %w", err)
	}
	defer func() { err = errors.Join(err, os.RemoveAll(work)) }()
	if err := os.Chmod(work, 0o755); err != nil {
		return fmt.Errorf("preparing test directory: %w", err)
	}
	name := o.Descriptor.Package.Name
	pkg := filepath.Base(o.file(format))
	content, err := os.ReadFile(o.file(format))
	if err != nil {
		return fmt.Errorf("reading package: %w", err)
	}
	tampered := slices.Clone(content)
	tampered[len(tampered)/2] ^= 0xff
	files := map[string][]byte{"smoke.sh": smoke, pkg: content, "tampered-" + pkg: tampered}
	for _, key := range []string{name + ".gpg.pub", name + ".rsa.pub"} {
		if files[key], err = os.ReadFile(filepath.Join(o.Keys, key)); err != nil {
			return fmt.Errorf("public key: %w", err)
		}
	}
	previous := ""
	if strings.HasSuffix(o.Previous, "."+format) {
		previous = "previous-" + filepath.Base(o.Previous)
		if files[previous], err = os.ReadFile(o.Previous); err != nil {
			return fmt.Errorf("previous package: %w", err)
		}
	}
	for file, b := range files {
		if err := os.WriteFile(filepath.Join(work, file), b, 0o644); err != nil {
			return fmt.Errorf("preparing test directory: %w", err)
		}
	}

	args := []string{"run", "--rm", "--network", "none", "--platform", platform, "-v", work + ":/test:ro",
		image, "sh", "/test/smoke.sh", name, pkg, previous, "--"}
	out, err := o.Run.run(ctx, o.Log, nil, "docker", append(args, o.Descriptor.Test.Command...)...)
	if err != nil {
		return err
	}
	if _, err := o.Log.Write(out); err != nil {
		return fmt.Errorf("writing log: %w", err)
	}
	_, rest, found := strings.Cut(string(out), outputBegin+"\n")
	end := strings.LastIndex(rest, "\n"+outputEnd)
	if !found || end < 0 {
		return errors.New("the test did not report the command output")
	}
	if got := rest[:end]; !matches(got, o.expect()) {
		return fmt.Errorf("command printed %q, expected %q", got, o.expect())
	}
	return nil
}

// machinePath returns the entries of the machine PATH.
func machinePath(ctx context.Context, o MSI) ([]string, error) {
	out, err := o.Run.run(ctx, o.Log, nil, "reg", "query", machineEnv, "/v", "Path")
	if err != nil {
		return nil, err
	}
	for line := range strings.Lines(string(out)) {
		_, value, ok := strings.Cut(line, "_SZ") // REG_SZ or REG_EXPAND_SZ
		if ok {
			// Windows Installer drops a trailing ";" on uninstall: compare entries
			return slices.DeleteFunc(strings.Split(strings.TrimSpace(value), ";"), func(e string) bool { return e == "" }), nil
		}
	}
	return nil, fmt.Errorf("no PATH in the output of reg: %q", out)
}

// MSI is an installer to test.
type MSI struct {
	File     string
	Previous string   // installer to upgrade from, optional
	Command  []string // looked up in the folder the installer adds to PATH
	Expect   string   // what the command must print
	Run      Runner
	Log      io.Writer
}

// Windows installs the package on this machine, runs its command and uninstalls it.
func Windows(ctx context.Context, o MSI) error {
	before, err := machinePath(ctx, o)
	if err != nil {
		return err
	}
	msiexec := func(action, pkg string) error {
		abs, err := filepath.Abs(pkg)
		if err != nil {
			return fmt.Errorf("package path: %w", err)
		}
		_, err = o.Run.run(ctx, o.Log, nil, "msiexec", action, abs, "/qn", "/norestart")
		return err
	}
	if o.Previous != "" {
		if err := msiexec("/i", o.Previous); err != nil {
			return fmt.Errorf("installing the previous package: %w", err)
		}
	}
	if err := msiexec("/i", o.File); err != nil {
		return fmt.Errorf("installing: %w", err)
	}
	after, err := machinePath(ctx, o)
	if err != nil {
		return err
	}
	added := slices.DeleteFunc(slices.Clone(after), func(e string) bool { return slices.Contains(before, e) })
	// shortcut: the command is found through the PATH entry; a package without one
	// needs another way to find its folder
	if len(added) != 1 {
		return fmt.Errorf("installation added %q to PATH, expected one folder", added)
	}
	command := o.Command
	base := command[0][strings.LastIndexByte(command[0], '/')+1:]
	exe := strings.TrimSuffix(added[0], `\`) + `\` + base + ".exe"
	// the full path: this process still has the PATH from before the installation
	out, err := o.Run.run(ctx, o.Log, nil, exe, command[1:]...)
	if err != nil {
		return err
	}
	if !matches(string(out), o.Expect) {
		return fmt.Errorf("command printed %q, expected %q", out, o.Expect)
	}
	if err := msiexec("/x", o.File); err != nil {
		return fmt.Errorf("uninstalling: %w", err)
	}
	restored, err := machinePath(ctx, o)
	if err != nil {
		return err
	}
	if !slices.Equal(before, restored) {
		return fmt.Errorf("PATH after uninstall is %q, was %q", restored, before)
	}
	if _, err := os.Stat(exe); err == nil {
		return fmt.Errorf("%s left behind", exe)
	}
	return nil
}
