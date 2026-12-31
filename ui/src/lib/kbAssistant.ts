import { fetchJSON, HttpError, httpErrorMessage, notifyUnauthorized } from "./api";
import { fileReviewCode, storedAttachments, type StoredAttachmentRef } from "./storageFilesApi";
import { workspaceFetch } from "./workspaceFetch";
import { isNativeMobileShell } from "./platform";

// Client for the item-72 staff knowledge assistant (shared contract in plans/kb-assistant/00-common.md).

export interface KbCitation {
  article_id: string;
  title: string;
  url?: string;
  snippet?: string;
}

/** An article linked to a cited one in the knowledge graph (#914), shown under the answer. */
export interface KbRelated {
  article_id: string;
  title: string;
  relation?: string;
}

export interface KbAskResponse {
  created_at?: string;
  user_created_at?: string;
  bot_id?: string;
  saved?: boolean;
  conversation_id: string;
  message_id: string;
  answer: string;
  refused: boolean;
  citations: KbCitation[];
  suggest_ticket: boolean;
  related?: KbRelated[];
  degraded_notice?: string;
}

export interface KbMessage {
  created_at?: string;
  attachments?: StoredAttachmentRef[];
  id: string;
  role: "user" | "assistant";
  content: string;
  refused?: boolean;
  suggest_ticket?: boolean;
  citations?: KbCitation[];
  related?: KbRelated[];
  degraded_notice?: string;
  helpful?: boolean | null;
  /** The question was spoken and transcribed on this machine. */
  voice?: boolean;
}

export interface KbSuggestion {
  question: string;
  article_id?: string;
}

interface KbArticle {
  id: string;
  title: string;
  body: string;
  category?: string;
  updated_at?: string;
}

export const KB_REFUSAL_TEXT = "ไม่พบในคลังความรู้";
export const KB_CONVERSATION_KEY = "obserp.kb.conversation_id";

export interface KbStreamHandlers {
  onConversation?: (conversationId: string, title?: string) => void;
  onStatus?: (stage: string, label?: string) => void;
  onToken?: (delta: string) => void;
  onDone?: (res: KbAskResponse) => void;
  onError?: (err: Error) => void;
}

export interface ForkedConversation {
  id: string;
  source: "erp" | "kb";
  title: string;
  updated_at: string;
  kbMessages?: KbMessage[];
  erpMessages?: Array<{ role: "user" | "assistant"; content: string; voice?: boolean }>;
}

const INSTANT_KB_GREETINGS = /^(?:สวัสดี(?:ครับ|ค่ะ|จ้า|ทุกคน)?|หวัดดี(?:ครับ|ค่ะ)?|ดี(?:ครับ|ค่ะ)|ขอบคุณ(?:ครับ|ค่ะ|มาก(?:ครับ|ค่ะ)?)?|โอเค(?:ครับ|ค่ะ)?|ทดสอบ(?:ครับ|ค่ะ)?|เทส(?:ครับ|ค่ะ)?|ได้(?:ครับ|ค่ะ)|เยี่ยม(?:มาก)?(?:ครับ|ค่ะ)?|5{3,}|ครับ|ค่ะ|hello|hi|hey|thanks|thank you|ok|okay|test(?:ing)?)[!.\s؟?]*$/i;

/** Obvious short greetings skip /api/v2/ai/route for instant zero-latency KB answers without changing routeQuestion rules. */
export function isInstantKbFastPath(question: string): boolean {
  const trimmed = question.trim();
  return trimmed.length > 0 && trimmed.length <= 40 && INSTANT_KB_GREETINGS.test(trimmed);
}

export function askKb(question: string, conversationId?: string | null, signal?: AbortSignal, botId?: string | null, attachments?: StoredAttachmentRef[]): Promise<KbAskResponse> {
  return fetchJSON<KbAskResponse>("/api/v2/ai/kb/ask", {
    method: "POST",
    signal,
    body: JSON.stringify({ question, conversation_id: conversationId || undefined, bot_id: botId || undefined, attachment_ids: attachments?.map(file => file.id) }),
  });
}

