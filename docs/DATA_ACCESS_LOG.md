# Personal data access log

The access log answers "who looked at this person's data, and when?". It
records **reads and exports** of personal data. Sign-in, role and backup
events are in the [security event trail](SECURITY_EVENTS.md); business changes
are in `audit_log`.

The log helps with access control, investigation of misuse and access
requests. It does not make an installation certified or compliant, and it is
not legal advice. Evaluate it with fake data only.

## Where rows are stored

Rows are stored in `public.security_events` with `source = 'data_access'`
(migration `20261117025800_data_access_log.sql`). They inherit that table's
rules: append-only for every role, readable only by the workspace's owners and
admins, removed only by the retention command.

| Column | Content |
| --- | --- |
| `actor_id` | The signed-in member who read the data. Always the caller; a session cannot choose it. |
| `org_id` | Workspace. |
| `event` | See the table below. |
| `target_type` | Record type, for example `client`, `contact`, `employee`. |
| `target_id` | Record id. Empty for an export that covers more than one record. |
| `meta.fields` | Names of the fields that were shown. |
| `meta.records` | Number of records in an export, or people shown on a detail page. |
| `meta.purpose` | Optional purpose code. |
| `created_at` | Database server time, stored in UTC. |

The log holds references only. `public.record_data_access` accepts ids, field
names, a count and a purpose code. Each is checked against a pattern: field
names and purpose codes are lower snake case, and ids may not contain spaces or
`@`, so free text and email addresses are refused. Ids are not checked against
the records they name, so callers must pass record ids and nothing else.

## What is logged

| Event | Written when | Rows |
| --- | --- | --- |
| `record_viewed` | A member opens a client detail or editor, the CRM inbox, telesale desk, or an authorized patient profile. HR personnel pages record each displayed employee, including reminder rows. | One per client and displayed contact on client detail, one per patient profile without health fields, one aggregate event per inbox or desk view. |
| `field_revealed` | A member reveals a masked contact phone or an authorized clinic reader receives health fields. | One per record. |
| `records_exported` | A member downloads a personal-data file, including private employee documents, employee rights-request bundles, payroll, Social Security, deals, invoices, receipt evidence, costs, commissions, vendor payment runs, VAT, WHT, accountant packs, outstanding packs, or close activity. | One per file. |
| `assistant_read` | The assistant reads rows of `clients`, `contacts`, `vendors`, `profiles`, `invitations`, `lead_submissions`, `hr_leave_requests`, `hr_leave_allowances`, `hr_overtime_requests` or `hr_benefit_claims` through the ERP reader, or reads personal invoice or credit-note snapshots, expense claims, individual cost rates, time entries, or retained attachment content. Legacy `list_clients` reads are included. Signer fields of `quotes` and the email field of `audit_log` or `finance_lock_reopen_requests` are logged only when selected. | One per record. |
| `scope_changed` | An owner or admin changes the logging scope. | One per change. |

Other than HR personnel pages, list pages do not write a row per record. The inbox and telesale desk log a single aggregate view with a count. A client detail writes separate client and contact references, so either id can be investigated. Contact phones start masked, with no value in the initial HTML or component props; the server action authorizes the current workspace, client and contact before recording one reveal and returning the phone.

Every path fails closed: when the row cannot be written, the page, the file
or the rows are not returned.

## Scope

Each workspace has a scope, set under **Settings → Personal data access log**:

| Scope | Logged |
| --- | --- |
| `off` | Nothing. |
| `sensitive` (default) | Reveals, exports and assistant reads. |
| `all` | The above plus personal-data detail views and aggregate inbox and telesale views. Higher volume. |

A change of scope is always recorded, including turning logging off, with the
previous scope and the person who changed it.

## Review

