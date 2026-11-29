# Operation

![Jobs of the package workflow](jobs.pdf){width=65%}

The workflow runs on its schedule. A version is done when a published release carries its
tag; otherwise it is built, tested and published. Only runs on `main`, scheduled or
manual, publish.

## Manual runs

In `Actions`, `package`, `Run workflow`:

| Input | Effect |
| :--- | :--- |
| `dry_run` | Throwaway keys, nothing published. Use it after every change |
| `version` | Package that stable version, however old |
| `revision` | 2 or more: release the version again, for a packaging fix |
| `omit` | Space separated targets upstream has no file for, e.g. `windows/arm64` |

Only the highest version is marked *latest* on GitHub, and a release notes what it omits.

\needspace{12\baselineskip}

## Failures

| Symptom | Cause and remedy |
| :--- | :--- |
| `signing secrets missing` | The keys are not uploaded to `release`, or the caller lacks `secrets: inherit` |
| the build is refused by the environment | The run is not on `main` |
| `version skipped` | `web` source: a file of that version is missing (HTTP 403, 404 or 410) or younger than `minAge`; the previous version is tried |
| `no release ready to be packaged` | `web` source: check the patterns and addresses against the page |
| `signature ...` | The signature does not match the key file. Check whether upstream changed or renewed its key, through another channel, before updating the file |
| `release ... has no asset` | Upstream has not uploaded every file yet; the next run retries. If it never will, use `version` and `omit` |
| `no data for 2m0s` | The upstream server stopped sending; the next run retries |
| `checksum mismatch` | The download differs from what upstream declared. Do not bypass it: investigate upstream |
| `sha256sum` fails, or `files the build did not report` | The stored packages are not the ones the build made. Do not bypass it: treat the run as compromised and investigate the upstream software the tests ran |
| `the build reported no checksums` | The build job outputs are empty: report it as a defect |
| a draft release is left behind | A run failed while publishing; the next one replaces it |
| the test job fails | The package does not install, run or remove cleanly; fix the descriptor, or autopackager |

GitHub disables schedules after 60 days without repository activity: re-enable the
workflow in the `Actions` tab.

## Upgrading autopackager

Change the pinned commit SHA in the workflow, run a dry run, then merge.

## Releasing autopackager itself

`make release-patch`, `release-minor` or `release-major` (with `RC=1` for a release
candidate, `DRY_RUN=1` to see the version) checks `main`, runs tests and scans, and pushes
the tag; the release workflow does the rest. The release key is created once with
`packaging/create-signing-key.sh`. `make snapshot` builds every artifact locally and
publishes nothing.
