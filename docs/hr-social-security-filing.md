# Prepare the monthly SSF filing file

At `/hr/social-security`, select the contribution month and complete the monthly wage entries. An owner or administrator sets the effective wage floor, cap, employee/employer rates and rounding. Those settings remain operator configuration, rather than hard-coded statutory values.

Set the employer account to exactly 10 digits and the branch to exactly 6 digits. Under **Set filing names and title codes**, enter each employee's registered first name, last name and SSO title code. The published examples are `003` for นาย, `004` for นางสาว and `005` for นาง. Obtain other codes from SSO. Filing names are explicit fields; the application never guesses how to split a display name.

Choose the payment date and download **SSO 1-10 text**. Owners, administrators and accountants with HR access can download. The server refuses missing wages or filing identities, unequal contribution rates, unsupported characters, negative amounts, or field overflow. It never truncates a field. Existing CSV reports still support independently configured employee and employer rates.

The download records a SHA-256 checksum and byte count before returning the file. An audit failure prevents the download. Names and insured numbers are absent from audit summaries. A download does not submit anything to SSO.

## Published layout and compatibility assumptions

Verified on 2026-11-13 against SSO's [program downloads](https://www.sso.go.th/wpr/main/downloads/%E0%B9%82%E0%B8%9B%E0%B8%A3%E0%B9%81%E0%B8%81%E0%B8%A3%E0%B8%A1%E0%B8%95%E0%B9%88%E0%B8%B2%E0%B8%87%E0%B9%86_category_table-list_1_154_0), **Format เงินสมทบ 135 (Text File)**, and its [official XLS archive](https://www.sso.go.th/wpr/assets/upload/files_storage/sso_th/949575a913c647db4f68facd08402585.zip). Positions below are inclusive and one-based. Monetary fields are integer satang, without a decimal separator, padded with zeroes on the left. Name fields are padded with spaces on the right.

| Header positions | Value |
| --- | --- |
| 1 | `1` |
| 2–11 | Employer account |
| 12–17 | Branch |
| 18–23 | Payment date, DDMMYY |
| 24–27 | Wage period, MMYY |
| 28–72 | Employer name |
| 73–76 | Contribution percentage × 100 |
| 77–82 | Insured count |
| 83–97 | Total actual wages |
| 98–111 | Total employee and employer contributions |
| 112–123 | Employee contributions |
| 124–135 | Employer contributions |

| Detail positions | Value |
| --- | --- |
| 1 | `2` |
| 2–14 | Insured number |
| 15–17 | Title code |
| 18–47 | First name |
| 48–82 | Last name |
| 83–96 | Actual wage |
| 97–108 | Employee contribution |
| 109–135 | Spaces |

Years use the last two Buddhist Era digits. The header contains one contribution rate, so the filing download accepts equal employee and employer rates only. Actual wages remain uncapped in the file; contributions use the configured wage bounds and rounding.

The XLS specifies 135 characters but does not specify encoding or line separators. The implementation chooses TIS-620, CRLF, and no BOM for compatibility with the Windows importer. Thai characters and ASCII are accepted; unsupported Unicode is rejected. This encoding choice still needs owner verification with the current importer. Unit tests independently assert all published field positions, Thai byte encoding, Buddhist years, leading zeroes and refusal cases. These tests do not prove portal acceptance.

## Compare payroll and employee records

The employee register extends SSF employee IDs directly. Link an insured employee to their workspace member to compare that member's posted payroll. The comparison includes posted regular and adjustment runs by `period_month`, regardless of payment date. Draft and approved runs are excluded. General staff and callers missing either HR or payroll module access cannot read it.

The comparison shows report and posted amounts for each contribution side. Missing records are blank, rather than zero. Unlinked payroll members remain visible. Payroll currently calculates from salary with its own run settings; the SSF report uses entered wages and its effective policy. Review differences before filing. The comparison never overwrites wages, copies employee records or creates a journal. Payroll's existing posting writes employer expense account `6120` and combined SSF payable account `2160`.

## Verify outside the application

Use synthetic records only for importer and spreadsheet checks. Open the generated text in the current SSO Media/import validation tool without submitting a filing. Confirm encoding, field positions, dates, title codes and totals. If the tool refuses synthetic identifiers or requires a live account, record that limitation and leave live verification to the owner. Do not replace synthetic records with real employee data for these checks.

For the existing CSVs, import as UTF-8 with identifier columns treated as text. Check Thai names, leading zeroes, apostrophe text markers, decimal amounts and formula-like names in each spreadsheet program the owner uses. Program-specific import behavior has not been verified by automated CSV serialization tests.

New-hire and termination downloads are monthly working lists. SSO's [separate registration layout](https://www.sso.go.th/wpr/assets/upload/files_storage/sso_th/d215cc433235b1b4d5b22899a3400aeb.zip) requires additional demographic and office fields absent here. No registration upload or portal submission is generated or claimed.

Run `pnpm exec vitest run lib/hr lib/payroll`. CI also runs `db/tests/hr_social_security_filing.sql` against the full migrated test database. Use no real installation for fixtures.

## Insured-number protection

Ordinary lists and CSV support exports show masked insured numbers. Only an
owner or admin with HR access can download a filing with full numbers, through
an audited reveal. Existing installations must complete the bounded migration
before filing. See [sensitive field storage, migration and key recovery](./sensitive-fields.md).
