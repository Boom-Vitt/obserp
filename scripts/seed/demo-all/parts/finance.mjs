// Finance demo seed: org_settings cash reserve & hospital demo profile, plus 12 synthetic corporate/POS
// invoices (paid, partial, unpaid, overdue) with invoice_items and verified payments.
// Populates /finance, /pos, /reports, and all 5 executive KPIs. 100% synthetic, idempotent, zero PHI.
export const after = ["org", "sales", "supply"]

// [key, clientIndex (0..5 from sales.mjs), status, issueDaysAgo, dueOffset, amountBaht, paidBaht, method, desc]
export const INVOICES = [
  ["INV-DEMO-001", 0, "paid", 28, -14, 480000, 480000, "transfer", "ค่าตรวจสุขภาพพนักงานประจำปี (สมมติ)"],
  ["INV-DEMO-002", 1, "paid", 22, -7, 320000, 320000, "transfer", "ค่าบริการประกันสุขภาพกลุ่มรอบเดือน (สมมติ)"],
  ["INV-DEMO-003", 2, "paid", 16, -2, 96000, 96000, "promptpay", "ค่าวัคซีนไข้หวัดใหญ่บุคลากร (สมมติ)"],
  ["INV-DEMO-004", 5, "paid", 10, 4, 240000, 240000, "transfer", "ค่าบริการดูแลผู้สูงวัยระยะยาวงวด 1 (สมมติ)"],
  ["INV-DEMO-005", 1, "partially_paid", 15, 15, 600000, 300000, "transfer", "ค่ารักษาพยาบาลคู่สัญญาประกันกลุ่มงวด 2 (สมมติ)"],
  ["INV-DEMO-006", 3, "partially_paid", 12, 18, 180000, 90000, "promptpay", "ค่าจัดตั้งห้องพยาบาลประจำคลังสินค้า (สมมติ)"],
  ["INV-DEMO-007", 0, "sent", 6, 24, 150000, 0, "transfer", "ค่าตรวจสารเคมีอาชีวอนามัย (สมมติ)"],
  ["INV-DEMO-008", 4, "sent", 4, 26, 220000, 0, "transfer", "หน่วยตรวจสุขภาพเคลื่อนที่ในนิคม (สมมติ)"],
  ["INV-DEMO-009", 5, "sent", 2, 28, 195000, 0, "transfer", "แพ็กเกจฟื้นฟูกายภาพผู้สูงวัย (สมมติ)"],
  ["INV-DEMO-010", 2, "sent", 1, 14, 42000, 0, "promptpay", "อบรมปฐมพยาบาลครูและเจ้าหน้าที่ (สมมติ)"],
  ["INV-DEMO-011", 3, "overdue", 38, -8, 115000, 0, "transfer", "ตรวจสุขภาพก่อนเข้างานพนักงานขนส่ง (สมมติ)"],
  ["INV-DEMO-012", 4, "overdue", 34, -4, 145000, 0, "transfer", "บริการรถพยาบาลสแตนด์บายประจำเดือน (สมมติ)"],
]

