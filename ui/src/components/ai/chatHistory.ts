import { AI_ERP_CONVERSATION_KEY, AI_TURN_ORDER_KEY } from "../../lib/aiChat";
import { KB_CONVERSATION_KEY } from "../../lib/kbAssistant";
import type { SessionInfo } from "../AuthGate";
import { HttpError, fetchJSON, httpErrorMessage, notifyUnauthorized } from "../../lib/api";
export { loadKbConversation } from "../../lib/kbAssistant";
import { workspaceFetch } from "../../lib/workspaceFetch";
import { fetchAIConversationsSummary, type ChatTurnMessage } from "./streamClient";

export function chatKeys(botId: string | null, scope = "") {
  const suffix = (botId ? ":" + botId : "") + (scope ? ":" + scope : "");
  return { kbKey: KB_CONVERSATION_KEY + suffix, erpKey: AI_ERP_CONVERSATION_KEY + suffix, orderKey: AI_TURN_ORDER_KEY + suffix };
}

export const chatScope = (s?: SessionInfo | null) => s?.user_id ? JSON.stringify([s.org_id, s.user_id, s.operating_site]) : "";
export const chatDraftKey = (scope: string, botId: string | null, key: string) => `${scope}|${botId ?? "default"}|${key}`;

export interface ChatHistoryEntry {
  key: string;
  source: "kb" | "erp";
  id: string;
  title: string;
  updated_at?: string;
  erpMessages?: ChatTurnMessage[];
}

interface KbSummary {
  id: string;
  title: string;
  updated_at: string;
}

interface ErpSummary {
  id: string;
  title?: string;
  updated_at?: string;
  created_at?: string;
  messages?: ChatTurnMessage[];
}

function isRecord(v: unknown): v is Record<string, unknown> {
  return typeof v === "object" && v !== null && !Array.isArray(v);
}

function str(v: unknown): string {
  return typeof v === "string" ? v : typeof v === "number" ? String(v) : "";
}

/** Lists the signed-in user's KB conversations from the server (newest first). */
export async function listKbConversations(limit = 30, botId?: string | null): Promise<KbSummary[]> {
  try {
    const raw = await fetchJSON<unknown>(`/api/v2/ai/kb/conversations?limit=${limit}${botId ? `&bot_id=${encodeURIComponent(botId)}` : ""}`);
    const list = isRecord(raw) ? (raw.conversations ?? raw.items ?? raw.messages) : raw;
    if (!Array.isArray(list)) return [];
    return list
      .filter(isRecord)
      .filter(r => (r.bot_id || null) === (botId || null))
      .map((r) => ({
        id: str(r.conversation_id ?? r.id),
        title: str(r.title).trim(),
        updated_at: str(r.updated_at),
      }))
      .filter((r) => r.id !== "");
  } catch {
    return [];
  }
}

export async function deleteKbConversation(id: string): Promise<void> {
  const url = `/api/v2/ai/kb/conversations/${encodeURIComponent(id)}`;
  const res = await workspaceFetch(url, { method: "DELETE", credentials: "same-origin" });
  if (!res.ok && res.status !== 404) {
    if (res.status === 401) notifyUnauthorized();
    throw new Error(await httpErrorMessage(res, url));
  }
}

export async function deleteErpConversation(id: string): Promise<void> {
  try {
    await fetchJSON(`/api/v2/ai/conversations?id=${encodeURIComponent(id)}`, { method: "DELETE" });
  } catch (error) {
    if (!(error instanceof HttpError && error.status === 404)) throw error;
  }
}

function latestActivity(old?: string, next?: string) {
  if (!next || !Number.isFinite(Date.parse(next))) return old;
  return old && Date.parse(old) >= Date.parse(next) ? old : next;
}

// A list response may predate a receipt. Only merge entries still present in the response.
function retainActivity(old: unknown, next: unknown): ChatHistoryEntry[] {
  const rows = next as ChatHistoryEntry[];
  if (!Array.isArray(old)) return rows;
  const previous = new Map((old as ChatHistoryEntry[]).map(row => [row.key, row.updated_at]));
  return rows.map(row => ({ ...row, updated_at: latestActivity(previous.get(row.key), row.updated_at) }))
    .sort((a, b) => (Date.parse(b.updated_at ?? "") || 0) - (Date.parse(a.updated_at ?? "") || 0));
}

