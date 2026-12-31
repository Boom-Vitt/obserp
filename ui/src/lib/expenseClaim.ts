import { fetchJSON, HttpError } from "./api";
import { fileReviewMessage } from "./storageFilesApi";
import type { Locale } from "./i18n";
import { valueLabel } from "./labels";
import { workspaceFetch } from "./workspaceFetch";

/** Contract: "Deciding an expense" in docs/plans/workflow-engine-spec.md. */
const BASE = "/api/v2/finance/expenses/";

/** The same receipt on another claim. The claimant reads the numbers of their own claims only, an approver every number. */
export interface SeenBefore {
  seen: boolean; same_picture: boolean; numbers: string[]; can_remove_picture?: boolean;
  reversal_required?: boolean;
  review?: {
    date: string; amount_satang: number; numbers: string[]; reviewed: string;
    matches?: { id: string; claim_no: string; vendor: string | null; document_no: string | null }[];
  };
}
export interface ExpenseEvent {
  kind: string;
  by: string;
  at: string;
  note: string | null;
  /** {"total":[12000,15000],"picture":true}: what was and what is. */
  changes: Record<string, unknown> | null;
}
export interface ExpenseClaim {
  id: string;
  claim_no: string;
  claimant: string;
  /** In the claimant's own words; a line's category is the cost category. */
  category: string | null;
  vendor: string | null;
  document_no: string | null;
  has_picture: boolean;
  /** Who has it while it waits, else "". */
  approver: string;
  status: string;
  total_satang: number;
  submitted_at: string | null;
  lines: { spent_on: string; category: string | null; description: string | null; amount_satang: number }[];
  can_decide: boolean;
  can_submit: boolean;
  can_edit: boolean;
  note: string | null;
  seen_before: SeenBefore;
  /** Newest first. */
  history: ExpenseEvent[];
}

const text = (v: unknown) => typeof v === "string";
const textOrNull = (v: unknown) => v === null || text(v);
const satang = (v: unknown) => Number.isSafeInteger(v);

function readSeen(value: unknown): SeenBefore {
  const s = value as SeenBefore | null;
  if (typeof s?.seen !== "boolean" || typeof s.same_picture !== "boolean" || !Array.isArray(s.numbers) || !s.numbers.every(text) ||
      (s.reversal_required !== undefined && typeof s.reversal_required !== "boolean") ||
      (s.can_remove_picture !== undefined && typeof s.can_remove_picture !== "boolean")) throw new Error("Invalid repeat check reply");
  const r = s.review;
  if (r === undefined) return s;
  if (!r || !text(r.date) || !satang(r.amount_satang) || r.amount_satang <= 0 || !Array.isArray(r.numbers) || !r.numbers.length ||
      !r.numbers.every(n => text(n) && n.trim()) || new Set(r.numbers).size !== r.numbers.length ||
      !text(r.reviewed) || !/^[0-9a-f]{64}$/.test(r.reviewed)) throw new Error("Invalid expense review");
  const { matches } = r;
  if (matches !== undefined && (!Array.isArray(matches) || matches.length !== r.numbers.length ||
      !matches.every((m, i) => m && text(m.id) && m.id.trim() && m.claim_no === r.numbers[i] && textOrNull(m.vendor) && textOrNull(m.document_no)) ||
      new Set(matches.map(m => m.id)).size !== matches.length)) throw new Error("Invalid expense matches");
  return s;
}

