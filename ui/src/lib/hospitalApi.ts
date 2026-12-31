import { workspaceFetch } from "./workspaceFetch";
/**
 * Client for /api/v2/hospital/* and the TypeScript mirror of its JSON contract.
 * Source of truth: the Go structs in obserp/internal/hospital (see its API.md).
 * Back-office ERP only: billing references and satang amounts, never clinical or patient data.
 * Every number on this API is an integer (satang, basis points, counts); nothing here does float money math.
 */

import { HttpError, notifyUnauthorized } from "./api";

export type Satang = number;
export type PayerType = "SELF_PAY" | "INSURER_GOP" | "SSO" | "NHSO_UCEP" | "CSMBS" | "CORPORATE";
export type IncomeType = "40(1)" | "40(2)" | "40(6)";
export type PayeeKind = "INDIVIDUAL" | "JURISTIC";
export type RevenueClass = "MEDICAL" | "COSMETIC" | "RETAIL" | "CAFETERIA" | "PARKING" | "RENTAL" | "LONGSTAY";
export type VatRule = "APPORTIONED" | "EXEMPT_GE_90" | "VATABLE_GE_90";

export interface PayerAmount {
  payer_type: PayerType;
  amount_satang: Satang;
}

export interface TieOutReport {
  hospital_id: string;
  business_date: string;
  his_net_satang: Satang;
  erp_gl_satang: Satang;
  diff_satang: Satang;
  tied: boolean;
  messages_posted: number;
  duplicates_ignored: number;
  messages_rejected: number;
  by_payer: Array<{ payer_type: PayerType; his_satang: Satang; gl_satang: Satang; diff_satang: Satang }>;
}

export interface WipSummary {
  period: string;
  encounters: number;
  total_satang: Satang;
  accrual_date: string;
  reversal_date: string;
}

export interface VatRevenue {
  class: RevenueClass;
  amount_satang: Satang;
}

export interface VatRequest {
  /** Revenue excluding VAT. */
  revenue: VatRevenue[];
  direct_vatable_input_vat_satang: Satang;
  direct_exempt_input_vat_satang: Satang;
  common_input_vat_satang: Satang;
  /** Output VAT on the tax invoices issued; 0 or absent = 7% of the VATable revenue. */
  output_vat_satang?: Satang;
  /** Keep apportioning even when a 90% election is available. */
  forgo_90_rule?: boolean;
}

export interface VatResult {
  exempt_revenue_satang: Satang;
  vatable_revenue_satang: Satang;
  total_revenue_satang: Satang;
  /** Truncated, so 90.00% only ever shows when the 90% test really passed. */
  exempt_ratio_bps: number;
  vatable_ratio_bps: number;
  rule: VatRule;
  output_vat_satang: Satang;
  direct_vatable_input_vat_satang: Satang;
  direct_exempt_input_vat_satang: Satang;
  common_input_vat_satang: Satang;
  common_claimable_satang: Satang;
  common_disallowed_satang: Satang;
  claimable_input_vat_satang: Satang;
  cit_deductible_expense_satang: Satang;
  /** Negative = credit carried forward. */
  pp30_net_vat_payable_satang: Satang;
  vatable_revenue_by_class: VatRevenue[];
}

export interface EntitySummary {
  id: string;
  name_en?: string;
  name_th?: string;
  kind: "HOSPITAL" | "LONGSTAY" | "GROUP";
  status?: "LIVE" | "PRE_OPENING";
  beds?: number;
  /** Projected figures of a site that is not open yet. */
  simulated?: boolean;
  revenue_satang: Satang;
  exempt_revenue_satang: Satang;
  vatable_revenue_satang: Satang;
  output_vat_satang: Satang;
  receivable_satang: Satang;
  payer_mix: PayerAmount[];
  tie_out: TieOutReport;
  ipd_wip?: WipSummary;
  /** Per VAT registrant, so the consolidated summary has none. */
  mixed_vat?: VatResult;
}

export interface DfTier {
  /** Cumulative fee revenue ceiling in the period; 0 on the last tier. */
  up_to_satang: Satang;
  doctor_bps: number;
}

export interface DfLine {
  encounter_ref: string;
  payer_type: PayerType;
  fee_satang: Satang;
  collected: boolean;
}

export interface DfContract {
  income_type: IncomeType;
  tiers?: DfTier[];
  guarantee_min_satang?: Satang;
  /** Salary or shift pay of the period. */
  fixed_satang?: Satang;
  lines?: DfLine[];
}

export interface DfDoctor {
  doctor_ref: string;
  payee_kind?: PayeeKind;
  annual_allowance_satang?: Satang;
  contracts: DfContract[];
}

export interface DfRequest {
  period: string;
  periods_per_year?: number;
  doctors: DfDoctor[];
}

