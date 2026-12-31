# HR self-service

Issue #369 provides leave, overtime and benefit claims with approval by the reporting line, plus published HR policies, in Thai and English. Each built-in role can access HR. Module permissions and PostgreSQL RLS still restrict every read and write.

| Page | What an employee does there |
| --- | --- |
| `/hr` | Requests leave, sees the leave inbox, payslips and tax certificates. Administrators set quotas and managers. |
| `/hr/requests` | Requests overtime, claims benefits with a receipt, and decides the requests of the people they manage. Administrators open overtime windows, add benefit types and mark approved claims as paid. |
| `/hr/policies` | Reads the HR policies the workspace published. Administrators publish, edit and delete them. |

## Reporting line

An owner or administrator assigns a workspace member a manager and a leave quota for one calendar year. The manager must be a different member of the same workspace. A quota of zero is valid, so a member can have a manager without leave. That yearly assignment is the reporting line for leave, overtime and benefit claims of that year. A member without an assignment for the year cannot submit a request.

Only the currently assigned manager approves or rejects. Rejection requires a note. No role can approve its own request, and an administrator who is not the manager cannot decide. Changing the manager immediately moves request visibility, receipts and pending reviews to the new manager. The employee can cancel a pending request. Approved requests are final.

## Leave

A request covers one date, a range of dates in one calendar year, or half of one date. Administrators add leave types and a holiday calendar on `/hr/policies`. Types label requests and share the annual balance. Holidays do not consume quota. Saturdays and Sundays consume quota unless the annual policy excludes them. The charged half-day units are saved on submission, so calendar edits do not change existing reservations. Quotas are operator-entered policy values, not statutory advice.

The annual policy also sets monthly accrual and a carry-over cap in half-day units. Both default to zero. Administrators apply credits on `/hr`. Accrual credits completed months in Bangkok time, once per month; future months cannot accrue. Carry-over transfers unused prior-year balance once, up to the destination year's cap, and deducts the same units from the source year. Pending and approved requests reserve the source balance before transfer. Retries cannot add credits twice. Credits require annual assignments, and carry-over requires a completed source year. Accrual and carry policy values lock once credits have been applied. Base quota changes still cannot take the balance below reservations or transferred units. There is no scheduler or statutory entitlement calculation.

Pending and approved requests reserve quota. Quota is counted in half days, so a half-day request needs no fractions. Requests of one employee cannot overlap. Quota reductions cannot go below reserved days after applied credits and transfers. Every command locks the same annual allowance to prevent concurrent overbooking. Leave is not posted to payroll.

## Overtime

An administrator opens an overtime window: a name, a date range and the most hours one request may carry. An employee requests overtime for one work date inside a window, with the hours and the work done. One pending or approved request per work date is allowed. There is no rate, multiplier or legal limit in this module; the hourly overtime rate stays in the employee's pay setup.

