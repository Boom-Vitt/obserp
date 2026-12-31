<!-- BBN:HEADER:START -->
<p align="center">
  <img src="site/assets/wordmark.png" width="420" alt="obserp" />
</p>
<!-- BBN:HEADER:END -->

<div align="center">

# obserp

Open-source, self-hosted ERP for Thai SMEs, with AI and OCR on your own machine.

[![Desktop CI](https://github.com/Boom-Vitt/obserp/actions/workflows/obserp.yml/badge.svg?branch=main)](https://github.com/Boom-Vitt/obserp/actions/workflows/obserp.yml)
[![ERP E2E](https://github.com/Boom-Vitt/obserp/actions/workflows/erp-e2e.yml/badge.svg?branch=main)](https://github.com/Boom-Vitt/obserp/actions/workflows/erp-e2e.yml)
[![License](https://img.shields.io/badge/license-AGPL--3.0%20%7C%20Commercial-blue?style=flat-square)](./LICENSE)
[![Release](https://img.shields.io/github/v/release/Boom-Vitt/obserp?style=flat-square)](https://github.com/Boom-Vitt/obserp/releases/latest)
[![GitHub stars](https://img.shields.io/github/stars/Boom-Vitt/obserp?style=flat-square)](https://github.com/Boom-Vitt/obserp/stargazers)

[Website](https://boom-vitt.github.io/obserp/) · [Download](https://github.com/Boom-Vitt/obserp/releases/latest) · [Documentation](./docs) · [Issues](https://github.com/Boom-Vitt/obserp/issues)

</div>

obserp brings sales, purchasing, inventory, projects, and finance into one database, with business data on the customer's own machine or server. Thai VAT, withholding tax (WHT), THB amounts, and the `Asia/Bangkok` time zone are built in. Local AI and OCR help read documents and prepare suggestions for a person to review and confirm before saving. The product name is **obserp**. Release tags keep the `boombignose-v*` prefix.

The feature and architecture sections describe the source tree. See [GitHub Releases](https://github.com/Boom-Vitt/obserp/releases) for published artifacts and release-specific coverage. The roadmap retains its dated milestones, including the 1.5.x release history.

## Features

| Module | Available in current source |
| --- | --- |
| Dashboard and CRM | Cash, revenue, unpaid invoices, pipeline, clients, contacts, deals, and follow-up activities |
| Sales and payments | Quotes, invoices, deposits, subscriptions, receipts, WHT, and finance period locks |
| Purchasing and products | Vendors, RFQs, purchase orders, partial receipts, vendor bills, returns, and a product catalog |
| Inventory | Multiple warehouses, stock movements, deliveries, returns, transfers, physical counts, and replenishment |
| Point of sale | Checkout, shifts, returns, and cash sales queued in the browser during a connection outage. See [POS checkout](./docs/pos/checkout.md) and [POS offline](./docs/pos/offline.md). |
| Expenses and projects | Claims with separate approval, tasks, milestones, timesheets, and time billing |
| Payroll | Monthly runs from amounts the workspace enters, approval, a draft journal, and employee payslips. The run does not calculate progressive income tax and does not file a return. See [Payroll](./docs/payroll.md). |
| Reports and month-end close | VAT, receivables aging, calendar, accountant packs, and CSV export to your accounting software |
| AI and OCR | Permission-scoped ERP chat, Thai and English images and PDFs, form suggestions, and review worklists. A download is refused when the on-machine hardware estimate says the model will not fit. That estimate is not a measured quality or speed result. See [Local model hardware](./docs/LOCAL_MODEL_HARDWARE.md) and [Local AI models](./docs/local-ai-models.md). |
| Teams and automation | Owner, admin, accountant, and member roles, organization scope, invitation links, audit log, and n8n outbox/webhooks |
| Company world and telesale | 2D/3D company views, mini-games, activity-based ranking, and a telephone desk with caller matching and local recording |
| Mobile apps | Native Swift and Kotlin shells share the ERP web UI on iOS/iPadOS and Android. They support an embedded Go kernel and pairing to a private ERP origin. See the [mobile source](./mobile). |
| Thai ERP benchmark | The [loopback harness](./evals/thai_erp_bench/README.md) has a five-item transport smoke and accepts the frozen, 400-item synthetic development suite. The [scorer](./evals/thai_erp_bench/SCORING.md) grades saved outputs offline. |

Call recording requires appropriate authorization and lawful data handling. The network 3D view supports investigation. It is not DLP or proof that data cannot leak. See the [security boundaries](./.github/SECURITY.md#ขอบเขตความปลอดภัยของ-source-ปัจจุบัน-current-source-security-boundaries).

An owner or admin can issue a full tax invoice or an abbreviated tax invoice inside the app, with a frozen snapshot and a PDF. Nothing is sent to the Revenue Department. See [what a statutory tax invoice still needs](./docs/thai/tax-invoice-gaps.md). Saving a workspace business type writes an audit row. The encrypted data layer enforces the selected profile's consent and retention rules on reads and writes. Selecting a profile does not complete privacy controls across all ERP modules. The [patient registry](./docs/CLINIC_PATIENT_REGISTRY.md) stores encrypted profiles with clinical-role access, HN numbering and read auditing. The [patient-scoped FHIR R4 API](./docs/interop/fhir-r4-mapping.md) supports validated import and audited export with explicit clinical permissions. `POST /api/privacy` stores a purpose-scoped consent and an AES-256-GCM payload for an opaque subject id. See [the privacy data layer](./docs/PRIVACY_DATA_LAYER.md).

A manufacturing module is not implemented. Submission of e-Tax Invoice or e-Receipt data to the Revenue Department is not implemented. The source tree includes team chat, the private-network drive, meetings, multi-role access, and the ticket board.

## How obserp is built

The desktop app uses a native Go Wails window. The local Go daemon (`obserpd`) serves the ERP UI and API to that window and to browsers.

## Architecture

- Go/Wails provides the native desktop window and supervises the local stack. A separate Go CLI supports a headless server.
- React 19 and TypeScript build as a Vite SPA from [`ui/`](./ui). `obserpd` embeds and serves the built files alongside the Go API. The kernel uses PostgreSQL for persistence and provides same-origin authentication.
- The default local stack binds to loopback. Paired mobile access uses the ERP's private Tailscale HTTPS origin with normal login and the MFA policy. A pairing QR supplies connection details.
- Business access checks workspace membership, capability, and Postgres RLS. Server-only service-role paths must enforce their own authorization and scope. Money is stored as integer satang.
- The iOS/iPadOS Swift shell uses WKWebView and the Android Kotlin shell uses WebView. Both run the same React UI and can boot a local Go kernel.

Read the [local architecture](./docs/obserp/ARCHITECTURE_LOCAL.md) and the [desktop, headless deployment, and recovery runbook](./docs/obserp/BUNDLE.md#headless-server-installation-and-private-access).

The [server stack ADR and rollout gates](./docs/architecture/0001-server-stack-and-rollout.md) record the incremental adoption plan. They describe accepted direction and required validation, not additional services in current installers.

### Local AI and OCR

Chat and OCR use Ollama on loopback without a cloud fallback. An administrator explicitly downloads model weights. Weights are neither bundled in installers nor downloaded at startup. AI and OCR produce suggestions to compare with the original evidence. They do not approve, post accounts, pay, or file tax automatically.

Text inference can also use an operator-provisioned llama.cpp desktop runtime or vLLM beside ERP on a GPU server. The bundled desktop runtime starts on demand and stops its owned model process when idle. See [inference configuration and deployment](./docs/ai-inference.md) for the first slice, installation steps, and limits.

Detailed [model guidance and recorded limits](./docs/local-ai-models.md) are retained from the previous README. Model versions, licenses, platform limits, and installation authority are documented in the [catalog](./obserp/internal/bundle/model_catalog.json), [Ollama runbook](./docs/obserp/BUNDLE.md#ollama), and [OCR privacy and limits](./docs/PDPA_SECURITY_NOTES.md#local-ai-ocr-and-attachments). Model downloads can contact external registries. Operators must review model terms and secure any independently managed daemon.

## Install

Choose an artifact and verify `SHA256SUMS` from [the latest GitHub Release](https://github.com/Boom-Vitt/obserp/releases/latest). Installers are named `obserp-*` and release tags keep the `boombignose-v*` prefix. The Linux archive contains the binary named `obserp`.

**Upgrading from BoomBigNose 1.5.4 or older:** quit the old app and back up the stopped data profile, its sibling secrets directory, and any separately configured attachment storage. Download and install an `obserp-*` release once by hand, using the same OS account and any existing `OBSERP_DATA` setting. The frozen old updater requires the former repository and application names, so it cannot discover the renamed release. Later obserp updates use the private in-app popup.

The rename moves no database or files. The new app reuses `~/.local/share/boombignose/pg` on all desktop systems, or your existing `OBSERP_DATA` path. Business records and accounts stay in that database; attachments and local authentication keys stay in the profile; database credentials and private runtime settings stay in `<DATA>.secrets`. Older trust-based clusters require the explicit secure-database upgrade before startup. Follow the [one-time upgrade steps and data-preservation details](./docs/obserp/UPDATE.md#installs-made-before-the-obserp-rename). The optional old-repository bridge is an owner decision in #651.

| Platform | Release artifacts |
| --- | --- |
| [Windows x64](https://github.com/Boom-Vitt/obserp/releases/latest) | `obserp-windows-x64-setup.exe` |
| [macOS Apple Silicon](https://github.com/Boom-Vitt/obserp/releases/latest) | `obserp-macos-arm64.dmg` |
| [Linux amd64](https://github.com/Boom-Vitt/obserp/releases/latest) | `obserp-linux-amd64.tar.gz` or `obserp-linux-amd64.AppImage`, requires WebKitGTK 4.1 |

Signing depends on the artifact. macOS test or local builds can be ad-hoc signed. Developer ID signing uses a configured identity, and notarization and stapling require Apple notary credentials. The trusted release workflow requires both and verifies Gatekeeper acceptance. The Windows build produces an unsigned NSIS installer as written. Its trusted-release gate verifies timestamped Authenticode signatures on the installer and project-owned executables. Linux tarballs and AppImages have no platform publisher-signing step. Trusted releases cover them with the signed `SHA256SUMS` manifest. Check the selected release notes and the [release verification procedure](./docs/obserp/RELEASE.md#sboms-and-signed-sha256sums). Desktop installation requires no Docker.

### Developer quick start

Use Node.js 22, pnpm 10.33.4 and the Go version declared in [`obserp/go.mod`](./obserp/go.mod). Build the UI before starting Go so the daemon embeds the SPA.

```sh
git clone https://github.com/Boom-Vitt/obserp.git
cd obserp
pnpm install --frozen-lockfile
pnpm --dir ui install --frozen-lockfile
pnpm build
pnpm start   # embedded UI and API with configured PostgreSQL on 127.0.0.1:3100
```

Run `pnpm lint`, `pnpm typecheck`, `pnpm test`, and `pnpm build`. `pnpm e2e` requires the [isolated test stack](./docs/testing/erp-gates.md). See [`.env.example`](./.env.example) for environment variables.

## Roadmap

Status is checked against PRs merged into `main` and [open milestones](https://github.com/Boom-Vitt/obserp/milestones) on 15 November 2026. ✅ Done means merged source, not certification or acceptance on every device. Milestone dates are adjustable targets. An open issue after a merged slice means the remaining acceptance work is still tracked there.

| Phase | Status | Scope and evidence |
| --- | --- | --- |
| 1. Core ERP | ✅ Done | Sales, purchasing, inventory, projects, finance, and reports. #1, #2, #154 |
| 1. Desktop 1.5.x | ✅ Done | Windows, macOS, and Linux installers. #154, #158, #164, and Releases |
| 1. AI and OCR | ✅ Done | Chat, ERP read tools, and OCR review. #134, #140, #155, #174 |
| 1. Company world | ✅ Done | 2D/3D modes and module zones. #165, #173 |
| 1. Telesale | ✅ Done | Telephone desk and local recording. #176 |
| 1. Mini-games and ranking | ✅ Done | Mini-games and rankings from ERP activity. #175 |
| 1. Mobile | ✅ Done | iOS pairing, Thai theme, native AI chat, and OCR. #136, #161, #178 |
| 1. Access and language | ✅ Done | MFA AAL2 and login rate limiting #172, Thai default locale #143 |
| 2. Governance | ✅ Done | PR template, security policy, CODEOWNERS, and issue routing. #188 |
| 2. QA matrix | ✅ Done | Installed-release matrix for Windows, macOS, and Linux introduced in #184. The [current matrix](./.github/workflows/qa-matrix.yml) is manually dispatched. |
| 2. v1.5.4 and mobile AI Agent | ✅ Done | #190, PRs #180, #181, and the [v1.5.4 milestone](https://github.com/Boom-Vitt/obserp/milestone/1) |
| 2. QA 24/7 operations | 🚧 In progress | Linux installed-release rechecks #195 and macOS isolation #196 are on `main` and those issues are closed. Dispatch #197 and cross-OS feature verification #198 have merged slices, and both issues remain open. |
| 2. Releases and security scanning | ✅ Done | PR-tested installer promotion #238, tracked by #215; CodeQL and Dependabot #189 |
| 2. Unified CRM inbox | ✅ Done | #177 merged. See the [inbox setup and limits](./docs/crm-inbox.md). |
| 3. e-Tax Invoice | 📋 Planned | Output #200, email delivery #201, INET integration #212 |
| 3. Correctness and performance | 📋 Planned | Write API idempotency #214, profiling and Go hot paths #213 |
| 3. FDE toolkit | 🚧 In progress | Customer CSV/XLSX migration with human approval, a rolled-back dry run, import, reconcile, and rollback of unused imported customers. See [Customer migration](./docs/customer-migration.md) and #216. Opening balances, stock, a read-only database source, and an AI mapping model are outside that slice. The issue remains open. |
| 3. Compliance groundwork | 🚧 In progress | Draft plans #246, #247. The control matrix #203 and ISO/IEC 29110 readiness records #205 are on `main`. A synthetic CLI backup drill #204 runs in CI and does not recover a full ERP profile. SBOM and signed provenance remain #202. |

## Security and compliance

See the [compliance roadmap](./docs/compliance/ROADMAP.md) for the current plan and owner checklist.

### In place on main

- The [SECURITY.md policy](./.github/SECURITY.md) and [GitHub private vulnerability reporting](https://github.com/Boom-Vitt/obserp/security/advisories/new) are available. Report vulnerabilities privately.
- #172 adds MFA AAL2 enforcement and login rate limiting. Workspace use requires a verified second factor, an authenticator app or a passkey, unless `OBSERP_MFA_OPTIONAL=1` is set for a test server. The desktop launcher does not set that opt-out. See [TOTP and AAL2](./docs/obserp/TOTP.md). Pro web deployments can require one workspace OIDC provider. Owners keep password recovery, members still follow the second-factor rule, and the desktop does not start an OIDC callback. See [Workspace OIDC](./docs/OIDC_SSO.md) and #343. Sign-in with Google for every account remains #356.
- Internal services bind to loopback. Business data uses Postgres RLS with role and workspace checks.
- Fixes from `govulncheck`, `staticcheck`, and `gofmt` merged in #156. Those past check results do not certify that the current product has no vulnerabilities.
- Governance #188, the QA matrix #184, and CodeQL/Dependabot configuration #189 are merged. These checks do not establish certification or vulnerability-free software.

Operators remain responsible for network exposure, disk and backup encryption, and data access. Session cookies are JavaScript-readable. Service-role bypasses RLS, so privileged paths require separate authorization. Read the [current security boundaries](./.github/SECURITY.md#ขอบเขตความปลอดภัยของ-source-ปัจจุบัน-current-source-security-boundaries) and [PDPA notes](./docs/PDPA_SECURITY_NOTES.md).

### Certification plan

Read the [compliance index](./docs/compliance/README.md), [ISO/IEC 27001 plan](./docs/compliance/ISO27001-PLAN.md) from #246, and [ISO/IEC 29110 readiness drafts](./docs/compliance/iso29110/README.md) from #247. The [PDPA drafts](./docs/compliance/pdpa/README.md) are also preparation documents. Registration, appointments, policy approval, audit contracts, and applications remain with the owner through checklist #250. Draft documents do not establish certification or completed controls.

**obserp does not currently hold any certification. All certification work below is planned or in progress.**

The company, BoomBigNose Group Co., Ltd. (บริษัท บูมบิ๊กโนส กรุ๊ป จำกัด), is registered; the certification applications have not started. Preparation phases follow [Compliance 30d](https://github.com/Boom-Vitt/obserp/milestone/4), [Compliance 90d](https://github.com/Boom-Vitt/obserp/milestone/5), and [Compliance later](https://github.com/Boom-Vitt/obserp/milestone/6). They are not promised certification dates.

| Standard or target | Purpose | Target phase | Issue |
| --- | --- | --- | --- |
| ISO/IEC 29110 | Prepare project management and software implementation records for very small entities | 📋 Planned · Compliance 90d | #205, assessment application #207 |
| ISO/IEC 27001:2022 groundwork | Prepare a control matrix, SBOM/provenance, and disaster-recovery drill evidence | 🚧 In progress · draft matrix is on `main`; SBOM remains planned; the backup drill covers a synthetic CLI database | #203, #202, #204 |
| e-Tax Invoice output to Revenue Department specifications | Prepare output, delivery, and INET service provider integration | 📋 Planned · a signing function is on `main` and is not invoice output or a Department submission · Compliance 30d, subject to required agreements and testing | #200, #201, #212 |
| CAC SME | Prepare the business's anti-corruption process and evidence | 📋 Planned · Compliance later, owner-led | #208 |
| ETDA e-Tax service provider | Consider assessment if operating an e-Tax service directly | 📋 Planned · Compliance later | #209 |

Only if a hosted cloud service is offered later, consider ISO/IEC 27017, ISO/IEC 27018, ISO/IEC 27701, CSA STAR, SOC 2 Type II, ISO 22301, and ISO/IEC 20000-1. These are future considerations. This README claims no certification or audit result.

## Forward Deployed Engineering (FDE)

FDE is a service model in which engineers work on-site or alongside the customer to move a legacy system onto obserp. AI helps interpret data and suggest mappings while the old system and obserp run side by side for human review before cutover.

1. **Discovery**. Review workflows, data sources, access, and acceptance criteria with the customer.
2. **Data mapping**. AI suggests field and record mappings. A person reviews and approves them before import.
3. **Parallel run**. Operate the old system and obserp together within the agreed scope. Keep evidence and differences.
4. **Daily reconciliation**. Compare the trial balance, accounts receivable (AR), accounts payable (AP), and stock each day. Assigned reviewers investigate differences.
5. **Cutover**. Switch after the agreed criteria are met, with backups, a recovery point, and a verifiable rollback plan.

The FDE migration toolkit #216 is **in progress**. The customer slice on `main` is described in [Customer migration](./docs/customer-migration.md). This process does not claim that a complete migration toolkit exists or that AI can certify accounting balances.

## Editions and scope

| Use | License |
| --- | --- |
| Use obserp, or change it for your own organization | Free. [AGPL-3.0-only](./LICENSE) with the [Internal Use Exception](./LICENSE-EXCEPTION.md), so internal changes can stay private |
| Provide it to others with source, as the AGPL requires | Free under [AGPL-3.0-only](./LICENSE) |
| Provide a modified version to others and keep the changes closed | Register for 12 months without a fee, then follow the AGPL or buy Care. See [commercial terms](./COMMERCIAL-LICENSE.md) |
| Enterprise customization | By quotation |

Every feature in this repository is free to use. There is no paid edition. obserp does not yet provide complete statutory accounting. Tax filing and manufacturing are outside the current scope. Payroll records workspace-entered amounts and does not file a return. e-Tax Invoice submission to the Revenue Department remains unbuilt.

## Contributing and community

- Read [CONTRIBUTING.md](./CONTRIBUTING.md). Run lint, typecheck, test, and build before opening a PR.
- Read and affirm the [CLA.md](./CLA.md) for your contribution.
- Use the [issue templates](https://github.com/Boom-Vitt/obserp/issues/new/choose), [Discussions](https://github.com/Boom-Vitt/obserp/discussions), and master tracker #210.
- Report vulnerabilities privately under [SECURITY.md](./.github/SECURITY.md). Keep customer data and secrets out of public issues. Use fake test data.

## License

obserp is licensed under [AGPL-3.0-only](./LICENSE) with an [Internal Use Exception](./LICENSE-EXCEPTION.md), or under a separately agreed [commercial license](./COMMERCIAL-LICENSE.md). Names and logos are reserved under [TRADEMARK.md](./TRADEMARK.md). Third-party licenses are listed in [NOTICE](./NOTICE).

Copyright © 2026 BoomBigNose Group Co., Ltd. (บริษัท บูมบิ๊กโนส กรุ๊ป จำกัด)

<!-- BBN:FOOTER:START -->
[Maintained by the obserp project](https://github.com/Boom-Vitt/obserp/)
<!-- BBN:FOOTER:END -->
