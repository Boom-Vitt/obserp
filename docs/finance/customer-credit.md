# Customer credit holds

Each customer can have a credit limit in satang, payment terms in days, an
overdue threshold and a warning or blocking policy. Owners and admins manage
these terms. Existing customers default to warnings without configured limits.

Credit exposure counts issued, unpaid receivables net of verified receipts
and credit notes. Quotes and drafts are checked individually against that
position. They do not reserve credit. Invoice issuance locks the customer and
rechecks the final receivable position, so two concurrent issuances cannot
spend the same available credit. A fully paid cash checkout adds no credit
exposure.

The server checks creation, customer and amount edits, priced line changes
and first issuance. Atomic line saves, quote conversion and recurring billing
check their final totals. A rejected command rolls back its document changes,
conversion quantities and recurring schedule advancement. Scheduled service
account billing observes the same holds.

Owners and admins can supply a reason of 5 to 500 characters for a blocked
operation. The reason and actual credit snapshot join the customer's history.
An approval applies only to that actor, customer and document operation. A
creation approval cannot authorize a later issuance. Retrying a completed
conversion, billing occurrence or issuance recovers its existing result.

The warning and override controls support Thai and English. Database guards
also protect direct API writes. Existing RPC signatures remain available;
reason-bearing overloads perform approval and mutation in one transaction.

Regression checks use synthetic data in `lib/credit`,
`db/tests/customer_credit.sql`, `db/tests/pos_checkout.sql` and
`db/tests/customer-credit-concurrency.test.mjs`. Run SQL checks only on
an isolated test stack. The concurrency check waits on an actual customer
lock before committing the first issuance and verifies the second is refused.