Payroll integration (#316): when payroll staff calculate a regular run, an employee without entered overtime hours starts from the hours their manager approved for that month. Payroll staff can change the hours on the run before approval. The read needs payroll access. Approved overtime is not posted by itself.

## Benefit claims

An administrator adds benefit types with a yearly limit per employee, and can deactivate a type. An employee claims an amount for a receipt date and attaches exactly one receipt. Pending, approved and paid claims count toward the yearly limit of that type; rejected and cancelled claims do not. A changed limit applies to new claims only. Payment happens outside this system. An administrator then marks an approved claim as paid. Benefit claims are not posted to payroll or the ledger.

The receipt is encrypted with AES-256-GCM through the installation privacy key before it reaches the database, the same mechanism as [employee documents](hr-employee-records.md). Supported files are PDF, JPEG, PNG, WebP, UTF-8 text and CSV, up to 1 MiB. The server needs a private absolute `OBSERP_DATA` directory for the keys. The receipt table has no direct access. The database releases a receipt only to the employee, the assigned manager and administrators, and writes an audit event for each release. The assistant cannot read receipts.

General expense claims stay at `/expenses` with their existing receipt and cost workflows. Submission requires an assigned manager, using the submission year in Bangkok time. Only the current manager approves or rejects. Owners and administrators can read claims for administration but cannot bypass that manager decision. Another owner or administrator marks an approved expense as paid. Rejection reverses its generated costs. Manager changes immediately move claim and receipt access. The web and mobile approval inboxes and the separate Go expense handlers use the same assignment read and SQL decisions.

## Employee records

Employee records integration (#319): when a member is linked to an employee record, leave, overtime and benefit requests must fall inside the employment period, from the hire date through the termination date. Members without a linked record are not limited.

## Privacy

Owners and administrators can read workspace requests for administration. Other members see their own records and the records they currently manage. Membership removal is refused while an allowance references the employee or assigned manager. Whole-workspace deletion cascades these records. Reasons and descriptions are visible only to the employee, assigned manager and administrators, and are omitted from audit summaries. Avoid putting health details in reasons or descriptions. Privacy classification starts as personal and unverified; this feature does not establish compliance.

## API and AI reads

`GET /api/hr/leave?year=2090` returns session-visible allowances and leave requests for one year. `POST /api/hr/leave` accepts these commands through the same validation and RPC service as the page:

- `submit` with a UUID `id`, `leave_date`, `reason`, and optionally `end_date`, `half_day` or `type_id`. Repeating the same ID and payload returns the original request without another reservation. A changed payload conflicts.
- `configure` with `employee_id`, `manager_id`, `year` and `quota_days`. Only owners and administrators can use it.
- `transition` with request `id`, `status` of `approved`, `rejected` or `cancelled`, and `note` for rejection.

`GET /api/hr/self-service?year=2090` returns overtime windows, overtime requests, benefit types, benefit claims, leave types, holidays, the annual leave policy and published policies. `POST /api/hr/self-service` accepts:

- `submit_overtime` with a UUID `id`, `window_id`, `work_date`, `hours` and `reason`. A repeated ID and payload returns the original request.
- `decide_overtime` and `decide_benefit` with request `id`, `status` and `note` for rejection. `decide_benefit` also accepts `paid` from an administrator.
- `save_window`, `save_benefit_type`, `save_policy` and `delete_policy` for owners and administrators.
- `save_leave_type`, `save_holiday`, `delete_holiday` and `save_leave_policy` for leave labels and calendar/credit policy setup. `save_leave_policy` takes `year`, `exclude_weekends`, `monthly_half_days` and `carry_limit_half_days`.
- `accrue_leave` and `carry_leave` with `employee_id` and `year`, for explicit administrator credit application.

A benefit claim is submitted from the page, because it carries the receipt file. A stable fingerprint of receipt metadata and bytes makes matching retries safe and rejects a changed file under the same claim ID. `GET /api/hr/receipts/<claim id>` downloads a receipt with private, no-store headers.

Workspace and employee identity come from the verified session. Caller-supplied organization or actor fields are rejected. The API enforces module access, MFA and mutation origin checks. Reads disable caching. The read-only AI catalog registers `hr_leave_allowances`, `hr_leave_requests`, `hr_overtime_windows`, `hr_overtime_requests`, `hr_benefit_types`, `hr_benefit_claims`, `hr_leave_types`, `hr_leave_holidays`, `hr_leave_policies` and `hr_policies` behind `hr:access` and the same session RLS. Reads of requests and claims are written to the data access log. The assistant has no approval, payment or payroll command.

Request submissions notify the assigned manager in the existing in-app notification center. Decisions and payments notify the employee. Notifications contain a generic bilingual message and an internal link, without reasons, amounts or receipt content. Existing in-app preferences apply. Reassignment notifies the new manager when pending reviews exist. HR events are excluded from mobile push delivery.

The bundled Next.js ERP serves this workflow. The separate Go operation port returns an explicit 503 for HR API operations until that port implements the same rules.

## Social Security Fund contributions and monthly export (#317)

`/hr/social-security` prepares monthly Social Security Fund working support reports and CSV exports in Thai and English behind `hr:access` plus server-side role gates:

- Owners and administrators configure workspace policies keyed by `effective_month` (`min_wage_satang`, `wage_cap_satang`, `employee_rate_bps`, `employer_rate_bps`, `rounding_mode`, `employer_account_no`, `branch_code`), maintain insured employee records (`hire_date`, optional `termination_date` and `termination_reason`), and record monthly gross wages. No wage cap or contribution rate is hard-coded.
- Owners, administrators and accountants can view the monthly contribution report, new-hire and termination lists for the selected `YYYY-MM`, `GET /api/hr/social-security`, and `GET /hr/social-security/export?month=YYYY-MM&kind=all|contributions|movements` (with `X-Content-SHA256` checksum audit logging). General staff are denied at both the application layer and PostgreSQL RLS.
- CSV digit-only identifiers use a leading apostrophe text marker to retain leading zeros in spreadsheets. Money columns remain numeric THB values. These CSVs are working reports, not official filing upload formats.
- The separate filing download prepares the published SSO 1-10 135-character text layout. It requires explicit filing names and title codes, complete wages, a 10-digit employer account, a 6-digit branch and matching employee/employer rates. See [SSF filing preparation](hr-social-security-filing.md) for field positions, validation, encoding assumptions and owner verification.
- The employee register at `/hr/employees` extends the same `hr_ssf_employees` identities. Names, hire dates and terminations have one source; no synchronization copy is needed.
- Posted-payroll reconciliation compares employee and employer contributions separately for the contribution period, including signed posted adjustments. Both HR and payroll permissions are required. Missing membership links, absent payroll, unrecorded wages and policy differences remain visible. It does not import wages or create another journal. Existing payroll posting records employer expense and the combined contribution liability.
- Downloads do not submit filings to the Social Security Office or establish statutory or privacy compliance. New-hire and termination CSVs remain the requested monthly working lists; they are not the separate demographic registration and termination upload formats.

## Checks

Run `pnpm exec vitest run lib/hr lib/payroll lib/rbac/modules.test.ts lib/rbac/source-scan.test.ts lib/mcp/reader.test.ts`. `db/tests/hr_leave.sql`, `db/tests/hr_self_service.sql`, `db/tests/hr_leave_policy.sql`, `db/tests/hr_expense_reporting_line.sql` and `db/tests/hr_social_security.sql` can also run with `psql -X -v ON_ERROR_STOP=1` against a separate disposable database with all migrations applied. Never run test fixtures against a real installation.

## Operational limits

Leave types share one allowance. Credits are applied explicitly by administrators rather than a background job. Payroll imports approved overtime as a starting value, and staff retain final payroll review. Benefit claims and leave do not create payroll or ledger entries. The module does not infer legal entitlement, overtime rates or reimbursement policy. Configure those values before use.

## Insured-number protection

Ordinary lists and CSV support exports show masked insured numbers. Only an
owner or admin with HR access can download a filing with full numbers, through
an audited reveal. Existing installations must complete the bounded migration
before filing. See [sensitive field storage, migration and key recovery](./sensitive-fields.md).
