// Mobile invoice tabs. "Open" matches the receivables rollup: anything not draft, paid, cancelled or void.
export type InvoiceTab = "all" | "open" | "overdue" | "draft" | "paid";
export type InvoiceState = "open" | "overdue" | "draft" | "paid" | "void";

export const INVOICE_TABS: InvoiceTab[] = ["all", "open", "overdue", "draft", "paid"];

/** Today as YYYY-MM-DD in Bangkok, the business calendar the server uses. */
export function bangkokToday(now = new Date()): string {
  return new Intl.DateTimeFormat("en-CA", { timeZone: "Asia/Bangkok" }).format(now);
}

export function invoiceState(row: { status?: unknown; due_date?: unknown; outstanding_satang?: unknown }, today: string): InvoiceState {
  const status = String(row.status ?? "").toLowerCase();
  if (status === "draft") return "draft";
  if (status === "paid") return "paid";
  if (status === "cancelled" || status === "void") return "void";
  if (row.outstanding_satang !== undefined && row.outstanding_satang !== null && String(row.outstanding_satang).trim() !== "" && Number(row.outstanding_satang) <= 0) return "paid";
  const due = typeof row.due_date === "string" ? row.due_date.slice(0, 10) : "";
  return status === "overdue" || (due !== "" && due < today) ? "overdue" : "open";
}

/** Whether a row in a given state belongs on a tab; overdue invoices are still outstanding. */
export function onTab(tab: InvoiceTab, state: InvoiceState): boolean {
  if (tab === "all") return true;
  if (tab === "open") return state === "open" || state === "overdue";
  return tab === state;
}

export function tabCounts(states: InvoiceState[]): Record<InvoiceTab, number> {
  const counts = { all: 0, open: 0, overdue: 0, draft: 0, paid: 0 };
  for (const tab of INVOICE_TABS) counts[tab] = states.filter((s) => onTab(tab, s)).length;
  return counts;
}

/** Up to two initials from a customer name; Thai names give their first letter. */
export function initials(name: string): string {
  const words = name.trim().split(/\s+/).filter((w) => /[\p{L}\p{N}]/u.test(w));
  if (!words.length) return "?";
  const first = (w: string) => [...w.replace(/^[^\p{L}\p{N}]+/u, "")][0] ?? "";
  return (words.length > 1 && /^[A-Za-z0-9]/.test(words[0]) ? first(words[0]) + first(words[1]) : first(words[0])).toUpperCase();
}

/** Search by number, customer or amount (digits match the baht value with or without separators). */
export function matchesInvoice(row: { doc_no?: unknown; client_name?: unknown; net_satang?: unknown }, query: string): boolean {
  const q = query.trim().toLowerCase();
  if (!q) return true;
  if (String(row.doc_no ?? "").toLowerCase().includes(q) || String(row.client_name ?? "").toLowerCase().includes(q)) return true;
  const digits = q.replace(/[,\s฿]/g, "");
  if (!/^\d+(\.\d{1,2})?$/.test(digits)) return false;
  const satang = Number(row.net_satang);
  if (!Number.isSafeInteger(satang)) return false;
  const baht = `${Math.trunc(satang / 100)}.${String(Math.abs(satang % 100)).padStart(2, "0")}`;
  return baht.startsWith(digits);
}
