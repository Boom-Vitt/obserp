# PR pipeline and merge queue

The [PR CI workflow](../../.github/workflows/pr-ci.yml) handles pull requests
and merge groups. The `plan` job classifies both sides of a rename from the
complete diff, checks documentation links and scans history for secrets.
When checks are selected it verifies the pgTAP inventory before starting the
expensive jobs. A missing file in that list stops the run here.

| Job | What it runs |
| --- | --- |
| `fast` | Go and native store tests, lint, type checks, UI and QA suites, backup interoperability and workflow validation. On the trusted Mac it also cross-builds Windows and Linux binaries. |
| `bundles` | The macOS bundle, database upgrade checks, daemon smoke test, NativeAuth, SBOM and notices. |
| `browser` | The historical job ID for PostgreSQL, daemon smoke and ERP core flows. The path plan separately selects OIDC. |
| `desktop` | The macOS Wails window build. The caller selects this job once. |
| `artwork` | Desktop icon and disk image checks. |

The [path classifier](../../.github/scripts/pr-ci.mjs) selects jobs. For example,
documentation-only changes run planning and the summary. A UI source change
selects `fast`. Jobs selected by the plan can run in parallel.

For same-repository PRs that need a bundle, the Mac builds the embedded SPA
and daemon once in `plan`. Other jobs restore that run's files using the
Git tree and architecture. The Mac bundle job builds from the locked source
on a cache miss or a hosted runner. It passes only the assembled bundle to
`macos-smoke`. Release builds use their own workflow and signing rules.

`PR CI summary` checks that required jobs passed and all other jobs skipped.
It reports failures even when an upstream job prevented another job from
starting. Superseded PR runs cancel automatically.

### Where artifacts live

The Mac runners share a local artifact store through the
`store-artifact` and `fetch-artifact` actions. Hosted runners use GitHub
artifact storage. On the Mac,
`.github/scripts/local-artifacts.mjs` copies the files, keeping file modes and
symlinks, to `~/obserp-ci/artifacts/<run id>/<run attempt>/<artifact name>/`
(directory mode 700). A later attempt of the run reads the artifacts of earlier
attempts. Each stored artifact is named in the job summary and the log
("stored in …"), so traces and coverage reports can be opened on the Mac. A
download that is not in the store falls back to GitHub's storage, because a hosted
job may have produced it. If GitHub's storage does not have it either, the
download fails with an error naming the run, the attempt and the artifact.
`erp-standalone` also gets a best-effort GitHub copy when
the hosted Windows or Linux bundle jobs will run, which is only on a release. On the Mac, the release's
`reuse` job lists and reads earlier runs' Mac installers and proofs from the store
before GitHub, with the same proof and byte checks. Every store step deletes runs
past their retention (the largest `retention-days` stored in the run, 3 days for
pull requests and branches). If the store is still over 15 GB, it deletes the
runs that expire first, never the current one, and prints the store's size.
The manual QA matrix and backup drill, and Pages, still use GitHub's storage.

### macOS-only CI

The [hosted runner policy](../../.github/scripts/hosted-runners.mjs)
selects Linux and Windows installers for releases. Installed-release QA and
backup drills run only on manual dispatch. Scheduled jobs and PR workflows
use separate concurrency groups.

## Owner merge queue setup

If enabling a merge queue, require `PR CI summary` on `main`. Keep the
required reviews and security checks. Only require checks that report for
both merge groups and documentation changes. Start with one group of one
change and verify a documentation PR and a packaging PR before increasing
concurrency. Allow time for cold native builds.

