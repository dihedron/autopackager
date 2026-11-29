# Command reference

Commands that read the descriptor take `--file` (`-f`), default `autopackage.yaml`. Run
them in the packaging repository. `--help` works everywhere.

## Descriptor

`autopackager descriptor validate`
: Checks the descriptor.

## Release

`autopackager release show`
: Shows an upstream release and the file of every target. `--version` selects an earlier
  release; `--omit OS/ARCH` (repeatable, only with `--version`) leaves a target out.

`autopackager release plan`
: Prints, as JSON, what is not yet released here. Takes `--version`, `--omit`,
  `--revision` (2 or more: a packaging re-release, with `--version`) and
  `--ignore-published`, which plans even what is released, for dry runs.

`autopackager release build`
: Downloads, verifies and packages one architecture: `--arch` (required), `--version`,
  `--omit`, `--revision` (default 1) and `--output` (`-o`, default `dist`). Packages are
  signed when these variables are set; MSI packages never are.

    | Variable | Content |
    | :--- | :--- |
    | `NFPM_SIGN_KEY` | GPG private key file (`deb`, `rpm`) |
    | `NFPM_PASSPHRASE` | its passphrase |
    | `NFPM_APK_SIGN_KEY` | RSA private key file (`apk`) |

`autopackager release test`
: Installs the built packages and checks them: `--arch` and `--version` (required),
  `--revision`, `--dir` (default `dist`), `--keys` (public keys, default `keys`) and
  `--previous FILE` to test an upgrade. On Linux each format runs in a container without
  network: a tampered copy is refused, the signature verifies, the package installs, the
  command prints what is expected, and removal leaves no packaged file. On Windows the MSI
  is installed **on the machine itself**: use a disposable one.

`autopackager release publish`
: Creates `SHA256SUMS`, signs it with `NFPM_SIGN_KEY`, uploads a draft with every planned
  package and publishes it only when all arrived. Takes `--version` (required), `--omit`,
  `--revision` and `--dir`. A published release is never changed.

## Repository

`autopackager repository init`

:   Writes `autopackage.yaml` (`--file`) and `.github/workflows/package.yml` in the current
    directory, plus `etc/google-golang.sh` for `golang`. Takes `--upstream TYPE[:SPEC]`
    (`github:OWNER/NAME`, `golang` or `web:https://...`; default: guessed from a directory named
    `autopackager-NAME`), `--pin SHA` (the commit of autopackager the workflow calls;
    default: the one the binary was built from), `--replace` to overwrite existing files,
    `--interactive` to be asked each value and `--with-keys`, which implies `--interactive`
    and also sets up the signing keys. See *Setting up a packaging repository*.

## Key

`autopackager key generate`
: `--out DIR` (required): a new or empty directory outside any git work tree.

`autopackager key publish`
: `--from DIR` (required) copies the public keys to `keys/`; `--replace` overwrites.

`autopackager key upload`
: `--from DIR` (required) stores the private keys in the `release` environment of the
  GitHub repository. Asks for confirmation unless `--yes`; `--replace` overwrites secrets.

## Version

`autopackager version`
: One line; `--verbose` (`-v`) adds license, author, build and platform.
