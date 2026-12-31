/**
 * Zero-PHI seeded fixture records and stateful demo engine for /erp-suite and AI Harness Inspector.
 * Loaded dynamically when /api/v2/erp/* or /api/v2/ai/harness/* returns 404/405 prior to Track B/C merge.
 */
import {
  calculatePayroll2026Local,
  computeMonthlyDepreciationSatang,
  type AiApprovalItem,
  type AiHarnessMemoryItem,
  type AiHarnessStatus,
  type AiRagSearchResult,
  type ErpOverviewData,
  type MemoryTier,
} from "../../lib/erpSuiteApi";

interface FixtureState {
  overview: ErpOverviewData;
  approvals: AiApprovalItem[];
  memories: AiHarnessMemoryItem[];
}

function buildInitialState(): FixtureState {
  const overview: ErpOverviewData = {
    as_of: "2026-12-02",
    accounting: {
      coa: [
        { code: "1110", name_en: "Cash & Bank Operating", name_th: "เงินสดและเงินฝากธนาคาร", account_type: "ASSET", balance_satang: 1_845_000_00 },
        { code: "1120", name_en: "Trade & Payer Receivables", name_th: "ลูกหนี้การค้าและคู่สัญญา", account_type: "ASSET", balance_satang: 924_500_00 },
        { code: "1150", name_en: "Pharmacy & FEFO Inventory", name_th: "สินค้าคงคลังยาและเวชภัณฑ์ (FEFO)", account_type: "ASSET", balance_satang: 418_250_00 },
        { code: "1210", name_en: "Biomedical & Plant Equipment", name_th: "เครื่องมือแพทย์และอุปกรณ์", account_type: "ASSET", balance_satang: 2_640_000_00 },
        { code: "1219", name_en: "Accumulated Depreciation", name_th: "ค่าเสื่อมราคาสะสม", account_type: "ASSET", balance_satang: -528_000_00 },
        { code: "2110", name_en: "Vendor Payables", name_th: "เจ้าหนี้การค้า", account_type: "LIABILITY", balance_satang: 312_000_00 },
        { code: "2130", name_en: "Output VAT & PND WHT", name_th: "ภาษีขายและภาษีหัก ณ ที่จ่าย", account_type: "LIABILITY", balance_satang: 84_350_00 },
        { code: "4110", name_en: "Hospital & Longstay Revenue", name_th: "รายได้บริการโรงพยาบาลและ Longstay", account_type: "REVENUE", balance_satang: 4_120_000_00 },
        { code: "5110", name_en: "Medical Supply COGS", name_th: "ต้นทุนเวชภัณฑ์และบริการ", account_type: "EXPENSE", balance_satang: 1_195_000_00 },
        { code: "6110", name_en: "Payroll & SSO Contributions", name_th: "เงินเดือนและเงินสมทบประกันสังคม", account_type: "EXPENSE", balance_satang: 960_000_00 },
      ],
      journal_entries: [
        {
          entry_ref: "JE-2026-0891",
          posting_date: "2026-12-01",
          period: "2026-12",
          memo: "Longstay December recurring billing accrual",
          status: "POSTED",
          total_debit_satang: 267_277_420,
          total_credit_satang: 267_277_420,
          lines: [
            { account_code: "1120", account_name: "Trade & Payer Receivables", debit_satang: 267_277_420, credit_satang: 0 },
            { account_code: "4110", account_name: "Hospital & Longstay Revenue", debit_satang: 0, credit_satang: 267_277_420 },
          ],
        },
        {
          entry_ref: "JE-2026-0890",
          posting_date: "2026-11-30",
          period: "2026-11",
          memo: "Monthly straight-line biomedical depreciation",
          status: "POSTED",
          total_debit_satang: 4_150_000,
          total_credit_satang: 4_150_000,
          lines: [
            { account_code: "5110", account_name: "Medical Supply COGS", debit_satang: 4_150_000, credit_satang: 0 },
            { account_code: "1219", account_name: "Accumulated Depreciation", debit_satang: 0, credit_satang: 4_150_000 },
          ],
        },
        {
          entry_ref: "JE-2026-0884",
          posting_date: "2026-11-28",
          period: "2026-11",
          memo: "Pharmacy sterile saline stock receipt PO-2026-0418",
          status: "POSTED",
          total_debit_satang: 12_500_000,
          total_credit_satang: 12_500_000,
          lines: [
            { account_code: "1150", account_name: "Pharmacy & FEFO Inventory", debit_satang: 12_500_000, credit_satang: 0 },
            { account_code: "2110", account_name: "Vendor Payables", debit_satang: 0, credit_satang: 12_500_000 },
          ],
        },
      ],
      periods: [
        { period: "2026-10", status: "CLOSED", closed_at: "2026-11-05", closed_by: "CFO" },
        { period: "2026-11", status: "OPEN" },
        { period: "2026-12", status: "OPEN" },
      ],
      bank_lines: [
        { id: "BK-2612-01", tx_date: "2026-12-01", bank_account: "KBANK-0192", description: "Corporate wellness settlement", amount_satang: 48_500_000, status: "RECONCILED", matched_entry_ref: "JE-2026-0891" },
        { id: "BK-2612-02", tx_date: "2026-12-02", bank_account: "SCB-8841", description: "Longstay package transfer BKK", amount_satang: 14_200_000, status: "UNMATCHED" },
        { id: "BK-2612-03", tx_date: "2026-12-02", bank_account: "KBANK-0192", description: "Siam MedSupply vendor EFT", amount_satang: -12_500_000, status: "UNMATCHED" },
        { id: "BK-2611-98", tx_date: "2026-11-30", bank_account: "SCB-8841", description: "Insurer GOP batch clearing", amount_satang: 92_000_000, status: "RECONCILED", matched_entry_ref: "JE-2026-0884" },
      ],
      fixed_assets: [
        {
          asset_code: "FA-BME-001",
          name_en: "3T MRI Cryo-Chiller Unit",
          name_th: "ระบบทำความเย็นเครื่อง MRI 3T",
          department: "Radiology",
          cost_satang: 120_000_000,
          salvage_satang: 12_000_000,
          useful_life_months: 60,
          monthly_depreciation_satang: computeMonthlyDepreciationSatang(120_000_000, 12_000_000, 60),
          accumulated_depreciation_satang: 36_000_000,
          nbv_satang: 84_000_000,
        },
        {
          asset_code: "FA-CSSD-004",
          name_en: "Steam Autoclave Sterilizer",
          name_th: "เครื่องนึ่งฆ่าเชื้อแรงดันไอน้ำ",
          department: "CSSD",
          cost_satang: 45_000_000,
          salvage_satang: 3_000_000,
          useful_life_months: 60,
          monthly_depreciation_satang: computeMonthlyDepreciationSatang(45_000_000, 3_000_000, 60),
          accumulated_depreciation_satang: 14_000_000,
          nbv_satang: 31_000_000,
        },
        {
          asset_code: "FA-FLT-009",
          name_en: "Cold-Chain Pharmacy Van",
          name_th: "รถขนส่งยาควบคุมอุณหภูมิ",
          department: "Logistics",
          cost_satang: 68_000_000,
          salvage_satang: 8_000_000,
          useful_life_months: 48,
          monthly_depreciation_satang: computeMonthlyDepreciationSatang(68_000_000, 8_000_000, 48),
          accumulated_depreciation_satang: 15_000_000,
          nbv_satang: 53_000_000,
        },
        {
          asset_code: "FA-IT-012",
          name_en: "Local AI Sovereign Rack",
          name_th: "เซิร์ฟเวอร์ AI ภายในองค์กร",
          department: "IT Infra",
          cost_satang: 31_000_000,
          salvage_satang: 1_000_000,
          useful_life_months: 36,
          monthly_depreciation_satang: computeMonthlyDepreciationSatang(31_000_000, 1_000_000, 36),
          accumulated_depreciation_satang: 5_000_000,
          nbv_satang: 26_000_000,
        },
      ],
    },
    supply_chain: {
      lots: [
        { lot_no: "LOT-SAL-2605X", sku: "SKU-SAL-1000", item_name: "Normal Saline 0.9% 1000mL", warehouse_id: "WH-CENTRAL", warehouse_name: "Central Medical Hub", expiry: "2026-11-15", qty: 180, unit: "bag", unit_cost_satang: 4_500, status: "EXPIRED" },
        { lot_no: "LOT-SAL-2612A", sku: "SKU-SAL-1000", item_name: "Normal Saline 0.9% 1000mL", warehouse_id: "WH-PHARM-DGH9", warehouse_name: "Demo Hospital A Pharmacy Vault", expiry: "2027-02-18", qty: 120, unit: "bag", unit_cost_satang: 4_500, status: "AVAILABLE" },
        { lot_no: "LOT-SAL-2706B", sku: "SKU-SAL-1000", item_name: "Normal Saline 0.9% 1000mL", warehouse_id: "WH-CENTRAL", warehouse_name: "Central Medical Hub", expiry: "2027-08-30", qty: 450, unit: "bag", unit_cost_satang: 4_400, status: "AVAILABLE" },
        { lot_no: "LOT-CEF-2609A", sku: "SKU-VAC-200", item_name: "Cold-Chain Biologic Pack", warehouse_id: "WH-PHARM-DGH9", warehouse_name: "Demo Hospital A Pharmacy Vault", expiry: "2027-03-10", qty: 45, unit: "vial", unit_cost_satang: 38_000, status: "RECALLED" },
        { lot_no: "LOT-GLV-2701C", sku: "SKU-GLV-M", item_name: "Sterile Nitrile Gloves (M)", warehouse_id: "WH-LONGSTAY", warehouse_name: "Longstay Supply Room", expiry: "2028-01-15", qty: 320, unit: "box", unit_cost_satang: 16_500, status: "AVAILABLE" },
      ],
      three_way_matches: [
        {
          id: "3WM-2612-01",
          po_no: "PO-2026-0418",
          grn_no: "GRN-2026-0512",
          bill_no: "BILL-VND-8841",
          vendor_name: "Siam MedSupply Co.",
          po_qty: 100,
          grn_qty: 100,
          bill_qty: 100,
          po_unit_satang: 4_500,
          bill_unit_satang: 4_500,
          po_total_satang: 450_000,
          grn_total_satang: 450_000,
          bill_total_satang: 450_000,
          variance_satang: 0,
          status: "MATCHED",
          reason: "MATCHED",
        },
        {
          id: "3WM-2612-02",
          po_no: "PO-2026-0421",
          grn_no: "GRN-2026-0519",
          bill_no: "BILL-VND-8890",
          vendor_name: "Krungthep Cold Logistics",
          po_qty: 50,
          grn_qty: 40,
          bill_qty: 50,
          po_unit_satang: 38_000,
          bill_unit_satang: 39_500,
          po_total_satang: 1_900_000,
          grn_total_satang: 1_520_000,
          bill_total_satang: 1_975_000,
          variance_satang: 455_000,
          status: "HELD",
          reason: "QTY_EXCEEDS_GRN",
        },
      ],
      rfqs: [
        { rfq_no: "RFQ-2612-09", item_name: "Sterile Surgical Kit (500 sets)", vendor_name: "Bangkok Sterile Co.", lead_time_days: 3, qty: 500, unit_price_satang: 18_500, total_satang: 9_250_000, status: "RECOMMENDED" },
        { rfq_no: "RFQ-2612-09", item_name: "Sterile Surgical Kit (500 sets)", vendor_name: "Pacific Med Group", lead_time_days: 5, qty: 500, unit_price_satang: 19_200, total_satang: 9_600_000, status: "SHORTLISTED" },
        { rfq_no: "RFQ-2612-09", item_name: "Sterile Surgical Kit (500 sets)", vendor_name: "Chao Phraya Supply", lead_time_days: 7, qty: 500, unit_price_satang: 20_000, total_satang: 10_000_000, status: "STANDBY" },
      ],
    },
    operations: {
      cmms_assets: [
        { asset_tag: "BME-9-0142", name_en: "Infusion Pump Channel A", name_th: "เครื่องให้สารน้ำอัตโนมัติ", department: "ICU Wing 4", next_pm_date: "2026-11-28", calibration_expiry: "2026-12-20", status: "PM_OVERDUE" },
        { asset_tag: "BME-9-0410", name_en: "Defibrillator Monitor M2", name_th: "เครื่องกระตุกหัวใจพร้อมมอนิเตอร์", department: "ER Bay 2", next_pm_date: "2026-12-12", calibration_expiry: "2026-12-08", status: "CAL_DUE_SOON" },
        { asset_tag: "BME-1-0058", name_en: "Oxygen Manifold Sensor", name_th: "เซนเซอร์วัดแรงดันออกซิเจนกลาง", department: "Plant Room", next_pm_date: "2027-01-15", calibration_expiry: "2027-02-01", status: "OPERATIONAL" },
        { asset_tag: "BME-9-0377", name_en: "Portable Ultrasound B4", name_th: "เครื่องอัลตราซาวด์เคลื่อนที่", department: "OPD Orthopaedics", next_pm_date: "2026-12-03", calibration_expiry: "2026-12-01", status: "DOWN" },
      ],
      cmms_work_orders: [
        { wo_no: "WO-2612-011", asset_tag: "BME-9-0377", wo_type: "CORRECTIVE", priority: "HIGH", summary: "Replace probe connector housing & run ISO leak test", status: "IN_PROGRESS", scheduled_date: "2026-12-02" },
        { wo_no: "WO-2612-012", asset_tag: "BME-9-0142", wo_type: "PM", priority: "HIGH", summary: "Quarterly flow-rate verification & battery check", status: "OPEN", scheduled_date: "2026-12-02" },
      ],
      helpdesk_tickets: [
        { ticket_no: "HD-2612-104", subject: "Cold-chain refrigerator sensor gateway timeout (Demo Hospital A)", department: "Pharmacy Vault", priority: "CRITICAL", sla_due: "2026-12-02 05:00", escalated: true, status: "IN_PROGRESS" },
        { ticket_no: "HD-2612-108", subject: "POS PromptPay slip printer thermal jam", department: "Cashier Counter 3", priority: "HIGH", sla_due: "2026-12-02 09:00", escalated: false, status: "OPEN" },
        { ticket_no: "HD-2612-112", subject: "Longstay Wi-Fi VLAN provisioning for Suite 402", department: "Longstay Ops", priority: "NORMAL", sla_due: "2026-12-03 17:00", escalated: false, status: "OPEN" },
      ],
      projects: [
        { project_code: "PRJ-JCI-2026", project_name: "JCI 8th Edition Readiness Audit", owner: "Quality & Safety", hours_logged: 142, billable_rate_satang: 180_000, billable_total_satang: 25_560_000, status: "ON_TRACK" },
        { project_code: "PRJ-HIS-TIE", project_name: "HIS HL7-GL Zero-Variance Rollout", owner: "Finance Systems", hours_logged: 96, billable_rate_satang: 220_000, billable_total_satang: 21_120_000, status: "ACTIVE" },
        { project_code: "PRJ-LS-WING", project_name: "Longstay Wellness Wing Expansion", owner: "Facility Ops", hours_logged: 64, billable_rate_satang: 150_000, billable_total_satang: 9_600_000, status: "REVIEW" },
      ],
      mrp_orders: [
        { mo_no: "MO-2612-003", bom_code: "BOM-SURG-PACK", product_name: "Sterile Procedure Pack A", qty_target: 250, components_reserved: true, status: "IN_PRODUCTION" },
        { mo_no: "MO-2612-004", bom_code: "BOM-ORS-KIT", product_name: "Hospital Electrolyte Kit", qty_target: 600, components_reserved: true, status: "READY" },
        { mo_no: "MO-2612-005", bom_code: "BOM-LS-WELC", product_name: "Longstay Resident Welcome Kit", qty_target: 80, components_reserved: false, status: "PLANNED" },
      ],
      fleet: [
        { plate_no: "กข-8842 กทม", vehicle_type: "ALS Ambulance #01", station: "Demo Hospital A ER", insurance_expiry: "2027-04-30", odometer_km: 48_210, status: "READY" },
        { plate_no: "กค-1190 กทม", vehicle_type: "Cold-Chain Van #02", station: "Central Hub", insurance_expiry: "2026-12-18", odometer_km: 91_450, status: "MAINTENANCE_DUE" },
        { plate_no: "ขง-5501 กทม", vehicle_type: "Longstay Shuttle EV", station: "Longstay Residence", insurance_expiry: "2027-08-15", odometer_km: 19_300, status: "DISPATCHED" },
      ],
    },
    hr_dms: {
      payroll_samples: [
        calculatePayroll2026Local(1_500_000, "Junior Pharmacy Tech (฿15,000)"),
        calculatePayroll2026Local(1_750_000, "Ward Coordinator (฿17,500 Cap)"),
        calculatePayroll2026Local(3_000_000, "Registered Nurse Lead (฿30,000)"),
        calculatePayroll2026Local(8_500_000, "Finance Controller (฿85,000)"),
      ],
      leave_records: [
        { id: "LV-2612-01", employee_name: "Supaporn K.", leave_type: "MATERNITY", days: 120, employer_paid_days: 60, sso_paid_days: 60, pay_rate_bps: 10_000, status: "APPROVED", note: "LPA No. 9: 60d employer + 60d SSO" },
        { id: "LV-2612-02", employee_name: "Nattapong T.", leave_type: "PATERNITY", days: 15, employer_paid_days: 15, sso_paid_days: 0, pay_rate_bps: 10_000, status: "APPROVED", note: "LPA No. 9: 15d paid paternity" },
        { id: "LV-2612-03", employee_name: "Wipawee S.", leave_type: "NEWBORN_CARE", days: 10, employer_paid_days: 10, sso_paid_days: 0, pay_rate_bps: 5_000, status: "PENDING", note: "LPA No. 9: 50% pay newborn care" },
      ],
      shifts: [
        { shift_id: "SH-01", staff_name: "RN Chalita P.", unit: "Longstay Wellness Floor 3", shift_window: "morning", shift_date: "2026-12-02", role: "Charge Nurse" },
        { shift_id: "SH-02", staff_name: "RPh Somchai W.", unit: "Central FEFO Pharmacy", shift_window: "afternoon", shift_date: "2026-12-02", role: "Duty Pharmacist" },
        { shift_id: "SH-03", staff_name: "Eng. Krit N.", unit: "Biomed & Cold-Chain On-Call", shift_window: "night", shift_date: "2026-12-02", role: "Biomed Engineer" },
      ],
      credentials: [
        { staff_name: "Dr. Anuchit R.", license_no: "MD-LIC-40812", profession: "Medical Practitioner", expires_at: "2026-12-28", days_left: 26, status: "EXPIRING_SOON" },
        { staff_name: "RN Chalita P.", license_no: "RN-LIC-77210", profession: "Nursing & Midwifery", expires_at: "2027-01-14", days_left: 43, status: "RENEWAL_DUE" },
        { staff_name: "RPh Somchai W.", license_no: "RPH-LIC-19044", profession: "Pharmacy Council", expires_at: "2028-06-30", days_left: 576, status: "VALID" },
      ],
      subscriptions: [
        { sub_no: "SUB-LS-401", plan_name: "Longstay Assisted Suite (Monthly)", unit_ref: "LS-SUITE-401", mrr_satang: 12_500_000, arr_satang: 150_000_000, next_billing_date: "2027-01-01", status: "ACTIVE" },
        { sub_no: "SUB-LS-408", plan_name: "Longstay Rehab Plus", unit_ref: "LS-SUITE-408", mrr_satang: 16_800_000, arr_satang: 201_600_000, next_billing_date: "2027-01-01", status: "ACTIVE" },
        { sub_no: "SUB-CORP-19", plan_name: "Corporate Preventive Retainer", unit_ref: "CORP-BKK-19", mrr_satang: 8_400_000, arr_satang: 100_800_000, next_billing_date: "2026-12-20", status: "RENEWAL" },
      ],
      dms_sops: [
        { doc_id: "SOP-JCI-MMU-04", title_en: "FEFO Cold-Chain & Batch Recall Protocol", title_th: "มาตรฐานคลังยา FEFO และการเรียกคืนล็อต", version: "v3.2", status: "ACTIVE", review_due_date: "2027-03-01", owner: "Chief Pharmacist" },
        { doc_id: "SOP-FIN-3WAY-01", title_en: "PO–GRN–Bill 3-Way Match & Period Close", title_th: "การตรวจรับ 3 ทางและปิดงวดบัญชี", version: "v2.1", status: "ACTIVE", review_due_date: "2027-01-31", owner: "Financial Controller" },
        { doc_id: "SOP-HR-LPA9-01", title_en: "LPA No. 9 Leave & 2026 SSO Payroll Guide", title_th: "ระเบียบวันลา ฉบับที่ 9 และประกันสังคม 2569", version: "v1.0", status: "APPROVED", review_due_date: "2027-06-30", owner: "People Operations" },
        { doc_id: "SOP-IT-CAMEL-02", title_en: "AI Maker-Checker & Non-SaMD Boundary", title_th: "การกำกับ AI Maker-Checker และ Non-SaMD", version: "v1.4", status: "DRAFT", review_due_date: "2026-12-15", owner: "CISO / AI Governance" },
      ],
    },
  };

  const approvals: AiApprovalItem[] = [
    {
      id: "apr-101",
      action_type: "draft_journal_entry",
      status: "PENDING_APPROVAL",
      proposed_by: "AI Financial Advisor (propose_erp_action)",
      created_at: "2026-12-02 03:15",
      rationale: "Accrue Q4 cold-chain energy surcharge (฿14,500.00 balanced Debit 5110 / Credit 2110).",
      camel_tainted: false,
      payload: { posting_date: "2026-12-02", debit_account: "5110", credit_account: "2110", amount_satang: 1_450_000 },
    },
    {
      id: "apr-102",
      action_type: "create_cmms_work_order",
      status: "PENDING_APPROVAL",
      proposed_by: "AI Ops Triage (propose_erp_action)",
      created_at: "2026-12-02 03:20",
      rationale: "Schedule preventive calibration for Defibrillator Monitor BME-9-0410 before Dec 8 expiry.",
      camel_tainted: false,
      payload: { asset_tag: "BME-9-0410", wo_type: "CALIBRATION", priority: "HIGH" },
    },
    {
      id: "apr-103",
      action_type: "flag_lot_recall",
      status: "PENDING_APPROVAL",
      proposed_by: "AI Supply Guard (propose_erp_action)",
      created_at: "2026-12-02 03:28",
      rationale: "External vendor email snippet mentioned seal variance on LOT-SAL-2612A; CaMeL flagged untrusted external text for human Checker review.",
      camel_tainted: true,
      taint_source: "untrusted_vendor_email",
      payload: { lot_no: "LOT-SAL-2612A", sku: "SKU-SAL-1000", quarantine_qty: 120 },
    },
  ];

  const memories: AiHarnessMemoryItem[] = [
    {
      id: "mem-s-1",
      tier: "semantic",
      kind: "fact",
      subject: "sso_cap_2026",
      content: "Thai 2026 SSO Section 33 wage ceiling is 17,500 THB (875 THB/party at 5%), effective Jan 2026.",
      valid_from: "2026-01-01T00:00:00Z",
      valid_to: null,
      superseded_by: null,
      revision: 2,
      confidence: 0.99,
    },
    {
      id: "mem-s-0",
      tier: "semantic",
      kind: "fact",
      subject: "sso_cap_2026",
      content: "Legacy SSO wage ceiling was 15,000 THB (750 THB/party at 5%).",
      valid_from: "2024-01-01T00:00:00Z",
      valid_to: "2025-12-31T23:59:59Z",
      superseded_by: "mem-s-1",
      revision: 1,
      confidence: 0.95,
    },
    {
      id: "mem-e-1",
      tier: "episodic",
      kind: "preference",
      subject: "morning_briefing",
      content: "Executive prefers bilingual TH/EN variance summary before 08:00 ICT.",
      valid_from: "2026-11-28T07:30:00Z",
      valid_to: null,
      superseded_by: null,
      revision: 1,
      confidence: 0.92,
    },
    {
      id: "mem-p-1",
      tier: "procedural",
      kind: "decision",
      subject: "maker_checker_gate",
      content: "All AI-proposed GL postings and lot recalls require Maker-Checker approval; never auto-commit tainted inputs.",
      valid_from: "2026-11-15T00:00:00Z",
      valid_to: null,
      superseded_by: null,
      revision: 1,
      confidence: 1.0,
    },
  ];

  return { overview, approvals, memories };
}

