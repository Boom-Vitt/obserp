// Leave: five leave types (the org part has set sick and personal leave, with days of their own), this year's fixed-date public holidays and leave policy, an annual allowance for every
// person (decided by the approver the org part set, or the HR director for anyone without one), and leave requests since July, each submitted by its employee and decided by their
// manager through the same functions the app uses. Past requests are approved (two rejected), upcoming ones pending.
export const after = ["org"]

const TYPES = [["annual", "ลาพักร้อน"], ["sick", "ลาป่วย"], ["personal", "ลากิจ"], ["maternity", "ลาคลอดบุตร"], ["ordination", "ลาอุปสมบท"]]
// Fixed-date public holidays only; lunar holidays move every year and are left to the HR team.
const HOLIDAYS = [["01-01", "วันขึ้นปีใหม่"], ["04-06", "วันจักรี"], ["04-13", "วันสงกรานต์"], ["04-14", "วันสงกรานต์"], ["04-15", "วันสงกรานต์"],
  ["05-01", "วันแรงงานแห่งชาติ"], ["05-04", "วันฉัตรมงคล"], ["06-03", "วันเฉลิมพระชนมพรรษาสมเด็จพระราชินี"], ["07-28", "วันเฉลิมพระชนมพรรษา ร.10"],
  ["08-12", "วันแม่แห่งชาติ"], ["10-13", "วันคล้ายวันสวรรคต ร.9"], ["10-23", "วันปิยมหาราช"], ["12-05", "วันพ่อแห่งชาติ"], ["12-10", "วันรัฐธรรมนูญ"], ["12-31", "วันสิ้นปี"]]
const QUOTA = { owner: 15, exec: 15, cfo: 15, hrdirector: 15, nursedirector: 15, siteexecb2: 15, siteexecb3: 15, finmanager: 12, itmanager: 12, qualitymgr: 12, purmanager: 12 }
const REASONS = { annual: ["พักผ่อนกับครอบครัวต่างจังหวัด", "เดินทางท่องเที่ยวช่วงวันหยุดยาว", "พาบุตรไปเที่ยวปิดเทอม"], sick: ["ไข้หวัด แพทย์ให้พักฟื้น", "ปวดหลังเฉียบพลัน"],
  personal: ["ติดต่อราชการที่อำเภอ", "ย้ายที่พักอาศัย", "ไปงานบวชญาติ"] }

const iso = (d) => d.toISOString().slice(0, 10)
const day = (s) => new Date(s + "T00:00:00Z")
// The n-th weekday on or after a date, skipping the holidays above.
function workday(from, n, holidays) {
  const d = day(from)
  for (let left = n; ; d.setUTCDate(d.getUTCDate() + 1)) {
    if ([0, 6].includes(d.getUTCDay()) || holidays.has(iso(d))) continue
    if (left-- === 0) return iso(d)
  }
}

// Deterministic requests per person: up to three, in different months, never overlapping.
export function plan(keys, year, today) {
  const holidays = new Set(HOLIDAYS.map(([md]) => `${year}-${md}`))
  const out = []
  keys.forEach((key, i) => {
    const count = key === "qa" || key === "owner" ? 3 : 1 + (i % 3)
    for (let k = 0; k < count; k++) {
      const month = 7 + ((i + k * 2) % 6)
      const start = workday(`${year}-${String(month).padStart(2, "0")}-01`, (i * 3 + k * 5) % 15, holidays)
      const kind = ["annual", "sick", "personal"][(i + k) % 3]
      const days = kind === "sick" ? 1 : 1 + ((i + k) % 3)
      const end = workday(start, days - 1, holidays)
      const past = end < today
      const status = !past ? "pending" : (i + k) % 13 === 5 ? "rejected" : "approved"
      out.push({ key, n: k, start, end, kind, reason: REASONS[kind][(i + k) % REASONS[kind].length], status })
    }
  })
  return out
}

