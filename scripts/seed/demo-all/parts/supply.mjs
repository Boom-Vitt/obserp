// Supply chain demo seed: 6 synthetic hospital vendors, 18 stockable drugs/medical supplies/devices,
// 3 central stores (CENTRAL, MEDSUP, PHARM) with FEFO lots, balances, reorder rules, 6 purchase orders
// (draft/sent/received), and branch drugstore transfers (DRUG-00001..00003). 100% synthetic, idempotent, zero PHI.
export const after = ["org"]

export const VENDORS = [
  { key: "siam-med", name: "บริษัท สยามเวชภัณฑ์สาธิต จำกัด (สมมติ)", email: "siam-med@vendor.example", terms: 30, notes: "ผู้จำหน่ายเวชภัณฑ์และวัสดุสิ้นเปลือง (ข้อมูลสมมติ)" },
  { key: "pharma-tech", name: "บริษัท ฟาร์มาเทคตัวอย่าง จำกัด (สมมติ)", email: "pharma-tech@vendor.example", terms: 30, notes: "ผู้จำหน่ายยาโรงพยาบาล (ข้อมูลสมมติ)" },
  { key: "biomed", name: "บริษัท ไบโอเมดซัพพลายจำลอง จำกัด (สมมติ)", email: "biomed@vendor.example", terms: 45, notes: "ผู้จำหน่ายเครื่องมือแพทย์ (ข้อมูลสมมติ)" },
  { key: "lab-diag", name: "บริษัท แล็บไดแอกนอสติกส์สาธิต จำกัด (สมมติ)", email: "lab-diag@vendor.example", terms: 30, notes: "ผู้จำหน่ายน้ำยาและหลอดเก็บเลือด (ข้อมูลสมมติ)" },
  { key: "cleanroom", name: "บริษัท คลีนรูมอุปกรณ์แพทย์ตัวอย่าง จำกัด (สมมติ)", email: "cleanroom@vendor.example", terms: 15, notes: "ผู้จำหน่ายชุดปลอดเชื้อและ PPE (ข้อมูลสมมติ)" },
  { key: "coldchain", name: "บริษัท คูลเชนขนส่งยาสาธิต จำกัด (สมมติ)", email: "coldchain@vendor.example", terms: 30, notes: "ผู้จำหน่ายวัคซีนและยาควบคุมอุณหภูมิ (ข้อมูลสมมติ)" },
]

