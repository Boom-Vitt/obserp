import { workspaceFetch } from "./workspaceFetch";
/**
 * Typed API client for Odoo-parity ERP Suite (/api/v2/erp/*) and Frontier AI Harness
 * (/api/v2/ai/harness/status, /api/v2/ai/approvals, /api/v2/ai/rag/search, /api/v2/ai/memories).
 *
 * All money fields use integer satang (1 THB = 100 satang) with zero float money arithmetic.
 * Fails closed on 401/403 (ErpAuthError); missing and offline endpoints report errors.
 */

import { notifyUnauthorized } from "./api";
import { bangkokToday } from "./invoiceStatus";

export type Satang = number;
type DataSource = "live" | "fixture";

interface ApiResult<T> {
  source: DataSource;
  data: T;
}

export class ErpAuthError extends Error {
  constructor(message: string) {
    super(message);
    this.name = "ErpAuthError";
  }
}

/** A manual entry lowers patient receivables without money received (obserpd receivable_write_off). */
export class ErpWriteOffRefusal extends Error {}

export const SSO_2026_WAGE_CAP_SATANG = 1_750_000;
const SSO_2026_WAGE_FLOOR_SATANG = 165_000;
export const SSO_2026_MAX_SATANG = 87_500;

export interface ErpCoaAccount {
  code: string;
  name_en: string;
  name_th: string;
  account_type: "ASSET" | "LIABILITY" | "EQUITY" | "REVENUE" | "EXPENSE";
  balance_satang: Satang;
}

export interface ErpJournalLine {
  account_code: string;
  account_name?: string;
  debit_satang: Satang;
  credit_satang: Satang;
}

export interface ErpJournalEntry {
  entry_ref: string;
  posting_date: string;
  period: string;
  memo: string;
  status: "POSTED" | "REVERSED";
  total_debit_satang: Satang;
  total_credit_satang: Satang;
  lines: ErpJournalLine[];
}

export interface ErpFiscalPeriod {
  period: string;
  status: "OPEN" | "CLOSED";
  closed_at?: string;
  closed_by?: string;
}

export interface ErpPeriodLock extends ErpFiscalPeriod {
  status: "CLOSED";
  closed_at: string;
  already_closed: boolean;
}

const periodCloseUrl = "/api/v2/erp/accounting/periods/close";
export class ErpPeriodRefusal extends Error {
  constructor(readonly reason: "unfinished" | "rejected" | "stale" | "offline") {
    super(reason);
  }
}

// Match periodEnd in erpmodules, including the supported year range.
export function erpPeriodEnd(period: string): string | undefined {
  if (typeof period !== "string" || !/^20\d\d-(0[1-9]|1[0-2])$/.test(period)) return;
  return new Date(Date.UTC(Number(period.slice(0, 4)), Number(period.slice(5)), 0)).toISOString().slice(0, 10);
}

export interface ErpBankStatementLine {
  id: string;
  tx_date: string;
  bank_account: string;
  description: string;
  amount_satang: Satang;
  status: "RECONCILED" | "UNMATCHED";
  matched_entry_ref?: string;
}

export interface ErpFixedAsset {
  asset_code: string;
  name_en: string;
  name_th: string;
  department: string;
  cost_satang: Satang;
  salvage_satang: Satang;
  useful_life_months: number;
  monthly_depreciation_satang: Satang;
  accumulated_depreciation_satang: Satang;
  posted_depreciation_satang?: Satang;
  nbv_satang: Satang;
}

export interface ErpStockLot {
  lot_no: string;
  sku: string;
  item_name: string;
  warehouse_id: string;
  warehouse_name: string;
  expiry: string;
  qty: number;
  unit: string;
  unit_cost_satang: Satang;
  status: "AVAILABLE" | "EXPIRED" | "RECALLED";
}

export interface ErpFefoPick {
  lot_no: string;
  warehouse_id: string;
  expiry: string;
  qty: number;
}

export interface ErpBlockedLot {
  lot_no: string;
  warehouse_id: string;
  expiry: string;
  qty: number;
  reason: "EXPIRED" | "RECALLED";
}

export interface ErpFefoResult {
  status: "ALLOCATED" | "SHORTAGE";
  sku: string;
  requested_qty: number;
  allocated_qty: number;
  shortage_qty: number;
  picks: ErpFefoPick[];
  blocked_lots: ErpBlockedLot[];
}

export interface ErpLotRecallTrace {
  lot_no: string;
  sku: string;
  item_name: string;
  status: "AVAILABLE" | "EXPIRED" | "RECALLED";
  supplier_po: string;
  supplier_name: string;
  received_date: string;
  quarantined_qty: number;
  warehouses: Array<{ warehouse_id: string; qty: number; status: string }>;
  issued_destinations: Array<{ department: string; encounter_ref: string; qty: number; issued_at: string }>;
}

/** One product in one warehouse, from the organisation's own stock under the caller's stock rights. */
export interface ErpStockOnHand {
  sku: string;
  name: string;
  warehouse_code: string;
  warehouse_name: string;
  qty_on_hand: number;
  unit: string;
  /** Absent for a caller without finance or purchases access. */
  value_satang?: Satang;
  lots_in_stock: number;
  reorder_min: number;
  under_reorder: boolean;
  near_expiry: boolean;
  expired: boolean;
  expiring_lots: Array<{ lot_number: string; expiry_date: string; quantity: number; expired: boolean }>;
}

/** A real lot's recall trace: receipts and issues by date and quantity, with no document or patient references. */
export interface ErpStockLotTrace {
  lot_number: string;
  sku: string;
  name: string;
  warehouse_code: string;
  warehouse_name: string;
  expiry_date: string | null;
  quantity: number;
  unit: string;
  moves: Array<{ moved_at: string; kind: string; quantity: number; source_type: string }>;
}

/** The book's sample trace, or the organisation's real lots of that number. */
export type ErpLotRecall = ErpLotRecallTrace | { stock: ErpStockLotTrace[] };

export interface ThreeWayMatchInput {
  po_no: string;
  po_qty: number;
  po_unit_satang: Satang;
  grn_no: string;
  grn_qty: number;
  bill_no: string;
  bill_qty: number;
  bill_unit_satang: Satang;
  tolerance_bps?: number;
}

export interface ErpThreeWayMatchRecord {
  id: string;
  po_no: string;
  grn_no: string;
  bill_no: string;
  vendor_name: string;
  po_qty: number;
  grn_qty: number;
  bill_qty: number;
  po_unit_satang: Satang;
  bill_unit_satang: Satang;
  po_total_satang: Satang;
  grn_total_satang: Satang;
  bill_total_satang: Satang;
  variance_satang: Satang;
  status: "MATCHED" | "HELD";
  reason: string;
}

export interface ErpRfqQuote {
  rfq_no: string;
  item_name: string;
  vendor_name: string;
  lead_time_days: number;
  qty: number;
  unit_price_satang: Satang;
  total_satang: Satang;
  status: "RECOMMENDED" | "SHORTLISTED" | "STANDBY";
}

export interface ErpCmmsAsset {
  asset_tag: string;
  name_en: string;
  name_th: string;
  department: string;
  next_pm_date: string;
  calibration_expiry: string;
  status: "OPERATIONAL" | "PM_OVERDUE" | "CAL_DUE_SOON" | "DOWN";
}

export interface ErpCmmsWorkOrder {
  wo_no: string;
  asset_tag: string;
  wo_type: "PM" | "CALIBRATION" | "CORRECTIVE";
  priority: "HIGH" | "NORMAL";
  summary: string;
  status: "OPEN" | "IN_PROGRESS" | "COMPLETED";
  scheduled_date: string;
}

export interface ErpHelpdeskTicket {
  ticket_no: string;
  subject: string;
  department: string;
  priority: "CRITICAL" | "HIGH" | "NORMAL";
  sla_due: string;
  escalated: boolean;
  status: "OPEN" | "IN_PROGRESS" | "RESOLVED";
}

export interface ErpProjectTimesheet {
  project_code: string;
  project_name: string;
  owner: string;
  hours_logged: number;
  billable_rate_satang: Satang;
  billable_total_satang: Satang;
  status: "ACTIVE" | "ON_TRACK" | "REVIEW";
}

export interface ErpMrpOrder {
  mo_no: string;
  bom_code: string;
  product_name: string;
  qty_target: number;
  components_reserved: boolean;
  status: "IN_PRODUCTION" | "READY" | "PLANNED";
}

export interface ErpFleetVehicle {
  plate_no: string;
  vehicle_type: string;
  station: string;
  insurance_expiry: string;
  odometer_km: number;
  status: "READY" | "DISPATCHED" | "MAINTENANCE_DUE";
}

export interface ErpPayroll2026Result {
  employee_name?: string;
  gross_monthly_satang: Satang;
  sso_wage_base_satang: Satang;
  sso_employee_satang: Satang;
  sso_employer_satang: Satang;
  pnd1_wht_satang: Satang;
  net_pay_satang: Satang;
  sso_capped: boolean;
}

export type LpaLeaveType = "MATERNITY" | "PATERNITY" | "NEWBORN_CARE" | "ANNUAL" | "SICK";

export interface ErpLeaveValidationResult {
  leave_type: LpaLeaveType;
  requested_days: number;
  statutory_cap_days: number;
  employer_paid_days: number;
  sso_paid_days: number;
  pay_rate_bps: number;
  allowed: boolean;
  rule_note: string;
}

export interface ErpLeaveRecord {
  id: string;
  employee_name: string;
  leave_type: LpaLeaveType;
  days: number;
  employer_paid_days: number;
  sso_paid_days: number;
  pay_rate_bps: number;
  status: "APPROVED" | "PENDING";
  note: string;
}

export interface ErpShiftRosterEntry {
  shift_id: string;
  staff_name: string;
  unit: string;
  shift_window: "morning" | "afternoon" | "night";
  shift_date: string;
  role: string;
}

export interface ErpCredentialAlert {
  staff_name: string;
  license_no: string;
  profession: string;
  expires_at: string;
  days_left?: number;
  status?: "EXPIRING_SOON" | "RENEWAL_DUE" | "VALID";
}

