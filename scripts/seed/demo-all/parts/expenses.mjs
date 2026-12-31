// Expense claims for /expenses (เบิกค่าใช้จ่าย): one claim each for staff at all four branches, four of them the QA
// employee's own, so a staff login's page is not empty. Each is captured as the claimant through
// capture_expense_claim (the app's receipt capture: keyed by a stable client key, so a rerun finds it) and numbered
// at the claimant's branch, then moved forward only to its target status through transition_expense_claim: the
// claimant submits, the manager the hr part assigned approves or rejects, the workspace admin marks it paid.
export const after = ["org", "hr"]

// [person key, branch, title, spent on, cost category, line, baht, target status, rejection reason]
export const CLAIMS = [
  ["qa", "00001", "ค่าน้ำยาฆ่าเชื้อซื้อด่วนช่วงไข้หวัดใหญ่", "2026-09-18", "inventory", "น้ำยาฆ่าเชื้อคลอรีน 4 แกลลอน ร้านวัสดุใกล้โรงพยาบาล", 1284, "paid"],
  ["qa", "00001", "ค่าแท็กซี่ไปอบรมควบคุมการติดเชื้อ", "2026-10-07", "other", "แท็กซี่ไปกลับ สาขา 1 – สำนักงานกลาง", 420, "approved"],
  ["qa", "00001", "ค่าซักผ้าม่านห้องแยกโรคเร่งด่วน", "2026-11-14", "contractor", "ร้านซักรีดภายนอก 12 ผืน", 2150, "submitted"],
  ["qa", "00001", "ค่าถุงมือและผ้ากันเปื้อนสำรองเวรดึก", "2026-12-02", "inventory", "ถุงมือยาง 5 กล่อง ผ้ากันเปื้อนพลาสติก 2 แพ็ค", 865, "draft"],
  ["engb1", "00001", "ค่าอะไหล่ปั๊มน้ำห้องผ่าตัด", "2026-09-25", "infra", "ซีลปั๊มน้ำและข้อต่อทองเหลือง", 3480, "paid"],
  ["nurseb1", "00001", "ค่าเดินทางประชุมวิชาการพยาบาล", "2026-10-20", "other", "รถโดยสารไปกลับและที่พัก 1 คืน", 1860, "approved"],
  ["pharmb1", "00001", "ค่าส่งยาด่วนทางไปรษณีย์", "2026-11-03", "other", "EMS ส่งยาผู้ป่วยเรื้อรัง 3 ราย", 310, "submitted"],
  ["contactb2", "00002", "ค่าพิมพ์แผ่นพับคลินิกเบาหวาน", "2026-10-11", "marketing", "แผ่นพับสี่สี 500 แผ่น", 1500, "approved"],
  ["nurseb2", "00002", "ค่าอาหารว่างอบรมการฉีดอินซูลิน", "2026-11-21", "other", "อาหารว่างผู้เข้าอบรม 20 คน", 1200, "submitted"],
  ["transportb2", "00002", "ค่าทางด่วนรถพยาบาลเดือนพฤศจิกายน", "2026-11-30", "other", "ค่าผ่านทางด่วน 16 เที่ยว", 640, "rejected", "แนบใบเสร็จค่าผ่านทางให้ครบทุกเที่ยวแล้วส่งใหม่"],
  ["kitchenb3", "00003", "ค่าวัตถุดิบทดลองเมนูโซเดียมต่ำ", "2026-09-30", "inventory", "ผักสด ปลา และเครื่องปรุงโซเดียมต่ำ", 2740, "paid"],
  ["driverb3", "00003", "ค่าน้ำมันรถรับส่งผู้ป่วยฟอกไต", "2026-12-03", "other", "น้ำมันดีเซล สัปดาห์ที่ 1 ธันวาคม", 1980, "submitted"],
  ["buyer", "00000", "ค่าส่งเอกสารประกวดราคา", "2026-10-29", "other", "ไปรษณีย์ลงทะเบียน 6 ซอง", 180, "approved"],
  ["training", "00000", "ค่าเอกสารปฐมนิเทศพยาบาลใหม่", "2026-11-09", "other", "ถ่ายเอกสารและเข้าเล่ม 12 ชุด", 950, "draft"],
]

// The transitions from draft to each target, and who makes them.
const STEPS = {
  draft: [],
  submitted: [["submitted", "claimant"]],
  approved: [["submitted", "claimant"], ["approved", "manager"]],
  rejected: [["submitted", "claimant"], ["rejected", "manager"]],
  paid: [["submitted", "claimant"], ["approved", "manager"], ["paid", "admin"]],
}
const FROM = { submitted: "draft", approved: "submitted", rejected: "submitted", paid: "approved" }

export async function seed(ctx) {
  const { kbadmin } = ctx.people
  const claimants = [...new Set(CLAIMS.map((c) => c[0]))]
  const missing = claimants.filter((k) => !ctx.people[k])
  if (!kbadmin || missing.length) throw new Error(`expenses: no seed account for ${missing.join(", ") || "kbadmin"}`)
  const managers = await ctx.json(`select coalesce(json_object_agg(employee_id, manager_id), '{}') from public.hr_leave_allowances
    where org_id = $1 and year = extract(year from now() at time zone 'Asia/Bangkok')::int and manager_id is not null`, [ctx.orgId])

  for (const [key, branch, title, spentOn, category, line, baht, target, reason] of CLAIMS) {
    const employee = ctx.people[key], clientKey = ctx.id("expense", key, title)
    const acting = { claimant: employee, manager: managers[employee], admin: kbadmin }
    if (STEPS[target].some(([, who]) => who === "manager") && !acting.manager) throw new Error(`expenses: ${key} has no manager this year`)
    const steps = STEPS[target].map(([status, who]) => `${ctx.claims(acting[who])}
      select public.transition_expense_claim($1, c.id, '${status}', $8) from public.expense_claims c
        where c.org_id = $1 and c.employee = $2 and c.client_key = $3 and c.status = '${FROM[status]}';`).join("\n")
    await ctx.sql(`begin;
      ${ctx.claims(employee)}
      select set_config('request.headers', json_build_object('x-bbn-branch', $1 || ':' || $9)::text, true);
      select 1 from public.capture_expense_claim($1, $3, $4, $5, $6::public.cost_category, $7, $10);
      select set_config('request.headers', '', true);
      ${steps}
      ${ctx.claims(null)}
      commit;`, [ctx.orgId, employee, clientKey, title, spentOn, category, line, reason ?? null, branch, Math.round(baht * 100)])
  }

  return ctx.json(`select json_build_object('claims', count(*), 'qa_employee', count(*) filter (where c.employee = $3),
      'by_status', (select json_object_agg(status, n) from (select status, count(*) n from public.expense_claims
        where org_id = $1 and client_key = any(array(select jsonb_array_elements_text($2::jsonb))::uuid[]) group by status) s))
    from public.expense_claims c where c.org_id = $1 and c.client_key = any(array(select jsonb_array_elements_text($2::jsonb))::uuid[])`,
  [ctx.orgId, CLAIMS.map(([key, , title]) => ctx.id("expense", key, title)), ctx.people.qa])
}
