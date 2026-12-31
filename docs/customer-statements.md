# Customer statements and payment reminders

The client detail page links to a customer statement for owners, admins and accountants. Choose an **As of date** to view outstanding issued invoices, verified receipts and credit notes through that Bangkok calendar date. Draft and cancelled invoices are excluded. An invoice settled later can appear in an earlier statement. Each statement reads its financial rows in one database snapshot.

Historical balances use invoice and credit-note issue dates, signed verified payment allocations, payment dates and allocation creation dates. A later allocation of an old receipt does not change an earlier balance. Reversals enter on their own payment and allocation dates. The statement uses the evidence currently held by the application. It does not reproduce a previously printed report or reconstruct evidence that predates the application's records.

Use the Thai or English print link and the browser's **Print / Save PDF** command. The selected date carries through to both print links. The five existing receivables buckets are current, including due today and no due date, 1–30, 31–60, 61–90 and 91+ days overdue. Amounts remain integer satang.

## Configure the schedule

1. Configure the existing server email transport and sender.
2. Set `NEXT_PUBLIC_APP_URL` to the application's customer-reachable HTTPS origin. Loopback HTTP remains available for isolated tests.
3. Set `CRON_SECRET` to a random secret of at least 32 characters. The server uses a purpose-specific HMAC signature to create customer preference links. Keep the secret server-side. Rotating it invalidates existing links.
4. For a separately configured persistent Next.js production server, set `PAYMENT_REMINDER_WORKER_ENABLED=true` and restart that server. The worker runs once on startup and five minutes after each scan finishes. It runs only in production Node processes and never overlaps its own scans. Multiple server processes share the database's invoice-stage claims.
5. Owners and admins enable the workspace schedule in **Settings → Finance**. It is disabled by default. The default stages are three days before due, on the due date and seven days overdue. Each stage can be disabled. The before and overdue offsets can be changed.

Serverless installations can instead use an external scheduler to POST `/api/cron/payment-reminders` with the `X-Cron-Secret` header. Never put that secret in a URL. Run at least every five minutes to drain batches and recover failed attempts. The standalone Go operation still fails closed. The native packaged launcher does not forward mail or scheduler credentials to its web child, so that launcher cannot run this worker. Keep that credential boundary intact. The worker requires the configured Next.js process to stay running. After downtime, the next scan catches up from database state.

Each request handles at most 100 eligible invoice stages per enabled workspace. Repeated scans drain larger queues. Missed dates coalesce into the latest applicable enabled stage per invoice. A missed before-due stage is discarded once the invoice is due. Earlier due stages are not sent after a later enabled stage becomes applicable. The delivery records retain the original scheduled date. Existing sent or closed stage identities are never reset by changes to a due date, contact or schedule.

## Customer preferences

Finance roles can opt out, pause and choose a Thai or English template on the customer statement page. A pause-through date is inclusive in Bangkok. A pause without a date is indefinite. Clear the date and pause checkbox to resume. Opt-out overrides scheduling and pauses.

Every new reminder contains a signed customer preference link that expires after 90 days. The public page lets the recipient opt out, pause indefinitely or resume. Opening the link does not change preferences. Saving requires a server action with a valid signature and unexpired customer-scoped capability. The page exposes no invoices, balances or contact details. Anyone holding the link can change that customer's reminder preferences, so treat it as private. Customers can still contact accounts when a link expires.

The first syntactically valid contact address, ordered by creation time and ID, is used. Invalid addresses are excluded before the batch limit. No valid contact means no send. Configuration is checked before any claim. Claims and preparation recheck the schedule, customer preference, contact and positive balance. A payment recorded after preparation can still arrive before the email. The template asks customers who already paid to contact accounts.

## Retry and reconcile delivery

The unique workspace, invoice and stage identity remains permanent. Before the first send, the worker saves the exact sender, recipient, subject and HTML. Every retry uses that frozen message and the same provider idempotency key. A changed balance does not change a retry's body. A changed contact or language suppresses recovery.

The worker permits at most three attempts within 23 hours of the first claim, with a ten-minute backoff after an unsuccessful or uncertain response. An expired worker lease can be reclaimed inside that window. Stale workers cannot prepare or finish a reclaimed lease. This follows the existing scheduled-report delivery design and stays within the provider's [24-hour idempotency window](https://resend.com/docs/dashboard/emails/idempotency-keys). No retry occurs after the safe window. Legacy attempts without first-attempt evidence remain ineligible for automatic recovery.

The statement page shows the latest 20 delivery records and their attempt counts. Finance staff can record **Confirmed sent** or **Close without resending** after checking provider records. Reconciliation requires an evidence reference and writes an audit event. Use an internal case or provider reference without personal data or secrets. An active lease cannot be reconciled. Reconciliation never creates another email or resets a stage. An unresolved outcome can remain visible for investigation.

## Verify the installation

Automated tests use synthetic customers and mocked email transport. Unit tests cover aging fixtures, bilingual output, historical input validation, signed links, public actions, server permissions, frozen retry messages and worker timers. `db/tests/customer_statements.sql` checks dated balances, allocations, reversals, credits, catch-up, retry limits, stale leases, reconciliation, tenant scope and preferences against PostgreSQL. CI runs that SQL file on its disposable database.

Before enabling real reminders, the installation owner must verify the sender and customer-reachable origin with a synthetic recipient, confirm the worker or external scheduler runs, and test opt-out, pause, resume and delivery history. Automated checks do not prove real provider delivery or an installed scheduler's runtime configuration.
