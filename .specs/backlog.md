# Backlog

Work agreed for later. Each item needs its own spec before implementation.

## MSI code signing (from SPEC-001)

MSI packages are published unsigned at first, so Windows reports an unknown publisher.
Their integrity is covered only by the GPG-signed `SHA256SUMS` and the build provenance
attestation, which Windows does not check.

To decide: certificate or signing service and its cost. nFPM 2.49.0 signs only from a PFX
file, while publicly trusted code-signing certificates generally require keys held in
hardware or a cloud service, so a separate signing step is likely needed.
