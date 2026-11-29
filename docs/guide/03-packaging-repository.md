# Setting up a packaging repository

1. Create the repository, name it `autopackager-NAME`, and in its clone run:

    ```bash
    $> autopackager repository init --interactive   # or --upstream github:OWNER/NAME
    ```

2. Check the files and try a build:

    ```bash
    $> autopackager descriptor validate
    $> autopackager release show
    $> autopackager release build --arch amd64 --version <version>
    ```

3. Commit, push, and run the workflow once as a dry run.
4. Create and upload the signing keys (see *Signing keys*), unless done in step 1
   with `--with-keys`.

## What `repository init` writes

It reads what it can from the directory name, `git config`, the GitHub CLI (description,
license, latest release and its assets) and the verified upstream archives, of which it
only looks at the file names and first bytes. Review the result: a guess can be wrong,
including the upstream repository itself.

Without `--interactive` every value it cannot find is written as a placeholder, such as
`<maintainer email>` or `<executable path>`, and listed. `descriptor validate` and builds
fail until all are filled in.

With `--interactive` it asks for each value, proposing the guess as the default, shows the
files and asks before writing them. Existing files are overwritten only with `--replace`,
which keeps the `upgrade_code` of the old descriptor.

`--with-keys` implies `--interactive`. After writing the files it asks for a new key
directory and generates the signing keys there, then asks to publish the public ones and to
upload the private ones, default no. Existing keys are never replaced. Without this option
the command does not touch keys.

`--upstream` says where the releases come from: `github:OWNER/NAME`, `golang` or
`web:https://...`, the page listing the releases. Without it the command guesses from the
directory name.

For a web page it reads the links to find the version pattern, one folder level below if
needed, then the download, checksum and signature addresses. It never downloads a key:
save upstream's public key under the file name it asks for, check the fingerprint and
commit it. Until then, signed downloads are not inspected.

## The workflow

`.github/workflows/package.yml`:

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

Pin a commit SHA, and move it on purpose: that code signs your packages. `secrets: inherit`
is required for the secrets of the `release` environment to reach the called workflow; it
also hands the workflow every other secret of the repository.

## Recommended settings

- Protect `main` against force pushes and deletion.
- Require actions to be pinned by SHA.
- Leave the `release` environment restricted to `main`, and the `dry-run` environment
  without secrets.
