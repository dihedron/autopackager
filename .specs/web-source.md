# SPEC-004: the `web` upstream source

Status: APPROVED (2026-11-29).

## 1. Goal

autopackager packages GitHub releases and Go. Much software is published on plain web
servers (Apache, HashiCorp, S3-hosted pages and others). The `web` source reads an index
page, finds versions with a regular expression and builds download addresses from
templates. Packaging repositories still hold no code: there are no scripts and no HTML
parser.

## 2. Descriptor

```yaml
upstream:
  type: web
  index: https://downloads.apache.org/zookeeper/
  version: 'href="zookeeper-(?P<version>[0-9.]+)/"'
  url:                  # by operating system, like github's asset
    linux: https://downloads.apache.org/zookeeper/zookeeper-{version}/apache-zookeeper-{version}-bin.tar.gz
  minAge: 24h           # optional, default 0
  verify:
    - { type: signature, url: "{url}.asc", key: upstream.asc }
    - { type: checksums-file, url: "{url}.sha512" }
```

A checksums file may be signed itself, with `signature: <address>` and `key: <file>`.

When versions are listed one folder down, `series` finds the folders on the index and
`folder` gives their address; `version` then applies to each folder:

```yaml
  index: https://cmake.org/files/
  series: 'href="v(?P<series>[0-9.]+)/"'
  folder: https://cmake.org/files/v{series}/
  version: 'href="cmake-(?P<version>[0-9.]+)-linux-x86_64\.tar\.gz"'
```

Validation:

- `index` is an HTTPS address without user information.
- `version` is a valid RE2 expression with exactly one named group, `version`; `series`
  likewise with `series`. The expressions apply to the raw page, whatever its type.
- `series` and `folder` come together or not at all; `folder` holds `{series}`.
- Addresses in `url`, `verify` and `folder` are HTTPS. Placeholders (`{version}`,
  `{major}`, `{minor}`, `{arch}`, `{arch_name}`) appear only after the host. `{url}`,
  the download address, may start a verification address. A version without a minor
  part has `{minor}` 0.
- A download address has no query or fragment; its last path element is a plain file
  name ending in `.tar.gz`, `.tgz`, `.tar.xz`, `.txz` or `.zip`.
- `url` is required for every operating system the release formats need;
  `architectures.<arch>.upstream` names those upstream builds for the architecture
  (`partial-targets.md`).
- `verify` holds at least one `signature` or `checksums-file`. A signature needs `key`,
  a local path in the packaging repository.
- `web` refuses `repo`, `tag` and `asset`; `github` and `golang` refuse the fields above.

## 3. Behaviour

- Latest version: matches of `version` that are dotted numbers (SPEC-001 §5), tried from
  the highest down. With `series`, folders are read from the highest series down.
- Every wanted download and verification file is asked with `HEAD`. A version with a
  file answering 403, 404 or 410 is skipped with a warning (S3 answers 403 for a missing
  file); any other failure is an error.
  At most 10 versions are tried, and none ready is an error.
- With `minAge` above 0, a version with a file younger than it is skipped the same way;
  a missing or unreadable `Last-Modified` is an error.
- A given version (`--version`) does not need the index, since old versions leave it:
  its addresses are built and checked with `HEAD`; `minAge` does not apply.
- Download: verify the signature of the checksums file, read the digest, download,
  compare, verify the signature of the download. Any failure leaves no file.

## 4. Verification

- Signatures are detached OpenPGP signatures, armored or binary
  (`github.com/ProtonMail/go-crypto`).
- The key file is a binary key ring or holds one or several armored public key blocks,
  as published `KEYS` files do. It is read from the packaging repository without
  following links out of it. Expired and revoked keys are refused: the maintainer
  updates the file.
- Checksums are SHA-256 or SHA-512. A list entry matches the file name, or its path
  relative to the folder of the list, with or without a leading `./`. A file holding a
  single digest and nothing else is accepted. Other layouts are refused.

## 5. `repository init`

- `--upstream web:https://...`; the interactive question takes the same form.
- Guesses come from `href` values only. The most frequent link holding a version gives
  `version`. If that link is a folder, the folder of the highest version is read too;
  longer versions inside it give `series` and `folder`. The file names give download
  addresses, architectures (as for GitHub), the checksums file (`.sha512`, `.sha256`,
  sums lists) and the signature (`.asc`, `.sig`).
- The key file is asked (default `upstream.asc`). init never downloads or writes a key:
  it says to save it from upstream and to check its fingerprint.
- Archives are inspected only when they can be verified.
- Without `--interactive`, what cannot be guessed stays a placeholder.
- Description, vendor, homepage and license are asked.
- Not covered: `<base href>`, links built by JavaScript, deeper navigation.

## 6. Threat model

| # | Threat | Mitigation |
|---|---|---|
| W1 | Hostile index page | Only dotted numbers are taken from it and put into the templates; size limit; linear-time regular expressions; bounded number of requests |
| W2 | Compromised web server | A signature holds as long as the key is safe; unsigned checksums from the same server detect corruption only, which the generated files and the documentation say |
| W3 | Swapped key | The key changes only through a commit in the packaging repository; no key is fetched at run time |
| W4 | Request forgery or plain HTTP through descriptor addresses | HTTPS only, redirects included; no host comes from upstream data |
| W5 | `Last-Modified` forged | `minAge` only delays rushed releases; it is no defence against the server |
| W6 | Key file path escapes the repository | Local path, opened through `os.Root` |

## 7. Acceptance criteria

1. The descriptor examples validate; each rule of §2 broken is refused.
2. Against a test server: the highest ready version is chosen; versions with missing or
   young files are skipped; both layouts of §2 work.
3. A wrong digest, a bad or foreign signature, an expired key and a symlinked key file
   fail and leave no download.
4. `repository init` on fake index pages gives descriptors that validate.
5. Real servers: `repository init`, `release show` and `release build` for Apache
   ZooKeeper, HashiCorp Terraform and CMake.
6. Fuzz: version extraction, checksum parser, key file reader.

## 8. Portal sweep (2026-11-29)

36 of 39 index pages gave versions with one regular expression (not: `dl.min.io`, which
answers 410; `cache.ruby-lang.org`, whose top level lists series; the Rust channel file,
too poor to pick from). Signatures and keys were not verified during the sweep.

| Publisher | Fits | Note |
|---|---|---|
| Apache ZooKeeper, Maven, Tomcat, Kafka | yes | `.asc`; `.sha512` of Kafka has an unsupported layout |
| HashiCorp, Node.js, Bitcoin Core | yes | signed checksums list |
| Helm, Gradle, Grafana, Dart, Go | yes | checksums |
| Elastic, Julia, Tor, Mozilla, MariaDB, nginx (Windows) | yes | |
| CMake, Blender | yes | two levels |
| Python, PostgreSQL, GNU, Apache httpd | fetch only | source releases; autopackager does not compile |
| Kubernetes, Jenkins | no | bare binary, `.war` |
| Zig | no | minisign |
| Flutter, SourceForge | no | no checksum or signature file found |

Most CNCF projects sampled publish on GitHub, with digests: the `github` source covers
those that attach archives.

## 9. Not included

Bare binaries and `.war` files, `.tar.bz2`, minisign and Sigstore signatures,
unverifiable downloads, compiling sources, S3 listing pagination, login, version formats
other than dotted numbers, signatures for `github` sources, Nexus.
