package descriptor

import (
	"strings"
	"testing"
)

// SPEC-004 AC1
func TestWeb(t *testing.T) {
	good := read(t, "web.yaml")
	d, err := Parse([]byte(good))
	if err != nil {
		t.Fatal(err)
	}
	if d.MinAge() != 0 || d.Upstream.URL["linux"] == "" || d.Upstream.Verify[0].Key != "upstream.asc" {
		t.Errorf("unexpected descriptor: %+v", d.Upstream)
	}
	const index = "  index: https://downloads.apache.org/zookeeper/\n"
	accepted := [][2]string{
		{index, index + "  series: 'v(?P<series>[0-9.]+)/'\n  folder: https://example.org/v{series}/\n"},
		{index, "  index: https://example.org/list?type=2&prefix=a\n"},
		{"zookeeper-{version}/apache", "{major}.{minor}/{arch}/{arch_name}/apache"},
		{`type: checksums-file, url: "{url}.sha512"`, `type: checksums-file, url: "https://example.org/{version}/SUMS", signature: "https://example.org/{version}/SUMS.sig", key: keys.gpg`},
	}
	for _, c := range accepted {
		if _, err := Parse([]byte(strings.Replace(good, c[0], c[1], 1))); err != nil {
			t.Errorf("%q refused: %v", c[1], err)
		}
	}
	const linux = "    linux: https://downloads.apache.org/zookeeper/zookeeper-{version}/apache-zookeeper-{version}-bin.tar.gz\n"
	url := func(u string) [2]string { return [2]string{linux, "    linux: " + u + "\n"} }
	rejected := []struct {
		change [2]string
		want   string
	}{
		{[2]string{index, ""}, "index"},
		{[2]string{index, "  index: http://example.org/\n"}, "index"},
		{[2]string{index, "  index: https://u:p@example.org/\n"}, "index"},
		{[2]string{index, "  index: https://example.org/{version}/\n"}, "index"},
		{[2]string{index, index + "  repo: a/b\n"}, "repo"},
		{[2]string{index, index + "  series: 'v(?P<series>[0-9.]+)/'\n"}, "folder"},
		{[2]string{index, index + "  folder: https://example.org/v{series}/\n"}, "series"},
		{[2]string{index, index + "  series: 'v(?P<series>[0-9.]+)/'\n  folder: https://example.org/v/\n"}, "folder"},
		{[2]string{index, index + "  series: 'v([0-9.]+)/'\n  folder: https://example.org/v{series}/\n"}, "series"},
		{[2]string{"(?P<version>[0-9.]+)", "([0-9.]+)"}, "version"},
		{[2]string{"(?P<version>[0-9.]+)", "(?P<version>[0-9.]+"}, "version"},
		{[2]string{"(?P<version>[0-9.]+)", "(?P<version>[0-9]+)(?P<other>x)"}, "version"},
		{url("http://example.org/a-{version}.zip"), "upstream.url"},
		{url("https://{arch}.example.org/a-{version}.zip"), "upstream.url"},
		{url("https://example.org{version}/a.zip"), "upstream.url"},
		{url("https://u@example.org/a-{version}.zip"), "upstream.url"},
		{url("'https://example.org/a-{version}.zip?x=1'"), "upstream.url"},
		{url("'https://example.org/a-{version}.zip#x'"), "upstream.url"},
		{url("https://example.org/a-{version}.war"), "upstream.url"},
		{url("https://example.org/a-{version}/"), "upstream.url"},
		{url("https://example.org/a%20{version}.zip"), "upstream.url"},
		{url("'https://example.org/a {version}.zip'"), "upstream.url"},
		{url("https://example.org/a-{tag}.zip"), "upstream.url"},
		{url("'{url}.zip'"), "upstream.url"},
		{[2]string{"  url:\n" + linux, ""}, "upstream.url"},
		{[2]string{"upstream: { linux: x86_64 }, ", ""}, "architectures"},
		{[2]string{`key: upstream.asc`, `key: ../upstream.asc`}, "key"},
		{[2]string{`, key: upstream.asc`, ``}, "key"},
		{[2]string{`url: "{url}.asc"`, `url: "{url}{url}"`}, "url"},
		{[2]string{`url: "{url}.asc"`, `url: "file:///etc/passwd"`}, "url"},
		{[2]string{`url: "{url}.asc"`, `asset: x`}, "verify"},
		{[2]string{`url: "{url}.sha512"`, `url: "{url}.sha512", key: k`}, "signature"},
		{[2]string{`url: "{url}.sha512"`, `url: "{url}.sha512", signature: "{url}.sig"`}, "key"},
		{[2]string{`type: checksums-file`, `type: github-digest`}, "verify"},
		{[2]string{"    - { type: signature, url: \"{url}.asc\", key: upstream.asc }\n    - { type: checksums-file, url: \"{url}.sha512\" }\n", "    []\n"}, "verif"},
	}
	for _, c := range rejected {
		text := strings.Replace(good, c.change[0], c.change[1], 1)
		if text == good {
			t.Fatalf("%q not found", c.change[0])
		}
		if _, err := Parse([]byte(text)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%q: got %v, want an error mentioning %q", c.change[1], err, c.want)
		}
	}
	// the other sources take none of the new fields
	for _, change := range [][2]string{
		{"  repo:", "  index: https://example.org/\n  repo:"},
		{"  repo:", "  url: { linux: x }\n  repo:"},
		{"- type: github-digest", "- type: github-digest\n      url: https://example.org/"},
		{"- type: github-digest", "- type: signature\n      key: k"},
	} {
		text := strings.Replace(read(t, "gitleaks.yaml"), change[0], change[1], 1)
		if _, err := Parse([]byte(text)); err == nil {
			t.Errorf("github accepted %q", change[1])
		}
	}
	golang := strings.Replace(read(t, "golang.yaml"), "  type: golang\n", "  type: golang\n  index: https://example.org/\n", 1)
	if _, err := Parse([]byte(golang)); err == nil {
		t.Error("golang accepted index")
	}
}
