# Health-data addendum for clinics

> **TEMPLATE / DRAFT — not legal advice.** Must be reviewed by a qualified Thai lawyer before use. obserp holds no PDPA certification (none exists) and this does not make any deployment compliant.

> **Status: database only (evidence review 2026-12-02).** The clinic registry table accepts only ciphertext for the patient profile and health payloads, through the authorized `clinic_patient_command` RPC ([clinic patients migration](../../../db/migrations/20261114032800_clinic_patients.sql), [pgTAP test](../../../db/tests/clinic_patients.sql)). The TypeScript service that encrypted and decrypted those payloads and called the RPC was retired with the Next.js cutover ([NEXTJS-RETIREMENT-GATE.md](../../architecture/NEXTJS-RETIREMENT-GATE.md)) and has not been ported to the Go kernel; this is a gap. The Go kernel does not call `clinic_patient_command`. Its clinic endpoint lists chart references only (ID, hospital number and access type) through `list_clinic_charts` ([commercial handler](../../../obserp/internal/modules/commercial/handler.go), [compatibility store](../../../obserp/cmd/obserpd/pg_compat_store.go), [clinic screen](../../../ui/src/routes/commercial/index.tsx)), so the shipped product cannot register a patient or show decrypted health fields. Appointment and visit-note tables also remain ([appointments](../../../db/migrations/20261116103129_clinic_appointments.sql), [visit notes](../../../db/migrations/20261116152331_clinic_visit_notes.sql)); the Go kernel lists appointments read-only and has no visit-note screen. Ordinary ERP columns are not protected by that registry. Product and legal review remain necessary before patient use, as tracked in #250 and the controls below.

> **Hospitals and larger health providers:** use [HOSPITAL-PROFILE.md](./HOSPITAL-PROFILE.md) in addition to this addendum (break-glass access, de-identification, DPO, medical-records retention). Health-data exchange over FHIR R4: [FHIR-DATA-SHARING-RISKS.md](./FHIR-DATA-SHARING-RISKS.md). Field classes and required controls: [DATA-CLASSIFICATION-MATRIX.md](./DATA-CLASSIFICATION-MATRIX.md).

Health data is **sensitive personal data** (PDPA section 26). It needs stronger safeguards than general data, and a clinic whose core activity is processing it is likely to need a DPO ([DPO-GUIDANCE.md](./DPO-GUIDANCE.md)). Medical confidentiality duties under other Thai laws also apply, for example the National Health Act B.E. 2550 section 7 (confidentiality of personal health information) and Criminal Code section 323 (disclosure of secrets by medical professionals), plus professional rules; a lawyer must review them.

## Lawful basis

- **Explicit consent** (s.26 paragraph one), separate from other terms, specific to the purpose, recorded with version and time (#253).
- Or an exception, for example s.26(5)(a): preventive or occupational medicine, medical diagnosis, health or social care, treatment, or management of health services, where necessary for compliance with a law, or under the confidentiality and contract conditions described in that clause.
- Marketing to patients always needs separate consent.

## Required controls before any clinic use

| Control | What it means | Product issue |
| --- | --- | --- |
| Explicit consent records | Consent per purpose, version, timestamp, withdrawal | #253 |
| Minimum necessary | Collect only fields needed for the purpose; no diagnosis in free-text CRM notes; separate patient fields from sales data | #260 (profile switches on restricted fields) |
| Field-level encryption and masking | Diagnosis, treatment, medication, ID numbers encrypted at field level; masked in lists, exports and the assistant by default | #257 |
| Access logging | Every read of a health field is logged (who, what record, when, why) and reviewable | #258 (reads); #243 (security events). Partly built, see the note below. |
| Role-based access | Only clinical roles see health fields; sales/telesale roles cannot | #260 + existing RLS |
| Retention and deletion | Retention per record type as required by health regulations; auto-delete or anonymise after it ends | #256 |
| Encrypted backups | Backups containing health data are always encrypted | #244 |
| Breach handling | Health data breaches are presumed high risk until assessed; data-subject notice prepared in advance | #255, [BREACH-RUNBOOK.md](./BREACH-RUNBOOK.md) |
| Assistant and OCR | Health fields excluded from assistant context by default; OCR of medical documents only on local models | #257 |
| DSR support | Patients can access, correct and obtain their data; erasure limited where the law requires keeping medical records | #254 |

### Access logging: what exists today

Evidence review 2026-12-02: the access-log command `record_data_access` and its storage remain in the database ([data access log migration](../../../db/migrations/20261117025800_data_access_log.sql), [pgTAP test](../../../db/tests/data_access_log.sql)). The 2026-12-12 source check found the Go [recorder type](../../../obserp/internal/erpwire/data_access.go), with no Go call site or current Go test evidence for this command. The TypeScript read paths were retired with the Next.js cutover. The rest of this section describes the retired application and is the target for a port, not what the Go kernel records today. Commands that log inside the database, such as the emergency chart read in the [break-glass migration](../../../db/migrations/20261115100000_break_glass.sql), still write their own rows when they are called.

The personal-data access log ([DATA_ACCESS_LOG.md](../../DATA_ACCESS_LOG.md), #258) records client and contact detail references when enabled, contact-phone reveals, personal exports, classified assistant reads and attachment text reads. Clinic reads that return authorized health fields write a reveal event under the default sensitive scope. Profile-only reads are logged under the all-views scope. An owner or admin can filter the log by record, actor and date and export the results. Emergency chart reads retain the separate break-glass audit ([HOSPITAL-PROFILE.md](./HOSPITAL-PROFILE.md)).

For a clinic, configure and review the actual read paths:

- Set the scope to **All personal-data views** to include profile-only and detail views. The default covers health reveals, exports and assistant reads.
- Direct database reads bypass application logging. The CRM inbox and telesale desk record an aggregate view, rather than one event for every listed person. Neither is a substitute for individual clinical chart access.
- The contact detail phone is masked until its audited reveal. Broader sensitive-field masking and encryption remain in #257.
- Purpose codes remain optional where callers do not require one. No screen asks for a free-text reason.
- Assign a person to review the log and unusual-volume warnings. Automated tests establish application behavior with fake data, not legal compliance.

## Example consent text (fake, to be rewritten by a lawyer)

> I, [Somsri Example], give explicit consent to [Example Clinic Co., Ltd.] to collect and use my health information (symptoms, diagnosis, treatment) for the purpose of providing my treatment and follow-up appointments. I understand I can withdraw this consent at any time by contacting [privacy@example.com] or [081-234-5678], and that withdrawal may affect the clinic's ability to treat me.
> Consent version: `clinic-treatment-v1` · Date: [2027-05-01]

---

> Fake data only. Never use real patient data in tests, issues or screenshots.