This document does not change repository settings or claim the queue is enabled.
GitHub validates each group against main and earlier queued changes; it can still
rebuild after a failed or removed group. See the official
[merge queue setup](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/configuring-pull-request-merges/managing-a-merge-queue)
and [required-check troubleshooting](https://docs.github.com/en/pull-requests/how-tos/merge-and-close-pull-requests/troubleshooting-required-status-checks).

## Timing measurement

Run the same read-only command for five completed PR heads before and after
rollout, choosing comparable change categories and runner load:

```sh
node .github/scripts/ci-timing.mjs Boom-Vitt/obserp PR1 PR2 PR3 PR4 PR5
```

Use actual numeric PR identifiers. The tool includes queued time and rerun delays
from the first `pull_request` workflow creation to the last executed job's
completion. It counts all attempts' executed jobs, excludes skipped jobs, and
reports final unsuccessful workflow counts and maximum attempt number. It rejects
incomplete or absent CI. Metadata-only `pull_request_target`, main push, nightly
and release runs are excluded. Failed historical attempts can still be present
when the final run succeeds; the attempt count exposes this. This is final-head
CI latency, not PR-open-to-merge time.

The baseline below was read from the GitHub API on 2026-11-13 using the five most
recently listed merged PRs, with each PR's immutable final head SHA. No controlled
speedup is claimed because the changes and queue conditions differ.

| PR | Head | Minutes | Executed jobs | Final unsuccessful workflows | Max attempt |
| --- | --- | ---: | ---: | ---: | ---: |
| 689 | `6ffdc0c7f74454be6b4b63dbeb23fc091e941787` | 143.67 | 24 | 0 | 1 |
| 687 | `ae62f8599c54982909317a9564c178848ce54238` | 58.67 | 23 | 0 | 1 |
| 686 | `a7b5ec1e28d5a280d9dde45f263e343c283b431a` | 32.62 | 14 | 0 | 1 |
| 684 | `ab57bab714149f179b4135b43903831728f1ae04` | 48.92 | 22 | 0 | 1 |
| 682 | `a9353147b316fac871f93fb26bc996809ed2923b` | 47.37 | 15 | 0 | 2 |

Baseline median **48.92 minutes**, range **32.62–143.67 minutes**. After-rollout
five-PR median and the live docs-only under-10-minute check are pending. Record
the five PR links, SHAs, categories, errors, attempts and range with the new median.
Do not substitute the projected job count or a single CI run for that measurement.


## Runners

Every job runs on a GitHub-hosted runner: Ubuntu for most checks, `macos-15` for
the desktop window, the macOS bundle, its smoke test and the DMG, and
`windows-latest` for the Windows installer. No job reads its runner from a
repository variable, and `.github/scripts/runner-routing.test.mjs` fails when a
job names anything else. Keep it that way: this repository is public, so a
self-hosted runner would execute code from strangers' pull requests.

- **ERP stacks.** Each job uses an isolated PostgreSQL cluster on a free
  loopback port. `.github/scripts/pg-stack.sh` sets up roles, the slim auth
  schema and ERP migrations. `pgtap.sh` checks the SQL tests.
- **Windows and Linux.** Pull requests cross-compile both platforms in the fast
  job. Their installers build on a release or a manual run
  (`.github/scripts/hosted-runners.mjs`).
- **Native macOS checks.** The `native-stores` job of `obserp.yml` runs the Go
  store tests on this branch's migrations and the knowledge base evaluation gate.
- **Signing.** Only release and tag builds are Developer ID signed and notarized.
  They read the certificate from the `macos-signing` environment. Pull request
  builds are ad-hoc signed and need no secret.

Some steps and helper scripts still carry a `runner.environment == 'self-hosted'`
condition. They never run here; they remain so that an organisation can run the
same workflows on its own machines in a private copy.

The pinned secret-scanner installer supports Linux x64 and Mac ARM64 archives.
Publishing uses portable SHA-256 tooling; Pages copies files to flatten links
before producing the standard `github-pages` tar artifact with BSD or GNU tar.
CodeQL manual
Go tracing requires the supported macOS/Xcode combination and Rosetta described
in the [official CodeQL requirements](https://codeql.github.com/docs/codeql-overview/system-requirements/).
No release, signing agreement or device validation is implied by these changes.