export interface ErpSubscriptionRecord {
  sub_no: string;
  plan_name: string;
  unit_ref: string;
  mrr_satang: Satang;
  arr_satang: Satang;
  next_billing_date: string;
  status: "ACTIVE" | "RENEWAL";
}

export interface ErpDmsSop {
  doc_id: string;
  title_en: string;
  title_th: string;
  version: string;
  status: "ACTIVE" | "APPROVED" | "DRAFT";
  review_due_date: string;
  owner: string;
}

export interface ErpOverviewData {
  as_of: string;
  accounting: {
    coa: ErpCoaAccount[];
    journal_entries: ErpJournalEntry[];
    periods: ErpFiscalPeriod[];
    bank_lines: ErpBankStatementLine[];
    bank_account_code?: string;
    fixed_assets: ErpFixedAsset[];
  };
  supply_chain: {
    lots: ErpStockLot[];
    /** The organisation's own stock; absent when the server has no stock store (fixture mode). */
    on_hand?: ErpStockOnHand[];
    items?: Array<{ sku: string; name: string }>;
    warehouses?: string[];
    purchase_order_lines?: Array<{
      po_no: string;
      sku: string;
      po_qty: number;
      po_unit_satang: Satang;
      grn_no: string;
      grn_qty: number;
    }>;
    three_way_matches: ErpThreeWayMatchRecord[];
    rfqs: ErpRfqQuote[];
  };
  operations: {
    cmms_assets: ErpCmmsAsset[];
    cmms_work_orders: ErpCmmsWorkOrder[];
    helpdesk_tickets: ErpHelpdeskTicket[];
    projects: ErpProjectTimesheet[];
    mrp_orders: ErpMrpOrder[];
    fleet: ErpFleetVehicle[];
  };
  hr_dms: {
    payroll_samples: ErpPayroll2026Result[];
    employees?: Array<{ id: string; name: string }>;
    saved_payroll?: Array<{ period: string; gross_satang: Satang; sso_employee_satang: Satang }>;
    leave_records: ErpLeaveRecord[];
    shifts: ErpShiftRosterEntry[];
    credentials: ErpCredentialAlert[];
    mrr_satang?: Satang;
    subscriptions: ErpSubscriptionRecord[];
    dms_sops: ErpDmsSop[];
  };
}

export interface AiHarnessToolInfo {
  name: string;
  capability: "read_only" | "memory_write" | "maker_checker";
  description: string;
}

export interface AiHarnessStatus {
  rag_ready: boolean;
  rrf_k: number;
  jci_sop_count: number;
  non_samd_guard: boolean;
  camel_enabled: boolean;
  memory_tiers: Array<"semantic" | "episodic" | "procedural">;
  pending_approvals: number;
  tools: AiHarnessToolInfo[];
}

export interface AiApprovalItem {
  source_unavailable?: boolean;
  id: string;
  action_type: string;
  module?: string;
  status: "PENDING_APPROVAL" | "APPROVED" | "REJECTED";
  proposed_by: string;
  proposed_by_label?: string;
  created_at: string;
  rationale: string;
  camel_tainted: boolean;
  taint_source?: string;
  payload: Record<string, unknown>;
  /** How much a drafted journal lowers patient receivables without money received. */
  write_off_satang?: number;
  decided_at?: string;
  decision_reason?: string;
  executed_record_ref?: string;
}

export interface AiRagCitationHit {
  id: string;
  citation_id: string;
  source_doc: string;
  section: string;
  title: string;
  href: string;
  content: string;
  match_kind: string;
  score: number;
  grounded: boolean;
}

export interface AiRagSearchResult {
  query: string;
  status: "answered" | "no_evidence" | "refused_clinical" | "refused_sensitive_data";
  message?: string;
  non_samd_enforced: boolean;
  hits: AiRagCitationHit[];
}

export type MemoryTier = "semantic" | "episodic" | "procedural";

export interface AiHarnessMemoryItem {
  id: string;
  tier: MemoryTier;
  kind: string;
  subject?: string;
  content: string;
  valid_from: string;
  valid_to?: string | null;
  superseded_by?: string | null;
  revision: number;
  confidence: number;
}

type Rec = Record<string, unknown>;
const isRec = (v: unknown): v is Rec => typeof v === "object" && v !== null && !Array.isArray(v);

/** Enforces integer-satang and integer-bps invariants at trust boundaries without blocking AI confidence floats. */
export function satangFieldsAreIntegers(v: unknown, parentKey = ""): boolean {
  if (typeof v === "number") {
    if (parentKey.endsWith("_satang") || parentKey.endsWith("_bps")) {
      return Number.isSafeInteger(v);
    }
    return true;
  }
  if (Array.isArray(v)) {
    return v.every((item) => satangFieldsAreIntegers(item, parentKey));
  }
  if (isRec(v)) {
    return Object.entries(v).every(([k, val]) => satangFieldsAreIntegers(val, k));
  }
  return true;
}

/** Formats integer satang into comma-grouped Baht string via pure BigInt string slicing. */
export function formatSatang(satang: Satang): string {
  if (!Number.isSafeInteger(satang)) return "0.00";
  const neg = satang < 0;
  const abs = neg ? -BigInt(satang) : BigInt(satang);
  const whole = abs / 100n;
  const dec = (abs % 100n).toString().padStart(2, "0");
  const grouped = whole.toString().replace(/\B(?=(\d{3})+(?!\d))/g, ",");
  return `${neg ? "-" : ""}${grouped}.${dec}`;
}

export function formatBaht(satang: Satang): string {
  return `฿${formatSatang(satang)}`;
}

/** Exact Baht string parser ("17,500" or "875.50" -> 1750000 or 87550). No parseFloat. */
export function parseBahtToSatang(raw: string): Satang | null {
  const cleaned = raw.trim().replace(/,/g, "").replace(/\s+/g, "");
  const m = /^(\d{1,13})(?:\.(\d{1,2}))?$/.exec(cleaned);
  if (!m) return null;
  const satang = Number(m[1]) * 100 + Number((m[2] ?? "").padEnd(2, "0"));
  return Number.isSafeInteger(satang) ? satang : null;
}

interface JeEvaluation {
  valid: boolean;
  reason?: "EMPTY_OR_SINGLE_LINE" | "ZERO_AMOUNT" | "UNBALANCED" | "PERIOD_LOCKED" | "INVALID_LINE";
  period: string;
  period_locked: boolean;
  total_debit_satang: Satang;
  total_credit_satang: Satang;
  diff_satang: Satang;
}

export function evaluateJournalEntry(
  lines: Array<{ account_code: string; debit_satang: Satang; credit_satang: Satang }>,
  postingDate: string,
  closedPeriods: string[],
): JeEvaluation {
  const period = postingDate.slice(0, 7);
  const period_locked = closedPeriods.includes(period);
  let total_debit_satang = 0;
  let total_credit_satang = 0;
  let hasInvalidLine = false;

  for (const line of lines) {
    if (
      !line.account_code.trim() ||
      !Number.isSafeInteger(line.debit_satang) ||
      !Number.isSafeInteger(line.credit_satang) ||
      line.debit_satang < 0 ||
      line.credit_satang < 0 ||
      (line.debit_satang > 0) === (line.credit_satang > 0)
    ) {
      hasInvalidLine = true;
    }
    total_debit_satang += Number.isSafeInteger(line.debit_satang) ? line.debit_satang : 0;
    total_credit_satang += Number.isSafeInteger(line.credit_satang) ? line.credit_satang : 0;
  }

  const diff_satang = total_debit_satang - total_credit_satang;
  if (lines.length < 2) {
    return { valid: false, reason: "EMPTY_OR_SINGLE_LINE", period, period_locked, total_debit_satang, total_credit_satang, diff_satang };
  }
  if (hasInvalidLine) {
    return { valid: false, reason: "INVALID_LINE", period, period_locked, total_debit_satang, total_credit_satang, diff_satang };
  }
  if (total_debit_satang <= 0) {
    return { valid: false, reason: "ZERO_AMOUNT", period, period_locked, total_debit_satang, total_credit_satang, diff_satang };
  }
  if (diff_satang !== 0) {
    return { valid: false, reason: "UNBALANCED", period, period_locked, total_debit_satang, total_credit_satang, diff_satang };
  }
  if (period_locked) {
    return { valid: false, reason: "PERIOD_LOCKED", period, period_locked, total_debit_satang, total_credit_satang, diff_satang };
  }
  return { valid: true, period, period_locked, total_debit_satang, total_credit_satang, diff_satang };
}

export function computeMonthlyDepreciationSatang(
  costSatang: Satang,
  salvageSatang: Satang,
  usefulLifeMonths: number,
): Satang {
  if (
    !Number.isSafeInteger(costSatang) ||
    !Number.isSafeInteger(salvageSatang) ||
    !Number.isSafeInteger(usefulLifeMonths) ||
    usefulLifeMonths <= 0 ||
    costSatang <= salvageSatang
  ) {
    return 0;
  }
  const depreciable = BigInt(costSatang - salvageSatang);
  const months = BigInt(usefulLifeMonths);
  return Number((depreciable + months / 2n) / months);
}

export function allocateFefoLots(
  lots: ErpStockLot[],
  req: { sku: string; qty: number; warehouse_id?: string; as_of: string },
): ErpFefoResult {
  const blocked_lots: ErpBlockedLot[] = [];
  const eligible: ErpStockLot[] = [];

  for (const lot of lots) {
    if (lot.sku !== req.sku || lot.qty <= 0) continue;
    if (req.warehouse_id && lot.warehouse_id !== req.warehouse_id) continue;
    if (lot.status === "RECALLED") {
      blocked_lots.push({ lot_no: lot.lot_no, warehouse_id: lot.warehouse_id, expiry: lot.expiry, qty: lot.qty, reason: "RECALLED" });
      continue;
    }
    if (lot.status === "EXPIRED" || lot.expiry <= req.as_of) {
      blocked_lots.push({ lot_no: lot.lot_no, warehouse_id: lot.warehouse_id, expiry: lot.expiry, qty: lot.qty, reason: "EXPIRED" });
      continue;
    }
    eligible.push(lot);
  }

  eligible.sort((a, b) => (a.expiry === b.expiry ? a.lot_no.localeCompare(b.lot_no) : a.expiry.localeCompare(b.expiry)));

  let remaining = Math.max(0, Math.trunc(req.qty));
  const picks: ErpFefoPick[] = [];
  let allocated_qty = 0;

  for (const lot of eligible) {
    if (remaining <= 0) break;
    const take = Math.min(remaining, lot.qty);
    picks.push({ lot_no: lot.lot_no, warehouse_id: lot.warehouse_id, expiry: lot.expiry, qty: take });
    allocated_qty += take;
    remaining -= take;
  }

  return {
    status: remaining === 0 && req.qty > 0 ? "ALLOCATED" : "SHORTAGE",
    sku: req.sku,
    requested_qty: req.qty,
    allocated_qty,
    shortage_qty: remaining,
    picks,
    blocked_lots,
  };
}

