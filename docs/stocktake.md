# Stocktake sessions

**Inventory > Stocktakes** runs a counted, reviewed and posted stocktake for one warehouse. Migration `20261202070000_stocktake_sessions.sql` adds it.

## Flow

1. **Start.** Choose a warehouse and a type. A *full count* covers every active stock product, plus any product that still has a balance in that warehouse. A *cycle count* covers the products you choose. Starting freezes a snapshot: each line stores the on-hand quantity and the last stock-ledger sequence for that product in that warehouse. Only one stocktake can be open (counting or in review) per warehouse.
2. **Count.** Scan with the same barcode entry as **Adjust count**, or pick the product and type the quantity. Each line also takes a reason code (count difference, damaged, expired, lost, found, other) and an optional note. *Other* needs a note. If posting will raise stock from zero or below, the line needs a unit cost. Saving a count again replaces it. A single-product **Adjust count** is refused for products in an open stocktake, so the same balance is never corrected twice.
3. **Review.** **Submit for variance review** freezes the counts. The review shows, for each line: snapshot, moves during the count, expected, counted, variance, reason and estimated value, plus the journal that will post. **Reopen counting** goes back to counting. **Cancel** closes the stocktake and posts nothing.
4. **Approve and post.** This posts every nonzero variance once.

## Snapshot rule: movements during the count

```
expected = snapshot + net moves posted after the snapshot, up to when the count was saved
variance = counted − expected
```

Saving a count also stores the net quantity of the stock moves posted after the snapshot sequence, up to that moment. Sales, receipts and transfers made while counting are therefore not variances:

- A sale before the shelf is counted shows up in both the count and the expected quantity.
- A sale after the count shows up in neither.

Posting adds the variance to the balance at posting time, so moves made after the count stay on the ledger. Save each count as soon as it is taken. If a count is written on paper and keyed in after more sales, those sales are treated as having happened before the count.

## Posting

Posting follows the existing inventory posting rule, the one POS uses for cost of goods sold:

- Each nonzero variance appends an `adjustment_in` or `adjustment_out` stock move. The move has source `adjustment`, the session as its source, the stocktake line as its source line, and a note with the stocktake number, reason code and note. Valuation uses the ledger's moving-average cost, or the line's unit cost when stock rises from zero.
- One draft journal is dated today (Asia/Bangkok) and linked by `journal_entries.source_stocktake_id`.
  - Gains: debit 1160 Inventory, credit 5110 Inventory count variance.
  - Losses: debit 5110, credit 1160.
  - Variances with no value post no journal. 5110 is added to the Thai SME chart seed and backfilled for workspaces that already have the chart.
- The posting date must be in an open finance period. A locked period refuses the whole posting, and nothing is written.
- Posting is idempotent. A stocktake posts once, a retry returns the same journal, and posted or cancelled stocktakes are read-only, even for direct database writes.

## Permissions

All writes are database commands. Members can only read the tables, and only inside their workspace with inventory access.

| Command | Requires |
| --- | --- |
| Start | inventory create |
| Count, submit, reopen, cancel | inventory edit |
| First approval, approve and post | inventory approve, plus finance approve for the journal |
| Second-approval threshold | owner or admin (settings management) |

Every command also needs the owner/admin inventory management capability, which the barcode lookup already requires. Each step is written to the audit log.

## Second approver for large variances

Owner decision (#768): a workspace can require a second approver above a value threshold, the way purchase orders use `purchase_approval_threshold_satang`.

- The setting is `org_settings.stocktake_approval_threshold_satang`, set on the Stocktakes page by an owner or admin through `set_stocktake_approval_threshold`. It is off (blank) by default, so a one-person business keeps one approver who posts. Each change is in the audit log.
- When it is set, a session whose total absolute variance value (gains plus losses) is strictly above it needs two different people. One records the first approval (`approve_stocktake`) while the session is in review. Then a different approver posts it.
- `post_stocktake` checks the values it is about to post, at the moving-average cost of the posting. When the check fails, nothing is written. The page shows the same rule from its estimate.
- The first approval covers the counts under review. Reopening counting clears it. The posted session keeps both approvers (`first_approved_by`, `posted_by`), and the posting audit entry names the first approver and the threshold.
