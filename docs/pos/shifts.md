# POS shifts and drawer reports

Open **POS > Shifts and cash drawer**. Each owner/admin cashier can open one shift, using a register name and opening cash. Register names are trimmed and case-insensitive. One register can have only one open shift in a workspace. The same server-side finance, inventory, products and clients permissions as cash checkout are required.

While a shift is open, new browser sales carry that shift's ID. Cash sales contribute the invoice amount after discount and tax, excluding change. Cash in/out entries require a positive amount and a reason. These are operational drawer records; they do not post expenses or transfers to the general ledger.

An X report shows current totals without closing the shift. Expected cash is opening cash plus cash sales plus cash in minus cash out minus cash refunds paid from [POS returns](returns.md) while the shift was open. Close with the physically counted cash to save a Z report. Over/short is counted cash minus expected cash, so a negative value is a shortage. The closed report, count and totals are immutable through application and database APIs. The browser can print/save the displayed report. History shows the cashier's latest 100 shifts.

Shift commands are saved in browser storage before submission. After an uncertain response or reload, retry the saved command. Its stable key prevents duplicate opening and cash movements. Closing replays the frozen report only for the same count. A previously completed sale can also replay after its shift closes. Checkout, cash movement and close lock the same shift row, so a concurrent close either includes a committed command or rejects the new command.

Existing unshifted sales remain available when the cashier has no active shift, including recovery of older pending sales. They are not added retrospectively to shift reports. This slice supports existing cash checkout only. Register hardware integration, denomination counts, supervisor cross-cashier reports, and accounting transfers are outside this issue's cash drawer workflow.

## Verification

Synthetic PostgreSQL coverage lives in `db/tests/pos_shifts.sql`. The existing POS browser test covers shift opening, sale and movement recovery after lost responses, cash in/out, X totals, close and persisted Z shortage. Unit coverage checks command validation, exact shift binding, browser storage recovery, authorization and bilingual rendering.