/** An amount or a right that does not read cleanly refuses the whole claim: nobody approves a half-read one. */
function readClaim(value: unknown, id: string): ExpenseClaim {
  const c = value as ExpenseClaim | null;
  if (!c || typeof c !== "object" || c.id !== id || ![c.claim_no, c.claimant, c.approver, c.status].every(text) || !satang(c.total_satang) ||
      ![c.submitted_at, c.note, c.category, c.vendor, c.document_no].every(textOrNull) || ![c.can_decide, c.can_submit, c.can_edit, c.has_picture].every((v) => typeof v === "boolean") ||
      !Array.isArray(c.history) || !c.history.every((e) => e && text(e.kind) && text(e.by) && text(e.at) && textOrNull(e.note)) ||
      !Array.isArray(c.lines) || !c.lines.every((l) => l && text(l.spent_on) && textOrNull(l.category) && textOrNull(l.description) && satang(l.amount_satang))) {
    throw new Error("Invalid expense claim reply");
  }
  const { review, reversal_required } = readSeen(c.seen_before);
  const draftOrReturned = c.status === "draft" || c.status === "rejected";
  if ((c.can_decide && c.status !== "submitted") || (c.can_edit && (!c.can_submit || c.lines.length !== 1)) ||
      (c.can_submit && !draftOrReturned) || (reversal_required && (!draftOrReturned || c.can_submit))) {
    throw new Error("Invalid expense claim permissions");
  }
  if (review && (!c.can_submit || review.numbers.includes(c.claim_no) || review.matches?.some(m => m.id === c.id) ||
      review.amount_satang !== c.total_satang || review.date !== c.lines.map(l => l.spent_on).sort()[0])) {
    throw new Error("Mismatched expense review");
  }
  return c;
}

async function post<T extends { id: string }>(path: string, body: T, expectedStatus?: string) {
  const claim = readClaim(await fetchJSON(BASE + path, { method: "POST", body: JSON.stringify(body) }), body.id);
  if (expectedStatus && claim.status !== expectedStatus) throw new Error("Unconfirmed expense status");
  return claim;
}

export const fetchExpenseClaim = async (id: string, signal?: AbortSignal) =>
  readClaim(await fetchJSON(`${BASE}claim?id=${encodeURIComponent(id)}`, { signal }), id);
/** submittedAt names the sending the approver read; one sent again since is refused, not decided unseen. */
export const decideExpenseClaim = (id: string, decision: "approve" | "return", note: string, submittedAt: string) =>
  post("decide", { id, decision, note, submitted_at: submittedAt }, decision === "approve" ? "approved" : "rejected");
/** Repeating this for a claim that is already submitted is a success, so a retry is safe. */
export const submitExpenseClaim = (id: string, reviewed?: string) => post("submit", { id, reviewed }, "submitted");

/** Corrects a draft or returned claim; it keeps its number. Without a scan_id the picture stays. */
export const editExpenseClaim = (id: string, body: ReturnType<typeof ocrExpenseBody>) => post("edit", { id, ...body });

/** A decision may predate the history or fall outside the latest 100 events. */
export const canRemovePicture = (c: ExpenseClaim) =>
  c.has_picture && c.can_edit && c.status === "draft" && c.seen_before.can_remove_picture === true;
export const removeExpensePicture = (id: string) => post("picture/remove", { id });

/** Asked before a claim is saved, so the sender can look first. */
export const fetchSeenBefore = async (r: { vendor: string; claimNo: string; spentOn: string; totalSatang: number; pictureSha256?: string }) =>
  readSeen(await fetchJSON(BASE + "seen", { method: "POST", body: JSON.stringify(
    { vendor: r.vendor.trim(), claim_no: r.claimNo.trim(), spent_on: r.spentOn, total_satang: r.totalSatang, picture_sha256: r.pictureSha256 ?? "" }) }));

/** The receipt's picture, for whoever may open the claim. */
export async function fetchExpensePicture(id: string, signal?: AbortSignal): Promise<Blob> {
  const res = await workspaceFetch(`${BASE}picture?id=${encodeURIComponent(id)}`, { credentials: "same-origin", signal });
  if (!res.ok || !res.headers.get("content-type")?.startsWith("image/")) throw new Error("No picture");
  return res.blob();
}

export interface WaitingExpense { id: string; claim_no: string; category: string | null; claimant: string; approver: string; submitted_at: string }
/** The claims this person may see that wait for a decision, oldest first. */
export async function fetchWaitingExpenses(signal?: AbortSignal) {
  const w = await fetchJSON<{ items: WaitingExpense[]; more: boolean }>(`${BASE}waiting`, { signal });
  if (!Array.isArray(w?.items) || !w.items.every((i) => [i?.id, i?.claim_no, i?.claimant, i?.approver, i?.submitted_at].every(text))) throw new Error("Invalid waiting reply");
  return w;
}

