# Customer migration toolkit

Part of #216. The first slice migrates customer master data on the ERP server; the
second and third (below) add the chart of accounts, vendors, products, opening
balances, open AR/AP, stock on hand, reconciliation, cutover and retention. None
creates contacts.

## Operator flow

1. Open **Import → Customer migration toolkit** as an owner/admin with import access and the required session assurance.
2. Choose a stable source name for one legacy dataset. Each row needs a stable source customer key. Reuse that source name and key across later files. Do not use customer names as identities.
3. Upload CSV or XLSX, at most 1 MB and 1,000 customer rows. Select columns for source key and customer name, and optionally tax ID and billing address. A tax ID must have 13 digits. Header suggestions are deterministic exact matches with confidence and a reason; they do not call an AI model.
4. Review every mapping. Saved approved batch profiles can be reused when header names and order match.
5. Select **Dry run**. The database validates every row and exercises the actual customer inserts and triggers inside a subtransaction that always rolls back. It reports source row errors, duplicate source identities, current customer count and projected count. Invalid input saves nothing.
6. Confirm the mapping review checkbox and select **Approve batch**. Approval repeats server validation and saves the immutable rows, source digest, mapping profile, actor and timestamp. It creates no ERP customer.
7. Select **Import approved batch**. One database transaction imports the batch. A failure leaves no partial customers or source tracking. Retrying returns zero inserted rows. Overlapping files with the same source keys and values skip existing customers; changed source values or edited/missing destinations are rejected rather than overwritten.
8. Select **Reconcile** to compare source rows with the actual customer name, tax ID and billing address. Differences include the expected/actual fields, source key, row and destination ID. Counts are customer counts, not monetary balances. The report can be rerun during a manual parallel run.
9. Before using the imported customers downstream, **Rollback batch** removes only unchanged, unused customers created by that batch. Later edits, foreign-key dependents, notes, attachments, customer knowledge links, or another imported batch using the same source keys prevent rollback. An overlap-only batch removes zero customers. Reverted approvals cannot be replayed; a fresh source version/profile must be approved to import again.

The approved/imported/reverted timestamps and actors remain in batch history.
The existing audit log records each lifecycle transition once. Approved batches
are immutable through the application and API roles have no direct write grants.
Normal ERP customer edits are still permitted, but block rollback. The rollback
command briefly locks polymorphic link and attachment tables to prevent a new
link racing its dependency checks. No scheduled imports or background jobs run.

Source rows and rollback snapshots can contain personal information. They stay
in the self-hosted database and its backups, are owner/admin-only, and retain
the full approved batch history until the **Legacy migration evidence** period in
Settings → Personal data retention removes them (see below). Erasing a customer
also replaces its legacy row and import snapshot with an erased marker. No upload
is sent to an AI provider or another external service.

## Fake-data verification

- `lib/import/fixtures/customer-migration.csv` and `.xlsx` contain the same fictional customers.
- `customer-migration-broken.csv` includes an intentionally missing name and invalid tax ID.
- `pnpm exec vitest run lib/import/migration.test.ts lib/import/rows.test.ts` checks parsing, mapping, validation and source identities.
- `db/tests/customer_migration.sql` checks transactional preview, approval, import/retry, overlapping batches, reconciliation, access boundaries and guarded rollback.
- `e2e/customer-migration.spec.ts` exercises the real approval UI and database. It runs in the isolated core-flows CI job, which also runs the SQL test and migration replay.

Do not use a real install for these checks. Database/browser checks require the
isolated CI stack when local containers are prohibited.

## Accounts, vendors, products and opening balances

**Import → Chart of accounts, vendors, products, opening balances, open AR/AP and
stock on hand** (`/import/migration/data`, owner/admin) runs the same dry run →
approve → import → reconcile → rollback flow for seven more entities through one
command, `data_migration`.

1. Pick what to migrate, a stable source name, and a CSV/XLSX file (1 MB, 1,000 rows).
   Import the chart of accounts first, then customers, vendors and products, then
   opening balances, open AR/AP and stock. Use the same source name throughout:
   open items and stock find their customer, vendor or product by its source key.
