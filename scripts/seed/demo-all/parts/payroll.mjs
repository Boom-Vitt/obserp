// Payroll for every seed employee, the QA employee and the workspace owner: a pay setup each and one regular run
// per month for the six months before the current one (calculated by the payroll specialist, approved by the CFO),
// plus this month's run as a draft. Approved runs feed self-service pay slips. Amounts are entered demo figures:
// salary, position allowance, night-shift overtime for ward staff, social security 5% capped at ฿750 and a monthly
// withholding estimate. Nothing here is posted to the ledger.
export const after = ["org"]

// Monthly salary in baht by seed key; anyone not listed (QA employee included) earns the general-staff rate.
const SALARY = {
  owner: 180000, kbadmin: 65000, exec: 220000, cfo: 185000, hrdirector: 110000, hrofficer: 32000, payroll: 36000, training: 30000,
  finmanager: 95000, apofficer: 30000, itmanager: 90000, helpdesk: 26000, dpo: 70000, purmanager: 75000, buyer: 27000,
  qualitymgr: 80000, doccontrol: 26000, auditor: 52000, nursedirector: 120000, nurseb1: 32000, opdnurseb1: 30000,
  erheadb1: 52000, icunurseb1: 36000, ornurseb1: 34000, labb1: 30000, radb1: 29000, pharmb1: 65000, engb1: 48000,
  hkb1: 18000, secb1: 17000, receptionb1: 17500, siteexecb2: 160000, nurseb2: 42000, erb2: 27000, pharmb2: 48000,
  transportb2: 22000, laundryb2: 13000, contactb2: 18500, siteexecb3: 155000, employee: 13500, kitchenb3: 14000, driverb3: 15000,
  doctorb1: 130000, wardheadb1: 45000, pharmacistb1: 42000, billingb1: 24000, claimsb1: 26000, cashierb1: 18000, finleadb1: 70000, wardnurseb2: 31000,
}
const GENERAL = 15500
const ALLOWANCE = { exec: 30000, cfo: 20000, siteexecb2: 20000, siteexecb3: 20000, nursedirector: 15000, hrdirector: 10000, finmanager: 8000,
  itmanager: 8000, qualitymgr: 6000, purmanager: 6000, erheadb1: 5000, pharmb1: 5000, owner: 30000 }
const NIGHT_SHIFT = new Set(["nurseb1", "icunurseb1", "ornurseb1", "erheadb1", "nurseb2", "erb2", "labb1", "radb1", "secb1", "wardnurseb2"])

const satang = (baht) => Math.round(baht * 100)
// Annual Thai personal income tax on employment income: half as expenses up to ฿100,000, ฿60,000 personal allowance,
// the year's social security, then the progressive brackets. Spread evenly over twelve months.
export function monthlyWithholding(monthlyGross, monthlySSF) {
  const annual = monthlyGross * 12
  let net = annual - Math.min(annual * 0.5, 100000) - 60000 - monthlySSF * 12
  const brackets = [[150000, 0], [300000, 0.05], [500000, 0.1], [750000, 0.15], [1000000, 0.2], [2000000, 0.25], [5000000, 0.3], [Infinity, 0.35]]
  let tax = 0, floor = 0
  for (const [top, rate] of brackets) {
    if (net <= floor) break
    tax += (Math.min(net, top) - floor) * rate
    floor = top
  }
  return Math.round(tax / 12)
}

// Months as YYYY-MM-01, oldest first: the six before this one and this one (Asia/Bangkok).
function months(now = new Date()) {
  const local = new Date(now.getTime() + 7 * 3600 * 1000)
  const out = []
  for (let k = 6; k >= 0; k--) {
    const d = new Date(Date.UTC(local.getUTCFullYear(), local.getUTCMonth() - k, 1))
    out.push(d.toISOString().slice(0, 10))
  }
  return out
}
// Pay day: the 25th, moved back to Friday when it falls on a weekend.
function payDay(month) {
  const d = new Date(month + "T00:00:00Z")
  d.setUTCDate(25)
  while ([0, 6].includes(d.getUTCDay())) d.setUTCDate(d.getUTCDate() - 1)
  return d.toISOString().slice(0, 10)
}

