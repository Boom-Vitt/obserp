import { createContext, useSyncExternalStore } from "react";
import { fetchJSON, HttpError } from "./api";

/** Client for /api/v2/ai/bots* (obserpd ai_bots.go) plus the shell's shared active-bot pointer. */

export const BOT_AVATAR_KEYS = [
  "orbi-eye", "luma-owl", "kora-fox", "veda-cat", "nori-bear", "pico-bird", "taro-turtle", "spark-bot",
] as const;

export const BOT_ICON_KEYS = [
  "bot", "sparkles", "book-open", "briefcase", "building-2", "shield", "calculator",
  "package", "users", "stethoscope", "database", "cpu", "file-text", "monogram",
] as const;
export type BotIconKey = (typeof BOT_ICON_KEYS)[number];
export type BotVisibility = "private" | "roles" | "branches" | "org";
export type BotMemoryScope = "user_private" | "bot_shared";

export interface BotRagScope {
  kb_categories?: string[];
  kb_department_ids?: string[];
  p_source_kinds?: string[];
  include_kb?: boolean;
  include_erp?: boolean;
  include_graph_hops?: number;
}

export interface BotAclEntry {
  id?: string;
  subject_type: "role" | "branch" | "department" | "user";
  subject_id: string;
  access_level: "use" | "manage";
}

export interface AiBot {
  id: string;
  org_id: string;
  slug?: string;
  name: string;
  description: string;
  icon_key: string;
  avatar_key?: string;
  color_hex: string;
  soul_md: string;
  model_id?: string;
  visibility: BotVisibility;
  owner_user_id?: string;
  is_system_default: boolean;
  tools: string[];
  effective_tools: string[];
  rag_scope: BotRagScope;
  memory_enabled: boolean;
  archived_at?: string;
  revision: number;
  pinned: boolean;
  sort_order: number;
  can_manage: boolean;
  memory_count: number;
  last_thread?: { id: string; title: string; updated_at: string; preview: string };
  acl?: BotAclEntry[];
  updated_at?: string;
}

export interface BotMemory {
  id: string;
  bot_id: string;
  scope: BotMemoryScope;
  content: string;
  kind: string;
  source: string;
  revision: number;
  updated_at?: string;
}

export interface BotCatalog {
  can_assign?: boolean;
  tools: { name: string; description: string; capability: "read_only" | "memory_write" | "proposal_stage" }[];
  kb_categories: string[];
  kb_departments: { id: string; name: string }[];
  models: { name: string; capabilities?: string[] }[];
  icon_keys: string[];
  source_kinds: string[];
  can_publish: boolean;
}

export interface BotDraft {
  name: string;
  description: string;
  icon_key: string;
  avatar_key?: string;
  color_hex?: string;
  soul_md: string;
  model_id?: string;
  visibility: BotVisibility;
  tools: string[];
  rag_scope: BotRagScope;
  memory_enabled?: boolean;
}

export interface ListBotsResponse {
  items: AiBot[];
  org_id: string;
  can_publish: boolean;
  can_create?: boolean;
  is_owner?: boolean;
  is_it_admin?: boolean;
}

const BOT_MANAGER_ROLES = new Set(["owner", "admin", "technology_ops"]);

/** Only Owner and authorized IT/Admin see bot creation & SOUL editing controls unless backend grants can_create. */
export function canManageBots(
  data: Pick<ListBotsResponse, "can_create" | "is_owner" | "is_it_admin"> | undefined,
  roles: readonly string[],
): boolean {
  if (typeof data?.can_create === "boolean") return data.can_create;
  if (data?.is_owner === true || data?.is_it_admin === true) return true;
  return roles.some((r) => BOT_MANAGER_ROLES.has(r));
}

const BASE = "/api/v2/ai/bots";
const enc = encodeURIComponent;
const send = (method: string, body?: unknown): RequestInit => ({ method, body: body === undefined ? undefined : JSON.stringify(body) });

export const botsQueryKey = ["ai-bots", "list"] as const;
export const listBots = () => fetchJSON<ListBotsResponse>(BASE);
export const fetchBotCatalog = () => fetchJSON<BotCatalog>(`${BASE}/catalog`);
export const fetchBot = (id: string) => fetchJSON<{ item: AiBot }>(`${BASE}/${enc(id)}`).then((r) => r.item);
export const createBot = (draft: BotDraft) => fetchJSON<{ item: AiBot }>(BASE, send("POST", draft)).then((r) => r.item);
export const patchBot = (id: string, patch: Partial<BotDraft> & { revision: number; archived?: boolean }) =>
  fetchJSON<{ item: AiBot }>(`${BASE}/${enc(id)}`, send("PATCH", patch)).then((r) => r.item);
export const deleteBot = (id: string, archive: boolean) =>
  fetchJSON<{ ok: boolean }>(`${BASE}/${enc(id)}${archive ? "?archive=1" : ""}`, send("DELETE"));
export const pinBot = (id: string, pinned: boolean, sort_order = 0) =>
  fetchJSON<{ ok: boolean; pinned: boolean }>(`${BASE}/${enc(id)}/pin`, send("PUT", { pinned, sort_order }));
export const putBotAcl = (id: string, entries: BotAclEntry[]) =>
  fetchJSON<{ bot_id: string; entries: BotAclEntry[] }>(`${BASE}/${enc(id)}/acl`, send("PUT", { entries }));
export const listBotMemories = (id: string, scope: BotMemoryScope) =>
  fetchJSON<{ items: BotMemory[]; can_manage: boolean; can_curate_shared: boolean }>(`${BASE}/${enc(id)}/memories?scope=${scope}`);
