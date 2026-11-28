# SPEC-002: releases of autopackager

Status: APPROVED (2026-11-28), decisions D1-D5 as proposed.

## 1. Goal

autopackager releases itself like the other Go projects of its author: a pushed `vX.Y.Z`
tag runs GoReleaser, which publishes binaries, packages, checksums, SBOMs and the PDF
guide on GitHub. Packaged products are out of scope: they keep SPEC-001 (autopackager
uses nFPM as a library and publishes through `gh`).

Consumers keep pinning a commit SHA of the reusable workflow, which builds autopackager
from source (SPEC-001 T8). Releases serve people running the CLI on their machine.

## 2. Deliverables

| File | Content |
|---|---|
| `.goreleaser.yaml` | Builds, archives, packages, SBOMs, checksums, signature, release |
| `.github/workflows/release.yml` | On tags `v[0-9]+.*`: checks, guide, `make release` |
| `.github/workflows/docs.yml` | Builds the guide when `docs/` changes and attaches it to the run |
| `Makefile`, `release.mk`, `help.mk` | `help`, `docs`, `snapshot`, `release`, `release-major\|minor\|patch` |
| `docs/build.sh`, `docs/common/`, `docs/guide/` | The single PDF guide (AGENTS.md rule 12), with `docs/common/artwork/logo.png` |
| `tools/msi/` | Builds the MSI packages with the forked nFPM library |
| `packaging/signing-key.asc` | Public key of the release signing key |
| `LICENSE` | BSD-3-Clause, as `pkg/metadata` already states |

## 3. Release content

- Binaries: `linux`, `darwin`, `windows` on `amd64` and `arm64`; static, `CGO_ENABLED=0`,
  `-trimpath`, reproducible timestamps. Build metadata through `pkg/metadata`.
- Archives: `tar.gz`, `zip` for Windows, with `LICENSE` and `README.md`; a source archive.
- `deb`, `rpm`, `apk` for Linux: `/usr/bin/autopackager`, signed when the key is present.
  `apk` is the exception: it needs an RSA key in PEM form, so only the checksums and the
  attestation cover it.
- MSI for Windows `amd64` and `arm64`, per machine, appending its folder to `PATH`
  (SPEC-001 §9). Unsigned (`backlog.md`). One upgrade code per architecture, never changed.
  The MSI version is `major.minor.patch`: release candidates share it with the final
  release, so same-version upgrades are allowed.
- GoReleaser (without a Pro licence) builds no MSI, and its nFPM lacks the forks' `PATH`
  support. A post-build hook therefore runs `tools/msi`, which uses the nFPM library of
  `go.mod` and so adds no dependency; checksums and release include the files as extra
  files.
- One CycloneDX SBOM per package (`syft`).
- `docs`: `autopackager-guide-<version>.pdf`.
- `*_checksums.txt` covering all of the above, its detached GPG signature
  (`.asc`), and a GitHub build provenance attestation, the MSI files included.
- A tag with a pre-release suffix gives a GitHub pre-release.
- GoReleaser builds from the clone, so the forked dependencies (`replace`) apply.
  `go install ...@version` stays unsupported (SPEC-001 §9).

## 4. Process

1. `make release-patch|minor|major` requires a clean `main` equal to `origin/main`, runs
   lint, tests, `govulncheck` and the secret scan, then pushes the annotated tag.
2. `release.yml` first builds a snapshot and tests the MSIs on Windows (AC8). It refuses a tag whose commit is not on `main`, runs the same checks, checks
   that `packaging/signing-key.asc` is the signing key, builds the guide and runs
   `make release`. Actions are pinned by SHA, as are the versions of GoReleaser, Syft and
   the documentation images.
3. `make snapshot` builds everything locally, unsigned without a key, publishing nothing.

The signing key is a new one, only for autopackager releases (never a key of a packaging
repository). Its private half and passphrase are secrets `GPG_PRIVATE_KEY` and
`GPG_PASSPHRASE` of the environment `release`, which only tags `v*` may use. The
maintainer creates and uploads it.

## 5. The guide

One PDF, chapters in `docs/guide/`: introduction; installation and verification; setting
up a packaging repository; descriptor reference; command reference; signing keys and
rotation; operation (schedules, dry runs, failures, revisions); architecture and design;
threat model. Diagrams in Mermaid; landscape pages for what does not fit. Built with the
pinned pandoc and mermaid containers and the filters used by drun; any warning fails the
build.

## 6. Threat model

| # | Threat | Mitigation |
|---|---|---|
| R1 | A tag on an unreviewed commit releases it | Workflow refuses commits not on `main`; ruleset restricting `v*` tags to the maintainer |
| R2 | Signing key leaked | Dedicated key; environment limited to `v*` tags; written to a private temporary file, removed even on failure; never on pull requests |
| R3 | Compromised build tool or action | Pinned by SHA or exact version with digest; minimal job permissions |
| R4 | Artifact replaced after publication | Signed checksums and provenance attestation |
| R5 | Wrong key signs a release | Compared with the committed public key before building |
| R6 | Release from stale or dirty sources | Checks of §4.1; GoReleaser refuses a dirty tree |
| R7 | Forked dependencies | As SPEC-001 T17 |

## 7. Acceptance criteria

- AC1 `make snapshot` on a clean tree yields every item of §3 except signature and
  attestation; `goreleaser check` passes.
- AC2 The snapshot binary's `version` and `version -v` show version, commit and date.
- AC3 The deb, rpm and apk install in containers, `autopackager version` runs, removal
  leaves nothing.
- AC4 The guide builds without warnings; every command and descriptor key appears in it
  (checked by a test).
- AC5 `make release-*` refuses a dirty tree, another branch and an unpushed `main`, and
  computes the next version, the first one included.
- AC6 With a throwaway key, signature and key check pass; with another public key the
  check fails.
- AC7 A release candidate `v0.1.0-rc.1` produces a verified pre-release before `v0.1.0`.
- AC8 On Windows runners the `amd64` and `arm64` MSIs install, `autopackager
  version` runs from the new `PATH` entry, and uninstall restores `PATH`; the release is
  published only afterwards.

## 8. Decisions

| # | Question | Decision |
|---|---|---|
| D1 | Signing | GPG-signed checksums and signed packages, as drun, plus attestation |
| D2 | Platforms | Linux, macOS, Windows; amd64 and arm64, no 32-bit |
| D3 | Packages of autopackager | deb, rpm, apk, and MSI for amd64 and arm64 |
| D4 | License | BSD-3-Clause |
| D5 | First version | `v0.1.0-rc.1`, then `v0.1.0` |
