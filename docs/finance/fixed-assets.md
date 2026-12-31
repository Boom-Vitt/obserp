# Fixed assets

The finance page links to **Fixed assets**. Owners, admins and accountants can register assets, inspect schedules, run monthly depreciation, and post a disposal or write-off. Both the page and database enforce finance access. Members and foreign workspaces cannot read or post assets.

Install the standard chart from settings before posting. Existing installed charts receive the new accounts additively. Custom account names and codes are preserved. This slice uses 1210 for capitalized cost, 1290 for accumulated depreciation, 6200 for depreciation expense, 1120 for disposal bank proceeds, 4200 for gain, and 6201 for loss.

Registration records a unique workspace asset code, name, category, location, acquisition date, cost, salvage value, useful life in months, and method. It does not create an acquisition or opening-balance journal. Record the capitalized asset cost separately in 1210 using the existing journal workflow. There is no imported accumulated-depreciation field. Backdated assets start with their first acquisition month and need each earlier month posted in order.

## Calculation and posting policy

Money is integer satang. The useful life is 1 to 1,200 months. Cost and disposal proceeds are each bounded to half the JavaScript safe-integer limit so combined disposal debits remain exact.

- Straight-line uses cumulative rounded depreciation. For cost 100 satang, zero salvage and three months, charges are 33, 34 and 33 satang.
- Double-declining uses a monthly rate of `2 / useful_life_months` against opening carrying value. It rounds each month, never falls below salvage, and adjusts the last month to salvage. Cost 120,000 satang, zero salvage and four months gives 60,000, 30,000, 15,000 and 15,000 satang.
- The acquisition month receives a full monthly charge. The disposal month receives no charge.
- Monthly charges post at month end into the existing closed operational period. Close the period through month end using existing finance controls first. Zero charges create completion records without empty journals.
- Runs are transactional and sequential. Missing earlier months abort the whole run. Repeating a period skips completed asset-periods. Assets registered later can be included by repeating their earlier monthly runs.
- Register, run, disposal and finance-lock changes serialize on the workspace row. Unique asset-period constraints provide additional replay protection.

## Disposal

Post all eligible months before the disposal month, then enter the disposal date and bank proceeds. Enter zero for a write-off. A disposal cannot precede acquisition or invalidate depreciation already posted in its month or later. Identical retries return the original journal; a changed disposal is refused.

The journal debits bank proceeds and accumulated depreciation, credits original asset cost, and records the difference between proceeds and carrying amount as gain or loss. A cost of 120,000 satang with accumulated depreciation of 25,000 and proceeds of 100,000 produces a gain of 5,000 satang.

These entries join the existing journal audit chain and draft trial balance. The schedule retains planned rows and marks rows cancelled by disposal. Asset terms and postings cannot be edited through the public API. This slice has no revaluation, disposal reversal, tax-on-sale workflow, or day-based proration. It is an operational draft ledger, not signed statutory books or a tax filing.

## Verification

Use a disposable worktree stack with matching isolation metadata. Never run these state-changing fixtures against a real installation.

```sh
pnpm exec vitest run lib/finance/fixed-assets.test.ts lib/finance/fixed-assets-actions.test.ts lib/tax/thai-sme-chart.test.ts
pnpm exec supabase test db --workdir .local-stack "$PWD/db/tests/fixed_assets.sql"
node db/tests/fixed-assets-concurrency.test.mjs
pnpm exec playwright test e2e/fixed-assets.spec.ts
```

SQL fixtures check hand-calculated schedules, rounding and safe limits, sequential runs, retries, balanced journals, zero charges, gain/loss, write-offs, finance roles, assurance, cross-workspace reads and denied direct mutation. The concurrency test uses separate database sessions and checks its exact worktree and container before creating synthetic fixtures. The browser test exercises the built page, including authenticator enrollment, real submit buttons, duplicate runs, disposal and a narrow viewport. Run `pnpm build` first; it also builds the existing raster helper required by the broader unit suite.
