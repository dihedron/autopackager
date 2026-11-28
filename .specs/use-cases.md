# Use cases from the existing packaging repositories

Studied on 2026-11-28. Input for later specs: nothing here is approved for implementation.
"v1" means SPEC-001 as it stands.

## Per product

| Repository (`autopackager-`) | Upstream | Needs beyond v1 |
|---|---|---|
| `gitleaks` | GitHub, tar.gz and zip, checksums file | none (first consumer) |
| `golang` | go.dev feed | none |
| `pdfcpu` | GitHub, tar.xz and zip, `checksums.txt` | N1, N2 |
| `minisign` | GitHub, one Linux archive with per-architecture folders (inferred from the old recipe), two-part version | N2 (`{arch}` in `src`), N5 |
| `keycloak` | GitHub, `.asc` and `.sha1` files, architecture independent | N2, N4, N6, N7 |
| `apache-zookeeper` | Apache download directory, lines 3.8, 3.9 and 3.10 side by side | N2, N5, N6, N8, N9 |
| `zig` | JSON index keyed by version with SHA-256; also builds ZLS | N1, N2, N8, N10, N11 |
| `garage` | single binary at a fixed URL, version set by hand | N3, N8; the upstream feed still has to be identified |
| `adoptium` (GitHub only) | tags such as `jdk-21.0.13.1+2`, `.sha256.txt` and `.sig` files, line pinned to 21 | N5, N8 (version mapping), N9 |
| `graalvm` (local only) | tag `graal-25.6.5.1`, asset names carry a different version string | N2, N5, N8 (version mapping) |
| `steampipe` (GitHub only) | GitHub; upstream already ships deb and rpm | only apk is missing upstream: decide whether to keep it |
| `ghostty` | tags only (no GitHub release), built from source | N11 |
| `jdk21` (local only) | stale clone of the old golang Makefile | none: delete or redefine |
| `telegram` (local only) | empty directory | none |
| `neovim` (not renamed) | GitHub, upstream ships its own MSI | N2 |

## Needs

- **N1** `tar.xz` extraction (also check which other compressions upstreams use).
- **N2** Placeholders in `contents.src`, or stripping the top folder: most archives hold a
  versioned directory.
- **N3** Download that is a bare executable, not an archive.
- **N4** Architecture independent packages (`all` / `noarch`).
- **N5** Verification by sidecar digest file (`.sha256`, `.sha512`) and by signature with a
  pinned key (minisign, GPG).
- **N6** Dependencies per format (Java package names differ). nFPM `overrides` already
  allows this; needs a test.
- **N7** Service unit, user and group creation (`contents` and per-format scripts; MSI has
  no scripts).
- **N8** More sources: JSON index, directory listing, fixed URL with version discovery,
  tags with a mapping from tag to version.
- **N9** Pinning a release line (for example 21 or 3.9).
- **N10** More than one product per repository (SPEC-001 non-goal).
- **N11** Building from source (SPEC-001 non-goal).

## Licensing

autopackager is for software whose licence allows redistribution; check it before adding a
product. Google Antigravity was dropped for this reason.
