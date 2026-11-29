# SPEC-005: fixes from the repository audit

Status: APPROVED (2026-11-29).

## 1. Goal

Fix the nine findings of the audit made after `v0.4.0`.

## 2. Fixes

1. **Go cross-check.** A file that is only in the archive is accepted only under `api/`,
   `doc/`, `misc/` or `test/`. Anything else, such as an added file under `src/`, fails.
   Measured on go1.21.0 and go1.24.0 (linux and windows amd64) and go1.27.4 (also linux
   arm64): every file outside the module is under those four folders, none under `src/`,
   vendor folders are in the module. Files in the four folders stay unverified (Go
   compiles none of them). If upstream adds a folder, the build fails and the list is
   updated.
2. **`repository init --replace`** keeps `package.msi.upgrade_code` of the existing
   descriptor. If that file is not YAML, init stops instead of making a new code. A new
   code is made only when there is no valid one.
3. **403 in the web source** counts as "not ready", like 404 and 410: S3 and CloudFront
   answer it for missing files. If every version answers 403 the run still fails.
4. **Packages changed between build and publish.** Each build job writes the SHA-256
   list of its packages to a job output (`sums_amd64`, `sums_arm64`). Job outputs cannot
   be changed by a later job; stored artifacts may be. One shared step checks the
   downloaded packages against it (`sha256sum -c --strict`, same number of files, an
   empty list fails): in `publish` before attestation and signing, and in `test`, so that
   dry runs exercise it.
5. **MSI shortcut icon.** `package.msi.shortcuts[].icon`, also under overrides, follows
   the rules of a content `src`: inside the repository, or `upstream:` inside the
   download.
6. **Tag without a number.** `repository init` writes `{version}` in a checksums file
   name only when a version was found.
7. **One archive walker**, in `internal/archive`, used by the Go cross-check too.
8. **`release show`** prints targets sorted.
9. **Stalled downloads.** A request is cancelled after 2 minutes without data, headers
   or body. `gh` and `go` commands are not covered.

## 3. Threat model

| # | Threat | Mitigation |
|---|---|---|
| A1 | Compromised go.dev adds files to a Go archive | Fix 1 |
| A2 | Hostile program on a test runner replaces stored packages | Fix 4; it trusts the build job and GitHub's job outputs |
| A3 | Descriptor reads runner files through an icon path | Fix 5 |
| A4 | Server stalls to hold a runner | Fix 9; a slow trickle is still bounded only by the job timeout |

## 4. Acceptance criteria

A failing test first for each of fixes 1, 2, 3, 5, 6, 8 and 9. Fix 4: actionlint, the
check run locally on a good, a changed, an extra and a missing file, and a dry run of a
packaging repository. Fix 1 is also proven by a real build of the latest Go.
