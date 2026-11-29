# Threat model

Assets: the integrity of packages that users install as root; the signing keys; the write
token of each packaging repository; autopackager itself, which every consumer runs.

| Threat | Mitigation |
| :--- | :--- |
| Download corrupted or replaced | HTTPS only; mandatory verification; hard failure |
| Upstream account compromised | Second source where one exists (Go module); minimum age; **residual risk accepted** |
| Hostile version or file name | Strict grammar; names built from the descriptor; values reach scripts through variables |
| Compromised web server | Signature with a key kept in the packaging repository; unsigned checksums detect corruption only |
| A server stalls the run | Requests without data for 2 minutes are cancelled; job time limits |
| Request forgery through descriptor addresses | HTTPS only; the host never comes from upstream data |
| Malicious archive | Own extraction into an empty directory; unsafe entries refused; size limits |
| Descriptor reads foreign files | `src` stays inside the repository or the download; no environment expansion |
| Upstream binary steals keys | Tests run without secrets, in containers without network |
| Upstream binary replaces stored packages | Checked against checksums in the build job outputs before testing and signing |
| Signing keys leaked | Protected environment; private temporary files; never logged |
| autopackager or an action compromised | Pinned SHAs; secret and vulnerability scans |
| Over-privileged token | No permissions by default; write access only to publish |
| Partial or overwritten release | Draft first; every asset checked; published releases untouched |
| Hostile or wrong upstream in `repository init` | Values encoded and validated; verified downloads, nothing executed; the user reviews the files |
| Maintainer scripts run as root | Only from the packaging repository, reviewed like code |
| Pull request publishes something | Publishing only from `main`, on schedule or by hand |
| Unsigned MSI replaced | Signed checksums and attestation; **Windows verifies nothing** |
| Installer damages `PATH` | Only appending the product's folder; tested on Windows |
| Forked dependencies | Minimal patches, pinned commits, vulnerability scan |
| Keys leaked during setup | Directory outside git, restrictive modes, secrets on standard input |
| Keys uploaded to the wrong place | Repository shown and confirmed; replacement only on request |
| Release of autopackager from the wrong commit or key | Tag must be on `main`; key compared with the published one |