let state: FixtureState = buildInitialState();

export function resetErpSuiteFixtures(): void {
  state = buildInitialState();
}

export function getFixtureErpOverview(): ErpOverviewData {
  return structuredClone(state.overview);
}

export function fixtureHarnessStatus(): AiHarnessStatus {
  const pending = state.approvals.filter((a) => a.status === "PENDING_APPROVAL").length;
  return {
    rag_ready: true,
    rrf_k: 60,
    jci_sop_count: 14,
    non_samd_guard: true,
    camel_enabled: true,
    memory_tiers: ["semantic", "episodic", "procedural"],
    pending_approvals: pending,
    tools: [
      { name: "think", capability: "read_only", description: "Side-effect-free policy deliberation scratchpad" },
      { name: "get_hospital_overview", capability: "read_only", description: "HIS-GL tie-out, IPD WIP, DF 40(6), Mixed VAT 90%" },
      { name: "search_hospital_sop", capability: "read_only", description: "JCI 8th Ed. bilingual SOP retriever with Non-SaMD guard" },
      { name: "check_gworkspace_dlp", capability: "read_only", description: "Zero-PHI DLP check prior to external drafts" },
      { name: "get_erp_suite_overview", capability: "read_only", description: "Odoo-parity GL, FEFO, 3-Way Match, CMMS, HR 2026 metrics" },
      { name: "propose_erp_action", capability: "maker_checker", description: "CaMeL-checked staging gate into PENDING_APPROVAL queue" },
      { name: "get_finance_overview", capability: "read_only", description: "Cash balance, AR/AP, and overdue invoices in satang" },
      { name: "list_invoices", capability: "read_only", description: "List invoices and exact Baht balances" },
      { name: "list_expenses", capability: "read_only", description: "Inspect expense claims and approvals" },
      { name: "observe_sales_team", capability: "read_only", description: "Sales rep pipeline and telesale conversion" },
      { name: "observe_crm_inbox", capability: "read_only", description: "Customer CRM inbox and RFM segments" },
      { name: "list_team_activity", capability: "read_only", description: "Non-sensitive employee roster and POS orders" },
      { name: "list_inventory_products", capability: "read_only", description: "SKU catalog and warehouse capacity" },
      { name: "search_knowledge_rag", capability: "read_only", description: "Hybrid FTS5 + Vector RRF enterprise search" },
      { name: "search_data_factory", capability: "read_only", description: "Admin-only Data Factory lineage search" },
      { name: "recall_memory", capability: "read_only", description: "Retrieve active bi-temporal memories" },
      { name: "save_memory", capability: "memory_write", description: "Save PII-scrubbed semantic/episodic fact" },
      { name: "forget_memory", capability: "memory_write", description: "Deactivate or remove obsolete memory" },
    ],
  };
}