/** A returned claim is not a refusal: it is waiting for its owner to fix it. */
export const expenseStatusLabel = (status: unknown, locale: Locale) =>
  String(status ?? "").toLowerCase() === "rejected" ? (locale === "th" ? "ส่งกลับให้แก้ไข" : "Returned to fix") : valueLabel(status, locale);

/** POST body for /api/v2/finance/expenses (and its edit) from a reviewed receipt. */
export function ocrExpenseBody(r: {
  claimNo: string;
  category: string;
  vendor?: string;
  scanId: string;
  spentOn: string;
  totalSatang: number;
  // Only answer the scan's field checks; the server re-checks corrected values and ignores them on a clean scan.
  taxId?: string;
  subtotalSatang?: number | null;
  vatSatang?: number | null;
  confirmedFlags?: string[];
  /** The scanned picture as a data URL: the very one the scan read, or the server refuses it. */
  picture?: string;
}) {
  const receipt: Record<string, unknown> = { scan_id: r.scanId, spent_on: r.spentOn, total_satang: r.totalSatang };
  if (r.picture) receipt.picture = r.picture;
  if (r.taxId?.trim()) receipt.tax_id = r.taxId.trim();
  if (r.subtotalSatang != null) receipt.subtotal_satang = r.subtotalSatang;
  if (r.vatSatang != null) receipt.vat_satang = r.vatSatang;
  // Each confirmation names the value this body sends ("" when left out), so the server checks a field edited after it was confirmed.
  const sent: Record<string, unknown> = { date: r.spentOn, taxId: receipt.tax_id, subtotalSatang: receipt.subtotal_satang, vatSatang: receipt.vat_satang, totalSatang: r.totalSatang };
  if (r.confirmedFlags?.length) receipt.confirmed_flags = Object.fromEntries(r.confirmedFlags.map((key) => [key, sent[key] == null ? "" : String(sent[key])]));
  return { claim_no: r.claimNo, category: r.category.trim(), ...(r.vendor?.trim() && { vendor: r.vendor.trim() }), reviewed_receipt: receipt };
}

/**
 * What a scanned receipt does not say believably: its total, its date, or both. Such a scan is never shown as a success;
 * a new photo is offered first. A date in the future or over two years back is a misread far more often than a receipt.
 */
export function unreadParts(fields: { date?: string | null; totalSatang?: number | null } | null | undefined, now = new Date()): ("total" | "date")[] {
  const day = fields?.date ?? "";
  const today = new Date(now.getTime() + 7 * 3_600_000).toISOString().slice(0, 10); // Bangkok
  const oldest = `${Number(today.slice(0, 4)) - 2}${today.slice(4)}`;
  const total = fields?.totalSatang;
  return [
    ...(Number.isSafeInteger(total) && total! >= 100 && total! <= 1_000_000_000 ? [] : ["total" as const]),
    ...(/^\d{4}-\d\d-\d\d$/.test(day) && day <= today && day >= oldest ? [] : ["date" as const]),
  ];
}

/** Says plainly which of the total and the date could not be read. */
export function unreadText(parts: ("total" | "date")[], th: boolean): string {
  const what = parts.map((p) => (p === "total" ? (th ? "ยอดรวม" : "the total") : (th ? "วันที่" : "the date"))).join(th ? "และ" : " and ");
  return th ? `อ่าน${what}ไม่ได้ ถ่ายรูปใหม่ให้ชัดและเห็นทั้งใบ หรือกรอกเอง` : `Could not read ${what}. Take a new, sharp photo of the whole receipt, or type it in.`;
}

/** Who would decide a claim this person sends now; without one, `ask` names who can set it. */
export async function fetchExpenseApprover(signal?: AbortSignal) {
  const a = await fetchJSON<{ assigned: boolean; name: string | null; ask?: string[] }>(`${BASE}approver`, { signal });
  if (typeof a?.assigned !== "boolean" || !textOrNull(a.name) || (a.ask && !a.ask.every(text))) throw new Error("Invalid expense approver reply");
  return a;
}

