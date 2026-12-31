# Payroll

The first slice of #316 provides employee pay setup, a monthly payroll run with review, approval and posting, and a payslip page per employee in Thai or English at `/payroll`. Employees read their own payslips at `/hr`.

Every amount and rate is entered by the workspace. This feature does not calculate progressive income tax, does not certify any statutory rate and does not produce a filing. Check the figures with your accountant.

## Who can do what

The `payroll` module (`payroll:access`) is granted to the owner, admin, accountant and HR roles. Staff and the other job roles do not get it. PostgreSQL enforces every rule below; the pages only hide what a role cannot do.

- A member with the module sets up pay, calculates a draft run, edits overtime hours, discards a draft and prepares an adjustment run.
- Only owners, admins and accountants approve a run, return an approved run to draft, or post it.
- An employee reads only their own payslips, and only from approved or posted runs. This needs no payroll access.
- Tables accept no direct writes. Other workspaces, staff without the module and sessions without the required sign-in assurance see no payroll rows.

## Pay setup and gross-to-net

Each workspace member can have one pay setup: monthly salary, overtime rate per hour, a fixed monthly withholding tax amount, whether social security applies, and up to 20 recurring allowances or deductions. A setup that is not included in payroll runs is skipped.

A regular run for one month takes every included setup and builds one payslip per employee:

- Earnings: salary, each allowance, and overtime pay. Overtime pay is hours for the month times the hourly rate, rounded to the nearest satang. Enter the rate with any multiplier already applied.
- Deductions: social security, the withholding tax amount, and each other deduction.
- Social security uses the rate and salary cap entered on the run: salary up to the cap times the rate, rounded to whole baht with 50 satang rounding up. Allowances and overtime are not part of the base, and there is no minimum base. The employer contribution equals the employee contribution.
- Net pay is earnings minus deductions. A regular run refuses a payslip whose deductions exceed its earnings.

Money is integer satang everywhere. The calculation lives in `lib/payroll/calc.ts` and is covered by fixtures in `lib/payroll/calc.test.ts`. The database derives every payslip total from the stored lines again, so a total can never disagree with its lines.

## Run lifecycle

1. **Draft.** Calculating again re-reads the current pay setups and replaces every payslip. There is one regular run per month.
2. **Approved.** The run and its payslips are frozen, and employees can see their payslips. An approver can return it to draft.
3. **Posted.** Posting writes one balanced draft journal dated the pay date and locks the run permanently. Like every other journal in this ERP, it posts only into a closed finance period, so lock the period through the pay date first.

The journal debits 6110 salaries and wages and 6120 employer social security, and credits 2150 salaries payable, 2160 social security payable, 2140 withholding payable and 2170 payroll deductions payable. Missing accounts are added to the chart when the first run is posted. Paying the net salaries from the bank is not posted by this slice.

A posted run cannot be edited, reopened or deleted, including by direct SQL. Correct it with an **adjustment run**: a separate run for the same month with a reason and signed lines per employee. A negative amount reduces the original line. The adjustment is approved and posted the same way and writes its own journal, with sides swapped where an amount is negative.

## Payslip

`/payroll/runs/<run>/payslips/<payslip>` (payroll staff) and `/hr/payslips/<payslip>` (the employee) return a self-contained page to print or save as PDF, like the quote and invoice documents. `?lang=th` or `?lang=en` picks the language; the default is the reader's interface language. The page is not a withholding tax certificate.

## Checks

Run `pnpm exec vitest run lib/payroll lib/rbac`. `db/tests/payroll.sql` runs with `psql -X -v ON_ERROR_STOP=1` against a disposable database with every migration applied, and covers permissions, tenant isolation, totals, the approval and posting rules, the journal, the lock and adjustment runs. It uses synthetic data only. Never run it against a real installation.

## Follow-up scope

Progressive withholding tax calculation and annual tax forms, social security filings, provident fund, leave and timesheet integration (approved HR overtime already fills the starting hours of a run, see [HR self-service](hr-self-service.md)), mid-month joiners and pro-rating, the bank payment journal and bank transfer files, employee records beyond workspace members (#319), payslip email, API and assistant reads, and the Go operation port remain open under #316.
