# POS checkout

Issue #324 extends the existing checkout, shifts and return commands. The web UI is available in Thai and English. Keyboard barcode scanners use the product search field. A product barcode matches before an SKU; both match before name search. Customer member codes belong to the existing customer record and are unique within the workspace. Set them in the customer editor. Codes use letters, digits and hyphens; there is no points or reward scheme.

## Discounts and payment

Line discounts are THB **per unit**. The server subtracts the discount from the current product list price, then applies the existing bill-discount and VAT allocation. The effective unit price freezes in the issued invoice snapshot. Partial returns use the same remaining-balance rounding as existing credit notes, so the final return consumes the exact remaining amount.

Cash checkout retains the durable browser queue and command key. PromptPay requires an online server quote, an explicitly configured recipient, a bank transaction reference and operator confirmation that the exact amount arrived. Changing the cart, discounts, customer, branch or configured recipient clears the QR and confirmation. The server reprices the cart and rejects stale recipient or amount evidence. A normalized transaction reference cannot fund a second POS sale.

PromptPay recipient settings are independent of the seller tax ID. The existing encoder implements tag29 credit transfer with the PromptPay AID and a tax/national ID or mobile proxy, currency764, amount and CRC. The primary format reference is the [Bank of Thailand Thai QR Code Payment Standard](https://www.bot.or.th/content/dam/bot/documents/th/our-roles/payment-systems/about-payment-systems/ThaiQRCode_Payment_Standard.pdf), section2.3. Generating a QR does not validate registration or confirm a bank transfer. This feature performs manual bank confirmation, not automatic bank reconciliation.

## Separate payment reviewer

When the workspace requires a different reviewer, checkout stores a pending command without an invoice, payment, stock movement or journal entry. Another authorized person opens POS and checks the actual payment evidence before approving. Approval rechecks the original cashier's active membership and permissions, current prices, recipient and original shift, then posts atomically. Rejection creates no sale. A cashier cannot self-approve. Pending commands prevent shift closure. Retry uses the original command key and cannot post twice.

## Receipts and returns

VAT goods issue the existing abbreviated tax invoice with the selected branch. Non-VAT sales issue the existing operational document. Printing uses the immutable issued snapshot. Sending attaches a complete printable HTML receipt copy to the customer's first on-file contact address through the existing email provider. It does not send an ERP-login link or enable the client portal. Delivery uses a stable provider idempotency key. An unconfigured provider produces an explicit message and no network request. Settled receipts omit payment QR codes; partially unpaid documents show only the amount still outstanding.

Use POS returns for corrections to a completed sale. Cash returns refund cash; PromptPay returns require the operator to complete and confirm the bank refund and record its reference. Cash-drawer totals exclude bank receipts and bank refunds. Finance cancellation and independent payment reversal remain blocked because POS returns preserve the linked document, stock and GL corrections.

## Accounting boundary

The existing sales and receipt journals remain linked to their invoice and payment. Cash receipts debit1110; PromptPay receipts debit1120. New POS deliveries debit5100COGS and credit1160Inventory using each stock movement's exact recorded value. Actual restocks reverse those values with the existing cumulative return rounding. Damaged goods without restock do not reverse inventory or COGS. Each stock movement can post once. Existing closed-period posting functions retain their rules.

The standard chart now includes1160Inventory. The migration adds it to existing standard charts that have5100, without replacing an existing account. This is prospective POS accounting. It does not reconstruct historic stock journals or opening inventory balances. Returns of older POS deliveries without COGS journals do not invent COGS reversals. Reconcile opening inventory and any other inventory workflows before relying on a complete inventory GL balance.

## Verification and owner checks

Automated checks use synthetic products, members, transfers and recipients only. They cover exact discounts and VAT, fractional moving-average costs, partial returns, bank versus cash accounts, staged approval/rejection, replay, stale input and tenant permissions. The production browser fixture enrolls two separate synthetic actors and checks actual pending-to-approved checkout, ABB printing and unconfigured receipt delivery.

Owner verification follow-up #553 tracks actual registered bank recipient recognition and controlled receipt delivery. No actual bank transfer, customer message, external credentials or production migration is part of these automated checks.
