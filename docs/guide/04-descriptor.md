# Descriptor reference

`autopackage.yaml` describes one product. Unknown keys are errors, and `apiVersion` must be
`autopackager/v1`.

```{.yaml include="internal/descriptor/testdata/gitleaks.yaml"}
```

## Placeholders

Names and tags may use `{version}`; asset names also `{tag}`, `{arch}` (upstream's name)
and `{arch_name}` (yours). Addresses of the `web` source have their own, below. There is no
template language.

## `upstream`

| Key | Meaning |
| :--- | :--- |
| `upstream.type` | `github`, `golang` or `web`. `golang` takes none of the keys below except `minAge` |
| `upstream.repo` | `github`: `owner/name` of the project |
| `upstream.tag` | `github`: how tags map to versions, e.g. `v{version}` |
| `upstream.asset` | `github`: the file to download, per operating system: `linux`, `windows`; a `.tar.gz`, `.tar.xz` or `.zip` archive |
| `upstream.minAge` | Ignore releases younger than this; default `24h` for `github`, `0` otherwise |
| `upstream.verify` | Checks every download must pass; at least one |
| `upstream.verify.type` | `checksums-file`; for `github` also `github-digest`; for `web` also `signature` |
| `upstream.verify.asset` | `github`: name of the checksums file |

The `golang` source checks the feed's SHA-256 and compares the archive with the
`golang.org/toolchain` module vouched for by the Go checksum database. Every module file
must be identical in the archive. The archive may hold further files only under `api/`,
`doc/`, `misc/` and `test/`, which stay unverified.

## The `web` source

For releases listed on a web page: a directory index, a download page, a JSON or text
file. Versions are found in the raw page with a regular expression, and addresses are
built from them.

```{.yaml include="internal/descriptor/testdata/web.yaml"}
```

| Key | Meaning |
| :--- | :--- |
| `upstream.index` | The page listing the releases, over HTTPS |
| `upstream.version` | [RE2](https://github.com/google/re2/wiki/Syntax) expression with one group, `(?P<version>...)`. Only dotted numbers it captures count: end it with what follows a final release, such as `/"`, so that pre-releases do not match |
| `upstream.url` | The download address per operating system, ending in `.tar.gz`, `.tgz`, `.tar.xz`, `.txz` or `.zip`, without query |
| `upstream.series` | Optional: expression with the group `(?P<series>...)` finding folders on the index, when versions are listed one level down |
| `upstream.folder` | With `series`: the address of a folder, holding `{series}`; `version` applies to it |
| `upstream.verify.url` | Address of the signature or of the checksums file |
| `upstream.verify.signature` | Optional, on `checksums-file`: address of the signature of that file |
| `upstream.verify.key` | With a signature: file of the packaging repository holding upstream's public key |

Addresses may use `{version}`, `{major}`, `{minor}` (`0` if the version has none),
`{arch}` and `{arch_name}`, after the host only. A `verify` address may start with
`{url}`, the download address, as in `{url}.asc`. For CMake:

```yaml
upstream:
  type: web
  index: https://cmake.org/files/
  series: 'href="v(?P<series>[0-9.]+)/"'
  folder: https://cmake.org/files/v{series}/
  version: 'href="cmake-(?P<version>[0-9.]+)-linux-x86_64\.tar\.gz"'
  url:
    linux: https://cmake.org/files/v{major}.{minor}/cmake-{version}-linux-{arch}.tar.gz
  verify:
    - type: checksums-file
      url: https://cmake.org/files/v{major}.{minor}/cmake-{version}-SHA-256.txt
      signature: https://cmake.org/files/v{major}.{minor}/cmake-{version}-SHA-256.txt.asc
      key: upstream.asc
```

**Verification.** Use a signature wherever upstream publishes one: checksums taken from the
same server detect corruption, not a compromised server. Signatures are detached OpenPGP
ones. Save upstream's public key (an armored block, a `KEYS` file or a binary key ring) in
the repository and check its fingerprint through another channel; no key is ever fetched
at run time, and an expired or revoked key is refused. Checksums are SHA-256 or SHA-512,
in `sha256sum` layout or as a file holding the digest alone.

**Choosing a release.** The highest version whose download and verification files all
exist is packaged; up to ten versions are tried. With `minAge`, each file's
`Last-Modified` date must be that old. `--version` does not read the index, so releases
no longer listed can be built while their files exist.

Not supported: downloads that are not archives, minisign and Sigstore signatures, pages
that need a login or build their links with JavaScript. autopackager does not compile
source releases.

## `architectures`

A map from package architecture (`amd64`, `arm64`) to:

| Key | Meaning |
| :--- | :--- |
| `architectures.<arch>.name` | The architecture in your file names |
| `architectures.<arch>.upstream` | Upstream's name for it, per operating system (`github` and `web`) |

An operating system left out of `upstream` gets no package for that architecture. For an
upstream without a Windows build for `arm64`:

```yaml
architectures:
  amd64: { upstream: { linux: x86_64, windows: x86_64 }, name: x86-64 }
  arm64: { upstream: { linux: arm64 }, name: arm64 }   # no MSI
```

Every release notes the gap. Each architecture needs at least one system, and each system
the formats need must have at least one architecture. A file missing upstream for a
declared system still fails the release. Add the key when upstream starts building it.

## `release`

| Key | Meaning |
| :--- | :--- |
| `release.tag` | Tag of your releases; contains `{version}` |
| `release.asset` | Package file name without extension; contains `{version}` and `{arch_name}` |
| `release.formats` | Any of `deb`, `rpm`, `apk`, `msi` |

## `package`

The section `package` uses the [nFPM configuration](https://nfpm.goreleaser.com/configuration/).
autopackager sets the version, release, architecture, platform and signatures, so the
descriptor may not.

- A content `src` starting with `upstream:` is inside the extracted download; any other is
  a file of the packaging repository. Both must stay inside, symbolic links included.
- An `upstream:` source may contain `{version}` and `{arch}`, for archives whose folders
  carry them, as in `upstream:pdfcpu_{version}_Linux_{arch}/pdfcpu`. `{arch}` is the
  upstream name of the architecture, for Windows in MSI packages and for Linux otherwise;
  `golang` has no such names, so only `{version}` applies there.
- `$`, YAML aliases, merge keys, custom tags and empty values are refused.
- Maintainer scripts and changelogs must be files of the packaging repository.

For MSI packages:

- `package.overrides.msi.contents` lists the Windows files and
  `package.msi.upgrade_code` (a braced, upper case GUID) is required. Never change it.
  A shortcut `icon` is named like a content `src`: a path in the repository, or
  `upstream:` followed by a path in the download.
- `package.msi.environment` may append `[INSTALLFOLDER]`, or a folder below it, to `PATH`;
  nothing else is accepted for `PATH`.
- List a Windows executable without a version resource in `package.msi.file_versions` with
  an empty value.
- Scripts are not supported: put them under `overrides.deb`, `rpm` or `apk`.
- The version must fit `255.255.65535`.

## `test`

| Key | Meaning |
| :--- | :--- |
| `test.command` | Program and arguments run after installation, without a shell |
| `test.expect` | Text its output must contain, e.g. `{version}`; `8.30.1` does not match `8.30.10` |

On Windows the program is looked up, by its base name plus `.exe`, in the folder the MSI
adds to `PATH`.
