// Package packaging turns an unpacked upstream release into one signed package.
package packaging

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/goreleaser/nfpm/v2"
	_ "github.com/goreleaser/nfpm/v2/apk" // registers the format
	_ "github.com/goreleaser/nfpm/v2/deb" // registers the format
	_ "github.com/goreleaser/nfpm/v2/msi" // registers the format
	_ "github.com/goreleaser/nfpm/v2/rpm" // registers the format

	"github.com/dihedron/autopackager/internal/descriptor"
	"github.com/dihedron/autopackager/internal/version"
)

// Keys are private key files; an empty one leaves the format unsigned.
type Keys struct {
	GPG        string // deb and rpm
	Passphrase string
	APK        string
}

// Job describes one package.
type Job struct {
	Descriptor   *descriptor.Descriptor
	Version      string
	Revision     int
	Arch, Format string
	Upstream     string // unpacked download
	Repo         string // packaging repository
	Output       string // package file to create
	Keys         Keys
}

// Build creates the package; on failure no file is left.
func Build(j Job) (err error) {
	v, err := version.Parse(j.Version)
	if err != nil {
		return err
	}
	if _, ok := j.Descriptor.Architectures[j.Arch]; !ok || !slices.Contains(j.Descriptor.Release.Formats, j.Format) {
		return fmt.Errorf("the descriptor does not build %s for %s", j.Format, j.Arch)
	}
	config, err := j.Descriptor.Config()
	if err != nil {
		return err
	}
	info, err := config.Get(j.Format)
	if err != nil {
		return fmt.Errorf("package overrides: %w", err)
	}
	info.Arch, info.Version, info.VersionSchema, info.Platform = j.Arch, v.String(), "none", "linux"
	// nFPM filled these with defaults while parsing a section without a version
	info.Release, info.Prerelease, info.VersionMetadata = "", "", ""
	if j.Revision > 1 {
		info.Release = strconv.Itoa(j.Revision)
	}
	switch j.Format {
	case "deb":
		info.Deb.Signature.KeyFile, info.Deb.Signature.KeyPassphrase = j.Keys.GPG, j.Keys.Passphrase
	case "rpm":
		info.RPM.Signature.KeyFile, info.RPM.Signature.KeyPassphrase = j.Keys.GPG, j.Keys.Passphrase
	case "apk":
		info.APK.Signature.KeyFile, info.APK.Signature.KeyPassphrase = j.Keys.APK, j.Keys.Passphrase
		info.APK.Signature.KeyName = info.Name + ".rsa.pub"
	case "msi":
		if err := checkMSIVersion(v.String()); err != nil {
			return err
		}
		info.Platform = "windows"
		info.MSI.Upgrade.AllowSameVersion = true // revisions share the version
	}
	if err := resolve(info, j); err != nil {
		return err
	}
	nfpm.WithDefaults(info)
	if err := nfpm.PrepareForPackager(info, j.Format); err != nil {
		return fmt.Errorf("preparing %s: %w", j.Format, err)
	}
	packager, err := nfpm.Get(j.Format)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(j.Output, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return fmt.Errorf("creating package: %w", err)
	}
	defer func() {
		err = errors.Join(err, f.Close())
		if err != nil {
			err = errors.Join(err, os.Remove(j.Output))
		}
	}()
	if err := packager.Package(info, f); err != nil {
		return fmt.Errorf("building %s: %w", j.Format, err)
	}
	return nil
}

// checkMSIVersion refuses what Windows Installer would silently truncate.
func checkMSIVersion(v string) error {
	parts := strings.Split(v, ".")
	limits := []int{255, 255, 65535}
	if len(parts) > len(limits) {
		return fmt.Errorf("version %s does not fit an MSI version (major.minor.build)", v)
	}
	for i, p := range parts {
		if n, err := strconv.Atoi(p); err != nil || n > limits[i] {
			return fmt.Errorf("version %s does not fit an MSI version (at most 255.255.65535)", v)
		}
	}
	return nil
}

// resolve points every file nFPM will read at its real place, refusing anything
// that is, or leads, outside the download or the repository.
func resolve(info *nfpm.Info, j Job) error {
	// locate finds a source in the repository or, if marked so, in the download
	locate := func(source string) (string, error) {
		root, src := j.Repo, source
		if rest, ok := strings.CutPrefix(src, descriptor.UpstreamPrefix); ok {
			system := "linux"
			if j.Format == "msi" {
				system = "windows"
			}
			// both values are validated: they cannot add path elements or globs
			root, src = j.Upstream, descriptor.Expand(rest, descriptor.Values{
				Version: info.Version, Arch: j.Descriptor.Architectures[j.Arch].Upstream[system]})
		}
		return contained(root, src)
	}
	for _, c := range info.Contents {
		if c.Type == "dir" || c.Type == "ghost" || c.Type == "symlink" {
			continue
		}
		full, err := locate(c.Source)
		if err != nil {
			return fmt.Errorf("content %q: %w", c.Source, err)
		}
		c.Source = full
	}
	if j.Format == "msi" { // only MSI reads them
		for i, s := range info.MSI.Shortcuts {
			if s.Icon == "" {
				continue
			}
			full, err := locate(s.Icon)
			if err != nil {
				return fmt.Errorf("shortcut icon %q: %w", s.Icon, err)
			}
			info.MSI.Shortcuts[i].Icon = full
		}
	}
	for _, p := range []*string{
		&info.Changelog,
		&info.Scripts.PreInstall, &info.Scripts.PostInstall, &info.Scripts.PreRemove, &info.Scripts.PostRemove,
		&info.Deb.Scripts.Rules, &info.Deb.Scripts.Templates, &info.Deb.Scripts.Config,
		&info.RPM.Scripts.PreTrans, &info.RPM.Scripts.PostTrans, &info.RPM.Scripts.Verify,
		&info.APK.Scripts.PreUpgrade, &info.APK.Scripts.PostUpgrade,
	} {
		if *p == "" {
			continue
		}
		full, err := contained(j.Repo, *p)
		if err != nil {
			return fmt.Errorf("file %q: %w", *p, err)
		}
		*p = full
	}
	return nil
}

// contained joins root and the relative pattern, requiring every match, and every
// link below a matched directory, to resolve inside root.
func contained(root, pattern string) (string, error) {
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	full := filepath.Join(real, pattern)
	matches, err := filepath.Glob(full)
	if err != nil {
		return "", err
	}
	if len(matches) == 0 {
		return "", errors.New("no such file")
	}
	inside := func(p string) error {
		target, err := filepath.EvalSymlinks(p)
		if err != nil {
			return err
		}
		if rel, err := filepath.Rel(real, target); err != nil || !filepath.IsLocal(rel) {
			return fmt.Errorf("%s leads outside %s", p, root)
		}
		return nil
	}
	for _, m := range matches {
		if err := inside(m); err != nil {
			return "", err
		}
		err := filepath.WalkDir(m, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.Type()&fs.ModeSymlink == 0 {
				return err
			}
			return inside(p)
		})
		if err != nil {
			return "", err
		}
	}
	return full, nil
}
