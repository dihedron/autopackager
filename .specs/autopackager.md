# SPEC-001: autopackager, descriptor-driven repackaging of upstream releases

Status: APPROVED (2026-11-28), including the key management commands of §6.1. Spikes
(§6) done.

## 1. Goal

One tool, shared by many repositories, that detects a new upstream release of an open
source utility and publishes it as signed DEB, RPM and APK packages and unsigned MSI
packages. Each
packaged product lives in its own repository (`autopackager-golang`, `autopackager-gitleaks`, ...) which
holds a descriptor `autopackage.yaml`, a short workflow, the public signing keys and any
extra files to ship. It holds no Go code and no build logic.

It generalises the pipeline of autopackager-golang (its SPEC-001): plan, verify, package, smoke
test, draft release, publish.

Non-goals: apt/yum/apk repositories, building from source (e.g. ZLS), pre-releases,
automatic backfilling of old versions, more than one product per repository, non-GitHub CI (GitLab is in `backlog.md`).

## 2. Components

| Component | Content |
|---|---|
| `cmd/autopackager` | The CLI. All logic: descriptor, discovery, planning, download, verification, extraction, packaging, publishing |
| `.github/workflows/package.yml` | Reusable workflow (`workflow_call`) with the plan, build and publish jobs |
| `action.yml` | Composite action that builds the CLI from the action's own pinned source and runs one command, for users who want their own workflow |

A single action cannot define separate jobs with separate permissions, hence the reusable
workflow is the main entry point and the action is the building block.

### 2.1 Command line

```
autopackager descriptor validate
autopackager release show    [--version V]
autopackager release plan    [--version V [--omit OS/ARCH]...] [--revision N] [--ignore-published]
autopackager release build   --arch A --version V [--revision N] [--output dist]
autopackager release test    --arch A --version V [--revision N] [--dir dist] [--keys keys] [--previous FILE]
autopackager release publish --version V [--revision N] [--omit OS/ARCH]... --dir dist
autopackager repository init [--interactive] [--with-keys] [--upstream TYPE[:SPEC]] [--pin SHA] [--replace]
autopackager key generate    --out DIR
autopackager key publish     --from DIR [--replace]
autopackager key upload      --from DIR [--replace] [--yes]
autopackager key show
autopackager version         [-v]
```

`release build` works locally without GitHub, and produces unsigned packages when no key
is configured. This replaces the per-project Makefiles.

`release test` installs the built packages and needs no private key. On Linux it runs one
container per format (§8). On Windows it installs the MSI on the machine it runs on, so it
belongs on a disposable runner. `--previous` installs an earlier package first, to test the
upgrade. `release plan --ignore-published` plans even a version already released, for dry
runs.

### 2.2 Libraries

`github.com/jessevdk/go-flags`, `gopkg.in/yaml.v3` (or the YAML module nFPM already
brings in), `github.com/goreleaser/nfpm/v2` **as a library**, so its version is pinned and
checksummed by `go.sum`; v2.49.0 is the minimum (older ones emit broken apks and have no
MSI support). nFPM and `go.digitalxero.dev/go-msi` are replaced by forks (§9).
GitHub releases are read and written through `gh`, as autopackager-golang does.

## 3. The descriptor

