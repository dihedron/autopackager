# SPEC-003: `repository init`

Status: APPROVED (2026-11-29).

## 1. Goal

Setting up a packaging repository means writing `autopackage.yaml` and the caller workflow
by hand. `autopackager repository init` generates both from the upstream project and, if
asked, sets up the signing keys. It replaces the never built `repo init` of SPEC-001.

## 2. Behaviour

```
autopackager repository init [--interactive] [--with-keys] [--upstream TYPE[:SPEC]]
                             [--pin SHA] [--file autopackage.yaml] [--replace]
```

- Writes `autopackage.yaml` and `.github/workflows/package.yml`. If either exists, it
  writes nothing unless `--replace`. For `golang` it also writes `etc/google-golang.sh`,
  which the package contents name, if that file is missing.
- Both modes retrieve what they can (directory, git, `gh`, the downloaded archive).
- Guesses (used as values without `--interactive`, proposed as defaults with it):
  - name: directory name without the `autopackager-` prefix; upstream: `github:NAME/NAME`, or
    `golang` for the name `golang`; `--upstream` overrides;
  - maintainer: git `user.name` and `user.email`;
  - from `gh`: description, license, homepage, vendor; from the latest release: tag
    pattern, Linux `tar.gz` or `tar.xz` and Windows `zip` asset patterns for `amd64` and `arm64`,
    checksums file, GitHub digest; `msi` only when Windows assets exist; the MSI upgrade
    code of the descriptor being replaced, else a new random one. Windows is left out of
    an architecture upstream builds only for Linux (`partial-targets.md`);
  - from the downloaded, verified `amd64` archives (existing source and `archive.Extract`):
    executable path and LICENSE file, with the version and the upstream architecture in
    them written as `{version}` and `{arch}`. Nothing from them is executed;
  - `test`: `[NAME, --version]`, expecting `{version}`; asset names
    `NAME-{arch_name}-{version}`; `minAge` 24h;
  - `golang`: the fixed contents of the golang descriptor.
- Workflow pin: the commit the binary was built from, if it is a full SHA, or `--pin`.
  Cron minute derived from the name.
- Without `--interactive`: both files are always written. Every unknown value becomes a
  placeholder such as `<maintainer name>`, `<maintainer email>`, `<upstream repository>`
  or `<autopackager commit SHA>`; this includes values that are ambiguous and everything
  that needs an unreachable upstream or `gh` (with a warning). The command lists the
  placeholders and the next commands, and exits 0. No key step.
- Placeholders never get into a package: `descriptor.Parse` refuses a descriptor that
  still holds one of these exact strings, so `descriptor validate` and builds fail until
  they are filled; GitHub refuses the workflow pin placeholder.
- With `--interactive`: asks every value, proposing the guess as the default in brackets
  (Enter keeps it; no default when unknown). An empty or invalid answer is asked again.
  Shows the files and asks to write them. End of input writes nothing. Keys are not
  mentioned.
- `--with-keys` implies `--interactive`. After the files are written it asks the key
  directory (default `~/autopackager-keys/NAME`) and generates the keys, then asks to
  publish the public keys and to upload the private ones (existing `keys.Generate`,
  `Publish`, `Upload`; default no; remind to commit and push the public keys before
  uploading). A failing key step keeps the files and says how to finish.

### `--upstream`

| Value | Meaning |
|---|---|
| `github:OWNER/NAME` | releases of a GitHub repository |
| `golang` | the Go distribution; takes no spec |
| `web:https://...` | releases listed on a web page (`web-source.md` §5) |
| `gitlab:OWNER/NAME` | refused as not supported yet |
| anything else | refused, naming the accepted forms |

The interactive question takes the same syntax. The descriptor format does not depend on
it.

## 3. Threat model

| # | Threat | Mitigation |
|---|---|---|
| I1 | Hostile upstream metadata or asset names inject YAML or nFPM keys | Every value YAML encoded into the template; a guess that fails validation is replaced by a placeholder; `$` removed from free text |
| I2 | Terminal escape sequences in upstream text | Control characters stripped before printing |
| I3 | Hostile archive | Existing verified download and safe extraction into a temporary directory |
| I4 | Wrong upstream guessed (`NAME/NAME` squatted) | Upstream printed prominently; interactive confirms it; the user reviews the files before commit |
| I5 | Overwriting a repository's files, including through symlinks | Refused without `--replace`; replace the directory entry, never follow a link |
| I6 | Keys created or uploaded unnoticed | Keys are touched only with `--with-keys`; publish and upload confirmed, default no; existing safeguards of `keys` |

## 4. Acceptance criteria

1. Fake gitleaks and golang upstreams give descriptors equivalent to the committed ones
   (except upgrade code, description, maintainer, `section`, `rpm` and the test command) and the expected workflow.
2. Unknown maintainer, missing verification, ambiguous executable, missing pin and an
   unreachable upstream give both files with the matching placeholders; such a descriptor
   fails `descriptor validate`. Existing files fail with nothing written.
3. Interactive: guesses are the defaults, scripted answers override them, invalid answers
   are asked again, end of input writes nothing. Without `--with-keys` no key step runs;
   with it the keys are generated, and published and uploaded only after "y", in order.
4. Hostile metadata and names never yield injected keys: the output is valid YAML and
   either passes validation or fails only on placeholders (fuzz).
5. Real run for gitleaks in an empty directory: `release build` and `release test` pass.

## 5. Not included

GitLab, generating README or `.gitignore`, upstream sources other than GitHub, golang
and web (see the backlog), creating the GitHub repository.
