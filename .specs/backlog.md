# Backlog

Work agreed for later. Each item needs its own spec before implementation.

## MSI code signing (from SPEC-001)

MSI packages are published unsigned at first, so Windows reports an unknown publisher.
Their integrity is covered only by the GPG-signed `SHA256SUMS` and the build provenance
attestation, which Windows does not check.

To decide: certificate or signing service and its cost. nFPM 2.49.0 signs only from a PFX
file, while publicly trusted code-signing certificates generally require keys held in
hardware or a cloud service, so a separate signing step is likely needed.

## More upstream sources

`repository init --upstream TYPE[:SPEC]` and the descriptor accept `github`, `golang` and
`web` (SPEC-004).

- Bare binaries as downloads (e.g. `kubectl`), which today must be archives.
- minisign signatures (e.g. Zig).
- Nexus OSS repositories (possible): which repository formats, and how versions are listed
  and verified.
- `gitlab:OWNER/NAME` (possible, no priority): releases are listed at a different address.
  Public files can already be reached through the `web` source.

## Templates for repository files (from SPEC-001)

Files that a packaging repository adds to the downloaded ones stay in that repository.
Let them be templates filled with values of the release being built, e.g. `{{ .Version }}`
becoming `1.27.4`.

To decide: how a content entry is marked as a template (unmarked files stay byte for byte,
since many legitimately contain `{{`); which values are exposed; how to keep the result
free of anything from upstream beyond the validated version (SPEC-001 T3, T5).
