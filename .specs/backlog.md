# Backlog

Work agreed for later. Each item needs its own spec before implementation.

## MSI code signing (from SPEC-001)

MSI packages are published unsigned at first, so Windows reports an unknown publisher.
Their integrity is covered only by the GPG-signed `SHA256SUMS` and the build provenance
attestation, which Windows does not check.

To decide: certificate or signing service and its cost. nFPM 2.49.0 signs only from a PFX
file, while publicly trusted code-signing certificates generally require keys held in
hardware or a cloud service, so a separate signing step is likely needed.

## GitLab CI component and container image

Let GitLab repositories use autopackager as GitHub ones do: a GitLab CI/CD component
(plan, build and publish jobs) and a container image holding the autopackager binary and
the tools it needs.

To decide: where the image is published and how it is signed and pinned; how releases,
protected variables for the signing keys and build provenance map to GitLab; which parts
that call `gh` need a GitLab equivalent (release listing and publishing, `key upload`).
SPEC-001 lists non-GitHub CI as a non-goal until then.
