# Salary withholding tax

Open **Payroll > Progressive tax declarations and salary tax reports**. Choose the calendar year in which payments are made.

## Declarations

Each employee starts with the fixed withholding amount from their pay setup. To calculate tax instead, save an annual declaration with **Progressive estimate** selected. Enter verified additional annual allowances and the employee's 13-digit tax ID. The tax ID is checked for length and digits, not verified against an external registry.

Under **Filing identity and previous employer**, enter the employee's title, first name, last name and address, and any income, tax and social security from a previous employer in the same year. Take the previous-employer amounts from that employer's 50 bis certificate. They are used for the tax calculation only and never appear in this workspace's reports, files or certificates.

Saving a declaration does not change existing payslips. Calculate a new run or recalculate a draft to apply it. The declaration year comes from the payment date, even when the payroll period is in a different year. Approval and posting retain the existing payroll controls.

## How withholding is calculated

The progressive calculation reconciles with the whole year at every payment:

1. Income already paid in the year is the previous-employer income plus every approved or posted payslip paid on or before this run's pay date, including adjustment runs.
2. The year is projected as that income plus this payment's recurring pay (salary and recurring allowances) for every payment left in the year. Payments left count the pay month through December, so an employee who starts in July is projected over six payments.
3. The projection is reduced by salary expenses of 50%, capped at THB 100,000, the THB 60,000 personal allowance, social security (paid so far plus this month's contribution for each payment left) and the declared additional allowances. Additional allowances must exclude amounts already deducted here.
4. Tax follows the progressive schedule: thresholds of THB 150,000, 300,000, 500,000, 750,000, 1,000,000, 2,000,000 and 5,000,000, with rates of 0%, 5%, 10%, 15%, 20%, 25%, 30% and 35%.
5. Tax still owed, after tax already withheld, is spread evenly over the payments left and rounded half up to a satang.
6. One-off pay in this run (overtime and a bonus entered on the draft run) is taxed in full in this payment: the tax on the projection with the one-off pay, less the tax without it.

The last payment of the year therefore withholds exactly what is still owed. When more was withheld than the year requires, withholding is zero and the surplus is first set against tax on one-off pay. The system does not refund over-withheld tax through payroll. The employee claims it on their own return, or an accountant corrects it with an adjustment run.

Enter a bonus on a draft regular run, next to the overtime hours, then recalculate. It appears on the payslip as a separate earning line.

Earlier runs of the year must be approved or posted before the next run is calculated, otherwise their amounts are not counted. A month with two payments counts both in the same number of payments left.

The schedule and standard deductions follow the [Revenue Department's published income tax changes](https://www.rd.go.th/59668.html), checked on 12 November 2026. The [Revenue Code section 50](https://www.rd.go.th/english/37749.html) describes withholding from payments. An accountant must review other income, allowance eligibility and contribution ceilings.

## Revenue Department filing files

The **Revenue Department filing files** card downloads:

- a monthly PND.1 text file for a payment month,
- an annual PND.1 Kor text file for the payment year,
- the fund file that accompanies PND.1 Kor, with each employee's social security contributions.

The text files follow the Revenue Department's central data format for PND.1, PND.1 Kor and PND.1 Kor Special, version 2.0 dated 16 June 2025, and the fund file layout version 1.0 dated 17 February 2023. Both are published on the [format page](https://www.rd.go.th/63724.html) and were checked on 13 November 2026. Each file has one header record and one detail record per employee, separated by `|`, in UTF-8 with CRLF line ends. File names follow the published pattern, for example `PND1_<payer tax ID>_<branch>_<Buddhist year>_<month>_00_00.txt`.

The files state income under section 40 (1), tax withheld at source, a tax rate of 0.00 because salary tax is progressive, and an ordinary (not additional) filing submitted as a file. Enter the registration reference or user ID that the Revenue Department gave you; it is written into the header. Monthly files use each employee's latest payment date in the month. Annual files use 31 December. Characters that the format reserves are removed from names and addresses, and a slash in a house number becomes a hyphen. The branch number is `000000` for the head office. A branch label in VAT settings that is one to six digits, such as `00001`, is used as the branch number. A month whose posted payments net to a negative amount, such as an adjustment-only month, produces negative amounts, which the format allows; ask your accountant how to file that correction.

A file is refused until the business tax ID is set in the business profile and every paid employee has a tax ID, first name, last name, district, province and postal code. Payroll records only social security, so the fund file states 0.00 for the other two funds.

The system prepares these files. It does not file the return. Load the file into the Revenue Department's program or filing channel, check the totals there, and file from there.

## Annual withholding certificates (50 bis)

Owners, admins and accountants issue an employee's annual certificate from the **Worksheets and 50 bis certificates** card by entering the signer's name and position. Issuing copies the payer's legal name, tax ID and address, the employee's name, tax ID and address, and the year's posted income, withheld tax and social security into a new record with the next running number of that year. The database calculates the totals from posted payslips, and the record cannot be edited or deleted.

If totals or identities change later, issue again. The new certificate gets the next number and the earlier one is marked as replaced. Issuing again with nothing changed returns the existing certificate.

The printable page carries the entries of the section 50 bis form in two copies for the employee, in Thai or English, with the tax amount in Thai words. Print it and have the authorised person sign. The system stores no signature image.

Employees open their own certificates under **HR > My withholding tax certificates (50 bis)**. They see only certificates issued for themselves.

The annual certificate **preview** is a working copy from current data and is not an issued certificate.

## Review worksheets

Choose a payment month to download a PND.1 CSV worksheet, or download the selected year's PND.1 Kor CSV worksheet.

All reports use frozen payslip amounts from posted runs. They include signed posted adjustment runs by their payment date. Draft and approved runs are excluded. Reports include employees with zero withholding and retain negative corrections. Employer contributions are excluded from employee social security totals. Reports fail if any source cannot be read, instead of returning partial totals.

The CSV is UTF-8 with a BOM, CRLF separators, exact two-decimal THB amounts and spreadsheet formula protection. Thai and English headers follow the selected UI language. Rows sort by employee ID. The displayed name comes from the latest paid frozen payslip, ordered by run ID when payment dates tie.

## Access and checks

Pages, exports and save actions require the payroll module. PostgreSQL independently checks membership, session assurance and `payroll:access`. Issuing a certificate also requires an owner, admin or accountant role. Declarations, identities and certificates are written only by guarded database functions. Employees read their own certificates through a function that returns only their rows. Exports and staff certificate views are written to the personal-data access log. Audit summaries omit identities and amounts. The privacy registry marks the new columns as requiring review; this is not a privacy compliance claim.

Run `pnpm exec vitest run lib/payroll` for the calculation fixtures, the Revenue Department golden files in `lib/payroll/__fixtures__`, certificate rendering, report reads, routes and bilingual page rendering. `db/tests/payroll.sql` covers identity constraints, certificate totals, numbering, immutability, role and tenant denials, employee self-service and audit contents alongside the existing payroll database checks. Run it only on an isolated test database with migrations applied.

The filing files and the certificate print are tested against the published specifications, not against the Revenue Department's own program. Verify one real period with your accountant before relying on them.