export async function seed(ctx) {
  const { people } = ctx
  const year = Number(new Date(Date.now() + 7 * 3600e3).toISOString().slice(0, 4))
  const today = new Date(Date.now() + 7 * 3600e3).toISOString().slice(0, 10)
  const admin = people.kbadmin
  const typeId = (kind) => ctx.id("leave-type", kind)
  // A person's dates follow their place in this list, so staff added later go last: a reload must not move anyone else's.
  const added = ["doctorb1", "wardheadb1", "pharmacistb1", "billingb1", "claimsb1", "cashierb1", "finleadb1", "wardnurseb2"]
  const keys = [...Object.keys(people).filter((k) => !added.includes(k)).sort(), ...added.filter((k) => people[k])]

  await ctx.sql(`begin; ${ctx.claims(admin)}
    ${TYPES.map((_, i) => `select public.hr_leave_policy_command($1, 'save_leave_type', jsonb_build_object('id', $${i * 2 + 2}::uuid, 'name', $${i * 2 + 3}::text, 'active', true))
      where not exists (select 1 from public.hr_leave_types where org_id = $1 and (id = $${i * 2 + 2}::uuid or name = $${i * 2 + 3}::text));`).join("\n")}
    ${ctx.claims(null)} commit;`, [ctx.orgId, ...TYPES.flatMap(([kind, name]) => [typeId(kind), name])])
  const types = await ctx.json(`select json_object_agg(name, id) from public.hr_leave_types where org_id = $1`, [ctx.orgId])
  await ctx.sql(`begin; ${ctx.claims(admin)}
    ${HOLIDAYS.map((_, i) => `select public.hr_leave_policy_command($1, 'save_holiday', jsonb_build_object('day', $${i * 2 + 2}::date, 'name', $${i * 2 + 3}::text))
      where not exists (select 1 from public.hr_leave_holidays where org_id = $1 and day = $${i * 2 + 2}::date);`).join("\n")}
    select public.hr_leave_policy_command($1, 'save_leave_policy', jsonb_build_object('year', $${HOLIDAYS.length * 2 + 2}::integer, 'exclude_weekends', true, 'monthly_half_days', 0, 'carry_limit_half_days', 10))
      where not exists (select 1 from public.hr_leave_policies where org_id = $1 and year = $${HOLIDAYS.length * 2 + 2}::integer);
    ${keys.map((_, i) => `select public.hr_set_leave_allowance($1, $${HOLIDAYS.length * 2 + 3 + i * 3}::uuid, $${HOLIDAYS.length * 2 + 2}::integer,
        coalesce((select manager_id from public.hr_leave_allowances where org_id = $1 and employee_id = $${HOLIDAYS.length * 2 + 3 + i * 3}::uuid and year = $${HOLIDAYS.length * 2 + 2}::integer), $${HOLIDAYS.length * 2 + 4 + i * 3}::uuid), $${HOLIDAYS.length * 2 + 5 + i * 3}::integer)
      where not exists (select 1 from public.hr_leave_allowances where org_id = $1 and employee_id = $${HOLIDAYS.length * 2 + 3 + i * 3}::uuid and year = $${HOLIDAYS.length * 2 + 2}::integer and not approver_only);`).join("\n")}
    ${ctx.claims(null)} commit;`, [ctx.orgId, ...HOLIDAYS.flatMap(([md, name]) => [`${year}-${md}`, name]), year,
    ...keys.flatMap((key) => [people[key], people.hrdirector, QUOTA[key] ?? 10])])
  const managers = await ctx.json(`select coalesce(json_object_agg(employee_id, manager_id), '{}') from public.hr_leave_allowances
    where org_id = $1 and year = $2::integer`, [ctx.orgId, year])

  // Requests: submit as the employee (a retry with the same id and values returns the existing request), then
  // decide as the manager only while still pending. Only people who may request leave (HR access or the leave
  // module) file one, and only approvers with one of those decide.
  const requests = plan(keys, year, today)
  for (const r of requests) {
    const id = ctx.id("leave", r.key, r.n)
    await ctx.sql(`begin; ${ctx.claims(people[r.key])}
      select public.hr_submit_leave($1, $2, $3::date, $4, $5::date, false, $6) where not exists (select 1 from public.hr_leave_requests where id = $2)
        and (private.hr_access($1) or private.erp_employee_leave_create($1));
      ${ctx.claims(managers[people[r.key]])}
      select public.hr_transition_leave($1, $2, $7, $8) where $7 <> 'pending' and exists (select 1 from public.hr_leave_requests where id = $2 and status = 'pending')
        and (private.hr_access($1) or private.has_module_action($1, 'leave', 'access'));
      ${ctx.claims(null)} commit;`,
    [ctx.orgId, id, r.start, r.reason, r.end, types[TYPES.find(([kind]) => kind === r.kind)[1]], r.status, r.status === "rejected" ? "ช่วงนั้นอัตรากำลังไม่พอ ขอให้เลื่อนวันลา" : null])
  }

  return ctx.json(`select json_build_object(
    'leave_types', (select count(*) from public.hr_leave_types where org_id = $1),
    'holidays', (select count(*) from public.hr_leave_holidays where org_id = $1),
    'allowances', (select count(*) from public.hr_leave_allowances where org_id = $1),
    'leave_requests', (select count(*) from public.hr_leave_requests where org_id = $1),
    'leave_approved', (select count(*) from public.hr_leave_requests where org_id = $1 and status = 'approved'),
    'leave_pending', (select count(*) from public.hr_leave_requests where org_id = $1 and status = 'pending'))`, [ctx.orgId])
}