function normalizeKbAskResponse(raw: Record<string, unknown>, fallbackConvId: string, accumulated: string): KbAskResponse {
  const answer = str(raw.answer) || accumulated;
  const degradedNotice = str(raw.degraded_notice);
  return {
    conversation_id: str(raw.conversation_id) || fallbackConvId,
    ...(str(raw.bot_id) ? { bot_id: str(raw.bot_id) } : {}),
    ...(typeof raw.saved === "boolean" ? { saved: raw.saved } : {}),
    created_at: str(raw.created_at) || undefined,
    user_created_at: str(raw.user_created_at) || undefined,
    message_id: str(raw.message_id) || `kb-${Date.now()}`,
    answer,
    refused: raw.refused === true,
    citations: Array.isArray(raw.citations) ? parseCitations(raw.citations) : [],
    suggest_ticket: raw.suggest_ticket === true,
    related: parseRelated(raw.related),
    ...(degradedNotice ? { degraded_notice: degradedNotice } : {}),
  };
}

/**
 * Streams a KB answer from POST /api/v2/ai/kb/ask?stream=1 over SSE (`text/event-stream`),
 * gracefully falling back to plain JSON responses when talking to older servers or JSON mocks.
 */
export async function streamKbAsk(
  question: string,
  conversationId: string | null | undefined,
  handlers: KbStreamHandlers,
  signal?: AbortSignal,
  botId?: string | null,
  attachments?: StoredAttachmentRef[],
  voice?: boolean,
): Promise<KbAskResponse> {
  const url = "/api/v2/ai/kb/ask?stream=1";
  const res = await workspaceFetch(url, {
    method: "POST",
    credentials: "same-origin",
    signal,
    headers: {
      "Content-Type": "application/json",
      Accept: "text/event-stream",
    },
    body: JSON.stringify({ question, conversation_id: conversationId || undefined, bot_id: botId || undefined, attachment_ids: attachments?.map(file => file.id), voice_input: voice || undefined }),
  });
  if (res.status === 401) notifyUnauthorized();
  if (!res.ok) {
    const raw = (await res.clone().json().catch(() => ({}))) as { error?: unknown };
    const review = fileReviewCode(raw);
    if (review) throw new HttpError(res.status, "File review failed", review);
    const code = typeof raw.error === "string" ? raw.error : undefined;
    throw new HttpError(res.status, await httpErrorMessage(res, "/api/v2/ai/kb/ask"), code);
  }

  const contentType = (res.headers.get("content-type") ?? "").toLowerCase();
  if (!contentType.includes("text/event-stream") || !res.body) {
    const raw = (await res.json()) as Record<string, unknown>;
    signal?.throwIfAborted();
    const normalized = normalizeKbAskResponse(raw, conversationId ?? "", "");
    if (normalized.bot_id && normalized.bot_id !== botId) throw new Error("Unexpected bot in KB receipt");
    if (normalized.conversation_id) handlers.onConversation?.(normalized.conversation_id);
    handlers.onDone?.(normalized);
    return normalized;
  }

  const reader = res.body.getReader();
  const decoder = new TextDecoder();
  let buffer = "";
  let convId = conversationId ?? "";
  let accumulated = "";
  let doneRes: KbAskResponse | null = null;
  let streamErr: Error | null = null;

  const deliverLine = (rawLine: string) => {
    const trimmed = rawLine.replace(/\r$/, "").trim();
    if (!trimmed || trimmed.startsWith(":") || trimmed.startsWith("event:") || trimmed.startsWith("id:") || trimmed.startsWith("retry:")) return;
    const payload = trimmed.startsWith("data:") ? trimmed.slice(5).trim() : trimmed;
    if (!payload || payload === "[DONE]") return;
    let ev: Record<string, unknown>;
    try {
      const parsed: unknown = JSON.parse(payload);
      if (!isRecord(parsed)) return;
      ev = parsed;
    } catch {
      return;
    }
    const type = str(ev.type);
    if (!convId && (type === "status" || type === "token") && str(ev.conversation_id)) {
      convId = str(ev.conversation_id);
      handlers.onConversation?.(convId);
    }
    if (type === "conversation") {
      const id = str(ev.conversation_id ?? ev.id);
      if (id) {
        convId = id;
        handlers.onConversation?.(id, str(ev.title) || undefined);
      }
      return;
    }
    if (type === "status") {
      handlers.onStatus?.(str(ev.stage ?? ev.status), str(ev.label ?? ev.message) || undefined);
      return;
    }
    if (type === "token") {
      const delta = typeof ev.delta === "string" ? ev.delta : typeof ev.text === "string" ? ev.text : "";
      if (delta) {
        accumulated += delta;
        handlers.onToken?.(delta);
      }
      return;
    }
    if (type === "done") {
      doneRes = normalizeKbAskResponse(ev, convId, accumulated);
      if (doneRes.bot_id && doneRes.bot_id !== botId) throw new Error("Unexpected bot in KB receipt");
      if (doneRes.conversation_id && doneRes.conversation_id !== convId) {
        convId = doneRes.conversation_id;
        handlers.onConversation?.(doneRes.conversation_id);
      }
      handlers.onDone?.(doneRes);
      return;
    }
    if (type === "error") {
      const review = fileReviewCode(ev);
      const code = review ?? (str(ev.code ?? ev.error) || undefined);
      const status = typeof ev.status === "number" ? ev.status : 500;
      const err = new HttpError(status, review ? "File review failed" : str(ev.message ?? ev.error) || "KB stream error", code);
      streamErr = err;
      handlers.onError?.(err);
    }
  };

  try {
    while (true) {
      const { done, value } = await reader.read();
      signal?.throwIfAborted();
      if (done) break;
      buffer += decoder.decode(value, { stream: true });
      let nl = buffer.indexOf("\n");
      while (nl >= 0) {
        deliverLine(buffer.slice(0, nl));
        buffer = buffer.slice(nl + 1);
        if (streamErr) break;
        nl = buffer.indexOf("\n");
      }
      if (streamErr) break;
    }
    if (!streamErr && buffer.trim()) deliverLine(buffer);
  } catch (err) {
    void reader.cancel().catch(() => undefined);
    throw err;
  }

  if (streamErr) throw streamErr;
  if (doneRes) return doneRes;
  if (accumulated) {
    const fallback = normalizeKbAskResponse({ saved: false }, convId, accumulated);
    handlers.onDone?.(fallback);
    return fallback;
  }
  throw new Error("kb stream ended without done");
}

