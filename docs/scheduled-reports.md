# Scheduled report delivery

At **Reports > Email schedules**, an owner or admin saves a named report
with its filters, attachment format, language, member recipients and daily,
weekly or monthly cadence. Existing operational schedules retain their default
six-month CSV definition. This extends the same schedule and delivery records.

## Saved definitions

- **Operational:** revenue before VAT by customer, inventory COGS, purchase VAT
  and project hours. Choose 1–36 rolling months or fixed complete months.
- **Financial statements:** the shared ledger statements, comparisons and
  budgets. Choose rolling 1, 3 or 12 months, or fixed custom dates.
- **VAT:** the shared monthly worksheet, manual credit and recorded prior-filing
  credit. A filed month uses its frozen filing snapshot, as the download does.
- **WHT:** the shared monthly purchase withholding report, with all forms,
  PND3 or PND53 selected.
- **Accountant pack:** the existing monthly support pack.
- **Year-end pack:** the existing twelve-month mapped ledger pack. Unmapped
  accounts fail delivery rather than produce an understated report.
- **Support figures:** the same monthly operational profit, balance, VAT and
  receivable/payable aging figures shown on the support reports page.

Rolling windows end in the delivery month or previous month. A queued delivery
stores its reporting date separately from the original due occurrence. Missed
periods coalesce into one current report after downtime. Retries retain this
reporting date and the exact first prepared attachment bytes. Fixed periods do
not move. Monthly reports require complete months; financial custom dates may
start or end within a month. Fixed ranges are bounded to three calendar years
of difference. These are report definitions, not frozen accounting snapshots,
except recorded VAT filings and prepared delivery payloads.

CSV spreadsheet attachments reuse the existing exports, including numeric THB
amounts and formula-injection protection. PDF attachments contain the same
complete export rows with labeled cells, embedded Thai fonts and automatic
pagination. They are actual PDF bytes generated on the server. Financial
exports retain their existing bilingual labels; operational headings and PDF
introductory text follow the selected Thai or English attachment language.

## Administration and access

Edit the name, report type, filters, format, cadence, first date, language or
recipients in an existing schedule. Editing preserves a weekly/monthly anchor
and next run when the cadence and first date are unchanged. A changed first
date restarts the cadence. Pause and enable retain the definition. Removing a
schedule archives it and retains delivery history. History can be filtered by
schedule, state and inclusive occurrence dates; it shows the latest 100 matches.

Every user change increments the schedule revision. Deliveries queued under an
older revision are skipped at claim or final preparation. This also protects
against edits, removal, pause/re-enable and recipient removal while generation
is in progress. History retains the original scheduled occurrence.

Server actions and database commands enforce workspace administration and
report access. Definitions, formats and period filters are validated at both
boundaries. Recipients are stored as member IDs, with at most 20 per schedule.
At save, claim and immediately before sending, both the creator and recipient
need active workspace membership, report access and the source modules used by
that report. The creator must remain an owner/admin. Financial, tax, accountant,
year-end and support reports also require an owner/admin/accountant recipient.
Operational reports require finance, inventory, purchases, timesheets, clients
and projects access. Tax/accountant reports require finance, purchases, clients
and vendors; support requires finance and inventory; ledger reports require
finance. Banned/deleted accounts are ineligible. Recipients need a current,
verified address, which cannot change under a frozen retry payload.

The worker uses an installation service client, so these explicit live checks
are required in addition to page RLS. The shared report loaders retain their
existing authenticated callers. Access changes after final authorization
cannot recall an outbound message.

## Deployment and retries

Apply the normal migrations, including
`db/migrations/20261117042035_report_delivery.sql` and
`db/migrations/20261119110000_report_delivery_completion.sql`.
Configure the existing email adapter and sender. The installation's scheduler
calls `POST /api/cron/reports` with its `X-Cron-Secret`, for example every ten
minutes. Keep credentials in installation secret management. No schedules or
host scheduler are enabled automatically. Missing email configuration returns
503 before any claim. The separate Go operation port returns 503 for this cron;
delivery runs through the bundled Next.js ERP server.

Delivery becomes due at 09:00 Asia/Bangkok. Weekly delivery retains its first
date's weekday. Monthly delivery retains its day, clamped to a shorter month's
last day and restored in later months. A run queues up to 50 due schedules and
claims up to 20 recipient deliveries; the next call continues the backlog.

Each recipient/occurrence has one unique delivery record. Leases exclude
competing workers. After authorization, address, sender, subject and attachment
bytes are frozen. Retried requests use the same delivery idempotency key within
the provider's documented [24-hour deduplication period](https://resend.com/docs/dashboard/emails/idempotency-keys).
At most three attempts occur ten minutes apart, within 23 hours of the first
claim. Expired five-minute leases can be reclaimed within that window. Exhausted
or expired deliveries become failed and require investigation. An uncertain
failure may mean the provider accepted the message; verify its outcome before
manually resending. Generic failure reasons avoid retaining provider responses.
Snapshots and addresses are private worker state and cleared on terminal states.
CSV inputs and generated attachments are bounded to 4 MB. Reports exceeding the
limit fail without sending. Provider configuration failures use the same retry
policy.

The PDF renderer uses PDFKit and the existing licensed IBM Plex Sans Thai font.
The web font asset and OFL notice are in `packaging/fonts/` and included in standalone
tracing. It needs no browser or model runtime.

## Verification

Run `pnpm lint`, `pnpm typecheck`, `pnpm test`, and `pnpm build`. Targeted suites
live in `lib/reports/` and the shared report-loader tests. Real PDF tests parse
bytes with PDF.js, extract Thai text and cover pagination. Database behaviors
are tested in `db/tests/report_delivery.sql`, using an isolated synthetic
database with all migrations. It covers live revocation, tenant isolation,
validation, retries/leases, revisions, archival, anchor preservation and downtime.
Tests use fake data and do not send live email or use a real installation.
