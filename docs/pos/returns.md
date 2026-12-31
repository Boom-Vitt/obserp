# POS returns and refunds

Open **POS > Returns and refunds**. Type or scan the receipt number printed on the POS receipt. Only sales made through POS checkout are found. The same server-side finance, inventory, products and clients permissions as cash checkout are required, in the server action and again inside every database command.

The receipt shows each line with the quantity sold and the quantity already returned. Enter a whole return quantity for one or more lines, give a reason, and choose whether the goods go back into stock. Clear the restock option for damaged goods: the refund is the same, but stock is not increased. **Calculate refund** shows the exact amount, with the bill discount and VAT prorated from the original receipt. **Confirm return and refund** then does all of this in one database transaction:

- issues a credit note linked to the original receipt, for the returned quantities;
- records a refund against the original receipt using its cash or PromptPay payment method;
- returns the goods to the warehouse they were delivered from, at the original delivery cost, when restock is chosen;
- posts the reversal on the return date: debit sales and output VAT, credit cash for cash refunds or bank account `1120` for PromptPay refunds;
- reverses the original inventory and cost-of-goods-sold posting when goods are restocked. Older deliveries without that posting do not create an unmatched cost reversal.

For PromptPay, complete the bank refund yourself for the displayed amount. Enter the bank refund reference and confirm that you checked the bank account before recording the return. The app records the evidence; it does not send a bank transfer. Changing quantities or recalculating the refund clears the bank confirmation and reference. A bank refund reference cannot be used for another return in the same workspace.

A line can never be returned for more than was sold, counting earlier returns. A receipt can be returned in several partial returns; together they refund exactly the receipt total. The refund is confirmed against the amount the cashier saw, so a concurrent return of the same receipt is refused instead of paying a different amount.

A cash refund paid while the cashier has an open shift leaves that shift's drawer. X and Z reports subtract cash refunds from expected cash. PromptPay refunds credit the bank account and do not reduce drawer cash. A refund with no open shift is not added to any shift report. Closed Z reports never change.

The return command is saved in browser storage before submission. After an uncertain response or reload, retry the saved return. Its stable key replays the first result, so a retry cannot refund twice.

POS receipts still cannot be reversed, credited or cancelled from the finance screens; POS returns is the only correction path. The linked credit note is available to print or save at the register.

The scope of issue #327 is receipt lookup by number or scan, partial or full returns with optional restock, and refunds through the original payment method with a linked credit note. Exchanges, alternate-method refunds, store credit, receiptless returns, customer/date receipt search, supervisor refund limits, cross-cashier reports, and a separate thermal return slip remain outside that scope.

## Verification

Synthetic PostgreSQL coverage lives in `db/tests/pos_returns.sql`: over-return refusal, forged refund amounts, partial and full returns, restock and no-restock stock balances, ledger reversals per account, shift drawer totals, replay, and permissions. `db/tests/pos_completion.sql` covers bank refunds, duplicate references, and exact inventory-cost reversals. Unit coverage checks command validation, browser storage recovery, authorization before dispatch, and bilingual rendering and refund errors.

The unseeded browser CI job runs `e2e/pos-returns.spec.ts` for cash returns, a dropped response and retry, damaged goods, linked credit-note printing, drawer totals, and competing refunds of the same remaining quantity. It also runs `e2e/pos-completion.spec.ts` for PromptPay returns and bank-evidence confirmation.