/** Forks an existing ERP or KB conversation up through `throughIndex` (inclusive) into a new independent thread. */
export async function forkConversation(
  source: "erp" | "kb",
  conversationId: string,
  throughIndex?: number,
  title?: string,
): Promise<ForkedConversation> {
  const payload: Record<string, unknown> = { source, conversation_id: conversationId };
  if (typeof throughIndex === "number") payload.through_index = throughIndex;
  if (title) payload.title = title;
  const raw = await fetchJSON<Record<string, unknown>>("/api/v2/ai/conversations/fork", {
    method: "POST",
    body: JSON.stringify(payload),
  });
  const item = (isRecord(raw.item) ? raw.item : isRecord(raw.conversation) ? raw.conversation : raw) as Record<string, unknown>;
  const resSource = item.source === "erp" || item.source === "kb" ? item.source : source;
  const id = str(item.conversation_id ?? item.id);
  const resTitle = str(item.title).trim();
  const updated_at = str(item.updated_at ?? item.created_at) || new Date().toISOString();
  if (resSource === "kb") {
    return { id, source: "kb", title: resTitle, updated_at, kbMessages: parseKbHistory(item) };
  }
  const erpMessages = Array.isArray(item.messages)
    ? item.messages
        .filter(isRecord)
        .map((m) => ({
          role: (str(m.role) === "assistant" ? "assistant" : "user") as "user" | "assistant",
          content: str(m.content),
          voice: typeof m.voice === "boolean" ? m.voice : undefined,
          created_at: str(m.created_at) || undefined,
          ...(m.attachments != null ? { attachments: storedAttachments(m.attachments) } : {}),
        }))
    : undefined;
  return { id, source: "erp", title: resTitle, updated_at, erpMessages };
}

/** Auto mode: the chat model decides whether a message asks for an action; any failure keeps the KB. */
export async function askRoute(question: string, signal?: AbortSignal): Promise<"erp" | "kb"> {
  try {
    const res = await fetchJSON<{ route?: string }>("/api/v2/ai/route", { method: "POST", signal, body: JSON.stringify({ question }) });
    return res.route === "erp" ? "erp" : "kb";
  } catch {
    return "kb";
  }
}

