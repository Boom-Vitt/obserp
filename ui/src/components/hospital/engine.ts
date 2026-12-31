/**
 * Browser-side fallback engine for /hospital when /api/v2/hospital/* is not mounted yet.
 * Mirrors obserp/internal/hospital (Go) using exact integer satang and BigInt arithmetic.
 * Never performs floating-point money math; never copies clinical or patient fields.
 */
import type {
  DfContract,
  DfContractResult,
  DfDoctorResult,
  DfRequest,
  DfResult,
  EntitySummary,
  HospitalOverview,
  IncomeType,
  IngestResult,
  JournalEntry,
  PayeeKind,
  PayerAmount,
  PayerType,
  RevenueClass,
  Satang,
  TieOutReport,
  VatRequest,
  VatResult,
  VatRevenue,
  VatRule,
  WipSummary,
} from "../../lib/hospitalApi";

const MAX_SATANG = Number.MAX_SAFE_INTEGER; // 9,007,199,254,740,991
const BPS_DENOMINATOR = 10_000;
const VAT_RATE_BPS = 700;
const MAX_BATCH_CHARGES = 5000;
const MAX_LEDGER_TXNS = 500_000;
const MAX_LEDGER_MESSAGES = 200_000;
const MAX_LEDGER_DAYS = 4096;
const MAX_DF_DOCTORS = 2000;
const MAX_DF_LINES = 20_000;
const PERSONAL_ALLOWANCE = 60_000_00;
const EMPLOY_EXPENSE_CAP = 100_000_00;

export type Tone = "ok" | "warn" | "crit" | "info";

/** round-half-away-from-zero(value * num / den). Throws on non-integers or overflow. */
export function mulDiv(value: number, num: number, den: number): number {
  if (!Number.isSafeInteger(value) || !Number.isSafeInteger(num) || !Number.isSafeInteger(den)) {
    throw new RangeError("mulDiv requires safe integer arguments");
  }
  if (num < 0 || den <= 0) {
    throw new RangeError("hospital: ratio needs a nonnegative numerator and a positive denominator");
  }
  const n = BigInt(value) * BigInt(num);
  const d = BigInt(den);
  let q = n / d;
  const r = n % d;
  const absR = r < 0n ? -r : r;
  if (absR * 2n >= d) {
    q += n < 0n ? -1n : 1n;
  }
  if (q > BigInt(MAX_SATANG) || q < -BigInt(MAX_SATANG)) {
    throw new RangeError("hospital: amount outside the safe satang range");
  }
  return Number(q);
}

/** Truncated ratio in basis points; 0 when total <= 0. */
export function ratioBps(part: number, total: number): number {
  if (total <= 0) return 0;
  return Number((BigInt(part) * BigInt(BPS_DENOMINATOR)) / BigInt(total));
}

function addSatang(a: number, b: number): number {
  const res = a + b;
  if (!Number.isSafeInteger(res) || res > MAX_SATANG || res < -MAX_SATANG) {
    throw new RangeError("hospital: amount outside the safe satang range");
  }
  return res;
}

function checkAmount(v: number): void {
  if (!Number.isSafeInteger(v) || v < 0 || v > MAX_SATANG) {
    throw new RangeError("hospital: amount outside the safe satang range");
  }
}

/** "1,234.5" -> 123450 by string slicing, no parseFloat. null unless a plain non-negative baht amount <= MAX_SATANG. */
export function parseBaht(raw: string): Satang | null {
  const m = /^(\d{1,14})(?:\.(\d{1,2}))?$/.exec(raw.trim().replace(/,/g, ""));
  if (!m) return null;
  const value = Number(m[1]) * 100 + Number((m[2] ?? "").padEnd(2, "0"));
  return Number.isSafeInteger(value) && value <= MAX_SATANG ? value : null;
}

/** Strict parser matching Go money.ParseBaht (no commas). */
function parseBahtStrict(raw: string): Satang | null {
  const trimmed = raw.trim();
  if (trimmed.includes(",")) return null;
  return parseBaht(trimmed);
}

/** Integer minor units -> "1,234.50" by string slicing; negatives in accounting parentheses. */
export function fmtMinor(minor: number, exp = 2): string {
  const digits = String(Math.abs(minor)).padStart(exp + 1, "0");
  const whole = digits.slice(0, digits.length - exp).replace(/\B(?=(\d{3})+$)/g, ",");
  const text = exp > 0 ? `${whole}.${digits.slice(-exp)}` : whole;
  return minor < 0 ? `(${text})` : text;
}

/** Thousandths of a degree C -> "8.4 °C" without floats; real minus sign for negatives. */
export function fmtMilliC(milliC: number): string {
  const tenths = Math.trunc(Math.abs(milliC) / 100);
  return `${milliC < 0 ? "−" : ""}${fmtMinor(tenths, 1)} °C`;
}

export const sum = (values: readonly number[]): number => values.reduce((a, b) => a + b, 0);

/** Whole days from `from` to `to` (ISO dates YYYY-MM-DD); negative when `to` is in the past. */
export function daysBetween(from: string, to: string): number {
  return Math.round((Date.parse(`${to}T00:00:00Z`) - Date.parse(`${from}T00:00:00Z`)) / 86_400_000);
}

function isValidIsoDate(s: string): boolean {
  if (!/^\d{4}-\d{2}-\d{2}$/.test(s)) return false;
  const d = new Date(`${s}T00:00:00Z`);
  return !Number.isNaN(d.getTime()) && d.toISOString().slice(0, 10) === s;
}

function isValidPeriod(s: string): boolean {
  return /^\d{4}-(0[1-9]|1[0-2])$/.test(s);
}

// ---- HIS bridge: HL7 v2 DFT^P03 ------------------------------------------------------------

const PAYER_TYPES: readonly PayerType[] = ["SELF_PAY", "INSURER_GOP", "SSO", "NHSO_UCEP", "CSMBS", "CORPORATE"];
export const REVENUE_CLASSES: readonly RevenueClass[] = ["MEDICAL", "COSMETIC", "RETAIL", "CAFETERIA", "PARKING", "RENTAL", "LONGSTAY"];
const VATABLE_CLASSES: readonly RevenueClass[] = ["COSMETIC", "RETAIL", "CAFETERIA", "PARKING", "RENTAL", "LONGSTAY"];

