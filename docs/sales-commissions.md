# Sales commissions

Finance → Sales commissions supports immutable plans for one salesperson or a
team of workspace members. Owners and admins create plans and assign them once to an
issued ordinary invoice before any payment allocation or credit note. Finance
readers (owners, admins and accountants) can view and export the report. Every
database command also requires finance module access and live workspace membership.

A plan lists 1 to 20 members with shares in basis points that total exactly
10000. One member with 10000 is an individual plan. The report has one row per
member: each share is truncated to whole satang and the largest share (lowest
member ID on a tie) absorbs the remainder, so the rows of a team always add up
to the cash received and the commission earned.

Commission is based on paid revenue before VAT. Allocated cash is scaled by the
invoice's pre-VAT base over its amount due, so VAT earns nothing and an invoice
with withholding tax earns on its full base once the net amount due is paid.
A plan may exclude products: paid revenue is further scaled by the share of
line value whose product is not excluded. Lines without a product always count.
A discount is spread across lines by value; with mixed VAT rates this
proportional split is an approximation of the per-line base.

Each plan contains up to 20 marginal tiers, starting at zero and increasing in
integer satang. Rates are basis points: 500 means 5%. The plan's tier basis is
either `invoice`, where tiers apply separately to each invoice's cumulative paid
revenue, or `month`, where they apply to the plan's cumulative paid revenue across
all its invoices in a Bangkok calendar month (same-day invoices are ordered by
invoice ID). A month whose net paid revenue is negative, such as a credit for a
payment received in an earlier month, reverses commission from the lowest tier. For example, 5% on the first
THB 10,000 and 7% above it earns THB 850 on THB 15,000 paid. Round the cumulative
commission once to satang, half up; report the change from the previous day.
Splitting a payment does not change the eventual commission.

Invoices alone and unallocated customer credit earn nothing. The report uses
the existing receipt allocation ledger, including its negative release and
reversal entries. A credit note releases any allocation exceeding the reduced
invoice balance, reversing the corresponding commission. A credit against an
unpaid balance does not reverse commission on cash retained against the invoice.
Receipt reversal removes the remaining allocated amount without double counting
a previous credit. Plans and assignments cannot be edited through the API.

Recognition uses Bangkok calendar dates: the later of allocation creation and
receipt date. Daily net changes prevent arbitrary within-transaction UUID order
from affecting calculations. Reports include prior history when locating tier
positions, then filter by the inclusive requested dates. CSV and screen share
one database report RPC and fail closed on unsafe money or read errors. CSV
retains salesperson IDs for reconciliation and escapes spreadsheet formulas.

Supported invoices have an operational issued snapshot and a positive amount
due, with or without VAT and withholding tax. Assignment rejects drafts,
cancelled invoices, adopted legacy invoices, deposit invoices and invoices that
deduct a deposit. A plan cannot be assigned after a payment or credit note,
because that would change commission in periods already reported. The report
calculates commission owed; it does not record payouts.

Verification: `pnpm exec vitest run lib/commissions`, `pnpm typecheck`, and the fake-data
`db/tests/sales_commissions.sql` pgTAP suite against an isolated migrated
database. The SQL suite exercises the production invoice, payment and credit
commands, marginal and monthly tiers, team splits, product exclusions, VAT and withholding,
reversal periods, permissions and tenant boundaries.