export async function loadKbConversation(id: string, botId?: string | null): Promise<KbMessage[]> {
  const raw = await fetchJSON<unknown>(`/api/v2/ai/kb/conversations/${encodeURIComponent(id)}`);
  if (isRecord(raw) && raw.bot_id !== undefined && (raw.bot_id || null) !== (botId || null)) return [];
  return parseKbHistory(raw);
}

// The iOS kernel listens on 127.0.0.1:0, so each app launch is a new origin with empty localStorage.
// The stored id is only a hint; the server's newest conversation is the source of truth.
export async function restoreKbConversation(hint: string | null, botId?: string | null): Promise<{ id: string; messages: KbMessage[] } | null> {
  if (hint) {
    try {
      return { id: hint, messages: await loadKbConversation(hint, botId) };
    } catch (err) {
      if (!isHttp404(err)) throw err;
    }
  }
  let latest: unknown;
  try {
    latest = await fetchJSON<unknown>(`/api/v2/ai/kb/conversations?limit=1${botId ? `&bot_id=${encodeURIComponent(botId)}` : ""}`);
  } catch (err) {
    if (isHttp404(err)) return null; // a server without the list route has no history to offer
    throw err;
  }
  const first = rowsOf(latest).find(row => (row.bot_id || null) === (botId || null));
  const id = str(first?.conversation_id ?? first?.id);
  return id ? { id, messages: await loadKbConversation(id, botId) } : null;
}

function isHttp404(err: unknown): boolean {
  return err instanceof Error && /\bHTTP 404\b/.test(err.message);
}

export const KB_LOCAL_PROCESSING_TH = "ประมวลผลบนเครื่องนี้";
export const KB_MAC_PROCESSING_TH = "ประมวลผลบนเครื่อง Mac ขององค์กร · ข้อมูลไม่ออกนอกองค์กร";

/** The desktop app talks to its own loopback kernel; a phone shell or a remote browser gets answers from the org Mac. */
export function kbProcessedOnOrgMac(hostname: string, nativeMobileShell: boolean): boolean {
  const loopback = hostname === "localhost" || hostname.startsWith("127.") || hostname === "[::1]";
  return nativeMobileShell || !loopback;
}

export async function fetchKbSuggestions(): Promise<KbSuggestion[]> {
  const raw = await fetchJSON<unknown>("/api/v2/ai/kb/suggestions");
  return rowsOf(raw)
    .map((s) => ({ question: str(s.question), article_id: str(s.article_id) || undefined }))
    .filter((s) => s.question !== "");
}

async function kbNoContent(url: string, method: string, body: unknown): Promise<void> {
  const res = await workspaceFetch(url, {
    method,
    credentials: "same-origin",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  });
  if (!res.ok) {
    if (res.status === 401) notifyUnauthorized();
    throw new Error(await httpErrorMessage(res, url));
  }
}

/** Supersedes every message after `after` ("" = all of them). Answers 204, so no fetchJSON. */
export const rewindKbConversation = (id: string, after: string): Promise<void> =>
  kbNoContent(`/api/v2/ai/kb/conversations/${encodeURIComponent(id)}`, "PATCH", { after });

/** The contract answers 204 with no body, so this cannot go through fetchJSON. */
export const sendKbFeedback = (messageId: string, helpful: boolean, note?: string): Promise<void> =>
  kbNoContent("/api/v2/ai/kb/feedback", "POST", note ? { message_id: messageId, helpful, note } : { message_id: messageId, helpful });

export async function fetchKbArticle(id: string): Promise<KbArticle> {
  const raw = await fetchJSON<Record<string, unknown>>(`/api/v2/kb/articles/${encodeURIComponent(id)}`);
  const a = (isRecord(raw.article) ? raw.article : isRecord(raw.item) ? raw.item : raw) as Record<string, unknown>;
  return {
    id: str(a.id ?? a.article_id) || id,
    title: str(a.title),
    body: str(a.body ?? a.content ?? a.content_md),
    category: str(a.category) || undefined,
    updated_at: str(a.updated_at ?? a.published_at) || undefined,
  };
}

