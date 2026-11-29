# autopackager

Repackages upstream releases of open source tools as `deb`, `rpm`, `apk` and MSI packages
and publishes them as GitHub releases. Design: [`.specs/autopackager.md`](.specs/autopackager.md).
The full guide (setup, operation, architecture) is a PDF attached to each release, built
from [`docs/guide`](docs/guide).

**Work in progress.** Not yet there: `key show` and the composite action.

## Install

[Releases](https://github.com/dihedron/autopackager/releases) carry archives for Linux,
macOS and Windows (`amd64`, `arm64`), `deb`, `rpm`, `apk` and MSI packages, SBOMs and
signed checksums (public key: `packaging/signing-key.asc`). The `apk` and MSI packages are
not signed themselves: check them against the checksums.

```bash
$> gpg --import signing-key.asc
$> gpg --verify autopackager_<version>_checksums.txt.asc autopackager_<version>_checksums.txt
$> sha256sum --ignore-missing -c autopackager_<version>_checksums.txt
$> gh attestation verify <file> --repo dihedron/autopackager
```

## Use on your machine

In a repository holding an `autopackage.yaml` (examples in
[`internal/descriptor/testdata`](internal/descriptor/testdata)):

```bash
$> autopackager descriptor validate
$> autopackager release show                        # latest upstream release
$> autopackager release build --arch amd64          # packages in dist/
$> autopackager release build --arch arm64 --version 8.29.0 --omit windows/arm64
$> autopackager release plan                        # what is missing (needs gh)
$> autopackager release test --arch amd64 --version 8.30.1   # needs docker
$> autopackager release publish --version 8.30.1    # needs gh and the signing key
$> autopackager version -v
```

`--version` selects an earlier release; `--omit` leaves out a target it has no file for.

Packages are signed when `NFPM_SIGN_KEY` (GPG private key file) with `NFPM_PASSPHRASE`
(deb, rpm) and `NFPM_APK_SIGN_KEY` (RSA key, apk) are set; MSI packages are never signed.
`publish` signs `SHA256SUMS` and expects `keys/<package>.gpg.pub` and `.rsa.pub`.

The `golang` source needs the `go` command to verify downloads. The `web` source packages
releases listed on any web page, verified by upstream's signature or checksums (see the
guide, *Descriptor reference*).

To add the install folder to the Windows `PATH`:

```yaml
package:
  msi:
    environment:
      - { name: PATH, value: "[INSTALLFOLDER]", mode: append }
```

`release test` installs the packages of `dist/` and checks them against the public keys in
`keys/`: tampered copy refused, signature, installation, `test.command`, clean removal. On
Windows it installs the MSI on the machine itself: use a disposable one.

## Set up a packaging repository

In the clone of a new repository named `autopackager-NAME`:

```bash
$> autopackager repository init --interactive   # asks each value
$> autopackager repository init --with-keys     # the same, then sets up the signing keys
$> autopackager repository init --upstream github:OWNER/NAME   # writes files; fill the <placeholders>
$> autopackager repository init --upstream web:https://downloads.apache.org/zookeeper/
```

Then check the files, which hold guesses, as described below.

It holds `autopackage.yaml`, the public keys, any extra file the packages carry and this
workflow, `.github/workflows/package.yml`:

```yaml
name: package
on:
  schedule: [{ cron: "23 */6 * * *" }]
  workflow_dispatch:
    inputs:
      version:  { type: string }
      revision: { type: string, default: "0" }
      omit:     { type: string, description: "OS/ARCH targets to leave out" }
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

Pin a commit SHA and update it on purpose: that code signs your packages. `secrets:
inherit` is required for the signing secrets of the `release` environment to reach the
workflow, and also hands it every other secret of your repository.

Create the signing keys (one set per repository), in the repository directory:

```bash
$> autopackager key generate --out ~/keys/myproduct   # outside any git work tree
$> autopackager key publish  --from ~/keys/myproduct  # public keys into keys/: commit them
$> autopackager key upload   --from ~/keys/myproduct  # secrets of the "release" environment
```

`upload` shows the target repository, asks for confirmation, creates the `release`
environment restricted to `main` and sets `GPG_PRIVATE_KEY`, `GPG_PASSPHRASE` and
`APK_PRIVATE_KEY`. Then move the key directory to offline storage or delete it; it holds the
revocation certificate too. The GPG key expires after two years. To rotate, generate again
and add `--replace` to `publish` and `upload`.

Run the workflow once with `dry_run` (throwaway keys, nothing published) before relying on
it. From then on every run on `main`, scheduled or manual, publishes what is missing.
GitHub disables schedules after 60 days without repository activity: re-enable them in the
Actions tab.

## Build

nFPM and go-msi are forks pinned by `replace` directives, so build from a clone:
`go install ...@version` does not work.

```bash
$> make          # bin/autopackager
$> make lint test
$> make docs     # the PDF guide, needs docker or podman
$> make snapshot # every release artifact in dist/, publishing nothing (goreleaser, syft)
```

## Release

`make release-patch`, `release-minor` or `release-major` (`RC=1` for a release candidate,
`DRY_RUN=1` to see the version) checks `main`, runs tests and scans, and pushes the tag;
the `release` workflow does the rest
([SPEC-002](.specs/releases.md)). The signing key is created once with
`packaging/create-signing-key.sh`.
