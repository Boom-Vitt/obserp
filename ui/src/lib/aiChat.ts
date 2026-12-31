import { AI_BUSY_TH, LOW_MEMORY_TH } from "./kbAssistant";
import { fileReviewMessage } from "./storageFilesApi";

// One AI chat (/ai): knowledge questions go to the published KB (kb/ask, cited or refused);
// ERP data questions and actions go to the harness chat (/api/v2/ai/chat) under the user's RBAC.

export type AiMode = "auto" | "kb" | "erp";
export type AiSource = "kb" | "erp";

// Same keyword rule obserpd uses to route a voice question (cmd/obserpd/ai_voice.go voiceCommandVerb).
// shortcut: keyword rules, not a classifier; both copies change together if misroutes show up.
const QUESTION_MARKERS = ["?", "ไหม", "มั้ย", "หรือไม่", "หรือเปล่า", "อะไร", "อย่างไร", "ยังไง", "เท่าไร", "เท่าไหร่", "กี่", "ไหน", "เมื่อไร", "เมื่อไหร่", "ทำไม", "ใคร"];
const POLITE_PREFIXES = ["กรุณา", "รบกวน", "ช่วย", "ขอ"];
const COMMAND_VERBS = [
  "สร้าง", "เพิ่ม", "ลบ", "แก้ไข", "อนุมัติ", "บันทึก", "ออกใบ", "เปิดใบ", "ยกเลิก", "ส่ง", "แสดง", "ดู", "ค้นหา", "พิมพ์", "โอน", "จ่าย",
  "เปิดตั๋ว", "เปิดเคส", "เปิดงาน", "เปิดเรื่อง",
  "แจ้งซ่อม", "แจ้งปัญหา", "แจ้งเสีย", "แจ้งเรื่อง", "รายงานปัญหา", "รายงานเสีย", "ซ่อม",
  "ยื่น", "ลาป่วย", "ลาพักร้อน", "ลากิจ", "ลางาน", "ลาคลอด",
  "สั่งซื้อ", "สั่งของ", "จัดซื้อ", "ซื้อ", "เบิก",
];

// Questions about the company's live ERP records (finance, sales/AR, purchasing/AP, inventory/lots/reorder).
const ERP_DATA_TERMS = [
  "เงินสด", "รายได้", "ลูกหนี้", "เจ้าหนี้", "ยอดขาย", "ยอดค้าง", "ค้างชำระ", "ใบแจ้งหนี้", "บิลค้าง",
  "กำไร", "ขาดทุน", "สรุปการเงิน", "งบการเงิน", "กระแสเงินสด", "ใบเสนอราคา", "ใบสำคัญจ่าย",
  "รายการเบิก", "ใบสั่งซื้อ", "ใบขอซื้อ", "รออนุมัติ", "สินค้าคงคลัง", "สต็อก", "คลังสินค้า", "คงคลัง",
  "ในคลัง", "ยอดคงเหลือ", "จำนวนคงเหลือ", "ล็อต", "ใกล้หมดอายุ", "หมดอายุ", "จุดสั่งซื้อ", "ต่ำกว่าขั้นต่ำ",
  "ต่ำกว่าเกณฑ์", "ใกล้หมด", "ขาดสต็อก",
];
const ERP_CODE_PATTERN = /\b(?:INV|EXP|PO|QT|LOT|DRG|SUP|MED|WH)-[A-Z0-9-]+\b/i;
// Policy/how-to phrasing stays on KB even when it mentions an ERP concept (e.g. "ออกใบแจ้งหนี้ยังไง", "นโยบายยาใกล้หมดอายุ").
const HOW_TO_MARKERS = ["อย่างไร", "ยังไง", "วิธี", "ขั้นตอน", "นโยบาย", "ระเบียบ", "สิทธิ", "แนวทาง"];