/**
 * The contract only says "message history", so accept {messages|items:[...]} or a bare array, and
 * either a role/content row or a question/answer pair (which expands into two bubbles).
 */
export function parseKbHistory(raw: unknown): KbMessage[] {
  const rows = rowsOf(raw);
  const out: KbMessage[] = [];
  rows.forEach((row, i) => {
    const id = str(row.message_id ?? row.id) || `m${i}`;
    const role = str(row.role);
    const voice = typeof row.voice === "boolean" ? row.voice : undefined;
    const attachments = storedAttachments(row.attachments);
    const citations = Array.isArray(row.citations) ? parseCitations(row.citations) : [];
    const helpful = typeof row.helpful === "boolean" ? row.helpful : null;
    const related = parseRelated(row.related);
    const degradedNotice = str(row.degraded_notice);
    if (role === "user" || role === "assistant") {
      out.push({
        id,
        role,
        voice: role === "user" ? voice : undefined,
        created_at: str(row.created_at) || undefined,
        content: str(row.content ?? row.answer ?? row.question),
        ...(attachments.length ? {attachments} : {}),
        refused: row.refused === true,
        suggest_ticket: row.suggest_ticket === true,
        citations,
        related,
        ...(degradedNotice ? { degraded_notice: degradedNotice } : {}),
        helpful,
      });
      return;
    }
    if (row.question != null) out.push({ id: `${id}-q`, role: "user", content: str(row.question), voice, ...(attachments.length ? {attachments} : {}) });
    if (row.answer != null) {
      out.push({
        id,
        role: "assistant",
        content: str(row.answer),
        refused: row.refused === true,
        suggest_ticket: row.suggest_ticket === true,
        citations,
        related,
        ...(degradedNotice ? { degraded_notice: degradedNotice } : {}),
        helpful,
      });
    }
  });
  return out;
}

export function askResponseToMessage(res: KbAskResponse): KbMessage {
  return {
    id: res.message_id,
    created_at: res.created_at,
    role: "assistant",
    content: res.answer || (res.refused ? KB_REFUSAL_TEXT : ""),
    refused: res.refused,
    suggest_ticket: res.suggest_ticket,
    citations: parseCitations(res.citations ?? []),
    related: parseRelated(res.related),
    ...(res.degraded_notice ? { degraded_notice: res.degraded_notice } : {}),
    helpful: null,
  };
}

/** "@AI วันลาพักร้อนมีกี่วัน" -> "วันลาพักร้อนมีกี่วัน"; null when the message is not addressed to the AI. */
export function parseAiMention(body: string): string | null {
  const m = /^\s*@ai\b[\s,:：-]*/i.exec(body);
  if (!m) return null;
  const question = body.slice(m[0].length).trim();
  return question === "" ? null : question;
}

/** Search params for the existing helpdesk create form on /erp-suite (Operations tab). */
export function helpdeskTicketSearch(question: string): { tab: "ops"; ticket: string } {
  return { tab: "ops", ticket: question.slice(0, 200) };
}

export function readStoredConversation(): string | null {
  try {
    return window.localStorage.getItem(KB_CONVERSATION_KEY);
  } catch {
    return null;
  }
}

export function storeConversation(id: string | null): void {
  try {
    if (id) window.localStorage.setItem(KB_CONVERSATION_KEY, id);
    else window.localStorage.removeItem(KB_CONVERSATION_KEY);
  } catch {
    // Private mode or blocked storage: history still lives on the server, only the pointer is lost.
  }
}

function parseCitations(list: unknown[]): KbCitation[] {
  return list.filter(isRecord).map((c) => ({
    article_id: str(c.article_id ?? c.id),
    title: str(c.title),
    url: str(c.url) || undefined,
    snippet: str(c.snippet) || undefined,
  })).filter((c) => c.article_id !== "");
}

function parseRelated(list: unknown): KbRelated[] {
  if (!Array.isArray(list)) return [];
  return list.filter(isRecord).map((r) => ({
    article_id: str(r.article_id ?? r.id),
    title: str(r.title),
    relation: str(r.relation) || undefined,
  })).filter((r) => r.article_id !== "");
}

function rowsOf(raw: unknown): Record<string, unknown>[] {
  const list = isRecord(raw) ? (raw.messages ?? raw.items ?? raw.suggestions ?? raw.conversations) : raw;
  return Array.isArray(list) ? list.filter(isRecord) : [];
}

