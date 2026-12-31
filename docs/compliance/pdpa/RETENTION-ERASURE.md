# Personal data retention and erasure

> **Not legal advice.** This tooling supports an operator's retention schedule and rights-request procedure. It does not decide what the law requires for your business, and using it does not make a deployment compliant. A qualified Thai lawyer must confirm retention periods and each refusal or partial erasure.

> **Status (evidence review 2026-12-02): database only.** The retention, purge, erase and export commands described here remain in the database (`set_personal_data_retention`, `run_personal_data_retention`, `purge_personal_data`, `erase_person`, `export_person`, `set_non_crm_retention_hold`; the migrations' pgTAP tests are listed under [Tests](#tests)). The settings page, the customer-page buttons, the HTTP API, the scheduled route and the file-byte cleanup ran on the TypeScript server. They were retired with the Next.js cutover ([NEXTJS-RETIREMENT-GATE.md](../../architecture/NEXTJS-RETIREMENT-GATE.md)) and have not been ported to the Go kernel or the embedded UI ([routes](../../../ui/src/router.tsx)); this is a gap. Nothing in the Go kernel or the UI calls these commands, so the shipped product runs no retention purge, person erasure or person export today. The sections below describe the retired screens and the rules the database commands enforce.

Through those commands, owners and admins can set retention periods for CRM personal data and for personal data outside CRM (assistant threads, confirmed assistant memories, AI agent approval records, attachments, expense receipts, OCR artefacts, telesale call notes and former members), preview and run a purge, erase one person, and export one person's data. Members cannot use any of these actions. Use fake data to evaluate it.

## Retention periods

The retired screen was **Settings → Personal data retention** (`/settings/personal-data`), in Thai or English. Each category has its own period in days (1 to 36,500). An empty field means no limit, and that category is never purged. There are no default periods.

| Category | What is selected | Clock starts | Action |
| --- | --- | --- | --- |
| Leads | Customer records whose deals are all in the lead or lost stage and that have no sales document | Last change to the customer record, its deals or its contacts | Anonymise the customer record and everything under it |
| Lead-form submissions | Rows in the submission log | Submission time | Delete the row (it holds a hashed network address) |
| Contacts without transactions | Contacts of a customer record that has no deal and no sales document | Last change to the contact or the customer record | Anonymise the contact; the company record stays |
| Channel messages | Messages in the CRM inbox | Message time | Clear the message text; the row and its time stay |
| Assistant chat threads | Saved `agent_conversations` without a hold | Last thread update | Delete the thread and its associated memory proposals |
| Confirmed assistant memories | `agent_memories` without a hold | Last change (confirmation or edit) | Delete the memory and its confirmed proposal (same ID, same text) |
| AI agent approval records | `agent_approvals` that are **approved or rejected**, without a hold. Minimum period 90 days. Pending proposals and approved OCR accounting drafts are never selected | Decision time | Delete the record |
| Project attachments | `record_attachments` with a project parent, without a hold or OCR link | Upload time | Claim deletion, erase stored bytes, then remove metadata |
| Ticket attachments | `ticket_attachments` without a hold | Upload time | Claim deletion, erase stored bytes (`ticket-attachments` bucket or native files root), then remove metadata |
| Expense receipts | `record_attachments` of an expense claim that is **paid or rejected**, without a hold or OCR link. Minimum period 3,650 days | Both the upload and the claim's payment or decision must be older than the period | Claim deletion, erase stored bytes, then remove metadata |
| OCR review pages and results | Unconfirmed `ocr_review_queue` pages and saved assistant `agent_ocr_results`, without a hold | Creation time | Review page: mark discarded (the claim), erase its two pending files, then remove the row. Assistant result: delete the row |
| Telesale call notes | Non-empty `notes` on `telesale_calls`, without a hold | Call start time | Clear the note. The number, outcome, consent and disposition stay (call provenance and do-not-call evidence) |
| Former team members | Deactivated memberships, without a hold, not already erased since their last deactivation | Deactivation time | In this workspace: delete their mobile app devices, telesale devices and push registrations, and mark the membership erased. When no workspace still has the person as active, held or not yet erased: delete their two-step factors (with challenges and recovery codes), passkeys, one-time sign-in tokens, sessions and remembered devices, and clear the profile name and picture link |
| Legacy migration evidence | Legacy rows kept by data migration batches, customer migration batches and Data Factory runs. Minimum period 1,825 days (five years) | The batch's last state change; a Data Factory run's undo or creation | An approved batch never imported is deleted; a reverted batch keeps its summary; an imported batch keeps its rows until the migration cutover is signed, then keeps its summary and source keys ([customer migration guide](../../customer-migration.md#retention)) |

Every non-CRM period defaults to **off** (empty), like the existing categories. The expense floor is a conservative product choice so that receipts outlive the accounting retention periods an operator is likely to face; it is not a legal determination. The approval floor matches the AI tool-call log: both are accountability records. The migration evidence floor is the five-year accounting record period (owner decision on #790); a table constraint also refuses a shorter period, and it is not a legal determination either. It also keeps the current month's agent budget reservations intact. An approved OCR accounting draft stays as the provenance of the cost or journal entry it created. Timesheets store no attachments, so there is no timesheet file category. Drive files, team chat and meeting data are not covered.

**Former members.** The membership row stays, so payroll, commissions, leave, audit entries and other history keep the user ID. Nothing is deleted from the sign-in user record itself. After erasure the membership **cannot be reactivated**: reactivating would let a person whose two-step factors were removed sign in with a password only. The person keeps any active membership in another workspace; their sign-in identity is then left as it is. Owners are never deactivated, so they are never selected.

**Telesale recordings** keep their own `retention_days` setting on the telesale screen; the call-note period does not change it.

**The processing record** (Settings → Record of processing) lists every configured period: in the retention column of the matching activity and in its own table.

"Sales document" means any quote, invoice, subscription, payment or payment claim for that customer, including drafts. The rule is broad on purpose: a customer with any such document is never purged by retention.

## Preview and run

**Preview (dry run)** reports how many records are due in each category and changes nothing. It writes no audit entry. **Run now** is enabled only after a preview. A run processes up to 500 records per category. Run it again if the report shows the limit was reached.

The scheduled path was `POST /api/cron/personal-data` on the retired TypeScript server, with the `X-Cron-Secret` header. It processed every workspace that had at least one period, up to 200 records per category per workspace, and `?dry_run=1` returned the report without changes. The Go kernel registers no `/api/cron/` route ([kernel routes](../../../obserp/cmd/obserpd/main.go)), although the bundle scheduler still lists the path ([cron.go](../../../obserp/internal/bundle/cron.go)), and the migrations schedule no database job. Scheduled purges therefore do not run today; this is a gap.

## Non-CRM holds and file cleanup

The same settings page offers **Retention holds** for a record ID in each non-CRM category; a former member is held by user ID. An owner or admin can place or release a hold. The retired API accepted `retention_hold` (the database command is `set_non_crm_retention_hold`) with `category` (`assistant_threads`, `assistant_memories`, `assistant_approvals`, `project_attachments`, `expense_attachments`, `ticket_attachments`, `ocr_artifacts`, `telesale_call_notes` or `former_members`), `id` and boolean `hold`; workspace scope comes from the verified session. Holds stop scheduled deletion and direct deletion of the held source row. They do not restrict ordinary reads or fulfil every restriction-of-use procedure. A DSR erasure that encounters a held conversation or memory is refused transactionally; resolve the hold with the authorized reviewer before retrying.

Place holds **before** a retention run. A committed attachment cleanup claim is the irreversible deletion decision. Adding a hold after that decision returns a conflict; changing or clearing the period cannot cancel existing claims. Claimed attachment metadata is frozen and new OCR references are refused.

Dry runs count due records in every category, expired held records, retained accounting attachments and existing pending claims, without claiming or erasing files. Financial-parent attachments (including every issued invoice attachment) and both original and raster OCR evidence are kept regardless of age; the only exception is a receipt claimed by the expense-receipt period. Their report reason is financial/accounting evidence requiring retention review; this is a conservative exclusion, not a legal period determined by the software. CRM attachments are excluded from this slice.

Real runs retain attachment metadata in a durable server-only queue (record attachments and ticket attachments each have one; a discarded OCR review page is its own claim) until byte deletion succeeds. Native installs erase the UUID object under the configured files root using the existing guarded file store. Other installs use the storage API. OCR review pages exist only on native installs. Only then does a service-only acknowledgement delete metadata. A storage or acknowledgement failure returns an unavailable response; a later run safely retries the persisted claim, even if the period was cleared. A run drains up to 200 files; a nonzero pending count is incomplete cleanup, and the page asks for another run. Concurrent acknowledgements are idempotent. Database acknowledgements trust the application server for native filesystem success and reject hosted acknowledgements while a storage object still exists.

`project_attachments`, `ticket_attachments` and `expense_attachments` report newly claimed files, `completed_attachments` reports byte cleanup acknowledged in this request, and `pending_attachments` reports the remaining queue. These counts are distinct; queuing is not reported as successful erasure.

## Erase one person

On a customer page, **Erase personal data** erases the customer record and everyone under it. The icon on a contact row erases that one contact. Both ask for confirmation and cannot be undone.

| Record | What happens |
| --- | --- |
| Contact | Name becomes "Erased person"; e-mail, phone and role are cleared |
| CRM inbox conversations linked to the contact | Message text cleared; display name, e-mail, phone and channel user keys cleared; staff notes on the conversation deleted; title replaced |
| Open telesale queue entries for the contact | Deleted |
| Customer record | Notes cleared; portal link disabled. Without sales documents the name, tax ID, billing address and branch are cleared too |
| Deals of the customer | Title becomes "Erased lead"; notes cleared |
| Notes and activities on the customer and its deals | Notes deleted; activity text cleared |
| Lead-form submissions of the customer | Deleted |
| Legacy migration rows of the customer | Replaced with an erased marker; the import snapshot too |
| Imported chat exports (Data Factory) | Every message whose text contains the customer's name, or a contact's or inbox identity's name, e-mail or phone (three characters or more, ignoring case; phones also by digits), keeps only its row number and source key (#796). Importing the same export again does not bring it back |

**What is kept.** Issued invoices, their frozen snapshots, quotes, receipts, credit notes and journal entries are not changed. When a customer has any sales document, its name, tax ID, billing address and branch label are kept, because they appear on tax documents. The result tells the user that accounting documents were kept.

## Export one person's data

**Export data (JSON)** and **Export data (CSV)** on the customer page download the customer record, contacts, deals, activities, notes, inbox identities and messages, and a list of invoices. The JSON file holds each section as a list. The CSV file has one row per field: `section, record_id, field, value`. Message history is limited to the newest 5,000 messages. The API also accepts a single contact; that export leaves out the customer record.

## Audit trail

Every action writes to `audit_log` with entity `privacy_personal_data`:

| Action | Recorded |
| --- | --- |
| `retention_updated` | Actor, time, category, days |
| `retention_purged` | Actor (empty for the scheduler), time, count per category |
| `non_crm_retention_run` | Each real workspace pass, including zero-work passes; counts only |
| `retention_attachment_erased` | One entry per acknowledged file deletion, keyed by category (`project_attachments`, `expense_attachments`, `ticket_attachments`, `ocr_artifacts`) with count 1 |
| `update` on entity `telesale_call` | Written by the existing telesale trigger for each call whose note retention cleared |
| `retention_hold_updated` | Hold state as a count, without the source ID or content |
| `erased` | Actor, time, record ID, kind, record count, whether accounting documents were kept |
| `exported` | Actor, time, record ID, kind, contact and message counts |

The entries never hold a name, e-mail, phone number, note or message. A signed-in session cannot insert entries with this entity.

## Statutory retention overrides erasure

PDPA section 33 gives a right to erasure. Its second paragraph removes that right where the data must be kept for freedom of expression, for the purposes in section 24(1) or (4) or section 26(5)(a) or (b), for legal claims, or to comply with the law. Section 26(5)(c), which covers employment protection and social security, is not in that list, so staff records rely on "to comply with the law".

Periods that commonly bind a hospital back office. The list is not complete, and counsel must confirm each one:

| Record | Minimum period | Source |
| --- | --- | --- |
| Accounts and supporting documents | 5 years from the closing date; the Director-General may extend it to 7 | Accounting Act B.E. 2543, section 14 |
| VAT reports and tax invoices | 5 years, extendable to 7. An e-Tax Invoice is kept in electronic form. | Revenue Code, section 87/3 |
| Patient records of a medical facility | At least 5 years from the date made, in a verifiable condition | Medical Facilities Act B.E. 2541. We verified the wording, not the section number. |
| Computer traffic data | At least 90 days, up to 2 years in total on an official's order | Computer Crime Act B.E. 2550, section 26, and the traffic-data notification B.E. 2564 |
| Access-request records | At least 2 years | PDPC notification B.E. 2569, clause 12 ([DSR procedures](./DSR-PROCEDURES.md#access-requests-deadlines-and-the-two-year-record)) |

How the product behaves:

- An issued invoice cannot be deleted while its workspace exists, and an issued snapshot is never overwritten ([retention guard](../../../db/migrations/20261014124000_issued_document_retention.sql)). Erasing a person leaves issued invoices and tax snapshots unchanged and reports the reason.
- The product does not know the periods above. Retention periods are set per workspace with no defaults, and nothing stops a period shorter than a statutory minimum from being entered for a personal-data category.
- When erasure is refused or limited for one of these reasons, record the reason and the legal basis in the request log, as section 39 requires for a refusal.

## Limits

- **Backups are not changed.** A database backup taken before an erasure still holds the data. Restoring it brings the data back; run the erasure again after a restore. Follow your backup rotation for the final removal.
- **Earlier exports are not changed.** CSV or JSON exports, research exports, printed documents, e-mails and files copied to other systems keep what they held.
- **Earlier audit entries are not rewritten.** The audit log is append-only. Entries written before the erasure can hold a customer or deal name in their summary.
- **Encrypted inbox raw events follow their own expiry.** Original webhook payloads in `inbox_raw_events` remain until their short retention period expires and the inbox purge removes them. Erasing a contact does not rewrite those encrypted payloads.
- **Telesale call logs and recordings are not changed by an erasure.** A call log keeps the dialled number and outcome, also after the call-note period clears its note. This is the owner's decision on #756 (2026-11-18): numbers and outcomes are kept under legitimate interest (PDPA s.24(5)) as call history and do-not-call evidence, so an objection to direct marketing (s.32(2)) keeps being honoured. See [ROPA row 2a](./ROPA-TEMPLATE.md#retention-outside-crm). Recordings follow the telesale `retention_days` setting. Handle recordings by hand for an erasure request, and tell the requester why the call log remains.
- **Other modules are out of scope:** employee and payroll records, meetings, team chat, drive, privacy-vault data, and attachments of quotes, invoices, subscriptions, purchase orders, vendors, clients and deals.
- **No profile picture files are stored.** obserp has no picture upload and no storage bucket for pictures; `profiles.avatar_url` is a free-text link. Former-member erasure clears that link. A picture it pointed to on another site is not contacted. Sign-in provider metadata in the sign-in user record is not changed.
- **Third parties are not contacted.** Messages already held by a chat platform, e-mail provider or payment provider stay there.
- **Free text elsewhere is not searched.** A person's name typed into an unrelated record stays.
- The Go kernel does not run these actions and has no route for them (see the status note at the top).

## Tests

- Database: [`db/tests/personal_data_retention.sql`](../../../db/tests/personal_data_retention.sql) (pgTAP, fake people only).
- Non-CRM database: [`db/tests/non_crm_retention.sql`](../../../db/tests/non_crm_retention.sql), [`db/tests/non_crm_retention_completion.sql`](../../../db/tests/non_crm_retention_completion.sql) and [`db/tests/assistant_record_retention.sql`](../../../db/tests/assistant_record_retention.sql) (pgTAP: defaults off, dry run changes nothing, only due unheld records in the category and workspace are touched, byte cleanup, audit).
- SyncMesh CryptoErase and lease expiry: [`obserp/internal/syncmesh/syncmesh_test.go`](../../../obserp/internal/syncmesh/syncmesh_test.go) (`go test`).
- Migration & security audit: [`db/audit/static-security.test.mjs`](../../../db/audit/static-security.test.mjs) (`node --test`).
