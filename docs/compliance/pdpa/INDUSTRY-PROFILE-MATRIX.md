# Industry profile matrix (planned)

> **TEMPLATE / DRAFT — not legal advice.** Must be reviewed by a qualified Thai lawyer before use. obserp holds no PDPA certification (none exists) and this does not make any deployment compliant.

> **Status: database only (evidence review 2026-12-02).** The database stores a workspace business type and the `set_business_type` command ([business type migration](../../../db/migrations/20261112001000_business_type.sql), [pgTAP test](../../../db/tests/business_type.sql)). Through that command an owner or admin can store general, clinic, hospital, retail, services, manufacturing, or other, and the change is audited. The TypeScript settings screen that called the command, listed the controls that type would need and linked each one to an open issue was retired with the Next.js cutover ([NEXTJS-RETIREMENT-GATE.md](../../architecture/NEXTJS-RETIREMENT-GATE.md)) and has not been ported to the Go kernel or the embedded UI; this is a gap, so no shipped screen sets the type today. Storing the type does not enable those controls. Issue #260 is closed for that preset. The clinic registry tables accept encrypted patient profiles and health payloads, but nothing in the Go kernel writes or decrypts them ([HEALTH-DATA-ADDENDUM.md](./HEALTH-DATA-ADDENDUM.md)). This is not a complete hospital system. The task profiles that changed navigation only were TypeScript and were retired without a successor in the embedded UI. They were not a legal classification and switched on no controls ([`docs/PDPA_SECURITY_NOTES.md`](../../PDPA_SECURITY_NOTES.md)).

This matrix is a planning aid for which privacy controls an operator in each industry should turn on. It is not a legal determination; the operator's lawyer decides.

Legend: **R** = recommended baseline · **S** = strongly recommended / likely needed · **O** = optional · — = usually not relevant

| Control | PDPA duty | General | Clinic / health | Hospital | Retail | Services | Manufacturing | Product issue / doc |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Privacy notice per audience | s.23 | R | S | S | S | R | R | [PRIVACY-NOTICE-TEMPLATE.md](./PRIVACY-NOTICE-TEMPLATE.md) |
| Consent capture and records | s.19, s.26 | R (marketing) | S (explicit) | S (explicit, per purpose) | S (loyalty, marketing) | R | O | #253 |
| DSR inbox and tracking | s.30–36 | R | S | S | S | R | R | #254, #245 |
| CRM retention and erasure | s.33, s.37(3) | R | S | S | S | R | R | #245 |
| Retention outside CRM (members, attachments, OCR, chat, recordings) | s.37(3) | R | S | S (medical-records rules; confirm with counsel) | R | R | R | #256 |
| Breach register with 72-hour clock | s.37(4) | R | S | S | S | R | R | #255, [BREACH-RUNBOOK.md](./BREACH-RUNBOOK.md) |
| Security event audit trail | s.37(1) | R | S | S | R | R | R | #243 |
| Access audit log for reads of personal / sensitive data | s.37(1) | O (database command only today; the Go kernel's read paths do not call it yet, see [HEALTH-DATA-ADDENDUM.md](./HEALTH-DATA-ADDENDUM.md#access-logging-what-exists-today)) | S (also log detail views) | S (also log detail views; plus break-glass review) | O | O | O | #258, [DATA_ACCESS_LOG.md](../../DATA_ACCESS_LOG.md) |
| Field-level encryption and masking | s.37(1) | O | S | S | R (ID numbers, payment refs) | O | O | #257 |
| Encrypted backups | s.37(1) | R | S | S | R | R | R | #244 |
| ROPA generator | s.39, s.40(3) | R | S | S | R | R | R | #259, [ROPA-TEMPLATE.md](./ROPA-TEMPLATE.md) |
| DPO assessment | s.41 | R | S (likely required) | S (likely required, s.41(3); public hospitals also s.41(1)) | R (large customer base) | R | R | [DPO-GUIDANCE.md](./DPO-GUIDANCE.md) |
| Cross-border transfer review | s.28–29 | R | S | S (FHIR servers / cloud abroad) | R | R | R | [CROSS-BORDER-TRANSFERS.md](./CROSS-BORDER-TRANSFERS.md) |
| Health-data addendum | s.26 | — | S | S + [HOSPITAL-PROFILE.md](./HOSPITAL-PROFILE.md) | — | O (e.g. wellness services) | O (occupational health records) | [HEALTH-DATA-ADDENDUM.md](./HEALTH-DATA-ADDENDUM.md) |
| Staff monitoring assessment (devices, network view, timesheets) | s.24 | R | R | R | R | R | S (shift and attendance data) | [CONSENT-AND-LAWFUL-BASIS.md](./CONSENT-AND-LAWFUL-BASIS.md) |
| Call recording notice and retention | s.23, s.37(3) | R | R | R | S (telesales) | S | O | Existing `retention_days`; #256 |
| Break-glass emergency access with review | s.37(1) | — | O | S | — | — | — | #353 Emergency records; [HOSPITAL-PROFILE.md](./HOSPITAL-PROFILE.md) |
| De-identified export for research / analytics | s.26(5)(d), s.6 | O | R | S | O | O | O | #355, [RESEARCH-EXPORT.md](./RESEARCH-EXPORT.md) |
| FHIR / health-data interop risk review | s.22, s.28–29, s.37 | — | O | S | — | — | — | [FHIR-DATA-SHARING-RISKS.md](./FHIR-DATA-SHARING-RISKS.md); #358; #349, #350 |
| Data classification applied | s.37(1) | R | S | S | R | R | R | [DATA-CLASSIFICATION-MATRIX.md](./DATA-CLASSIFICATION-MATRIX.md) |

## Notes per industry (fake examples)

- **General** (e.g. Example Trading Co., Ltd.): baseline controls; marketing consent; DSR and breach process.
- **Clinic / health** (e.g. Example Clinic Co., Ltd.): outpatient clinics, dental, wellness. Every health control on. Do not use obserp for patient records until #253 and #257 are done and every health-field read path writes to the access log (the #258 database command remains, but the Go kernel's read paths do not call it yet; see [HEALTH-DATA-ADDENDUM.md](./HEALTH-DATA-ADDENDUM.md)).
- **Hospital** (e.g. Example Hospital Co., Ltd.): inpatient care, multiple departments, labs, imaging, research and data exchange with other providers. Everything in the clinic profile plus break-glass access, de-identified research exports, FHIR interop risk review and a DPO. See [HOSPITAL-PROFILE.md](./HOSPITAL-PROFILE.md). Kept separate from clinic because the volume, number of roles, emergency access and interoperability needs are different.
- **Retail** (e.g. Example Shop Co., Ltd.): large consumer volume, loyalty programmes and marketing consent; mask ID and payment references.
- **Services** (e.g. Example Consulting Co., Ltd.): client contact persons, telesale recordings, timesheets.
- **Manufacturing** (e.g. Example Factory Co., Ltd.): mainly B2B contacts and staff data; occupational health records, if any, are sensitive data.

---

> Fake data only.
