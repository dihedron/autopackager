# Setting up a packaging repository

1. Create the repository and write `autopackage.yaml` (see *Descriptor reference*).
2. Check it and try a build:

    ```bash
    $> autopackager descriptor validate
    $> autopackager release show
    $> autopackager release build --arch amd64 --version <version>
    ```

3. Add the workflow below.
4. Push, and run the workflow once as a dry run.
5. Create and upload the signing keys (see *Signing keys*).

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
