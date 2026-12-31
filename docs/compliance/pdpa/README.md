# PDPA templates and guidance (planned)

> **TEMPLATE / DRAFT — not legal advice.** Must be reviewed by a qualified Thai lawyer before use. obserp holds no PDPA certification (none exists) and this does not make any deployment compliant.

This folder holds **templates and planning drafts** for the Thai Personal Data Protection Act B.E. 2562 (2019) ("PDPA"). They help an operator of obserp (a customer running it, or the obserp team when it hosts or manages it) prepare their own documents. They are written in English; the only Thai-language text is [DPA-TEMPLATE.th.md](./DPA-TEMPLATE.th.md).

All names, numbers and addresses are fake (for example "Example Co., Ltd.", `example.com`, `081-234-5678`).

## Files

| File | Purpose | Status |
| --- | --- | --- |
| [ROLES.md](./ROLES.md) | Controller / processor map for each way obserp is deployed or supported | Draft |
| [DPA-TEMPLATE.en.md](./DPA-TEMPLATE.en.md) | Data processing agreement template (English) | Template |
| [DPA-TEMPLATE.th.md](./DPA-TEMPLATE.th.md) | Data processing agreement template (Thai text, mirrors the English file) | Template |
| [SUB-PROCESSORS-TEMPLATE.md](./SUB-PROCESSORS-TEMPLATE.md) | Sub-processor list template and change process | Template |
| [PRIVACY-NOTICE-TEMPLATE.md](./PRIVACY-NOTICE-TEMPLATE.md) | Privacy notice template for an operator's own data subjects | Template |
| [ROPA-TEMPLATE.md](./ROPA-TEMPLATE.md) | Record of processing activities template with fake example rows | Template |
| [RESEARCH-EXPORT.md](./RESEARCH-EXPORT.md) | Pseudonymised research export for CRM clients and contacts. The file is still personal data | Database objects only; the TypeScript export was retired with the Next.js cutover and is not ported |
| [CONSENT-AND-LAWFUL-BASIS.md](./CONSENT-AND-LAWFUL-BASIS.md) | Choosing a lawful basis per obserp module; consent rules | Draft |
| [RETENTION-ERASURE.md](./RETENTION-ERASURE.md) | Retention periods, purge with dry run, erase and export of one person for CRM records, with limits | Database commands with pgTAP tests for CRM contacts, leads, lead-form submissions and inbox messages; the screens and scheduler were retired with the Next.js cutover and are not ported |
| [DSR-PROCEDURES.md](./DSR-PROCEDURES.md) | Data subject request procedures (access, rectification, erasure, portability, objection, restriction, withdrawal) | Draft |
| [BREACH-RUNBOOK.md](./BREACH-RUNBOOK.md) | Personal-data breach runbook (72-hour regulator clock, data-subject notice, register) | Draft |
| [DPO-GUIDANCE.md](./DPO-GUIDANCE.md) | When a data protection officer is needed and what they do | Draft |
| [CROSS-BORDER-TRANSFERS.md](./CROSS-BORDER-TRANSFERS.md) | Transfers of personal data outside Thailand | Draft |
| [HEALTH-DATA-ADDENDUM.md](./HEALTH-DATA-ADDENDUM.md) | Extra controls for clinics and other health-data users. Patient registry and SOAP note tables are in the database; the Go kernel only lists chart references and appointments. This addendum is still a draft | Draft |
| [HOSPITAL-PROFILE.md](./HOSPITAL-PROFILE.md) | Hospital / health-provider profile: s.26 bases, DPO, 72-hour breach notice, medical-records retention, role-based and break-glass access, de-identification (emergency-access database commands only; their screens are not ported; no hospital module) | Planned |
| [FHIR-DATA-SHARING-RISKS.md](./FHIR-DATA-SHARING-RISKS.md) | Risk register for FHIR R4 interoperability (scopes, bulk export, matching, consent, audit, cross-border, apps, logs, de-identification). FHIR storage tables are in the database; the TypeScript mapper and patient-scoped API were retired with the Next.js cutover and are not ported, so the current build has no FHIR API. This register is still a draft | Draft |
| [DATA-CLASSIFICATION-MATRIX.md](./DATA-CLASSIFICATION-MATRIX.md) | Data classes (public to highly restricted), examples per module and profile, required controls per class | Draft |
| [INDUSTRY-PROFILE-MATRIX.md](./INDUSTRY-PROFILE-MATRIX.md) | Which controls apply to general, clinic/health, hospital, retail, services and manufacturing operators | Planned |

## Rules for this folder

- This repository is public: templates and drafts only. Signed agreements, real records of processing, real breach registers and real data subject requests are kept privately by the operator.
- Fake data only. No real company names, customer names, e-mail addresses, phone numbers, hostnames, file paths or secrets.
- Never write "certified" or "compliant". There is no PDPA certification, and a template cannot make a deployment compliant.
- Cite evidence that exists on `main`, or link the issue that plans it.
- Section numbers refer to the PDPA. They were checked against the unofficial English translation published by the Thai government (ETDA / PDPC). The Thai text in the Government Gazette is the authoritative version; a lawyer must confirm every reference.