const REF_PATTERN = /^[A-Za-z0-9][A-Za-z0-9_.:/#-]{0,63}$/;
const DRUG_REF_PATTERN = /^[0-9]{1,24}$/;

const AR_ACCOUNT: Record<PayerType, string> = {
  SELF_PAY: "113001",
  INSURER_GOP: "113002",
  SSO: "113003",
  NHSO_UCEP: "113004",
  CSMBS: "113005",
  CORPORATE: "113006",
};

const ACCT_ACCRUED_IPD = "114000";
const ACCT_OUTPUT_VAT = "215000";

const REVENUE_ACCOUNT: Record<RevenueClass, string> = {
  MEDICAL: "410000",
  COSMETIC: "420100",
  RETAIL: "420200",
  CAFETERIA: "420300",
  PARKING: "420400",
  RENTAL: "420500",
  LONGSTAY: "420600",
};

const ACCOUNT_NAMES: Record<string, string> = {
  "113001": "AR - Self pay",
  "113002": "AR - Insurer (GOP)",
  "113003": "AR - Social Security Office",
  "113004": "AR - NHSO (UCEP)",
  "113005": "AR - CSMBS",
  "113006": "AR - Corporate",
  "114000": "Accrued income - IPD unbilled WIP",
  "215000": "Output VAT",
  "410000": "Revenue - Medical service (VAT exempt)",
  "420100": "Revenue - Cosmetic",
  "420200": "Revenue - Retail",
  "420300": "Revenue - Cafeteria",
  "420400": "Revenue - Parking",
  "420500": "Revenue - Rental",
  "420600": "Revenue - Longstay",
};

interface ParsedCharge {
  txn_ref: string;
  type: "CHARGE" | "CREDIT" | "VOID";
  reverses_txn_ref: string;
  encounter_ref: string;
  cost_center: string;
  charge_code: string;
  tmt_code: string;
  revenue_class: RevenueClass;
  payers: PayerAmount[];
}

interface ParsedBatch {
  hospital_id: string;
  sending_app: string;
  msg_control_id: string;
  business_date: string;
  control_total_satang?: number;
  charges: ParsedCharge[];
}

interface TxnState {
  encounter: string;
  class: RevenueClass;
  costCenter: string;
  remaining: Partial<Record<PayerType, number>>;
  vat: number;
}

interface DayStats {
  posted: number;
  duplicates: number;
  rejected: number;
}

interface PostedMsg {
  fingerprint: string;
  entryRef: string;
  date: string;
}

interface EntityMeta {
  id: string;
  name_en?: string;
  name_th?: string;
  kind: "HOSPITAL" | "LONGSTAY" | "GROUP";
  status?: "LIVE" | "PRE_OPENING";
  beds?: number;
  simulated?: boolean;
  ipd_wip?: WipSummary;
}

export interface SimLedger {
  seen: Record<string, PostedMsg>;
  txns: Record<string, TxnState>;
  his: Record<string, Partial<Record<PayerType, number>>>;
  gl: Record<string, number>;
  stats: Record<string, DayStats>;
  volume: number;
  entities: EntityMeta[];
  inputVat: Record<string, Pick<VatRequest, "direct_vatable_input_vat_satang" | "direct_exempt_input_vat_satang" | "common_input_vat_satang">>;
}

export class HospitalIngestError extends Error {
  status: number;
  code: string;
  ledger?: SimLedger;

  constructor(message: string, status = 400, code = "invalid_request") {
    super(message);
    this.status = status;
    this.code = code;
  }
}

export function cloneSimLedger(ledger: SimLedger): SimLedger {
  return structuredClone(ledger);
}

/** Seeds an in-memory ledger from an overview snapshot so subsequent demo posts and tie-outs agree with Go. */
export function createSimLedger(overview: Pick<HospitalOverview, "as_of" | "entities">): SimLedger {
  const ledger: SimLedger = {
    seen: {},
    txns: {},
    his: {},
    gl: {},
    stats: {},
    volume: 0,
    entities: overview.entities.map((e) => ({
      id: e.id,
      ...(e.name_en !== undefined ? { name_en: e.name_en } : {}),
      ...(e.name_th !== undefined ? { name_th: e.name_th } : {}),
      kind: e.kind,
      ...(e.status !== undefined ? { status: e.status } : {}),
      ...(e.beds !== undefined ? { beds: e.beds } : {}),
      ...(e.simulated !== undefined ? { simulated: e.simulated } : {}),
      ...(e.ipd_wip !== undefined ? { ipd_wip: structuredClone(e.ipd_wip) } : {}),
    })),
    inputVat: {},
  };

  for (const e of overview.entities) {
    const day = e.tie_out.business_date || overview.as_of;
    const dKey = `${e.id}|${day}`;
    ledger.stats[dKey] = {
      posted: e.tie_out.messages_posted,
      duplicates: e.tie_out.duplicates_ignored,
      rejected: e.tie_out.messages_rejected,
    };
    const hisRow: Partial<Record<PayerType, number>> = {};
    for (const p of e.tie_out.by_payer) {
      hisRow[p.payer_type] = p.his_satang;
    }
    ledger.his[dKey] = hisRow;

    const tieByPayer = Object.fromEntries(e.tie_out.by_payer.map((p) => [p.payer_type, p.gl_satang])) as Partial<Record<PayerType, number>>;
    for (const p of e.payer_mix) {
      const dayGl = tieByPayer[p.payer_type] ?? 0;
      if (dayGl !== 0) {
        ledger.gl[`${e.id}|${day}|${AR_ACCOUNT[p.payer_type]}`] = dayGl;
      }
      if (p.amount_satang !== dayGl) {
        ledger.gl[`${e.id}|0000-01-01|${AR_ACCOUNT[p.payer_type]}`] = p.amount_satang - dayGl;
      }
    }
    if (e.output_vat_satang !== 0) {
      ledger.gl[`${e.id}|${day}|${ACCT_OUTPUT_VAT}`] = -e.output_vat_satang;
    }
    if (e.exempt_revenue_satang !== 0) {
      ledger.gl[`${e.id}|${day}|${REVENUE_ACCOUNT.MEDICAL}`] = -e.exempt_revenue_satang;
    }
    if (e.mixed_vat) {
      for (const v of e.mixed_vat.vatable_revenue_by_class) {
        if (v.amount_satang !== 0) {
          ledger.gl[`${e.id}|${day}|${REVENUE_ACCOUNT[v.class]}`] = -v.amount_satang;
        }
      }
      ledger.inputVat[e.id] = {
        direct_vatable_input_vat_satang: e.mixed_vat.direct_vatable_input_vat_satang,
        direct_exempt_input_vat_satang: e.mixed_vat.direct_exempt_input_vat_satang,
        common_input_vat_satang: e.mixed_vat.common_input_vat_satang,
      };
    } else {
      ledger.inputVat[e.id] = {
        direct_vatable_input_vat_satang: 0,
        direct_exempt_input_vat_satang: 0,
        common_input_vat_satang: 0,
      };
    }
    if (e.ipd_wip) {
      ledger.gl[`${e.id}|${e.ipd_wip.reversal_date}|${ACCT_ACCRUED_IPD}`] = 0;
    }
  }
  return ledger;
}

function hl7Field(fields: readonly string[], i: number): string {
  return i < fields.length ? fields[i].trim() : "";
}

function hl7Comp(v: string): string {
  const idx = v.indexOf("^");
  return (idx >= 0 ? v.slice(0, idx) : v).trim();
}

function classForCostCenter(costCenter: string): RevenueClass {
  const upper = costCenter.toUpperCase();
  const idx = upper.indexOf("-");
  const head = (idx >= 0 ? upper.slice(0, idx) : upper) as RevenueClass;
  return REVENUE_CLASSES.includes(head) ? head : "MEDICAL";
}

function parseHl7Money(raw: string): { satang: number; negative: boolean } | null {
  const v = hl7Comp(raw);
  const amp = v.indexOf("&");
  const amountRaw = amp >= 0 ? v.slice(0, amp) : v;
  if (amp >= 0 && v.slice(amp + 1).trim() !== "THB") return null;
  let amount = amountRaw.trim();
  const negative = amount.startsWith("-");
  if (negative) amount = amount.slice(1);
  const satang = parseBahtStrict(amount);
  return satang === null ? null : { satang, negative };
}

function parseFt1(f: readonly string[], lineRef: string, ward: string): ParsedCharge {
  const bad = (field: string) => new HospitalIngestError(`${field}: hospital: an HL7 field is missing or malformed`, 400, "invalid_request");
  const txnId = hl7Comp(hl7Field(f, 2));
  const amountText = hl7Field(f, 11);
  const txType = hl7Field(f, 6);

  let type: ParsedCharge["type"] = "CHARGE";
  let txn_ref = "";
  let reverses_txn_ref = "";
  let cost_center = "";
  let charge_code = "";
  let tmt_code = "";
  let revenue_class: RevenueClass = "MEDICAL";

  if (txType === "CG") {
    type = "CHARGE";
    txn_ref = txnId || lineRef;
    cost_center = hl7Comp(hl7Field(f, 13)) || ward;
    revenue_class = classForCostCenter(cost_center);
    const code = hl7Field(f, 7).split("^");
    if (code.length >= 3 && code[2].trim() === "TMT") {
      tmt_code = code[0].trim();
    } else {
      charge_code = code[0].trim();
    }
  } else if (txType === "CD") {
    if (!txnId) throw bad("2");
    txn_ref = lineRef;
    reverses_txn_ref = txnId;
    if (amountText === "") {
      return {
        txn_ref,
        type: "VOID",
        reverses_txn_ref,
        encounter_ref: "",
        cost_center: "",
        charge_code: "",
        tmt_code: "",
        revenue_class: "MEDICAL",
        payers: [],
      };
    }
    type = "CREDIT";
  } else {
    throw bad("6");
  }

  const parsedMoney = parseHl7Money(amountText);
  if (!parsedMoney || (parsedMoney.negative && type === "CHARGE")) throw bad("11");
  const total = parsedMoney.satang;

  const payer = hl7Comp(hl7Field(f, 14)) as PayerType | "";
  const insuredText = hl7Field(f, 15);
  const payers: PayerAmount[] = [];
  if (payer === "" && insuredText !== "") {
    throw bad("14");
  } else if (payer === "" || payer === "SELF_PAY") {
    payers.push({ payer_type: "SELF_PAY", amount_satang: total });
  } else if (insuredText === "") {
    payers.push({ payer_type: payer, amount_satang: total });
  } else {
    const insured = parseHl7Money(insuredText);
    if (!insured || insured.satang > total) throw bad("15");
    if (insured.satang > 0) payers.push({ payer_type: payer, amount_satang: insured.satang });
    if (total > insured.satang) payers.push({ payer_type: "SELF_PAY", amount_satang: total - insured.satang });
  }

  return {
    txn_ref,
    type,
    reverses_txn_ref,
    encounter_ref: "",
    cost_center,
    charge_code,
    tmt_code,
    revenue_class,
    payers,
  };
}

/** Parses an HL7 v2 DFT^P03 message into a billing batch, dropping PID and diagnosis segments. */
function parseDftP03(raw: string): ParsedBatch {
  const msg = raw.replace(/^[\x0b\x1c\r\n\t ]+|[\x0b\x1c\r\n\t ]+$/g, "");
  const segments = msg.split(/[\r\n]+/).filter((s) => s.length > 0);
  const badStructure = () =>
    new HospitalIngestError("hospital: not a well-formed HL7 v2 DFT^P03 message (MSH, PID, PV1 and FT1 are required)", 400, "invalid_request");

  if (segments.length === 0 || !segments[0].startsWith("MSH|^~\\&")) {
    throw badStructure();
  }
  const msh = segments[0].split("|");
  const msgType = hl7Field(msh, 8).split("^");
  if (msgType.length < 2 || msgType[0] !== "DFT" || msgType[1] !== "P03") {
    throw badStructure();
  }
  const stamp = hl7Field(msh, 6);
  if (stamp.length < 8) {
    throw new HospitalIngestError("MSH-7: hospital: an HL7 field is missing or malformed", 400, "invalid_request");
  }
  const batch: ParsedBatch = {
    hospital_id: hl7Comp(hl7Field(msh, 3)),
    sending_app: hl7Comp(hl7Field(msh, 2)),
    msg_control_id: hl7Field(msh, 9),
    business_date: `${stamp.slice(0, 4)}-${stamp.slice(4, 6)}-${stamp.slice(6, 8)}`,
    charges: [],
  };
  if (
    !REF_PATTERN.test(batch.hospital_id) ||
    !REF_PATTERN.test(batch.sending_app) ||
    !REF_PATTERN.test(batch.msg_control_id) ||
    !isValidIsoDate(batch.business_date)
  ) {
    throw new HospitalIngestError("MSH-3/4/7/10: hospital: an HL7 field is missing or malformed", 400, "invalid_request");
  }

  let hasPID = false;
  let hasPV1 = false;
  let encounter = "";
  let ward = "";
  for (const segment of segments.slice(1)) {
    const f = segment.split("|");
    switch (f[0]) {
      case "PID":
        hasPID = true;
        break;
      case "PV1":
        if (hasPV1) throw badStructure();
        hasPV1 = true;
        ward = hl7Comp(hl7Field(f, 3));
        encounter = hl7Comp(hl7Field(f, 19));
        if (!encounter) {
          throw new HospitalIngestError("PV1-19: hospital: an HL7 field is missing or malformed", 400, "invalid_request");
        }
        break;
      case "FT1": {
        if (!hasPID || !hasPV1 || batch.charges.length >= MAX_BATCH_CHARGES) throw badStructure();
        const n = batch.charges.length + 1;
        try {
          const charge = parseFt1(f, `${batch.msg_control_id}-${n}`, ward);
          charge.encounter_ref = encounter;
          batch.charges.push(charge);
        } catch (err) {
          if (err instanceof HospitalIngestError) {
            throw new HospitalIngestError(`FT1[${n}]-${err.message}`, err.status, err.code);
          }
          throw err;
        }
        break;
      }
    }
  }
  if (!hasPID || !hasPV1 || batch.charges.length === 0) throw badStructure();
  return batch;
}

function asciiCmp(a: string, b: string): number {
  return a < b ? -1 : a > b ? 1 : 0;
}

function getOrCreateDayStats(ledger: SimLedger, hospital: string, date: string): DayStats | null {
  const key = `${hospital}|${date}`;
  if (ledger.stats[key]) return ledger.stats[key];
  if (Object.keys(ledger.stats).length >= MAX_LEDGER_DAYS) return null;
  const st: DayStats = { posted: 0, duplicates: 0, rejected: 0 };
  ledger.stats[key] = st;
  return st;
}

function validatePayers(payers: readonly PayerAmount[]): void {
  if (payers.length === 0 || payers.length > PAYER_TYPES.length) {
    throw new HospitalIngestError("hospital: the payer split needs distinct known payers with positive amounts");
  }
  const seen = new Set<PayerType>();
  for (const p of payers) {
    if (!PAYER_TYPES.includes(p.payer_type) || seen.has(p.payer_type) || !Number.isSafeInteger(p.amount_satang) || p.amount_satang <= 0 || p.amount_satang > MAX_SATANG) {
      throw new HospitalIngestError("hospital: the payer split needs distinct known payers with positive amounts");
    }
    seen.add(p.payer_type);
  }
}

function validateCharges(charges: ParsedCharge[]): void {
  if (charges.length === 0 || charges.length > MAX_BATCH_CHARGES) {
    throw new HospitalIngestError("hospital: a batch needs 1 to 5000 charges");
  }
  for (let i = 0; i < charges.length; i++) {
    const c = charges[i];
    const fail = (msg: string) => new HospitalIngestError(`charge ${i + 1}: ${msg}`);
    if (!REF_PATTERN.test(c.txn_ref) || !REF_PATTERN.test(c.encounter_ref)) {
      throw fail("hospital: a reference must be a short code without spaces");
    }
    if (c.type === "CHARGE") {
      if (!REVENUE_CLASSES.includes(c.revenue_class)) {
        throw fail("hospital: unknown revenue class");
      }
      if (
        c.reverses_txn_ref !== "" ||
        !REF_PATTERN.test(c.cost_center) ||
        (c.charge_code !== "" && !REF_PATTERN.test(c.charge_code)) ||
        (c.tmt_code !== "" && !DRUG_REF_PATTERN.test(c.tmt_code))
      ) {
        throw fail("hospital: a reference must be a short code without spaces");
      }
      try {
        validatePayers(c.payers);
      } catch (err) {
        throw fail((err as Error).message);
      }
    } else if (c.type === "CREDIT" || c.type === "VOID") {
      if (!REF_PATTERN.test(c.reverses_txn_ref)) {
        throw fail("hospital: a reference must be a short code without spaces");
      }
      c.cost_center = "";
      c.charge_code = "";
      c.tmt_code = "";
      if (c.type === "VOID") {
        if (c.payers.length !== 0) {
          throw fail("hospital: the payer split needs distinct known payers with positive amounts");
        }
      } else {
        try {
          validatePayers(c.payers);
        } catch (err) {
          throw fail((err as Error).message);
        }
      }
    } else {
      throw fail("hospital: unknown charge type");
    }
  }
}

function ledgerTieOut(ledger: SimLedger, hospital: string, date: string): TieOutReport {
  const dKey = `${hospital}|${date}`;
  const st = ledger.stats[dKey];
  const rep: TieOutReport = {
    hospital_id: hospital,
    business_date: date,
    his_net_satang: 0,
    erp_gl_satang: 0,
    diff_satang: 0,
    tied: true,
    messages_posted: st?.posted ?? 0,
    duplicates_ignored: st?.duplicates ?? 0,
    messages_rejected: st?.rejected ?? 0,
    by_payer: [],
  };
  for (const p of PAYER_TYPES) {
    const his = ledger.his[dKey]?.[p] ?? 0;
    const gl = ledger.gl[`${hospital}|${date}|${AR_ACCOUNT[p]}`] ?? 0;
    rep.his_net_satang += his;
    rep.erp_gl_satang += gl;
    if (his !== 0 || gl !== 0) {
      rep.by_payer.push({ payer_type: p, his_satang: his, gl_satang: gl, diff_satang: his - gl });
    }
  }
  rep.diff_satang = rep.his_net_satang - rep.erp_gl_satang;
  rep.tied = rep.diff_satang === 0 && rep.by_payer.every((p) => p.diff_satang === 0);
  return rep;
}

function ledgerTrialBalance(ledger: SimLedger, hospital = "", asOf = ""): Array<{ account: string; account_name: string; balance_satang: number }> {
  const sums = new Map<string, number>();
  for (const [key, val] of Object.entries(ledger.gl)) {
    const [h, d, acct] = key.split("|");
    if ((hospital === "" || h === hospital) && (asOf === "" || d <= asOf)) {
      sums.set(acct, (sums.get(acct) ?? 0) + val);
    }
  }
  return [...sums.entries()]
    .sort((a, b) => asciiCmp(a[0], b[0]))
    .map(([account, balance_satang]) => ({
      account,
      account_name: ACCOUNT_NAMES[account] ?? account,
      balance_satang,
    }));
}

/** Ingests one HL7 DFT^P03 message into a SimLedger (mutating ledger in place) with strict idempotency. */
export function ingestHl7(ledger: SimLedger, hl7: string): IngestResult {
  const batch = parseDftP03(hl7);
  try {
    return ingestBatch(ledger, batch);
  } catch (err) {
    const st = getOrCreateDayStats(ledger, batch.hospital_id, batch.business_date);
    if (st) st.rejected++;
    if (err instanceof HospitalIngestError) err.ledger = ledger;
    throw err;
  }
}

function ingestBatch(ledger: SimLedger, batch: ParsedBatch): IngestResult {
  validateCharges(batch.charges);
  const fingerprint = JSON.stringify(batch.charges);
  const mKey = `${batch.hospital_id}|${batch.sending_app}|${batch.msg_control_id}`;
  const prev = ledger.seen[mKey];
  if (prev) {
    if (prev.fingerprint !== fingerprint) {
      throw new HospitalIngestError("hospital: this message key was already posted with different content", 409, "idempotency_conflict");
    }
    const st = getOrCreateDayStats(ledger, batch.hospital_id, prev.date);
    if (st) st.duplicates++;
    return {
      status: "duplicate_ignored",
      hospital_id: batch.hospital_id,
      sending_app: batch.sending_app,
      msg_control_id: batch.msg_control_id,
      business_date: prev.date,
      entry_ref: prev.entryRef,
      posted_satang: 0,
      tie_out: ledgerTieOut(ledger, batch.hospital_id, prev.date),
      gl_totals: ledgerTrialBalance(ledger, batch.hospital_id, ""),
      persistence: "memory",
    };
  }

  const overlay = new Map<string, TxnState>();
  const lookup = (ref: string): TxnState | undefined => {
    const tKey = `${batch.hospital_id}|${batch.sending_app}|${ref}`;
    const hit = overlay.get(tKey);
    if (hit) return hit;
    const stored = ledger.txns[tKey];
    if (!stored) return undefined;
    const cp: TxnState = { ...stored, remaining: { ...stored.remaining } };
    overlay.set(tKey, cp);
    return cp;
  };

  type LineKey = { account: string; payer: PayerType | ""; costCenter: string };
  const lineBuckets = new Map<string, { key: LineKey; amount: number }>();
  const addLine = (key: LineKey, delta: number) => {
    const id = `${key.account}|${key.payer}|${key.costCenter}`;
    const prevBucket = lineBuckets.get(id);
    if (prevBucket) prevBucket.amount += delta;
    else lineBuckets.set(id, { key, amount: delta });
  };
  const hisDelta: Partial<Record<PayerType, number>> = {};
  let net = 0;
  let volume = 0;
  let newTxns = 0;

  for (let i = 0; i < batch.charges.length; i++) {
    const c = batch.charges[i];
    let sign = 1;
    let amounts = c.payers;
    let st: TxnState | undefined;
    let left = 0;

    if (c.type === "CHARGE") {
      if (lookup(c.txn_ref)) {
        throw new HospitalIngestError(`charge ${i + 1}: hospital: txn_ref was already posted`);
      }
      const remaining: Partial<Record<PayerType, number>> = {};
      for (const p of c.payers) remaining[p.payer_type] = p.amount_satang;
      st = { encounter: c.encounter_ref, class: c.revenue_class, costCenter: c.cost_center, remaining, vat: 0 };
      overlay.set(`${batch.hospital_id}|${batch.sending_app}|${c.txn_ref}`, st);
      newTxns++;
    } else {
      st = lookup(c.reverses_txn_ref);
      if (!st) {
        throw new HospitalIngestError(`charge ${i + 1}: hospital: the reversed transaction is unknown`);
      }
      if (st.encounter !== c.encounter_ref) {
        throw new HospitalIngestError(`charge ${i + 1}: hospital: the credit belongs to a different encounter than the original`);
      }
      sign = -1;
      const rest: PayerAmount[] = [];
      for (const p of PAYER_TYPES) {
        const rem = st.remaining[p] ?? 0;
        if (rem > 0) {
          rest.push({ payer_type: p, amount_satang: rem });
          left += rem;
        }
      }
      if (c.type === "VOID") {
        if (rest.length === 0) {
          throw new HospitalIngestError(`charge ${i + 1}: hospital: the credit exceeds what is left of the original`);
        }
        amounts = rest;
      }
      for (const p of amounts) {
        const rem = st.remaining[p.payer_type] ?? 0;
        if (p.amount_satang > rem) {
          throw new HospitalIngestError(`charge ${i + 1}: hospital: the credit exceeds what is left of the original`);
        }
        st.remaining[p.payer_type] = rem - p.amount_satang;
      }
    }

    let gross = 0;
    for (const p of amounts) {
      volume = addSatang(volume, p.amount_satang);
      gross += p.amount_satang;
      addLine({ account: AR_ACCOUNT[p.payer_type], payer: p.payer_type, costCenter: "" }, sign * p.amount_satang);
      hisDelta[p.payer_type] = (hisDelta[p.payer_type] ?? 0) + sign * p.amount_satang;
    }

    let vat = 0;
    if (st.class !== "MEDICAL") {
      if (c.type === "CHARGE") {
        const exVat = mulDiv(gross, BPS_DENOMINATOR, BPS_DENOMINATOR + VAT_RATE_BPS);
        vat = gross - exVat;
        st.vat = vat;
      } else {
        vat = mulDiv(st.vat, gross, left);
        st.vat -= vat;
      }
    }
    addLine({ account: ACCT_OUTPUT_VAT, payer: "", costCenter: "" }, -sign * vat);
    addLine({ account: REVENUE_ACCOUNT[st.class], payer: "", costCenter: st.costCenter }, -sign * (gross - vat));
    net += sign * gross;
  }

  const totalVolume = addSatang(ledger.volume, volume);
  const dStats = getOrCreateDayStats(ledger, batch.hospital_id, batch.business_date);
  if (
    Object.keys(ledger.txns).length + newTxns > MAX_LEDGER_TXNS ||
    Object.keys(ledger.seen).length >= MAX_LEDGER_MESSAGES ||
    !dStats
  ) {
    throw new HospitalIngestError("hospital: the in-memory ledger is full", 507, "ledger_full");
  }

  const entryRef = `HIS:${batch.hospital_id}:${batch.sending_app}:${batch.msg_control_id}`;
  const lines: JournalEntry["lines"] = [];
  let lineSum = 0;
  let totalSatang = 0;
  for (const { key, amount } of lineBuckets.values()) {
    lineSum += amount;
    if (amount === 0) continue;
    const line: JournalEntry["lines"][number] = {
      account: key.account,
      account_name: ACCOUNT_NAMES[key.account] ?? key.account,
      ...(key.payer ? { payer_type: key.payer } : {}),
      ...(key.costCenter ? { cost_center: key.costCenter } : {}),
      debit_satang: amount > 0 ? amount : 0,
      credit_satang: amount < 0 ? -amount : 0,
    };
    if (amount > 0) totalSatang += amount;
    lines.push(line);
  }
  if (lineSum !== 0) throw new HospitalIngestError("hospital: journal entry does not balance", 500, "internal_error");
  lines.sort((a, b) => asciiCmp(a.account, b.account) || asciiCmp(a.cost_center ?? "", b.cost_center ?? ""));

  const journal: JournalEntry = { entry_ref: entryRef, date: batch.business_date, lines, total_satang: totalSatang };

  for (const [k, st] of overlay) ledger.txns[k] = st;
  const dKey = `${batch.hospital_id}|${batch.business_date}`;
  const hisDay = ledger.his[dKey] ?? (ledger.his[dKey] = {});
  for (const [p, v] of Object.entries(hisDelta)) {
    const pt = p as PayerType;
    hisDay[pt] = (hisDay[pt] ?? 0) + (v ?? 0);
  }
  for (const line of lines) {
    const gKey = `${batch.hospital_id}|${batch.business_date}|${line.account}`;
    ledger.gl[gKey] = (ledger.gl[gKey] ?? 0) + line.debit_satang - line.credit_satang;
  }
  ledger.volume = totalVolume;
  ledger.seen[mKey] = { fingerprint, entryRef, date: batch.business_date };
  dStats.posted++;

  return {
    status: "posted",
    hospital_id: batch.hospital_id,
    sending_app: batch.sending_app,
    msg_control_id: batch.msg_control_id,
    business_date: batch.business_date,
    entry_ref: entryRef,
    posted_satang: net,
    journal,
    tie_out: ledgerTieOut(ledger, batch.hospital_id, batch.business_date),
    gl_totals: ledgerTrialBalance(ledger, batch.hospital_id, ""),
    persistence: "memory",
  };
}

/** Rebuilds an overview snapshot from a SimLedger, matching Go Book.Overview. */
export function applySimLedger(base: HospitalOverview, ledger: SimLedger): HospitalOverview {
  const today = base.as_of;
  const knownIds = new Set(ledger.entities.map((e) => e.id));
  const extraIds = [...new Set(Object.keys(ledger.gl).map((k) => k.split("|")[0]))].filter((id) => !knownIds.has(id)).sort(asciiCmp);
  const allMeta: EntityMeta[] = [
    ...ledger.entities,
    ...extraIds.map((id): EntityMeta => ({ id, kind: "HOSPITAL", status: "LIVE" })),
  ];

  const entities: EntitySummary[] = [];
  const groupMix: Partial<Record<PayerType, number>> = {};
  const groupTieByPayer: Partial<Record<PayerType, { payer_type: PayerType; his_satang: number; gl_satang: number; diff_satang: number }>> = {};
  const groupTie: TieOutReport = {
    hospital_id: "GROUP",
    business_date: today,
    his_net_satang: 0,
    erp_gl_satang: 0,
    diff_satang: 0,
    tied: true,
    messages_posted: 0,
    duplicates_ignored: 0,
    messages_rejected: 0,
    by_payer: [],
  };
  let groupRevenue = 0;
  let groupExempt = 0;
  let groupVatable = 0;
  let groupOutputVat = 0;
  let groupReceivable = 0;
  let groupWip: WipSummary | undefined;

  for (const meta of allMeta) {
    const balance = Object.fromEntries(ledgerTrialBalance(ledger, meta.id, today).map((r) => [r.account, r.balance_satang]));
    const payer_mix: PayerAmount[] = [];
    let receivable_satang = 0;
    for (const p of PAYER_TYPES) {
      const v = balance[AR_ACCOUNT[p]] ?? 0;
      if (v !== 0) {
        payer_mix.push({ payer_type: p, amount_satang: v });
        receivable_satang += v;
        groupMix[p] = (groupMix[p] ?? 0) + v;
      }
    }
    const rawVat = balance[ACCT_OUTPUT_VAT] ?? 0;
    const output_vat_satang = rawVat === 0 ? 0 : -rawVat;
    const revLines: VatRevenue[] = [];
    for (const cls of REVENUE_CLASSES) {
      const amount = -(balance[REVENUE_ACCOUNT[cls]] ?? 0);
      if (amount > 0) revLines.push({ class: cls, amount_satang: amount });
    }
    const inputSeed = ledger.inputVat[meta.id] ?? {
      direct_vatable_input_vat_satang: 0,
      direct_exempt_input_vat_satang: 0,
      common_input_vat_satang: 0,
    };
    const mixed_vat = apportionVat({
      revenue: revLines,
      ...inputSeed,
      output_vat_satang: Math.max(output_vat_satang, 0),
    });

    let latestDay = "";
    for (const [k, st] of Object.entries(ledger.stats)) {
      const [h, d] = k.split("|");
      if (h === meta.id && st.posted > 0 && d > latestDay) latestDay = d;
    }
    const tie_out = ledgerTieOut(ledger, meta.id, latestDay || today);

    const summary: EntitySummary = {
      id: meta.id,
      ...(meta.name_en !== undefined ? { name_en: meta.name_en } : {}),
      ...(meta.name_th !== undefined ? { name_th: meta.name_th } : {}),
      kind: meta.kind,
      ...(meta.status !== undefined ? { status: meta.status } : {}),
      ...(meta.beds !== undefined ? { beds: meta.beds } : {}),
      ...(meta.simulated !== undefined ? { simulated: meta.simulated } : {}),
      revenue_satang: mixed_vat.total_revenue_satang,
      exempt_revenue_satang: mixed_vat.exempt_revenue_satang,
      vatable_revenue_satang: mixed_vat.vatable_revenue_satang,
      output_vat_satang,
      receivable_satang,
      payer_mix,
      tie_out,
      ...(meta.ipd_wip ? { ipd_wip: structuredClone(meta.ipd_wip) } : {}),
      mixed_vat,
    };
    entities.push(summary);

    groupRevenue += summary.revenue_satang;
    groupExempt += summary.exempt_revenue_satang;
    groupVatable += summary.vatable_revenue_satang;
    groupOutputVat += summary.output_vat_satang;
    groupReceivable += summary.receivable_satang;
    groupTie.his_net_satang += tie_out.his_net_satang;
    groupTie.erp_gl_satang += tie_out.erp_gl_satang;
    groupTie.diff_satang += tie_out.diff_satang;
    groupTie.messages_posted += tie_out.messages_posted;
    groupTie.duplicates_ignored += tie_out.duplicates_ignored;
    groupTie.messages_rejected += tie_out.messages_rejected;
    groupTie.tied = groupTie.tied && tie_out.tied;
    for (const p of tie_out.by_payer) {
      const slot = groupTieByPayer[p.payer_type] ?? (groupTieByPayer[p.payer_type] = { payer_type: p.payer_type, his_satang: 0, gl_satang: 0, diff_satang: 0 });
      slot.his_satang += p.his_satang;
      slot.gl_satang += p.gl_satang;
      slot.diff_satang += p.diff_satang;
    }
    if (summary.ipd_wip) {
      if (!groupWip) {
        groupWip = {
          period: summary.ipd_wip.period,
          encounters: 0,
          total_satang: 0,
          accrual_date: summary.ipd_wip.accrual_date,
          reversal_date: summary.ipd_wip.reversal_date,
        };
      }
      groupWip.encounters += summary.ipd_wip.encounters;
      groupWip.total_satang += summary.ipd_wip.total_satang;
    }
  }

  const consolidatedPayerMix: PayerAmount[] = [];
  for (const p of PAYER_TYPES) {
    if ((groupMix[p] ?? 0) !== 0) consolidatedPayerMix.push({ payer_type: p, amount_satang: groupMix[p] as number });
    const tie = groupTieByPayer[p];
    if (tie) groupTie.by_payer.push(tie);
  }

  return {
    ...structuredClone(base),
    entities,
    consolidated: {
      id: "GROUP",
      name_en: "Group consolidated",
      name_th: "งบรวมเครือ",
      kind: "GROUP",
      revenue_satang: groupRevenue,
      exempt_revenue_satang: groupExempt,
      vatable_revenue_satang: groupVatable,
      output_vat_satang: groupOutputVat,
      receivable_satang: groupReceivable,
      payer_mix: consolidatedPayerMix,
      tie_out: groupTie,
      ...(groupWip ? { ipd_wip: groupWip } : {}),
    },
  };
}

// ---- Doctor fee and withholding tax ---------------------------------------------------------

const BAHT = 100;
const PIT_BANDS: ReadonlyArray<readonly [number, number]> = [
  [150_000, 0],
  [300_000, 500],
  [500_000, 1000],
  [750_000, 1500],
  [1_000_000, 2000],
  [2_000_000, 2500],
  [5_000_000, 3000],
  [0, 3500],
];

const TAWI_ITEM: Record<IncomeType, string> = { "40(1)": "1", "40(2)": "2", "40(6)": "5" };

/** Annual progressive tax in satang on a net income in satang. */
export function progressiveTax(netSatang: Satang): Satang {
  let tax = 0;
  let floor = 0;
  for (const [ceilingBaht, bps] of PIT_BANDS) {
    const ceiling = ceilingBaht * BAHT;
    const top = ceiling !== 0 && netSatang > ceiling ? ceiling : netSatang;
    if (top > floor) {
      tax += mulDiv(top - floor, bps, BPS_DENOMINATOR);
    }
    floor = ceiling;
    if (ceiling === 0 || netSatang <= ceiling) break;
  }
  return tax;
}

/** Sec. 50(1) withholding for pooled 40(1)/40(2) pay across `periods` per year. */
export function employmentWht(regular: Satang, variable: Satang, periods = 12, allowance = PERSONAL_ALLOWANCE): Satang {
  const netOf = (income: number) => {
    const expense = mulDiv(income, 5000, BPS_DENOMINATOR);
    return Math.max(0, income - Math.min(expense, EMPLOY_EXPENSE_CAP) - allowance);
  };
  const base = progressiveTax(netOf(regular * periods));
  return Math.trunc(base / periods) + progressiveTax(netOf(regular * periods + variable)) - base;
}

function splitContract(c: DfContract): DfContractResult {
  const fixed = c.fixed_satang ?? 0;
  const guarantee = c.guarantee_min_satang ?? 0;
  const tiers = c.tiers ?? [];
  const lines = c.lines ?? [];
  if (!TAWI_ITEM[c.income_type]) throw new Error("hospital: the doctor-fee request is incomplete or out of range");
  checkAmount(fixed);
  checkAmount(guarantee);

  for (let i = 0; i < tiers.length; i++) {
    const t = tiers[i];
    const last = i === tiers.length - 1;
    if (
      !Number.isSafeInteger(t.doctor_bps) ||
      !Number.isSafeInteger(t.up_to_satang) ||
      t.doctor_bps < 0 ||
      t.doctor_bps > BPS_DENOMINATOR ||
      last !== (t.up_to_satang === 0) ||
      t.up_to_satang < 0 ||
      t.up_to_satang > MAX_SATANG ||
      (i > 0 && !last && t.up_to_satang <= tiers[i - 1].up_to_satang)
    ) {
      throw new Error("hospital: tiers need rising ceilings, rates of 0 to 10000 bps and an open last tier");
    }
  }
  if (lines.length > 0 && tiers.length === 0) {
    throw new Error("hospital: tiers need rising ceilings, rates of 0 to 10000 bps and an open last tier");
  }

  let revenue_satang = 0;
  let doctor_share_satang = 0;
  let accrued_satang = 0;
  let held_insurance_satang = 0;
  let payable_share_satang = 0;
  let tier = 0;

  for (const line of lines) {
    if (!PAYER_TYPES.includes(line.payer_type) || !REF_PATTERN.test(line.encounter_ref) || !Number.isSafeInteger(line.fee_satang) || line.fee_satang <= 0) {
      throw new Error("hospital: the doctor-fee request is incomplete or out of range");
    }
    const before = revenue_satang;
    revenue_satang = addSatang(before, line.fee_satang);
    let share = 0;
    let cum = before;
    let left = line.fee_satang;
    while (left > 0) {
      const ceiling = tiers[tier].up_to_satang;
      let take = left;
      if (ceiling !== 0 && cum + take > ceiling) take = ceiling - cum;
      if (take === 0) {
        tier++;
        continue;
      }
      const part = mulDiv(take, tiers[tier].doctor_bps, BPS_DENOMINATOR);
      share += part;
      cum += take;
      left -= take;
    }
    doctor_share_satang += share;
    if (line.collected) payable_share_satang += share;
    else if (line.payer_type === "SELF_PAY") accrued_satang += share;
    else held_insurance_satang += share;
  }

  const hospital_share_satang = revenue_satang - doctor_share_satang;
  const guarantee_top_up_satang = guarantee > doctor_share_satang ? guarantee - doctor_share_satang : 0;
  const payable_gross_satang = addSatang(addSatang(fixed, payable_share_satang), guarantee_top_up_satang);

  return {
    income_type: c.income_type,
    revenue_satang,
    doctor_share_satang,
    hospital_share_satang,
    accrued_satang,
    held_insurance_satang,
    payable_share_satang,
    guarantee_top_up_satang,
    fixed_satang: fixed,
    payable_gross_satang,
    wht_satang: 0,
    net_payable_satang: 0,
    wht_method: "FLAT_3_PERCENT",
    wht_form: "PND.3",
    deemed_expense_bps: 0,
    deemed_expense_cap_satang: 0,
  };
}

/** Exact port of Go hospital.CalculateDF. */
export function calculateDf(req: DfRequest): DfResult {
  if (!isValidPeriod(req.period)) throw new Error("hospital: period must be YYYY-MM");
  const periods = (req.periods_per_year ?? 0) || 12;
  if (!Number.isSafeInteger(periods) || periods < 1 || periods > 366 || req.doctors.length === 0 || req.doctors.length > MAX_DF_DOCTORS) {
    throw new Error("hospital: the doctor-fee request is incomplete or out of range");
  }

  const doctors: DfDoctorResult[] = [];
  const totalsMap = new Map<IncomeType, DfResult["totals"][number]>();
  const seenDoctor = new Set<string>();
  let lineBudget = MAX_DF_LINES;
  let volume = 0;

  for (let i = 0; i < req.doctors.length; i++) {
    const doc = req.doctors[i];
    const fail = (err: unknown): never => {
      throw new Error(`doctor ${i + 1}: ${(err as Error).message}`);
    };
    const payee: PayeeKind = (doc.payee_kind || "INDIVIDUAL") as PayeeKind;
    const rawAllow = doc.annual_allowance_satang ?? 0;
    try {
      if (
        !REF_PATTERN.test(doc.doctor_ref) ||
        seenDoctor.has(doc.doctor_ref) ||
        doc.contracts.length === 0 ||
        (payee !== "INDIVIDUAL" && payee !== "JURISTIC")
      ) {
        throw new Error("hospital: the doctor-fee request is incomplete or out of range");
      }
      checkAmount(rawAllow);
      seenDoctor.add(doc.doctor_ref);
      const allowance = rawAllow === 0 ? PERSONAL_ALLOWANCE : rawAllow;

      const contracts: DfContractResult[] = [];
      const seenType = new Set<IncomeType>();
      let regular = 0;
      let variable = 0;

      for (const c of doc.contracts) {
        lineBudget -= c.lines?.length ?? 0;
        if (lineBudget < 0 || seenType.has(c.income_type)) {
          throw new Error("hospital: the doctor-fee request is incomplete or out of range");
        }
        seenType.add(c.income_type);
        const cr = splitContract(c);
        for (const v of [cr.revenue_satang, cr.fixed_satang, c.guarantee_min_satang ?? 0]) {
          volume = addSatang(volume, v);
        }
        if (c.income_type === "40(6)") {
          cr.wht_method = "FLAT_3_PERCENT";
          cr.wht_form = payee === "JURISTIC" ? "PND.53" : "PND.3";
          cr.deemed_expense_bps = payee === "JURISTIC" ? 0 : 6000;
          cr.wht_satang = mulDiv(cr.payable_gross_satang, 300, BPS_DENOMINATOR);
        } else if (payee === "JURISTIC") {
          throw new Error("hospital: the doctor-fee request is incomplete or out of range");
        } else {
          cr.wht_method = "SEC_50_1_PROGRESSIVE";
          cr.wht_form = "PND.1";
          cr.deemed_expense_bps = 5000;
          cr.deemed_expense_cap_satang = EMPLOY_EXPENSE_CAP;
          regular += cr.fixed_satang;
          variable += cr.payable_gross_satang - cr.fixed_satang;
        }
        contracts.push(cr);
      }

      // Allocate pooled Sec. 50(1) tax across 40(1) and 40(2) contracts; last takes remainder.
      const totalEmpWht = employmentWht(regular, variable, periods, allowance);
      let pool = 0;
      let last = -1;
      for (let k = 0; k < contracts.length; k++) {
        if (contracts[k].wht_method === "SEC_50_1_PROGRESSIVE") {
          pool += contracts[k].payable_gross_satang;
          last = k;
        }
      }
      let left = totalEmpWht;
      for (let k = 0; k < contracts.length; k++) {
        if (contracts[k].wht_method !== "SEC_50_1_PROGRESSIVE" || k === last || pool === 0) continue;
        const part = mulDiv(totalEmpWht, contracts[k].payable_gross_satang, pool);
        contracts[k].wht_satang = part;
        left -= part;
      }
      if (last >= 0) contracts[last].wht_satang = left;

      let payable_gross_satang = 0;
      let wht_satang = 0;
      const tawiRows = [];
      for (const cr of contracts) {
        cr.net_payable_satang = cr.payable_gross_satang - cr.wht_satang;
        payable_gross_satang += cr.payable_gross_satang;
        wht_satang += cr.wht_satang;
        tawiRows.push({
          item: TAWI_ITEM[cr.income_type],
          income_type: cr.income_type,
          wht_form: cr.wht_form,
          income_satang: cr.payable_gross_satang,
          wht_satang: cr.wht_satang,
        });
        const t = totalsMap.get(cr.income_type) ?? {
          income_type: cr.income_type,
          contracts: 0,
          revenue_satang: 0,
          payable_gross_satang: 0,
          held_satang: 0,
          wht_satang: 0,
          net_payable_satang: 0,
        };
        t.contracts++;
        t.revenue_satang += cr.revenue_satang;
        t.payable_gross_satang += cr.payable_gross_satang;
        t.held_satang += cr.accrued_satang + cr.held_insurance_satang;
        t.wht_satang += cr.wht_satang;
        t.net_payable_satang += cr.net_payable_satang;
        totalsMap.set(cr.income_type, t);
      }

      doctors.push({
        doctor_ref: doc.doctor_ref,
        payee_kind: payee,
        contracts,
        payable_gross_satang,
        wht_satang,
        net_payable_satang: payable_gross_satang - wht_satang,
        tawi_50: {
          doctor_ref: doc.doctor_ref,
          period: req.period,
          rows: tawiRows,
          total_income_satang: payable_gross_satang,
          total_wht_satang: wht_satang,
        },
      });
    } catch (err) {
      fail(err);
    }
  }

  const totals: DfResult["totals"] = [];
  for (const t of ["40(1)", "40(2)", "40(6)"] as const) {
    const slot = totalsMap.get(t);
    if (slot) totals.push(slot);
  }
  return { period: req.period, doctors, totals };
}

// ---- Mixed VAT and the 90% rule -------------------------------------------------------------

export class VatInputOverflowError extends RangeError {
  constructor(readonly vatable: boolean, readonly exempt: boolean) {
    super("hospital: amount outside the safe satang range");
  }
}

// Check both totals before reporting overflow so the form can flag both inputs at once.
function vatInputTotal(direct: number, common: number): number | null {
  try {
    return addSatang(direct, common);
  } catch (error) {
    if (error instanceof RangeError) return null;
    throw error;
  }
}

/** Exact port of Go hospital.ApportionVAT. */
export function apportionVat(req: VatRequest): VatResult {
  checkAmount(req.direct_vatable_input_vat_satang);
  checkAmount(req.direct_exempt_input_vat_satang);
  checkAmount(req.common_input_vat_satang);
  checkAmount(req.output_vat_satang ?? 0);

  const byClass: Partial<Record<RevenueClass, number>> = {};
  for (const line of req.revenue) {
    if (!REVENUE_CLASSES.includes(line.class)) throw new Error("hospital: unknown revenue class");
    checkAmount(line.amount_satang);
    byClass[line.class] = addSatang(byClass[line.class] ?? 0, line.amount_satang);
  }

  const exempt_revenue_satang = byClass.MEDICAL ?? 0;
  let vatable_revenue_satang = 0;
  let output_vat_satang = 0;
  const vatable_revenue_by_class: VatRevenue[] = [];

  for (const cls of VATABLE_CLASSES) {
    const amount = byClass[cls] ?? 0;
    if (amount === 0) continue;
    const vat = mulDiv(amount, VAT_RATE_BPS, BPS_DENOMINATOR);
    vatable_revenue_satang += amount;
    output_vat_satang += vat;
    vatable_revenue_by_class.push({ class: cls, amount_satang: amount });
  }
  if (req.output_vat_satang && req.output_vat_satang !== 0) {
    output_vat_satang = req.output_vat_satang;
  }
  const total_revenue_satang = addSatang(exempt_revenue_satang, vatable_revenue_satang);

  let exempt_ratio_bps = 0;
  let vatable_ratio_bps = 0;
  let rule: VatRule = "APPORTIONED";
  let common_claimable_satang = 0;

  if (total_revenue_satang === 0) {
    if (req.common_input_vat_satang > 0) {
      throw new Error("hospital: common input VAT cannot be apportioned without revenue");
    }
  } else {
    exempt_ratio_bps = ratioBps(exempt_revenue_satang, total_revenue_satang);
    vatable_ratio_bps = ratioBps(vatable_revenue_satang, total_revenue_satang);
    const totalBig = BigInt(total_revenue_satang);
    if (!req.forgo_90_rule && BigInt(exempt_revenue_satang) * 10n >= totalBig * 9n) {
      rule = "EXEMPT_GE_90";
      common_claimable_satang = 0;
    } else if (!req.forgo_90_rule && BigInt(vatable_revenue_satang) * 10n >= totalBig * 9n) {
      rule = "VATABLE_GE_90";
      common_claimable_satang = req.common_input_vat_satang;
    } else {
      rule = "APPORTIONED";
      common_claimable_satang = mulDiv(req.common_input_vat_satang, vatable_revenue_satang, total_revenue_satang);
    }
  }

  const common_disallowed_satang = req.common_input_vat_satang - common_claimable_satang;
  const claimable_input_vat_satang = vatInputTotal(req.direct_vatable_input_vat_satang, common_claimable_satang);
  const cit_deductible_expense_satang = vatInputTotal(req.direct_exempt_input_vat_satang, common_disallowed_satang);
  if (claimable_input_vat_satang === null || cit_deductible_expense_satang === null) {
    throw new VatInputOverflowError(claimable_input_vat_satang === null, cit_deductible_expense_satang === null);
  }
  const pp30_net_vat_payable_satang = output_vat_satang - claimable_input_vat_satang;

  return {
    exempt_revenue_satang,
    vatable_revenue_satang,
    total_revenue_satang,
    exempt_ratio_bps,
    vatable_ratio_bps,
    rule,
    output_vat_satang,
    direct_vatable_input_vat_satang: req.direct_vatable_input_vat_satang,
    direct_exempt_input_vat_satang: req.direct_exempt_input_vat_satang,
    common_input_vat_satang: req.common_input_vat_satang,
    common_claimable_satang,
    common_disallowed_satang,
    claimable_input_vat_satang,
    cit_deductible_expense_satang,
    pp30_net_vat_payable_satang,
    vatable_revenue_by_class,
  };
}

// ---- Biomed CMMS (illustrative UI maintenance schedule, non-clinical) ----------------------

export interface BiomedAsset {
  entity_id: string;
  asset_tag: string;
  device: { th: string; en: string };
  cost_center: string;
  status: "IN_SERVICE" | "DOWN" | "COMMISSIONING";
  pm_due_date: string;
  calibration_due_date: string;
  open_work_orders: number;
  book_value_satang: Satang;
}

export type AssetAlert = "DOWN" | "PM_OVERDUE" | "CAL_OVERDUE" | "DUE_SOON" | "COMMISSIONING" | "OK";

export function assetAlert(asset: BiomedAsset, asOf: string): AssetAlert {
  const pm = daysBetween(asOf, asset.pm_due_date);
  const cal = daysBetween(asOf, asset.calibration_due_date);
  if (asset.status === "DOWN") return "DOWN";
  if (asset.status === "COMMISSIONING") return "COMMISSIONING";
  if (pm < 0) return "PM_OVERDUE";
  if (cal < 0) return "CAL_OVERDUE";
  return Math.min(pm, cal) <= 14 ? "DUE_SOON" : "OK";
}

export const assetTone = (a: AssetAlert): Tone => (a === "OK" ? "ok" : a === "DUE_SOON" ? "warn" : a === "COMMISSIONING" ? "info" : "crit");