function isRecord(v: unknown): v is Record<string, unknown> {
  return typeof v === "object" && v !== null && !Array.isArray(v);
}

function str(v: unknown): string {
  return typeof v === "string" ? v : typeof v === "number" ? String(v) : "";
}

// Voice questions (POST /api/v2/ai/voice/transcribe, local ASR on Apple Silicon). The raw clip is the
// request body; a question is answered in-process by kb/ask and comes back under `kb`.
const VOICE_PATH = "/api/v2/ai/voice/transcribe";
export const VOICE_MAX_MS = 55_000; // the server rejects clips over 60 s
// A tap-and-release under 0.3 s holds no words; WebKit then emits a 5-byte WebM stub that the
// server can only call invalid_audio. Keep such clips on the device and say how to record.
const VOICE_MIN_MS = 300;
const VOICE_MIN_BYTES = 1024;
export const VOICE_TOO_SHORT_TH = "เสียงสั้นเกินไป กดไมค์ พูด แล้วค่อยกดหยุด";
export function voiceClipTooShort(durationMs: number, bytes: number): boolean {
  return durationMs < VOICE_MIN_MS || bytes < VOICE_MIN_BYTES;
}

interface VoiceResponse {
  text: string;
  route: "kb_ask" | "erp_command";
  kb_status?: number;
  kb?: KbAskResponse;
}

/** Recorder formats the endpoint accepts: webm/opus (Chrome, Android WebView) or mp4/aac (Safari, WKWebView). */
export function pickVoiceMime(isTypeSupported: (t: string) => boolean, preferMp4 = false): string | null {
  const order = preferMp4 ? ["audio/mp4", "audio/webm;codecs=opus", "audio/webm"] : ["audio/webm;codecs=opus", "audio/webm", "audio/mp4"];
  return order.find((t) => isTypeSupported(t)) ?? null;
}

/** iOS WebKit claims webm support but records it unreliably; its own mp4/aac is the safe format. */
export function preferAppleMp4Voice(): boolean {
  if (isNativeMobileShell()) return true;
  const ua = typeof navigator === "undefined" ? "" : navigator.userAgent ?? "";
  return /iP(?:hone|ad|od)/.test(ua) || (/AppleWebKit/.test(ua) && !/Chrome|Chromium|CriOS|Firefox|FxiOS|Edg|Android/.test(ua));
}

export class VoiceError extends Error {
  constructor(
    readonly status: number,
    readonly code: string,
  ) {
    super(code);
  }
}

export async function transcribeVoice(
  clip: Blob,
  conversationId?: string | null,
  mode: "auto" | "kb" | "erp" = "auto",
  signal?: AbortSignal,
  botId?: string | null,
): Promise<VoiceResponse> {
  // The server routes the transcript as routeQuestion would route it typed, so it needs the chat's mode.
  const q = new URLSearchParams({ mode });
  if (conversationId) q.set("conversation_id", conversationId);
  if (botId) q.set("bot_id", botId);
  const url = `${VOICE_PATH}?${q}`;
  const res = await fetch(url, {
    method: "POST",
    credentials: "same-origin",
    signal,
    headers: { "Content-Type": clip.type.split(";")[0] || "audio/webm" },
    body: clip,
  });
  if (!res.ok) {
    if (res.status === 401) notifyUnauthorized();
    const body = (await res.json().catch(() => ({}))) as { error?: unknown };
    throw new VoiceError(res.status, typeof body.error === "string" ? body.error : `HTTP ${res.status}`);
  }
  return (await res.json()) as VoiceResponse;
}

export const VOICE_NEEDS_MAC_TH = "เชื่อมต่อกับ Mac ที่พร้อมถอดเสียง แล้วแตะไมค์เพื่อลองใหม่ หรือพิมพ์แทนได้";
export const VOICE_NEEDS_MAC_EN = "Connect to a Mac with speech recognition ready. You can type or tap the mic to retry.";

/** Stop the current recording when the speech host cannot accept clips. A new tap can always retry. */
export function voiceFailureAction(err: unknown): "stop" | "keep" {
  if (!(err instanceof VoiceError)) return "keep";
  if (err.status === 404) return "stop";
  return err.status === 503 && ["asr_unavailable", "ai_server_unlinked", "ai_server_unreachable"].includes(err.code) ? "stop" : "keep";
}

