# ISO/IEC 27001:2022 Plan for obserp

> **Status: PLANNED / IN PROGRESS. obserp is NOT certified to ISO/IEC 27001 or any other standard.**
> This document is a working plan. No certification body has been selected, no audit has taken place and no certificate has been issued.
> All examples use fake data only.

| Field | Value |
| --- | --- |
| Document ID | ISMS-PLAN-001 |
| Version | 0.1 (draft) |
| Status | Draft, not approved |
| Tracker | #210 |
| Related issues | #203 (this matrix), #202, #204, #205, #206, #239 to #245 |
| Review | Every 30 days during Phases 0 to 2, then quarterly |

## 1. Purpose

Build auditable ISO/IEC 27001:2022 groundwork in the open, using evidence that already lives in this repository (workflows, policies, tests, release artifacts), and close the gaps before any certification audit is requested.

## 2. Standards ordering and reasoning

ISO/IEC 27001:2022 comes first because it is the base information security management system (ISMS) that most other security standards extend. The other items in the tracker are ordered as follows.

| Standard | Decision | Reasoning |
| --- | --- | --- |
| ISO/IEC 27001:2022 | **First** (this plan) | Applies to how we build, release and support a self-hosted product. Repository evidence supports technical self-assessment; organisational evidence remains human-owned. |
| ISO/IEC 29110 Basic profile | In parallel (#205, owner step #207) | Lightweight software process standard for very small entities; reuses the same issues, PRs, CI and release evidence. |
| ISO/IEC 27017 (cloud security controls) | **Deferred** | Only meaningful when we operate a cloud service for customers. obserp is self-hosted: the `obserpd` kernel listens on loopback on the customer's machine by default and refuses any other address without TLS ([main.go](../../obserp/cmd/obserpd/main.go)). |
| ISO/IEC 27018 (PII in public clouds) | **Deferred** | Applies to a public-cloud PII processor. We do not host customer PII today. |
| ISO/IEC 27701 (privacy information management) | **Deferred** | Extension of 27001; worth doing once a hosted service processes PII on customers' behalf. PDPA duties are handled in the meantime through 27001 control 5.34 and #245. |
| SOC 2 Type II | **Deferred** | Attests to the operation of a service organisation's controls over a period; there is no hosted service to attest. |
| CSA STAR | **Deferred** | Cloud provider registry; requires a cloud service and normally 27001 + 27017 first. |
| ISO 22301 (business continuity) | **Deferred** as a certification | Continuity of a hosted service is not yet in scope. Product backup/restore evidence is still built now (#204, #244) under 27001 controls 5.29, 5.30 and 8.13. |
| ISO/IEC 20000-1 (IT service management) | **Deferred** | Certifies operation of IT services delivered to customers; not applicable until a managed or hosted service exists. |
| PCI DSS | **Out of scope** | obserp does not store, process or transmit payment card data. Revisit only if card data handling is ever added. |
| ISO 13485, ISO 27799 | Not applicable | Medical device and health-informatics standards; not our domain. |

Revisit trigger: a decision to offer a hosted or managed obserp service. At that point the deferred standards are re-assessed in this order: 27017 + 27018, then SOC 2 Type II or CSA STAR, then 27701, 22301 and 20000-1.

## 3. Proposed ISMS scope

> Assumption-based draft. Final scope is approved by top management (owner) after #206.

**In scope**

- Design, development, testing, release and security maintenance of the obserp product: the compiled Go `obserpd` kernel (`obserp/cmd/obserpd`, `obserp/internal/`), the React SPA it embeds (`ui/`), the Go/Wails desktop window and headless CLI (`obserp/cmd/obserp`, `obserp/cmd/obserp-cli`), database migrations and policies (`db/`), and the native iOS and Android shells (`mobile/ios`, `mobile/android`). The earlier Next.js application and its Node, PostgREST and GoTrue runtimes were retired at commit `839ac50a` ([NEXTJS-RETIREMENT-GATE.md](../architecture/NEXTJS-RETIREMENT-GATE.md)) and are not part of the product built from this repository.
- The software development life cycle (SDLC): issues, pull requests, code review, CI/CD on GitHub Actions (`.github/workflows/`), release assets and `SHA256SUMS`.
- The source repository (private on GitHub today, licensed for publication), its settings, branch rules and access.
- Vulnerability handling under `.github/SECURITY.md`.
- Supporting people and devices of the (future) registered company that work on the above.

**Out of scope (initially)**

- Customer installations and customer data. obserp is self-hosted; each customer is the controller and operator of its own deployment (see `docs/PDPA_SECURITY_NOTES.md`).
- Hosted or managed services (none exist today).
- Forward Deployed Engineering on customer premises (#216) until a service process exists.

**Assumptions**

1. A legal entity is registered (#206) before any certification application.
2. The team is very small; one person may hold several roles, compensated by review and logging (control 5.3).
3. GitHub (source, CI, releases) is the main external ICT supplier; it is covered under supplier controls 5.19 to 5.23.

## 4. Mandatory documented information (Clauses 4 to 10)

| Clause | Required documented information | Planned file | Status |
| --- | --- | --- | --- |
| 4.3 | ISMS scope | This plan, section 3, adopted by policy v1.0 (2026-11-18) | Approved |
| 5.2 | Information security policy | [`ISMS-POLICY.md`](./ISMS-POLICY.md) | Approved v1.0 (2026-11-18) |
| 5.3 | Roles, responsibilities and authorities | `ISMS-POLICY.md` section 4 | Approved; holders recorded privately |
| 6.1.2 | Risk assessment process | [`RISK-REGISTER.md`](./RISK-REGISTER.md) section 2 | Draft |
| 6.1.3 | Risk treatment process and Statement of Applicability | `RISK-REGISTER.md`, [`SOA.md`](./SOA.md) | Draft |
| 6.1.3 e | Risk treatment plan | `RISK-REGISTER.md` treatment columns + linked issues | Draft |
| 6.2 | Information security objectives | `ISMS-POLICY.md` section 3 | Approved |
| 6.3 | Planning of changes to the ISMS | This plan + PR history of `docs/compliance/` | In progress |
| 7.2 | Evidence of competence | Training log template | Missing |
| 7.5 | Control of documented information | `ISMS-POLICY.md` section 8 (Git history as version control) | Approved |
| 8.1 | Operational planning and control | Milestones, issues, PR template, CI | Partial |
| 8.2 | Results of risk assessments | `RISK-REGISTER.md` (real register kept private, see section 9) | Template only |
| 8.3 | Results of risk treatment | Closed issues linked from the register | Missing |
| 9.1 | Monitoring and measurement results | Metrics page (CI pass rate, vulnerability ageing, #241) | Missing |
| 9.2 | Internal audit programme and results | Internal audit plan + report | Missing (Phase 3) |
| 9.3 | Management review results | Management review minutes | Missing (Phase 3) |
| 10.2 | Nonconformities and corrective actions | Issues labelled `compliance` + corrective action log | Missing |

Supporting (commonly expected) documents: asset inventory (5.9), access control procedure (5.15 to 5.18), incident response procedure (5.24 to 5.28), supplier register (5.19 to 5.22), business continuity and backup procedure (5.29, 5.30, 8.13), secure development procedure (8.25 to 8.29), legal and contractual register (5.31).

## 5. Annex A gap analysis summary

The canonical [Annex A self-assessment matrix](./SOA.md) covers all 93 controls with applicability, evidence or a gap, owner, and status. It distinguishes source evidence from operating effectiveness. Organisational controls remain human-owned; exclusions are provisional until the proposed scope is approved.

The matrix links the existing security reporting policy (#188), the local source-scan and lockfile-comparison gates that keep the CodeQL and Dependency Review check names but are neither ([LOCAL-SECURITY-GATES.md](./LOCAL-SECURITY-GATES.md), #189), secret scanning, access tests, and recovery tests. A workflow definition does not prove a successful hosted run or enabled repository settings. SBOM and release-wide signed provenance (#202), a scheduled recovery drill (#204), privileged MFA enrollment (#242), complete security-event history (#243), encrypted exports (#244), and general retention (#245) remain recorded gaps.

This summary defers per-control evidence and status to the matrix rather than maintaining a second evidence table.

## 6. Phased timeline

Dates are targets relative to plan approval (Day 0), not commitments.

### Phase 0: Prerequisites (owner-only, can run in parallel with Phase 1)

- Register the company entity (#206). Certification cannot be applied for without it.
- Appoint an ISMS owner and a top-management sponsor (can be the same person in a very small entity).
- Approve the ISMS scope (section 3) and the policy. Done 2026-11-18: policy v1.0 approved, adopting the section 3 scope (#250).
- Decide budget envelope for certification and tooling.

### Phase 1: Days 0 to 30 (milestone Compliance 30d)

- Review these drafts (#203): plan, risk methodology, and the self-assessment matrix. The policy was approved on 2026-11-18; human approval of the others remains outstanding.
- Review the local source-scan and dependency-regression gates that stand in for CodeQL and Dependency Review ([LOCAL-SECURITY-GATES.md](./LOCAL-SECURITY-GATES.md)), dependency updates (#189), and secret scanning (#239). Verify operating results and repository settings separately. Continue action hardening (#240), vulnerability triage and timelines (#241), required privileged MFA enrollment (#242), and release supply-chain work (#202).
- Maintain the existing [evidence-link CI](../../.github/workflows/pr-ci.yml). It checks relative files and Markdown headings under `docs/compliance/`; external URLs and issue references are not fetched.
- Write the incident response procedure and supplier register.
- Run the first risk assessment workshop (private register, see section 9).

### Phase 2: Days 30 to 90 (milestone Compliance 90d)

- #204 scheduled backup/restore drill; #244 encrypted exports; #243 security event audit trail; #245 retention and erasure.
- Asset inventory, access control procedure, secure development procedure, architecture and threat model.
- Awareness training for everyone in scope (records kept privately).
- Collect at least 60 days of operating evidence (CI runs, vulnerability tickets, access reviews).
- ISO/IEC 29110 readiness (#205) reuses the same evidence.

### Phase 3: Days 90 to 120, internal audit and management review

- Internal audit against clauses 4 to 10 and all applicable Annex A controls, by someone independent of the work audited (an external consultant if the team is too small).
- Corrective actions as issues labelled `compliance`.
- Management review (clause 9.3) with minutes; SoA version 1.0 approved.

### Phase 4: Days 120 to 180, certification audit (owner-only decisions)

- Select an accredited certification body and agree the contract (owner).
- Stage 1 audit: documentation and readiness review.
- Close Stage 1 findings (typically 2 to 6 weeks).
- Stage 2 audit: operating effectiveness.
- Only after a certificate is issued may any README, website or sales material say "certified". Until then the wording stays "planned" or "in progress".

### After certification

- Annual surveillance audits; recertification every three years.
- Re-assess the deferred standards (section 2) if a hosted service is introduced.

## 7. Owner-only items (`status:needs-owner`)

These cannot be done by the fix team or agents. Agents can prepare drafts and checklists only.

| Item | Why owner-only | Related |
| --- | --- | --- |
| Register the company entity | Legal act; prerequisite for every certification | #206 |
| Appoint ISMS owner and top-management sponsor; approve scope and policy | Management accountability (clause 5) | this PR |
| Choose an accredited certification body, request quotes, sign the contract, pay fees | Contracts and spending | Phase 4 |
| Budget for audits, consultants, training and tooling | Spending | Phase 0 |
| Engage an independent internal auditor if needed | Contract and spending | Phase 3 |
| HR controls: screening, employment terms, NDAs, disciplinary process | Needs employees, contracts and legal advice | SoA 6.1 to 6.6 |
| Repository and organisation settings: branch protection, secret scanning push protection, admin access review | Requires admin rights | #239, #240 |
| Agreement with an e-Tax service provider (sandbox account, API documentation, contract) | Contract with a third party | #212 |
| ETDA-assessed e-Tax service provider application and assessment fees | Regulatory application and spending | #209 |
| ISO/IEC 29110 assessment and digital-voucher application | Application and spending | #207 |
| CAC SME certification | Company-level commitment | #208 |
| PDPA roles (DPO decision, incident owner, regulator contact) | Legal accountability | #245 |

## 8. Evidence rules

- Cite only evidence that exists in the reviewed repository revision. Record the review date in the matrix; planned evidence links to its issue.
- Never paste ISO text; use control numbers, titles and short paraphrases.
- Evidence links are relative paths so they can be checked automatically.

## 9. Confidentiality of the real ISMS records

This repository is public. The files here are templates and drafts with fake example data. The real risk register, asset inventory, access review results, audit reports and HR records must be kept in a private location chosen by the owner, never in this repository.

---

> Fake data only. No real company data, personal data, passwords or tokens. obserp holds no certification; everything above is planned or in progress.
