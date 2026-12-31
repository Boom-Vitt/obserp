# Statutory tax invoice — what this app does and does not do

An owner, admin, or accountant can issue an invoice as a full tax invoice (**TX**) or an abbreviated tax invoice (**ABB**). Those documents carry their own per-branch number series and frozen tax fields. They are still produced inside this app only. Nothing is sent to the Revenue Department, there is no e-Tax Invoice, and the app does not file anything. The close roadmap, including who files, is [LEGAL_CLOSE.md](../obserp/LEGAL_CLOSE.md).

A plain issue (**INV**) is still an operational invoice, even when the seller is VAT-registered. Its PDF says "Invoice", not ใบกำกับภาษี.

## Where this runs today (reviewed 2026-12-02)

The rules on this page are enforced by PostgreSQL commands. They outlived the Next.js retirement and are still tested:

- Issue and numbering: `public.issue_tax_invoice` in [tax_invoice_series](../../db/migrations/20261102090000_tax_invoice_series.sql) and [branch_tax_invoices](../../db/migrations/20261115133000_branch_tax_invoices.sql), tested by [tax_invoice_series.sql](../../db/tests/tax_invoice_series.sql), [branch_tax_invoices.sql](../../db/tests/branch_tax_invoices.sql) and the [concurrency test](../../db/tests/tax-invoice-concurrency.test.mjs).
- ABB to full TX replacement: [abbreviated_full_replacement](../../db/migrations/20261119060114_abbreviated_full_replacement.sql), tested by [abbreviated_full_replacement.sql](../../db/tests/abbreviated_full_replacement.sql).
- Branch ABB eligibility and per-branch counters: [branch_document_completion](../../db/migrations/20261119060014_branch_document_completion.sql), tested by [branch_document_completion.sql](../../db/tests/branch_document_completion.sql).
- Template fields: [tax_invoice_template](../../db/migrations/20261028120000_tax_invoice_template.sql).

The Go kernel does not call these commands yet. Its [finance module](../../obserp/internal/modules/finance/handler.go) lists documents and creates drafts, and the [store](../../obserp/cmd/obserpd/pg_compat_store.go) keeps drafts out of the reserved INV, TX and ABB series. The screens that issued TX and ABB, the PDF print route and the business-profile form were Next.js pages and were removed with that runtime. Until they are ported to the kernel and the SPA, **a TX or ABB cannot be issued from the shipped app**. Read the sections below as the specification of the database commands and of the screens to be rebuilt on them.

When an e-Tax submission endpoint is built (#201, #212), it must accept an idempotency key from day one. The TypeScript helper that did this was removed with Next.js. The contract is unchanged ([docs/contracts/idempotency.md](../contracts/idempotency.md), #214) and its storage is still in the database ([idempotency_keys.sql](../../db/tests/idempotency_keys.sql)); a Go submission handler must use it, or a permanent command key if the submission is a money-grade command.

## What TX and ABB do

| Item | TX | ABB |
| --- | --- | --- |
| Number | `TX-00000-YYYY-000001`, own per-branch series | `ABB-00000-YYYY-000001`, own per-branch series |
| Buyer name | Required | Required |
| Buyer address | Required | Not printed, not frozen |
| Buyer tax ID | Frozen when present, must be 13 digits | Not printed, not frozen |
| Buyer branch code | Frozen when present, must be 5 digits | Not printed, not frozen |
| Seller VAT registration and 13-digit tax ID | Required | Required |
| Branch code (5 digits, `00000` head office) | Required, active on company profile, frozen | Required, active on company profile, frozen |
| POS registration number | Printed when configured on branch | Printed when configured on branch |
| VAT-included notice | Shown when prices include VAT | Always printed (`ราคารวมภาษีมูลค่าเพิ่มแล้ว / Total includes VAT`) |
| At least one VAT line | Required | Required |
| Branch ABB eligibility and VAT-inclusive prices | Not required | Required |
| Finance lock | Refused on a locked date | Refused on a locked date |
| Original label | Frozen on issue (`ต้นฉบับ` unless the profile label says otherwise) | Same |

- **Gap-free.** The counter row moves in the same database transaction that writes the snapshot. A refusal (non-VAT seller, missing branch code, locked date, missing buyer address, a failed command) rolls it back, so the next issue takes the next number. Concurrent issues take consecutive numbers because the counter row is locked until commit. An issued number is never deleted or reused. A cancelled or credited document keeps its number.
- **Snapshot.** The issued snapshot freezes seller, buyer, lines, totals, doc type, branch code, and the original label. It stays immutable.
- **PDF.** The print route (`/finance/invoices/[id]/pdf`, with `?copy=1` for a reprint labelled `สำเนา`) was a Next.js page and is not in the kernel. The frozen snapshot it printed is unchanged. A rebuilt print must keep the footer saying it is not an e-Tax Invoice and not filed.
- **Retry.** The same key, document type, and branch returns the same snapshot. Changing the type or explicit branch conflicts.

Branch names, addresses, active status, and optional POS registration numbers are stored on the business profile. Inactive branches cannot issue new tax invoices. Existing snapshots retain their original branch details.

The upgrade retains existing invoice numbers and snapshots. It carries the legacy TX and ABB counters into the profile's configured branch. Other branches start independent sequences. New INV, QUO, PO, EXP, CN, GRN, DO, WHT and PAY numbers also use independent branch sequences. Legacy numbers remain unchanged. See [branch document numbers](./branch-document-completion.md).

## Still missing for a statutory tax invoice

- No submission to the Revenue Department and no e-Tax Invoice
- No authorized signature as a legal control
- No cash-versus-credit classification
- Original versus copy is a printed label. The app does not count prints or control who holds the original.
- Branch ABB eligibility must be explicitly confirmed by an owner or admin. ABB requires VAT-inclusive prices. The app records that attestation; it does not obtain or verify external authorization.
- An issued ABB can be replaced by a linked full TX after confirming the cancelled original is retained. The sale is unchanged. Other tax-document replacements are outside this flow; value corrections use credit notes.
- A profile that is not VAT-registered cannot issue TX or ABB
- Whether a document meets the Revenue Code for your business is an accountant's call. This list is the product boundary, not tax advice.

## Profile fields

Stored on the business profile (the `/finance/business-profile` form was a Next.js page and is not in the kernel yet):

| Field | Limit | Used by |
| --- | --- | --- |
| Seller phone | 40 characters | Not printed on TX or ABB |
| Branch code | empty, or 5 digits | Required to issue TX or ABB |
| Original/copy label | 40 characters | Frozen as the original label on TX and ABB |

Saving these fields issues nothing.
