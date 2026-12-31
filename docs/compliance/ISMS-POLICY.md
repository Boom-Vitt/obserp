# Information Security Policy

> **Status: APPROVED, version 1.0, 2026-11-18.** The owner approved this policy as the governance baseline of a *planned* ISO/IEC 27001:2022 programme (#250). Approval is not certification: obserp is **not certified**.
> This public file names roles, not people. Holders' names and contact details are kept in private records. Fake data only.

| Field | Value |
| --- | --- |
| Document ID | ISMS-POL-001 |
| Version | 1.0 (approved) |
| Owner | ISMS Owner (the company owner until delegated in writing) |
| Approver | Top management: the company owner (company registered, #206) |
| Approval date | 2026-11-18 (#250) |
| Next review | 2027-11-18, or earlier after a major change |

## 1. Purpose

Protect the confidentiality, integrity and availability of information used to build, release and support obserp, and protect the users who install it, by running an information security management system (ISMS) based on ISO/IEC 27001:2022.

## 2. Scope

As defined in [ISO27001-PLAN.md](./ISO27001-PLAN.md#3-proposed-isms-scope): the obserp product, its SDLC, the source repository, CI/CD and release pipeline, vulnerability handling, and the people and devices that work on them. Customer self-hosted deployments are operated by customers and are outside the ISMS.

## 3. Information security objectives (measurable)

| # | Objective | Measure | Target |
| --- | --- | --- | --- |
| O1 | No secrets in the public repository | Secret-scan findings on `main` (#239) | 0 open |
| O2 | Timely vulnerability remediation | Share of High/Critical findings fixed within the remediation timeline (#241) | 95% or more |
| O3 | Every change is reviewed and tested | Merged PRs with green required checks | 100% |
| O4 | Releases are verifiable | Releases with `SHA256SUMS`, SBOM and provenance (#202) | 100% |
| O5 | Recovery works | Successful monthly restore drills (#204) | 100% |
| O6 | Privileged accounts use MFA | Privileged accounts with enrolled MFA (#242) | 100% |
| O7 | Reported vulnerabilities acknowledged on time | Per `.github/SECURITY.md` targets | 100% |

## 4. Roles and responsibilities

| Role | Responsibility | Holder |
| --- | --- | --- |
| Top management | Approves policy, scope, risk acceptance and resources; chairs management review | Company owner |
| ISMS Owner | Maintains the ISMS, risk register, SoA, internal audit plan | Company owner until delegated in writing |
| Security Contact | Triages private vulnerability reports per `.github/SECURITY.md` | Company owner until delegated in writing |
| Privacy Officer | Privacy contact for data subjects and the PDPC Office; leads data-subject requests, PDPA breach assessment and processor agreements. At SME scale this is a designated role, not a statutory PDPA section 41 DPO | Designated by the owner; contact kept privately |
| Maintainers (CODEOWNERS) | Review and approve changes; keep CI green | See `.github/CODEOWNERS` |
| Contributors and fix team | Follow this policy, `CONTRIBUTING.md` and the PR template; use fake data only | Everyone |
| Internal auditor | Audits the ISMS independently of the work audited | To be engaged |

In a very small team one person may hold several roles. At the current SME scale the owner has decided that a designated Privacy Officer, rather than a statutory DPO, meets the privacy role. The owner reassesses this when processing volume, regular large-scale monitoring or sensitive-data activity could trigger PDPA section 41 ([DPO guidance](./pdpa/DPO-GUIDANCE.md)). Where duties conflict (for example, author and approver of the same change), compensate with required CI checks, review by another person or agent, and logging (control 5.3).

## 5. Policy statements

1. **Risk-based.** Information security risks are identified, assessed (likelihood x impact) and treated using [RISK-REGISTER.md](./RISK-REGISTER.md). Residual risk is accepted only by top management.
2. **Access control.** Least privilege for repository, CI tokens and product roles. Privileged access uses MFA. Access is reviewed at least quarterly and removed promptly when no longer needed.
3. **Secure development.** All changes go through pull requests, review and automated tests. Security requirements are part of acceptance criteria. Secrets are never committed; only fake data is used in tests, fixtures, issues and screenshots.
4. **Supply chain.** Third-party dependencies and CI actions are kept up to date, pinned and scanned. Desktop releases carry `SHA256SUMS`, a CycloneDX SBOM per installer and an OpenSSH signature over `SHA256SUMS` from the release key (#202, #745, #786).
5. **Vulnerability management.** Vulnerabilities are reported privately (`.github/SECURITY.md`). Tooling findings follow the [dependency scanning and remediation targets](./VULNERABILITY-MANAGEMENT.md): Critical within 7 days, High within 30 days, Medium within 90 days, and Low by the next release. Unknown ratings require triage within 7 days.
6. **Incident management.** Suspected incidents are reported immediately to the Security Contact, assessed, contained, recorded and reviewed. Personal-data breaches follow Thai PDPA notification duties (see `docs/PDPA_SECURITY_NOTES.md`).
7. **Backup and continuity.** Backup and restore procedures are documented and tested on fake data.
8. **Cryptography.** Use well-reviewed algorithms and libraries. Keys and credentials are generated per installation and never shared or logged.
9. **Privacy.** Personal data in the product is minimised, protected and deletable in line with the Thai Personal Data Protection Act; legally required accounting records are retained. The designated Privacy Officer is the privacy contact. Data processing agreements default to the bilingual Thai/English pair ([EN](./pdpa/DPA-TEMPLATE.en.md) / [TH](./pdpa/DPA-TEMPLATE.th.md)), signed together, with the Thai text prevailing per clause 15.2 unless a contract states otherwise.
10. **Compliance.** Legal, regulatory and contractual requirements (PDPA, Revenue Department e-Tax rules, licences) are identified and tracked.
11. **Awareness.** Everyone in scope receives security awareness guidance when joining and at least yearly.
12. **Honest claims.** No document, README or marketing material may claim a certification that has not been issued.

## 6. Exceptions

Exceptions require a written risk assessment, a compensating control, an expiry date and top-management approval, recorded in the private risk register.

## 7. Violations

Violations are handled through the disciplinary process (to be defined with HR advice; tracked in #250).

## 8. Document control

- Source of truth: this file in Git. History, review and approval are the pull request record.
- Approval is recorded by a maintainer review on the PR that changes the policy status from DRAFT to APPROVED. Version 1.0 was approved by the owner on 2026-11-18 (#250); later changes need the same review and a version bump.
- Confidential ISMS records (real risks, assets, access reviews, audit results) are kept outside this public repository.

## 9. Related documents

- [ISO27001-PLAN.md](./ISO27001-PLAN.md)
- [RISK-REGISTER.md](./RISK-REGISTER.md)
- [SOA.md](./SOA.md)
- [.github/SECURITY.md](../../.github/SECURITY.md)
- [docs/PDPA_SECURITY_NOTES.md](../PDPA_SECURITY_NOTES.md)

---

> Approved version 1.0 (2026-11-18). Fake data only. obserp holds no certification.