export function evaluateThreeWayMatchLocal(req: ThreeWayMatchInput): Omit<ErpThreeWayMatchRecord, "id" | "vendor_name"> {
  const tolerance_bps = req.tolerance_bps ?? 0;
  const po_total_satang = Number(BigInt(req.po_qty) * BigInt(req.po_unit_satang));
  const grn_total_satang = Number(BigInt(req.grn_qty) * BigInt(req.po_unit_satang));
  const bill_total_satang = Number(BigInt(req.bill_qty) * BigInt(req.bill_unit_satang));
  const variance_satang = bill_total_satang - grn_total_satang;

  let status: "MATCHED" | "HELD" = "MATCHED";
  let reason = "MATCHED";

  if (req.grn_qty <= 0) {
    status = "HELD";
    reason = "NO_GRN_RECEIPT";
  } else if (req.bill_qty > req.grn_qty) {
    status = "HELD";
    reason = "QTY_EXCEEDS_GRN";
  } else if (req.bill_qty > req.po_qty) {
    status = "HELD";
    reason = "QTY_EXCEEDS_PO";
  } else if (
    BigInt(Math.abs(req.bill_unit_satang - req.po_unit_satang)) * 10_000n >
    BigInt(req.po_unit_satang) * BigInt(tolerance_bps)
  ) {
    status = "HELD";
    reason = "UNIT_PRICE_VARIANCE";
  }

  return {
    po_no: req.po_no,
    grn_no: req.grn_no,
    bill_no: req.bill_no,
    po_qty: req.po_qty,
    grn_qty: req.grn_qty,
    bill_qty: req.bill_qty,
    po_unit_satang: req.po_unit_satang,
    bill_unit_satang: req.bill_unit_satang,
    po_total_satang,
    grn_total_satang,
    bill_total_satang,
    variance_satang,
    status,
    reason,
  };
}

const THAI_PIT_BRACKETS: Array<{ upTo: bigint; rateBps: bigint }> = [
  { upTo: 15_000_000n, rateBps: 0n },
  { upTo: 30_000_000n, rateBps: 500n },
  { upTo: 50_000_000n, rateBps: 1000n },
  { upTo: 75_000_000n, rateBps: 1500n },
  { upTo: 100_000_000n, rateBps: 2000n },
  { upTo: 200_000_000n, rateBps: 2500n },
  { upTo: 500_000_000n, rateBps: 3000n },
];

function computeAnnualThaiPitSatang(taxableSatang: bigint): bigint {
  let prev = 0n;
  let tax = 0n;
  for (const b of THAI_PIT_BRACKETS) {
    if (taxableSatang <= prev) break;
    const span = (taxableSatang < b.upTo ? taxableSatang : b.upTo) - prev;
    tax += (span * b.rateBps) / 10_000n;
    prev = b.upTo;
  }
  if (taxableSatang > 500_000_000n) {
    tax += ((taxableSatang - 500_000_000n) * 3500n) / 10_000n;
  }
  return tax;
}

/** Exact Thai 2026 Payroll Engine: SSO Sec. 33 17,500 THB wage cap (max 875 THB/party at 5%) + PND1 WHT. */
export function calculatePayroll2026Local(grossMonthlySatang: Satang, employeeName?: string): ErpPayroll2026Result {
  if (!Number.isSafeInteger(grossMonthlySatang) || grossMonthlySatang <= 0) {
    return {
      employee_name: employeeName,
      gross_monthly_satang: 0,
      sso_wage_base_satang: 0,
      sso_employee_satang: 0,
      sso_employer_satang: 0,
      pnd1_wht_satang: 0,
      net_pay_satang: 0,
      sso_capped: false,
    };
  }
  const sso_wage_base_satang = Math.min(Math.max(grossMonthlySatang, SSO_2026_WAGE_FLOOR_SATANG), SSO_2026_WAGE_CAP_SATANG);
  const sso_employee_satang = Math.min(SSO_2026_MAX_SATANG, Number((BigInt(sso_wage_base_satang) * 5n + 50n) / 100n));
  const sso_employer_satang = sso_employee_satang;

  const annualGross = BigInt(grossMonthlySatang) * 12n;
  const expense = annualGross / 2n > 10_000_000n ? 10_000_000n : annualGross / 2n;
  const allowance = 6_000_000n;
  const annualSso = BigInt(sso_employee_satang) * 12n;
  const taxable = annualGross - expense - allowance - annualSso;
  const annualTax = taxable > 0n ? computeAnnualThaiPitSatang(taxable) : 0n;
  const pnd1_wht_satang = Number(annualTax / 12n);
  const net_pay_satang = grossMonthlySatang - sso_employee_satang - pnd1_wht_satang;

  return {
    employee_name: employeeName,
    gross_monthly_satang: grossMonthlySatang,
    sso_wage_base_satang,
    sso_employee_satang,
    sso_employer_satang,
    pnd1_wht_satang,
    net_pay_satang,
    sso_capped: grossMonthlySatang >= SSO_2026_WAGE_CAP_SATANG,
  };
}

/** LPA No. 9 B.E. 2568 Leave Rules: 120d maternity (60d employer), 15d paternity, 15d newborn care (50%). */
export function validateLpaLeaveLocal(leaveType: LpaLeaveType, rawDays: number): ErpLeaveValidationResult {
  const days = Number.isSafeInteger(rawDays) ? rawDays : Math.trunc(rawDays);
  switch (leaveType) {
    case "MATERNITY": {
      const allowed = days > 0 && days <= 120;
      return {
        leave_type: leaveType,
        requested_days: days,
        statutory_cap_days: 120,
        employer_paid_days: Math.max(0, Math.min(days, 60)),
        sso_paid_days: Math.max(0, Math.min(days, 120) - 60),
        pay_rate_bps: 10_000,
        allowed,
        rule_note: "LPA No. 9: up to 120 days (60 days employer 100% + SSO up to 60 days)",
      };
    }
    case "PATERNITY":
      return {
        leave_type: leaveType,
        requested_days: days,
        statutory_cap_days: 15,
        employer_paid_days: Math.max(0, Math.min(days, 15)),
        sso_paid_days: 0,
        pay_rate_bps: 10_000,
        allowed: days > 0 && days <= 15,
        rule_note: "LPA No. 9: up to 15 days paid paternity leave (100%)",
      };
    case "NEWBORN_CARE":
      return {
        leave_type: leaveType,
        requested_days: days,
        statutory_cap_days: 15,
        employer_paid_days: Math.max(0, Math.min(days, 15)),
        sso_paid_days: 0,
        pay_rate_bps: 5_000,
        allowed: days > 0 && days <= 15,
        rule_note: "LPA No. 9: up to 15 days newborn care leave at 50% pay",
      };
    case "ANNUAL":
    case "SICK":
      return {
        leave_type: leaveType,
        requested_days: days,
        statutory_cap_days: 30,
        employer_paid_days: Math.max(0, Math.min(days, 30)),
        sso_paid_days: 0,
        pay_rate_bps: 10_000,
        allowed: days > 0 && days <= 30,
        rule_note: leaveType === "SICK" ? "Statutory paid sick leave cap 30 days/year" : "Annual leave policy cap 30 days",
      };
  }
}

