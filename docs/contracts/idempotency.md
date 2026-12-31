# Idempotency keys for write APIs (#214)

A double click, a lost mobile answer or a repeated agent call should write once. Covered writes accept an idempotency key. The first request runs; a retry with the same key gets the first answer back instead of writing again.

The store is PostgreSQL only, by the owner's decision on #213. There is no Redis and no extra service. Money commands keep their permanent `payment_command_results` keys (see below); this layer covers the rest.

## The header

```
POST /api/assistant/agent
Idempotency-Key: <a fresh UUID v4 per logical write>
Content-Type: application/json
```

- Send one UUID per user action on `POST`, `PUT`, `PATCH` or `DELETE`. Resend the same key, with the same body, when you retry that action. Use a new key for a new action.
- The key is optional. Without it a covered route behaves as before. A key that is not a UUID gets `400` (`code: "idempotency_key_invalid"`).
- Keys are scoped to the workspace, the signed-in member and the route. The same UUID on another route, or from another member, is a separate key.

| Situation | Answer |
| --- | --- |
| First request with this key | Runs normally. A `2xx` JSON answer is stored. |
| Same key, same request, finished | The stored status and body, with `Idempotent-Replayed: true`. Nothing is written. |
| Same key, first request still running | `409`, `code: "idempotency_in_progress"` (`idempotency request in progress`), with `Retry-After: 2`. Wait and retry with the same key. |
| Same key, different request | `422`, `code: "idempotency_key_reused"` (`idempotency key reused with different request`). |
| The first request failed (non-`2xx` or an exception) | The key is released, so a retry with the same key runs again. A failed write was rolled back, so this is safe. |
| The key store is unavailable | `503`, `code: "idempotency_unavailable"`. The write does not run (fail closed). |
| More than 24 hours later | The key has expired; the same key starts a new write. |

The request fingerprint is `sha256(method, route, member id, workspace id, canonical JSON body)`; object keys are sorted first. Binary uploads use a digest of the bytes plus the headers that change the result (for OCR: page, page count, source SHA-256, engine, media type and agent history).

If the server stops after a write but before it stores the answer, the key stays "in progress" until it expires. A retry then gets `409` rather than a second write. Check whether the record exists before sending the action again with a new key.

## Server actions

Server actions take a `key` argument instead of the header and follow the same rules. Forms create the key with `useCommandKey` (`lib/idempotency/client.ts`, built on `paymentCommandKey`): it is kept for a double submit or a retry, changes when the details change, and is retired after success. The draft-journal form keeps its key in session storage, like the payment forms, so a reload after a lost answer still recovers it. Without a key an action runs as before.

## Storage and cleanup

- Table `private.idempotency_keys` (migration `20261202080000_idempotency_keys.sql`). It is not reachable through the REST API and has no session grant. Only the definer commands `idempotency_begin`, `idempotency_finish` and `idempotency_release` touch it, always for the calling member.
- Only `2xx` answers are stored, up to 4 MiB. Answers must not contain secrets. The OCR page route stores its result without the short-lived review token and issues a fresh token on replay. Pairing (`/api/mobile/pair/redeem`) returns a device credential, so it is not stored; it is state-guarded instead.
- Rows expire 24 hours after the first request. An expired key is replaced when it is used again. The existing secret-gated `POST /api/cron/outbox` maintenance pass also calls the service-only `purge_idempotency_keys` (up to 10,000 rows per call). No new scheduler is added.
- Deleting a workspace or a user deletes their keys.

## Coverage

| Write | Protection |
| --- | --- |
| `POST /api/assistant/agent` (write actions) | `Idempotency-Key`. Read actions (`state`, `open`, `agents`, `agent_chat`) ignore it, so a replay never serves stale state. |
| `POST /api/ocr/page` | `Idempotency-Key`: a retried page replays its result without new inference or a second saved OCR context. |
| `POST /api/telesale/ingest` (signed-in desk) | `Idempotency-Key`. Recorder devices are already replay-guarded by their signed one-time nonce (`409 Recorder request already received.`) and have no write identity. |
| Expense claim create, expense line add | Form key (`expenses/create-claim`, `expenses/add-line`). |
| Subscription create | Form key (`finance/subscriptions/create`). |
| Draft invoice create, draft debit note | Form key (`finance/invoices/create`, `finance/debit-notes/create`). |
| `post_draft_journal` | Form key (`finance/journal/post`): a manual journal has no source row to guard a retry. |
| CSV/Excel import | Form key (`import/sheet`). A partial save is stored too, so a retry cannot repeat the saved rows. Opening-stock rows derive their `adjust_stock` keys from the import key instead of a new server-side UUID per call. |
| `deliver_invoice`, `return_invoice_delivery` | State-guarded: quantities are cumulative targets checked against the previous quantity, so a retry is a no-op. Proof: `db/tests/inventory_extras_noop.sql`, `db/tests/procure_stock.sql` ("S7 return retry idempotent"), `e2e/inventory.spec.ts`. |
| `post_cash_receipt`, `post_issued_credit_note`, `post_issued_sales_invoice` | State-guarded: one journal per source row (`journal_entries_one_payment`, `journal_entries_one_credit`, `journal_entries_one_invoice`) and an "already posted" refusal. Proof: `db/tests/follow_on_journal.sql`, `db/tests/sales_invoice_journal.sql`. |
| `create_replenishment_rfq` | State-guarded: the replenishment plan counts draft purchase orders as on order and the vendor row is locked, so a retry finds nothing to reorder. Proof: `db/tests/procure_stock.sql` ("existing open remainder prevents duplicate RFQ"). |
| `POST /api/mobile/pair/redeem` | State-guarded: the one-time pairing token is consumed by a conditional update, so a second redeem fails. Proof: `lib/mobile/pairing.test.ts` ("redeems once"). |
| Payments, receipts, invoice issue, credit notes, refunds, reversals | Existing permanent per-command keys in `payment_command_results` (`paymentCommandKey` / `financialCommandKey` in the forms). |
| `POST /api/mobile/expenses` | Existing per-capture `clientId` key (`capture_expense_claim`). |

**e-Tax:** there is no e-Tax submission endpoint yet (#201, #212). When it is built, it must use `withIdempotency` (or a permanent command key, if the submission is a money-grade command) from day one.

## Clients

- Web forms send a form key as described above.
- The Flutter app (`mobile/lib/erp_api.dart`) sends an `Idempotency-Key` on agent write actions and OCR pages. The same unanswered request reuses its key; an answered one retires it. The offline expense queue keys each receipt's OCR request by its capture id, which survives app restarts. A `409` in-progress answer is treated like a busy server: the app waits and retries.

## Tests

- `db/tests/idempotency_keys.sql`: store semantics, scoping, expiry, cleanup and access, with a real write ("same key twice wrote one row").
- `lib/idempotency/idempotency.test.ts`: the helpers, including a concurrent duplicate (`201` plus `409`), a reused key (`422`) and an expired key (new write).
- `e2e/idempotency.spec.ts`: a double submit through the real route, session and store saves one row and replays the answer.
- `mobile/test/erp_api_test.dart`: key reuse on retry in the Flutter client.
