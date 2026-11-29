# Introduction

autopackager turns the releases of a software project into `deb`, `rpm`, `apk` and MSI
packages and publishes them as releases of a **packaging repository**. It never builds the
software: it downloads what upstream published, verifies it, packages it, signs it, tests
the installation and publishes.

One tool serves many products. A packaging repository holds no code, only:

| File | Content |
| :--- | :--- |
| `autopackage.yaml` | The descriptor: where releases come from and what to build |
| `.github/workflows/package.yml` | A schedule and a call to autopackager's workflow |
| `keys/<package>.gpg.pub`, `.rsa.pub` | The public signing keys |
| any other file | Whatever the packages add to the upstream files |

When a product needs something autopackager cannot do, the feature is added to
autopackager, never to the packaging repository.

![autopackager and a packaging repository](overview.pdf){width=100%}

The command line follows `autopackager <object> <verb>`. The objects are `descriptor`,
`release` and `key`; `version` stands alone.

## Limits

- Upstream sources: GitHub releases, the Go downloads feed and web pages.
- Versions are one to four numbers separated by dots.
- Package architectures: `amd64` and `arm64`.
- MSI packages are not signed.
- Packaging repositories on GitHub only.