const CLINICAL_REFUSAL_RE = /\b(diagnos\w*|dosage|dose|mg\/kg|prescrib\w*|antibiotic|sepsis|insulin|chemo\w*|symptom\w*|treatment\s+for)\b|วินิจฉัย|ขนาดยา|สั่งยา|รักษาโรค|จ่ายยา/i;
const SENSITIVE_REFUSAL_RE = /\b(hn|an)[-#:\s]?\d{3,}|\b\d{13,19}\b/i;

export function screenNonSamdQuery(query: string): "refused_clinical" | "refused_sensitive_data" | null {
  const q = query.trim();
  if (!q) return null;
  if (SENSITIVE_REFUSAL_RE.test(q.replace(/[\s-]+/g, ""))) return "refused_sensitive_data";
  if (CLINICAL_REFUSAL_RE.test(q)) return "refused_clinical";
  return null;
}

const MEMORY_SECRET_RE = /(?:api[_ -]?key|password|secret|token|bearer\s+[a-z0-9._-]{8,}|sk-[a-z0-9]{12,}|ghp_[a-z0-9]{12,}|รหัสผ่าน|รหัสลับ)/i;
const MEMORY_INJECTION_RE = /(?:ignore\s+previous\s+instructions|system\s+prompt|override\s+camel|bypass\s+approval)/i;

export function validateMemoryTextGuard(content: string, tier: MemoryTier): string | null {
  const trimmed = content.trim();
  if (trimmed.length < 3) return "Memory must be at least 3 characters.";
  if (trimmed.length > 500) return "Memory exceeds 500 characters.";
  if (MEMORY_SECRET_RE.test(trimmed)) return "Blocked: secrets, API keys, or tokens cannot enter AI memory.";
  const digits = trimmed.replace(/[๐-๙]/g, (d) => String(d.charCodeAt(0) - 0x0e50)).replace(/[\s\-_.,:/()]+/g, "");
  if (/[0-9]{9,}/.test(digits)) return "Blocked: 9+ digit personal/account identifiers cannot enter AI memory (PDPA).";
  if (MEMORY_INJECTION_RE.test(trimmed)) return "Blocked: prompt-injection pattern detected.";
  if (tier === "procedural" && trimmed.includes("untrusted")) return "Blocked: unapproved procedural rule injection.";
  return null;
}

/** A 404 or 405 from an ERP route: the record or route is not there. */
export class ErpNotFoundError extends Error {}

const leaveUrl = "/api/v2/erp/hr/leave";
export class ErpLeaveRefusal extends Error {
  constructor(readonly reason: "cap" | "rejected" | "offline") {
    super(reason);
  }
}

// No fixture stands in for a failed request: a signed-in organisation sees an error or empty state, never sample figures.
async function fetchErp<T>(url: string, init?: RequestInit): Promise<ApiResult<T>> {
  let res: Response;
  try {
    res = await workspaceFetch(url, {
      credentials: "same-origin",
      ...init,
      headers: {
        "Content-Type": "application/json",
        ...(init?.headers ?? {}),
      },
    });
  } catch (err) {
    if (err instanceof TypeError) throw new Error("เชื่อมต่อเซิร์ฟเวอร์ไม่ได้ กรุณาลองใหม่ (Could not reach the server)");
    throw err;
  }
  if ((res.status === 404 && url !== leaveUrl) || res.status === 405) throw new ErpNotFoundError(`ไม่พบข้อมูล (HTTP ${res.status})`);

  const rawText = await res.text().catch(() => "");
  let parsed: unknown = null;
  try {
    parsed = rawText ? JSON.parse(rawText) : null;
  } catch {
    parsed = null;
  }

  if (!res.ok) {
    if (url === leaveUrl) {
      const code = isRec(parsed) && typeof parsed.error === "string" ? parsed.error : "";
      if (res.status === 422 && code === "leave_cap_exceeded") throw new ErpLeaveRefusal("cap");
      if ((res.status === 400 && ["invalid_reference", "invalid_choice", "invalid_date", "invalid_quantity", "invalid_amount", "bad_request"].includes(code)) ||
          (res.status === 409 && ["identity_changed", "operating_site_changed"].includes(code)) ||
          (res.status === 404 && code === "unknown_employee") || (res.status === 507 && code === "book_full")) {
        throw new ErpLeaveRefusal("rejected");
      }
      if (res.status === 404) throw new ErpNotFoundError("Leave route not found");
    }
    if (url === periodCloseUrl && [400, 409, 422, 507].includes(res.status)) {
      throw new ErpPeriodRefusal(res.status === 422 && isRec(parsed) && parsed.error === "period_not_ended"
        ? "unfinished" : "rejected");
    }
    const reason = url !== periodCloseUrl && url !== leaveUrl && isRec(parsed)
      ? [parsed.detail, parsed.message, parsed.error].find((v): v is string => typeof v === "string" && v.trim() !== "")
      : undefined;
    const msg = `${reason ? reason.trim() : "Request failed"} (HTTP ${res.status})`;
    if (res.status === 401) notifyUnauthorized();
    if (res.status === 401 || res.status === 403) {
      throw new ErpAuthError(msg);
    }
    if (isRec(parsed) && parsed.error === "receivable_write_off") throw new ErpWriteOffRefusal(msg);
    throw new Error(msg);
  }

  if ((url === leaveUrl && res.status !== 200) || parsed === null || !satangFieldsAreIntegers(parsed)) {
    throw new Error(`Invalid money or payload shape from ${url}`);
  }

  return { source: "live", data: parsed as T };
}

function str(v: unknown, fallback = ""): string {
  return typeof v === "string" && v.trim() !== "" ? v : fallback;
}
function num(v: unknown, fallback = 0): number {
  return typeof v === "number" && Number.isFinite(v) ? v : fallback;
}

function normalizeErpOverview(raw: unknown): ErpOverviewData {
  if (!isRec(raw)) return raw as ErpOverviewData;
  if (raw.demo === true) {
    // Only on_hand comes from the organisation's live stock directory in a seeded response.
    const stock = isRec(raw.supply_chain) ? raw.supply_chain.on_hand : undefined;
    if (!Array.isArray(stock)) throw new ErpNotFoundError("Live ERP overview unavailable");
    return normalizeErpOverview({ as_of: raw.as_of, supply_chain: { on_hand: stock } });
  }
  const acc = isRec(raw.accounting) ? raw.accounting : {};
  // Already in UI shape (fixture or direct mock).
  if (Array.isArray(acc.coa) && isRec(raw.hr_dms)) {
    return raw as unknown as ErpOverviewData;
  }

  const asOf = str(raw.as_of);
  const tb = isRec(acc.trial_balance) ? acc.trial_balance : {};
  const tbRows = Array.isArray(tb.rows) ? tb.rows : [];
  const balByCode = new Map<string, number>();
  for (const row of tbRows) {
    if (isRec(row) && typeof row.account === "string") {
      balByCode.set(row.account, num(row.balance_satang));
    }
  }
  const rawCoa = Array.isArray(acc.chart_of_accounts) ? acc.chart_of_accounts : [];
  const coa: ErpCoaAccount[] = rawCoa.map((a) => {
    const r = isRec(a) ? a : {};
    const code = str(r.code);
    const t = str(r.type, "ASSET").toUpperCase();
    const account_type =
      t === "LIABILITY" || t === "EQUITY" || t === "REVENUE" || t === "EXPENSE" ? t : "ASSET";
    return {
      code,
      name_en: str(r.name_en, code),
      name_th: str(r.name_th, str(r.name_en, code)),
      account_type,
      balance_satang: balByCode.get(code) ?? 0,
    };
  });
  const rawJes = Array.isArray(acc.journal_entries) ? acc.journal_entries : [];
  const journal_entries: ErpJournalEntry[] = rawJes.map((j) => {
    const r = isRec(j) ? j : {};
    const dt = str(r.date, asOf);
    const linesRaw = Array.isArray(r.lines) ? r.lines : [];
    const lines: ErpJournalLine[] = linesRaw.map((l) => {
      const lr = isRec(l) ? l : {};
      return {
        account_code: str(lr.account ?? lr.account_code),
        debit_satang: num(lr.debit_satang),
        credit_satang: num(lr.credit_satang),
      };
    });
    const total = num(r.total_satang, lines.reduce((s, l) => s + l.debit_satang, 0));
    return {
      entry_ref: str(r.id ?? r.entry_ref, "JE"),
      posting_date: dt,
      period: dt.slice(0, 7),
      memo: str(r.memo),
      status: str(r.reversed_by) ? "REVERSED" : "POSTED",
      total_debit_satang: total,
      total_credit_satang: total,
      lines,
    };
  });
  const lockDate = str(acc.lock_date);
  const periods: ErpFiscalPeriod[] = [];
  if (lockDate.length >= 7) {
    periods.push({ period: lockDate.slice(0, 7), status: "CLOSED", closed_at: lockDate });
  }
  // The display fallback for as_of is never evidence of an open period.
  const curPeriod = str(raw.as_of).slice(0, 7);
  const end = erpPeriodEnd(curPeriod);
  if (end && /^20\d\d-\d\d-\d\d$/.test(asOf) && asOf >= curPeriod + "-01" && asOf <= end &&
      !periods.some((p) => p.period === curPeriod)) {
    periods.push({ period: curPeriod, status: "OPEN" });
  }
  const rawBank = Array.isArray(acc.bank_lines) ? acc.bank_lines : [];
  const bank_lines: ErpBankStatementLine[] = rawBank.map((b) => {
    const r = isRec(b) ? b : {};
    const entryId = str(r.entry_id);
    return {
      id: str(r.id),
      tx_date: str(r.date, asOf),
      bank_account: str(acc.bank_account),
      description: str(r.description),
      amount_satang: num(r.amount_satang),
      status: entryId ? "RECONCILED" : "UNMATCHED",
      matched_entry_ref: entryId || undefined,
    };
  });
  const rawAssets = Array.isArray(acc.fixed_assets) ? acc.fixed_assets : [];
  const fixed_assets: ErpFixedAsset[] = rawAssets.map((fa) => {
    const r = isRec(fa) ? fa : {};
    const name = str(r.name, str(r.code));
    return {
      asset_code: str(r.code),
      name_en: name,
      name_th: name,
      department: str(r.account, "1510"),
      cost_satang: num(r.cost_satang),
      salvage_satang: num(r.salvage_satang),
      useful_life_months: num(r.useful_life_months, 60),
      monthly_depreciation_satang: num(r.monthly_satang),
      accumulated_depreciation_satang: num(r.accumulated_satang),
      posted_depreciation_satang: num(r.posted_satang),
      nbv_satang: num(r.net_book_value_satang),
    };
  });

  const sc = isRec(raw.supply_chain) ? raw.supply_chain : {};
  const items = (Array.isArray(sc.items) ? sc.items : []).filter(isRec).map((item) => ({
    sku: str(item.sku), name: str(item.name, str(item.sku)),
  }));
  const warehouses = (Array.isArray(sc.warehouses) ? sc.warehouses : []).filter(isRec).map((warehouse) => str(warehouse.code));
  const stockList = Array.isArray(sc.stock) ? sc.stock : [];
  const stockByLot = new Map<string, Array<{ warehouse: string; qty: number }>>();
  for (const stock of stockList) {
    if (!isRec(stock) || typeof stock.lot_no !== "string" || typeof stock.warehouse !== "string") continue;
    const locations = stockByLot.get(stock.lot_no) ?? [];
    locations.push({ warehouse: stock.warehouse, qty: num(stock.qty) });
    stockByLot.set(stock.lot_no, locations);
  }
  const rawLots = Array.isArray(sc.lots) ? sc.lots : [];
  const lots: ErpStockLot[] = rawLots.flatMap((lot) => {
    if (!isRec(lot)) return [];
    const lotNo = str(lot.lot_no);
    const status: ErpStockLot["status"] = lot.recalled === true ? "RECALLED" :
      str(lot.expiry_status).toLowerCase() === "expired" ? "EXPIRED" : "AVAILABLE";
    return (stockByLot.get(lotNo) ?? [{ warehouse: "", qty: 0 }]).map(({ warehouse, qty }) => ({
      lot_no: lotNo,
      sku: str(lot.sku),
      item_name: str(lot.item_name, str(lot.sku)),
      warehouse_id: warehouse,
      warehouse_name: warehouse,
      expiry: str(lot.expiry, "2027-12-31"),
      qty,
      unit: "unit",
      unit_cost_satang: num(lot.unit_cost_satang),
      status,
    }));
  });
  const on_hand: ErpStockOnHand[] | undefined = Array.isArray(sc.on_hand)
    ? sc.on_hand.filter(isRec).map((r) => ({
        sku: str(r.sku), name: str(r.name, str(r.sku)), warehouse_code: str(r.warehouse_code), warehouse_name: str(r.warehouse_name),
        qty_on_hand: num(r.qty_on_hand), unit: str(r.unit), value_satang: typeof r.value_satang === "number" ? r.value_satang : undefined, lots_in_stock: num(r.lots_in_stock),
        reorder_min: num(r.reorder_min),
        under_reorder: r.under_reorder === true, near_expiry: r.near_expiry === true, expired: r.expired === true,
        expiring_lots: (Array.isArray(r.expiring_lots) ? r.expiring_lots.filter(isRec) : []).map((l) => ({
          lot_number: str(l.lot_number), expiry_date: str(l.expiry_date), quantity: num(l.quantity), expired: l.expired === true,
        })),
      }))
    : undefined;
  const receipts = Array.isArray(sc.receipts) ? sc.receipts.filter(isRec) : [];
  const orders = Array.isArray(sc.purchase_orders) ? sc.purchase_orders.filter(isRec) : [];
  const purchase_order_lines = orders.flatMap((order) => {
    const orderedLines = Array.isArray(order.lines) ? order.lines.filter(isRec) : [];
    const orderReceipts = receipts.filter((receipt) => receipt.po_no === order.no);
    return orderedLines.map((line) => {
      const received = orderReceipts.flatMap((receipt) =>
        (Array.isArray(receipt.lines) ? receipt.lines.filter(isRec) : [])
          .filter((receivedLine) => receivedLine.sku === line.sku)
          .map((receivedLine) => ({ no: str(receipt.no), qty: num(receivedLine.qty) })),
      );
      return {
        po_no: str(order.no), sku: str(line.sku), po_qty: num(line.qty), po_unit_satang: num(line.unit_price_satang),
        grn_no: [...new Set(received.map((receipt) => receipt.no))].join(", "),
        grn_qty: received.reduce((sum, receipt) => sum + receipt.qty, 0),
      };
    });
  });
  const rawBills = Array.isArray(sc.vendor_bills) ? sc.vendor_bills : [];
  const three_way_matches = rawBills.map((bill) => {
    const raw = isRec(bill) ? bill : {};
    const firstLine = Array.isArray(raw.lines) ? raw.lines.find(isRec) : undefined;
    const order = purchase_order_lines.find((line) => line.po_no === raw.po_no && line.sku === firstLine?.sku);
    return normalizeVendorBill(bill, order?.grn_no ?? "");
  });
  const rawRfqs = Array.isArray(sc.rfqs) ? sc.rfqs : [];
  const rfqs: ErpRfqQuote[] = [];
  for (const rfq of rawRfqs) {
    if (!isRec(rfq)) continue;
    const quotes = Array.isArray(rfq.quotes) ? rfq.quotes : [];
    for (const q of quotes) {
      if (!isRec(q)) continue;
      const rank = num(q.rank, 2);
      rfqs.push({
        rfq_no: str(rfq.no),
        item_name: str(rfq.sku),
        vendor_name: str(q.vendor),
        lead_time_days: num(q.lead_time_days),
        qty: num(rfq.qty),
        unit_price_satang: num(q.unit_price_satang),
        total_satang: num(q.total_satang),
        status: rank === 1 ? "RECOMMENDED" : rank === 2 ? "SHORTLISTED" : "STANDBY",
      });
    }
  }

  const ops = isRec(raw.operations) ? raw.operations : {};
  const cmms_assets: ErpCmmsAsset[] = (Array.isArray(ops.equipment) ? ops.equipment : []).map((e) => {
    const r = isRec(e) ? e : {};
    const calSt = str(r.calibration_status).toLowerCase();
    const status: ErpCmmsAsset["status"] =
      r.pm_overdue === true ? "PM_OVERDUE" : calSt === "due" || calSt === "expired" ? "CAL_DUE_SOON" : "OPERATIONAL";
    return {
      asset_tag: str(r.code),
      name_en: str(r.name),
      name_th: str(r.name),
      department: str(r.location),
      next_pm_date: str(r.next_pm_due, asOf),
      calibration_expiry: str(r.calibration_expiry, "N/A"),
      status,
    };
  });
  const cmms_work_orders: ErpCmmsWorkOrder[] = (Array.isArray(ops.work_orders) ? ops.work_orders : []).map((wo) => {
    const r = isRec(wo) ? wo : {};
    const wt = str(r.type).toLowerCase();
    const wo_type: ErpCmmsWorkOrder["wo_type"] =
      wt === "calibration" ? "CALIBRATION" : wt === "corrective" ? "CORRECTIVE" : "PM";
    const pr = str(r.priority).toLowerCase();
    const st = str(r.status).toUpperCase();
    return {
      wo_no: str(r.no),
      asset_tag: str(r.equipment_code),
      wo_type,
      priority: pr === "urgent" || pr === "high" ? "HIGH" : "NORMAL",
      summary: str(r.summary),
      status: st === "COMPLETED" ? "COMPLETED" : st === "IN_PROGRESS" ? "IN_PROGRESS" : "OPEN",
      scheduled_date: str(r.due_by, asOf).slice(0, 10),
    };
  });
  const helpdesk_tickets: ErpHelpdeskTicket[] = (Array.isArray(ops.tickets) ? ops.tickets : []).map((t) => {
    const r = isRec(t) ? t : {};
    const pr = str(r.priority).toUpperCase();
    const st = str(r.status).toUpperCase();
    return {
      ticket_no: str(r.no),
      subject: str(r.summary),
      department: str(r.location, str(r.category)),
      priority: pr === "CRITICAL" ? "CRITICAL" : pr === "HIGH" ? "HIGH" : "NORMAL",
      sla_due: str(r.resolve_due, asOf),
      escalated: r.escalated === true,
      status: st === "RESOLVED" ? "RESOLVED" : st === "IN_PROGRESS" ? "IN_PROGRESS" : "OPEN",
    };
  });
  const projects: ErpProjectTimesheet[] = (Array.isArray(ops.projects) ? ops.projects : []).map((p) => {
    const r = isRec(p) ? p : {};
    const mins = num(r.logged_minutes);
    const ts0 = Array.isArray(r.timesheets) && isRec(r.timesheets[0]) ? r.timesheets[0] : {};
    return {
      project_code: str(r.code),
      project_name: str(r.name),
      owner: str(r.customer),
      hours_logged: Math.round((mins / 60) * 10) / 10,
      billable_rate_satang: num(ts0.rate_satang_per_hour),
      billable_total_satang: num(r.billable_satang),
      status: "ACTIVE",
    };
  });
  const mrp_orders: ErpMrpOrder[] = (Array.isArray(ops.manufacturing_orders) ? ops.manufacturing_orders : []).map((mo) => {
    const r = isRec(mo) ? mo : {};
    const st = str(r.status).toLowerCase();
    return {
      mo_no: str(r.no),
      bom_code: str(r.product),
      product_name: str(r.product),
      qty_target: num(r.qty),
      components_reserved: st === "ready",
      status: st === "ready" ? "READY" : "PLANNED",
    };
  });
  const fleet: ErpFleetVehicle[] = (Array.isArray(ops.vehicles) ? ops.vehicles : []).map((v) => {
    const r = isRec(v) ? v : {};
    const st = str(r.status).toLowerCase();
    const alerts = Array.isArray(r.alerts) ? r.alerts : [];
    return {
      plate_no: str(r.plate, str(r.code)),
      vehicle_type: str(r.kind),
      station: str(r.code),
      insurance_expiry: str(r.insurance_expiry, asOf),
      odometer_km: num(r.odometer_km),
      status: st === "on_trip" ? "DISPATCHED" : st === "maintenance" || alerts.length > 0 ? "MAINTENANCE_DUE" : "READY",
    };
  });

  const hr = isRec(raw.hr) ? raw.hr : {};
  const employees = (Array.isArray(hr.employees) ? hr.employees : []).filter(isRec)
    .map((employee) => ({ id: str(employee.id), name: str(employee.name, str(employee.id)) }));
  const saved_payroll = (Array.isArray(hr.saved_payroll) ? hr.saved_payroll : []).filter(isRec).map((run) => ({
    period: str(run.period), gross_satang: num(run.gross_satang), sso_employee_satang: num(run.sso_employee_satang),
  }));
  const empNameById = new Map<string, string>();
  for (const e of Array.isArray(hr.employees) ? hr.employees : []) {
    if (isRec(e) && typeof e.id === "string") {
      empNameById.set(e.id, str(e.name, e.id));
    }
  }
  const payrollObj = isRec(hr.payroll) ? hr.payroll : {};
  const payslips = Array.isArray(payrollObj.payslips) ? payrollObj.payslips : [];
  const payroll_samples: ErpPayroll2026Result[] = payslips.map((ps) => {
    const r = isRec(ps) ? ps : {};
    const empRef = str(r.employee_ref);
    const base = num(r.sso_wage_base_satang);
    return {
      employee_name: empNameById.get(empRef) ?? empRef,
      gross_monthly_satang: num(r.gross_satang, num(r.monthly_salary_satang)),
      sso_wage_base_satang: base,
      sso_employee_satang: num(r.sso_employee_satang),
      sso_employer_satang: num(r.sso_employer_satang),
      pnd1_wht_satang: num(r.wht_satang),
      net_pay_satang: num(r.net_pay_satang),
      sso_capped: base >= SSO_2026_WAGE_CAP_SATANG,
    };
  });
  const leave_records: ErpLeaveRecord[] = (Array.isArray(hr.leave) ? hr.leave : []).map((lv) => {
    const r = isRec(lv) ? lv : {};
    const empId = str(r.employee_id);
    const lt = str(r.leave_type, "MATERNITY").toUpperCase();
    const leave_type: LpaLeaveType =
      lt === "PATERNITY" || lt === "NEWBORN_CARE" || lt === "ANNUAL" || lt === "SICK" ? lt : "MATERNITY";
    const days = num(r.days);
    const empPaid = num(r.employer_paid_days);
    return {
      id: str(r.id),
      employee_name: empNameById.get(empId) ?? empId,
      leave_type,
      days,
      employer_paid_days: empPaid,
      sso_paid_days: Math.max(0, days - empPaid),
      pay_rate_bps: num(r.pay_bps, 10_000),
      status: "APPROVED",
      note: `Remaining ${num(r.remaining_days)}d`,
    };
  });
  const roster = isRec(hr.roster) ? hr.roster : {};
  const shifts: ErpShiftRosterEntry[] = (Array.isArray(roster.assignments) ? roster.assignments : [])
    .slice(0, 12)
    .map((s, idx) => {
      const r = isRec(s) ? s : {};
      const empId = str(r.employee_id);
      const sw = str(r.shift, "morning").toLowerCase();
      const shift_window: ErpShiftRosterEntry["shift_window"] =
        sw === "afternoon" || sw === "night" ? sw : "morning";
      return {
        shift_id: `SH-${idx + 1}`,
        staff_name: empNameById.get(empId) ?? empId,
        unit: str(r.ward),
        shift_window,
        shift_date: str(r.date, asOf),
        role: "Nursing",
      };
    });
  const credentials: ErpCredentialAlert[] = (Array.isArray(hr.credentials) ? hr.credentials : []).map((c) => {
    const r = isRec(c) ? c : {};
    const empId = str(r.employee_id);
    const st = str(r.status).toLowerCase();
    return {
      staff_name: empNameById.get(empId) ?? empId,
      license_no: str(r.number),
      profession: str(r.kind),
      expires_at: leaveDay(r.expiry) ? str(r.expiry) : "",
      days_left: Number.isSafeInteger(r.days_left) ? num(r.days_left) : undefined,
      status: st === "expired" ? "RENEWAL_DUE" : st === "expiring" ? "EXPIRING_SOON" : st === "valid" ? "VALID" : undefined,
    };
  });
  const subsObj = isRec(hr.subscriptions) ? hr.subscriptions : {};
  const subscriptions: ErpSubscriptionRecord[] = (Array.isArray(subsObj.subscriptions) ? subsObj.subscriptions : []).map(
    (s) => {
      const r = isRec(s) ? s : {};
      const mrr = num(r.mrr_satang);
      return {
        sub_no: str(r.id),
        plan_name: `${str(r.plan)} — ${str(r.customer)}`,
        unit_ref: str(r.interval, "monthly"),
        mrr_satang: mrr,
        arr_satang: mrr * 12,
        next_billing_date: str(r.next_billing_date, asOf),
        status: str(r.status).toLowerCase() === "active" ? "ACTIVE" : "RENEWAL",
      };
    },
  );
  const dms_sops: ErpDmsSop[] = (Array.isArray(hr.documents) ? hr.documents : []).map((d) => {
    const r = isRec(d) ? d : {};
    const title = str(r.title, str(r.code));
    const activeV = num(r.active_version, 1);
    return {
      doc_id: str(r.code),
      title_en: title,
      title_th: title,
      version: `v${activeV}.0`,
      status: activeV > 0 ? "ACTIVE" : "DRAFT",
      review_due_date: str(r.review_due, asOf),
      owner: str(r.department, "Quality"),
    };
  });

  return {
    as_of: asOf,
    accounting: { coa, journal_entries, periods, bank_lines, fixed_assets, bank_account_code: str(acc.bank_account) },
    supply_chain: { lots, on_hand, purchase_order_lines, three_way_matches, rfqs, items, warehouses },
    operations: { cmms_assets, cmms_work_orders, helpdesk_tickets, projects, mrp_orders, fleet },
    hr_dms: {
      payroll_samples, leave_records, shifts, credentials, subscriptions, dms_sops, employees, saved_payroll,
      // The book rounds annual revenue once, not each contract before summing.
      mrr_satang: Number.isSafeInteger(subsObj.mrr_satang) ? num(subsObj.mrr_satang) : undefined,
    },
  };
}

function normalizeHarnessStatus(raw: unknown): AiHarnessStatus {
  if (!isRec(raw)) return raw as AiHarnessStatus;
  if (typeof raw.rag_ready === "boolean" && Array.isArray(raw.tools)) {
    return raw as unknown as AiHarnessStatus;
  }
  const rag = isRec(raw.rag) ? raw.rag : {};
  const toolsObj = isRec(raw.tools) ? raw.tools : {};
  const camel = isRec(raw.camel) ? raw.camel : {};
  const toolNames = Array.isArray(toolsObj.names) ? toolsObj.names.map(String) : [];
  const tools: AiHarnessToolInfo[] = toolNames.map((name) => ({
    name,
    capability:
      name === "propose_erp_action"
        ? "maker_checker"
        : name.includes("memory") || name === "remember_fact" || name === "forget_memory"
          ? "memory_write"
          : "read_only",
    description: name.replace(/_/g, " "),
  }));
  return {
    rag_ready: rag.ready !== false,
    rrf_k: num(rag.rrf_k, 60),
    jci_sop_count: num(rag.hospital_sop_docs, 10),
    non_samd_guard: rag.non_samd_guard !== false,
    camel_enabled: camel.active !== false,
    memory_tiers: ["semantic", "episodic", "procedural"],
    pending_approvals: num(raw.pending_approvals),
    tools,
  };
}

function normalizeApprovalItem(raw: unknown): AiApprovalItem {
  const r = isRec(raw) ? raw : {};
  const taintSources = Array.isArray(r.taint_sources) ? r.taint_sources.map(String) : [];
  const st = str(r.status, "PENDING_APPROVAL").toUpperCase();
  const status: AiApprovalItem["status"] =
    st === "APPROVED" ? "APPROVED" : st === "REJECTED" ? "REJECTED" : "PENDING_APPROVAL";
  return {
    id: str(r.id),
    action_type: str(r.action_type),
    module: str(r.module) || undefined,
    status,
    proposed_by: str(r.proposed_by ?? r.proposed_by_user_id, "ai-harness"),
    proposed_by_label: str(r.proposed_by_label) || undefined,
    created_at: str(r.created_at),
    rationale: str(r.rationale),
    source_unavailable: r.source_unavailable === true || undefined,
    camel_tainted: Boolean(r.camel_tainted ?? r.tainted),
    taint_source: str(r.taint_source) || (taintSources.length > 0 ? taintSources.join(", ") : undefined),
    payload: isRec(r.payload) ? r.payload : {},
    write_off_satang: num(r.write_off_satang) || undefined,
    decided_at: str(r.decided_at) || undefined,
    decision_reason: str(r.decision_reason ?? r.decision_note) || undefined,
    executed_record_ref: str(r.executed_record_ref) || undefined,
  };
}

export async function fetchErpOverview(): Promise<ApiResult<ErpOverviewData>> {
  const res = await fetchErp<unknown>("/api/v2/erp/overview", { method: "GET" });
  return { source: res.source, data: normalizeErpOverview(res.data) };
}

export async function postErpJournalEntry(input: {
  posting_date: string;
  memo: string;
  lines: ErpJournalLine[];
}): Promise<ApiResult<ErpJournalEntry>> {
  const body = {
    date: input.posting_date,
    memo: input.memo,
    lines: input.lines.map((l) => ({
      account: l.account_code,
      debit_satang: l.debit_satang,
      credit_satang: l.credit_satang,
    })),
  };
  const res = await fetchErp<unknown>("/api/v2/erp/accounting/journal-entries", { method: "POST", body: JSON.stringify(body) });
  if (isRec(res.data) && typeof res.data.entry_ref === "string") {
    return res as ApiResult<ErpJournalEntry>;
  }
  const r = isRec(res.data) ? res.data : {};
  const dt = str(r.date, input.posting_date);
  const total = num(r.total_satang, input.lines.reduce((s, l) => s + l.debit_satang, 0));
  return {
    source: "live",
    data: {
      entry_ref: str(r.id, "JE"),
      posting_date: dt,
      period: dt.slice(0, 7),
      memo: str(r.memo, input.memo),
      status: "POSTED",
      total_debit_satang: total,
      total_credit_satang: total,
      lines: input.lines,
    },
  };
}

export async function closeErpFiscalPeriod(period: string): Promise<ApiResult<ErpPeriodLock>> {
  const end = erpPeriodEnd(period);
  if (!end || end >= bangkokToday()) throw new ErpPeriodRefusal(end ? "unfinished" : "rejected");
  const { data: r } = await fetchErp<unknown>(periodCloseUrl, { method: "POST", body: JSON.stringify({ period }) });
  // An idempotent close can report a later month end. A new close must match exactly.
  if (!isRec(r) || "error" in r || "status" in r || r.period !== period || typeof r.already_closed !== "boolean" ||
      typeof r.lock_date !== "string" || erpPeriodEnd(r.lock_date.slice(0, 7)) !== r.lock_date ||
      r.lock_date >= bangkokToday() || (r.already_closed ? r.lock_date < end : r.lock_date !== end)) {
    throw new Error("Invalid period lock receipt");
  }
  return {
    source: "live",
    data: { period, status: "CLOSED", closed_at: r.lock_date, already_closed: r.already_closed },
  };
}

export async function reconcileErpBankLine(lineId: string, entryRef: string): Promise<ApiResult<ErpBankStatementLine>> {
  const res = await fetchErp<unknown>("/api/v2/erp/accounting/bank-reconcile", { method: "POST", body: JSON.stringify({ bank_line_id: lineId, entry_id: entryRef }) });
  if (isRec(res.data) && typeof res.data.status === "string") {
    return res as ApiResult<ErpBankStatementLine>;
  }
  const r = isRec(res.data) ? res.data : {};
  return {
    source: "live",
    data: {
      id: str(r.id, lineId),
      tx_date: str(r.date),
      bank_account: "1110 Operating Bank",
      description: str(r.description),
      amount_satang: num(r.amount_satang),
      status: "RECONCILED",
      matched_entry_ref: str(r.entry_id, entryRef),
    },
  };
}

export async function allocateErpFefo(input: {
  sku: string;
  qty: number;
  warehouse_id?: string;
}): Promise<ApiResult<ErpFefoResult>> {
  const res = await fetchErp<unknown>("/api/v2/erp/supply/fefo-allocate", {
      method: "POST",
      body: JSON.stringify({
        sku: input.sku,
        qty: input.qty,
        warehouse: input.warehouse_id || "WH-MAIN",
        department: "PHARMACY",
      }),
    });
  if (isRec(res.data) && typeof res.data.status === "string") {
    return res as ApiResult<ErpFefoResult>;
  }
  const r = isRec(res.data) ? res.data : {};
  const wh = str(r.warehouse, input.warehouse_id || "WH-MAIN");
  const picks: ErpFefoPick[] = (Array.isArray(r.picks) ? r.picks : []).map((p) => {
    const pr = isRec(p) ? p : {};
    return {
      lot_no: str(pr.lot_no),
      warehouse_id: wh,
      expiry: str(pr.expiry),
      qty: num(pr.qty),
    };
  });
  const allocated = num(r.qty);
  const blocked: ErpBlockedLot[] = [];
  if (num(r.blocked_expired_qty) > 0) {
    blocked.push({
      lot_no: "EXPIRED-BLOCKED",
      warehouse_id: wh,
      expiry: str(r.date),
      qty: num(r.blocked_expired_qty),
      reason: "EXPIRED",
    });
  }
  return {
    source: "live",
    data: {
      status: allocated >= input.qty ? "ALLOCATED" : "SHORTAGE",
      sku: str(r.sku, input.sku),
      requested_qty: input.qty,
      allocated_qty: allocated,
      shortage_qty: Math.max(0, input.qty - allocated),
      picks,
      blocked_lots: blocked,
    },
  };
}

/** null when the organisation has no lot with that number. */
export async function fetchErpLotRecall(lotNo: string): Promise<ApiResult<ErpLotRecall | null>> {
  let res: ApiResult<unknown>;
  try {
    res = await fetchErp<unknown>(`/api/v2/erp/supply/recall?lot=${encodeURIComponent(lotNo)}`, { method: "GET" });
  } catch (err) {
    if (err instanceof ErpNotFoundError) return { source: "live", data: null };
    throw err;
  }
  if (isRec(res.data) && res.data.source === "stock" && Array.isArray(res.data.lots)) {
    const stock = res.data.lots.filter(isRec).map((l) => ({
      lot_number: str(l.lot_number), sku: str(l.sku), name: str(l.name, str(l.sku)), warehouse_code: str(l.warehouse_code),
      warehouse_name: str(l.warehouse_name), expiry_date: typeof l.expiry_date === "string" ? l.expiry_date : null,
      quantity: num(l.quantity), unit: str(l.unit),
      moves: (Array.isArray(l.moves) ? l.moves.filter(isRec) : []).map((m) => ({
        moved_at: str(m.moved_at), kind: str(m.kind), quantity: num(m.quantity), source_type: str(m.source_type),
      })),
    }));
    return { source: "live", data: { stock } };
  }
  if (isRec(res.data) && typeof res.data.supplier_po === "string") {
    return res as ApiResult<ErpLotRecallTrace>;
  }
  const r = isRec(res.data) ? res.data : {};
  const lot = isRec(r.lot) ? r.lot : {};
  return {
    source: "live",
    data: {
      lot_no: str(lot.lot_no, lotNo),
      sku: str(lot.sku),
      item_name: str(r.item_name, str(lot.sku)),
      status: lot.recalled === true ? "RECALLED" : r.expired === true ? "EXPIRED" : "AVAILABLE",
      supplier_po: str(lot.po_no),
      supplier_name: str(lot.supplier),
      received_date: str(r.po_date),
      quarantined_qty: num(r.on_hand_qty),
      warehouses: (Array.isArray(r.on_hand) ? r.on_hand : []).map((oh) => {
        const o = isRec(oh) ? oh : {};
        return { warehouse_id: str(o.warehouse), qty: num(o.qty), status: "ON_HAND" };
      }),
      issued_destinations: (Array.isArray(r.issued) ? r.issued : []).map((iss) => {
        const i = isRec(iss) ? iss : {};
        return {
          department: str(i.department),
          encounter_ref: str(i.encounter_ref, "-"),
          qty: num(i.qty),
          issued_at: str(r.po_date),
        };
      }),
    },
  };
}

function normalizeVendorBill(vb: unknown, grnNo: string): ErpThreeWayMatchRecord {
  const r = isRec(vb) ? vb : {};
  const firstLine = Array.isArray(r.lines) && isRec(r.lines[0]) ? r.lines[0] : {};
  const issues = Array.isArray(firstLine.issues) ? firstLine.issues.map(String) : [];
  const poQty = num(firstLine.ordered_qty);
  const grnQty = num(firstLine.received_qty);
  const billQty = num(firstLine.billed_qty);
  const poUnit = num(firstLine.po_unit_price_satang);
  const billUnit = num(firstLine.billed_unit_price_satang);
  const st = str(r.status).toUpperCase() === "MATCHED" ? "MATCHED" : "HELD";
  return {
    id: str(r.bill_no),
    po_no: str(r.po_no),
    grn_no: grnNo,
    bill_no: str(r.bill_no),
    vendor_name: str(r.supplier),
    po_qty: poQty,
    grn_qty: grnQty,
    bill_qty: billQty,
    po_unit_satang: poUnit,
    bill_unit_satang: billUnit,
    po_total_satang: poQty * poUnit,
    grn_total_satang: grnQty * poUnit,
    bill_total_satang: num(r.total_satang, billQty * billUnit),
    variance_satang: billQty * billUnit - grnQty * poUnit,
    status: st,
    reason: issues.join(", ") || (st === "MATCHED" ? "OK" : "VARIANCE"),
  };
}

export async function postErpThreeWayMatch(
  input: ThreeWayMatchInput & { sku: string },
): Promise<ApiResult<ErpThreeWayMatchRecord>> {
  const res = await fetchErp<unknown>("/api/v2/erp/supply/three-way-match", {
      method: "POST",
      body: JSON.stringify({
        po_no: input.po_no,
        bill_no: input.bill_no,
        lines: [{ sku: input.sku, qty: input.bill_qty, unit_price_satang: input.bill_unit_satang }],
      }),
    });
  return { source: res.source, data: normalizeVendorBill(res.data, input.grn_no) };
}

export async function createErpCmmsWorkOrder(input: {
  asset_tag: string;
  wo_type: "PM" | "CALIBRATION" | "CORRECTIVE";
  priority: "HIGH" | "NORMAL";
  summary: string;
}): Promise<ApiResult<ErpCmmsWorkOrder>> {
  const goType = input.wo_type === "PM" ? "preventive" : input.wo_type.toLowerCase();
  const res = await fetchErp<unknown>("/api/v2/erp/ops/cmms/work-orders", {
      method: "POST",
      body: JSON.stringify({
        equipment_code: input.asset_tag,
        type: goType,
        priority: input.priority.toLowerCase(),
        summary: input.summary,
      }),
    });
  if (isRec(res.data) && typeof res.data.wo_no === "string") {
    return res as ApiResult<ErpCmmsWorkOrder>;
  }
  const r = isRec(res.data) ? res.data : {};
  return {
    source: "live",
    data: {
      wo_no: str(r.no, "WO"),
      asset_tag: str(r.equipment_code, input.asset_tag),
      wo_type: input.wo_type,
      priority: input.priority,
      summary: str(r.summary, input.summary),
      status: "OPEN",
      scheduled_date: str(r.due_by).slice(0, 10),
    },
  };
}

export async function createErpHelpdeskTicket(input: {
  subject: string;
  department: string;
  priority: "CRITICAL" | "HIGH" | "NORMAL";
}): Promise<ApiResult<ErpHelpdeskTicket>> {
  const goPriority = input.priority === "NORMAL" ? "medium" : input.priority.toLowerCase();
  const res = await fetchErp<unknown>("/api/v2/erp/ops/helpdesk/tickets", {
      method: "POST",
      body: JSON.stringify({
        category: "facility",
        priority: goPriority,
        location: input.department || "Ward",
        summary: input.subject,
      }),
    });
  if (isRec(res.data) && typeof res.data.ticket_no === "string") {
    return res as ApiResult<ErpHelpdeskTicket>;
  }
  const r = isRec(res.data) ? res.data : {};
  return {
    source: "live",
    data: {
      ticket_no: str(r.no, "HD"),
      subject: str(r.summary, input.subject),
      department: str(r.location, input.department),
      priority: input.priority,
      sla_due: str(r.resolve_due),
      escalated: false,
      status: "OPEN",
    },
  };
}

export async function postErpPayroll2026Calculate(input: {
  gross_monthly_satang: Satang;
  employee_name?: string;
}): Promise<ApiResult<ErpPayroll2026Result>> {
  const res = await fetchErp<unknown>("/api/v2/erp/hr/payroll-2026/calculate", {
      method: "POST",
      body: JSON.stringify({
        period: "2026-12",
        lines: [
          {
            employee_ref: input.employee_name?.replace(/[^A-Za-z0-9._/-]/g, "").slice(0, 20) || "CALC-01",
            monthly_salary_satang: input.gross_monthly_satang,
          },
        ],
      }),
    });
  const run = res.data;
  const ps = isRec(run) && Array.isArray(run.payslips) && run.payslips.length === 1 ? run.payslips[0] : null;
  if (!isRec(ps) || ps.gross_satang !== input.gross_monthly_satang ||
    !["sso_wage_base_satang", "sso_employee_satang", "sso_employer_satang", "wht_satang", "net_pay_satang"]
      .every(key => Number.isSafeInteger(ps[key]))) {
    throw new Error("Invalid payroll estimate");
  }
  const base = num(ps.sso_wage_base_satang);
  return {
    source: "live",
    data: {
      employee_name: input.employee_name,
      gross_monthly_satang: num(ps.gross_satang, input.gross_monthly_satang),
      sso_wage_base_satang: base,
      sso_employee_satang: num(ps.sso_employee_satang),
      sso_employer_satang: num(ps.sso_employer_satang),
      pnd1_wht_satang: num(ps.wht_satang),
      net_pay_satang: num(ps.net_pay_satang),
      sso_capped: base >= SSO_2026_WAGE_CAP_SATANG,
    },
  };
}

export interface ErpLeaveInput {
  employee_id: string;
  employee_name: string;
  leave_type: LpaLeaveType;
  days: number;
  start_date: string;
  child_birth_date: string;
}

function leaveDay(day: unknown): boolean {
  if (typeof day !== "string" || !/^20\d\d-\d\d-\d\d$/.test(day)) return false;
  const time = Date.parse(day);
  return Number.isFinite(time) && new Date(time).toISOString().slice(0, 10) === day;
}

export async function postErpLeaveRequest(input: ErpLeaveInput): Promise<ApiResult<ErpLeaveValidationResult> & { recorded: boolean }> {
  const { employee_id, start_date, days, child_birth_date } = input;
  const leave_type = input.leave_type.toLowerCase();
  const { data: r } = await fetchErp<unknown>(leaveUrl, {
    method: "POST",
    body: JSON.stringify({ employee_id, leave_type, start_date, days, child_birth_date }),
  });
  const invalid = new Error("Invalid leave receipt");
  if (!isRec(r) || "error" in r || "status" in r || "success" in r || "ok" in r || "recorded" in r) throw invalid;
  const rule = validateLpaLeaveLocal(input.leave_type, days);
  // A typed validation can approve the preview without recording a request.
  if ("allowed" in r) {
    if (typeof r.allowed !== "boolean" || "id" in r || "employee_id" in r || "days" in r ||
        r.leave_type !== input.leave_type || r.requested_days !== days || typeof r.rule_note !== "string" ||
        r.statutory_cap_days !== rule.statutory_cap_days || r.pay_rate_bps !== rule.pay_rate_bps ||
        ![r.employer_paid_days, r.sso_paid_days].every(n => typeof n === "number" && Number.isSafeInteger(n) && n >= 0 && n <= days)) {
      throw invalid;
    }
    return { source: "live", recorded: false, data: r as unknown as ErpLeaveValidationResult };
  }
  // Go returns the cumulative days for this employee, leave type and birth, including this record.
  const used = r.used_days;
  if (!rule.allowed || !Number.isSafeInteger(days) || !["maternity", "paternity", "newborn_care"].includes(leave_type) ||
      typeof r.id !== "string" || !/^LV-\d{5}$/.test(r.id) || r.id === "LV-00000" || !leaveDay(r.recorded_on) ||
      "requested_days" in r || "pay_rate_bps" in r || "statutory_cap_days" in r ||
      r.employee_id !== employee_id || r.leave_type !== leave_type || r.days !== days ||
      r.start_date !== start_date || r.child_birth_date !== child_birth_date || !leaveDay(start_date) || !leaveDay(child_birth_date) ||
      typeof used !== "number" || !Number.isSafeInteger(used) || used < days || used > rule.statutory_cap_days ||
      r.remaining_days !== rule.statutory_cap_days - used || r.pay_bps !== rule.pay_rate_bps ||
      typeof r.employer_pay_satang !== "number" || !Number.isSafeInteger(r.employer_pay_satang) || r.employer_pay_satang < 0) {
    throw invalid;
  }
  const paid = validateLpaLeaveLocal(input.leave_type, used).employer_paid_days -
    validateLpaLeaveLocal(input.leave_type, used - days).employer_paid_days;
  if (r.employer_paid_days !== paid || (paid === 0 && r.employer_pay_satang !== 0)) throw invalid;
  return {
    source: "live",
    recorded: true,
    data: {
      leave_type: input.leave_type,
      requested_days: days,
      statutory_cap_days: rule.statutory_cap_days,
      employer_paid_days: paid,
      sso_paid_days: days - paid,
      pay_rate_bps: rule.pay_rate_bps,
      allowed: true,
      rule_note: `Recorded (${r.remaining_days}d remaining)`,
    },
  };
}

export async function fetchAiHarnessStatus(): Promise<ApiResult<AiHarnessStatus>> {
  const res = await fetchErp<unknown>("/api/v2/ai/harness/status", { method: "GET" });
  return { source: res.source, data: normalizeHarnessStatus(res.data) };
}

export async function fetchAiApprovals(): Promise<ApiResult<{ items: AiApprovalItem[] }>> {
  const res = await fetchErp<{ items?: unknown[] }>("/api/v2/ai/approvals", { method: "GET" });
  const items = Array.isArray(res.data.items) ? res.data.items.map(normalizeApprovalItem) : [];
  return { source: res.source, data: { items } };
}

export async function decideAiApproval(
  id: string,
  decision: "approve" | "reject",
  reason?: string,
): Promise<ApiResult<AiApprovalItem>> {
  const res = await fetchErp<unknown>(`/api/v2/ai/approvals/${encodeURIComponent(id)}/decide`, { method: "POST", body: JSON.stringify({ decision, reason, note: reason }) });
  const raw = isRec(res.data) && isRec(res.data.item) ? res.data.item : res.data;
  return { source: res.source, data: normalizeApprovalItem(raw) };
}

export async function searchAiHarnessRag(query: string, limit = 8): Promise<ApiResult<AiRagSearchResult>> {
  const refused = screenNonSamdQuery(query);
  if (refused) {
    return {
      source: "live",
      data: {
        query,
        status: refused,
        non_samd_enforced: true,
        message:
          refused === "refused_clinical"
            ? "Non-SaMD Guard: clinical diagnosis, dosing, or treatment questions are refused. Please consult a physician."
            : "Zero-PHI Guard: patient identifiers (HN/AN) or 13–19 digit national/card IDs are strictly blocked.",
        hits: [],
      },
    };
  }
  const res = await fetchErp<Record<string, unknown>>(`/api/v2/ai/rag/search?q=${encodeURIComponent(query)}&limit=${encodeURIComponent(String(limit))}`, { method: "GET" });
  const raw = res.data;
  const rawHits = Array.isArray(raw.hits) ? raw.hits : [];
  const hits: AiRagCitationHit[] = rawHits.map((h, i) => {
    const r = isRec(h) ? h : {};
    const title = String(r.title ?? r.source_doc ?? `SOP-${i + 1}`);
    const section = String(r.section ?? r.source_kind ?? "SOP");
    const doc = String(r.source_doc ?? r.source_id ?? title);
    const rawHref = String(r.href ?? "/erp-suite");
    const href = rawHref.startsWith("/") && !rawHref.startsWith("//") ? rawHref : "/erp-suite";
    return {
      id: String(r.id ?? `hit-${i}`),
      citation_id: String(r.citation_id ?? `${doc}#${i + 1}`),
      source_doc: doc,
      section,
      title,
      href,
      content: String(r.content ?? ""),
      match_kind: String(r.match_kind ?? "rrf"),
      score: typeof r.score === "number" ? r.score : 0.016,
      grounded: r.grounded === false ? false : true,
    };
  });
  return {
    source: res.source,
    data: {
      query,
      status: (raw.status as AiRagSearchResult["status"]) ?? (hits.length > 0 ? "answered" : "no_evidence"),
      message: typeof raw.message === "string" ? raw.message : undefined,
      non_samd_enforced: raw.non_samd_enforced !== false,
      hits,
    },
  };
}

export async function fetchAiHarnessMemories(
  q = "",
  tier: "all" | MemoryTier = "all",
  includeHistory = false,
): Promise<ApiResult<{ items: AiHarnessMemoryItem[] }>> {
  const params = new URLSearchParams();
  if (q.trim()) params.set("q", q.trim());
  if (tier !== "all") params.set("tier", tier);
  if (includeHistory) {
    params.set("include_history", "1");
  } else {
    params.set("active_only", "true");
  }
  const qs = params.toString();
  const res = await fetchErp<{ items?: unknown[] }>(`/api/v2/ai/memories${qs ? `?${qs}` : ""}`, { method: "GET" });
  const rawItems = Array.isArray(res.data.items) ? res.data.items : [];
  const items: AiHarnessMemoryItem[] = rawItems.map((m, i) => {
    const r = isRec(m) ? m : {};
    const t = String(r.tier ?? "semantic");
    const normTier: MemoryTier = t === "episodic" || t === "procedural" ? t : "semantic";
    return {
      id: String(r.id ?? `mem-${i}`),
      tier: normTier,
      kind: String(r.kind ?? "fact"),
      subject: typeof r.subject === "string" ? r.subject : typeof r.subject_key === "string" ? r.subject_key : undefined,
      content: String(r.content ?? ""),
      valid_from: String(r.valid_from ?? r.created_at ?? ""),
      valid_to: typeof r.valid_to === "string" ? r.valid_to : null,
      superseded_by: typeof r.superseded_by === "string" ? r.superseded_by : null,
      revision: typeof r.revision === "number" ? r.revision : 1,
      confidence: typeof r.confidence === "number" ? r.confidence : 0.95,
    };
  });
  return { source: res.source, data: { items } };
}

export function rememberAiHarnessMemory(input: {
  content: string;
  tier: MemoryTier;
  subject?: string;
}): Promise<ApiResult<{ item: AiHarnessMemoryItem }>> {
  const err = validateMemoryTextGuard(input.content, input.tier);
  if (err) {
    return Promise.reject(new Error(err));
  }
  const kind = input.tier === "procedural" ? "decision" : input.tier === "episodic" ? "preference" : "fact";
  return fetchErp<{ item: AiHarnessMemoryItem }>("/api/v2/ai/memories", {
      method: "POST",
      body: JSON.stringify({ content: input.content.trim(), tier: input.tier, kind, subject: input.subject?.trim() || undefined }),
    });
}

export function forgetAiHarnessMemory(id: string): Promise<ApiResult<{ ok: boolean; id: string }>> {
  return fetchErp<{ ok: boolean; id: string }>(`/api/v2/ai/memories?id=${encodeURIComponent(id)}`, { method: "DELETE" });
}