2. Review each column. Suggestions come from known Thai/English header names and,
   for tax IDs and emails, from sample values (50% confidence). This deterministic
   step is the pluggable `MappingSuggester` in `lib/import/entities.ts`; a local
   model can replace it later. No model runs and nothing leaves the server.
3. Transforms: dates in the Buddhist era (`31/12/2568`), Christian era, `yyyymmdd`
   or Excel serials; amounts in baht (`฿1,250.50`) or whole satang, chosen per
   batch; Thai 13-digit tax IDs with the check digit verified; account types in
   Thai or English. VAT and WHT go through a reviewed code table per batch
   (`V7=7`, `EX=0`, `W3=3`); values that are already percentages need no entry and
   WHT must map to 0, 1, 2, 3 or 5 percent. A row that fails is rejected with its
   row number and reason.
4. **Dry run** inserts through the real destination tables, triggers and journal
   checks in a subtransaction that always rolls back, then reports row count,
   already-imported rows, records before/after and the sum of every satang amount.
5. **Approve batch** (import approve action) saves the immutable rows and mapping.
   **Import approved batch** (import create action, plus the destination module's
   create/approve actions) imports in one transaction; retries insert nothing.
6. **Reconcile** compares each source row with the ERP record, and source counts and
   satang totals with ERP counts and totals. A later edit shows as a difference and
   blocks a re-run of that source key.

Rules per entity:

- **Chart of accounts:** 4-digit codes. An existing identical account counts as
  already imported; an existing code with a different name or type is rejected.
- **Vendors and products:** identity is the legacy source key, not the name or SKU.
- **Opening balances:** one account per row with either a debit or a credit. The
  batch must balance, every account must be on the chart, and the books must be
  locked through the opening date. Up to 20 accounts post one draft journal
  through `post_draft_journal`. A journal holds at most 20 lines, so a larger file
  posts several journals: debits are paired with credits in source order and an
  amount may continue into the next journal. Every journal balances and each
  account's total equals the source.
- **Open AR/AP:** one legacy open document per row (number, customer or vendor
  key, document and due date, open amount) on an as-of date and a control
  account. They are kept as the ERP's opening subledger (`migration_open_items`),
  not reissued as tax invoices or vendor bills.
- **Stock on hand:** product key, warehouse code, quantity and unit cost. Each
  warehouse must not hold the product yet; the opening quantity posts as a stock
  count through `adjust_stock`.

Reconcile also compares, for opening balances, the legacy trial balance with the
ERP trial balance on the opening date (every journal, so other postings show);
for open AR/AP, legacy and ERP aging buckets on the as-of date and every open
item of the control account against its ledger balance; for stock, legacy
quantity and value per warehouse against everything the ERP holds there. Each
line lists its source rows and every mismatch counts as a difference.

**Rollback batch** (import delete action) reverts an imported batch:

- accounts, vendors and products are removed only while equal to the imported row
  and unused (any foreign key, vendor notes or attachments, or another imported
  batch with the same key refuses);
- opening balances get one reversing journal per journal; the originals stay;
- open items are removed;
- opening stock is counted back to zero when it has not moved since, and each
  product gets back its cost from before the batch.

Roll back in reverse order: stock, open items and opening balances before the
products, vendors and customers they use. Accounts with journal lines, including
reversed ones, stay.

## Cutover

