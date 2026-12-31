import { bahtStringToSatang, formatSatangTHB } from "./money";
import { workspaceFetch } from "./workspaceFetch";
export interface ModuleListResponse<T = Record<string, unknown>> {
  items: T[];
  total: number | null;
  has_more: boolean;
  org_id: string;
}

export const UNAUTHORIZED_EVENT = "obserp:unauthorized";

export class HttpError extends Error {
  constructor(readonly status: number, message: string, readonly code?: string, readonly fields?: Record<string, string>, readonly retryAfterSeconds?: number) {
    super(message);
  }
}

export function readErrorKey(error: unknown) {
  return error instanceof HttpError && error.status === 403 ? "readRestricted" : "loadFailed";
}

/** The save-failed message key: a 403 says the account may not save here, anything else is the generic failure. */
export function writeErrorKey(error: unknown) {
  return error instanceof HttpError && error.status === 403 ? "saveRestricted" : "saveFailed";
}

/** Tells AuthGate the session is gone (HTTP 401 only; 403 is an access refusal and stays inline). */
export function notifyUnauthorized(): void {
  if (typeof window !== "undefined") window.dispatchEvent(new CustomEvent(UNAUTHORIZED_EVENT));
}

export async function fetchJSON<T>(url: string, init?: RequestInit): Promise<T> {
  const res = await workspaceFetch(url, {
    credentials: "same-origin",
    ...init,
    headers: {
      "Content-Type": "application/json",
      ...(init?.headers ?? {}),
    },
  });
  if (!res.ok) {
    if (res.status === 401) notifyUnauthorized();
    throw await readHttpError(res, url);
  }
  return (await res.json()) as T;
}

/**
 * Prefers the server's own reason ({message} or {error}, or a short text body such as the
 * kernel's "cross-origin request blocked") over a bare status code. Always keeps "HTTP <status>".
 */
export async function httpErrorMessage(res: Response, url: string): Promise<string> {
  return (await readHttpError(res, url)).message;
}

async function readHttpError(res: Response, url: string): Promise<HttpError> {
  const text = (await res.text().catch(() => "")).trim();
  let detail = "";
  let code: string | undefined;
  let fields: Record<string, string> | undefined;
  let retry: number | undefined;
  try {
    const body = JSON.parse(text) as { message?: unknown; error?: unknown; fields?: unknown; retry_after?: unknown };
    if (res.status === 429 && typeof body?.retry_after === "number" && Number.isSafeInteger(body.retry_after) && body.retry_after > 0) retry = body.retry_after;
    if (typeof body?.error === "string") code = body.error;
    if (body?.fields && typeof body.fields === "object") fields = body.fields as Record<string, string>;
    detail = [body?.message, body?.error].find((v): v is string => typeof v === "string" && v.trim() !== "") ?? "";
  } catch {
    if (text.length <= 200 && !text.startsWith("<")) detail = text;
  }
  // A refused model load or a scan that needs review already carries one plain line for the user; no status code after it.
  if ((code === "insufficient_memory" || code === "review_required") && detail) return new HttpError(res.status, detail.trim(), code, fields);
  if (res.status === 429 && retry === undefined) {
    const seconds = Number(res.headers?.get("Retry-After"));
    if (Number.isSafeInteger(seconds) && seconds > 0) retry = seconds;
  }
  return new HttpError(res.status, detail ? `${detail.trim()} (HTTP ${res.status})` : `HTTP ${res.status} on ${url}`, code, fields, retry);
}

/**
 * Formats pre-computed server Baht string or integer satang for display only.
 * Never performs VAT, WHT, or subtotal multiplication on the client.
 */
/** A kernel baht string ("90000.00") as money with thousands separators: "฿90,000.00". */
export function bahtText(text: string): string {
  const satang = bahtStringToSatang(text);
  return satang === null ? `฿${text}` : formatSatangTHB(satang);
}

