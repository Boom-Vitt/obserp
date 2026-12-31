# ISO/IEC 29110 Basic Profile: Activity to Evidence Mapping

> **Status: PLANNED / IN PROGRESS.** ISO/IEC 29110 Basic profile readiness only. obserp has **not** been assessed or certified against ISO/IEC 29110 or any other standard. Fake data only.

Status key: **Present** = evidence exists in the repository or its GitHub records; **Partial** = evidence exists but a record or step is missing; **Missing** = template provided, not yet used.
Activity names are short paraphrases, not standard text.

## Project Management (PM)

| Activity | What it needs | Evidence in this repository | Status | Gap / template |
| --- | --- | --- | --- | --- |
| PM.1 Project planning | Statement of work, tasks, schedule, resources, risks, version control strategy, approved project plan | Milestones (v1.5.4 release, QA 24/7, Product backlog, Compliance 30d / 90d / later) with due dates; master tracker #210; ROADMAP.md; IMPLEMENTATION_PLAN.md; GOALS.md | Partial | No single approved project plan with roles, risks and delivery instructions: [PROJECT-PLAN.md](./templates/PROJECT-PLAN.md) |
| PM.2 Project plan execution | Progress tracked, change requests analysed, meetings recorded, backup of the project repository | Issue and PR history; labels and triage rules in [LABELS.md](../../qa/LABELS.md); tracker #210 updated by the monitor | Partial | Progress status and meeting records not written: [PROGRESS-STATUS-RECORD.md](./templates/PROGRESS-STATUS-RECORD.md), [MEETING-RECORD.md](./templates/MEETING-RECORD.md), [CHANGE-REQUEST.md](./templates/CHANGE-REQUEST.md); repository backup not evidenced |
| PM.3 Project assessment and control | Actual vs planned progress, corrective actions | Milestone completion percentages; open/closed issue counts; checkpoint-history.md | Partial | Periodic assessment record and correction register: [PROGRESS-STATUS-RECORD.md](./templates/PROGRESS-STATUS-RECORD.md) |
| PM.4 Project closure | Acceptance by the customer, delivered product, closure record | GitHub Releases with installers and `SHA256SUMS` from [obserp-release.yml](../../../.github/workflows/obserp-release.yml); [RELEASE.md](../../obserp/RELEASE.md) | Partial | Formal acceptance record per release: [ACCEPTANCE-RECORD.md](./templates/ACCEPTANCE-RECORD.md) |

## Software Implementation (SI)

| Activity | What it needs | Evidence in this repository | Status | Gap / template |
| --- | --- | --- | --- | --- |
| SI.1 Initiation | Review the project plan with the team | Tracker #210; [CONTRIBUTING.md](../../../CONTRIBUTING.md) | Partial | Plan review recorded in a meeting record |
| SI.2 Requirements analysis | Requirements specification, verified and validated | Issue templates [feature_request.yml](../../../.github/ISSUE_TEMPLATE/feature_request.yml) and [bug_report.yml](../../../.github/ISSUE_TEMPLATE/bug_report.yml); acceptance criteria in issues; MVP_SPEC.md; [MODULE_CONTRACT.md](../../MODULE_CONTRACT.md); [erp-workflows.md](../../contracts/erp-workflows.md) | Partial | Consolidated, versioned requirements per release: [REQUIREMENTS-SPECIFICATION.md](./templates/REQUIREMENTS-SPECIFICATION.md) |
| SI.3 Architectural and detailed design | Software design, traceability record | [NEXTJS-RETIREMENT-GATE.md](../../architecture/NEXTJS-RETIREMENT-GATE.md) (the Go kernel cutover record); [ARCHITECTURE_LOCAL.md](../../obserp/ARCHITECTURE_LOCAL.md), architecture.md and database.md, which describe the stack before that cutover and do not mention the `obserpd` kernel; RFC issue #213 | Partial | The cutover record is not a detailed design of the kernel. Traceability requirement to design: [TRACEABILITY-RECORD.md](./templates/TRACEABILITY-RECORD.md) |
| SI.4 Construction | Software components built to the design, unit tests | Source in `obserp/` (Go kernel, desktop window, CLI), `ui/` (embedded React SPA), `db/` (schema and policies) and `mobile/` (native iOS and Android shells); unit tests run in the `fast` job of [pr-ci.yml](../../../.github/workflows/pr-ci.yml), for pull requests that change code or pipeline paths, and in [obserp.yml](../../../.github/workflows/obserp.yml): `go test ./...` in `obserp/`, plus `pnpm --dir ui test` and `node --test db/audit/static-security.test.mjs` through the root `test` script; `pr-ci.yml` also runs `pnpm --dir ui build`; review through [CODEOWNERS](../../../.github/CODEOWNERS) and the [PR template](../../../.github/pull_request_template.md) | Present | None |
| SI.5 Integration and tests | Test cases and procedures, test report, corrections | Database tests and a built-server smoke on a local stack in [erp-e2e.yml](../../../.github/workflows/erp-e2e.yml); pgTAP tests in `db/tests/`; installed-release QA health and lifecycle checks in [qa-matrix.yml](../../../.github/workflows/qa-matrix.yml) on manual dispatch only; gates in [erp-gates.md](../../testing/erp-gates.md), which predates the cutover; PR template "Test evidence" section | Partial | Release-level test report that links CI runs and manual QA: [TEST-RECORD.md](./templates/TEST-RECORD.md) |
| SI.6 Product delivery | Product operation guide, user documentation, maintenance documentation, delivered configuration | [README.md](../../../README.md); [BUNDLE.md](../../obserp/BUNDLE.md) (install, backup, recovery); [UPDATE.md](../../obserp/UPDATE.md); [RELEASE.md](../../obserp/RELEASE.md); release tags `boombignose-v*` and `v*` (mobile) | Partial | No change log file in the repository; release notes only on GitHub Releases: [CHANGE-LOG.md](./templates/CHANGE-LOG.md); acceptance record |

## Supporting evidence

| Need | Evidence | Status |
| --- | --- | --- |
| Version control and configuration | Git, branches per issue, tags per release | Present |
| Project repository backup | Not evidenced (GitHub only) | Missing, see [GAPS.md](./GAPS.md) |
| Test data | Fake seed [seed.sql](../../../db/seed.sql); fake-data rule in every issue | Present |
| Security of the product | ISO/IEC 27001 groundwork in [docs/compliance/](../) | In progress (#203) |

---

> Fake data only. Not assessed, not certified.
