# ERP and hospital route permissions

Every route requires a verified workspace session. Each action requires the same module’s access grant. Paths in the table start at `/api/v2/`.

| Method | Path | Required permission |
| --- | --- | --- |
| POST | `erp/accounting/bank-reconcile` | `finance:edit` |
| POST | `erp/accounting/depreciation` | `finance:create` |
| POST | `erp/accounting/fixed-assets` | `finance:create` |
| POST | `erp/accounting/journal-entries` | `finance:create` |
| POST | `erp/accounting/payments/release` | `finance:approve` |
| POST | `erp/accounting/periods/close` | `finance:approve` |
| POST | `erp/hr/leave` | `hr:create` |
| POST | `erp/hr/payroll-2026/calculate` | `payroll:access` |
| POST | `erp/hr/payroll-2026/prepare` | `payroll:create` |
| POST | `erp/hr/payroll-2026/save` | `payroll:approve` |
| POST | `erp/ops/cmms/work-orders` | `cmms:create` |
| POST | `erp/ops/helpdesk/tickets` | `tickets:create` |
| GET | `erp/overview` | Per-field module access (below) |
| POST | `erp/supply/fefo-allocate` | `inventory:edit` |
| POST | `erp/supply/goods-receipts` | `inventory:create` |
| POST | `erp/supply/purchase-orders` | `purchases:create` |
| GET | `erp/supply/recall` | `inventory:access` |
| POST | `erp/supply/three-way-match` | `finance:edit` |
| POST | `hospital/df/calculate` | `doctor_fees:access` |
| POST | `hospital/df/statements` | `doctor_fees:create` |
| POST | `hospital/his-ingest` | `hospital_finance:create` |
| POST | `hospital/longstay/amortise` | `longstay:edit` |
| POST | `hospital/longstay/contracts` | `longstay:create` |
| POST | `hospital/longstay/void-amortisation` | `longstay:approve` |
| GET | `hospital/overview` | Per-field module access (below) |
| POST | `hospital/pharmacy/dispenses` | `pharmacy_stock:edit` |
| POST | `hospital/vat/apportion` | `mixed_vat:access` |
| POST | `hospital/vat/periods` | `mixed_vat:create` |

## Overview fields

| ERP block | Access grants for its fields |
| --- | --- |
| Accounting | `finance` |
| Supply chain | `inventory` for stock, receipts and movements, `purchases` for orders and quotations, `finance` for vendor bills and match results |
| Operations | `cmms`, `tickets`, `projects`, `manufacturing`, `fleet`, each for its own records. A group CFO with `reports:access` can also see work order and ticket counts. |
| HR | `hr` for staff and leave, `payroll` for salaries and payslips, `rosters`, `credentialing`, `subscriptions` and `dms` for their own records |

Hospital finance summaries include only sites for which the actor can read every contributing department. The consolidated total uses the same selection. Hospital overviews require the corresponding module to show VAT results, doctor fees, pharmacy stock, longstay contracts or workflow history.

## Write signatures

The server records the authenticated maker with each PO, vendor bill and payroll draft. A goods receipt requires a different user from the PO maker. Payment release takes `po_no` and `bill_no`, requires a matched bill and checks the approver’s finance limit. An accepted release posts one journal entry. A record with unknown historical authorship cannot pass a maker-checker test.

Payroll preparation and approval accept the same `period` and `lines`. The approver must submit the exact saved draft. A payroll specialist’s draft requires a different user with an active HR manager, accounting manager or group CFO grant and payroll approval permission.
