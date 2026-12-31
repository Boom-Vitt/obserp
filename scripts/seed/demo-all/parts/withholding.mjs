// Withholding certificates (50 ทวิ working copies) for /withholding: monthly paid vendor bills since July from the
// group's outside suppliers and visiting doctors, each with purchase withholding recorded through
// record_purchase_withholding by the workspace admin. The kernel has no vendor-bill API, so the bills are rows in
// public.costs; certificate numbers come from the database's own gap-free counter. Nothing is posted to the ledger.
export const after = ["org"]

// Payee, cost category, form, income type, rate (bps), monthly amount before VAT (baht), VAT registered, branch.
const PAYEES = [
  ["บริษัท คลีนพลัส เซอร์วิส จำกัด (สมมติ)", "contractor", "pnd53", "service_40_8", 300, 185000, true, "00001"],
  ["บริษัท การ์ดเซฟ ซีเคียวริตี้ จำกัด (สมมติ)", "contractor", "pnd53", "service_40_8", 300, 142000, true, "00002"],
  ["บริษัท ลอนดรีแคร์ ซักอบรีด จำกัด (สมมติ)", "contractor", "pnd53", "service_40_8", 300, 96500, true, "00003"],
  ["บริษัท เมดเทค วิศวกรรมการแพทย์ จำกัด (สมมติ)", "infra", "pnd53", "service_40_8", 300, 78000, true, "00001"],
  ["บริษัท ไอทีเฮลท์ โซลูชั่น จำกัด (สมมติ)", "software", "pnd53", "service_40_8", 300, 64000, true, "00000"],
  ["บริษัท ขนส่งด่วนสาธิต จำกัด (สมมติ)", "other", "pnd53", "service_40_8", 100, 38500, true, "00002"],
  ["บริษัท อาคารสาธิต พร็อพเพอร์ตี้ จำกัด (สมมติ)", "infra", "pnd53", "rent_40_5", 500, 120000, true, "00003"],
  ["บริษัท สื่อสาธิต มีเดีย จำกัด (สมมติ)", "marketing", "pnd53", "service_40_8", 200, 45000, true, "00000"],
  ["นพ.สมมติ ใจดีรักษา (แพทย์ที่ปรึกษา ข้อมูลสาธิต)", "contractor", "pnd3", "professional_40_6", 300, 86000, false, "00001"],
  ["พญ.ตัวอย่าง ศัลยกรรมดี (แพทย์ที่ปรึกษา ข้อมูลสาธิต)", "contractor", "pnd3", "professional_40_6", 300, 112000, false, "00002"],
]

// Bills from July of this year to this month; this month's are paid on its first working days so far.
export function bills(today) {
  const year = Number(today.slice(0, 4)), thisMonth = Number(today.slice(5, 7))
  const out = []
  for (let m = 7; m <= thisMonth; m++) {
    PAYEES.forEach((p, i) => {
      // Advertising runs every other month; this month only the bills already due by today.
      if (p[3] === "service_40_8" && p[4] === 200 && m % 2) return
      const mm = String(m).padStart(2, "0")
      const paid = `${year}-${mm}-${String(m === thisMonth ? 1 + (i % Math.max(1, Number(today.slice(8, 10)) - 1)) : 5 + i * 2).padStart(2, "0")}`
      if (paid > today) return
      // Monthly amounts move a little with volume.
      const base = Math.round(p[5] * (1 + (((m * 7 + i * 3) % 11) - 5) / 100))
      const vat = p[6] ? Math.round(base * 0.07 * 100) / 100 : 0
      out.push({ key: `${mm}-${i}`, payee: p[0], category: p[1], form: p[2], income: p[3], rate: p[4], base, vat, branch: p[7],
        bill: `INV-${year}${mm}-${String(101 + i)}`, billDate: `${year}-${mm}-01`, paid })
    })
  }
  return out
}

export async function seed(ctx) {
  const admin = ctx.people.kbadmin
  if (!admin) throw new Error("withholding: the hospital pack's KB admin account is missing")
  const today = new Date(Date.now() + 7 * 3600e3).toISOString().slice(0, 10)
  const list = bills(today)
  for (let start = 0; start < list.length; start += 20) {
    const chunk = list.slice(start, start + 20)
    await ctx.sql(`begin;
      ${chunk.map((_, i) => { const n = i * 13 + 2; return `insert into public.costs(id, org_id, category, amount_satang, incurred_on, vendor, notes, bill_number, bill_date, due_date, paid_at,
          purchase_cost_kind, input_vat_rate, input_vat_satang, home_branch)
        values ($${n}, $1, $${n + 1}::public.cost_category, $${n + 2}, $${n + 3}::date, $${n + 4}, 'ใบแจ้งหนี้ผู้ขายสมมติ ชุดข้อมูลสาธิต', $${n + 5}, $${n + 3}::date,
          ($${n + 3}::date + 30), ($${n + 6}::date + time '10:00') at time zone 'Asia/Bangkok', 'bill', $${n + 7}, $${n + 8}, $${n + 9})
        on conflict (id) do nothing;` }).join("\n")}
      ${ctx.claims(admin)}
      ${chunk.map((_, i) => { const n = i * 13 + 2; return `select public.record_purchase_withholding($1, $${n}, $${n + 6}::date, $${n + 10}, $${n + 11}, $${n + 12})
        where not exists (select 1 from public.purchase_withholdings where org_id = $1 and cost_id = $${n});` }).join("\n")}
      ${ctx.claims(null)} commit;`,
    [ctx.orgId, ...chunk.flatMap((b) => [ctx.id("vendor-bill", b.key), b.category, Math.round((b.base + b.vat) * 100), b.billDate, b.payee, b.bill, b.paid,
      b.vat ? 7 : 0, Math.round(b.vat * 100), b.branch, b.form, b.income, b.rate])])
  }
  return ctx.json(`select json_build_object(
    'vendor_bills', (select count(*) from public.costs where org_id = $1 and notes = 'ใบแจ้งหนี้ผู้ขายสมมติ ชุดข้อมูลสาธิต'),
    'certificates', (select count(*) from public.purchase_withholdings where org_id = $1),
    'months', (select count(distinct to_char(paid_on, 'YYYY-MM')) from public.purchase_withholdings where org_id = $1),
    'this_month', (select count(*) from public.purchase_withholdings where org_id = $1 and to_char(paid_on, 'YYYY-MM') = to_char(now() at time zone 'Asia/Bangkok', 'YYYY-MM')))`, [ctx.orgId])
}