export interface DfContractResult {
  income_type: IncomeType;
  revenue_satang: Satang;
  doctor_share_satang: Satang;
  hospital_share_satang: Satang;
  /** Share billed to self-pay patients and not collected yet. */
  accrued_satang: Satang;
  /** Share billed to third-party payers and not collected yet. */
  held_insurance_satang: Satang;
  payable_share_satang: Satang;
  guarantee_top_up_satang: Satang;
  fixed_satang: Satang;
  payable_gross_satang: Satang;
  wht_satang: Satang;
  net_payable_satang: Satang;
  wht_method: "FLAT_3_PERCENT" | "SEC_50_1_PROGRESSIVE";
  wht_form: "PND.1" | "PND.3" | "PND.53";
  deemed_expense_bps: number;
  /** 0 = no cap. */
  deemed_expense_cap_satang: Satang;
}

export interface Tawi50 {
  doctor_ref: string;
  period: string;
  rows: Array<{ item: string; income_type: IncomeType; wht_form: string; income_satang: Satang; wht_satang: Satang }>;
  total_income_satang: Satang;
  total_wht_satang: Satang;
}

export interface DfDoctorResult {
  doctor_ref: string;
  payee_kind: PayeeKind;
  contracts: DfContractResult[];
  payable_gross_satang: Satang;
  wht_satang: Satang;
  net_payable_satang: Satang;
  tawi_50: Tawi50;
}

export interface DfResult {
  period: string;
  doctors: DfDoctorResult[];
  totals: Array<{
    income_type: IncomeType;
    contracts: number;
    revenue_satang: Satang;
    payable_gross_satang: Satang;
    held_satang: Satang;
    wht_satang: Satang;
    net_payable_satang: Satang;
  }>;
}

export interface PharmacySummary {
  lots: number;
  /** Set when the stock comes from the organisation's PostgreSQL inventory, even while the hospital book is seeded. */
  real_stock?: boolean;
  stock_levels: Array<{
    drug_code: string;
    name?: string;
    pack_unit: string;
    base_unit: string;
    base_per_pack: number;
    qty_base: number;
    packs: number;
    loose_base: number;
    /** Absent for a caller without finance or purchases access: value / quantity is the cost. */
    value_satang?: Satang;
  }>;
  /** Lots expiring within 90 days, earliest first. */
  expiry_alerts: Array<{
    lot_no: string;
    drug_code: string;
    location: string;
    expiry: string;
    days_left: number;
    qty_base: number;
    expired: boolean;
    status: "AVAILABLE" | "RECALLED";
  }>;
  recalls: Array<{
    lot_no: string;
    drug_code: string;
    quarantined_qty_base: number;
    issued_qty_base: number;
    issued: Array<{ encounter_ref: string; qty_base: number }>;
  }>;
  /** Temperatures are thousandths of a degree Celsius; in range is 2000 to 8000. */
  cold_chain_alerts: Array<{
    location: string;
    started_at: string;
    ended_at: string;
    duration_seconds: number;
    min_milli_c: number;
    max_milli_c: number;
    readings: number;
    open: boolean;
  }>;
}

export interface LongstayRun {
  period: string;
  invoices: Array<{
    invoice_ref: string;
    contract_ref: string;
    unit_ref: string;
    package_code: string;
    period: string;
    days_billed: number;
    days_in_month: number;
    vatable_satang: Satang;
    exempt_satang: Satang;
    vat_satang: Satang;
    total_satang: Satang;
  }>;
  vatable_satang: Satang;
  exempt_satang: Satang;
  vat_satang: Satang;
  total_satang: Satang;
  occupied_unit_days: number;
  available_unit_days: number;
  occupancy_bps: number;
}

export interface HospitalOverview {
  as_of: string;
  /** True when the server itself is serving seeded demo data. */
  demo: boolean;
  /** "memory" = the ledger is not the book of record yet. */
  persistence: string;
  scope: string[];
  entities: EntitySummary[];
  consolidated: EntitySummary;
  doctor_fees?: DfResult;
  pharmacy: PharmacySummary;
  longstay?: LongstayRun;
  workflow_records?: HospitalWorkflowRecord[];
  /** A ready-to-send DFT^P03 for the live import demonstration. */
  sample_hl7?: string;
}

/** Live overviews omit whole domains outside the actor's grants. */
export type ScopedHospitalOverview = Omit<HospitalOverview, "entities" | "consolidated" | "pharmacy"> &
  Partial<Pick<HospitalOverview, "entities" | "consolidated" | "pharmacy">>;

export interface HospitalWorkflowRecord {
  ref: string;
  kind: "doctor_fee" | "mixed_vat" | "dispense" | "longstay" | "amortise" | "void_amortisation";
  period?: string;
  status: string;
  total_satang: Satang;
  tax_satang: Satang;
  picks?: Array<{ lot_no: string; qty_base: number }>;
  journal?: JournalEntry;
}

export interface JournalEntry {
  entry_ref: string;
  date: string;
  lines: Array<{
    account: string;
    account_name: string;
    payer_type?: PayerType;
    cost_center?: string;
    debit_satang: Satang;
    credit_satang: Satang;
  }>;
  total_satang: Satang;
}

