# Year-end working pack

Finance users open **Reports → Support reports → Year-end pack**. Owners, admins and accountants can map accounts, save the workspace's fiscal-end month, write notes for the selected year, close or reverse a year, and download comparative working papers. The page, downloads, server actions and database commands enforce workspace and finance permissions.

The default period is the latest completed year ending in the saved month. An explicit year selection remains available. Notes belong to the selected year, even when the default fiscal-end month changes. Notes are plain text and are escaped in printable output.

## Statements and closing

- Statement of financial position with current and non-current asset and liability subtotals.
- Income statement for the selected financial year and the prior year.
- Statement of changes in equity with opening equity, direct movements by equity account, profit or loss and closing equity. Direct movements include contributions, distributions and other adjustments recorded in those accounts. They are not automatically classified as dividends.
- Year-specific preparer notes, account details, mapping completeness and balance checks.

Every used chart account must have a valid statement line before CSV or printable export. Cash-flow grouping on the ledger statements uses those mappings instead of account-code ranges. A used balance-sheet account with no suitable mapping prevents cash-flow preparation and is named in the error.

Closing runs only through an already locked period. It clears outstanding income and expense balances into account 3200. More than 19 nominal accounts produce several independently balanced journals, each with at most 20 lines. A late journal can be swept by another closing command. The settings-row lock serializes closing and reversal commands for a workspace.

Reversal creates opposite lines for every active closing journal in the selected year. It preserves the originals, references each original once, and records the operation in the close activity log. Later closed years must be reversed first. After reversal the year can be closed again. Both closing and reversal entries are excluded from report activity, so closing does not erase the year's income or create artificial cash flow.

CSV and printable HTML use the existing SHA-256 export record. Open **Print / Save PDF**, then use the browser's print command to save a PDF. Desktop uses the same local ERP report. Mobile's **Year-end pack** shortcut opens the paired ERP's authenticated WebView; it grants no permission by itself and requires an available server. No separate native accounting engine is introduced.

## Annual filing handoff

These exports are working papers for the preparer. They are not signed financial statements, a DBD upload file, or evidence of acceptance by an annual-filing portal.

The official [DBD preparation manual](https://efiling.dbd.go.th/efiling-documents/01_ManualFN.pdf), pages 6–10, describes an authenticated, entity-specific Excel package with its Java builder. The package depends on the legal entity and reporting choices. The builder validates that workbook and generates the XBRL ZIP accepted for upload. The [XBRL preparation guide](https://efiling.dbd.go.th/efiling-documents/ExcelXBRLManual.pdf) describes the same conversion process. A generic CSV must not be renamed to ZIP or described as portal-compatible.

The owner and accountant must verify the entity's reporting choices and default mappings, obtain the appropriate official package, transfer synthetic comparative figures into it, and run its validator without submission. Only a published schema or an authorized sanitized template can establish a software export contract. No DBD credentials, entity identifiers, signed statements, template binaries or portal sessions belong in this public repository. Portal upload generation remains unavailable until that contract is established. The owner-only contract and validation steps are tracked in #615.

## Verification

Tests use synthetic workspaces and journals only.

```sh
pnpm exec vitest run lib/finance/year-end-pack.test.ts lib/finance/year-end-pack-load.test.ts lib/finance/financial-statements.test.ts lib/finance/financial-statements-load.test.ts
```

CI's existing `db/tests/year_end_pack.sql` and `e2e/year-end-pack.spec.ts` cover the full stack.
