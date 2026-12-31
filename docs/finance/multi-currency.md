# Multi-currency accounting

Finance owners, admins, and accountants can retain foreign-currency evidence on existing invoices and vendor bills at `/finance/currencies`. The exchange-rate register remains at `/finance/exchange-rates`. The base currency is THB. Supported document currencies are USD, EUR, GBP, and SGD, each with two decimal places.

## Attach a document currency

1. Create the source invoice or matched vendor bill using the existing THB line and tax amounts. Use the rate preview to calculate the matching THB amount before issuing.
2. Select the unpaid source in **Attach document currency**. Enter the contractual foreign amount and the date of a saved exchange rate.
3. Save the evidence. The conversion must equal the source's retained THB amount. The currency, amount, rate, and date become immutable. Later rate corrections do not change them.

The evidence is an accounting annotation alongside the retained source. It does not rewrite an issued invoice or relabel THB tax lines as foreign amounts. The invoice screen and print view show this annotation. Vendor bills and customer receipts link to the same evidence and balances.

Use plain issued invoices without prior receipts, claims, credit notes, deposits, or withholding. Vendor bills must be matched, approved when required, unpaid, and outside inventory. Split vendor bills retain one currency annotation per category row. A purchase order with existing negative credit or return costs cannot bind. After binding, vendor returns and credits for that purchase order are refused. These restrictions prevent older THB correction commands from bypassing FX accounting.

## Record and reverse a settlement

Enter the foreign amount, settlement date, saved rate date, and bank reference. The settlement date must be in an open operational period. The rate date can precede the settlement date, but the selected saved rate is explicit. The command records bank cash at that frozen rate and reduces the document's original THB carrying value separately.

Partial settlements allocate the remaining carrying value proportionally across remaining foreign units, rounded half up. The final settlement consumes the exact remainder. Each partial must consume and leave at least one satang. Otherwise settle the full remainder. Bank cash must be at least one satang. Exact reversals retain the original rate and both amounts, including when an earlier partial is reversed after a later partial.

Customer payment records store actual bank THB. Invoice allocations store historical carrying THB. FX differences never become customer credit. Vendor partial settlements reduce the outstanding bill balance and appear in cash reports before the final **Paid** status. Ordinary THB receipt, credit, refund, and vendor payment commands cannot settle FX sources.

## Post and revalue

1. Install the existing chart of accounts and lock the applicable operational dates in finance settings.
2. Post the source document, then its settlement journals. The journal follows the existing closed-period workflow. Confirmed draft closes refuse new postings.
3. Save a rate for the exact month-end date. Choose that month end to revalue the document.
4. After the following day is also locked, post the next-day reversal. It copies the original lines with debit and credit exchanged. Complete this reversal before the next revaluation or later settlement journal.

Revaluation uses signed settlements effective through month end. A later reversal does not change the earlier exposure. Zero adjustments retain evidence without an empty journal. Repeating a successful command returns its existing result. Reusing a settlement request key with different evidence is refused. Backdated operations that would change retained revaluation evidence are refused.

FX gain and loss use accounts `4300` and `6300`. Vendor bills post operating expense and input VAT against accounts payable. Customer invoices reuse the existing issued-sales journal. All amounts in journal lines remain THB satang. Financial statements and trial balance include these ordinary journal entries.

## Export the accounting detail

The **Report CSV** export lists documents, settlements, reversals, and revaluations. It includes document currency and amount, dated rate micros, historical THB, bank cash THB, outstanding values, and realized or unrealized differences. Add `?asOf=YYYY-MM-DD` to reconstruct document exposure at a date. Positive gain columns are gains; negative values are losses. Different currencies are never added into a document-currency total.

Automated coverage is in `db/tests/multi_currency_accounting.sql`, the `lib/finance/fx-*.test.ts` tests, and `e2e/multi-currency.spec.ts`. Fixtures are synthetic. The feature does not move money through a bank or file tax returns.

The trusted backend role has read-only access to FX document and settlement evidence for source integrity checks. Direct FX writes and backend execution of FX commands remain denied.
