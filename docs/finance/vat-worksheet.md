# Monthly VAT reports and PP.30 worksheet

Open **Reports > VAT report** as an owner, admin, or accountant. Select a tax month and select **Show**. The page shows three parts:

- **Output VAT report** and **Input VAT report**, one row per document: sequence number, date, document number, party name, tax ID, establishment, value, and VAT, with a total row.
- **PP.30 worksheet**, lines 1 to 12 in form order.
- **Filing status**, where you record that the return was filed.

Download the same figures as CSV or as a native Excel workbook (`.xlsx`, one sheet for the worksheet and one for each report). Use **Print / PDF** to save the displayed report as a PDF. All calculations use integer satang.

The app does not submit a return to the Revenue Department. You file the return yourself, then record the filing here. Have your accountant review the figures before filing. The line arithmetic follows the ordinary monthly credit offset in the [Revenue Department's PP.30 instructions](https://www.rd.go.th/fileadmin/tax_pdf/vat/2568/pp30_010968.pdf). The worksheet does not prepare additional (amended) returns, penalties, or surcharges.

## Source documents

A document counts in the month of its own date:

- Issued invoices and tax invoices, other than drafts and cancellations. Abbreviated tax invoices are grouped by day.
- Customer credit notes, in the month the credit note is issued, even when the original invoice is older.
- Debit notes, in the month the debit note is issued.
- Matched vendor bills and signed vendor credits, by bill date. Purchase totals are checked against the monthly purchase VAT table. Unmatched costs are excluded.

Lines 2-3 show zero-rated and exempt sales as one figure, because a document stores a 0% rate and not the reason for it. Split the figure with your accountant before you complete the form.

Journal posting is a separate step that happens after a period is closed, so the worksheet does not wait for it. A recorded filing requires a closed period, which is when these documents can no longer change.

## Debit notes

A debit note raises the value of an invoice that is already issued. Open the issued invoice, enter the added amount and a reason under **Debit notes**, and select **Draft debit note**. The draft is an invoice for the same customer with one line for the added amount. Review the line, then issue it from the draft page like any other invoice. It is collected, credited, and posted like an invoice. Its printed copy is headed as a debit note and names the original invoice, the value before and after, and the reason.

An issued debit note cannot be re-pointed or have its reason changed. A debit note cannot adjust another debit note.

## Brought-forward credit

Line 10 comes from the previous month's recorded filing. If the previous month has no recorded filing, enter the credit by hand in **Brought-forward credit**. Use that for the first month you file from this app. When the previous filing requested a cash refund, nothing is carried forward.

## Record a filing

1. Close the month in **Finance > Period close**. The filing form appears only for a closed month.
2. File the PP.30 return with the Revenue Department.
3. On the VAT report, enter the filing date and an optional reference. Select **Refund requested** if you asked for a cash refund instead of carrying the credit. Select **Record filing and freeze this month**.

Recording a filing does three things:

- It stores a frozen copy of the reports and the worksheet. The page and both downloads show that copy from then on, not live documents.
- It carries the net excess tax to the next month, unless a refund was requested.
- It keeps the month locked. The finance lock cannot move back before a filed month.

Months are filed in order and without a gap. After the first recorded filing, each filing must be for the month right after the newest one.

## Void a filing record

An owner or admin can void the newest filing record with a reason, for example when it was recorded by mistake. The voided record is kept as history. After the void, the period can be reopened through the normal reopen flow and the month can be recorded again. Voiding the record in the app does not change anything at the Revenue Department.

## Permissions

Owners, admins, and accountants can open the report, download files, and record a filing. Only owners and admins can void a filing record. The database enforces these rules, and each workspace reads only its own filings.

## Limits

- Vendors have no stored establishment code, so that column is empty in the input VAT report.
- The workbook has no cell formatting.
