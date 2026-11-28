# Descriptor reference

`autopackage.yaml` describes one product. Unknown keys are errors, and `apiVersion` must be
`autopackager/v1`.

```{.yaml include="internal/descriptor/testdata/gitleaks.yaml"}
```

## Placeholders

Names and tags may use `{version}`; asset names also `{tag}`, `{arch}` (upstream's name)
and `{arch_name}` (yours). There is no template language.

## `upstream`

| Key | Meaning |
| :--- | :--- |
| `upstream.type` | `github` or `golang`. `golang` takes none of the keys below except `minAge` |
| `upstream.repo` | `owner/name` of the project on GitHub |
| `upstream.tag` | How tags map to versions, e.g. `v{version}` |
| `upstream.asset` | The file to download, per operating system: `linux`, `windows`; a `.tar.gz`, `.tar.xz` or `.zip` archive |
| `upstream.minAge` | Ignore releases younger than this; default `24h` for `github`, `0` for `golang` |
| `upstream.verify` | Checks every download must pass; at least one |
| `upstream.verify.type` | `checksums-file` or `github-digest` |
| `upstream.verify.asset` | Name of the checksums file, for `checksums-file` |

The `golang` source checks the feed's SHA-256 and compares the archive with the
`golang.org/toolchain` module vouched for by the Go checksum database.

## `architectures`

A map from package architecture (`amd64`, `arm64`) to:

| Key | Meaning |
| :--- | :--- |
| `architectures.<arch>.name` | The architecture in your file names |
| `architectures.<arch>.upstream` | Upstream's name for it, per operating system (`github` only) |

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
