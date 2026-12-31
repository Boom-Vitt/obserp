# การตรวจ QA บนแอปที่ติดตั้ง / Installed release QA

Run [Cross-OS installed release QA](../../.github/workflows/qa-matrix.yml)
manually on GitHub-hosted Windows, macOS and Linux runners. Select a published
desktop tag or leave `tag` empty for the latest published release.
The six-hour schedule was retired in #762.

The job downloads its OS asset and `SHA256SUMS` with `gh release download`, verifies the exact asset hash, and installs into runner temporary storage. Windows uses NSIS `/S` with `/D=` last. macOS mounts the DMG read-only and copies the complete app with `ditto`. Linux extracts the tarball, or extracts the AppImage if no tarball exists. Before the rename, Linux packages ship the headless CLI as `obserp`; the harness uses that exact historical name.

QA starts the shipped CLI with `serve`. It never builds a substitute CLI from source. A release without the headless CLI fails the install check. The source packaging defines `obserp-cli.exe` on Windows, `Contents/MacOS/obserp-cli` on macOS, and `obserp-cli` on Linux (the `obserp` names are deprecated aliases for one release).

Each job creates a new private `obserp-qa-*` directory under canonical runner temporary storage. The ownership marker binds it to the workflow run, attempt, and OS. A reused profile, symlinked root, redirected data directory, or runtime path outside that directory fails before launch. The shipped app creates the data directory itself so it can apply its private Windows ACL.

The harness allocates six distinct loopback ports with the OS and exports the ERP origin as `QA_BASE_URL`. It excludes the application defaults and workstation service ports, then reserves all six again immediately before launch. An occupied port fails without stopping its listener. There is a brief handoff between releasing those reservations and the shipped CLI binding its sockets. Native service preflight rejects collisions; the model daemon has no inherited-socket protocol, so this is not an atomic reservation guarantee. Installed-app execution is restricted to disposable GitHub-hosted runners, never owner workstations or self-hosted runners.

Runtime environment variables are rebuilt from the owned root and ports. Home, temporary storage, configuration, caches, and model storage stay in that profile; inherited application settings and credentials are excluded. The harness enables signup only for this disposable profile. Health must return `{ "ok": true, "app": "boombignose-erp" }` within ten minutes while the recorded launcher identity is still alive. Signup and workspace creation also exercise database access.

On macOS, the harness assesses only the copied app with `codesign --verify --deep --strict` and `spctl --assess --type execute`. A rejected signature or Gatekeeper assessment fails installation. It never signs the app, removes quarantine, changes system policy, or accepts an agreement. Public logs contain only fixed assessment summaries. Teardown attempts to detach the owned DMG mount after copy or assessment failure; a busy mount prevents profile removal.

The bundled launcher can start its empty model daemon on the hosted runner. QA never downloads weights or runs inference. The local validation commands below use fake filesystem fixtures, loopback sockets, and recording command stubs. They do not launch the app or a model.

After exporting sanitized logs and reports, teardown uses the shipped profile-specific stop command, verifies the launcher's executable and creation identity before signaling it, and waits for its ports to close. It removes the exact owned temporary root and only the dependency link that points into that root. Cleanup is safe to repeat and handles partial installation failures. If process ownership or shutdown cannot be established, it fails and preserves the profile rather than deleting files underneath a possibly running process. The hosted runner's normal disposal is the final boundary for interrupted jobs.

## ขอบเขตการตรวจ / Coverage

The workflow waits up to ten minutes for the installed ERP health check. Each
OS job stops the private profile and cleans up its temporary data. Health,
stop and cleanup must all succeed to report lifecycle recovery. Browser
journeys and feature-level acceptance still need separate evidence.

The sanitized server log is kept in `qa-<os>-<run_id>` for three days.
On manual runs from `main`, a separate job combines the sanitized candidate
and recovery files from all three runners before reporting issues.

## ตรวจโค้ดและทดลองแจ้ง issue / Validate and dry-run

Run these commands from the repository root:

```sh
pnpm install --frozen-lockfile --ignore-scripts
pnpm test:qa
actionlint .github/workflows/qa-matrix.yml .github/workflows/obserp.yml
```

PR CI runs `pnpm test:qa` in the selected `fast` job.

To print a launch-failure issue without creating or commenting on GitHub:

```sh
QA_DRY_RUN=1 QA_FAILURE=1 QA_OS=linux QA_TAG=boombignose-v1.5.2 \
  QA_STAGE=health node scripts/qa/report-issues.mjs
```

The dry run needs no token and makes no API calls. A separate test run can
supply a JSON report using `QA_STAGE=tests` and `QA_REPORT_PATH`. The installed
app workflow checks lifecycle outcomes only. Missing test evidence leaves
feature issues pending for manual reproduction.

## ป้ายกำกับและการแก้ไข / Labels and fixing flow

| Label | Meaning |
| --- | --- |
| `bug` | Reproducible defect. |
| `feature` | Requested behaviour or improvement. |
| `status:triage` | New manual bug or feature report awaiting triage. |
| `qa-auto` | Created by the installed-release matrix. |
| `os:windows`, `os:macos`, `os:linux` | Runner platform that observed the failure. |
| `area:frontend`, `area:backend`, `area:database`, `area:desktop`, `area:mobile` | Affected subsystem. The reporter infers it from the spec path and defaults to frontend. |
| `needs-repro` | Needs a confirmed reproduction or more evidence. |
| `priority:p2` | Default automated test-failure priority. |
| `priority:p1` | Install, launch, or health failure. These also get `area:desktop`. |
| `status:ready-to-fix` | Triage has confirmed the issue is actionable. |
| `status:in-progress` | A fixer owns the current work. |

The manual forms offer Windows, macOS, Linux, and iOS, plus frontend, backend, database, desktop, mobile, accounting, crm, ai-ocr, and i18n-thai areas. Label definitions are maintained separately; this PR does not create labels.

An automated issue starts with `bug`, `qa-auto`, `status:triage`, `os:<os>`, `needs-repro`, an `area:*` label, and its priority. Triage confirms the fake-data reproduction and sets `status:ready-to-fix`. The operations workflow reserves `status:in-progress` before a cooperating dispatcher launches a fixer. The fixer adds a regression check, and opens a PR containing `Fixes #N`. Merging that PR into the default branch closes the issue.

Install, launch, and health failures share `[BUG] <os>: install/launch of <tag> failed`. Browser failures use `[BUG] QA: <test title without viewport or mode> (<diagnostic>)`, or the shared main-landmark diagnostic. A green source CI run validates this infrastructure but does not establish that all published installers pass. Inspect the scheduled or manually dispatched matrix results on main for that evidence.

The [operations runbook](./OPERATIONS.md) records the original dispatcher
and the current limits. Closed automated issues are checked before failure
reporting so a reproduced regression can reopen the original issue.
