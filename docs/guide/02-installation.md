# Installation

You need autopackager on your machine to write descriptors, try builds and set up signing
keys. The workflow of a packaging repository builds its own copy from source.

## Install a release

Each release carries archives for Linux, macOS and Windows on `amd64` and `arm64`; `deb`,
`rpm` and `apk` packages; MSI installers; a CycloneDX SBOM per package; this guide; and
`autopackager_<version>_checksums.txt` with its signature.

```bash
$> sudo dpkg -i autopackager_<version>_linux_amd64.deb
$> sudo rpm -i autopackager_<version>_linux_amd64.rpm
$> sudo apk add --allow-untrusted autopackager_<version>_linux_amd64.apk
```

The `apk` package is not signed: check it against the signed checksums first. On Windows
the MSI installs for all users and appends its folder to the machine `PATH`. It is not
signed either, so Windows reports an unknown publisher.

## Verify a release

`packaging/signing-key.asc` in the source repository is the public release key.

```bash
$> gpg --import signing-key.asc
$> gpg --verify autopackager_<version>_checksums.txt.asc autopackager_<version>_checksums.txt
$> sha256sum --ignore-missing -c autopackager_<version>_checksums.txt
$> gh attestation verify <file> --repo dihedron/autopackager
```

## Build from source

autopackager uses forks of two libraries through `replace` directives, so build from a
clone; `go install ...@version` does not work.

```bash
$> git clone https://github.com/dihedron/autopackager
$> cd autopackager && make          # bin/autopackager
$> autopackager version             # one line
$> autopackager version --verbose   # license, author, commit, date, Go, platform
```

## Tools used at run time

| Tool | Needed by |
| :--- | :--- |
| `gh`, logged in or with `GH_TOKEN` | the `github` source, `release plan`, `release publish`, `key upload` |
| `go` (1.21 or later) | verification of the `golang` source |
| `docker` | `release test` on Linux |
