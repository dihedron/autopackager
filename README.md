# autopackager

Repackages upstream releases of open source tools as `deb`, `rpm`, `apk` and MSI packages
and publishes them as GitHub releases. Design: [`.specs/autopackager.md`](.specs/autopackager.md).

**Work in progress.** Not yet there: the reusable workflow and action, installation tests,
the key management commands, installation of MSI packages tested on Windows, and the PDF
guide.

## Use

In a repository holding an `autopackage.yaml` (examples in
[`internal/descriptor/testdata`](internal/descriptor/testdata)):

```bash
$> autopackager descriptor validate
$> autopackager release show                        # latest upstream release
$> autopackager release build --arch amd64          # packages in dist/
$> autopackager release build --arch arm64 --version 8.29.0 --omit windows/arm64
$> autopackager release plan                        # what is missing (needs gh)
$> autopackager release publish --version 8.30.1    # needs gh and the signing key
$> autopackager version -v
```

`--version` selects an earlier release; `--omit` leaves out a target it has no file for.

Packages are signed when `NFPM_SIGN_KEY` (GPG private key file) with `NFPM_PASSPHRASE`
(deb, rpm) and `NFPM_APK_SIGN_KEY` (RSA key, apk) are set; MSI packages are never signed.
`publish` signs `SHA256SUMS` and expects `keys/<package>.gpg.pub` and `.rsa.pub`.

The `golang` source needs the `go` command to verify downloads.

To add the install folder to the Windows `PATH`:

```yaml
package:
  msi:
    environment:
      - { name: PATH, value: "[INSTALLFOLDER]", mode: append }
```

## Build

nFPM and go-msi are forks pinned by `replace` directives, so build from a clone:
`go install ...@version` does not work.


```bash
$> make          # bin/autopackager
$> make lint test
```
