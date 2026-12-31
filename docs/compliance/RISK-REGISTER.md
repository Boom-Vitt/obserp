# Information Security Risk Register (TEMPLATE)

> **Status: TEMPLATE with FAKE example rows.** Part of a *planned* ISO/IEC 27001:2022 programme. obserp is **not certified**.
> The real register is confidential and must be kept outside this repository.

| Field | Value |
| --- | --- |
| Document ID | ISMS-RISK-001 |
| Version | 0.1 (template) |
| Owner | ISMS Owner (to be appointed) |
| Review | Quarterly, and after any major change or incident |

## 1. Purpose

Define how information security risks are identified, analysed, evaluated and treated (ISO/IEC 27001:2022 clauses 6.1.2, 6.1.3 and 8.2, 8.3), and provide a register layout.

## 2. Methodology

### 2.1 Identify

For each in-scope asset or process (repository, CI/CD, release pipeline, product components, people, suppliers), list threats and vulnerabilities. Sources: threat intelligence, vulnerability scans, incidents, audit findings, PR reviews.

### 2.2 Analyse: Likelihood x Impact

| Score | Likelihood | Meaning |
| --- | --- | --- |
| 1 | Rare | Less than once in 5 years |
| 2 | Unlikely | Once in 2 to 5 years |
| 3 | Possible | Once a year |
| 4 | Likely | Several times a year |
| 5 | Almost certain | Monthly or more |

| Score | Impact | Meaning (confidentiality, integrity, availability, legal, reputation) |
| --- | --- | --- |
| 1 | Negligible | No customer effect |
| 2 | Minor | Small, quickly fixed effect; no personal data |
| 3 | Moderate | Several users affected or a release must be withdrawn |
| 4 | Major | Personal or financial data exposed, or tampered release reaches users |
| 5 | Severe | Wide compromise, regulatory breach, lasting loss of trust |

**Risk score = Likelihood x Impact (1 to 25).**

| Score | Level | Required action |
| --- | --- | --- |
| 1 to 4 | Low | Accept or monitor; review yearly |
| 5 to 9 | Medium | Treat within 90 days or accept with top-management sign-off |
| 10 to 16 | High | Treat within 30 days |
| 17 to 25 | Critical | Treat immediately; escalate to top management |

### 2.3 Evaluate and treat

Options: **Modify** (apply controls), **Avoid**, **Share** (for example, supplier or insurance), **Retain** (accept). Each treatment maps to Annex A controls in [SOA.md](./SOA.md) and, where code or CI must change, to a GitHub issue. Residual risk is re-scored after treatment and accepted by top management.

## 3. Register layout

| ID | Asset / process | Threat | Vulnerability | L | I | Score | Level | Owner | Treatment | Annex A controls | Tracking | Residual L x I | Status |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |

## 4. Example rows (FAKE, for illustration only)

| ID | Asset / process | Threat | Vulnerability | L | I | Score | Level | Owner | Treatment | Annex A controls | Tracking | Residual L x I | Status |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| R-EX-01 | Public repository | Credential committed by mistake | No secret scanning in CI | 3 | 4 | 12 | High | Maintainer A (fake) | Modify: CI secret scanning + push protection | 5.17, 8.4, 8.12 | #239 | 1 x 4 | Planned |
| R-EX-02 | Release pipeline | Compromised third-party action | Actions referenced by mutable tag | 2 | 5 | 10 | High | Maintainer A (fake) | Modify: pin to SHA, least privilege | 5.21, 8.9, 8.32 | #240 | 1 x 5 | Planned |
| R-EX-03 | Dependencies | Known vulnerability shipped | No scheduled scan or timeline | 3 | 3 | 9 | Medium | Maintainer B (fake) | Modify: weekly scan, SLA | 8.8 | #241 | 2 x 3 | Planned |
| R-EX-04 | Backup export | Downloaded dump disclosed | Export not encrypted | 2 | 4 | 8 | Medium | Maintainer B (fake) | Modify: encrypted export | 8.13, 8.24 | #244 | 1 x 4 | Planned |
| R-EX-05 | Product admin accounts | Password phishing | MFA optional for privileged roles | 3 | 4 | 12 | High | Maintainer A (fake) | Modify: require MFA for privileged roles | 8.5, 8.2 | #242 | 1 x 4 | Planned |
| R-EX-06 | Work laptop LAP-EX-001 (fictional) | Device theft | Disk not encrypted | 2 | 3 | 6 | Medium | Staff member X (fake) | Modify: full-disk encryption policy | 8.1, 7.9 | Private ISMS record | 1 x 3 | Example |

## 5. Risk acceptance record (template)

| Risk ID | Residual score | Accepted by | Date | Expiry / review |
| --- | --- | --- | --- | --- |
| R-EX-00 | 4 | Top management (fake) | 2099-01-01 (fake) | 2099-07-01 (fake) |

---

> Fake data only. Names, owners and dates above are fictional. obserp holds no certification.
