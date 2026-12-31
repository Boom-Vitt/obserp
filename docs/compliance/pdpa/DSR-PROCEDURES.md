# Data subject request (DSR) procedures

> **TEMPLATE / DRAFT — not legal advice.** Must be reviewed by a qualified Thai lawyer before use. obserp holds no PDPA certification (none exists) and this does not make any deployment compliant.

These procedures are for the **operator** (data controller). When the obserp team is a processor, it forwards any request it receives to the controller (DPA clause 9) and helps carry it out.

> **Inbox status (evidence review 2026-12-02): database only.** The request tables and the `dsr_command` RPC remain ([DSR migration](../../../db/migrations/20261117130000_dsr_requests.sql), [patient registry links](../../../db/migrations/20261118090254_dsr_clinic_patients.sql), [CRM actions](../../../db/migrations/20261118090255_dsr_crm_actions.sql); pgTAP tests for [requests](../../../db/tests/dsr_requests.sql) and [clinic links](../../../db/tests/dsr_clinic.sql)). The **Settings > Data subject requests** screen, the JSON bundle download and the file cleanup ran on the TypeScript server. They were retired with the Next.js cutover ([NEXTJS-RETIREMENT-GATE.md](../../architecture/NEXTJS-RETIREMENT-GATE.md)) and have not been ported to the Go kernel or the embedded UI ([routes](../../../ui/src/router.tsx)); this is a gap. Until they are ported, log and handle requests with the manual steps under [Common steps for every request](#common-steps-for-every-request). The inbox sections below describe the retired screen and the rules the database command enforces.

In the retired screen, owners and admins used **Settings > Data subject requests** to log requests,
record identity checks, find matching records, download a JSON bundle, run erasure,
and record an outcome. This workflow helps operators handle requests. Operators
remain responsible for reviewing matches, retention decisions, external copies,
and the response to the requester.

CRM retention periods, purges, and direct per-person erasure/export exist as database commands; see [RETENTION-ERASURE.md](./RETENTION-ERASURE.md) for category rules, limits and what the shipped product does not expose today.

## Use the request inbox

1. Open **Settings > Data subject requests** as an owner or admin.
2. Select the request type and enter the received date, channel, and subject name.
   Add an exact email, phone, or workspace member ID when available. Name-only
   requests can be logged for investigation. Exports and erasure require a stable
   identifier and a verified identity.
3. Check the due date. The default target is 30 calendar days after receipt.
   Owners and admins can change the default for new requests. Changing the default
   does not move existing deadlines. Overdue requests have a warning badge, and the
   dashboard warns about open requests overdue or due within seven days. Dates use
   the Bangkok calendar. A configurable target is an operational setting, not an
   extension of a statutory deadline.
4. Record the verification method and mark the check verified or failed. The inbox
   stores the verifier and timestamp. It has no identity-document upload field.
   Do not paste ID numbers, credentials, or copies into the method or notes. Delete
   any identity copy collected through a separate channel after verification.
5. Select **Find person** and review the module matches. A shared customer link
   can include company records or other people's information. Check the match
   before giving any data to the requester.
   In a clinic or hospital workspace, patient names are encrypted and are not
   searched. Ask clinic staff to confirm the hospital number (HN) of the verified
   subject, then open **Patient registry records** on the request and link that
   HN. Check the HN before linking: a wrong link discloses another patient's
   record. Unlink it to correct a mistake. Each link and unlink is recorded.
6. For access or portability, select **Download JSON bundle**. The bundle includes
   module rows and attachment or recording metadata. It embeds the pictures of the
   person's expense receipts, newest first, up to 20 MiB; a receipt marked
   `picture_left_out` has one to open in the claim. It embeds no other file bytes,
   and does not extract words from recordings or decrypt historical encrypted payloads. Review
   and supply any relevant original files separately through an authorized channel.
   Keep the downloaded bundle secure and remove it after delivery and the approved
   response-evidence period.
7. For erasure, review the matches and retention reasons, select the confirmation
   checkbox, and select **Erase or anonymise**. Read the returned action report.
   Retry the same request if file cleanup remains pending. Do not report complete
   erasure while pending work or external copies remain.
8. Record the written-response reference and select fulfilled, partly fulfilled,
   or refused. A partial response or refusal requires a nonblank reason. Only a
   refusal can close an unverified request. Closing a request preserves its history.
9. Download refused requests for the ROPA record when needed. The file includes
   request IDs, types, dates, outcomes, and reasons, without copying the subject's
   intake identifiers. Reasons can still contain personal data.

Each mutation, search, export, and erasure records an audit event. The request
history records the actor and action. A failed transactional audit write prevents
the database change. Export data is returned directly rather than saved as another
server-side bundle. Only owners and admins can read request tables or invoke the
commands. The Go kernel has no route for this workflow, and the bundled TypeScript
ERP server that ran the inbox and file actions is retired (see the status note above).

## Review module results

| Module | Action and limits |
| --- | --- |
| CRM | The inbox runs the same person export and erase actions as the customer page (#245) for each matched contact. The bundle's `crm_person` section is that export. Erasure anonymises the contact, clears its channel conversations and writes the CRM erasure audit entry. The request then removes the subject's name, email and phone from free text in shared company records and unlinked conversations, and removes lead submissions. Shared customer records require review. Set CRM retention periods under **Settings > Personal data retention**; see [RETENTION-ERASURE.md](./RETENTION-ERASURE.md). |
| Quotes and invoices | Related documents, items, and snapshots appear in the bundle. Issued invoices and tax snapshots remain unchanged. The report records the reason for keeping financial evidence while the linked contact is anonymised. |
| Vendor contacts | Contact fields and matching free text are removed or anonymised. Financial identity fields remain for retention review. |
| Team and timesheets | Matching workspace membership is listed. Global accounts and profiles remain unchanged because other workspaces may use them. Unbilled matching time can be removed. Billed time remains as financial evidence. |
| Expenses | Claims, lines, and their accounting evidence remain for operator retention review. The bundle also holds each receipt with its picture and what happened to the claim. Erasure deletes the receipt and the history of a draft that nobody has decided. With a claim that waits, was returned, approved or paid they stay. A claimant can delete the picture of such a draft on the claim's page. Deleted pictures remain in older backups until those expire. An employee record ID (`employeeId`) alone leaves claims, receipts and claim history out of both export and erasure, even for a linked account. When expenses are in scope, include the verified workspace member ID (`userId`) or a verified email or phone number matching that account. Review the matches before acting. |
| Leave days and approvers | The bundle holds the person's leave days and approver for each year, and for how many people they approve. Erasure keeps them as employment records. Leave, overtime and benefit requests are not in the bundle; review them on the HR pages. |
| Workflow steps | The bundle lists the steps and cases the person did, was given or cancelled, without other people's accounts or a case number. Erasure keeps them: the history is append-only and holds an account ID, not a name. |
| Attachments and OCR | Metadata and matching OCR fields are listed. Financial evidence and ambiguous shared files require review. Automatic attachment cleanup is limited to files uploaded by the verified subject. Company-context-only files remain for manual review. Read the report for eligible file cleanup and retained-file reasons. |
| Assistant chat and memory | Subject-owned conversations, OCR results, and memory rows are erased. Matching identifiers in other users' text and JSON values are redacted. The report does not prove removal of all contextual identifiers or copies outside the application. |
| Patient registry | Records are included only for an HN linked to the verified request. The bundle reads each linked record through the registry's own audited command, so the person downloading must hold a clinic staff or practitioner role; allergy details need a practitioner. Otherwise the entry is marked withheld with the reason, and a person with the right role must repeat the download. Withdrawn consent or an expired retention period also withholds the record for clinical review. Erasure does not delete registry records: the report lists them as kept under the reviewed clinic retention policy. Decide health-record erasure with clinical and legal review, and withdraw clinic care consent to block access. After that review, an owner or admin with the clinic module's delete action can erase the patient and the linked chart with the person erasure command (kind `patient`), or by erasing the linked customer; a held chart refuses it. Appointments and visit notes are not in the bundle; review them in the clinic module. |
| Telesale | Matching call notes are anonymised. Immutable call provenance remains with a reason. Recording cleanup uses the existing local recording deletion and recovery flow. |

Search uses exact identifiers for structured person fields, equivalent phone
formats, and literal name or email matches in stored text. It cannot establish
that every indirect reference identifies the same
person. Check alternative identifiers, unlinked records, attachments, exports,
processor systems, and backups separately. An erasure retry uses the original
action report so it does not lose file-cleanup work after contact anonymisation.

## Non-CRM retention holds

The **Settings → Personal data retention** screen named here is also retired and not ported; the hold command `set_non_crm_retention_hold` remains in the database ([RETENTION-ERASURE.md](./RETENTION-ERASURE.md)).

Before a scheduled or manual retention run, an owner or admin can hold a saved assistant conversation, a confirmed assistant memory, an AI agent approval record, a project or ticket attachment, an expense receipt, an OCR review page or result, a telesale call note, a former member (by user ID), or an emergency chart (category `clinical_records`, by chart ID) in **Settings → Personal data retention**. This prevents source deletion; a held assistant conversation or memory also causes a DSR erasure touching it to fail transactionally. A hold does not restrict reading or every processing operation, so apply the rest of the restriction-of-use procedure separately.

Place holds before the file has a committed cleanup claim. A claim cannot be cancelled by a later hold or a period change. Attachment cleanup erases native files-root bytes or hosted storage bytes before metadata acknowledgement; failed cleanup remains pending for a later run. Review pending counts before reporting erasure complete. Issued-invoice attachments, all financial parents and original/raster OCR evidence remain for retention review. Retention covers assistant threads, confirmed assistant memories, decided AI agent approval records (at least 90 days), project and ticket attachments, expense receipts of decided claims (at least 3,650 days), OCR review pages and assistant OCR results, telesale call notes and former members, without changing CRM #245 retention. A former member is erased per workspace (devices) and, once no workspace keeps them, as a sign-in identity (two-step factors, passkeys, sessions, profile name); their membership row, payroll and audit history remain, and the membership cannot be reactivated. Telesale call numbers and outcomes are kept as call history and do-not-call evidence under legitimate interest (#756); explain this to the requester. See [retention and erasure](./RETENTION-ERASURE.md).

## Common steps for every request

1. **Log** the request on the day it arrives: request ID (e.g. `DSR-2027-0001`), date received, channel, data subject, type, deadline.
2. **Verify identity** in proportion to the risk. Examples: reply from the e-mail address on file; confirm two facts already held (last invoice number and phone number); for a sensitive or high-impact request, ask for a copy of an ID card with the ID number masked except the last 4 digits, and delete the copy after verification. Never ask for more data than needed. For a request by a representative, check written authority.
3. **Find** the data in every module (see the module list in [ROLES.md](./ROLES.md)), including attachments, OCR text, assistant chat, telesale recordings, exports and backups.
4. **Decide** whether to fulfil, partly fulfil or refuse. Refusals must have a legal reason and **must be recorded** with reasons in the ROPA (section 39(7)).
5. **Respond** in writing without delay and **within 30 days** of receipt (section 30 sets 30 days for access; use the same target for all request types unless a lawyer advises otherwise).
6. **Close** the log entry with what was done and when. Keep the log for [3 years].

## Access requests: deadlines and the two-year record

The PDPC Notification on access to and copies of personal data B.E. 2569 was published in the Royal Gazette on 16 July 2026. Law-firm summaries give its start date as 14 September 2026; counsel should confirm the commencement clause. It applies to access requests under section 30 only, not to erasure or objection.

| Point | Rule in the notification |
| --- | --- |
| Identity check | Verify identity within 15 days of receiving the request, and give the person at least 10 days to correct a defective request (clause 7) |
| Refusal | Enter a refusal in the section 39 record as well (clause 8) |
| Fulfilment | Within 30 days, extendable by 30 (clause 10) |
| Records | Keep the request, the supporting evidence, and the action taken or the refusal for at least 2 years. Electronic records are allowed (clause 12) |

How the product stands against it (evidence review 2026-12-02):

- The request table stores the receipt date, the verification result with who checked and when, the outcome and a history ([DSR migration](../../../db/migrations/20261117130000_dsr_requests.sql)). That covers what clause 12 asks to be kept.
- It tracks one due date, 30 days after receipt. The 15-day identity deadline has no separate date or warning.
- No command deletes a request, and none enforces a two-year floor either. A database administrator can still remove a row.
- The inbox screen is retired (see the status note at the top), so today the record has to be kept in the operator's own log.

Until the inbox is rebuilt with these two points, keep the request log for at least two years outside the product.

## Request types

| Right | Section | What to do | Possible exemptions / limits |
| --- | --- | --- | --- |
| Access and copy; disclosure of how data obtained without consent was acquired | s.30 | Export the person's data from every module; explain sources | Refuse only where permitted by law or court order and access would adversely affect others' rights and freedoms; record the refusal |
| Data portability | s.31 | Give data in a common machine-readable format (JSON/CSV); send to another controller if technically feasible | Applies to data processed on consent or contract (s.24(3)) and other categories set by the Committee; not for public-interest tasks or legal obligations; not if it violates others' rights |
| Objection | s.32 | Stop processing and separate the data; always stop for direct marketing | May refuse for s.24(4)/(5) processing with compelling legitimate grounds, or for legal claims; record the refusal |
| Erasure, destruction or anonymisation | s.33 | Erase or anonymise in every module and tell recipients where relevant | Not where retention is needed for freedom of expression, s.24(1)/(4), s.26(5)(a)/(b), legal claims, or **compliance with a law** (e.g. issued invoices and tax documents must be kept under tax and accounting law: anonymise the contact record instead and keep the document) |
| Restriction of use | s.34 | Flag the record so it is not used, except storage | While checking accuracy (s.36) or an objection; when data should be erased but the subject asks for restriction; when needed for legal claims |
| Rectification | s.35, s.36 | Correct and complete the data | If refused, record the request and reasons (s.36) |
| Withdrawal of consent | s.19 | Stop processing based on consent; update consent record (#253) | Does not affect processing already done; tell the subject of any consequences |
| Complaint | s.73 | Give PDPC contact details | — |

## Erasure checklist (obserp)

- [ ] CRM contact, lead, lead-form submissions, deals notes, channel messages (#245)
- [ ] Telesale recordings and call notes
- [ ] Quotes and invoices: **keep issued documents**; anonymise the linked contact where the law allows
- [ ] Patient registry records (clinic workspaces): kept and reported; decide with clinical and legal review
- [ ] Vendor contact persons
- [ ] Attachments, OCR text, assistant chat threads that mention the person
- [ ] Exports and copies outside obserp (spreadsheets, e-mail)
- [ ] Backups: note that copies expire with the backup rotation; do not restore erased data
- [ ] Recipients and processors told where required (s.33 para 3)
- [ ] Audit trail entry recorded

## Example log entry (fake)

| ID | Received | Subject | Type | ID check | Deadline | Outcome | Closed |
| --- | --- | --- | --- | --- | --- | --- | --- |
| DSR-2027-0001 | 2027-03-01 | Somchai Example (contact C-000123) | Erasure | E-mail on file + phone 081-234-5678 | 2027-03-31 | CRM data anonymised; 2 issued invoices kept under tax law; reason recorded | 2027-03-10 |

---

> Fake data only.
