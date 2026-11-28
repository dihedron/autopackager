// Command msi builds the Windows installers of autopackager, which GoReleaser cannot
// (SPEC-002 §3), from a binary it just built:
//
//	go run ./tools/msi -arch amd64 -version 1.2.3 -binary autopackager.exe -out build/msi
//	go run ./tools/msi -test build/msi/autopackager_1.2.3_windows_amd64.msi
//
// -test installs, runs and uninstalls the package: only on a disposable Windows machine.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/goreleaser/nfpm/v2"
	"github.com/goreleaser/nfpm/v2/files"
	_ "github.com/goreleaser/nfpm/v2/msi" // registers the format

	"github.com/dihedron/autopackager/internal/installtest"
	"github.com/dihedron/autopackager/internal/version"
	"github.com/dihedron/autopackager/pkg/metadata"
)

// upgradeCodes tie the versions of one architecture together: never change them.
var upgradeCodes = map[string]string{
	"amd64": "{B7C0C0A4-5B0E-4A57-9E0B-3C1F6E2D8A11}",
	"arm64": "{C25A8E1F-36D4-4B90-A8C7-0F4B2D9E6C33}",
}

const config = `
name: autopackager
maintainer: %q
vendor: Andrea Funtò
description: Repackages upstream releases as deb, rpm, apk and MSI packages.
homepage: https://github.com/dihedron/autopackager
license: %s
msi:
  upgrade_code: %q
  file_versions: { /autopackager.exe: "" }
  environment:
    - { name: PATH, value: "[INSTALLFOLDER]", mode: append }
`

// build writes the installer into out and returns its path. LICENSE and README.md
// are read from the current directory.
func build(arch, release, binary, out string) (path string, err error) {
	code, ok := upgradeCodes[arch]
	if !ok {
		return "", fmt.Errorf("unsupported architecture %q", arch)
	}
	// an MSI version is numeric: candidates and snapshots share it with their release
	numeric, _, _ := strings.Cut(release, "-")
	v, err := version.Parse(numeric)
	if err != nil {
		return "", err
	}
	var major, minor, patch int
	if n, _ := fmt.Sscanf(v.String(), "%d.%d.%d", &major, &minor, &patch); n != 3 || major > 255 || minor > 255 || patch > 65535 {
		return "", fmt.Errorf("version %s does not fit an MSI version", release)
	}
	c, err := nfpm.Parse(strings.NewReader(fmt.Sprintf(config, metadata.Author, metadata.License, code)))
	if err != nil {
		return "", fmt.Errorf("package definition: %w", err)
	}
	info := &c.Info
	info.Arch, info.Platform, info.Version, info.VersionSchema = arch, "windows", v.String(), "none"
	info.Release, info.Prerelease, info.VersionMetadata = "", "", ""
	info.MSI.Upgrade.AllowSameVersion = true
	info.Contents = files.Contents{
		{Source: binary, Destination: "/autopackager.exe"},
		{Source: "LICENSE", Destination: "/LICENSE"},
		{Source: "README.md", Destination: "/README.md"},
	}
	nfpm.WithDefaults(info)
	if err := nfpm.PrepareForPackager(info, "msi"); err != nil {
		return "", fmt.Errorf("preparing the package: %w", err)
	}
	packager, err := nfpm.Get("msi")
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return "", fmt.Errorf("creating the output directory: %w", err)
	}
	path = filepath.Join(out, fmt.Sprintf("autopackager_%s_windows_%s.msi", release, arch))
	f, err := os.Create(path)
	if err != nil {
		return "", fmt.Errorf("creating the package: %w", err)
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	if err := packager.Package(info, f); err != nil {
		return "", fmt.Errorf("building the package: %w", err)
	}
	return path, nil
}

// versionOf reads the release from an installer's file name.
func versionOf(path string) (string, error) {
	rest, ok := strings.CutPrefix(filepath.Base(path), "autopackager_")
	v, _, found := strings.Cut(rest, "_windows_")
	if !ok || !found || v == "" {
		return "", fmt.Errorf("%s is not named like an installer of autopackager", path)
	}
	return v, nil
}

func run() error {
	arch := flag.String("arch", "", "amd64 or arm64")
	release := flag.String("version", "", "release version")
	binary := flag.String("binary", "", "the Windows executable")
	out := flag.String("out", "build/msi", "output directory")
	test := flag.String("test", "", "installer to install, run and uninstall")
	flag.Parse()
	if *test == "" {
		path, err := build(*arch, *release, *binary, *out)
		if err != nil {
			return err
		}
		slog.Info("installer built", "path", path)
		return nil
	}
	v, err := versionOf(*test)
	if err != nil {
		return err
	}
	return installtest.Windows(context.Background(), installtest.MSI{File: *test,
		Command: []string{"autopackager", "version"}, Expect: v, Run: installtest.Exec, Log: os.Stderr})
}

func main() {
	if err := run(); err != nil {
		slog.Error("msi failed", "error", err)
		os.Exit(1)
	}
}