/** True for a question about the company's own ERP figures, stock lots, reorder status or documents. */
export function asksForErpData(text: string): boolean {
  // "เป็นอย่างไร" asks how the figures look, not how to do something; ประสิทธิ (efficiency) is not สิทธิ (a right).
  const asked = text.replaceAll("เป็นอย่างไร", "").replaceAll("เป็นยังไง", "").replaceAll("ประสิทธิ", "");
  if (HOW_TO_MARKERS.some((m) => asked.includes(m))) return false;
  const check = text.replaceAll("เงินสดย่อย", "");
  return ERP_DATA_TERMS.some((t) => check.includes(t)) || ERP_CODE_PATTERN.test(text);
}

/** The leading ERP verb of an imperative, or "" for a question. */
export function commandVerb(text: string): string {
  if (QUESTION_MARKERS.some((m) => text.includes(m))) return "";
  let t = text.trim();
  for (const p of POLITE_PREFIXES) t = (t.startsWith(p) ? t.slice(p.length) : t).trim();
  return COMMAND_VERBS.find((v) => t.startsWith(v)) ?? "";
}

/**
 * Where a typed question goes. Auto sends commands and questions about the company's own figures
 * to ERP and everything else to the KB, whose
 * refusal offers a one-tap ERP retry; a user without the assistant module only has the KB.
 */
export function routeQuestion(text: string, mode: AiMode, canErp: boolean, canKb = true): AiSource {
  if (!canErp) return "kb";
  if (!canKb) return "erp";
  if (mode !== "auto") return mode;
  return commandVerb(text) || asksForErpData(text) ? "erp" : "kb";
}

// The KB and harness conversations live on the server; only their ids and the order of turns
// ("k"/"e" per question) stay in this browser, so the restored thread reads in the order it was asked.
export const AI_ERP_CONVERSATION_KEY = "obserp.ai.erp_conversation_id";
export const AI_TURN_ORDER_KEY = "obserp.ai.turn_order";

export function readStored(key: string): string | null {
  try {
    return localStorage.getItem(key);
  } catch {
    return null;
  }
}

export function writeStored(key: string, value: string | null): void {
  try {
    if (value === null) localStorage.removeItem(key);
    else localStorage.setItem(key, value);
  } catch {
    // storage blocked: the thread still works for this session
  }
}

/** Administrator chat settings: chosen under ตั้งค่า AI in the account menu, read when a question is sent. */
export interface AiAdminSettings {
  model: string;
  rag: boolean;
  memory: boolean;
  scope: "erp" | "general";
}

export const AI_ADMIN_SETTINGS_KEY = "obserp.ai.admin_settings";

export function readAiAdminSettings(): AiAdminSettings {
  let raw: Partial<Record<keyof AiAdminSettings, unknown>> = {};
  try {
    const parsed: unknown = JSON.parse(readStored(AI_ADMIN_SETTINGS_KEY) ?? "{}");
    if (parsed && typeof parsed === "object") raw = parsed;
  } catch {
    // unreadable value: fall back to the server defaults
  }
  return {
    model: typeof raw.model === "string" ? raw.model : "",
    rag: raw.rag !== false,
    memory: raw.memory !== false,
    scope: raw.scope === "general" ? "general" : "erp",
  };
}

export function writeAiAdminSettings(settings: AiAdminSettings): void {
  writeStored(AI_ADMIN_SETTINGS_KEY, JSON.stringify(settings));
}

/**
 * Interleaves two message lists by the stored turn order. Each turn is the user's message and the
 * replies up to the next user message. Turns the order does not cover keep their list order, KB first.
 */
export function interleaveTurns<T extends { role: string }>(kb: T[], erp: T[], order: string): Array<T & { source: AiSource }> {
  const split = (list: T[], source: AiSource) => {
    const turns: Array<Array<T & { source: AiSource }>> = [];
    for (const m of list) {
      if (m.role === "user" || turns.length === 0) turns.push([]);
      turns[turns.length - 1].push({ ...m, source });
    }
    return turns;
  };
  const queues = { k: split(kb, "kb"), e: split(erp, "erp") };
  const out: Array<T & { source: AiSource }> = [];
  for (const ch of order) {
    const turn = (ch === "k" || ch === "e") && queues[ch].shift();
    if (turn) out.push(...turn);
  }
  for (const turn of [...queues.k, ...queues.e]) out.push(...turn);
  return out;
}

