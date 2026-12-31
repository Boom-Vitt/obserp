# Customer segments and broadcast lists

Issue #323. A segment is a saved filter over CRM contacts. Its
broadcast list is the part of the segment that may be contacted for marketing.
The original list builder shipped in PR #546. The continuation adds editing,
contact tags, paging, audited export, email broadcasts, and public unsubscribe.
It is not legal advice and
does not make a deployment compliant with any law.

## Where

`/clients/segments` (Clients module). Open it from the **Segments** button on
the Clients page.

## Filters

Every filter that is set must match. With no filter the segment is all contacts.

| Filter | Meaning |
| --- | --- |
| `tags` | Any direct contact tag or tag on a linked customer-inbox conversation (case-insensitive). |
| `minPaidInvoices` | The contact's client has at least this many invoices with status `paid`. |
| `minPaidSatang` | Those paid invoices total at least this amount (integer satang; the form takes baht). |
| `purchasedWithinDays` | The client's latest paid invoice was issued within this many days. |
| `activeWithinDays` | An activity was logged on the client, or one of its deals, within this many days. |
| `inactiveForDays` | No activity was logged within this many days (including never). |

Purchase history and activity are recorded per client, so they apply to every
contact of that client.

The contact detail page has **Contact tags** controls and a separate **Consent**
section for versioned evidence. Direct tags
are normalised and limited to 20 tags of 50 characters. Existing conversation
tags keep their meaning. Editing a saved segment changes its name and criteria
without changing its ID. Lists show 100 contacts per page, ordered by name and ID.
CSV export uses the same consent-filtered matcher for the full list, with a
100,000-contact limit and an audit entry. Larger exports fail rather than truncate.

## Consent rule

A contact is on a broadcast list only when `public.privacy_consents` holds a row
for it with `purpose = 'marketing'` and `granted = true` in the same workspace.
The contact ID is the consent subject ID. No row, a withdrawn row, consent for
another purpose, and consent recorded in another workspace all exclude the
contact. Anonymised contacts are also excluded. The rule is applied inside the database function that builds the list,
so no caller can skip it.

An owner or admin publishes the `marketing` purpose and notice text in
`/settings/consent`, then records already-given consent in the contact's
**Consent** section with a safe evidence reference. Grants and withdrawals keep
the original notice version in append-only history. CRM staff can withdraw in
one click. See [the consent guide](./compliance/pdpa/CONSENT-AND-LAWFUL-BASIS.md).
Once that purpose is configured, legacy grant commands require an active
versioned grant and cannot create or renew consent on their own.
The existing `POST /api/privacy` `consent` operation remains available (see
[PRIVACY_DATA_LAYER.md](./PRIVACY_DATA_LAYER.md)) with `subjectId` set to the
contact ID and `purpose` set to `marketing`.

## Unsubscribe

**Unsubscribe** on a broadcast list row withdraws that contact's marketing
consent (`unsubscribe_marketing_contact`). The contact leaves every broadcast
list at once. The command can only withdraw, never grant. Each withdrawal writes
an `audit_log` entry (`entity = 'privacy_consent'`, `meta.source =
'crm_unsubscribe'`). Granting consent again goes through the consent command.

Every broadcast email includes a 90-day signed link to
`/portal/marketing/[token]`. Opening it does not change consent. Confirmation
withdraws marketing consent through a service-role-only command. The link binds
the contact and workspace and cannot grant consent or change another purpose.
The page does not show the contact's identity and disables indexing and referrers.

## Email delivery

The broadcast composer saves a subject, plain-text message, and Thai or English
language. The template escapes the contact name and message and adds a greeting
and unsubscribe link. Creating a draft sends nothing. The author explicitly
sends batches of up to 10 recipients. The database limits claims to one per
second per workspace, including concurrent requests and different broadcasts.

Delivery uses the existing server email configuration, `RESEND_API_KEY` and
`EMAIL_FROM`. Public links require `CRON_SECRET` with at least 32 characters
and a trusted application origin from `NEXT_PUBLIC_APP_URL` or the installed
local origin configuration. Existing reminder links use the same configuration
but a different signature purpose. Rotating the secret invalidates old links.
The configured origin must be reachable by recipients.

Draft creation includes only consented contacts with an email. Claim and prepare
recheck the current saved criteria, contact, email, marketing consent, session
assurance, and the author's current Clients permission. A withdrawal before
preparation skips the recipient. An email already submitted to the provider
cannot be recalled by a later withdrawal. The author must still have access
when dispatching. A different staff member cannot dispatch that draft.

Each recipient is claimed once, prepared once, and has a stable provider
idempotency key. Failed or uncertain deliveries are not retried automatically.
Inspect provider history before creating another broadcast for the same people.
Status survives reload, and the list shows the author's latest 20 broadcasts.
Recipient email snapshots are cleared after completion or erasure. Erasure also
clears contact tags and skips pending claims. Personal data export includes tags.

## Permissions

- Pages and server actions call `requireOrgContext("clients")`.
- Every database command checks workspace membership and `clients:access` again
  (`private.customer_segments_access`). `customer_segments` has forced row level
  security with the same check and no direct write grant.
- Broadcast and delivery tables have forced RLS and no direct API grants.
  Their commands bind the workspace and check access again.
- Consent capture requires owner or admin in both the action and database;
  withdrawal requires Clients access.
- Native Go pages and actions call the same database commands. Native-only email
  transport is unavailable and reports `not_configured`; the bundled web server
  handles configured email delivery.

## Tests

- `db/tests/customer_segments.sql`: fixture counts per filter, consent
  exclusion cases, unsubscribe, cross-workspace and module denial.
- `lib/crm/segments.test.ts`: input validation, action gates, Thai and English pages.
- `db/tests/customer_segments_completion.sql`: 601-recipient fixture,
  paging, tags, editing, export, consent capture, claim throttling, prepare-time
  withdrawal, changed email, public withdrawal, erasure, and permissions.
- `lib/crm/broadcast.test.ts`, `marketing-unsubscribe-link.test.ts`, and
  `marketing-consent-actions.test.ts`: fake transport, bounded batches, link
  tampering and expiry, confirmation-only public GET, exports, and form language.

SQL tests run in the PR's ERP e2e CI job. No real messages or customer data are
needed to run these checks.
