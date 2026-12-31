# Record of processing activities — ROPA (template)

> **TEMPLATE / DRAFT — not legal advice.** Must be reviewed by a qualified Thai lawyer before use. obserp holds no PDPA certification (none exists) and this does not make any deployment compliant.

A data controller must keep records that let data subjects and the PDPC Office check its processing (PDPA section 39). A processor keeps its own records of processing done for controllers (section 40(3)). Small organisations may be exempted from some items under rules set by the Committee, but not when processing is likely to be high risk, is not occasional, or involves sensitive data (section 39, last paragraph). A lawyer must confirm whether the exemption applies.

> **Generator status (evidence review 2026-12-02): database only.** `ropa_versions` and the `ropa_command` RPC remain ([ROPA migration](../../../db/migrations/20261117140159_ropa.sql), [retention periods migration](../../../db/migrations/20261202040100_ropa_retention_periods.sql), [pgTAP test](../../../db/tests/ropa.sql)). The **Settings → Record of processing** screen and its Markdown and CSV exports were TypeScript. They were retired with the Next.js cutover ([NEXTJS-RETIREMENT-GATE.md](../../architecture/NEXTJS-RETIREMENT-GATE.md)) and have not been ported to the Go kernel or the embedded UI; this is a gap. Until they are ported, fill in this template by hand. The next paragraph describes the retired screen.

