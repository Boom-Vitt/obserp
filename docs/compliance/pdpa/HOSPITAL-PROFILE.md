# Hospital and health-provider profile (planned)

> **TEMPLATE / DRAFT — not legal advice.** Must be reviewed by a qualified Thai lawyer before use. obserp holds no PDPA certification (none exists) and this does not make any deployment compliant.

> **Status: planned (evidence review 2026-12-02).** The database can store a hospital business-type label and holds the emergency-access tables and commands described below ([break-glass migration](../../../db/migrations/20261115100000_break_glass.sql), [pgTAP test](../../../db/tests/break_glass.sql)). The screens that drove them were TypeScript. They were retired with the Next.js cutover ([NEXTJS-RETIREMENT-GATE.md](../../architecture/NEXTJS-RETIREMENT-GATE.md)) and have not been ported to the Go kernel; this is a gap. The Go kernel has only a read-only chart list at `/api/v2/commercial/clinic/charts` and a front-desk queue at `/api/v2/commercial/clinic` that carries no patient or chart fields ([commercial handler](../../../obserp/internal/modules/commercial/handler.go)). There is no hospital information system and no FHIR API ([FHIR-DATA-SHARING-RISKS.md](./FHIR-DATA-SHARING-RISKS.md)). The `health_records` table stores only the restricted chart needed for that workflow. Whether to offer a hospital tier is an owner decision (#250). Do not store real patient records in obserp until the controls below have been reviewed by a qualified Thai lawyer and the provider's own information-security team.

This profile is for **hospitals and larger health providers** (inpatient care, several departments, laboratories, imaging, pharmacy, research, data exchange with other providers). It builds on the clinic-level [HEALTH-DATA-ADDENDUM.md](./HEALTH-DATA-ADDENDUM.md); everything there also applies here. See also [FHIR-DATA-SHARING-RISKS.md](./FHIR-DATA-SHARING-RISKS.md) and [DATA-CLASSIFICATION-MATRIX.md](./DATA-CLASSIFICATION-MATRIX.md).

All examples are fake (for example "Example Hospital Co., Ltd.", patient "Somsri Example", HN `HN-000001`).

## 1. Health data is sensitive personal data (PDPA section 26)

Health data, disability, genetic data and biometric data are listed in section 26. Collecting them is prohibited **without explicit consent**, unless a section 26 exception applies. Exceptions relevant to health providers include (summarised; a lawyer must confirm which applies to each processing activity):

| Exception | Section | Summary (not the statutory text) | Typical hospital example (fake) |
| --- | --- | --- | --- |
| Vital interests | s.26(1) | Preventing or suppressing a danger to life, body or health where the data subject **cannot give consent** for any reason | Unconscious emergency patient |
| Legal claims | s.26(4) | Necessary to establish, comply with, exercise or defend legal claims | Records kept for a malpractice claim |
| Medical and care purposes | s.26(5)(a) | Necessary for compliance with a law for preventive or occupational medicine, assessing working capacity, medical diagnosis, health or social care, treatment, or managing health or social care systems. Where it is not for compliance with a law, the data must be under the responsibility of a professional with a legal duty of confidentiality, under a contract between the patient and the medical practitioner | Diagnosis and treatment by the hospital's doctors |
| Public health | s.26(5)(b) | Necessary for compliance with a law for public interest in public health (e.g. dangerous contagious diseases, standards of medicines and medical devices) with suitable measures, in particular confidentiality | Reporting a notifiable disease where a law requires it |
| Social protection | s.26(5)(c) | Employment protection, social security, national health security and similar, where necessary to exercise rights or obligations, with suitable measures | Claims under a health-coverage scheme |
| Research and statistics | s.26(5)(d) | Scientific, historical or statistical research or other public interests, only to the extent necessary and with suitable measures as prescribed by the Committee | De-identified outcome research (see section 8) |
| Substantial public interest | s.26(5)(e) | With suitable measures to protect fundamental rights | Rare; lawyer decision |

Rules of thumb (to be confirmed by counsel):

- Do not assume "treatment" covers every use. Marketing, patient-satisfaction surveys sold to third parties, sharing with insurers beyond what a law or contract requires, and AI model training each need their own basis, often **explicit consent**.
- Record the basis per purpose in the [ROPA](./ROPA-TEMPLATE.md) and the consent records (#253).
- Withdrawal of consent stops consent-based processing but does not erase records the hospital must keep by law (s.33 and s.37(3) exceptions, including s.26(5)(a)/(b) purposes).

## 2. Related Thai laws (names only; lawyer review required)

These were checked by name and section against published translations; their application to a specific hospital must be confirmed by counsel.

- **National Health Act B.E. 2550 (2007), section 7**: personal health information is confidential and must not be disclosed in a way that may damage the person, except by the person's own wish or where a specific law requires disclosure.
- **Criminal Code, section 323**: offence for physicians, pharmacists, nurses, midwives and their assistants (among others) who disclose a secret learned through their profession in a manner likely to cause damage.
- Other laws and professional rules on medical facilities, medical records and professional ethics may apply. They are **not** listed here because they were not verified; the lawyer should add them.

## 3. Data protection officer (PDPA section 41)

- A controller or processor whose **core activity** is processing sensitive data under section 26 must designate a DPO (s.41(3)). For a hospital this is very likely; treat it as required unless counsel advises otherwise.
- A public hospital may also fall under s.41(1) (public authority as prescribed by the Committee).
- The DPO's contact must be given to patients and the PDPC Office; the DPO must be supported and must be able to report to the chief executive (s.41, s.42). See [DPO-GUIDANCE.md](./DPO-GUIDANCE.md).

## 4. Breach notification (PDPA section 37(4))

- Notify the PDPC Office without delay and, where feasible, within **72 hours** of becoming aware, unless the breach is unlikely to result in a risk to rights and freedoms.
- If the breach is likely to result in a **high risk**, also notify affected patients and the remedial measures without delay. For health data, start from the assumption that the risk is high and document why if you conclude otherwise.
- Use the [BREACH-RUNBOOK.md](./BREACH-RUNBOOK.md) and the breach register (#255). Prepare patient-notice wording in advance (fake example below).

> Example patient notice (fake): "On [2027-06-01] we found that a report containing your name, hospital number and appointment dates was sent to the wrong e-mail address. It did not include diagnosis or treatment details. The recipient has confirmed deletion. Please contact our DPO at dpo@example.com or 02-000-0000 if you have questions."

## 5. Retention of medical records

- Retain medical records **per applicable medical-records rules; confirm with counsel**. The Medical Facilities Act B.E. 2541 requires a facility to keep patient records in a verifiable condition for at least five years from the date they were made. We verified that wording on 2026-12-02 but not its section number, so counsel must confirm the citation and any longer period that applies. Other statutory periods are in [RETENTION-ERASURE.md](./RETENTION-ERASURE.md#statutory-retention-overrides-erasure).
- Define a retention schedule per record type (fake example structure below), apply legal holds, and erase or anonymise when the period ends (s.37(3); product support planned in #256).

| Record type | Retention (placeholder) | Trigger | Basis to confirm |
| --- | --- | --- | --- |
| Outpatient medical record | [per applicable rules] | Last visit | Counsel |
| Inpatient record and discharge summary | [per applicable rules] | Discharge | Counsel |
| Imaging and lab results | [per applicable rules] | Result date | Counsel |
| Billing and tax documents | Per tax and accounting law | Document date | Accountant |
| Access logs for health records | [e.g. 2 years — example only] | Log date | Security policy |
| Break-glass records | [e.g. 2 years — example only] | Event date | Security policy |

## 6. Role-based access and minimum necessary

- Access by **role and care relationship**: the treating team sees the full record; other clinicians see it only when involved; billing sees billing fields; sales/CRM/telesale roles never see clinical fields (industry profile #260).
- **Minimum necessary**: each screen, export, report and API scope returns only the fields needed for its purpose. Clinical notes are not copied into CRM notes, assistant chats or e-mail.
- Sensitive fields (diagnosis, medication, HIV status, mental health, genetic results, national ID) are encrypted at field level and masked by default (#257).
- Every read of a health record is logged (#258); security events such as role changes are logged (#243).
- Quarterly access reviews per department; leavers removed on their last day.

## 7. Break-glass (emergency) access

The workflow for a clinician who is not on the care team and needs one chart in an emergency was built as the **Emergency records** screen (`/records`): a restricted chart and a review queue. That screen is retired and not ported (see the status note at the top), so no shipped screen can request, grant or review emergency access today. The rules below are the ones the database commands (`grant_break_glass`, `read_health_record`, `review_break_glass`, `break_glass_summary`) enforce. It is not a hospital information system, and it is not a PDPA certification.

The workflow stays off until the workspace business type is Clinic or Hospital, or the owner turns the manual switch on. Only a member with the **practitioner** role can request access. Owners and admins review the queue; holding that role does not let them read the chart.

1. The practitioner enters the hospital number (the reference form is `HN-000001`), a reason code, a free-text reason, their department, and an optional encounter reference. A grant cannot be saved without the reason.
2. Access lasts for the configured window (default 4 hours; the owner can set 15 minutes to 12 hours) and only that chart. A second open grant for the same practitioner and chart is refused. When the window ends, further reads are denied.
3. The grant writes one security event. Each time the chart is opened during the grant, one access-log row is written with the actor, chart reference, reason code, grant and time. The free-text reason stays on the grant for the reviewer. It is not copied into the security event.
4. Owners and admins see unreviewed grants in the review queue, with an overdue mark after the configured period (default 24 hours). The decision is justified or not justified, with a note. Decisions are append-only. A practitioner cannot review their own grant.
5. The monthly summary counts grants by the practitioner's department and by the latest decision. It has no patient name, hospital number or chart text.

Standing care-team access is assigned by an owner or admin and does not use this queue. A clerk role cannot grant access and cannot be placed on the care team. Example only: practitioner "Example Doctor 01" requests `HN-000001` for "Somsri Example"; "Example Clerk 01" cannot.

The privacy vault, CRM and other modules are unchanged. A qualified Thai lawyer and the provider's security team still have to confirm the basis for each emergency and how misuse is handled. Broader read logging of other personal data remains #258. The wider security-event catalogue remains #243; this workflow writes its own append-only security events.

## 8. De-identification for research and analytics

- Prefer **anonymised** data. The PDPA defines personal data as information that enables identification of a person directly or indirectly (s.6), so data that truly cannot identify anyone is generally outside that definition (confirm with counsel; the PDPC may issue anonymisation rules under s.33). If the data can still be linked back (pseudonymised), it remains personal data and section 26 still applies.
- Note: the s.6 definition excludes information of deceased persons in particular, but medical confidentiality duties (section 2 above) may still apply; confirm with counsel.
- Remove direct identifiers (name, national ID, HN, phone, address, e-mail, photos), generalise quasi-identifiers (exact birth date → year or age band; postcode → province; admission date → month), suppress small cells (e.g. counts below 5 — example threshold), and review free-text notes and images (DICOM headers) separately.
- Keep the re-identification key (if any) separately, with restricted access.
- Research use needs its own basis (s.26(5)(d) with the suitable measures the Committee prescribes, or explicit consent) and the provider's ethics approval process.
- Assess re-identification risk before every release; record the assessment.
- A research export for CRM clients and contacts was designed (#355) and its database objects remain, but the TypeScript export was retired with the Next.js cutover and has not been ported to the Go kernel; this is a gap ([RESEARCH-EXPORT.md](./RESEARCH-EXPORT.md)). In that design the owner, or a role the owner has approved, exports from Settings → Research export. The export drops direct identifiers, pseudonymises record keys with a keyed hash whose key stays on the server, generalises dates, excludes free text, suppresses small groups, and labels the file as still personal data. It does not decide that a dataset is anonymous, and it does not export a hospital clinical record. No hospital table exists.

## 9. Data sharing and interoperability

Exchanging records with other providers, labs, insurers or apps (for example via FHIR R4 APIs) is covered in [FHIR-DATA-SHARING-RISKS.md](./FHIR-DATA-SHARING-RISKS.md). Transfers to servers or cloud services outside Thailand follow sections 28–29 ([CROSS-BORDER-TRANSFERS.md](./CROSS-BORDER-TRANSFERS.md)). A hospital that uses Google Workspace keeps health data out of it ([rule](./CROSS-BORDER-TRANSFERS.md#google-workspace-no-health-data)).

Where the hospital already runs a hospital information system and uses obserp for the back office only, the clinical record stays in that system and the clinic records module is left unused. That boundary, and how it is fixed at installation, is in the [non-SaMD boundary statement](../HOSPITAL-STANDARDS-CROSSWALK.md#non-samd-boundary-statement).

## 10. Checklist before any hospital pilot

- [ ] DPO appointed and published
- [ ] ROPA entries per department and purpose, with section 26 basis
- [ ] Consent records live (#253) and explicit-consent texts reviewed by counsel
- [ ] Field encryption and masking (#257), access logging (#258), security event logging (#243), encrypted backups (#244)
- [ ] Break-glass is enabled for this workspace (clinic or hospital profile, or the owner switch) and the privacy officer reviews the queue (#353); the emergency-access screens must be ported to the Go kernel first
- [ ] Retention schedule confirmed by counsel; auto-deletion configured (#256)
- [ ] Breach runbook rehearsed with a fake scenario; register live (#255)
- [ ] DSR procedures adapted for patients (#254)
- [ ] Hospital industry profile selected (#260)
- [ ] Research export permission and the re-identification check before each release, if research is in scope (#355)
- [ ] Third-party apps and API clients registered with scope allow-lists (#358)
- [ ] Interop risks in FHIR-DATA-SHARING-RISKS.md assessed and accepted by the owner
- [ ] Access-request log kept for at least two years, with the 15-day identity deadline tracked ([DSR procedures](./DSR-PROCEDURES.md#access-requests-deadlines-and-the-two-year-record))
- [ ] Google Workspace data-loss-prevention rules block health data, and staff are told the rule ([rule](./CROSS-BORDER-TRANSFERS.md#google-workspace-no-health-data))

---

> Fake data only. Never use real patient data in tests, issues or screenshots.
