The jobs of the workflow.

```mermaid
flowchart TD
  P["plan: what is missing? (read only)"] --> B["build, per architecture: download, verify, package, sign (private keys)"]
  B --> T["test, per architecture and system: install, run, remove (no secrets)"]
  T --> R["publish, main only: attest, checksums, draft, release (write token)"]
```