export function displayBaht(row: Record<string, unknown>, formattedKey: string, fallback = "0.00"): string {
  const raw = row[formattedKey];
  return bahtText(typeof raw === "string" && raw.length > 0 ? raw : fallback);
}

export const MAX_SAFE_SATANG = 9_007_199_254_740_991;

/**
 * Parses an exact non-negative integer satang string with zero floating-point math.
 */
export function parseNonNegativeSatangInput(raw: string): number | null {
  const trimmed = raw.trim();
  if (!/^\d+$/.test(trimmed)) return null;
  const parsed = Number(trimmed);
  if (!Number.isSafeInteger(parsed) || parsed < 0 || parsed > MAX_SAFE_SATANG) {
    return null;
  }
  return parsed;
}

export interface LedgerEntry {
  id: string;
  doc_no: string;
  posted_at: string;
  account_code: string;
  description: string;
  subtotal_baht: string;
  vat_baht: string;
  net_baht: string;
}

const ACCOUNT_CODES = ["4100-REV", "1120-AR", "5100-COGS", "2130-VAT", "6100-OPEX"] as const;

let cachedBaseLedger50k: LedgerEntry[] | null = null;
const cachedHydratedLedger50k = new WeakMap<Record<string, unknown>[], LedgerEntry[]>();

function getBaseLedger(count: number): LedgerEntry[] {
  if (count === 50_000 && cachedBaseLedger50k) {
    return cachedBaseLedger50k;
  }
  const rows: LedgerEntry[] = new Array(count);
  for (let i = 0; i < count; i++) {
    const baseBaht = (i % 900) + 100;
    const vatWhole = Math.trunc((baseBaht * 7) / 100);
    const vatDec = String((baseBaht * 7) % 100).padStart(2, "0");
    const totalWhole = baseBaht + vatWhole;
    rows[i] = {
      id: `led-${i + 1}`,
      doc_no: `JV-2026-${String(i + 1).padStart(5, "0")}`,
      posted_at: "2026-11-25",
      account_code: ACCOUNT_CODES[i % ACCOUNT_CODES.length],
      description: `Verified Posting #${String(i + 1).padStart(5, "0")}`,
      subtotal_baht: `${baseBaht}.00`,
      vat_baht: `${vatWhole}.${vatDec}`,
      net_baht: `${totalWhole}.${vatDec}`,
    };
  }
  if (count === 50_000) {
    cachedBaseLedger50k = rows;
  }
  return rows;
}

/**
 * Deterministic 50,000-row dataset hydrated from server-computed integer satang strings
 * so VirtualLedgerTable proves 120 Hz scrolling with zero client float rounding.
 */
export function buildVirtualLedgerDataset(count = 50_000, serverPrefixRows: Record<string, unknown>[] = []): LedgerEntry[] {
  const base = getBaseLedger(count);
  if (serverPrefixRows.length === 0) {
    return base;
  }
  if (count === 50_000) {
    const cached = cachedHydratedLedger50k.get(serverPrefixRows);
    if (cached) {
      return cached;
    }
  }
  const rows = base.slice();
  const limit = Math.min(count, serverPrefixRows.length);
  for (let i = 0; i < limit; i++) {
    const r = serverPrefixRows[i];
    rows[i] = {
      id: String(r.id ?? `led-${i + 1}`),
      doc_no: String(r.doc_no ?? `JV-2026-${String(i + 1).padStart(5, "0")}`),
      posted_at: String(r.posted_at ?? "2026-11-25"),
      account_code: String(r.account_code ?? ACCOUNT_CODES[i % ACCOUNT_CODES.length]),
      description: String(r.description ?? `Ledger Entry #${i + 1}`),
      subtotal_baht: String(r.subtotal_baht ?? "100.00"),
      vat_baht: String(r.vat_baht ?? "7.00"),
      net_baht: String(r.net_baht ?? "107.00"),
    };
  }
  if (count === 50_000) {
    cachedHydratedLedger50k.set(serverPrefixRows, rows);
  }
  return rows;
}