// [sku, name, unit, listBaht, costBaht, vendorKey, storeCode, qty, reorderMin, reorderMax, lotNo, daysToExpiry]
export const PRODUCTS = [
  // Drugs -> PHARM (8 items; first 3 have generous qty & long expiry for branch drugstore transfers)
  ["MED-001", "พาราเซตามอล 500 มก. กล่อง 100 เม็ด (สมมติ)", "box", 180, 120, "pharma-tech", "PHARM", 120, 30, 200, "LOT-PH-001", 360],
  ["MED-002", "อะม็อกซีซิลลิน 500 มก. กล่อง 100 แคปซูล (สมมติ)", "box", 420, 280, "pharma-tech", "PHARM", 90, 25, 160, "LOT-PH-002", 300],
  ["MED-003", "เมตฟอร์มิน 500 มก. กล่อง 100 เม็ด (สมมติ)", "box", 240, 150, "pharma-tech", "PHARM", 110, 25, 180, "LOT-PH-003", 330],
  ["MED-004", "น้ำเกลือ NSS 0.9% 1,000 มล. ลัง 12 ขวด (สมมติ)", "case", 540, 380, "pharma-tech", "PHARM", 80, 20, 150, "LOT-PH-004", 240],
  ["MED-005", "อินซูลินปากกา 100 IU/มล. (สมมติ)", "pen", 890, 620, "coldchain", "PHARM", 18, 25, 80, "LOT-PH-EXP1", 32],
  ["MED-006", "วัคซีนไข้หวัดใหญ่ 4 สายพันธุ์ โดส (สมมติ)", "dose", 650, 450, "coldchain", "PHARM", 45, 20, 100, "LOT-PH-EXP2", 40],
  ["MED-007", "ยาลดความดัน แอมโลดิพีน 5 มก. กล่อง (สมมติ)", "box", 310, 195, "pharma-tech", "PHARM", 75, 20, 140, "LOT-PH-007", 290],
  ["MED-008", "โอเมพราโซล 20 มก. กล่อง 100 แคปซูล (สมมติ)", "box", 290, 185, "pharma-tech", "PHARM", 65, 20, 120, "LOT-PH-008", 270],
  // Medical supplies -> MEDSUP (6 items)
  ["SUP-001", "ผ้าก๊อซปลอดเชื้อ 4x4 นิ้ว แพ็ค 100 ชิ้น (สมมติ)", "pack", 260, 165, "siam-med", "MEDSUP", 140, 40, 250, "LOT-MS-001", 400],
  ["SUP-002", "ถุงมือตรวจโรคไนไตรล์ ไซส์ M กล่อง 100 ชิ้น (สมมติ)", "box", 220, 145, "cleanroom", "MEDSUP", 22, 40, 200, "LOT-MS-002", 380],
  ["SUP-003", "เข็มฉีดยาปลอดเชื้อ 23G กล่อง 100 ชิ้น (สมมติ)", "box", 190, 115, "siam-med", "MEDSUP", 95, 30, 180, "LOT-MS-003", 420],
  ["SUP-004", "ชุดให้น้ำเกลือ IV Set แพ็ค 50 ชุด (สมมติ)", "pack", 750, 490, "siam-med", "MEDSUP", 60, 20, 120, "LOT-MS-004", 350],
  ["SUP-005", "หลอดเก็บเลือด EDTA สุญญากาศ กล่อง 100 หลอด (สมมติ)", "box", 850, 580, "lab-diag", "MEDSUP", 50, 15, 100, "LOT-MS-005", 260],
  ["SUP-006", "หน้ากากอนามัยทางการแพทย์ 3 ชั้น กล่อง 50 ชิ้น (สมมติ)", "box", 120, 75, "cleanroom", "MEDSUP", 180, 50, 300, "LOT-MS-006", 450],
  // Devices & central consumables -> CENTRAL (4 items)
  ["DEV-001", "เครื่องวัดความดันโลหิตอัตโนมัติแขนต้น (สมมติ)", "unit", 2800, 1950, "biomed", "CENTRAL", 24, 8, 40, "LOT-CN-001", 720],
  ["DEV-002", "เครื่องวัดออกซิเจนปลายนิ้ว Pulse Oximeter (สมมติ)", "unit", 1450, 980, "biomed", "CENTRAL", 30, 10, 50, "LOT-CN-002", 720],
  ["DEV-003", "ปรอทวัดไข้ดิจิทัลอินฟราเรด (สมมติ)", "unit", 1200, 780, "biomed", "CENTRAL", 28, 10, 45, "LOT-CN-003", 720],
  ["DEV-004", "ชุดน้ำยาฆ่าเชื้อพื้นผิวหอผู้ป่วย 5 ลิตร (สมมติ)", "gallon", 385, 250, "cleanroom", "CENTRAL", 64, 20, 120, "LOT-CN-004", 310],
]

export const CENTRAL_STORES = [
  { code: "CENTRAL", name: "คลังพัสดุกลาง สำนักงานใหญ่ (สมมติ)", address: "อาคารคลังกลาง ชั้น 1 สาขา 00000 (สมมติ)", isDefault: true },
  { code: "MEDSUP", name: "คลังเวชภัณฑ์มิใช่ยา สำนักงานใหญ่ (สมมติ)", address: "อาคารเวชภัณฑ์ ชั้น 2 สาขา 00000 (สมมติ)", isDefault: false },
  { code: "PHARM", name: "คลังยากลาง สำนักงานใหญ่ (สมมติ)", address: "อาคารเภสัชกรรม ชั้น 1 สาขา 00000 (สมมติ)", isDefault: false },
]