/** The drawer and /ai read one cached list, so either shows the other's history at once. */
export const historyListQuery = (canErp: boolean, botId?: string | null) => ({
  queryKey: ["ai-chat", "history-list", canErp, botId ?? "default"] as const,
  queryFn: async () => {
    const [kb, erp] = await Promise.all([
      listKbConversations(30, botId),
      canErp ? fetchAIConversationsSummary(botId).then((r) => r.items.filter(item => (item.bot_id || null) === (botId || null))).catch(() => []) : Promise.resolve([]),
    ]);
    return mergeChatHistory(kb, erp);
  },
  structuralSharing: retainActivity,
  staleTime: 15_000,
  retry: false,
});

export const scopedRunKey = (key: string, botId?: string | null) => botId && !key.startsWith("pending:") ? `${key}@${botId}` : key;

export const chatThreadCacheKey = (source: "kb" | "erp", id: string, botId?: string | null) => ["ai-chat", "thread", source, id, botId ?? "default"] as const;

export function upsertHistoryEntry(
  list: ChatHistoryEntry[] | undefined,
  entry: ChatHistoryEntry,
  bump = true,
): ChatHistoryEntry[] {
  const prev = list ?? [];
  const existing = prev.find((e) => e.key === entry.key);
  const merged: ChatHistoryEntry = existing
    ? {
        ...existing,
        ...entry,
        title: existing.title.trim() || entry.title.trim(),
        updated_at: bump ? latestActivity(existing.updated_at, entry.updated_at) : existing.updated_at || entry.updated_at,
        erpMessages: entry.erpMessages ?? existing.erpMessages,
      }
    : entry;
  const next = [merged, ...prev.filter((e) => e.key !== entry.key)];
  next.sort((a, b) => (b.updated_at || "").localeCompare(a.updated_at || ""));
  return next;
}

/**
 * The chat on screen, kept in the query cache when nothing is running, so closing the drawer and opening /ai
 * (or back) shows the same thread at once instead of a server restore. It is used only while the stored
 * conversation pointers still name it; sign-out clears the cache with them.
 */
export interface ChatSnapshot<M> {
  kb: string | null;
  erp: string | null;
  order: string;
  messages: M[];
}

export const chatSnapshotKey = (botId?: string | null) => ["ai-chat", "snapshot", botId ?? "default"] as const;

export function matchingSnapshot<M>(snap: ChatSnapshot<M> | undefined, kb: string | null, erp: string | null, order: string): ChatSnapshot<M> | null {
  if (!snap || (!snap.kb && !snap.erp)) return null; // a new chat has nothing to restore
  return snap.kb === kb && snap.erp === erp && snap.order === order ? snap : null;
}

/** Merges server KB and ERP conversation lists into one newest-first timeline. */
export function mergeChatHistory(kb: KbSummary[], erp: ErpSummary[]): ChatHistoryEntry[] {
  const out: ChatHistoryEntry[] = kb.map((c) => ({
    key: `kb:${c.id}`,
    source: "kb",
    id: c.id,
    title: c.title,
    updated_at: c.updated_at,
  }));
  for (const c of erp) {
    const msgs = Array.isArray(c.messages) ? c.messages : undefined;
    const title = (c.title ?? "").trim() || (msgs?.find((m) => m.role === "user")?.content ?? "").trim();
    if (!c.id || (!title && (!msgs || msgs.length === 0))) continue;
    out.push({
      key: `erp:${c.id}`,
      source: "erp",
      id: c.id,
      title,
      updated_at: c.updated_at || c.created_at || "",
      ...(msgs ? { erpMessages: msgs } : {}),
    });
  }
  out.sort((a, b) => (b.updated_at || "").localeCompare(a.updated_at || ""));
  return out;
}