const ERRORS: Record<string, [th: string, en: string]> = {
  expense_receipt_exists: ["ผู้ขายและเลขที่ใบเสร็จตรงกับใบเบิกเดิมในวันและยอดเดียวกัน ยังไม่ได้ส่งซ้ำ ตรวจใบเดิมในคำขอของฉัน", "The seller and receipt number match an existing claim for this date and amount. Nothing was resubmitted. Check My requests."],
  expense_reversal_required: ["รอฝ่ายบัญชีกลับรายการเดิม แล้วกดอัปเดตสถานะก่อนแก้ไขหรือส่งใบเบิกอีกครั้ง", "Wait for Finance to reverse the original posting, then refresh the status before editing or resending this claim."],
  expense_review_required: ["ยังไม่ได้ส่ง เปิดใบเบิกเพื่อตรวจรายการวันเดียวกันที่ยอดเท่ากันก่อนส่งอีกครั้ง", "Open the claim and check your other receipts for the same date and total before sending again."],
  expense_not_yours: ["คุณไม่มีสิทธิ์ทำรายการนี้กับใบเบิกนี้", "You cannot do this with this claim."],
  expense_not_found: ["ไม่พบใบเบิกที่คุณเปิดได้", "No claim that you can open was found."],
  expense_already_decided: ["ใบเบิกนี้ตัดสินไปแล้ว", "This claim was already decided."],
  expense_changed: ["ใบเบิกนี้ถูกส่งใหม่หลังจากคุณเปิดหน้านี้ ตรวจข้อมูลล่าสุดก่อนตัดสิน", "This claim was sent again after you opened it. Check the latest version before you decide."],
  invalid_note: ["เขียนสิ่งที่ต้องแก้ ไม่เกิน 2,000 ตัวอักษร", "Write what needs fixing, up to 2,000 characters."],
  no_manager: ["ยังไม่มีการกำหนดหัวหน้าของคุณ จึงยังส่งไม่ได้", "Your manager is not set yet, so it cannot be sent."],
  expense_not_editable: ["แก้ใบเบิกนี้ไม่ได้แล้ว เพราะรออนุมัติหรือตัดสินไปแล้ว", "This claim can no longer be changed: it is waiting or was decided."],
  picture_not_scanned: ["รูปนี้ยังไม่ผ่านการสแกน ถ่ายหรือเลือกรูปใหม่", "This picture was not scanned. Take or choose it again."],
  choose_operating_site: ["เลือกสาขาที่ทำงานก่อน แล้วส่งอีกครั้ง ยังไม่มีการบันทึก", "Choose the branch you work at, then send again. Nothing was saved."],
  not_saved: ["ส่งไม่สำเร็จ ยังไม่มีการบันทึก ลองอีกครั้งหรือแจ้งผู้ดูแลระบบ", "Not sent and nothing was saved. Try again or tell your administrator."],
  no_lines: ["ใบเบิกนี้ยังไม่มีรายการค่าใช้จ่าย", "This claim has no expense lines yet."],
};

/** The sentence for a refusal this page knows, or null. */
export function knownExpenseError(error: unknown, th: boolean): string | null {
  const code = (error as { code?: unknown } | null)?.code;
  const review = fileReviewMessage(code, th);
  if (review) return review;
  return typeof code === "string" && Object.hasOwn(ERRORS, code) ? ERRORS[code][th ? 0 : 1] : null;
}

/** One short sentence for a failed claim call. The server's own text is never shown. */
export function expenseErrorText(error: unknown, th: boolean): string {
  const at = th ? 0 : 1;
  const known = knownExpenseError(error, th);
  if (known) return known;
  if (error instanceof HttpError) {
    if (error.status === 401) return th ? "หมดเวลาเข้าสู่ระบบ เข้าสู่ระบบอีกครั้ง" : "Your sign-in has ended. Sign in again.";
    if (error.status === 403) return ERRORS.expense_not_yours[at];
  }
  return th ? "ยังไม่ได้รับการยืนยันจากเซิร์ฟเวอร์ ลองอีกครั้ง" : "The server has not confirmed this. Try again.";
}