// [number, vendorKey, status, daysAgo, expectedOffset, lines: [sku, qty]]
export const PURCHASE_ORDERS = [
  ["PO-DEMO-2026-001", "pharma-tech", "received", 18, -12, [["MED-001", 40], ["MED-002", 30]]],
  ["PO-DEMO-2026-002", "siam-med", "received", 12, -6, [["SUP-001", 50], ["SUP-003", 40]]],
  ["PO-DEMO-2026-003", "coldchain", "sent", 5, 3, [["MED-005", 30], ["MED-006", 40]]],
  ["PO-DEMO-2026-004", "cleanroom", "sent", 3, 5, [["SUP-002", 60], ["SUP-006", 80]]],
  ["PO-DEMO-2026-005", "biomed", "draft", 1, 10, [["DEV-001", 10], ["DEV-002", 12]]],
  ["PO-DEMO-2026-006", "lab-diag", "draft", 0, 14, [["SUP-005", 30]]],
]

export async function seed(ctx) {
  const actor = ctx.people.kbadmin ?? ctx.people.owner
  if (!actor) throw new Error("supply: no kbadmin or owner in ctx.people")

  // 1. Vendors
  for (const v of VENDORS) {
    const id = ctx.id("vendor", v.key)
    await ctx.sql(`insert into public.vendors(id, org_id, name, email, payment_terms_days, notes, active)
      values ($1, $2, $3, $4, $5, $6, true)
      on conflict (org_id, id) do nothing`, [id, ctx.orgId, v.name, v.email, v.terms, v.notes])
  }

  // 2. Central warehouses (CENTRAL, MEDSUP, PHARM -> home_branch 00000 if branch exists)
  const hasHQ = (ctx.branches ?? []).some((b) => b.code === "00000")
  for (const w of CENTRAL_STORES) {
    const id = ctx.id("warehouse", w.code)
    await ctx.sql(`insert into public.warehouses(id, org_id, code, name, address, is_default, active, home_branch)
      select $1, $2, $3, $4, $5,
             case when $6 and not exists (select 1 from public.warehouses where org_id = $2 and is_default) then true else false end,
             true,
             case when $7 then '00000' else null end
      on conflict (org_id, code) do nothing`, [id, ctx.orgId, w.code, w.name, w.address, w.isDefault, hasHQ])
  }

  // 3. Products + opening stock balances, lots & reorder rules
  for (const [sku, name, unit, listBaht, costBaht, vendorKey, storeCode, qty, rMin, rMax, lotNo, expDays] of PRODUCTS) {
    const prodId = ctx.id("product", sku)
    const vendorId = ctx.id("vendor", vendorKey)
    await ctx.sql(`insert into public.products(id, org_id, sku, name, description, type, unit, list_price_satang, cost_satang, is_stockable, active, reorder_min, reorder_qty, default_vendor_id)
      values ($1, $2, $3, $4, $4, 'goods', $5, $6, $7, true, true, $8, $9, $10)
      on conflict (org_id, sku) where sku is not null do nothing`,
    [prodId, ctx.orgId, sku, name, unit, listBaht * 100, costBaht * 100, rMin, rMax, vendorId])

    await ctx.sql(`with p as (select id, cost_satang from public.products where org_id = $1 and sku = $2 limit 1),
        w as (select id from public.warehouses where org_id = $1 and code = $3 limit 1)
      insert into public.stock_balances(org_id, product_id, warehouse_id, quantity, average_cost)
      select $1, p.id, w.id, $4, p.cost_satang from p, w
      on conflict (org_id, product_id, warehouse_id) do nothing`, [ctx.orgId, sku, storeCode, qty])

    await ctx.sql(`with p as (select id from public.products where org_id = $1 and sku = $2 limit 1),
        w as (select id from public.warehouses where org_id = $1 and code = $3 limit 1)
      insert into public.stock_lots(id, org_id, product_id, warehouse_id, lot_number, expiry_date, quantity)
      select $4, $1, p.id, w.id, $5, ((now() at time zone 'Asia/Bangkok')::date + $6::int), $7 from p, w
      on conflict (org_id, product_id, warehouse_id, lot_number) do nothing`,
    [ctx.orgId, sku, storeCode, ctx.id("lot", sku, lotNo), lotNo, expDays, qty])

    await ctx.sql(`with p as (select id from public.products where org_id = $1 and sku = $2 limit 1),
        w as (select id from public.warehouses where org_id = $1 and code = $3 limit 1)
      insert into public.warehouse_reorder_rules(org_id, product_id, warehouse_id, reorder_min, reorder_max, reorder_qty, preferred_vendor_id, lead_days, active)
      select $1, p.id, w.id, $4, $5, $6, $7, 5, true from p, w
      on conflict (org_id, product_id, warehouse_id) do nothing`,
    [ctx.orgId, sku, storeCode, rMin, rMax, Math.max(10, rMax - rMin), vendorId])
  }

  // 4. Purchase orders (draft / sent / received)
  for (const [number, vendorKey, status, daysAgo, expOffset, lines] of PURCHASE_ORDERS) {
    const poId = ctx.id("po", number)
    const vendorId = ctx.id("vendor", vendorKey)
    await ctx.sql(`insert into public.purchase_orders(id, org_id, number, vendor_id, status, order_date, expected_date, notes, created_by)
      values ($1, $2, $3, $4, $5::public.purchase_status,
              ((now() at time zone 'Asia/Bangkok')::date - $6::int),
              ((now() at time zone 'Asia/Bangkok')::date + $7::int),
              'ใบสั่งซื้อสาธิตโรงพยาบาล (สมมติ)', $8)
      on conflict (org_id, number) do nothing`,
    [poId, ctx.orgId, number, vendorId, status, daysAgo, expOffset, actor])

    for (const [pos, [sku, qty]] of lines.entries()) {
      const itemId = ctx.id("po-item", number, sku)
      const received = status === "received" ? qty : 0
      await ctx.sql(`insert into public.purchase_order_items(id, org_id, purchase_order_id, product_id, description, quantity, unit, unit_cost_satang, received_quantity, billed_quantity, position)
        select $1, $2, po.id, p.id, p.name, $5, p.unit, p.cost_satang, $6, 0, $7
          from public.purchase_orders po
          join public.products p on p.org_id = po.org_id and p.sku = $4
         where po.org_id = $2 and po.number = $3
        on conflict (org_id, id) do nothing`,
      [itemId, ctx.orgId, number, sku, qty, received, pos])
    }
  }

  // 5. Branch drugstores (DRUG-00001..00003) transferred from PHARM via public.transfer_stock
  const branchTargets = (ctx.branches ?? []).map((b) => b.code).filter((c) => ["00001", "00002", "00003"].includes(c))
  for (const branch of branchTargets) {
    const storeCode = `DRUG-${branch}`
    await ctx.sql(`insert into public.warehouses(id, org_id, code, name, home_branch, active)
      select $1, $2, $3, 'ห้องยาสาขา ' || coalesce(nullif(btrim(ob.name), ''), $4), $4, true
        from public.org_branches ob where ob.org_id = $2 and ob.branch_code = $4
      on conflict (org_id, code) do nothing`, [ctx.id("warehouse", storeCode), ctx.orgId, storeCode, branch])

    for (const sku of ["MED-001", "MED-002", "MED-003"]) {
      const transferKey = ctx.id("branch-transfer", branch, sku)
      await ctx.sql(`begin;
        ${ctx.claims(actor)}
        select public.transfer_stock($1, p.id, pharm.id, store.id, 10, 'โอนยาเปิดคลังสาขา (ข้อมูลสมมติ)', $5)
          from public.products p
          join public.warehouses pharm on pharm.org_id = p.org_id and pharm.code = 'PHARM'
          join public.warehouses store on store.org_id = p.org_id and store.code = $3
          join public.stock_balances b on b.org_id = p.org_id and b.product_id = p.id and b.warehouse_id = pharm.id
         where p.org_id = $1 and p.sku = $2 and b.quantity >= 20
           and not exists (select 1 from public.stock_transfers t where t.org_id = $1 and t.key = $5);
        ${ctx.claims(null)}
        commit;`, [ctx.orgId, sku, storeCode, branch, transferKey])
    }
  }

  return ctx.json(`select json_build_object(
    'vendors', (select count(*) from public.vendors where org_id = $1),
    'products', (select count(*) from public.products where org_id = $1 and is_stockable),
    'warehouses', (select count(*) from public.warehouses where org_id = $1),
    'balances', (select count(*) from public.stock_balances where org_id = $1 and quantity > 0),
    'lots', (select count(*) from public.stock_lots where org_id = $1 and quantity > 0),
    'purchase_orders', (select count(*) from public.purchase_orders where org_id = $1))`, [ctx.orgId])
}
