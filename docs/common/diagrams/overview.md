Where the pieces are.

```mermaid
flowchart TD
  UP["Upstream releases (GitHub, go.dev)"] -->|"download, verify"| WF
  subgraph consumer["Packaging repository"]
    D["autopackage.yaml, extra files, public keys"]
    WF["package workflow"]
    SEC[("release environment: private keys")]
    REL["GitHub releases: packages, checksums, signature"]
  end
  AP["autopackager (reusable workflow, pinned commit)"] --> WF
  D --> WF
  SEC --> WF
  WF --> REL
```
