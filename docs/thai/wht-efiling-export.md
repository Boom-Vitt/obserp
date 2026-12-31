# ภ.ง.ด.3 / ภ.ง.ด.53 monthly lists and transfer text

The monthly withholding report lists the withholding recorded on purchases for one payment month, split into ภ.ง.ด.3 (individual payees) and ภ.ง.ด.53 (company payees). It is support data for the person who prepares the return. The app does not file a return, does not sign a 50 ทวิ, and has not been checked by the Revenue Department. The close roadmap, including who files, is [LEGAL_CLOSE.md](../obserp/LEGAL_CLOSE.md).

## Where this runs today (reviewed 2026-12-02)

**The report page and both downloads are not in the shipped app.** `/reports/wht` and `/reports/wht/export` were Next.js routes. Their TypeScript exporter, its tests and the two expected-output fixtures were removed with that runtime, and the earlier Go port of the report was removed with the legacy Go ERP packages. Neither has been rebuilt on the current kernel.

What remains, and is still tested, is the data the report reads:

- Recording and cancelling withholding: `public.record_purchase_withholding` in [purchase_withholding](../../db/migrations/20261103100000_purchase_withholding.sql) and `public.cancel_purchase_withholding` in [purchase_withholding_cancel](../../db/migrations/20261114141300_purchase_withholding_cancel.sql), tested by [vat_wht.sql](../../db/tests/vat_wht.sql) and [vat_wht_fixes.sql](../../db/tests/vat_wht_fixes.sql).
- Payee title, name parts and branch: [wht_payee_metadata](../../db/migrations/20261122100313_wht_payee_metadata.sql), tested by [wht_payee_metadata.sql](../../db/tests/wht_payee_metadata.sql).

The kernel's [finance module](../../obserp/internal/modules/finance/handler.go) carries withholding as integer satang on purchases, expenses and the ledger. It has no monthly ภ.ง.ด. list and no transfer-text download. The rest of this page is the specification the rebuilt report must meet. The layout below has no automated check in this repository until the exporter and its fixtures exist again.

## What the report gives

- **Summary per form.** Income base, tax withheld, number of payees, and number of payment lines.
- **Attachment by payee.** One block per payee and payee branch with working-copy numbers and totals. Payees are matched by tax ID, or by name when the tax ID is missing.
- **Support CSV.** `/reports/wht/export?month=YYYY-MM[&form=pnd3|pnd53]`, unchanged.
- **Transfer text.** `/reports/wht/export?month=YYYY-MM&form=pnd3|pnd53&format=rd`, described below.
- **Cancel.** An owner or admin can cancel a working copy with a reason. A cancelled record is left out of every list, total, and download, and the page shows it in a separate list. Its number is not reused. A record paid in a locked month cannot be cancelled.
- **Payer branch.** The optional `payer_branch=00000` query selects the stored payer branch on the report and both downloads. An empty value includes all branches. Five digits are required. Legacy certificates without a recorded branch stay blank and are excluded when a branch is selected.
- **Payee metadata.** The vendor form stores a title, given name, middle name, surname, and five-digit branch. Display names remain unchanged. Existing vendors are not parsed or backfilled.
- **Tax-ID diagnostics.** Missing and malformed IDs have separate warnings. A formatted ID may contain spaces and hyphens but must contain exactly 13 digits. This is a format check, not taxpayer registration or checksum verification.

Owners, admins, and accountants can open the page and download. Only owners and admins record or cancel. The server checks the role on every request, and the database checks it again.

## Transfer text layout

The file is for the data-transfer step (โอนย้ายข้อมูล) of the Revenue Department's return-preparation program. That step reads a delimited text file, lets you say that the first row holds the column names, and asks you to match each column to a field. The file is built for that step:

- UTF-8 text, no byte-order mark, lines end with CR LF.
- Fields are separated by `|`. A `|`, tab, or line break inside a value is replaced by a space.
- The first row holds the column names. Each later row is one payment line.
- Lines are grouped by payee, then ordered by payment date and working-copy number.

This is a mapped transfer profile, not the fixed SWC submission format. The original attachment columns retain their order. Payer branch, payee branch, and the source income description are appended. Existing RD Prep mappings need these new columns assigned or ignored.