## How this relates to other documents

- [`docs/PDPA_SECURITY_NOTES.md`](../../PDPA_SECURITY_NOTES.md) describes product boundaries. Database files are not encrypted by the application. Backup exports from the command-line tool default to age encryption ([backup command](../../../obserp/internal/cutover/backup.go), [age wrapper](../../../obserp/internal/backupcrypto/crypto.go), [test](../../../obserp/internal/backupcrypto/crypto_test.go)). `audit_log` covers business events. `security_events` covers sign-in, MFA, role, operator, backup, and personal-data access. The data-subject request and CRM retention commands are in the database; their screens were retired with the Next.js cutover and are not ported to the Go kernel ([DSR-PROCEDURES.md](./DSR-PROCEDURES.md), [RETENTION-ERASURE.md](./RETENTION-ERASURE.md)). [The roadmap](../ROADMAP.md#thailand-pdpa-be-2562) lists further limits. This folder gives the operator the **process templates** beside those controls.
- ISO/IEC 27001 drafts are on `main` from PR #246. The PDPA folder supports these Annex A controls in its draft Statement of Applicability:
  - 5.31 Legal, statutory, regulatory and contractual requirements (PDPA as a legal requirement; DPA template)
  - 5.34 Privacy and protection of PII (this whole folder; #245)
  - 8.10 Information deletion (DSR erasure, retention issues; #245)
  - 8.11 Data masking (field masking issue)
  - 8.15 Logging (access audit log issue; #243 covers security events)
  - 8.24 Use of cryptography (field encryption issue; #244 covers backups)
- ISO/IEC 27701 (privacy information management) is **deferred**. It is not planned until the ISO/IEC 27001 work in #246 has progressed.

## Primary references

- PDPA B.E. 2562 (2019), unofficial English translation: [PDPC](https://www.pdpc.or.th/wp-content/uploads/2023/12/2_Personal-Data-Protection-Act-2019.pdf), [ETDA](https://www.etda.or.th/getattachment/e820df2c-848f-4e03-86cb-a9dad38cc713/ENG-Version.aspx)
- PDPC Notification on Security Measures of the Data Controller B.E. 2565 (2022): [PDPC](https://www.pdpc.or.th/en/22758/)
- PDPC Notification on Criteria and Procedures for Notifying Personal Data Breaches B.E. 2565 (2022): [PDPC](https://www.pdpc.or.th/en/22783/)
- Health-sector laws referenced by name (lawyer review required): National Health Act B.E. 2550 (2007) section 7, [National Health Commission Office English translation](https://en.nationalhealth.or.th/wp-content/uploads/2017/11/HealthAct07.pdf); Criminal Code section 323 (professional secrecy).

## Tracking

- Master tracker: #210 · Owner-only items: #250 · ISO drafts: #246 / #247
- Health and interop: the issues for the patient registry (#328), SOAP notes (#331), and the patient-scoped FHIR R4 API (#350) are closed, and their database objects remain. Their TypeScript services and routes were retired with the Next.js cutover ([NEXTJS-RETIREMENT-GATE.md](../../architecture/NEXTJS-RETIREMENT-GATE.md)) and have not been ported to the Go kernel, which only lists chart references and appointments; this is a gap ([HEALTH-DATA-ADDENDUM.md](./HEALTH-DATA-ADDENDUM.md), [FHIR-DATA-SHARING-RISKS.md](./FHIR-DATA-SHARING-RISKS.md)). The business-type preset (#260, closed) is an audited database command; no shipped screen sets it, and it does not enable the listed controls. The privacy vault tables (#403) accept ciphertext only; the route that encrypted payloads into them is retired and not ported. Migrating existing columns remains #349. Treatment courses remain #330. Tracking: #380.
- Closed in source, with the limits named in the roadmap: #243 (security events), #245 (CRM retention), #254 (data-subject requests), #255 (breach register fields), #258 (access log), #259 (draft processing records). Evidence review 2026-12-02: the database objects and pgTAP tests for all six remain. The #243 triggers sit on the session, factor and membership tables ([security events migration](../../../db/migrations/20261116090000_security_events.sql), [pgTAP test](../../../db/tests/security_events.sql)), and the Go kernel's native sign-in writes the session rows ([auth store](../../../obserp/cmd/obserpd/pg_auth_store.go)). The screens and routes for #245, #254, #255, #258 and #259 were TypeScript, were retired with the Next.js cutover and are not ported; each file in this folder states what is missing.
- Still open: #244 (encrypted backups; the age export slice is on `main`), #253, #256 (assistant threads and project attachments are the slice on `main`, as database commands whose screens are not ported; former members, devices, recordings, receipts, tickets, drive files, and OCR review artefacts are not), #257. #260 is closed: the preset is saved, and the controls it names follow the issues above.

---

> Fake data only. No real company data, personal data, passwords or tokens.