export function fixtureListApprovals(): AiApprovalItem[] {
  return structuredClone(state.approvals);
}

const FIXTURE_RAG_CORPUS: AiRagSearchResult["hits"] = [
  {
    id: "sop-mmu-04",
    citation_id: "SOP-JCI-MMU-04#3.2",
    source_doc: "SOP-JCI-MMU-04",
    section: "MMU.04 · FEFO & Cold Chain",
    title: "[JCI 8th Ed.] Pharmacy FEFO Allocation & Recall Quarantine",
    href: "/erp-suite",
    content: "Expired or recalled lots must be hard-blocked at allocation. Cold-chain excursions above 8.0 °C trigger immediate quarantine and batch recall tracing.",
    match_kind: "rrf_bm25_vec",
    score: 0.0328,
    grounded: true,
  },
  {
    id: "sop-fin-3way",
    citation_id: "SOP-FIN-3WAY-01#2.1",
    source_doc: "SOP-FIN-3WAY-01",
    section: "Finance · 3-Way Match",
    title: "PO–GRN–Vendor Bill Matching & Period Close Controls",
    href: "/erp-suite",
    content: "Vendor bills exceeding GRN received quantity or unit-price tolerance are automatically HELD for AP Controller inspection. Closed periods reject direct JEs.",
    match_kind: "rrf_fts5",
    score: 0.0312,
    grounded: true,
  },
  {
    id: "sop-hr-lpa9",
    citation_id: "SOP-HR-LPA9-01#1.0",
    source_doc: "SOP-HR-LPA9-01",
    section: "HR 2026 · SSO & LPA No. 9",
    title: "Thai 2026 SSO 17,500 THB Wage Cap & LPA No. 9 Leave Policy",
    href: "/erp-suite",
    content: "SSO Section 33 caps monthly wage base at 17,500 THB (875 THB max contribution at 5%). LPA No. 9 grants 120d maternity (60d employer) and 15d paid paternity.",
    match_kind: "rrf_graph",
    score: 0.0294,
    grounded: true,
  },
  {
    id: "sop-jci-sqe",
    citation_id: "SOP-JCI-SQE-02#4.1",
    source_doc: "SOP-JCI-SQE-02",
    section: "JCI SQE · Primary Source Verification",
    title: "Medical & Nursing License Expiry Monitoring (SQE.01.03)",
    href: "/erp-suite",
    content: "Professional licenses expiring within 30 days raise high-priority SQE alerts before shift scheduling across 24/7 clinical support units.",
    match_kind: "rrf_bm25",
    score: 0.0278,
    grounded: true,
  },
];