export const addBotMemory = (id: string, scope: BotMemoryScope, content: string) =>
  fetchJSON<{ item: BotMemory }>(`${BASE}/${enc(id)}/memories`, send("POST", { scope, source: "manual", content, kind: "fact" }));
export const editBotMemory = (id: string, mem: BotMemory, content: string) =>
  fetchJSON<{ item: BotMemory }>(`${BASE}/${enc(id)}/memories?id=${enc(mem.id)}`, send("PATCH", { id: mem.id, content, kind: mem.kind, revision: mem.revision }));
export const forgetBotMemory = (id: string, memId: string) =>
  fetchJSON<{ ok: boolean }>(`${BASE}/${enc(id)}/memories?id=${enc(memId)}`, send("DELETE"));

/** Plain-Thai/English sentence for a bots API failure; the raw code stays in the console. */
export function botErrorText(err: unknown, th: boolean): string {
  const code = err instanceof HttpError ? err.code : undefined;
  const msg: Record<string, [string, string]> = {
    bot_content_blocked: ["เนื้อหานี้ถูกระบบความปลอดภัยปฏิเสธ กรุณาแก้ไขข้อความแล้วบันทึกใหม่", "This content was blocked by the safety check. Edit it and save again."],
    bot_memory_blocked: ["ความจำนี้ถูกระบบความปลอดภัยปฏิเสธ", "This memory was blocked by the safety check."],
    revision_conflict: ["มีผู้อื่นแก้ไขบอทนี้ก่อนหน้า โหลดข้อมูลล่าสุดแล้ว กรุณาลองบันทึกอีกครั้ง", "Someone else changed this bot. Reloaded; save again."],
    invalid_name: ["ชื่อบอทต้องมี 1-80 ตัวอักษร", "Name must be 1-80 characters."],
    invalid_description: ["คำอธิบายยาวเกิน 500 ตัวอักษร", "Description is over 500 characters."],
    invalid_soul_md: ["SOUL ยาวเกิน 16,000 ตัวอักษร", "SOUL is over 16,000 characters."],
    invalid_acl_entry: ["รายการสิทธิ์ไม่ถูกต้อง หรือคุณไม่มีสิทธิ์เผยแพร่", "Invalid access entry, or you may not publish."],
    shared_memory_requires_curator: ["เฉพาะผู้ดูแลบอทแก้ไขความจำร่วมได้", "Only bot curators can change shared memory."],
    system_default_requires_staff: ["บอทหลักของระบบแก้ไขได้เฉพาะผู้ดูแลระบบ", "Only staff can change a system bot."],
  };
  const hit = code ? msg[code] : undefined;
  if (hit) return th ? hit[0] : hit[1];
  if (err instanceof HttpError && err.status === 403) return th ? "คุณไม่มีสิทธิ์ทำรายการนี้" : "You do not have permission.";
  return th ? "บันทึกไม่สำเร็จ กรุณาลองใหม่" : "Save failed. Try again.";
}

// True when rendered inside the 2D / OpenBot AppShell (which already renders the topbar and bot/thread controls).
export const OpenBotShellContext = createContext(false);

// The bot on screen, shared by the shell's bot panel, the mobile hub and AiChat.
const ACTIVE_BOT_KEY = "obserp.ai.activeBot";
export const AI_BOT_CHANGED_EVENT = "obserp:ai-bot-changed";
let activeBotId: string | null = (() => {
  try {
    return globalThis.localStorage?.getItem(ACTIVE_BOT_KEY) || null;
  } catch {
    return null;
  }
})();

export function getActiveBotId(): string | null {
  return activeBotId;
}

export function setActiveBotId(id: string | null): void {
  if (id === activeBotId) return;
  activeBotId = id;
  try {
    if (id) localStorage.setItem(ACTIVE_BOT_KEY, id);
    else localStorage.removeItem(ACTIVE_BOT_KEY);
  } catch {
    // private mode: the pointer lives for this tab only
  }
  if (typeof window !== "undefined") window.dispatchEvent(new CustomEvent(AI_BOT_CHANGED_EVENT, { detail: { id } }));
}

function subscribeActiveBot(cb: () => void): () => void {
  if (typeof window === "undefined") return () => {};
  window.addEventListener(AI_BOT_CHANGED_EVENT, cb);
  return () => window.removeEventListener(AI_BOT_CHANGED_EVENT, cb);
}

export function useActiveBotId(): string | null {
  return useSyncExternalStore(subscribeActiveBot, getActiveBotId, () => null);
}

/** The active bot when it is still listed, else the first system default, else the first bot. */
export function resolveActiveBot(items: readonly AiBot[], id: string | null): AiBot | null {
  return items.find((b) => b.id === id) ?? items.find((b) => b.is_system_default) ?? items[0] ?? null;
}

export type BotFolder = "system" | "personal" | "shared";
export function botFolder(b: AiBot): BotFolder {
  if (b.is_system_default) return "system";
  return b.visibility === "private" ? "personal" : "shared";
}

/** Case-insensitive match on name, description and the last thread's preview. */
export function filterBots(items: readonly AiBot[], query: string, pinnedOnly = false): AiBot[] {
  const q = query.trim().toLowerCase();
  return items.filter(
    (b) =>
      (!pinnedOnly || b.pinned) &&
      (!q || [b.name, b.description, b.last_thread?.preview ?? ""].some((s) => s.toLowerCase().includes(q))),
  );
}
