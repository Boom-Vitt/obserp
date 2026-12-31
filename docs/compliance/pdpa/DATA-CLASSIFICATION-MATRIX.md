# Data classification matrix

> **TEMPLATE / DRAFT — not legal advice.** Must be reviewed by a qualified Thai lawyer before use. obserp holds no PDPA certification (none exists) and this does not make any deployment compliant.

> Planning aid. `privacy_classification` registers public base-table columns with inferred classes (`public`, `internal`, `personal`, `sensitive`, `health`), `review_required = true`, and `protection = unverified`. That catalog is not a finished review and it does not encrypt those columns. Field masking remains #257. Classes below are proposed defaults; an operator may classify more strictly. Evidence review 2026-12-02: the database has clinic tables (patient registry, visit notes, emergency charts, FHIR storage), but the Go kernel only lists chart references and has no screen for entering patient data ([HEALTH-DATA-ADDENDUM.md](./HEALTH-DATA-ADDENDUM.md)). A business-type label and the privacy vault tables do not turn existing rows into health records. Health rows in this matrix describe planned use only.

## Classes

| Class | Definition | Examples |
| --- | --- | --- |
| **C0 Public** | Approved for publication | Published price list, product catalogue, company address on the website |
| **C1 Internal** | Business data that identifies no person, or only business contact data that is already public | Stock levels, project names, internal procedures |
| **C2 Confidential personal data** | Personal data under PDPA s.6 that is not sensitive | Customer/lead name, phone, e-mail, address, purchase history, staff timesheets, call recordings, assistant prompts mentioning people |
| **C3 Sensitive personal data (s.26)** | Data listed in PDPA s.26: racial or ethnic origin, political opinions, religious or philosophical beliefs, sexual behaviour, criminal records, **health data**, disability, trade union information, **genetic data**, **biometric data** (and other data the Committee prescribes) | Diagnosis, medication, lab results, disability status, fingerprint or face templates for attendance, criminal-record checks for staff |
| **C4 Highly restricted** | Data whose leak enables fraud, impersonation or account takeover, regardless of PDPA class | Thai national ID numbers, passport numbers, bank account numbers, payment card data, passwords, MFA secrets, API keys, service-role credentials, encryption keys |

A record takes the **highest** class of any field it contains. Exports and backups take the highest class of anything inside them (a full database dump is C4).

## Required controls per class

| Control | C0 | C1 | C2 | C3 | C4 |
| --- | --- | --- | --- | --- | --- |
| Encryption in transit (HTTPS / TLS on any network hop) | R | Required | Required | Required | Required |
| Encryption at rest (disk / storage level, operator-managed; see `PDPA_SECURITY_NOTES.md`) | — | R | Required | Required | Required |
| Field-level encryption (#257) | — | — | O | Required | Required (secrets: never stored in plaintext; passwords hashed, not encrypted) |
| Masking in lists, exports, logs and assistant context (#257) | — | — | O (e.g. partial phone) | Required | Required |
| Access logging of reads (#258) | — | — | O (exports logged) | Required | Required (reveal events) |
| Security event logging (#243) | — | R | Required | Required | Required |
| Role-based access (RLS + roles) | — | Required | Required | Required, need-to-know | Required, named roles only |
| Retention schedule and auto-deletion (#245 CRM, #256 other modules) | — | O | Required | Required | Required |
| Export rules | Free | Members | Role with export right; export logged | Owner/approved role only; reason required; encrypted file | Not exportable except owner-approved, encrypted, logged |
| Cross-border transfer (s.28–29) | Free | Free | Assessment + safeguard | Assessment + safeguard + owner approval | Avoid; owner approval + safeguard |
| Backup encryption (#244) | — | Required (backups contain all classes) | Required | Required | Required |
| Test data | Real OK | Fake | Fake only | Fake only | Fake only; never real IDs or keys |
| Breach risk default (#255) | — | Low | Assess | Presume high | Presume high |

Legend: Required · R = recommended · O = optional · — = not needed

The research export (#355, [RESEARCH-EXPORT.md](./RESEARCH-EXPORT.md)) follows the C3 export row for the fields it touches: an owner or an approved role, a stated purpose, an encrypted file, and an audit record. It drops direct identifiers and free text, and it labels the result as still personal data. It is not a finding that the dataset is anonymous.

## Examples per obserp module

Source links were checked against the code on 2026-12-02. [ROLES.md](./ROLES.md#data-held-in-obserp-modules) lists the tests and migrations for each module, and the parts that were not ported from the retired TypeScript app.

| Module | C2 examples | C3 examples | C4 examples |
| --- | --- | --- | --- |
| CRM contacts, leads, lead forms ([commercial handler](../../../obserp/internal/modules/commercial/handler.go), [screens](../../../ui/src/routes/commercial/index.tsx); lead forms not ported, tables in the [lead forms migration](../../../db/migrations/20261024100000_lead_forms.sql)) | Name, phone, e-mail, notes | Anything sensitive typed into free-text notes (should be avoided) | National ID if collected |
| Telesale ([commercial handler](../../../obserp/internal/modules/commercial/handler.go), read-only call list; [telesale migration](../../../db/migrations/20261111100200_crm_telesale.sql)) | Recording, caller number, call notes | Health details mentioned in a call | — |
| Quotes, invoices, finance ([finance handler](../../../obserp/internal/modules/finance/handler.go), [screens](../../../ui/src/routes/finance/index.tsx)) | Customer name, address | — | Tax ID of an individual, bank account |
| Purchasing, vendors ([finance handler](../../../obserp/internal/modules/finance/handler.go), [purchasing migration](../../../db/migrations/20261024090000_purchasing.sql)) | Contact person details | — | Vendor bank account |
| Team, devices, MFA ([native auth service](../../../obserp/internal/nativeauth/service.go), [auth handlers](../../../obserp/cmd/obserpd/auth_handlers.go)) | Staff name, e-mail, role, device metadata | Biometric attendance data (if added) | MFA secrets, session tokens |
| Timesheets, expenses, attachments, OCR (expenses: [finance handler](../../../obserp/internal/modules/finance/handler.go); OCR: [OCR handlers](../../../obserp/cmd/obserpd/ai_ocr.go); timesheets and record attachments not ported) | Hours, receipts | Medical receipts in expense claims | ID-card scans |
| Assistant chat ([assistant handlers](../../../obserp/cmd/obserpd/ai_handlers.go), [screen](../../../ui/src/components/ai/AiChat.tsx)) | Prompts naming people | Health data pasted into prompts | Secrets pasted into prompts |
| Settings, integrations, backups | — | — | API keys, webhook secrets, backup files |

## Examples per industry profile (#260)

| Profile | Typical C3 data | Typical C4 data | Notes |
| --- | --- | --- | --- |
| General | Rare | National ID, bank accounts | Baseline controls |
| Clinic / health | Patient health data | National ID, insurance numbers | See [HEALTH-DATA-ADDENDUM.md](./HEALTH-DATA-ADDENDUM.md) |
| Hospital | Large volumes of health, genetic and disability data | National ID, HN linked to national ID, insurance numbers | See [HOSPITAL-PROFILE.md](./HOSPITAL-PROFILE.md) and [FHIR-DATA-SHARING-RISKS.md](./FHIR-DATA-SHARING-RISKS.md) |
| Retail | Rare (biometric if face payment / attendance) | Payment references, national ID for credit | Large consumer volumes |
| Services | Possible (e.g. wellness, HR services) | Bank accounts | Telesale recordings common |
| Manufacturing | Occupational health records, biometric attendance | Bank accounts for payroll | Staff data dominates |

---

> Fake data only.