/**
 * True only when the browser says the microphone is blocked. Android WebView can throw (sync or async)
 * on the "microphone" name; that counts as unknown, so the mic shows and getUserMedia asks on tap.
 */
export async function microphoneDenied(permissions: Permissions | undefined): Promise<boolean> {
  try {
    const status = await permissions?.query({ name: "microphone" as PermissionName });
    return status?.state === "denied";
  } catch {
    return false;
  }
}

// Same line the server sends when a model load is refused for memory (cmd/obserpd lowMemoryMessageTH).
export const LOW_MEMORY_TH = "หน่วยความจำไม่พอสำหรับผู้ช่วย AI ตอนนี้ กรุณาปิดโปรแกรม AI อื่นก่อนแล้วลองใหม่";
export const AI_BUSY_TH = "AI กำลังทำงานอื่นอยู่ ลองใหม่อีกสักครู่";
export const AI_BUSY_EN = "AI is busy. Please try again in a moment.";

export function isAiBusy(err: unknown): boolean {
  return (err as { code?: unknown } | null)?.code === "ai_busy";
}

export const VOICE_ERRORS_TH: Record<string, string> = {
  no_speech: "ไม่ได้ยินเสียงพูด ลองพูดใกล้ไมค์อีกครั้ง",
  invalid_audio: "อ่านไฟล์เสียงไม่ได้ ลองอัดใหม่อีกครั้ง",
  audio_too_large: "เสียงยาวเกินไป (สูงสุด 1 นาที) แบ่งพูดเป็นช่วงสั้น ๆ แล้วลองใหม่",
  asr_busy: "ระบบกำลังถอดเสียงอีกรายการอยู่ ลองใหม่อีกสักครู่",
  ai_busy: AI_BUSY_TH,
  asr_unavailable: VOICE_NEEDS_MAC_TH,
  local_models_disabled: "ผู้ดูแลปิดการใช้โมเดล AI ในเครื่อง พิมพ์คำถามแทนได้",
  unsupported_audio: "รูปแบบเสียงนี้ไม่รองรับ พิมพ์คำถามแทนได้",
  model_loaded_elsewhere: "เครื่องกำลังใช้โมเดล AI อื่นอยู่ รอสักครู่แล้วลองใหม่ หรือพิมพ์คำถามแทน",
  unauthorized: "หมดเวลาเข้าสู่ระบบ กรุณาเข้าสู่ระบบใหม่แล้วลองอีกครั้ง",
  forbidden: "บัญชีนี้ยังไม่มีสิทธิ์ใช้ผู้ช่วย AI ติดต่อผู้ดูแลระบบเพื่อขอสิทธิ์",
  insufficient_memory: LOW_MEMORY_TH,
  patient_data_blocked: "เสียงที่อัดดูเหมือนมีเลขประจำตัวผู้ป่วย จึงไม่ได้ประมวลผล ถ้าเป็นเลขซีเรียลหรือเลขเอกสาร พิมพ์แทนได้",
};

/** True when an answer about an attached image reads as a receipt or invoice, so it can go to the OCR review queue. */
export function readsAsReceipt(answer: string): boolean {
  return /ใบเสร็จ|ใบกำกับ|ใบแจ้งหนี้|รวมทั้งสิ้น|ยอดรวม|receipt|invoice|total/i.test(answer);
}

// A build without the voice route answers the first clip with 404; nothing probes it before the mic is pressed.
export const VOICE_UNAVAILABLE_TH = "เครื่องนี้ยังถามด้วยเสียงไม่ได้ พิมพ์คำถามแทนได้";
export const VOICE_CANNOT_ARM_TH = "เปิดไมโครโฟนไม่ได้ ตรวจไมค์และสิทธิ์ในการตั้งค่า แล้วลองอีกครั้ง";

/** /ai?voice=1 from the AI Home voice action; the router may parse the value as a number. */
export function voiceRequested(search: Record<string, unknown>): boolean {
  return String(search.voice ?? "") === "1";
}

export function withoutVoiceParam(search: Record<string, unknown>): Record<string, unknown> {
  const { voice: _voice, ...rest } = search;
  return rest;
}

