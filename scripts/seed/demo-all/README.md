# Demo seed loader (synthetic)

Fills the demo workspace's list pages with believable, invented data for the hospital group from
`scripts/seed/hospital-demo` (4 branches: `00000` สำนักงานกลาง and สาขา 1–3, 49 seed staff). No real people,
patients or companies: names are invented and marked as demo data.

Only use isolated QA databases and loopback servers. Former demonstration ports are blocked. Pass the disposable database directory explicitly with `--data`.

- Load the hospital pack first (`scripts/seed/hospital-demo/load.mjs`; `--signup` builds a fresh fixture workspace).
  Its account secrets in `<data>.hospital-demo-accounts.json` are reused here, read only when a selected part needs them (org, planner, data-factory). `--data` defaults to the demo profile.
- Back up the database before a load into the shared demo, and hold the demo-seed lock for both.
- Safe to run twice: every part keys rows by a natural key or a stable id and skips what exists. A second run
  writes nothing (no new rows, no new audit entries).
- Prints one JSON line with row counts per part.

## Parts

Each lane adds `parts/<module>.mjs` exporting `async function seed(ctx)` and, optionally,
`export const after = ["<part>", ...]` for parts it needs first. `org` always runs first; the rest run in
dependency order, ties by name. `seed` returns `{ <what>: <rows> }` for the report.

`ctx`: `orgId`, `orgSlug`, `branches` (`[{ code, name }]`), `people` (user ids by hospital-pack key, plus `owner`
and `qa`), `sql(text, params)` (admin role; `$1..$n` bound as literals, arrays and objects as JSON text),
`json(text, params)` (parses a single JSON result), `claims(userId)` (SQL that acts as that account inside a
transaction, so domain functions see `auth.uid()`; `claims(null)` clears it), `api(method, path, body)` (product
API signed in as the seed workspace admin), `id(...parts)` (stable uuid), `log(...)`.

Prefer product APIs; use SQL only where the kernel has none, and then call the domain functions the app uses.

| Part | Fills | Rows |
|---|---|---|
| `org` | branches, departments, seats, 49 staff, the QA employee | hospital pack layer + 1 |
| `hr` | leave types, holidays, policy, allowances, leave requests since July | 51 allowances, ~103 requests |
| `payroll` | pay setups, 6 approved monthly runs and this month's draft | 51 setups, 7 runs, ~357 payslips |
| `clinic` | 20 restricted charts, care teams, SOAP visit notes | 20 charts, ~39 notes |
| `sales` | invented corporate customers, deals across the pipeline, quotes | 6 customers, 8 deals, 5 quotes |
| `withholding` | paid vendor bills with purchase withholding since July | ~57 certificates |
| `data-factory` | assistant conversations answered from the pack's general articles, through the page's import | 60 conversations, 240 messages |

`data-factory` writes to the Data Factory store of the daemon at `--origin` (the demo profile's own store), so it needs
the daemon running; `--skip data-factory` loads the rest into a database copy. Never use that page's "collect" action
on the demo: it reads the AI sessions of whoever runs the daemon.

## QA employee

`org` adds one synthetic general employee, `qa-employee@demo-hospital.example` (self-service role
`dept_requester` at สาขา 1), for employee-view checks. Its password and TOTP seed are created once and kept only in
`<data>.secrets/qa-employee.json` (mode 0600); never copy them into the repository or a report.

## Demo owner

`clinic` gives the workspace owner the practitioner role and a seat on every demo care team (as the group's
medical director), so the owner's `/clinic-charts` view is not empty; owners otherwise cannot read clinical notes
(#662). `payroll` and `hr` also include the owner, so the owner's self-service page has pay slips and a leave balance.
