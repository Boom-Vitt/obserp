// Purchase requisitions for /requisitions (ใบขอซื้อ): requests from staff at all four branches, three of them the QA
// employee's own. Each is saved as the requester through save_purchase_requisition (the function the app's form
// calls; keyed by requester and title, so a rerun finds it), then moved forward only to its target status: the
// requester submits, and the workspace admin approves or rejects (decide_purchase_requisition takes an owner or
// admin).
export const after = ["org"]

// [person key, title, justification, needed by, lines as [description, quantity, unit, baht each], target, reason]
export const REQUISITIONS = [
  ["qa", "ขอเบิกน้ำยาทำความสะอาดพื้นผิวหอผู้ป่วย สาขา 1", "ใช้เช็ดฆ่าเชื้อจุดสัมผัสร่วมช่วงไข้หวัดใหญ่ระบาด", "2026-12-15",
    [["น้ำยาฆ่าเชื้อคลอรีน 5 ลิตร", 12, "แกลลอน", 385], ["ผ้าไมโครไฟเบอร์", 100, "ผืน", 45]], "approved"],
  ["qa", "ขอเบิกรถเข็นผ้าเปื้อนติดเชื้อแบบมีฝาปิด", "รถเข็นเดิมฝาปิดชำรุด 2 คัน", "2026-12-20",
    [["รถเข็นผ้าเปื้อนติดเชื้อแบบมีฝาปิด", 2, "คัน", 6500]], "submitted"],
  ["qa", "ขอเบิกถุงขยะติดเชื้อสีแดงเดือนมกราคม 2570", "สำรองใช้ทั้งเดือนสำหรับ 4 หอผู้ป่วย", "2026-12-28",
    [["ถุงขยะติดเชื้อสีแดง 24x28 นิ้ว", 50, "แพ็ค", 120]], "draft"],
  ["purmanager", "จัดซื้อเครื่องวัดความดันอัตโนมัติ 10 เครื่อง", "ทดแทนเครื่องเดิมที่หมดอายุสอบเทียบ", "2027-01-15",
    [["เครื่องวัดความดันโลหิตอัตโนมัติ", 10, "เครื่อง", 2800]], "approved"],
  ["engb1", "อะไหล่ระบบปรับอากาศห้องผ่าตัด", "เปลี่ยนแผ่นกรองตามรอบบำรุงรักษา", "2026-12-12",
    [["แผ่นกรองอากาศ HEPA", 6, "แผ่น", 4200], ["สายพานพัดลมระบายอากาศ", 4, "เส้น", 650]], "approved"],
  ["pharmb1", "ตู้เย็นเก็บวัคซีนสำรอง สาขา 1", "ตู้หลักใกล้ครบอายุใช้งาน ต้องมีตู้สำรองตามมาตรฐานลูกโซ่ความเย็น", "2027-01-10",
    [["ตู้เย็นเก็บวัคซีน 2–8 องศา พร้อมเครื่องบันทึกอุณหภูมิ", 1, "เครื่อง", 45000]], "submitted"],
  ["labb1", "หลอดเก็บเลือดสุญญากาศไตรมาส 1/2570", "ปริมาณตรวจเพิ่มขึ้นจากคลินิกเบาหวาน", "2026-12-30",
    [["หลอดเก็บเลือด EDTA", 20, "กล่อง", 850], ["หลอดเก็บเลือด Clot activator", 10, "กล่อง", 900]], "approved"],
  ["nurseb2", "ชุดสาธิตการฉีดอินซูลิน", "ใช้สอนผู้ป่วยคลินิกเบาหวานวันเสาร์", "2026-12-18",
    [["ปากกาอินซูลินสำหรับสาธิต", 10, "ชุด", 350]], "rejected", "ยืมชุดสาธิตของสาขา 1 ได้ ยังไม่ต้องซื้อเพิ่ม"],
  ["kitchenb3", "ภาชนะใส่อาหารผู้ป่วยแบบเก็บความร้อน", "ใช้ส่งอาหารผู้ป่วยฟอกไตตามรอบรถ", "2026-12-22",
    [["ปิ่นโตสแตนเลสเก็บความร้อน", 40, "ชุด", 320]], "submitted"],
  ["driverb3", "ชุดปฐมพยาบาลประจำรถตู้รับส่งผู้ป่วย", "ชุดเดิมหมดอายุก่อนเทศกาลปีใหม่", "2026-12-24",
    [["ชุดปฐมพยาบาลพร้อมกระเป๋า", 3, "ชุด", 1250]], "draft"],
]

export async function seed(ctx) {
  const { kbadmin } = ctx.people
  const missing = [...new Set(REQUISITIONS.map((r) => r[0]))].filter((k) => !ctx.people[k])
  if (!kbadmin || missing.length) throw new Error(`requisitions: no seed account for ${missing.join(", ") || "kbadmin"}`)

  for (const [key, title, justification, neededBy, lines, target, reason] of REQUISITIONS) {
    const requester = ctx.people[key]
    const items = lines.map(([description, quantity, unit, baht]) => ({ description, quantity, unit, estimated_unit_cost_satang: Math.round(baht * 100) }))
    const pick = (status) => `from public.purchase_requisitions r where r.org_id = $1 and r.requested_by = $2 and r.title = $3 and r.status = '${status}'`
    await ctx.sql(`begin;
      ${ctx.claims(requester)}
      select public.save_purchase_requisition($1, null, $3, $4, null, $5, $6)
        where not exists (select 1 from public.purchase_requisitions where org_id = $1 and requested_by = $2 and title = $3);
      ${target === "draft" ? "" : `select public.submit_purchase_requisition($1, r.id) ${pick("draft")};`}
      ${ctx.claims(kbadmin)}
      ${target === "approved" || target === "rejected" ? `select public.decide_purchase_requisition($1, r.id, $7, $8) ${pick("submitted")};` : ""}
      ${ctx.claims(null)}
      commit;`, [ctx.orgId, requester, title, justification, neededBy, items, target === "rejected" ? "reject" : "approve", reason ?? null])
  }

  return ctx.json(`select json_build_object('requisitions', count(*), 'qa_employee', count(*) filter (where requested_by = $3),
      'lines', (select count(*) from public.purchase_requisition_items i where i.org_id = $1 and i.requisition_id in
        (select id from public.purchase_requisitions where org_id = $1 and title = any(array(select jsonb_array_elements_text($2::jsonb))))))
    from public.purchase_requisitions where org_id = $1 and title = any(array(select jsonb_array_elements_text($2::jsonb)))`,
  [ctx.orgId, REQUISITIONS.map((r) => r[1]), ctx.people.qa])
}