| # | ภ.ง.ด.3 | ภ.ง.ด.53 | Value |
| --- | --- | --- | --- |
| 1 | ลำดับที่ | ลำดับที่ | 1, 2, 3 … |
| 2 | เลขประจำตัวผู้เสียภาษีอากร | เลขประจำตัวผู้เสียภาษีอากร | Digits of the vendor tax ID. Empty when the vendor has none. |
| 3 | คำนำหน้าชื่อ | คำนำหน้าชื่อ | Vendor tax title, or blank. |
| 4 | ชื่อ | ชื่อ | ภ.ง.ด.3: explicit given name. ภ.ง.ด.53: full vendor display name. |
| 5 | ชื่อกลาง | — | Explicit middle name, or blank. |
| 6 | ชื่อสกุล | — | Explicit surname. |
| 7 | ที่อยู่ | ที่อยู่ | Vendor address on one line. |
| 8 | วันเดือนปีที่จ่าย | วันเดือนปีที่จ่าย | `dd/mm/yyyy` with the Buddhist-era year. |
| 9 | ประเภทเงินได้ | ประเภทเงินได้ | See the next table. |
| 10 | จำนวนเงินได้ที่จ่าย | จำนวนเงินได้ที่จ่าย | Baht with two decimals and no thousands separator. |
| 11 | อัตราภาษี (ร้อยละ) | อัตราภาษี (ร้อยละ) | 1, 2, 3, or 5. |
| 12 | จำนวนเงินภาษีที่หัก | จำนวนเงินภาษีที่หัก | Baht with two decimals. |
| 13 | เงื่อนไขการหักภาษี | เงื่อนไขการหักภาษี | Always `1` (หัก ณ ที่จ่าย). The app records only tax deducted from the payment. |

The table numbers identify the ภ.ง.ด.3 positions. ภ.ง.ด.53 omits the two individual-name columns, so its payment fields start at position 6 and its condition is position 11. Both forms then append these columns:

| ภ.ง.ด.3 position | ภ.ง.ด.53 position | Column | Value |
| --- | --- | --- | --- |
| 14 | 12 | สาขาผู้จ่ายเงิน | Stored certificate branch, five digits or blank. Never assigned from the filter. |
| 15 | 13 | สาขาผู้รับเงิน | Vendor branch, five digits or blank. `00000` identifies head office. |
| 16 | 14 | รายละเอียดประเภทเงินได้ | Original income description from the table below. |

| Recorded income type | RD Prep menu label | Source description |
| --- | --- | --- |
| Service fees (40(8)) | ค่าบริการอื่นที่ไม่ใช่ค่าบริการ โรงแรม ภัตตาคารและค่าเบี้ยประกันชีวิต | ค่าบริการ |
| Professional fees (40(6)) | วิชาชีพอิสระ | วิชาชีพอิสระ |
| Contract work (40(7)) | ค่าจ้างทำของ | ค่าจ้างทำของ |
| Rent (40(5)) | การให้เช่าทรัพย์สิน | การให้เช่าทรัพย์สิน |
| Royalty (40(3)) | อื่นๆ | ค่าลิขสิทธิ์ |
| Other | อื่นๆ | อื่นๆ |

No numeric income codes are invented. These labels map the app's existing income categories to the manual's menu. Royalty retains its original description under the other category. The person preparing the return confirms the income treatment.

The retired exporter was pinned by two expected files for fake October 2026 data (`pnd3-2026-10.txt` and `pnd53-2026-10.txt`). Those fixtures were deleted with it. A rebuilt exporter needs equivalent fixtures before this layout can be called tested again; cancellation should keep delegating to the existing database command.

## Published references and test boundary

Verified on 2026-11-13:

- [RD Prep FAQ, item 16](https://efiling.rd.go.th/rd-cms/ask?question=03) specifies UTF-8 for transfer files.
- [RD Prep user manual](https://efiling.rd.go.th/content/download/RDPrep.pdf), printed pages 32 and 43, shows payer branch in the return details. Pages 35 and 46–47 show income menus.
- [Published PND.3 field specification](https://www.rd.go.th/fileadmin/user_upload/WHT/swc1.5.1/format_Media3.pdf) and [PND.53 field specification](https://www.rd.go.th/fileadmin/user_upload/WHT/swc1.5.1/format_Media53.pdf) specify 13-character taxpayer IDs, five-character branches, and decimal payment and tax amounts. The retired tests checked those shared field constraints, separator safety, Buddhist-era dates, UTF-8, and CRLF in this mapped profile.
- [Current SWC format catalog](https://www.rd.go.th/63724.html) also publishes a different version 2 H/D submission layout with six-character payer branches. This download does not implement or claim conformance to that layout.

Fixture equality and shared field checks never proved that RD Prep accepts a file. The owner-only trial import, including actual program version, encoding selection, mappings, and accepted branch widths, is tracked in #547.

## Check before you file

- The layout was written from the program's published user manual. It has not been imported into the program as part of this work. Import the file, read the result screen, and fix what the program rejects before you file.
- A payee with no tax ID, title, or address is exported with those fields empty. Complete them in the vendor record or in the program.
- An individual's legacy display name is split at the first space only when all name-part fields are empty. Complete explicit name parts to remove that fallback. A title typed only into the display name is not parsed.
- Confirm the mapped income category and retained source description in the program before filing.
- Each download writes its SHA-256 checksum to the activity log, the same as the other support files.