**Settings → Record of processing** (owner and admin) pre-fills a draft of this record from the modules the workspace has enabled (#259). A module counts as enabled when a role held by at least one member grants it. Purpose, lawful basis, recipients, transfers and security measures are editable and saved as numbered versions. The draft exports as Markdown and CSV, and prints to PDF from the browser. Every export carries the "not legal advice" banner. Refused and partly fulfilled DSR requests are included from this workspace’s inbox, without copying subject fields. Periods set in **Settings → Personal data retention** appear in the (4) Retention column of the matching activity and in their own table.

## Controller details (section 39(3))

| Field | Value (fake) |
| --- | --- |
| Controller | Example Co., Ltd. |
| Address | 99 Example Road, Bangkok 10000 |
| Contact | privacy@example.com · 02-000-0000 |
| DPO | [Name / not appointed — see DPO-GUIDANCE.md] |
| Representative in Thailand (only for a foreign controller, s.37(5)) | n/a |
| Record version / date | v0.1 / 2027-01-01 |

## Processing activities (fake example rows)

Columns follow section 39(1)–(8).

| # | Activity (obserp module) | (1) Personal data collected | Data subjects | (2) Purpose | Lawful basis | (4) Retention | Recipients / processors | Transfer abroad | (5) Who may access and how | (6) Use or disclosure without consent (s.27 para 3) | (8) Security measures |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 1 | CRM leads and lead forms | Name, phone, e-mail, enquiry | Prospects | Respond to enquiries | s.24(3) | 12 months after last contact (#245) | Hosting provider | No | Sales role via RLS | None | RLS, MFA for admins, audit log |
| 2 | Telesale call recordings and notes | Voice, free-text notes | Callers | Quality and training | [s.19 consent / s.24(5) — confirm] | Recordings: 90 days (`retention_days`). Call notes: off by default; optional `telesale_call_notes` days from call time clear the note | None | No | Telesale and owner roles | None | Private local files, role check |
| 2a | Telesale call log | Dialled number, call time, outcome, consent and disposition | People called | Call history and evidence that objections and do-not-call requests are honoured | s.24(5) legitimate interest; supports the s.32(2) objection to direct marketing [lawyer to confirm] | No automatic period: kept as long as the workspace keeps its telesale history (owner decision #756). Not removed by the note period or a contact erasure | None | No | Telesale and owner roles | None | Role check, RLS |
| 3 | Quotes and invoices | Name, address, tax ID | Customers | Sales and tax documents | s.24(3), s.24(6) | Per tax law | Accounting firm, Revenue Department | No | Finance role | Disclosure to tax authority (s.24(6)) | Issued documents locked from deletion |
| 4 | Purchasing / vendors | Contact person name, phone, e-mail | Supplier staff | Purchasing | s.24(5) | Contract + [2] years | None | No | Purchasing role | None | RLS |
| 5 | Team members, devices, MFA | Name, e-mail, role, device metadata, MFA factor | Staff | Account access and security | s.24(3), s.24(5) | Employment + [1] year. Off by default; optional `former_members` days from deactivation erase workspace devices, then two-step factors, passkeys, sessions and profile name once no workspace keeps the person (#256) | Hosting provider | No | Owner / admin | None | MFA, operator allowlist |
| 6 | Timesheets and expenses (with attachments, OCR) | Name, hours, receipts, scanned documents | Staff | Payroll, billing, reimbursement | s.24(3), s.24(6) | Per accounting law. Receipts: off by default; optional `expense_attachments` days (minimum 3,650) for paid or rejected claims, OCR evidence kept. Unconfirmed OCR review pages and assistant OCR results: optional `ocr_artifacts` days. Timesheets hold no attachments | Accounting firm | No | Manager, finance role | None | Private attachments, local OCR |
| 7 | Assistant chat | Prompts that may contain any of the above | Staff, customers mentioned | Internal assistance | s.24(5) | Off by default; owner/admin may set days for assistant threads (from last update), confirmed memories (from last change) and approval records (from the decision, at least 90 days; pending proposals and approved OCR accounting drafts stay); held records stay (#256) | None (local model) | No | Author | None | Local inference only |
| 8 | Research / analytics export | Pseudonymised client or contact fields after direct identifiers are removed | Customers and contacts | Research and statistics | [s.26(5)(d) or explicit consent — confirm] | Encrypted file expires after 1–30 days | The recipient named in the operator's own record | Confirm before release | Owner and roles the owner approves; each export is logged | None in the product | Keyed pseudonym, small-group suppression, encrypted file |

## Retention outside CRM

**Telesale call log (#756, 2026-11-18).** The owner chose to keep dialled numbers and call outcomes without an automatic period, on the legitimate-interest basis in row 2a. The log is the call history, and the only reliable way to show that a person who objected or asked not to be called is not called again. Deleting it would remove the suppression evidence. The note period still clears free-text notes, which may hold anything the caller said; recordings keep their own `retention_days`. Each operator should record a legitimate-interest assessment for this row and, when it refuses or partly fulfils an erasure request because of the log, list it under section 39(7) below.

Each non-CRM category in **Settings → Personal data retention** is off until an owner or admin sets its days: assistant threads, confirmed assistant memories, AI agent approval records (at least 90 days), project attachments, ticket attachments, expense receipts (at least 3,650 days), OCR review pages and results, telesale call notes and former members. Held records, issued and financial documents and confirmed OCR evidence are kept. Queued file cleanup remains pending until stored bytes and metadata are both removed. The generated draft shows the configured periods in the (4) Retention column; review them there, because the software does not choose legal periods. Drive files and team chat still need their own retention review. See [retention and erasure](./RETENTION-ERASURE.md#retention-periods).

## Research exports

The retired ROPA generator (#259) listed confirmed research exports when the workspace had any. `research_export_command(org, 'ropa')` returns one entry per confirmed or expired export (who, when, purpose, module, date range, row count, and field treatments) and returns an empty list when none exist ([research export migration](../../../db/migrations/20261114190000_research_export.sql)). Pending previews are not activities. The TypeScript function that added those entries beside processor metadata was retired with the Next.js cutover and has not been ported to the Go kernel; this is a gap, and the research export itself cannot be produced today ([RESEARCH-EXPORT.md](./RESEARCH-EXPORT.md)). The entry says the output is still personal data. It does not copy the file or the pseudonym key.

## Refused requests and objections (section 39(7))

| Date | Request type | Section | Reason for refusal | Recorded by |
| --- | --- | --- | --- | --- |
| 2027-02-01 | Erasure of invoice data | s.33 | Must keep under tax law | Example DPO |

## Review

Review this record at least [every 12 months] and whenever a module, purpose or processor changes.

---

> Fake data only.