export function payslip(key, employeeId, month) {
  const salary = SALARY[key] ?? GENERAL
  const allowance = ALLOWANCE[key] ?? 0
  // Night shifts vary by month: 0-3 eight-hour shifts at 1.5x the hourly rate (salary / 30 days / 8 hours).
  const shifts = NIGHT_SHIFT.has(key) ? (Number(month.slice(5, 7)) + key.length) % 4 : 0
  const overtime = Math.round(shifts * 8 * (salary / 30 / 8) * 1.5)
  const gross = salary + allowance + overtime
  const ssf = Math.min(Math.round(Math.min(gross, 15000) * 0.05), 750)
  const wht = monthlyWithholding(gross, ssf)
  const lines = [
    { type: "earning", code: "salary", label: "เงินเดือน", amountSatang: satang(salary) },
    allowance && { type: "earning", code: "allowance", label: "ค่าตำแหน่ง", amountSatang: satang(allowance) },
    overtime && { type: "earning", code: "overtime", label: `ค่าล่วงเวลาเวรดึก ${shifts} เวร`, amountSatang: satang(overtime) },
    { type: "deduction", code: "social_security", label: "ประกันสังคม 5%", amountSatang: satang(ssf) },
    wht && { type: "deduction", code: "withholding_tax", label: "ภาษีหัก ณ ที่จ่าย", amountSatang: satang(wht) },
    { type: "employer", code: "social_security", label: "ประกันสังคมส่วนนายจ้าง 5%", amountSatang: satang(ssf) },
  ].filter(Boolean)
  return { employeeId, overtimeMinutes: shifts * 480, lines }
}

export async function seed(ctx) {
  const { people } = ctx
  const employees = Object.entries(people)
  const maker = people.payroll, checker = people.cfo
  if (!maker || !checker) throw new Error("payroll: the hospital pack's payroll specialist and CFO accounts are missing")

  // Pay setups: set once; a re-run leaves an existing setup alone.
  const setups = employees.map(([key, id]) => {
    const p = payslip(key, id, "2026-01-01")
    const amount = (code) => p.lines.find((l) => l.type === "deduction" && l.code === code)?.amountSatang ?? 0
    return [id, satang(SALARY[key] ?? GENERAL), satang(((SALARY[key] ?? GENERAL) / 30 / 8) * 1.5), amount("withholding_tax"),
      ALLOWANCE[key] ? [{ kind: "allowance", label: "ค่าตำแหน่ง", amountSatang: satang(ALLOWANCE[key]) }] : []]
  })
  await ctx.sql(`begin; ${ctx.claims(maker)}
    ${setups.map((_, i) => `select public.payroll_set_pay_setup($1, $${i * 5 + 2}, $${i * 5 + 3}, $${i * 5 + 4}, $${i * 5 + 5}, true, true, $${i * 5 + 6}::jsonb)
      where not exists (select 1 from public.payroll_pay_setups where org_id = $1 and employee_id = $${i * 5 + 2});`).join("\n")}
    ${ctx.claims(null)} commit;`, [ctx.orgId, ...setups.flat()])

  // One regular run per month; existing runs are left as they are (approved runs are locked anyway).
  const list = months()
  for (const [i, month] of list.entries()) {
    const id = ctx.id("payroll-run", month)
    const slips = employees.map(([key, emp]) => payslip(key, emp, month))
    const approve = i < list.length - 1
    await ctx.sql(`begin; ${ctx.claims(maker)}
      select public.payroll_save_run($1, $2, 'regular', $3::date, $4::date, null, null, 500, 75000, $5::jsonb)
        where not exists (select 1 from public.payroll_runs where org_id = $1 and period_month = $3::date and kind = 'regular');
      ${ctx.claims(checker)}
      select public.payroll_transition_run($1, $2, 'approve')
        where $6 and exists (select 1 from public.payroll_runs where org_id = $1 and id = $2 and status = 'draft');
      ${ctx.claims(null)} commit;`, [ctx.orgId, id, month, payDay(month), slips, approve])
  }

  return ctx.json(`select json_build_object(
    'pay_setups', (select count(*) from public.payroll_pay_setups where org_id = $1),
    'runs', (select count(*) from public.payroll_runs where org_id = $1),
    'runs_approved', (select count(*) from public.payroll_runs where org_id = $1 and status = 'approved'),
    'payslips', (select count(*) from public.payroll_payslips where org_id = $1))`, [ctx.orgId])
}
