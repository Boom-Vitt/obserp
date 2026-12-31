// Sales pages (/clients, /deals, /quotes): invented corporate customers of the hospital group, deals across the
// pipeline and quotes, all through the product API. A customer, deal title or quoted customer already there is
// left alone. The kernel has no quote status route, so quotes are sent and accepted as the workspace admin in SQL.
export const after = ["org"]

const COMPANIES = [
  ["บริษัท โรงงานสาธิตอุตสาหกรรม จำกัด (สมมติ)", "hr@factory.example"],
  ["บริษัท ประกันสุขภาพตัวอย่าง จำกัด (สมมติ)", "claims@insure.example"],
  ["โรงเรียนนานาชาติสาธิตวิทยา (สมมติ)", "office@school.example"],
  ["บริษัท โลจิสติกส์ทดลอง จำกัด (สมมติ)", "admin@logistics.example"],
  ["นิคมอุตสาหกรรมสมมติ (ข้อมูลสาธิต)", "welfare@estate.example"],
  ["บริษัท รีสอร์ตผู้สูงวัยตัวอย่าง จำกัด (สมมติ)", "care@resort.example"],
]

// title, stage, value in baht
export const DEALS = [
  ["ตรวจสุขภาพพนักงานโรงงานประจำปี", "proposal", 480000],
  ["สัญญาคู่สัญญาประกันสุขภาพกลุ่ม", "negotiation", 1250000],
  ["วัคซีนไข้หวัดใหญ่โรงเรียนนานาชาติ", "contacted", 96000],
  ["ห้องพยาบาลประจำคลังสินค้า", "discovery", 360000],
  ["หน่วยตรวจสุขภาพเคลื่อนที่ในนิคม", "lead", 220000],
  ["แพ็กเกจดูแลผู้สูงอายุระยะยาว", "won", 780000],
  ["ตรวจก่อนเข้างานพนักงานขนส่ง", "lost", 54000],
  ["อบรมปฐมพยาบาลครูและบุคลากร", "won", 42000],
]

// company index, subtotal in baht, status
export const QUOTES = [[0, 480000, "sent"], [1, 1250000, "draft"], [2, 96000, "accepted"], [3, 360000, "draft"], [5, 780000, "accepted"]]

export async function seed(ctx) {
  const names = async (column, table) => new Set(await ctx.json(`select coalesce(json_agg(${column}), '[]') from public.${table} where org_id = $1`, [ctx.orgId]))
  const clients = await names("name", "clients")
  for (const [name, email] of COMPANIES) if (!clients.has(name)) await ctx.api("POST", "/api/v2/commercial/clients", { name, email })
  const deals = await names("title", "deals")
  for (const [title, stage, baht] of DEALS) {
    if (deals.has(title)) continue
    await ctx.api("POST", "/api/v2/commercial/deals", { title, stage: stage === "lost" ? "contacted" : stage, value_satang: baht * 100, owner_name: "ฝ่ายการตลาด" })
    // "lost" needs one of the workspace's reasons, which the deal route does not take yet.
    if (stage === "lost") await ctx.sql(`begin; ${ctx.claims(ctx.people.kbadmin)}
      update public.deals set stage = 'lost', lost_reason_id = (select id from public.deal_lost_reasons where org_id = $1 and active order by name limit 1) where org_id = $1 and title = $2; commit`, [ctx.orgId, title])
  }
  const quoted = new Set(await ctx.json(`select coalesce(json_agg(c.name), '[]') from public.quotes q join public.clients c on c.id = q.client_id where q.org_id = $1`, [ctx.orgId]))
  for (const [company, baht, status] of QUOTES) {
    const name = COMPANIES[company][0]
    if (quoted.has(name)) continue
    await ctx.api("POST", "/api/v2/finance/quotes", { client_name: name, subtotal_satang: baht * 100 })
    const steps = { sent: ["sent"], accepted: ["sent", "accepted"] }[status] ?? []
    for (const next of steps) {
      await ctx.sql(`begin; ${ctx.claims(ctx.people.kbadmin)}
        update public.quotes q set status = '${next}' from public.clients c where c.id = q.client_id and q.org_id = '${ctx.orgId}' and c.name = $1; commit`, [name])
    }
  }
  return ctx.json(`select json_build_object('clients', (select count(*) from public.clients where org_id = $1),
    'deals', (select count(*) from public.deals where org_id = $1), 'quotes', (select count(*) from public.quotes where org_id = $1))`, [ctx.orgId])
}
