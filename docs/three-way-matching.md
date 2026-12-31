# Vendor bill matching and approval

Vendor bills compare every currently unbilled received PO line with the invoice quantity and unit price. Finance settings has independent quantity and price percentage tolerances, each from 0 to 100% in 0.01% increments. Both default to 1%; the upgrade copies each workspace’s previous shared threshold into the new price setting, preserving its existing policy. Both thresholds are frozen on each bill. A difference exactly at the tolerance passes. A difference above or below the tolerance requires a variance reason.

New bills retain their match status and receipt document references when created:

- **Matched** means the PO was fully received and the invoice was within tolerance.
- **Partial** means the PO was not fully received, but the invoice for its current receipts was within tolerance. The bill can be paid.
- **Variance** means a quantity or price difference exceeded tolerance. The bill is held for approval.

An owner or admin opens the purchase order or vendor page and selects **Approve variance**. Approval records the actor, timestamp, and audit entry. The reason entered while creating the bill does not approve payment. The database rejects payment of an unapproved variance bill, including direct API updates. Approval retries do not create duplicate audit entries.

The status describes the evidence at bill creation. Later receipts do not rewrite earlier bill snapshots. Each line stores `receipt_allocations` with receipt document IDs and quantities totaling its `expected_quantity`. The vendor’s invoice quantity is preserved separately, including quantity variances. Allocation consumes available receipt quantities in creation-time/ID order after subtracting immutable allocations on earlier bills. Receipts created in the same transaction cannot reuse quantities already allocated. Returns of billed goods retain their original receipt evidence; returns of unbilled goods are skipped before allocating another bill. Credit notes do not release original receipt capacity. Existing received-quantity consumption and return-credit accounting remain in use.

The purchase and vendor bill tables expose receipt quantities, printable receipt links, and frozen tolerance values. Historical snapshots are visibly marked unresolved until reviewed. The purchase page provides an owner/admin reconciliation form with the order’s existing receipt documents. Each original bill line must be fully covered by receipt quantities belonging to that workspace, PO and line, with sufficient capacity and creation time no later than the bill. A reason and audit entry are required. Reconciliation is idempotent and preserves match status, approval, invoice amounts and payment history. It records receipt evidence only; it does not claim to reconstruct the original matching decision.

New billing of a line with unresolved earlier bill evidence is rejected until that evidence is reconciled. Missing receipt documents or bill line snapshots are never invented. Where original documents are absent, the historical evidence remains unresolved and an operator must recover reliable source records before further billing of the affected line. Existing payments remain unchanged.

The forward migration classifies historical variance bills from their stored variances. Unpaid historical variance bills require approval. It preserves already recorded payments. Historical nonvariance bills retain the matched classification because receipt timing cannot be reconstructed reliably. Historical receipt links are not fabricated. Vendor credits and internal return adjustments retain their existing workflow.

VAT must remain consistent with the matched base and the existing rounding bounds. The declared total must equal base plus VAT. This feature does not relax those checks.