export function fixtureSearchRag(query: string): AiRagSearchResult {
  const q = query.trim().toLowerCase();
  const hits = q
    ? FIXTURE_RAG_CORPUS.filter(
        (h) =>
          h.title.toLowerCase().includes(q) ||
          h.content.toLowerCase().includes(q) ||
          h.section.toLowerCase().includes(q) ||
          h.source_doc.toLowerCase().includes(q),
      )
    : FIXTURE_RAG_CORPUS;
  return {
    query,
    status: hits.length > 0 ? "answered" : "no_evidence",
    non_samd_enforced: true,
    hits: hits.length > 0 ? hits : FIXTURE_RAG_CORPUS.slice(0, 2),
  };
}

export function fixtureListMemories(q = "", tier: "all" | MemoryTier = "all", includeHistory = false): AiHarnessMemoryItem[] {
  const cleanQ = q.trim().toLowerCase();
  return structuredClone(
    state.memories.filter((m) => {
      if (!includeHistory && m.valid_to) return false;
      if (tier !== "all" && m.tier !== tier) return false;
      if (cleanQ && !m.content.toLowerCase().includes(cleanQ) && !(m.subject ?? "").toLowerCase().includes(cleanQ)) return false;
      return true;
    }),
  );
}

export function fixtureRememberMemory(input: { content: string; tier: MemoryTier; subject?: string }): AiHarnessMemoryItem {
  const now = "2026-12-02T03:45:00Z";
  const newId = `mem-${Date.now().toString(36)}-${state.memories.length + 1}`;
  const subj = input.subject?.trim();
  if (subj) {
    for (const m of state.memories) {
      if (m.tier === input.tier && m.subject === subj && !m.valid_to) {
        m.valid_to = now;
        m.superseded_by = newId;
      }
    }
  }
  const item: AiHarnessMemoryItem = {
    id: newId,
    tier: input.tier,
    kind: input.tier === "procedural" ? "decision" : input.tier === "episodic" ? "preference" : "fact",
    subject: subj || undefined,
    content: input.content.trim(),
    valid_from: now,
    valid_to: null,
    superseded_by: null,
    revision: 1,
    confidence: 0.96,
  };
  state.memories = [item, ...state.memories];
  return structuredClone(item);
}

export function fixtureForgetMemory(id: string): { ok: boolean; id: string } {
  state.memories = state.memories.filter((m) => m.id !== id);
  return { ok: true, id };
}