export interface IngestResult {
  status: "posted" | "duplicate_ignored";
  hospital_id: string;
  sending_app: string;
  msg_control_id: string;
  business_date: string;
  entry_ref: string;
  /** 0 on a replay; negative for a net credit. */
  posted_satang: Satang;
  journal?: JournalEntry;
  tie_out: TieOutReport;
  gl_totals?: Array<{ account: string; account_name: string; balance_satang: Satang }>;
  persistence?: string;
}

/** 401/403 from the server. Never masked by demo data. */
export class HospitalAuthError extends Error {}

type Rec = Record<string, unknown>;
const isRec = (v: unknown): v is Rec => typeof v === "object" && v !== null && !Array.isArray(v);

/** Money invariant at the trust boundary: this API has no fractional numbers, so any float disqualifies a payload. */
export function numbersAreIntegers(v: unknown): boolean {
  if (typeof v === "number") return Number.isSafeInteger(v);
  if (Array.isArray(v)) return v.every(numbersAreIntegers);
  return isRec(v) ? Object.values(v).every(numbersAreIntegers) : true;
}

// shortcut: guards check the containers the panels walk, not every leaf; replace with a generated schema if the contract grows.
const isTieOut = (v: unknown): v is TieOutReport => isRec(v) && Array.isArray(v.by_payer) && typeof v.business_date === "string" && "diff_satang" in v;
const isEntity = (v: unknown): v is EntitySummary => isRec(v) && typeof v.id === "string" && Array.isArray(v.payer_mix) && isTieOut(v.tie_out);
const isVatResult = (v: unknown): v is VatResult => isRec(v) && typeof v.rule === "string" && Array.isArray(v.vatable_revenue_by_class);
const isDfResult = (v: unknown): v is DfResult =>
  isRec(v) && Array.isArray(v.totals) && Array.isArray(v.doctors) && v.doctors.every((d) => isRec(d) && Array.isArray(d.contracts) && isRec(d.tawi_50) && Array.isArray(d.tawi_50.rows));
const isIngestResult = (v: unknown): v is IngestResult => isRec(v) && (v.status === "posted" || v.status === "duplicate_ignored") && isTieOut(v.tie_out);

function isOverview(v: unknown): v is ScopedHospitalOverview {
  if (!isRec(v) || typeof v.as_of !== "string" || !Array.isArray(v.scope) || typeof v.persistence !== "string") return false;
  if (v.entities !== undefined && (!Array.isArray(v.entities) || !v.entities.every(isEntity))) return false;
  if (v.consolidated !== undefined && !isEntity(v.consolidated)) return false;
  const { pharmacy, longstay, doctor_fees } = v;
  if (pharmacy !== undefined && (!isRec(pharmacy) || ![pharmacy.stock_levels, pharmacy.expiry_alerts, pharmacy.recalls, pharmacy.cold_chain_alerts].every(Array.isArray))) return false;
  return (longstay === undefined || (isRec(longstay) && Array.isArray(longstay.invoices))) && (doctor_fees === undefined || isDfResult(doctor_fees));
}

/**
 * Resolves null only when the route does not exist (404/405), which is how a daemon without the
 * hospital module answers; the caller may then use demo data. Everything else fails closed:
 * 401/403 throw HospitalAuthError, any other error status, an unreachable server or an unexpected
 * shape throws with the server's own reason.
 */
async function call<T>(path: string, guard: (v: unknown) => v is T, body?: unknown): Promise<T | null> {
  const res = await workspaceFetch(`/api/v2/hospital/${path}`, {
    credentials: "same-origin",
    method: body === undefined ? "GET" : "POST",
    headers: { "Content-Type": "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  if (res.status === 404 || res.status === 405) return null;
  const data: unknown = await res.json().catch(() => null);
  if (!res.ok) {
    const reason = isRec(data) ? [data.detail, data.message, data.error].find((s) => typeof s === "string" && s !== "") : undefined;
    const message = `${typeof reason === "string" ? reason : "Request failed"} (HTTP ${res.status})`;
    if (res.status === 401) notifyUnauthorized();
    throw res.status === 401 || res.status === 403 ? new HospitalAuthError(message) : new HttpError(res.status, message);
  }
  if (!guard(data) || !numbersAreIntegers(data)) throw new Error(`Unexpected response from /api/v2/hospital/${path}`);
  return data;
}

export const fetchHospitalOverview = () => call("overview", isOverview);
// The message goes out exactly as entered: the server parser (hl7.go) owns HL7 framing, and a
// rewrite here once turned a refused CD credit into a posted void (T3 fix r4).
export const postHisIngest = (hl7: string) => call("his-ingest", isIngestResult, { hl7 });
export const postDfCalculate = (req: DfRequest) => call("df/calculate", isDfResult, req);
export const postVatApportion = (req: VatRequest) => call("vat/apportion", isVatResult, req);
