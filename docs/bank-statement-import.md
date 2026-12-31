# Bank statement import and reconciliation

Owners, admins, and accountants can import a THB statement at `/finance/bank`.
Choose a stable bank-account label and upload UTF-8 CSV or OFX, up to 256 KB
and 1000 transactions. Reuse the label for the same account. Importing and
reconciling never create receipts, change verification, or post journals.

## CSV and OFX

CSV columns, in order, are `date,amount,reference`. Dates use `YYYY-MM-DD`.
Amounts are signed THB decimals with up to two decimal places and no thousands
separators. Negative amounts are money out. References are required, limited to
200 characters, with quoted commas and escaped quotes supported.

OFX supports one THB bank statement per file, in OFX 1.x SGML or 2.x XML form.
`DTPOSTED` is converted to the Bangkok calendar date, using GMT when an offset
is absent. `TRNAMT` supplies the signed amount. The reference is `REFNUM`, then
`CHECKNUM`, then `FITID`. FITIDs must be present and unique within the file.
Multiple accounts, non-THB currency, corrections, pending, investment and credit
card statements, declarations and custom entities are rejected rather than
silently imported. No external entity or network request is evaluated. Support
follows the [FDX OFX Banking Specification 2.3](https://financialdataexchange.org/common/Uploaded%20files/OFX%20files/OFX%20Banking%20Specification%20v2.3.pdf)
transaction fields and date/time defaults. Synthetic CSV and OFX examples are
in `lib/finance/fixtures/`.

Invalid input rejects the entire import. The raw file and OFX account identifier
are not stored. Retrying the same normalized date/amount/reference lines under
the same account opens the original report, even after renaming or reordering
rows. Duplicate CSV rows are retained. Overlapping exports with different sets
of transactions remain separate statements and should be reviewed before import.

## Editable matching rules

Each account remembers a date window of 0–31 inclusive days and an exact or
normalized reference rule. Normalized references ignore ASCII letter case,
ordinary spaces and hyphens. Amounts always match in integer satang without a
tolerance. Edit rules in **Saved matching rules**, or select them when importing.
The import form loads saved defaults when selecting an existing account label.
Each statement snapshots its rules. Later edits and retries do not rematch
historical statements.

Auto-match requires exactly one available target and no competing line in the
same statement. Positive lines use verified, unreversed customer receipts.
Negative lines use the net amount and run number of recorded vendor payment
runs, including withholding deductions. Unverified receipts, reversals, zero
net runs, already allocated targets and ambiguity stay unmatched. Receipts and
vendor payment runs have no bank-account identity; users must review the result.
Standalone paid costs do not identify a payment run and are not auto-matched.

## Manual selection, split and report

Every unmatched line has **Manual match or split**. Select one or more whole
receipts or vendor payment runs. The selected amounts must total the line exactly
and share its direction. Targets must be within the statement's date window.
Explicit selection may use different references, allowing users to resolve
ambiguous receipts or combined transfers. A target is allocated in full once;
partial reuse across several bank lines and fee creation are not supported.
Record separate evidence outside this import flow if it is needed.

Allocations preserve the original statement line. Reconciled lines cannot be
matched again or given close notes. Bank queues, cash-close totals, loose-receipt
counts, month-end checklists and close summaries recognize completed splits and
outgoing matches. Explanations still leave a line unreconciled.

The statement report lists all lines and allocations, including unmatched lines.
**Download full report CSV** exports the entire statement regardless of the
current month/queue filters, with account, rule snapshot, original amount in
satang, status, note, target type/ID and allocation amount. Split lines repeat
original line evidence once per allocation; sum allocation amounts, rather than
repeated source amounts. Spreadsheet formula prefixes are escaped.

All commands enforce finance membership, session assurance and workspace scope
in the database as well as the server. Tenant foreign keys, workspace locks,
line locks, receipt locks and unique allocation constraints prevent reuse.

## Verification

Use an isolated development stack with synthetic data only.

- `pnpm exec vitest run lib/finance/bank*.test.ts lib/finance/cash-truth.test.ts lib/finance/close-summary.test.ts lib/finance/close-checklist-load.test.ts lib/finance/close-summary-actions.test.ts lib/audit/crosscheck-query.test.ts`
- `pnpm exec supabase test db --workdir .local-stack "$PWD/db/tests/bank_statement_import.sql" "$PWD/db/tests/bank_statement_reconciliation.sql"`
- `node scripts/test-bank-statement.mjs` checks actual concurrent imports, retries, manual matching and split allocation.
- `pnpm exec playwright test e2e/bank-statements.spec.ts` checks production CSV/OFX import, saved rules, ambiguous selection, split, report download and a narrow viewport.
- Standard web lint, typecheck, unit tests and production build gates apply.
