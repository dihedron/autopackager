# Architecture and design

## Components

| Package | Responsibility |
| :--- | :--- |
| `cmd/autopackager` | Command line |
| `internal/descriptor` | Loads and validates `autopackage.yaml` |
| `internal/version` | Parses and compares versions |
| `internal/source` | Finds releases, downloads and verifies files |
| `internal/archive` | Safe extraction of `tar.gz`, `tar.xz` (dictionary up to 128 MiB) and `zip` |
| `internal/packaging` | Builds one package with nFPM |
| `internal/build` | Fetches, extracts and packages one architecture |
| `internal/release` | Plans and publishes GitHub releases |
| `internal/scaffold` | Writes the files of a new packaging repository |
| `internal/keys` | Creates and installs signing keys |
| `internal/installtest` | Installs packages and checks them |
| `tools/msi` | MSI installers of autopackager itself |

The reusable workflow `.github/workflows/package.yml` runs these commands in four jobs.

## Decisions

- **No code in packaging repositories.** A fix or a feature reaches every product at once,
  and only one code base handles untrusted input.
- **A reusable workflow, not an action**, because jobs need separate permissions.
- **Consumers pin a commit** and the workflow builds that commit from source.
- **nFPM as a library**, pinned by `go.sum`. nFPM and go-msi are forks until upstream
  releases support for the Windows Installer `Environment` table.
- **Tests on separate runners.** Installing a package runs upstream's binaries, so that
  job receives no secret.
- **GitHub through `gh`**: releases are read and published with the GitHub CLI, so
  autopackager has no API client and handles no token itself.
- **Web pages are read with regular expressions**, not scripts or an HTML parser: one
  mechanism covers HTML, XML, JSON and text, and packaging repositories hold no code.
  Only dotted numbers are taken from a page.
- **Upstream is never trusted**: versions follow a strict grammar, file names are built
  from the descriptor, archives are extracted by autopackager with limits on size
  (8 GiB) and entries (200000), downloads are HTTPS only and always verified.