// Edit, regenerate and rewind only change this client's view and the history it sends. A turn is a user
// message plus the replies up to the next user message (the same unit interleaveTurns uses).

/** Where the turn that starts at user message `userIdx` ends: the next user message, or the end. */
function turnEnd<T extends { role: string }>(items: T[], userIdx: number): number {
  const next = items.findIndex((m, i) => i > userIdx && m.role === "user");
  return next < 0 ? items.length : next;
}

/** Rewind: keep everything up to and including the answer to the user message at `userIdx`. */
export function rewindTo<T extends { role: string }>(items: T[], userIdx: number): T[] {
  return items.slice(0, turnEnd(items, userIdx));
}

/** Edit and regenerate: drop the last turn. Returns what is left, that turn's user message and its first reply. */
export function dropLastTurn<T extends { role: string }>(items: T[]): { kept: T[]; user: T; answer?: T } | null {
  const idx = items.map((m) => m.role).lastIndexOf("user");
  return idx < 0 ? null : { kept: items.slice(0, idx), user: items[idx], answer: items[idx + 1] };
}

/**
 * What the server must forget when the thread is cut to its first `keptLen` items: how many stored ERP
 * messages fall off the end, and the KB message to keep up to ("" = none; null = no KB call needed).
 * Only saved ERP turns and KB messages with a server id (not "local-…") are on the server.
 */
export function serverCut(
  items: Array<{ source: string; id: string; saved?: boolean }>,
  keptLen: number,
): { erpDrop: number; kbAfter: string | null } {
  const onServer = (m: (typeof items)[number]) => m.source === "kb" && !m.id.startsWith("local-");
  const dropped = items.slice(keptLen);
  return {
    erpDrop: dropped.filter((m) => m.source === "erp" && m.saved).length,
    kbAfter: dropped.some(onServer) ? (items.slice(0, keptLen).reverse().find(onServer)?.id ?? "") : null,
  };
}

// The chat and knowledge routes' failure codes (cmd/obserpd ai_handlers.go, ai_supervisor.go, mobile_ai_link.go); the user reads these.
const CHAT_ERRORS_TH: Record<string, string> = {
  local_ai_unavailable: "ผู้ช่วย AI ในเครื่องยังไม่ทำงาน ให้ผู้ดูแลเปิดโมเดลในหน้าตั้งค่า AI แล้วลองใหม่",
  tailscale_ai_unavailable: "เชื่อมต่อ AI บนเครื่อง Mac ขององค์กรไม่ได้ เปิด Tailscale ทั้งบนอุปกรณ์นี้และเครื่อง Mac แล้วลองใหม่",
  mlx_chat_unavailable: "โมเดลแชตยังไม่พร้อม ให้ผู้ดูแลตรวจว่าโปรไฟล์นี้บน Mac อนุญาตทั้งโมเดลและโปรแกรมที่ใช้รัน แล้วลองใหม่",
  mlx_vision_unavailable: "ตอนนี้ยังอ่านรูปภาพไม่ได้ ให้ผู้ดูแลติดตั้งโมเดลอ่านภาพ หรือพิมพ์คำถามเป็นข้อความแทน",
  local_models_disabled: "ผู้ดูแลปิดการใช้โมเดล AI ในเครื่องนี้ไว้ ติดต่อผู้ดูแลระบบให้เปิดใช้งาน",
  model_not_in_verified_local_inventory: "โมเดลที่เลือกใช้ในพื้นที่ทำงานนี้ไม่ได้ เลือกโมเดลอื่นในหน้าตั้งค่า AI แล้วลองใหม่",
  forbidden: "บัญชีนี้ยังไม่มีสิทธิ์ใช้ผู้ช่วย AI ติดต่อผู้ดูแลระบบเพื่อขอสิทธิ์",
  insufficient_memory: LOW_MEMORY_TH,
  model_loaded_elsewhere: "โมเดล AI กำลังถูกใช้งานในอีกส่วนหนึ่งของระบบ รอสักครู่แล้วลองใหม่",
  ai_server_unlinked: "ยังไม่ได้เชื่อมต่อเซิร์ฟเวอร์ AI ขององค์กร เชื่อมต่อได้ที่ ตั้งค่า → เชื่อมต่อ แล้วลองใหม่",
  ai_server_unreachable: "ติดต่อเซิร์ฟเวอร์ AI ขององค์กรไม่ได้ ตรวจสอบ Tailscale แล้วลองใหม่",
  ai_busy: AI_BUSY_TH,
};
const CHAT_FAILED_TH = "ผู้ช่วย AI ตอบไม่สำเร็จ ลองถามใหม่อีกครั้ง ถ้ายังไม่ได้ให้แจ้งผู้ดูแลระบบ";
export const CHAT_FAILED_EN = "The AI assistant could not answer. Try again; if it keeps failing, tell your administrator.";
export function chatErrorEN(failure: unknown): string {
  const code = (failure as { code?: unknown } | null)?.code;
  const review = fileReviewMessage(code, false);
  if (review) return review;
  return code === "mlx_chat_unavailable"
    ? "Chat model unavailable. Ask your administrator to check that this Mac profile allows both the model and its runtime, then retry."
    : CHAT_FAILED_EN;
}
/** Each chat-panel surface's line for a failure with no known code, [Thai, English], each with a next step (AU1 R2). */
export const CHAT_FAILURES = {
  answer: [CHAT_FAILED_TH, CHAT_FAILED_EN],
  article: ["เปิดบทความไม่ได้ ลองกดเปิดอีกครั้ง ถ้ายังไม่ได้ให้แจ้งผู้ดูแลระบบ", "Could not open the article. Try again; if it keeps failing, tell your administrator."],
} as const;