Owners and admins open **Settings → Personal data access log**. The view
filters by record id (the person's client, contact or employee record), by
reader, by action and by UTC date range, and shows the latest 200 rows.
**Export CSV** downloads the filtered log, up to 50,000 rows, for an
investigation or an access request.

The view shows a warning for each member who viewed or exported 200 or more
records in the last 24 hours. An export counts its number of records.

## Retention

Access rows follow the security event retention: `public.purge_security_events`
removes rows older than the chosen period (730 days by default, never less than
365). Only the database administrator can run it.

## Adding a read path

Server code calls `recordDataAccess` from `lib/data-access-log.ts` before it
returns personal data:

```ts
await recordDataAccess(supabase, ctx.orgId, {
  view: "reveal", targetType: "contact", targetIds: [contactId], fields: ["phone"],
})
```

Pass field names, never field values. Use `view: "export"` with `recordCount`
for a file, and `view: "detail"` for a record page.

## Overhead

`db/tests/data_access_log.sql` reads 10,002 fake contacts in pages of 100
as a member session and logs every page. In two runs on a development laptop
the log writes took 7 to 8 ms per page of 100 records (0.7 to 0.8 s in total,
next to 16 to 33 s for the reads themselves). Logging an export of 10,000
records is one row and took under 1 ms. The by-record, by-reader and volume
queries over the resulting rows took about 20 ms together. These are local
measurements, not a guarantee for other hardware.

## Limits

- Contact-phone masking covers the client detail screen. Other screens that show
  the same field keep their existing permissions. Broader field encryption and
  masking remain tracked separately in #257.
- An export row has no per-person reference. To answer "was this person in an
  export", review the export rows for the period. Counts represent exported
  data rows, or grouped positive-net payees in a bank file, excluding headers
  and totals. An accountant pack counts each personal-data section entry.
- Direct database or API reads using a member's session cannot be intercepted
  by application logging. Ordinary list pages, e-mail sending, and free text
  outside the classified reader entities are not a complete read trail.
  The privacy vault, research export, DSR and emergency-access workflows retain
  their own audit trails.
- The Go operation port records its contact detail and reveal, client editor,
  CRM inbox, telesale and personal export paths through the same authenticated
  RPC. Its access-log review and CSV export still return 503 and require the
  bundled server. The read-only Go assistant requires an injected
  `erpwire.DataAccessRecorder`. It queues references during the read, records
  them after the transaction closes, and returns no content or evidence if the
  recorder is missing or fails. Its host owns that narrow callback, never a
  general writer exposed to a model.
- A member can add rows about their own reads only, and could add rows for
  reads that did not happen. They cannot add rows for someone else or change
  or remove a row. One call writes at most 100 rows; there is no rate limit,
  so the volume warning is also the signal for a member who floods the log.
- No client address or user agent is stored on access rows.
- The CSV export of the log itself is not logged.

## Tests

- `db/tests/data_access_log.sql` (pgTAP): members cannot read, update
  or delete rows; another workspace cannot read them; one row per reveal, per
  export and per assistant record; scope behaviour; value-shaped input is
  refused; the volume check; overhead with 10,000 fake contacts.
- `lib/data-access-log.test.ts`, `lib/data-access-log-view.test.ts`,
  `lib/mcp/reader.test.ts`, `lib/payroll/tax-route.test.ts`,
  `lib/hr/social-security-service.test.ts`,
  `lib/supabase/active-org-pages.test.ts` (Vitest): one row per client and displayed contact detail
  reference and none per list record, one row per export, one row per assistant
  record, no data when the row cannot be written, and the owner/admin view,
  its filters and its CSV export.

The continuation tests include `lib/clients/phone-reveal.test.ts`,
`lib/finance/data-access-exports.test.ts`, `lib/clinic/api.test.ts`,
`lib/crm-inbox/load.test.ts`, `lib/telesale/data-access.test.ts`, the actual
masked-phone browser flow in `e2e/dsr.spec.ts`, and Go access recorder tests in
`erpwire`. They exercise reference-only payloads, batching,
composite identities, attachment reads, bounded lists and failure closure.
