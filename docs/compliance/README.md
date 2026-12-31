# Compliance documents

> **obserp is NOT certified to ISO/IEC 27001 or any other standard.** The [roadmap](./ROADMAP.md) separates controls that exist in the product from work that is still planned. Fake data only.

| File | Purpose | Status |
| --- | --- | --- |
| [ROADMAP.md](./ROADMAP.md) | Sourced plan for ISO/IEC 27001:2022, optional ISO/IEC 27701, Thai e-Tax Invoice and e-Receipt, PDPA B.E. 2562, and HL7 FHIR | Living plan. Not a certificate. |
| [ISO27001-PLAN.md](./ISO27001-PLAN.md) | Phased ISO/IEC 27001:2022 plan: scope, mandatory documents, Annex A gap summary, timeline, standards ordering, owner-only items | Draft |
| [ISMS-POLICY.md](./ISMS-POLICY.md) | Information security policy | Approved v1.0 (2026-11-18). Not a certificate. |
| [RISK-REGISTER.md](./RISK-REGISTER.md) | Risk methodology (likelihood x impact) and register template with fake rows | Template |
| [SOA.md](./SOA.md) | Self-assessment matrix for all 93 Annex A (2022) controls: applicability, evidence or gaps, human accountability, and status. Includes the kernel evidence that was in `SOA-KERNEL-V2.md`, which is now a pointer. | Draft, not approved |
| [HOSPITAL-STANDARDS-CROSSWALK.md](./HOSPITAL-STANDARDS-CROSSWALK.md) | The same control set read against ISO 27799:2025, HAIT, the Cybersecurity Act, Computer Crime Act section 26, JCI 8th Edition and PDPA, with the non-SaMD boundary and the card-data position | Draft, needs legal review |
| [pdpa/](./pdpa/README.md) | PDPA templates and the status of each privacy function | Templates and drafts |
| [iso29110/](./iso29110/README.md) | ISO/IEC 29110 Basic profile readiness mapping and record templates | Planned. Not assessed. |

The matrix is a self-assessment, not an audit or a claim that the product or company is certified.

## Rules for this folder

- This repository is public: templates and drafts only. Real risk registers, asset lists, access reviews, audit reports and HR records are kept privately by the owner.
- Cite only evidence that exists on `main`; link planned evidence to its issue.
- Do not copy ISO text. Use control numbers, titles and short paraphrases.
- Never write "certified" unless a certificate has actually been issued.

## Link check

[The evidence-link checker](../../.github/scripts/compliance-links.mjs) fails CI when a relative link in this folder points at a missing file, directory, or heading. `#123` issue references and `https://` links are not fetched. The existing [PR CI workflow](../../.github/workflows/pr-ci.yml) runs it on every pull request and merge group. See the [matrix validation notes](./SOA.md#evidence-validation-and-maintenance) for commands and limits.

## Tracking

- Master tracker: #210
- ISO/IEC 27001 control matrix: #203
- Still open: #240, #244, #202, #204. Closed slices that the roadmap now treats as present in source: #239, #241, #242, #243, #245, plus Dependabot and the local source rules that stand in for CodeQL in #189 ([limits](./LOCAL-SECURITY-GATES.md)).
- Owner prerequisite: #206

---

> Fake data only. No real company data, personal data, passwords or tokens.
