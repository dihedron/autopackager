package descriptor

import (
	"errors"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strings"
)

// archives are the download types autopackager unpacks.
var archives = []string{".tar.gz", ".tgz", ".tar.xz", ".txz", ".zip"}

var printableRE = regexp.MustCompile(`^[!-~]+$`)

func (u Upstream) hasWeb() bool {
	return u.Index != "" || u.Series != "" || u.Folder != "" || u.Version != "" || u.URL != nil
}

// checkURL validates an HTTPS address template. Placeholders may only follow the
// host, which therefore never comes from upstream data.
func checkURL(field, template string, allowed ...string) (*url.URL, error) {
	invalid := fmt.Errorf("%s: invalid address %q (HTTPS, placeholders only after the host)", field, template)
	rest, ok := strings.CutPrefix(template, "https://")
	if !ok || !printableRE.MatchString(template) {
		return nil, invalid
	}
	host := rest
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		host = rest[:i]
	}
	if host == "" || strings.ContainsAny(host, `{}@\`) {
		return nil, invalid
	}
	plain := template
	for _, a := range allowed {
		plain = strings.ReplaceAll(plain, "{"+a+"}", "1")
	}
	if strings.ContainsAny(plain, "{}") {
		return nil, fmt.Errorf("%s: unknown placeholder in %q", field, template)
	}
	u, err := url.Parse(plain)
	if err != nil || u.Host == "" || u.User != nil {
		return nil, invalid
	}
	return u, nil
}

// ValidURL reports whether s is an HTTPS address without placeholders.
func ValidURL(s string) bool { _, err := checkURL("", s); return err == nil }

// ValidFolder reports whether s can be a folder address of the web source.
func ValidFolder(s string) bool {
	_, err := checkURL("", s, "series")
	return err == nil && strings.Contains(s, "{series}")
}

// ValidDownload reports whether s can be a download address of the web source.
func ValidDownload(s string) bool { return checkDownload("", s) == nil }

// ValidVerification reports whether s can be a checksums or signature address.
func ValidVerification(s string) bool { return checkVerification("", s) == nil }

// ValidPattern reports whether s is an expression with exactly the named group.
func ValidPattern(s, group string) bool { return checkPattern("", s, group) == nil }

var downloadValues = []string{"version", "major", "minor", "arch", "arch_name"}

func checkDownload(field, template string) error {
	u, err := checkURL(field, template, downloadValues...)
	if err != nil {
		return err
	}
	name := path.Base(u.EscapedPath())
	if u.RawQuery != "" || u.ForceQuery || strings.Contains(template, "#") || !nameRE.MatchString(name) ||
		strings.HasSuffix(u.Path, "/") || !hasSuffix(name, archives) {
		return fmt.Errorf("%s: %q must end in the name of a %s file, without query", field, template, strings.Join(archives, ", "))
	}
	return nil
}

func hasSuffix(s string, suffixes []string) bool {
	for _, x := range suffixes {
		if strings.HasSuffix(s, x) {
			return true
		}
	}
	return false
}

// checkVerification accepts an address, or one starting with {url}, the download's.
func checkVerification(field, template string) error {
	if rest, ok := strings.CutPrefix(template, "{url}"); ok {
		template = "https://host/file" + rest
	}
	_, err := checkURL(field, template, downloadValues...)
	return err
}

func checkPattern(field, pattern, group string) error {
	re, err := regexp.Compile(pattern)
	if err != nil {
		return fmt.Errorf("%s: %w", field, err)
	}
	var named []string
	for _, n := range re.SubexpNames() {
		if n != "" {
			named = append(named, n)
		}
	}
	if len(named) != 1 || named[0] != group {
		return fmt.Errorf("%s needs exactly one named group, (?P<%s>...)", field, group)
	}
	return nil
}

func (d *Descriptor) checkWeb(systems []string) error {
	u := d.Upstream
	if u.Repo != "" || u.Tag != "" || u.Asset != nil {
		return errors.New("upstream: web takes no repo, tag or asset")
	}
	if _, err := checkURL("upstream.index", u.Index); err != nil {
		return err
	}
	if err := checkPattern("upstream.version", u.Version, "version"); err != nil {
		return err
	}
	if (u.Series == "") != (u.Folder == "") {
		return errors.New("upstream: series and folder go together")
	}
	if u.Series != "" {
		if err := checkPattern("upstream.series", u.Series, "series"); err != nil {
			return err
		}
		if !ValidFolder(u.Folder) {
			return fmt.Errorf("upstream.folder: %q must be an HTTPS address holding {series}", u.Folder)
		}
	}
	for system, address := range u.URL {
		if system != "linux" && system != "windows" {
			return fmt.Errorf("upstream.url: unknown operating system %q", system)
		}
		if err := checkDownload("upstream.url."+system, address); err != nil {
			return err
		}
	}
	for _, system := range systems {
		if u.URL[system] == "" {
			return fmt.Errorf("upstream.url.%s is required by release.formats", system)
		}
		for arch, a := range d.Architectures {
			if !nameRE.MatchString(a.Upstream[system]) {
				return fmt.Errorf("architectures.%s.upstream.%s: missing or invalid", arch, system)
			}
		}
	}
	if len(u.Verify) == 0 {
		return errors.New("upstream.verify: at least one verification is required")
	}
	for _, v := range u.Verify {
		switch {
		case v.Asset != "":
			return errors.New("upstream.verify: web takes url, not asset")
		case v.Type == "signature" && v.Signature == "":
			if v.Key == "" {
				return errors.New("upstream.verify: a signature needs a key")
			}
		case v.Type == "checksums-file":
			if v.Signature == "" && v.Key != "" {
				return errors.New("upstream.verify: key is only used with signature")
			}
			if v.Signature != "" {
				if v.Key == "" {
					return errors.New("upstream.verify: a signature needs a key")
				}
				if err := checkVerification("upstream.verify.signature", v.Signature); err != nil {
					return err
				}
			}
		default:
			return fmt.Errorf("upstream.verify: invalid verification %q", v.Type)
		}
		if err := checkVerification("upstream.verify.url", v.URL); err != nil {
			return err
		}
		if v.Key != "" && !ValidPath(v.Key) {
			return fmt.Errorf("upstream.verify.key: %q must be a path inside the repository", v.Key)
		}
	}
	return nil
}
