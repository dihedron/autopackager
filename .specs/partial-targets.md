# SPEC-006: architectures without a build for every system

Status: APPROVED (2026-11-29).

## 1. Goal

Upstream pdfcpu ships Linux amd64 and arm64 and Windows amd64, but no Windows arm64
archive. The descriptor requires an upstream name for every architecture and every system
the formats need, and scheduled runs cannot omit a target, so pdfcpu cannot be packaged
without dropping targets. `repository init` writes `<upstream architecture>` for the
missing one. The user chose to extend autopackager.

## 2. Behaviour

For `github` and `web` upstreams, `architectures.<arch>.upstream` lists the systems
upstream builds for that architecture. A system whose key is absent builds no package for
that architecture:

```yaml
architectures:
  amd64: { upstream: { linux: x86_64, windows: x86_64 }, name: x86-64 }
  arm64: { upstream: { linux: arm64 }, name: arm64 }   # no MSI
```

- Validation: keys are only `linux` or `windows`; a present value must be a valid name
  (empty is refused); every system the formats need has at least one architecture; every
  architecture has at least one of those systems.
- Every release still lists the gap ("Not included: windows/arm64"), no test job runs for
  it, and `--omit` of it is refused as not built.
- A file missing upstream for a declared target still fails the release.
- `golang` is unchanged.

## 3. Threat model

| # | Threat | Mitigation |
|---|---|---|
| P1 | A typo or a deleted key silently drops a package | Unknown keys and empty values refused; per system and per architecture minimum; every release notes and plan list the gap |
| P2 | Upstream stops shipping a target and the release goes out without it | Unchanged: only the descriptor removes targets, a missing declared file fails |

Residual: if upstream starts shipping the target, it is picked up only when the
descriptor is edited.

## 4. Design

- `internal/descriptor`: new method `Builds(system, arch string) bool` (always true for
  `golang`); one shared check replacing the two loops in `checkUpstream`
  (`descriptor.go`) and `checkWeb` (`web.go`).
- `internal/source/source.go` `targets`: skip targets not built. `release.NewPlan`
  already turns them into `Omitted`, and `build.Run` already skips them.
- `internal/installtest/installtest.go` `Run`: test only formats the architecture builds,
  so `release test` on a gap says "builds nothing to test".
- `internal/scaffold`: when upstream has builds of a system for one architecture but not
  another, write no key (template) and, interactive, propose `none`. `download` builds
  its inspection descriptor without empty keys. Nothing detected at all still gives the
  placeholder. Linux-less architectures are still skipped, as today.

## 5. Acceptance criteria (tests written first)

1. Validation: a gap is accepted for `github` and `web`; a misspelled key, an empty
   value, a system without an architecture and an architecture without a system are
   refused.
2. Resolving and planning a release with a gap gives no file for it, lists it as omitted
   and plans no package; omitting it is refused.
3. The install test of an architecture with a gap on this system says there is nothing
   to test.
4. `init` against an upstream like pdfcpu writes no key for the gap and gives a
   descriptor that passes validation; interactive, the default is `none`.

## 6. Documentation

`autopackager.md` §3 and §5, `web-source.md`, `repository-init.md`, guide chapter
04, README.