export async function seed(ctx) {
  const actor = ctx.people.kbadmin ?? ctx.people.owner
  if (!actor) throw new Error("finance: no kbadmin or owner in ctx.people")

  // 1. org_settings cash balance & synthetic hospital business profile
  await ctx.sql(`insert into public.org_settings(org_id, cash_balance_satang)
    values ($1, 4850000000)
    on conflict (org_id) do update
      set cash_balance_satang = case when public.org_settings.cash_balance_satang = 0 then excluded.cash_balance_satang else public.org_settings.cash_balance_satang end`, [ctx.orgId])

  await ctx.sql(`begin;
    ${ctx.claims(actor)}
    select public.update_business_profile(
      $1,
      'กลุ่มโรงพยาบาลสาธิต (ข้อมูลสมมติ)',
      '999 ถนนสาธิต แขวงตัวอย่าง เขตราษฎร์บูรณะ กรุงเทพมหานคร 10140 (สมมติ)',
      null,
      'not_registered'
    ) where (select legal_name is null from public.org_settings where org_id = $1);
    ${ctx.claims(null)}
    commit;`, [ctx.orgId])

  // Load ordered corporate clients created by sales.mjs
  const clients = await ctx.json(`select coalesce(json_agg(id order by created_at, id), '[]') from public.clients where org_id = $1`, [ctx.orgId])
  if (!clients || clients.length === 0) throw new Error("finance: no clients found (run sales part first)")

  for (const [key, clientIdx, target, issueAgo, dueOffset, amountBaht, paidBaht, method, desc] of INVOICES) {
    const invId = ctx.id("invoice", key)
    const clientId = clients[clientIdx % clients.length]
    const amountSatang = amountBaht * 100
    const paidSatang = paidBaht * 100
    const draftNumber = `DRAFT-${invId}`

    // Insert draft invoice + line item if not already present
    await ctx.sql(`insert into public.invoices(id, org_id, client_id, number, status, issue_date, due_date, amount_satang, notes)
      select $1, $2, $3, $4, 'draft'::public.invoice_status,
             ((now() at time zone 'Asia/Bangkok')::date - $5::int),
             ((now() at time zone 'Asia/Bangkok')::date + $6::int),
             $7, $8
      where not exists (select 1 from public.invoices where org_id = $2 and id = $1)`,
    [invId, ctx.orgId, clientId, draftNumber, issueAgo, dueOffset, amountSatang, desc])

    await ctx.sql(`insert into public.invoice_items(org_id, invoice_id, description, quantity, unit, unit_price_satang, amount_satang, position, tax_rate_bps)
      select $1, i.id, $3, 1, 'package', $4, $4, 0, 0
        from public.invoices i
       where i.org_id = $1 and i.id = $2 and i.status = 'draft' and i.issued_snapshot_id is null
         and not exists (select 1 from public.invoice_items l where l.org_id = i.org_id and l.invoice_id = i.id and l.position = 0)`,
    [ctx.orgId, invId, desc, amountSatang])

    // Issue invoice through public.issue_invoice so snapshots & AR ledger match
    await ctx.sql(`begin;
      ${ctx.claims(actor)}
      select public.issue_invoice(i.org_id, i.id, i.version, i.id)
        from public.invoices i
       where i.org_id = $1 and i.id = $2 and i.status = 'draft' and i.issued_snapshot_id is null;
      ${ctx.claims(null)}
      commit;`, [ctx.orgId, invId])

    // Verify & allocate payment when paidSatang > 0
    if (paidSatang > 0) {
      const claimKey = ctx.id("pay-claim", key)
      const reviewKey = ctx.id("pay-review", key)
      await ctx.sql(`begin;
        ${ctx.claims(actor)}
        do $$
        declare
          v_claim uuid;
          v_today date := (now() at time zone 'Asia/Bangkok')::date;
          v_lock date;
          v_paid_on date;
        begin
          if exists (
            select 1 from public.payment_allocations a
            join public.payments pay on pay.org_id = a.org_id and pay.id = a.payment_id
            where a.org_id = $1 and a.invoice_id = $2 and pay.verification_state = 'verified'
          ) then
            return;
          end if;
          select lock_date into v_lock from public.org_settings where org_id = $1;
          v_paid_on := least(v_today, greatest(v_today - greatest(0, $3 - 2), coalesce(v_lock + 1, v_today)));
          v_claim := public.submit_internal_payment_claim($1, $2, $4, $5, $6);
          perform public.review_payment_claim_with_evidence($1, v_claim, $4, $5, $7, 'verified', v_paid_on, $8::public.payment_method);
        end $$;
        ${ctx.claims(null)}
        commit;`,
      [ctx.orgId, invId, issueAgo, paidSatang, `DEMO-PAY-${key}`, claimKey, reviewKey, method])
    }

    // Mark overdue invoices that are past due_date
    if (target === "overdue") {
      await ctx.sql(`update public.invoices set status = 'overdue'
        where org_id = $1 and id = $2 and status = 'sent' and due_date < (now() at time zone 'Asia/Bangkok')::date`, [ctx.orgId, invId])
    }
  }

  return ctx.json(`select json_build_object(
    'cash_balance_satang', (select cash_balance_satang from public.org_settings where org_id = $1),
    'invoices', (select count(*) from public.invoices where org_id = $1),
    'paid', (select count(*) from public.invoices where org_id = $1 and status = 'paid'),
    'unpaid', (select count(*) from public.invoices where org_id = $1 and status in ('sent','partially_paid','overdue')),
    'payments', (select count(*) from public.payments where org_id = $1 and verification_state = 'verified'))`, [ctx.orgId])
}
