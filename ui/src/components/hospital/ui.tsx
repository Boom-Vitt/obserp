import type { ReactNode } from "react";
import type { PayerType } from "../../lib/hospitalApi";
import { useI18n } from "../../lib/i18n";
import { formatDateValue } from "../../lib/labels";
import type { Tone } from "./engine";
import type { Source } from "./source";

export interface Bilingual {
  th: string;
  en: string;
}

/** Local Thai/English copy. Route-level strings live in lib/i18n, which this track does not own. */
export function useTx() {
  const th = useI18n().locale === "th";
  return {
    th,
    tx: (thai: string, english: string) => (th ? thai : english),
    pick: (label: Bilingual) => (th ? label.th : label.en),
  };
}

export function entityName(e: { id: string; name_th?: string; name_en?: string }, th: boolean): string {
  return (th ? e.name_th || e.name_en : e.name_en || e.name_th) || e.id;
}

/** "2026-12-20" → "20 ธ.ค. 2569" / "20 Dec 2026"; "2026-11" → month and year only. */
export function fmtDate(iso: string, th: boolean): string {
  return formatDateValue(iso, th ? "th" : "en");
}

/**
 * Exact satang for display arithmetic: the parts' sum times `factor` in BigInt, so totals past 2^53 keep every satang.
 * null when any part is missing, fractional or outside the safe-integer range; a partial sum is never shown.
 */
export function sumSatang(parts: readonly unknown[], factor = 1): bigint | null {
  let total = 0n;
  for (const part of parts) {
    if (!Number.isSafeInteger(part)) return null;
    total += BigInt(part as number);
  }
  return total * BigInt(factor);
}

/**
 * Displayed baht: "฿1,234.50", negatives "฿(1.25)", by string slicing like fmtMinor. A missing or malformed
 * figure shows "—", never ฿0.00. Form values stay bare fmtMinor: parseBaht rejects "฿".
 */
export function fmtBaht(minor: number | bigint | null): string {
  const v = typeof minor === "bigint" ? minor : sumSatang([minor]);
  if (v === null) return "—";
  const digits = (v < 0n ? -v : v).toString().padStart(3, "0");
  const text = `${digits.slice(0, -2).replace(/\B(?=(\d{3})+$)/g, ",")}.${digits.slice(-2)}`;
  return `฿${v < 0n ? `(${text})` : text}`;
}

export const PAYER_LABEL: Record<PayerType, Bilingual> = {
  SELF_PAY: { th: "ชำระเอง", en: "Self-pay" },
  INSURER_GOP: { th: "ประกันสุขภาพ (GOP)", en: "Insurer (GOP)" },
  SSO: { th: "ประกันสังคม", en: "Social Security (SSO)" },
  NHSO_UCEP: { th: "สปสช. UCEP", en: "NHSO UCEP" },
  CSMBS: { th: "สวัสดิการข้าราชการ", en: "Civil servant benefit (CSMBS)" },
  CORPORATE: { th: "คู่สัญญาบริษัท", en: "Corporate contract" },
};

export function Status({ tone, children }: { tone: Tone; children: ReactNode }) {
  return <span className={`hx-status is-${tone}`}>{children}</span>;
}

/** Says who did the arithmetic: the Go server, or the browser demo engine. */
export function EngineNote({ source }: { source: Source }) {
  const { tx } = useTx();
  return (
    <p className="hx-note" data-source={source}>
      {source === "live"
        ? tx("คำนวณโดยเซิร์ฟเวอร์ของบริษัท ยอดเงินตรงทุกรายการ", "Computed by your company server, to the exact amount.")
        : tx("คำนวณจากข้อมูลตัวอย่างในเครื่องนี้ ยอดเงินตรงทุกรายการ", "Computed from sample data in this browser, to the exact amount.")}
    </p>
  );
}

export function BahtField({
  label,
  value,
  onChange,
  invalid,
}: {
  label: string;
  value: string;
  onChange: (next: string) => void;
  invalid: boolean;
}) {
  return (
    <label className="hx-field">
      {label}
      <input className="tabular-nums" inputMode="decimal" autoComplete="off" value={value} aria-invalid={invalid} onChange={(e) => onChange(e.target.value)} />
    </label>
  );
}
