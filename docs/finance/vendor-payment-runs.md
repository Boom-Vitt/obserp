# Vendor payment runs

Owners and admins can open **Purchases**, then **Payment runs** to record several due vendor bills as paid together.

1. Filter by due date and, optionally, vendor. Bills without a due date and bills held for variance approval are excluded.
2. Select up to 500 bills. Choose a withholding rate, form and income type for each bill that needs withholding.
3. Review the bill amounts, tax withheld and transfer total. Choose a payment date no later than today and click **Pay**.
4. Open the recorded run to print its summary or download the generic bank transfer CSV.
5. To issue the batch's 50 ทวิ certificates, check the payer business profile in Finance settings and each vendor address. The payee name and 13-digit tax ID come from the saved payment run; a missing tax ID can be completed from the current vendor profile at issuance. Enter the authorized signer's name, choose their PNG signature (up to 128 KiB and 2048 × 2048 pixels), describe any “other” income, and confirm authority to use the signature.
6. Print or save the issued batch as PDF. Each withheld bill has two matching payee copies and a duplicate for the payer. Apply the corporate seal where applicable and complete the sequence in the withholding return when preparing that return.

The database checks the workspace, owner or admin role, finance lock date, bill approval and unpaid status again. One transaction records the run, marks every selected bill paid and creates withholding working-copy records. Any refusal rolls back the whole batch. Repeating the same request returns its original run. A different request cannot pay a bill already included in a run.

Withholding uses the bill amount before input VAT and rounds half-up to the nearest satang. An active withholding already recorded against a bill is deducted as recorded. A cancelled record is excluded. New records reuse the existing yearly withholding counter and appear in the accountant's withholding reports.

Run items retain the payee name, tax ID, bill reference and exact amounts at payment time. Later vendor edits do not change the historical CSV. The CSV contains one transfer amount per vendor after withholding, with two decimal places and formula-injection protection.

## Signed certificates

Issuance is a separate, explicit action after payment. It neither pays a bill again nor changes the batch totals. The database permits only owners and admins to issue or read the signed batch. The server fully decodes the PNG and records a five-minute validation receipt bound to its exact bytes, user and run. Direct RPC calls cannot bypass that decoder. The user-scoped command consumes the receipt and freezes the payer details, payee details, payment date, income type, amounts, signer name, signature and issue date in one transaction. Missing business details or income descriptions refuse the entire batch. A retry returns the original signed batch, including after profile changes; it never overwrites a signature or issues duplicate certificate numbers.

Only active withholding records are certified. A later cancellation leaves the signed snapshot intact and marks every printed copy as cancelled. Retrieve the current batch before sharing it; a PDF already saved outside the app cannot update itself. The signature image is retained with the immutable batch and must belong to an authorized signer. No third party receives it automatically.

The document fields and copy labels follow the Revenue Department's [announcement 62](https://www.rd.go.th/3171.html) and [announcement 131 and attached form](https://www.rd.go.th/16958.html). Announcement 62 permits computer-printed scanned signatures and a document that lists only the income types actually paid. Amounts in words are printed in English. This feature does not submit a withholding return or assert acceptance by a tax authority.

## Payment scope

The run records a payment decision. It does not execute a bank transfer, post a purchase journal or offer reversal. The generic CSV has no bank account number and is not a bank-specific upload format.

Withholding numbers remain working-copy references until the explicit certificate issuance action. The payment summary itself is not a signed certificate. Tax filing and bank-specific execution take place outside this feature.

## Verification

- `pnpm test` covers totals, exact CSV amounts, request validation and the server action's permission boundary.
- `db/tests/vendor_payment_run.sql` covers fixture amounts, rollback, replay, tenant isolation, permissions, held bills and locked dates.
- `db/tests/vendor_payment_certificates.sql` covers certificate totals, atomic refusal, authorization, immutable snapshots, retries and signature access controls.
- `node db/tests/vendor-payment-concurrency.test.mjs` uses the isolated test lane to race identical and competing requests.
- `pnpm exec playwright test e2e/vendor-payment-run.spec.ts` exercises filters, per-bill withholding, the saved run and CSV in Thai and English using a synthetic workspace.
