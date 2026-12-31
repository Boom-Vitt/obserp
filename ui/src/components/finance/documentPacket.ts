export type FormKind = "quote" | "invoice" | "tax" | "receipt";
type Party = { name: string; address?: string; branch_code?: string; tax_id?: string };
interface Line {
  description: string; quantity: string; unit?: string; unit_price_satang: number;
  amount_satang: number; tax_rate_bps: number;
}
export interface DocumentPacket {
  kind: FormKind; id: string; org_id: string; number: string; status: string;
  issue_date: string; due_date?: string; valid_until?: string;
  seller: Party; buyer: Party; lines: Line[];
  prices_include_vat: boolean; subtotal_satang: number; discount_satang: number;
  vat_satang: number; total_satang: number; wht_satang: number; net_satang: number;
  vat_by_rate: { rateBps: number; baseSatang: number; vatSatang: number }[];
  payment_id?: string; paid_on?: string; paid_satang?: number; payment_method?: string;
}
type RecordData = Record<string, unknown>;
function check(value: unknown): asserts value {
  if (!value) throw new Error("Invalid document evidence");
}
function record(value: unknown): RecordData {
  check(value && typeof value === "object" && !Array.isArray(value));
  return value as RecordData;
}
function amount(value: unknown) {
  const n = typeof value === "string" && /^\d+$/.test(value) ? Number(value) : value;
  check(typeof n === "number" && Number.isSafeInteger(n) && n >= 0);
  return n;
}
function text(value: unknown) {
  check(typeof value === "string" && value.trim());
  return value.trim();
}
function date(value: unknown) {
  const s = text(value);
  check(/^\d{4}-\d{2}-\d{2}$/.test(s) && new Date(s).toISOString().slice(0, 10) === s);
  return s;
}
function party(value: unknown): Party {
  const p = record(value);
  const optional = (v: unknown) => v == null || v === "" ? undefined : text(v);
  return { name: optional(p.name) ?? "", address: optional(p.address), branch_code: optional(p.branch_code), tax_id: optional(p.tax_id) };
}

// Validate only display fields. Source rates and discounts remain authoritative.
export function documentPacket(value: unknown, kind: FormKind, id: string, org: string): DocumentPacket {
  const raw = record(value);
  check(id && org && raw.id === id && raw.kind === kind && raw.org_id === org);
  const seller = party(raw.seller), buyer = party(raw.buyer);
  const status = text(raw.status);
  const number = status==="draft" && typeof raw.number==="string" && /^DRAFT-(?:QUO-)?[a-f0-9]{8}-(?:[a-f0-9]{4}-){3}[a-f0-9]{12}$/i.test(raw.number)
    ? "ยังไม่ออกเลขเอกสาร" : text(raw.number);
  check(!/[a-f0-9]{8}-(?:[a-f0-9]{4}-){3}[a-f0-9]{12}/i.test(number));
  check(typeof raw.prices_include_vat === "boolean" && Array.isArray(raw.lines) && raw.lines.length && raw.lines.length <= 500);
  const lines = raw.lines.map(value => {
    const l = record(value), quantity = String(l.quantity);
    check((typeof l.quantity === "string" || typeof l.quantity === "number") && /^\d{1,9}(?:\.\d{1,3})?$/.test(quantity) && Number(quantity)>0);
    const [whole, fraction = ""] = quantity.split(".");
    const units = BigInt(whole + fraction.padEnd(3, "0"));
    const price = amount(l.unit_price_satang), sum = amount(l.amount_satang), tax = amount(l.tax_rate_bps);
    check(tax <= 10000 && (units*BigInt(price)+500n)/1000n === BigInt(sum));
    return { description: text(l.description), quantity, unit: l.unit ? text(l.unit) : undefined, unit_price_satang: price, amount_satang: sum, tax_rate_bps: tax };
  });
  const subtotal = amount(raw.subtotal_satang), discount = amount(raw.discount_satang), vat = amount(raw.vat_satang);
  const total = amount(raw.total_satang), net = amount(raw.net_satang);
  const wht = kind === "quote" ? 0 : amount(raw.wht_satang);
  check(total > 0 && discount <= subtotal && lines.reduce((a,l)=>a + l.amount_satang,0) === subtotal &&
    total - vat >= 0 && subtotal - discount === total - (raw.prices_include_vat ? 0 : vat) && total - wht === net);
  check(Array.isArray(raw.vat_by_rate) && raw.vat_by_rate.length);
  const rates = raw.vat_by_rate.map(value => {
    const r=record(value);
    return {rateBps:amount(r.rateBps),baseSatang:amount(r.baseSatang),vatSatang:amount(r.vatSatang)};
  });
  const seen = new Set(lines.map(l=>l.tax_rate_bps));
  check(rates.every(r=>seen.delete(r.rateBps)) && !seen.size &&
    rates.reduce((a,r)=>a+r.baseSatang,0) === total-vat && rates.reduce((a,r)=>a+r.vatSatang,0) === vat);
  if(kind==="tax" || kind==="receipt") check(!["draft","void","cancelled","replaced"].includes(status));
  if(kind==="receipt") check(amount(raw.paid_satang) === net && net>0 && text(raw.payment_id));
  return { kind, id, org_id: org, number, status, seller, buyer, lines,
    issue_date: date(raw.issue_date), due_date: raw.due_date ? date(raw.due_date) : undefined,
    valid_until: raw.valid_until ? date(raw.valid_until) : undefined,
    prices_include_vat:raw.prices_include_vat, subtotal_satang:subtotal, discount_satang:discount,
    vat_satang:vat, total_satang:total, wht_satang:wht, net_satang:net, vat_by_rate:rates,
    ...(kind==="receipt" && { payment_id: text(raw.payment_id), paid_on: date(raw.paid_on), paid_satang: net, payment_method: text(raw.payment_method) }) };
}

export function missingEvidence(p: DocumentPacket): string[] {
  const missing: string[] = [];
  if (!p.seller.name) missing.push("ชื่อผู้ขาย");
  if (!p.buyer.name) missing.push("ชื่อผู้ซื้อ");
  if (p.kind !== "tax") return missing;
  for (const [label, person] of [["ผู้ขาย",p.seller],["ผู้ซื้อ",p.buyer]] as const) {
    if(!person.address) missing.push("ที่อยู่"+label);
    if(!/^\d{13}$/.test(person.tax_id ?? "")) missing.push("เลขประจำตัวผู้เสียภาษี"+label);
    if(!/^\d{5}$/.test(person.branch_code ?? "")) missing.push("สำนักงานหรือสาขา"+label);
  }
  if (p.lines.some(l=>l.description==="Invoice subtotal")) missing.push("รายละเอียดสินค้าและบริการ");
  return missing;
}