/**
 * The one sentence the user sees for any chat or knowledge failure (an HttpError, a stream error event, a network error):
 * a known code's Thai line with a next step, else one plain line. Never the server's own text, Thai or English (AU1c).
 */
export function chatErrorTH(failure: unknown, surface: keyof typeof CHAT_FAILURES = "answer"): string {
  const code = (failure as { code?: unknown } | null | undefined)?.code;
  const review = fileReviewMessage(code, true);
  if (review) return review;
  return typeof code === "string" && Object.hasOwn(CHAT_ERRORS_TH, code) ? CHAT_ERRORS_TH[code] : CHAT_FAILURES[surface][0];
}

/** The turn-order string after `removed` turns were cut off its end. */
export const trimTurnOrder = (order: string, removed: number): string => order.slice(0, Math.max(0, order.length - removed));

export const countTurns = (items: Array<{ role: string }>): number => items.filter((m) => m.role === "user").length;

/** One row per document: a document cited as [1] and [3] shows once, with both markers. */
export function dedupeCitations<T extends { article_id: string }>(citations: T[]): Array<T & { marks: number[] }> {
  const rows = new Map<string, T & { marks: number[] }>();
  citations.forEach((c, i) => {
    const row = rows.get(c.article_id);
    if (row) row.marks.push(i + 1);
    else rows.set(c.article_id, { ...c, marks: [i + 1] });
  });
  return [...rows.values()];
}

const TOOL_RANK = { error: 2, running: 1, done: 0 } as const;

/** One row per tool: how many times it ran, and its worst status (error, then still running, then done). */
export function dedupeToolRuns<T extends { name: string; status: keyof typeof TOOL_RANK }>(events: T[]): Array<{ name: string; status: T["status"]; count: number }> {
  const rows = new Map<string, { name: string; status: T["status"]; count: number }>();
  for (const e of events) {
    const row = rows.get(e.name);
    if (!row) rows.set(e.name, { name: e.name, status: e.status, count: 1 });
    else {
      row.count++;
      if (TOOL_RANK[e.status] > TOOL_RANK[row.status]) row.status = e.status;
    }
  }
  return [...rows.values()];
}