// Any other failure (network, HTTP 5xx, a code this build does not know) gets one Thai line, never the raw code.
const VOICE_FAILED_TH = "ถอดเสียงไม่สำเร็จ ลองพูดใหม่อีกครั้ง หรือพิมพ์คำถามแทน";
export function voiceErrorText(err: unknown): string {
  if (voiceFailureAction(err) === "stop") return VOICE_NEEDS_MAC_TH;
  const code = err instanceof VoiceError ? err.code : err instanceof Error ? err.message : "";
  const status = err instanceof VoiceError ? err.status : 0;
  // The code or server text stays out of the sentence; a prototype key (constructor) is not a code (AU1 R2).
  const key = Object.hasOwn(VOICE_ERRORS_TH, code) ? code : status === 401 ? "unauthorized" : status === 403 ? "forbidden" : "";
  return Object.hasOwn(VOICE_ERRORS_TH, key) ? VOICE_ERRORS_TH[key] : VOICE_FAILED_TH;
}

// Recovery after a local-only phone links to the organisation's Mac. There is no cheap link-status
// route (/api/v2/ai/status probes every runtime), so each probe sends a request the route rejects
// before doing real work: 503 means no AI host answers yet; any other reply means one does.
async function routeAnswers(path: string, init: RequestInit): Promise<boolean> {
  try {
    const res = await fetch(path, { method: "POST", credentials: "same-origin", ...init });
    void res.body?.cancel().catch(() => undefined);
    return res.status !== 503 && res.status !== 404;
  } catch {
    return false;
  }
}

/** Empty clip: no speech host -> 503 asr_unavailable; else 422 invalid_audio before ffmpeg runs. */
export function voiceAvailableNow(): Promise<boolean> {
  return routeAnswers(VOICE_PATH, { headers: { "Content-Type": "audio/webm" }, body: "" });
}

/** Empty question: refused with 400 invalid_payload before retrieval or any model call. */
export function askAvailableNow(): Promise<boolean> {
  return routeAnswers("/api/v2/ai/kb/ask", { headers: { "Content-Type": "application/json" }, body: '{"question":""}' });
}

export const KB_AI_NEEDS_MAC_TH = "ถาม AI ได้เมื่อเชื่อมต่อกับเครื่อง Mac ขององค์กร";

/** kb/ask failed because no AI host answers (local_ai_unavailable, tailscale_ai_unavailable, a down link). */
export function askNeedsMac(err: unknown): boolean {
  if (err instanceof HttpError && err.code) {
    return ["local_ai_unavailable", "tailscale_ai_unavailable", "ai_server_unlinked", "ai_server_unreachable"].includes(err.code);
  }
  return err instanceof Error && /\bHTTP 503\b/.test(err.message);
}

const RECOVERY_DELAYS_MS = [15_000, 30_000, 60_000, 120_000];

/**
 * Re-probes until `probe` says the capability is back, then calls `onBack` once: right away when the
 * page becomes visible or the device comes online, otherwise on a 15 s -> 2 min backoff that pauses
 * while the page is hidden. Returns a stop function.
 */
export function watchRecovery(probe: () => Promise<boolean>, onBack: () => void): () => void {
  let attempt = 0;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let busy = false;
  let stopped = false;
  const schedule = () => {
    clearTimeout(timer);
    if (stopped || document.visibilityState === "hidden") return;
    timer = setTimeout(check, RECOVERY_DELAYS_MS[Math.min(attempt++, RECOVERY_DELAYS_MS.length - 1)]);
  };
  const check = async () => {
    if (stopped || busy) return;
    busy = true;
    const back = await probe().catch(() => false);
    busy = false;
    if (stopped) return;
    if (!back) return schedule();
    stop();
    onBack();
  };
  const wake = () => {
    if (document.visibilityState === "hidden") return clearTimeout(timer);
    attempt = 0;
    void check();
  };
  const stop = () => {
    stopped = true;
    clearTimeout(timer);
    document.removeEventListener("visibilitychange", wake);
    window.removeEventListener("online", wake);
  };
  document.addEventListener("visibilitychange", wake);
  window.addEventListener("online", wake);
  schedule();
  return stop;
}