Unknown keys are errors. Placeholders are limited to `{version}`, `{tag}`, `{arch}`
(upstream name) and `{arch_name}` (our file name); there is no template language. The
`web` source adds `{major}`, `{minor}`, `{url}` and `{series}` (`web-source.md`).
Content sources starting with `upstream:` accept `{version}` and, except for `golang`,
`{arch}` (the upstream name for the package's operating system).

```yaml
apiVersion: autopackager/v1

upstream:
  type: github                      # github | golang | web (web-source.md)
  repo: gitleaks/gitleaks
  tag: "v{version}"                 # how upstream tags map to versions
  asset:                            # by operating system
    linux: "gitleaks_{version}_linux_{arch}.tar.gz"
    windows: "gitleaks_{version}_windows_{arch}.zip"
  minAge: 24h                       # ignore releases younger than this
  verify:
    - type: checksums-file
      asset: "gitleaks_{version}_checksums.txt"
    - type: github-digest

architectures:                      # package arch -> names; a system upstream does not
                                    # build is left out (partial-targets.md)
  amd64: { upstream: { linux: x64,   windows: x64 },   name: x86-64 }
  arm64: { upstream: { linux: arm64, windows: arm64 }, name: arm64 }

release:
  tag: "v{version}"
  asset: "gitleaks-{arch_name}-{version}"   # revision and extension are appended
  formats: [deb, rpm, apk, msi]

package:                            # nFPM schema; version, arch, release and signature are set by the tool
  name: gitleaks
  epoch: 1
  maintainer: "Andrea Funtò <dihedron.dev@gmail.com>"
  description: Detect secrets in git repositories, files and streams.
  vendor: gitleaks
  homepage: https://github.com/gitleaks/gitleaks
  license: MIT
  contents:
    - src: upstream:gitleaks        # "upstream:" = inside the extracted download
      dst: /usr/bin/gitleaks
      file_info: { mode: 0755 }
    - src: upstream:LICENSE
      dst: /usr/share/doc/gitleaks/LICENSE

test:                               # run in a clean container after installation
  command: [gitleaks, version]
  expect: "{version}"
```

Other `src` values are paths inside the packaging repository.

MSI packages are built from the upstream Windows archive. `package.overrides.msi.contents`
lists the Windows files and `package.msi.upgrade_code` is required. A Windows executable without a version resource must be listed in
`package.msi.file_versions` with an empty value, or nFPM refuses to build.

Inside `package`, the loader rejects what only the tool sets (version, release, arch,
signatures), `$`, YAML aliases, merge keys, custom tags, empty values, `src`, script or
changelog paths that leave their root, and glob braces or classes in `src`.

Further needs found in the existing packaging repositories are in `use-cases.md`.

## 4. Upstream sources and verification

| Source | Discovery | Verification available |
|---|---|---|
| `github` | highest non-draft, non-prerelease release of `repo`, or the one tagged for a given version | `checksums-file`, `github-digest` |
| `golang` | highest stable version of `https://go.dev/dl/?mode=json`; a given version from `&include=all` (module cross-check needs Go 1.21 or later) | feed sha256 and the `golang.org/toolchain` module cross-check; files outside the module only under `api/`, `doc/`, `misc/` and `test/` (`audit-fixes.md`) |
| `web` | version numbers found on an index page of any HTTPS server (`web-source.md`) | `signature` (OpenPGP, key in the repository), `checksums-file` (SHA-256 or SHA-512) |

At least one verification is mandatory and all listed ones must pass. For gitleaks 8.30.1
both the checksums file and the GitHub digest come from the same origin as the archive, so
they detect corruption and later replacement of one of them, **not** a compromised upstream
account. A query for GitHub attestations of the x64 archive returned 404. `minAge` gives
time for a bad release to be retracted.

Later (see `backlog.md`): bare binaries and minisign signatures.

A source is a Go interface with three operations: return the latest release, return a
given version, and download a file with its verification. Descriptors cannot run commands to discover or verify anything.

## 5. Versions, names, idempotency

- Versions are dot-separated integers (1 to 4 parts), compared numerically. Anything else
  is rejected. Projects with other schemes are out of scope for v1.
- A version is done iff a published release with the expanded `release.tag` (or a revision
  of it) exists. A leftover draft is replaced. Published releases are never modified.
- Packaging revisions (`-2`, rpm `Release: 2`) are manual only, as in autopackager-golang.
- Scheduled runs package only the latest version.
- A manual run may package any earlier stable version (`--version`, for example Go
  1.26.11), with or without a revision. It must pass the same verification; `minAge`
  does not apply, since a person chose it. Drafts and pre-releases are still refused.
- A release lacking the file of any target is refused. With `--version` only, `--omit
  windows/arm64` (repeatable) leaves a target out on purpose; it must be one the
  descriptor builds, at least one must remain, and the release notes list it. Scheduled
  runs never omit.
- A system the descriptor leaves out of an architecture builds no package and is listed
  in the release notes like an omitted one (`partial-targets.md`).
- Only the highest published version is marked "latest" on GitHub.
- Each release carries the packages, `SHA256SUMS`, `SHA256SUMS.asc`, the public keys and a
  build provenance attestation.

## 6. Workflow and consumer repository

```yaml
# autopackager-gitleaks/.github/workflows/package.yml
name: package
on:
  schedule: [{ cron: "23 */6 * * *" }]
  workflow_dispatch:
    inputs:
      version:  { type: string }
      revision: { type: string, default: "0" }
      omit:     { type: string }
      dry_run:  { type: boolean, default: false }
permissions: {}
jobs:
  package:
    uses: dihedron/autopackager/.github/workflows/package.yml@<commit SHA>
    permissions: { contents: write, id-token: write, attestations: write }
    with:
      version: ${{ inputs.version }}
      revision: ${{ inputs.revision || '0' }}
      omit: ${{ inputs.omit }}
      dry-run: ${{ inputs.dry_run == true }}
    secrets: inherit
```

Jobs: **plan** (read only), **build** (matrix per architecture: download, verify, extract,
package, sign), **test** (`release test` per architecture and operating system, on native
runners that never receive a secret, so upstream binaries never run where private keys
are), **publish** (attest, draft, upload, count, make public; only from `main`, on a schedule
or manual run, never on a dry run). **test** and **publish** first check the downloaded
packages against the SHA-256 list each **build** job puts in its outputs. Signing
secrets `GPG_PRIVATE_KEY`, `GPG_PASSPHRASE`, `APK_PRIVATE_KEY` live in the consumer's
`release` environment, restricted to `main`, one set of keys per repository. Public keys are
`keys/<package name>.gpg.pub` and `keys/<package name>.rsa.pub`; the latter is also the apk
key name.

Spike results (2026-11-28, run 46125970180 of autopackager-gitleaks):

- The called job, declaring `environment: release`, receives the caller environment secret
  only when the caller uses `secrets: inherit`; without it the secret is empty. `inherit`
  also exposes every other secret of the caller to the called workflow (covered by T8).
- `job.workflow_repository` and `job.workflow_sha` identify autopackager at the called
  commit, and checking them out works. `github.workflow_sha` is the caller commit: do not
  use it.

### 6.1 Repository setup and signing keys

All commands act on the packaging repository in the current directory, read the package
name from the descriptor, and never commit or push.

| Command | Effect |
|---|---|
| `key generate --out DIR` | Creates the GPG key (RSA 4096, sign only, 2 year expiry, random passphrase), its revocation certificate and the apk RSA 4096 key. `DIR` must be new or empty, outside any git work tree; mode 0700, files 0600. No `gpg` or `openssl` needed |
| `key publish --from DIR` | Writes the two public keys to `keys/` (they are also attached to every release). No keyserver upload |
| `key upload --from DIR` | Creates the `release` environment restricted to `main` and sets `GPG_PRIVATE_KEY`, `GPG_PASSPHRASE`, `APK_PRIVATE_KEY` through `gh`, values on standard input only. Shows the target repository and asks for confirmation (`--yes` to skip) |
| `key show` | Fingerprints and expiry of the public keys; whether the environment and the three secrets exist. GitHub cannot return secret values, so a match is proven only by a signed build |
| `repository init` | First setup: writes the descriptor and the workflow; with `--with-keys` also runs the three key steps (SPEC-003, `repository-init.md`) |

Existing key files and secrets are replaced only with `--replace` (rotation). After upload
the user moves `DIR` to offline storage or deletes it; the command says so and does not
delete it. Dry runs use throwaway keys generated by the same code.

## 7. Threat model

Assets: integrity of packages that users install as root; the signing keys; the write
token of each consumer repository; autopackager itself, which every consumer runs.

| # | Threat | Mitigation |
|---|---|---|
| T1 | Download corrupted or replaced | HTTPS only; mandatory verification (§4); hard failure |
| T2 | Upstream account or release compromised | Independent second source where one exists (golang module); `minAge`; residual risk accepted and stated in each README |
| T3 | Hostile tag, version or asset name reaches shell, paths or tags | Strict version grammar; all names built from the descriptor; downloaded names must match exactly; values reach workflow steps through environment variables only |
| T4 | Malicious archive: path traversal, absolute paths, escaping links, device files, bombs | Own extraction into an empty directory through `os.Root`; reject such entries; limits on size and file count; drop setuid and setgid bits; accepted types are `tar.gz`, `tar.xz` and `zip`, and the xz decoder (`github.com/xi2/xz`) refuses dictionaries over 128 MiB |
| T5 | Descriptor reads files outside its sources (e.g. runner files into a package) | `src` and MSI shortcut `icon` must resolve inside the repository or the extracted tree, symlinks included; nFPM environment expansion is not applied to descriptor values |
| T6 | Upstream binary steals the signing keys during the installation test | The test job has no secrets; its containers get only the package and **public** keys, and no network (prerequisites are installed in a prepared image) |
| T23 | A server stalls to hold a runner | A request without data for 2 minutes is cancelled; a slow trickle is bounded only by the job timeout |
| T22 | A program run by a test job replaces stored packages before they are signed | Checked against the checksums in the build job outputs, which later jobs cannot change |
| T7 | Signing keys leaked | Protected environment; keys written to a mode 0700 temporary directory and removed; never logged; pull requests get no secrets; dry runs use throwaway keys |
| T8 | Compromise of autopackager or of an action spreads to all consumers | Consumers pin a commit SHA; third-party actions pinned by SHA; branch protection on autopackager; `govulncheck` and secret scan in CI |
| T9 | Over-privileged token | `permissions: {}` by default; write access only in publish |
| T10 | Partial or overwritten release | Draft, upload, check every planned asset, then publish; existing releases untouched |
| T11 | Maintainer scripts run as root | Only from the consumer repository, never from upstream; reviewed like code |
| T12 | Pull request changes the descriptor to publish something | Publishing runs only from `main` on schedule or manual dispatch |
| T13 | SSRF or plain HTTP through descriptor URLs | `github` and `golang` build their own URLs; `web` takes them from the reviewed descriptor, never a host from upstream data; HTTPS only, redirects included |
| T21 | Hostile or compromised web upstream | See `web-source.md` §6 |
| T14 | Scheduled workflow disabled after 60 days of inactivity | Documented, accepted |
| T15 | Unsigned MSI replaced after download | `SHA256SUMS` signature and attestation; Windows itself verifies nothing (accepted until signing, `backlog.md`) |
| T16 | Installer damages `PATH`, or adds a user-writable folder to it | Native `Environment` table, only our entry appended and removed; per-machine install under Program Files; Windows tests |
| T17 | Forked dependencies miss upstream fixes or are altered | Minimal patches, pinned commits, `govulncheck`, dropped once upstream releases them |
| T20 | An old, vulnerable version is published and taken for current | Manual runs only; the release is not marked "latest" and its notes give the version asked for |
| T18 | Private keys leak during setup | `DIR` outside git trees with restrictive modes; values never in arguments, environment of other processes or logs |
| T19 | Keys uploaded to the wrong repository, or a working key overwritten | Repository shown and confirmed; replacement only with `--replace`; environment restricted to `main` |

## 8. Acceptance criteria (tests written first)

Unit, offline (`httptest`, fake release lister):

- AC1 The example descriptors for gitleaks and golang validate; unknown key, unknown
  placeholder, missing verification or unsupported architecture or format fail.
- AC2 `github` source ignores drafts, pre-releases and releases younger than `minAge`; a
  missing asset for any architecture fails the whole plan.
- AC3 Plan: nothing published gives all architectures; published tag or revision gives an
  empty plan; draft counts as not done; existing revision is refused.
- AC4 Invalid versions are rejected.
- AC5 Wrong digest, missing checksum line or a golang module mismatch stop the build.
- AC6 Every hostile archive of T4 and every escaping `src` of T5 is rejected.
- AC7 A fake upstream gives deb, rpm and apk with the expected names, version, release and
  contents; signatures verify with throwaway keys; the MSI has
  the expected upgrade code, version, files and `Environment` row.
- AC8 Publish refuses an existing published release and a missing planned asset.
- AC9 Generated keys sign packages that verify; unsafe `DIR` and overwrite without
  `--replace` are refused; with a fake `gh`, secrets arrive on standard input and never in
  arguments or logs.

- AC10 A given earlier version is planned, verified and built; unknown, draft or
  pre-release versions are refused.

Integration: container smoke test per format and architecture (signature, tamper,
install, `test.command`, removal leaves no packaged file); dry run of the workflow from
each consumer repository.

Fuzzing: version parser, descriptor loader, archive extractor. No benchmarks (I/O bound).
No soak: run to completion; watch the first scheduled runs for two days.

## 9. MSI

MSI is part of the first delivery.

- Built with nFPM on Linux from the upstream Windows zip, for x64 and arm64.
- Unsigned; signing is in `backlog.md`.
- **PATH without scripts.** Released nFPM has no option for environment variables and
  go-msi cannot fill the Windows Installer `Environment` table it defines. Our forks add
  both (`dihedron/go-msi` and `dihedron/nfpm`, branch `autopackager`), used through
  `replace` directives pinned to a commit; both changes are to be sent upstream and the
  forks dropped once released there. A descriptor asks for it with
  `package.msi.environment: [{name: PATH, value: "[INSTALLFOLDER]", mode: append}]`. The
  installer appends the folder to the machine `PATH` and removes only that entry on
  uninstall. For `PATH`, autopackager accepts only `append` of `[INSTALLFOLDER]` or a
  folder below it (T16).
- No MSI maintainer scripts: nFPM starts every script, `.bat` and `.cmd` included, through
  PowerShell, which some organisations disable. autopackager rejects `scripts` for MSI.
- `msi.upgrade_code` is mandatory in the descriptor, so it never changes by accident.
- MSI versions are `major.minor.build` (at most 255.255.65535). A version that does not
  fit fails the build instead of being truncated. Packaging revisions share that version,
  so `allow_same_version` is set.
- The `test` step runs on Windows runners: install, `PATH` entry present, command, upgrade
  from the previous release if any, uninstall, `PATH` restored.
- nFPM's MSI support is new (first released in 2.49.0): treat it as immature.

### 9.1 Delivery

1. CLI, both source types, all four formats, workflow, action; `autopackager-gitleaks` as the first
   consumer.
2. Migrate `autopackager-golang`: delete its Go code and Makefile logic, add the descriptor. Asset
   names, public key file names and `go{version}` tags stay.
3. Further source types, one per product that needs it.

## 10. Documentation

autopackager attaches to each of its releases a single PDF guide (setup, operation,
architecture and design), built from Markdown sources in `docs/` (AGENTS.md rule 12).
Packaging repositories keep a README only.

How autopackager releases itself, the guide included, is SPEC-002 (`releases.md`).

## 11. Decisions

| # | Question | Decision |
|---|---|---|
| Q1 | Signing keys | Decided: one key pair set per repository |
| Q2 | gitleaks install path | Decided: `/usr/bin` |
| Q3 | PDF documentation | Decided: one PDF guide for autopackager (§10) |
| Q4 | MSI timing, signing, PATH | Decided: first delivery, unsigned, native `Environment` table (§9) |
| Q5 | `minAge` default | Decided: 24h for `github`, 0 for `golang`, overridable per descriptor |
| Q6 | Public key file names | Decided: `<package name>.gpg.pub` and `.rsa.pub` |