**Import → Migration cutover** (`/import/migration/cutover`): an owner or admin sets
the freeze date (which clears signatures); the checklist needs no approved but
unimported batch, at least one imported batch, every imported batch (customers
included) reconciling with zero differences, and no opening position dated after
the freeze date. The owner and then an accountant (or the other way round) sign;
the second signature locks opening balances, open AR/AP and opening stock and stops
every rollback, customers included. The lock is final; master data still imports.
Owner decision (#790): there is no reopen path. A signed cutover stays locked, and a
correction after it is an ordinary dated journal, not a rollback.

## Retention

The **Legacy migration evidence** period is off by default. When set, it is at least
1,825 days (five years, the accounting record period; owner decision #790). The
setting command and a table constraint both refuse a shorter period, and the #790
migration raised any shorter period already saved. The period counts from a batch's
last state change: an approved batch never imported is deleted, a reverted batch
keeps only its summary, and an imported batch keeps its rows until the cutover is
signed, then keeps its summary and source keys so a re-run still imports nothing
twice. Runs are counted in the dry run and audited like the other categories.
Data Factory runs follow the same period: a due run (counted from its undo or
creation, or kept like its batch until cutover) loses its rows and keeps its file
lineage and counts.

Erasing a customer or contact (`erase_person`) also erases them from imported chat
exports (#796). The identifiers are read before the CRM rows are anonymised: the
customer's name, its contacts' names, e-mail addresses and phone numbers, and the
names, e-mail addresses and phone numbers of their inbox identities. A chat row whose
raw or cleaned text contains one of them (ignoring case; three characters or more)
keeps only its row number and source key. Its raw message, cleaned values and
modeled values are removed, and it is marked erased. The match is deliberately broad:
a message that mentions the person goes too, not only messages they wrote. Erased
rows leave the dataset, insights and exports. Because the key stays, importing the
same export again does not bring them back. Erasing a registry patient does not
search chat exports: patient profiles are encrypted, so the database cannot read
their names.

## Data Factory store and insights (#750)

`public.data_factory_runs` keeps one run per imported file: file lineage (name,
SHA-256, size, parser) and, per source row, the raw values as read, the cleaned
values or the reasons the row was rejected, and the modeled values (`on`,
`amount_satang`, `segment`, `ref`) the database derives from each dataset's field
roles. Approving a data migration batch records its run in the same transaction:
the batch rows stay the cleaned layer and `migration_records` stay the link to ERP
records. **Import → Data Factory store** (owner/admin) adds two generic sources:
pages reviewed in the OCR queue (PDF or image; no model runs on import) and one
chat-export parser (a JSON list of messages, or `date time author: text` lines;
times without a zone are Bangkok time). Source keys already imported are kept as
duplicates and not imported again. **Undo** reverts a run and rolls back an
imported batch through `data_migration`. Undoing a run whose batch is approved but
not yet imported marks that batch reverted too, so it can no longer be imported
(#796); every record, undo and export is an
`audit_log` entry and the run's lineage page shows that undo log.

Each dataset field names the ERP column it lands in or matches; its PII tag is that
column's `public.privacy_classification` value, and a field without one counts as
personal. Members with the import module read the dataset without PII fields and
the values derived from them; owners and admins may include them. **Data Factory →
Insights** profiles each dataset and applies three fixed rules (trend: the latest
month against the month before, at least 3 rows each and a 25% change; anomaly: a
robust z-score of at least 3.5; segment: one segment with at least half of the
amount or rows). Each insight cites its source rows and can become a follow-up
activity of the caller. The JSONL export comes with a data card listing source runs,
row counts, PII handling and generation time.

Checks: `lib/import/chat.test.ts`, `lib/import/ocr-source.test.ts`,
`lib/data-factory/*.test.ts`, `db/tests/data_factory.sql`, `e2e/data-factory.spec.ts`.

Fake fixtures: `lib/import/fixtures/migration-*.csv` and `migration-vendors.xlsx`.
Checks: `lib/import/entities.test.ts`, `db/tests/data_migration.sql`,
`db/tests/migration_toolkit.sql`, `db/tests/migration_evidence_retention.sql`,
the second test in `e2e/customer-migration.spec.ts` and `e2e/migration-toolkit.spec.ts`.

## Remaining issue scope

Read-only database DSN readers (operator credentials and container fixtures); a
model-backed mapping suggester behind the existing `MappingSuggester` step (runtime
AI, outside the private-chat local-inference decision); scheduled parallel-run
delta imports (needs a scheduler, #752). Customer migration batches are not yet
recorded as Data Factory runs.

Owner decisions recorded here:

- #796: Data Factory connectors stay generic (no importers named after other
  accounting products), and insights stay deterministic rules; local inference does
  not write strategy text.
- #790: legacy open AR/AP stay migration open items on their control accounts (a
  migration subledger). They are not turned into payable ERP invoices or vendor bills.
  A signed cutover is not reopened. Migration evidence keeps a five-year minimum.
