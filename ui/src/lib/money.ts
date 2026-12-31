// Executive money display: whole baht with th-TH thousands separators, e.g. ฿1,920,450.
const WHOLE_BAHT = new Intl.NumberFormat("th-TH", { style: "currency", currency: "THB", maximumFractionDigits: 0, minimumFractionDigits: 0 });
const GROUPED = new Intl.NumberFormat("th-TH");

/** Integer satang → nearest whole baht, half away from zero. */
export function roundToWholeBaht(satang: number): number {
  const safe = Number.isFinite(satang) ? Math.trunc(satang) : 0;
  return Math.sign(safe) * Math.round(Math.abs(safe) / 100);
}

/** Integer satang → "฿1,920,450" (rounded to the nearest baht, half away from zero). */
export function formatBahtWhole(satang: number): string {
  return WHOLE_BAHT.format(roundToWholeBaht(satang));
}

/** A kernel baht string such as "1920450.00" or "-12.5" → integer satang, or null when it is not a plain amount. */
export function bahtStringToSatang(value: string | undefined | null): number | null {
  const m = /^\s*(-?)(\d+)(?:\.(\d{1,2}))?\s*$/.exec(value ?? "");
  if (!m) return null;
  const satang = Number(m[2]) * 100 + Number((m[3] ?? "").padEnd(2, "0"));
  if (!Number.isSafeInteger(satang)) return null;
  return m[1] && satang !== 0 ? -satang : satang;
}

/**
 * What a person types in a baht field ("1,250.50", "฿100000", "0.5") → integer satang for the API, or null
 * when it is not a non-negative amount with at most two decimals. Forms take baht; the API keeps satang.
 */
export function parseBahtInput(raw: string): number | null {
  const plain = raw.replace(/[,\s฿]/g, "");
  if (!/^\d+(\.\d{1,2})?$/.test(plain)) return null;
  return bahtStringToSatang(plain);
}

/** Sales forms must validate grouping before stripping the optional baht sign and commas. */
export function parseSalesBahtInput(raw: string): number | null {
  const text = raw.trim();
  if (!/^฿?(?:\d+|\d{1,3}(?:,\d{3})+)(?:\.\d{1,2})?$/.test(text)) return null;
  return parseBahtInput(text);
}

/** Adds thousands separators to ฿ amounts written without them in AI answers ("฿1920450.00" → "฿1,920,450.00"). */
export function groupBahtInText(text: string): string {
  return text.replace(/฿\s?(\d{4,})(?![\d,])(\.\d+)?/g, (_, whole: string, dec = "") => `฿${GROUPED.format(Number(whole))}${dec}`);
}

/** Integer satang → "฿2,500.00" (exact, no float math), e.g. for document lines. */
export function formatSatangTHB(satang: number): string {
  const safe = Number.isSafeInteger(satang) ? satang : Math.trunc(Number(satang) || 0);
  const sign = safe < 0 ? "-" : "";
  const abs = Math.abs(safe);
  const whole = Math.floor(abs / 100).toLocaleString("en-US");
  const dec = String(abs % 100).padStart(2, "0");
  return `${sign}฿${whole}.${dec}`;
}
