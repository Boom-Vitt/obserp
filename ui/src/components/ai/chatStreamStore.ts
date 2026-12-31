import { chatKeys } from "./chatHistory";
import { onlineManager, type QueryClient } from "@tanstack/react-query";
import { useSyncExternalStore } from "react";
import { UNAUTHORIZED_EVENT } from "../../lib/api";
import {
  readAiAdminSettings,
  routeQuestion,
  writeStored,
  type AiMode,
  type AiSource,
} from "../../lib/aiChat";
import {
  askNeedsMac,
  askResponseToMessage,
  askRoute,
  isInstantKbFastPath,
  streamKbAsk,
  type KbMessage,
} from "../../lib/kbAssistant";
import { refreshOcrQueue } from "../../lib/aiHome";
import type { StoredAttachmentRef } from "../../lib/storageFilesApi";
import { refusalText, scanPdf, type PreparedAttachment, type PreparedPdf } from "./attachments";
import { clearDrafts, forgetPending, persistPending, savedReply } from "./pendingChat";
import { chatSnapshotKey, chatThreadCacheKey, historyListQuery, loadKbConversation, scopedRunKey, upsertHistoryEntry, type ChatHistoryEntry } from "./chatHistory";
import {
  confirmBulkForget,
  createAIConversation,
  fetchAIConversation as fetchStoredConversation,
  isScanHit,
  modelColdStart,
  scanChatAttachment,
  streamAIChat,
  type ChatSearchResult,
  type ChatTurnMessage,
} from "./streamClient";

export type Tx = (th: string, en: string) => string;

export type ErpMessage = ChatTurnMessage & {
  id: string;
  server_message_id?: string;
  image?: string;
  ocr_id?: string;
  reminder?: boolean;
  doc?: string;
  saved?: boolean;
  review?: { message: string; fields: Record<string, string> };
  forget?: { token: string; items: string[]; conversation_id: string };
  verbatim?: boolean;
};

export type ChatItem = ((KbMessage & { source: "kb" }) | (ErpMessage & { source: "erp" })) & { unsaved?: boolean };

const uuid = /[\da-f]{8}-(?:[\da-f]{4}-){3}[\da-f]{12}/i;

// A Thai word pair or a year range in a title can contain a slash without naming a path.
function safeSearchTitle(title: string) {
  if (!title || uuid.test(title) || /[\\\r\n]|\S@\S/.test(title)) return false;
  if (/(?:^|\s)(?:www\.|(?:https?|file|mailto|data|javascript):)/i.test(title)) return false;
  return !title.includes("/") || /^[ก-๎]+\/[ก-๎]+$/.test(title)
    || /^[\p{L}\p{M} ]+ \d{4}\/(?:\d{2}|\d{4})$/u.test(title);
}

// Keep only explicit reader targets. A search passage or a nested citation can contain private text and paths.
export function searchResults(hits: readonly ChatSearchResult[] | null | undefined): ChatSearchResult[] {
  const results = new Map<string, ChatSearchResult>();
  if (!Array.isArray(hits)) return [];
  for (const hit of hits) {
    const id = hit?.source_id;
    if (typeof id !== "string" || uuid.exec(id)?.[0] !== id) continue;
    const { source_kind, href } = hit;
    let title = typeof hit.title === "string" ? hit.title.trim() : "";
    if (!safeSearchTitle(title)) {
      if (!isScanHit(hit)) continue;
      title = "OCR";
    }
    const article = source_kind === "kb_article" && href === "/kb/articles/" + id;
    const note = source_kind === "note" && href === "/notes/" + id;
    if (!article && !note && !isScanHit(hit)) continue;
    if (!results.has(href)) results.set(href, { source_kind, source_id: id, title, href });
  }
  return [...results.values()];
}

// Only a completed local turn owns search results. Strip them before any history read reaches a cache.
export async function fetchAIConversation(id: string, botId: string | null) {
  const conversation = await fetchStoredConversation(id, botId);
  for (const message of conversation?.messages ?? []) delete message.rag_hits;
  return conversation;
}

export type ChatRunStatus = "routing" | "searching" | "thinking" | "streaming" | "done" | "error" | "aborted";

export interface ActiveChatRun {
  scope: string;
  replay?: boolean;
  checkingSave: boolean;
  saveConfirmed?: boolean;
  botId: string | null;
  runKey: string;
  source: "erp" | "kb" | "auto";
  conversationId: string | null;
  kbConversationId: string | null;
  erpConversationId: string | null;
  turnOrder: string;
  title: string;
  status: ChatRunStatus;
  stageLabel: string;
  messages: ChatItem[];
  abortController: AbortController;
  updatedAt: number;
  modelLoading: boolean;
  stagedInChat: boolean;
  error: Error | { code?: string } | null;
  erpRefusal: string | null;
  aiNeedsMac: boolean;
  unansweredQuestion: string | null;
  pendingUserMsgId: string;
  pendingAssistantMsgId: string;
  originalQuestion: string;
  /** The chat the run was sent from, so a reopened view finds a new or re-routed chat. */
  startedFromKbId?: string | null;
  startedFromErpId?: string | null;
}

export interface ChatStreamStoreSnapshot {
  version: number;
  runs: ReadonlyMap<string, ActiveChatRun>;
  activeKeys: ReadonlySet<string>;
}

export interface StartChatRunParams {
  attachments?: ChatItem["attachments"];
  voice?: boolean;
  replay?: boolean;
  scope?: string;
  queryClient: QueryClient;
  canErp: boolean;
  admin: boolean;
  locale: string;
  tx: Tx;
  mode: AiMode;
  question: string;
  baseMessages: ChatItem[];
  kbConversationId: string | null;
  erpConversationId: string | null;
  turnOrder: string;
  image: string | null;
  pdf: PreparedPdf | null;
  aiNeedsMac: boolean;
  contextHint?: string;
  /** Custom bot chosen in the shell; its SOUL and tools apply on the ERP chat route. */
  botId?: string | null;
  /** Explicit route override (e.g. regenerate or "try ERP" button). */
  forceSource?: AiSource;
}

export interface StopRunResult {
  aborted: boolean;
  restoreDraft: string | null;
}

const ROUTE_TIMEOUT_MS = 3_000;
const MAX_SETTLED_RUNS = 8;

const ATTACHMENT_TAG_RE = /\n(?:\uD83D\uDCCE |\[(?:แนบรูปเอกสาร|Document image|(?:เอกสารแนบ|Attachment): [^\]]+)\]).*$/;

/** Removes the display attachment tag appended to a user bubble (supports both formal text tags and legacy emoji tags). */
export function stripAttachmentLabel(content: string): string {
  return content.replace(ATTACHMENT_TAG_RE, "");
}

export function isRunActive(run: ActiveChatRun | null | undefined): boolean {
  if (!run) return false;
  return run.status === "routing" || run.status === "searching" || run.status === "thinking" || run.status === "streaming";
}

const listeners = new Set<() => void>();
const runs = new Map<string, ActiveChatRun>();
const aliasToKey = new Map<string, string>();
const tokenBuffers = new Map<string, { text: string; frame: number; timer?: boolean; persistedAt: number }>();
// The run each chat view (scope and bot) shows, so the run keeps the view's pointers current after it unmounts.
const viewOwners = new Map<string, string>();
const runClients = new Map<string, QueryClient>();
// A failed turn can lose its empty reply. Bind only the processed image or OCR ID to the live file, outside JSON.
let sentDocuments = new WeakMap<StoredAttachmentRef, PreparedAttachment>();
export function preparedForResend(files: StoredAttachmentRef[]) {
  return files.length === 1 ? sentDocuments.get(files[0]) : undefined;
}

export function rememberChatScan(file: StoredAttachmentRef, id: string) {
  sentDocuments.set(file, { kind: "pdf", name: file.filename, pages: [], ocr_id: id });
}

const viewId = (botId: string | null, scope: string) => `${scope}|${botId ?? ""}`;
let runSeq = 0;
let snapshotVersion = 0;
let cachedSnapshot: ChatStreamStoreSnapshot = {
  version: 0,
  runs: new Map(),
  activeKeys: new Set(),
};

export const AI_NEW_CHAT_EVENT = "obserp:ai-new-chat";
export const AI_OPEN_CHAT_EVENT = "obserp:ai-open-chat";
export const AI_STREAMS_CHANGED_EVENT = "obserp:ai-streams-changed";

let prevActiveSignature = "";

function rebuildSnapshot() {
  snapshotVersion += 1;
  const active = new Set<string>();
  const pending: Array<{ key: string; title: string; source: "erp" | "kb" | "auto" }> = [];
  for (const [key, run] of runs) {
    if (isRunActive(run)) {
      active.add(key);
      if (!run.conversationId) pending.push({ key, title: run.title, source: run.source });
    }
  }
  cachedSnapshot = {
    version: snapshotVersion,
    runs: new Map(runs),
    activeKeys: active,
  };
  const sig = [...active].sort().join(",");
  if (sig !== prevActiveSignature) {
    prevActiveSignature = sig;
    if (typeof window !== "undefined" && typeof window.dispatchEvent === "function" && typeof CustomEvent === "function") {
      window.dispatchEvent(new CustomEvent(AI_STREAMS_CHANGED_EVENT, { detail: { activeKeys: [...active], pending } }));
    }
  }
}

function emit() {
  rebuildSnapshot();
  for (const listener of listeners) listener();
}

function resolveKey(key: string | null | undefined): string | null {
  if (!key) return null;
  let cur = key;
  let hops = 0;
  while (aliasToKey.has(cur) && hops < 8) {
    const next = aliasToKey.get(cur)!;
    if (next === cur) break;
    cur = next;
    hops += 1;
  }
  return cur;
}

function clearFrame(buf: { frame: number; timer?: boolean }) {
  if (!buf.frame) return;
  if (buf.timer) clearTimeout(buf.frame);
  else cancelAnimationFrame(buf.frame);
  buf.frame = 0;
}

export function setChatView(botId: string | null, scope: string, key: string | null) {
  if (key) viewOwners.set(viewId(botId, scope), key);
  else viewOwners.delete(viewId(botId, scope));
}

function ownsView(run: ActiveChatRun) {
  return resolveKey(viewOwners.get(viewId(run.botId, run.scope))) === run.runKey;
}

// While its view is closed the run keeps the stored pointers and the on-screen snapshot up to date.
function mirrorRun(run: ActiveChatRun) {
  if (!ownsView(run)) return;
  const { kbKey, erpKey, orderKey } = chatKeys(run.botId, run.scope);
  writeStored(kbKey, run.kbConversationId);
  writeStored(erpKey, run.erpConversationId);
  writeStored(orderKey, run.turnOrder || null);
  runClients.get(run.pendingUserMsgId)?.setQueryData(chatSnapshotKey(run.botId), {
    kb: run.kbConversationId,
    erp: run.erpConversationId,
    order: run.turnOrder,
    messages: run.messages,
  });
}

function persist(run: ActiveChatRun) {
  mirrorRun(run);
  return persistPending(run);
}

function cancelBuffer(key: string) {
  const buf = tokenBuffers.get(key);
  if (!buf) return;
  clearFrame(buf);
  tokenBuffers.delete(key);
}

function flushRunTokens(keyOrAlias: string): string {
  const key = resolveKey(keyOrAlias);
  if (!key) return "";
  const buf = tokenBuffers.get(key);
  if (!buf) return "";
  clearFrame(buf);
  const delta = buf.text;
  if (!delta) return "";
  buf.text = "";
  const run = runs.get(key);
  if (!run) return "";
  const idx = run.messages.findIndex((m) => m.id === run.pendingAssistantMsgId);
  if (idx < 0) return "";
  const target = run.messages[idx];
  const nextMessages = [...run.messages];
  nextMessages[idx] = { ...target, content: target.content + delta };
  const next = { ...run, messages: nextMessages, updatedAt: Date.now() };
  runs.set(key, next);
  emit();
  return delta;
}

// A hidden tab may suspend animation frames even with tokens in the buffer.
function flushPending(key: string) {
  flushRunTokens(key);
  const run = getChatRun(key);
  if (run) {
    persist(run);
    const buf = tokenBuffers.get(run.runKey);
    if (buf) buf.persistedAt = Date.now();
  }
}

function queueRunToken(keyOrAlias: string, delta: string, streamingLabel: string) {
  const key = resolveKey(keyOrAlias);
  if (!key || !delta) return;
  const run = runs.get(key);
  if (!run) return;
  if (run.status !== "streaming" || run.modelLoading) {
    runs.set(key, { ...run, status: "streaming", stageLabel: streamingLabel, modelLoading: false, updatedAt: Date.now() });
    emit();
  }
  let buf = tokenBuffers.get(key);
  if (!buf) {
    buf = { text: "", frame: 0, persistedAt: run.updatedAt };
    tokenBuffers.set(key, buf);
  }
  buf.text += delta;
  if (!buf.frame) {
    const flush = () => {
      flushRunTokens(key);
      const latest = getChatRun(key);
      if (latest && latest.updatedAt - buf.persistedAt >= 500) {
        persist(latest);
        buf.persistedAt = latest.updatedAt;
      }
    };
    // A hidden tab pauses animation frames; a short timer keeps the answer arriving.
    buf.timer = typeof document !== "undefined" && document.hidden === true;
    buf.frame = buf.timer ? (setTimeout(flush, 50) as unknown as number) : requestAnimationFrame(flush);
  }
}

function updateRun(keyOrAlias: string, updater: (run: ActiveChatRun) => ActiveChatRun): ActiveChatRun | null {
  const key = resolveKey(keyOrAlias);
  if (!key) return null;
  const current = runs.get(key);
  if (!current) return null;
  const next = updater(current);
  runs.set(key, next);
  emit();
  return next;
}

function relinkRunKey(oldKeyOrAlias: string, newKey: string, patch: Partial<ActiveChatRun>): ActiveChatRun | null {
  const currentKey = resolveKey(oldKeyOrAlias);
  if (!currentKey) return null;
  const current = runs.get(currentKey);
  if (!current) return null;
  if (currentKey === newKey) {
    const updated = { ...current, ...patch, updatedAt: Date.now() };
    runs.set(newKey, updated);
    persist(updated);
    emit();
    return updated;
  }
  forgetPending(current.botId, current.conversationId, current.scope, current.pendingUserMsgId);
  const buf = tokenBuffers.get(currentKey);
  if (buf) {
    tokenBuffers.delete(currentKey);
    tokenBuffers.set(newKey, buf);
  }
  runs.delete(currentKey);
  aliasToKey.set(currentKey, newKey);
  for (const [alias, target] of aliasToKey) {
    if (target === currentKey) aliasToKey.set(alias, newKey);
  }
  const updated: ActiveChatRun = { ...current, ...patch, runKey: newKey, updatedAt: Date.now() };
  runs.set(newKey, updated);
  persist(updated);
  emit();
  return updated;
}

function syncRunToQueryCache(queryClient: QueryClient, canErp: boolean, run: ActiveChatRun, bumpHistory = true) {
  const now = run.messages.at(-1)?.created_at;
  if (run.source === "kb" && run.kbConversationId) {
    const kbOnly = run.messages.filter((m): m is KbMessage & { source: "kb" } => m.source === "kb");
    if (kbOnly.length > 0) {
      queryClient.setQueryData(chatThreadCacheKey("kb", run.kbConversationId, run.botId), kbOnly);
    }
    const listKey = historyListQuery(canErp, run.botId).queryKey;
    const updatedAt = queryClient.getQueryState(listKey)?.dataUpdatedAt ?? 0;
    queryClient.setQueryData<ChatHistoryEntry[]>(
      listKey,
      (prev) =>
        upsertHistoryEntry(
          prev,
          {
            key: `kb:${run.kbConversationId}`,
            source: "kb",
            id: run.kbConversationId!,
            title: run.title,
            updated_at: now,
          },
          bumpHistory,
        ),
      { updatedAt },
    );
  } else if (run.source === "erp" && run.erpConversationId) {
    const erpOnly = run.messages.filter((m): m is ErpMessage & { source: "erp" } => m.source === "erp");
    if (erpOnly.length > 0) {
      queryClient.setQueryData(chatThreadCacheKey("erp", run.erpConversationId, run.botId), erpOnly);
    }
    const listKey = historyListQuery(canErp, run.botId).queryKey;
    const updatedAt = queryClient.getQueryState(listKey)?.dataUpdatedAt ?? 0;
    queryClient.setQueryData<ChatHistoryEntry[]>(
      listKey,
      (prev) =>
        upsertHistoryEntry(
          prev,
          {
            key: `erp:${run.erpConversationId}`,
            source: "erp",
            id: run.erpConversationId!,
            title: run.title,
            updated_at: now,
          },
          bumpHistory,
        ),
      { updatedAt },
    );
  }
}

export function pruneSettledRuns(keepKey?: string | null) {
  const resolvedKeep = resolveKey(keepKey);
  const settled = [...runs.entries()]
    .filter(([k, r]) => !isRunActive(r) && k !== resolvedKeep)
    .sort((a, b) => b[1].updatedAt - a[1].updatedAt);
  if (settled.length <= MAX_SETTLED_RUNS) return;
  let removed = false;
  for (const [key, run] of settled.slice(MAX_SETTLED_RUNS)) {
    runClients.delete(run.pendingUserMsgId);
    cancelBuffer(key);
    runs.delete(key);
    for (const [alias, target] of aliasToKey) {
      if (target === key) aliasToKey.delete(alias);
    }
    removed = true;
  }
  if (removed) emit();
}

export function getChatRun(keyOrAlias: string | null | undefined): ActiveChatRun | null {
  const key = resolveKey(keyOrAlias);
  return key ? (runs.get(key) ?? null) : null;
}

export function getRunFromSnapshot(snap: ChatStreamStoreSnapshot, keyOrAlias: string | null | undefined): ActiveChatRun | null {
  const key = resolveKey(keyOrAlias);
  return key ? (snap.runs.get(key) ?? null) : null;
}

export function findActiveRunByConv(kbId: string | null, erpId: string | null, botId: string | null = null, scope = ""): ActiveChatRun | null {
  if (kbId) {
    const r = runs.get(scopedRunKey(`kb:${kbId}`, botId));
    if (r && r.botId === botId && r.scope === scope && isRunActive(r)) return r;
  }
  if (erpId) {
    const r = runs.get(scopedRunKey(`erp:${erpId}`, botId));
    if (r && r.botId === botId && r.scope === scope && isRunActive(r)) return r;
  }
  // The view's own run, still running or settled while the view was closed: a new chat has no key to match.
  const owner = getChatRun(viewOwners.get(viewId(botId, scope)));
  if (!owner || owner.botId !== botId || owner.scope !== scope) return null;
  const same = (owner.kbConversationId === kbId && owner.erpConversationId === erpId)
    || ((owner.startedFromKbId ?? null) === kbId && (owner.startedFromErpId ?? null) === erpId);
  return same ? owner : null;
}

export function stopChatRun(keyOrAlias: string | null | undefined): StopRunResult {
  const key = resolveKey(keyOrAlias);
  if (!key) return { aborted: false, restoreDraft: null };
  const current = runs.get(key);
  if (!current || !isRunActive(current)) return { aborted: false, restoreDraft: null };

  const wasRouting = current.status === "routing";
  flushPending(key);
  cancelBuffer(key);
  const latest = runs.get(key) ?? current;
  latest.abortController.abort();

  let nextMessages = latest.messages;
  let restoreDraft: string | null = null;
  if (wasRouting) {
    nextMessages = latest.messages.filter((m) => m.id !== latest.pendingUserMsgId && m.id !== latest.pendingAssistantMsgId);
    if (!latest.replay && latest.messages.find(m => m.id === latest.pendingUserMsgId)?.voice === false) restoreDraft = latest.originalQuestion;
  } else {
    const assistant = latest.messages.find((m) => m.id === latest.pendingAssistantMsgId);
    if (assistant && !assistant.content.trim()) {
      nextMessages = latest.messages.filter((m) => m.id !== latest.pendingAssistantMsgId);
    }
  }

  runs.set(key, {
    ...latest,
    status: "aborted",
    stageLabel: "",
    modelLoading: false,
    messages: nextMessages,
    updatedAt: Date.now(),
  });
  emit();
  return { aborted: true, restoreDraft };
}

export function abortAndRemoveRun(keyOrAlias: string | null | undefined) {
  const key = resolveKey(keyOrAlias);
  if (!key) return;
  const run = runs.get(key);
  if (run) {
    if (isRunActive(run)) flushPending(key);
    cancelBuffer(key);
    run.abortController.abort();
    runs.delete(key);
    for (const [alias, target] of aliasToKey) {
      if (target === key) aliasToKey.delete(alias);
    }
    emit();
  }
}

export function resetChatStreamStore() {
  clearDrafts();
  sentDocuments = new WeakMap();
  // AuthGate may already have wiped storage and query caches. Discard the last frame on sign-out.
  for (const [key, run] of runs) {
    cancelBuffer(key);
    run.abortController.abort();
  }
  runs.clear();
  aliasToKey.clear();
  tokenBuffers.clear();
  viewOwners.clear();
  runClients.clear();
  emit();
}

export const chatStreamStore = {
  subscribe(listener: () => void) {
    listeners.add(listener);
    return () => {
      listeners.delete(listener);
    };
  },
  getSnapshot(): ChatStreamStoreSnapshot {
    return cachedSnapshot;
  },
};

export function useChatStreamSnapshot(): ChatStreamStoreSnapshot {
  return useSyncExternalStore(chatStreamStore.subscribe, chatStreamStore.getSnapshot, chatStreamStore.getSnapshot);
}

// Clear all in-flight background runs if the session becomes unauthorized (sign-out / HTTP 401).
let authListenerBound = false;
function ensureAuthCleanupListener() {
  if (authListenerBound || typeof window === "undefined" || typeof window.addEventListener !== "function") return;
  authListenerBound = true;
  window.addEventListener(UNAUTHORIZED_EVENT, () => resetChatStreamStore());
}

function appendOrderStr(order: string, source: AiSource): string {
  return (order + (source === "kb" ? "k" : "e")).slice(-400);
}

export function startChatRun(params: StartChatRunParams): string {
  ensureAuthCleanupListener();
  const {
    canErp,
    tx,
    mode,
    question,
    baseMessages,
    kbConversationId,
    erpConversationId,
    turnOrder,
    image,
    pdf,
    aiNeedsMac,
    forceSource,
    botId,
  } = params;

  const initialSource: AiSource = forceSource ?? (image || pdf || (botId && canErp) ? "erp" : routeQuestion(question, mode, canErp));
  const needsAutoRoute =
    !forceSource &&
    initialSource === "kb" &&
    mode === "auto" &&
    canErp &&
    !aiNeedsMac &&
    !image &&
    !pdf &&
    !isInstantKbFastPath(question);

  const stamp = Date.now();
  const seq = ++runSeq;
  const controller = new AbortController();
  const userMsgId = `msg-${stamp}-${seq}-u`;
  const assistantMsgId = `msg-${stamp}-${seq}-a`;
  const userContent = image
    ? `${question}\n[${tx("แนบรูปเอกสาร", "Document image")}]`
    : pdf
      ? `${question}\n[${tx(`เอกสารแนบ: ${pdf.name}`, `Attachment: ${pdf.name}`)}]`
      : question;

  const initialRunKey =
    !needsAutoRoute && initialSource === "kb" && kbConversationId
      ? scopedRunKey(`kb:${kbConversationId}`, botId)
      : !needsAutoRoute && initialSource === "erp" && erpConversationId
        ? scopedRunKey(`erp:${erpConversationId}`, botId)
        : `pending:${seq}`;

  // If the same conversation already has a settled entry, reuse its key cleanly.
  cancelBuffer(initialRunKey);

  const userMsg: ChatItem =
    initialSource === "erp"
      ? { id: userMsgId, source: "erp", role: "user", content: userContent }
      : { id: userMsgId, source: "kb", role: "user", content: userContent };

  if (params.attachments?.length) userMsg.attachments = params.attachments;
  userMsg.voice = params.voice === true;

  const assistantMsg: ChatItem =
    initialSource === "erp"
      ? { id: assistantMsgId, source: "erp", role: "assistant", content: "", tool_events: [], image: image ?? undefined }
      : { id: assistantMsgId, source: "kb", role: "assistant", content: "" };

  const status: ChatRunStatus = needsAutoRoute ? "routing" : initialSource === "kb" ? "searching" : "thinking";
  const stageLabel = needsAutoRoute
    ? tx("กำลังคิด…", "Thinking…")
    : initialSource === "kb"
      ? tx("กำลังค้นหาข้อมูล…", "Searching knowledge base…")
      : tx("กำลังคิด…", "Thinking…");

  const nextOrder = needsAutoRoute ? turnOrder : appendOrderStr(turnOrder, initialSource);
  const initialRun: ActiveChatRun = {
    runKey: initialRunKey,
    scope: params.scope ?? "",
    replay: params.replay,
    checkingSave: true,
    botId: botId ?? null,
    source: needsAutoRoute ? "auto" : initialSource,
    conversationId: !needsAutoRoute ? (initialSource === "kb" ? kbConversationId : erpConversationId) : null,
    kbConversationId,
    erpConversationId,
    turnOrder: nextOrder,
    title: question.trim().slice(0, 60),
    status,
    stageLabel,
    messages: [...baseMessages, userMsg, assistantMsg],
    abortController: controller,
    updatedAt: Date.now(),
    modelLoading: false,
    stagedInChat: false,
    error: null,
    erpRefusal: null,
    aiNeedsMac: false,
    unansweredQuestion: null,
    pendingUserMsgId: userMsgId,
    pendingAssistantMsgId: assistantMsgId,
    originalQuestion: question,
    startedFromKbId: kbConversationId,
    startedFromErpId: erpConversationId,
  };

  runs.set(initialRunKey, initialRun);
  runClients.set(userMsgId, params.queryClient);
  setChatView(initialRun.botId, initialRun.scope, initialRunKey);
  persist(initialRun);
  emit();

  const onVisibility = () => {
    if (getChatRun(initialRunKey)?.pendingUserMsgId === userMsgId) flushPending(initialRunKey);
  };
  const doc = typeof document === "undefined" ? null : document;
  doc?.addEventListener?.("visibilitychange", onVisibility);
  // A spoken turn can be awaiting its route or conversation id when the connection drops.
  const stopWatching = params.voice ? onlineManager.subscribe(online => {
    if (!online && getChatRun(initialRunKey)?.abortController === controller) stopChatRun(initialRunKey);
  }) : undefined;

  void executeRun(initialRunKey, {
    ...params,
    initialSource,
    needsAutoRoute,
    userMsgId,
    assistantMsgId,
    userContent,
  }).finally(() => {
    stopWatching?.();
    doc?.removeEventListener?.("visibilitychange", onVisibility);
    // Reconciliation persists the last frame immediately for EOF, errors and aborts.
    const saving = reconcileRun(initialRunKey, userMsgId, params.queryClient, canErp);
    pruneSettledRuns();
    return saving;
  });

  return initialRunKey;
}

async function executeRun(
  initialKey: string,
  ctx: StartChatRunParams & {
    initialSource: AiSource;
    needsAutoRoute: boolean;
    userMsgId: string;
    assistantMsgId: string;
    userContent: string;
  },
) {
  const { queryClient, canErp, admin, locale, tx, question, baseMessages, image, pdf, contextHint, botId, userMsgId, assistantMsgId, userContent } = ctx;
  const run0 = getChatRun(initialKey);
  if (!run0) return;
  const controller = run0.abortController;

  let chosen: AiSource = ctx.initialSource;

  if (ctx.needsAutoRoute) {
    const routeController = new AbortController();
    let timedOut = false;
    const onParentAbort = () => routeController.abort();
    controller.signal.addEventListener("abort", onParentAbort, { once: true });
    const timer = setTimeout(() => {
      timedOut = true;
      routeController.abort();
    }, ROUTE_TIMEOUT_MS);
    try {
      chosen = await askRoute(question, routeController.signal);
    } finally {
      clearTimeout(timer);
      controller.signal.removeEventListener("abort", onParentAbort);
    }
    if (controller.signal.aborted && !timedOut) return;

    const current = getChatRun(initialKey);
    if (!current || current.status === "aborted") return;
    const nextOrder = appendOrderStr(current.turnOrder, chosen);
    const updatedMessages: ChatItem[] =
      chosen === "erp"
        ? current.messages.map((m) => {
            if (m.id === userMsgId) return { id: userMsgId, source: "erp", role: "user", content: userContent, attachments: m.attachments, voice: m.voice };
            if (m.id === assistantMsgId) return { id: assistantMsgId, source: "erp", role: "assistant", content: "", tool_events: [] };
            return m;
          })
        : current.messages;

    const targetExistingId = chosen === "erp" ? current.erpConversationId : current.kbConversationId;
    const targetKey = targetExistingId ? scopedRunKey(`${chosen}:${targetExistingId}`, botId) : current.runKey;
    relinkRunKey(initialKey, targetKey, {
      source: chosen,
      conversationId: targetExistingId,
      turnOrder: nextOrder,
      status: chosen === "kb" ? "searching" : "thinking",
      stageLabel: chosen === "kb" ? tx("กำลังค้นหาข้อมูล…", "Searching knowledge base…") : tx("กำลังคิด…", "Thinking…"),
      messages: updatedMessages,
    });
  }

  if (chosen === "kb") {
    await executeKbRun(initialKey, { queryClient, canErp, tx, question, assistantMsgId, controller });
  } else {
    await executeErpRun(initialKey, {
      queryClient,
      canErp,
      admin,
      locale,
      tx,
      question,
      baseMessages,
      image,
      pdf,
      contextHint,
      botId,
      userMsgId,
      assistantMsgId,
      controller,
    });
  }
}

async function executeKbRun(
  keyRef: string,
  opts: {
    queryClient: QueryClient;
    canErp: boolean;
    tx: Tx;
    question: string;
    assistantMsgId: string;
    controller: AbortController;
  },
) {
  const { queryClient, canErp, tx, question, assistantMsgId, controller } = opts;
  const startRun = getChatRun(keyRef);
  if (!startRun) return;
  let convId = startRun.kbConversationId;
  // The room key can be reused after "done", while the old stream is still draining.
  const ownsTurn = () => getChatRun(keyRef)?.abortController === controller;

  const claimKb = (id: string, title?: string) => {
    if (!id || !ownsTurn()) return;
    const key = scopedRunKey(`kb:${id}`, startRun.botId);
    const owner = getChatRun(key);
    if (owner && owner.abortController !== controller) throw new Error("Chat receipt belongs to another turn");
    convId = id;
    const updated = relinkRunKey(keyRef, key, {
      source: "kb",
      conversationId: id,
      kbConversationId: id,
      title: (title || question).trim().slice(0, 60),
    });
    if (updated) syncRunToQueryCache(queryClient, canErp, updated, true);
  };

  if (convId) {
    syncRunToQueryCache(queryClient, canErp, startRun, true);
  }

  const streamingLabel = tx("กำลังตอบ…", "Answering…");

  try {
    const user = startRun.messages.find(m => m.id === startRun.pendingUserMsgId);
    await streamKbAsk(
      question,
      convId,
      {
        onConversation: (id, title) => {
          claimKb(id, title);
        },
        onStatus: (stage, label) => {
          if (!ownsTurn()) return;
          const nextLabel =
            label ||
            (stage === "searching" || stage === "retrieving"
              ? tx("กำลังค้นหาข้อมูล…", "Searching knowledge base…")
              : stage === "streaming" || stage === "answering"
                ? streamingLabel
                : tx("กำลังคิด…", "Thinking…"));
          updateRun(keyRef, (r) => ({
            ...r,
            status: stage === "streaming" ? "streaming" : "searching",
            stageLabel: nextLabel,
            updatedAt: Date.now(),
          }));
        },
        onToken: (delta) => {
          if (!ownsTurn()) return;
          queueRunToken(keyRef, delta, streamingLabel);
        },
        onDone: (res) => {
          if (!ownsTurn()) return;
          flushRunTokens(keyRef);
          if (res.conversation_id) claimKb(res.conversation_id);
          const finalMsg: ChatItem = { ...askResponseToMessage(res), source: "kb" };
          const finished = updateRun(keyRef, (r) => ({
            ...r,
            source: "kb",
            saveConfirmed: res.saved,
            conversationId: res.conversation_id || r.kbConversationId,
            kbConversationId: res.conversation_id || r.kbConversationId,
            status: "done",
            stageLabel: "",
            messages: r.messages.map(m => m.id === assistantMsgId ? finalMsg : m.id === r.pendingUserMsgId ? { ...m, created_at: res.user_created_at } : m),
            updatedAt: Date.now(),
          }));
          if (finished) {
            persist(finished);
            syncRunToQueryCache(queryClient, canErp, finished, true);
          }
        },
      },
      controller.signal,
      startRun.botId,
      user?.attachments,
      user?.voice,
    );
    // Ensure run is marked done if streamKbAsk returned cleanly.
    if (!ownsTurn()) return;
    const after = getChatRun(keyRef);
    if (after && isRunActive(after)) {
      flushRunTokens(keyRef);
      const finished = updateRun(keyRef, (r) => ({ ...r, status: "done", stageLabel: "", updatedAt: Date.now() }));
      if (finished) syncRunToQueryCache(queryClient, canErp, finished, true);
    }
  } catch (err) {
    if (!ownsTurn()) return;
    flushRunTokens(keyRef);
    if (controller.signal.aborted) return;
    const error = err instanceof Error ? err : new Error(String(err));
    const needsMac = askNeedsMac(error);
    updateRun(keyRef, (r) => ({
      ...r,
      status: "error",
      stageLabel: "",
      error,
      aiNeedsMac: needsMac,
      unansweredQuestion: needsMac ? question : null,
      messages: r.messages.filter((m) => !(m.id === assistantMsgId && !m.content.trim())),
      updatedAt: Date.now(),
    }));
  } finally {
    if (ownsTurn()) {
      flushRunTokens(keyRef);
      const key = resolveKey(keyRef);
      if (key) cancelBuffer(key);
      // A claimed chat is already in the cached list; refetch it only when the stream never named one.
      void queryClient.invalidateQueries({ queryKey: historyListQuery(canErp, startRun.botId).queryKey, refetchType: convId ? "none" : "active" });
    }
  }
}

async function executeErpRun(
  keyRef: string,
  opts: {
    queryClient: QueryClient;
    canErp: boolean;
    admin: boolean;
    locale: string;
    tx: Tx;
    question: string;
    baseMessages: ChatItem[];
    image: string | null;
    pdf: PreparedPdf | null;
    contextHint?: string;
    botId?: string | null;
    userMsgId: string;
    assistantMsgId: string;
    controller: AbortController;
  },
) {
  const { queryClient, canErp, admin, locale, tx, question, baseMessages, image, pdf, contextHint, botId, userMsgId, assistantMsgId, controller } = opts;
  const startRun = getChatRun(keyRef);
  if (!startRun) return;
  let convId = startRun.erpConversationId;
  let answered = false;
  let finalResults: ChatSearchResult[] | undefined;
  let changedThread = false;
  const ownsTurn = () => getChatRun(keyRef)?.abortController === controller;
  let pendingForget = null as ErpMessage["forget"] | null;
  const streamingLabel = tx("กำลังตอบ…", "Answering…");

  const patchAssistant = (patch: (m: ErpMessage) => Partial<ErpMessage>) => {
    updateRun(keyRef, (r) => {
      const idx = r.messages.findIndex((m) => m.id === assistantMsgId);
      if (idx < 0) return r;
      const target = r.messages[idx];
      if (target.source !== "erp" || target.role !== "assistant") return r;
      const nextMessages = [...r.messages];
      nextMessages[idx] = { ...target, ...patch(target) };
      return { ...r, messages: nextMessages, updatedAt: Date.now() };
    });
  };

  const claimErp = (id: string, title?: string) => {
    if (!id || !ownsTurn()) return;
    const key = scopedRunKey("erp:" + id, botId);
    const owner = getChatRun(key);
    if (owner && owner.abortController !== controller) throw new Error("Chat receipt belongs to another turn");
    if (convId && convId !== id) changedThread = true;
    convId = id;
    const updated = relinkRunKey(keyRef, key, {
      source: "erp",
      conversationId: id,
      erpConversationId: id,
      title: (title || question).trim().slice(0, 60),
    });
    if (updated) syncRunToQueryCache(queryClient, canErp, updated, true);
  };

  try {
    void modelColdStart().then((cold) => {
      if (cold && !answered && !controller.signal.aborted && ownsTurn()) {
        updateRun(keyRef, (r) => (isRunActive(r) ? { ...r, modelLoading: true, updatedAt: Date.now() } : r));
      }
    });

    if (!convId) {
      try {
        const created = (await createAIConversation(question.slice(0, 60), botId)).item;
        if (controller.signal.aborted) return;
        if (created?.id) claimErp(created.id, created.title);
      } catch (error) {
        // Chat can still create the conversation. Only its receipt or history proves it was saved.
        if (controller.signal.aborted) return;
        console.warn("[ai-chat] Could not create conversation", error);
        convId = null;
      }
    } else {
      syncRunToQueryCache(queryClient, canErp, startRun, true);
    }

    if (controller.signal.aborted) return;

    const erpHistory = baseMessages.filter((m) => m.source === "erp").map((m) => ({ role: m.role, content: m.content }));
    const advanced = admin ? readAiAdminSettings() : null;
    const user = startRun.messages.find(m => m.id === userMsgId);
    const file = user?.attachments?.length === 1 ? user.attachments[0] : undefined;
    let ocrId = pdf?.ocr_id;
    if (pdf && ocrId == null) {
      // A stored PDF must be read from the server's verified file, never from client-rendered pages.
      const scan = file?.content_type === "application/pdf"
        ? await scanChatAttachment(file, convId ?? "", botId ?? null, undefined, controller.signal)
        : await scanPdf(pdf, "accounting", () => !controller.signal.aborted);
      if (controller.signal.aborted || !ownsTurn()) return;
      ocrId = scan.id;
      if (ocrId) void refreshOcrQueue(queryClient);
    }
    if (controller.signal.aborted) return;
    if (ocrId) patchAssistant(() => ({ ocr_id: ocrId, doc: pdf?.name }));

    if (file && ocrId) {
      rememberChatScan(file, ocrId);
    } else if (file?.content_type.startsWith("image/") && image) {
      sentDocuments.set(file, { kind: "image", name: file.filename, dataUrl: image });
    }
    await streamAIChat(
      {
        conversation_id: convId ?? undefined,
        model: advanced?.model || undefined,
        scope: advanced?.scope ?? "erp",
        use_rag: advanced?.rag ?? true,
        replay: startRun.replay || undefined,
        use_memory: startRun.replay ? false : advanced?.memory ?? true,
        use_tools: advanced ? advanced.scope === "erp" : true,
        attachment_ids: user?.attachments?.map(file => file.id),
        voice_input: user?.voice || undefined,
        // A stored photo is already verified on the server. Keep the local copy for preview and resend only.
        image_base64: ocrId || user?.attachments?.length ? undefined : image ?? undefined,
        ocr_context_id: ocrId,
        message: contextHint ? `[Context: ${contextHint}] ${question}` : question,
        history: erpHistory,
        bot_id: botId ?? undefined,
      },
      {
        signal: controller.signal,
        onEvent: (ev) => {
          if (controller.signal.aborted || !ownsTurn()) return;
          // A later frame supersedes the receipt. Publish only after a clean end of stream.
          finalResults = undefined;
          if (ev.type === "conversation" && ev.conversation_id) {
            claimErp(ev.conversation_id, ev.title);
            return;
          }
          if (ev.type === "status" || ev.type === "queue") {
            patchAssistant(() => ({ queue_position: ev.type === "queue" ? ev.position : undefined }));
            return;
          }
          answered = true;
          if (ev.type === "token") {
            queueRunToken(keyRef, ev.delta, streamingLabel);
            return;
          }
          flushRunTokens(keyRef);
          updateRun(keyRef, (r) => (r.modelLoading ? { ...r, modelLoading: false, updatedAt: Date.now() } : r));
          if (ev.type === "tool_call") {
            patchAssistant((m) => ({ tool_events: [...(m.tool_events ?? []), { name: ev.name, status: "running" }] }));
          } else if (ev.type === "tool_result") {
            patchAssistant((m) => {
              const list = [...(m.tool_events ?? [])];
              const at = list.findIndex((t) => t.name === ev.name && t.status === "running");
              const done = { name: ev.name, status: ev.ok ? "done" : "error", summary: ev.summary } as const;
              if (at >= 0) list[at] = done;
              else list.push(done);
              return { tool_events: list };
            });
          } else if (ev.type === "approval_event" && ev.action === "staged") {
            const reminder = ev.approval?.action_type === "create_reminder";
            updateRun(keyRef, (r) => ({ ...r, stagedInChat: true, updatedAt: Date.now() }));
            patchAssistant(() => ({ content: "", ...(reminder ? { reminder } : {}) }));
          } else if (ev.type === "approval_event" && ev.message) {
            patchAssistant(() => ({ review: { message: ev.message!, fields: ev.fields ?? {} } }));
          } else if (ev.type === "memory_event" && ev.action === "forget_pending" && ev.confirm_token) {
            const items = Array.isArray(ev.candidates) ? ev.candidates.map((c) => c?.content) : [];
            const whole = items.every((c): c is string => typeof c === "string" && c.trim() !== "");
            pendingForget = { token: ev.confirm_token, items: whole ? items : [], conversation_id: convId ?? "" };
          } else if (ev.type === "truncated") {
            patchAssistant(() => ({ truncated: true }));
          } else if (ev.type === "context_trimmed") {
            patchAssistant(() => ({ context_trimmed: true }));
          } else if (ev.type === "meta" && ev.graph_vector_hits?.length) {
            patchAssistant(() => ({ graph_vector_hits: ev.graph_vector_hits ?? [], graph_vector_edges: ev.graph_vector_edges ?? [] }));
          } else if (ev.type === "done") {
            if (ev.bot_id && ev.bot_id !== botId) throw new Error("Unexpected bot in chat receipt");
            if (ev.conversation_id && ev.conversation_id !== convId) claimErp(ev.conversation_id);
            if (ev.message_id) patchAssistant(() => ({ server_message_id: ev.message_id }));
            if (ev.partial) patchAssistant(() => ({ partial: true }));
            if (canErp && !changedThread && (ev.saved === undefined || ev.saved === true) && ev.reply_source !== "no_access"
              && (ev.bot_id ?? "") === (botId ?? "") && (ev.conversation_id ?? convId) === convId) {
              finalResults = searchResults(ev.rag_hits);
            }
            const forget = pendingForget?.items.length ? pendingForget : null;
            if (forget) pendingForget = null;
            if (forget || ev.reply_source?.startsWith("memory_")) {
              patchAssistant(() => ({
                ...(forget ? { forget } : {}),
                ...(ev.reply_source?.startsWith("memory_") ? { verbatim: true } : {}),
              }));
            }
            if (ev.saved !== undefined) {
              const received = updateRun(keyRef, (r) => ({
                ...r,
                saveConfirmed: ev.saved,
                messages: r.messages.map((m) =>
                  m.source === "erp" && (m.id === userMsgId || m.id === assistantMsgId) ? { ...m, saved: ev.saved, created_at: m.id === userMsgId ? ev.user_created_at : ev.created_at } : m,
                ),
                updatedAt: Date.now(),
              }));
              if (received) persist(received);
            }
          } else if (ev.type === "error") {
            flushPending(keyRef);
            updateRun(keyRef, (r) => ({
              ...r,
              error: { code: ev.code },
              updatedAt: Date.now(),
            }));
          }
        },
      },
    );

    if (controller.signal.aborted || !ownsTurn()) return;
    flushRunTokens(keyRef);
    const finished = updateRun(keyRef, (r) => ({
      ...r,
      messages: !finalResults?.length || r.error || r.stagedInChat ? r.messages : r.messages.map(m => {
        if (m.id !== assistantMsgId || m.source !== "erp" || m.role !== "assistant" || !m.content.trim()
          || m.partial || m.truncated || m.review || m.verbatim) return m;
        // Snapshots and thread caches are JSON-persisted. Only this in-memory reply owns the results.
        return Object.defineProperty({ ...m }, "rag_hits", { value: finalResults, enumerable: false });
      }),
      status: r.error ? "error" : "done",
      stageLabel: "",
      modelLoading: false,
      updatedAt: Date.now(),
    }));
    if (finished) syncRunToQueryCache(queryClient, canErp, finished, true);
  } catch (err) {
    if (!ownsTurn()) return;
    flushRunTokens(keyRef);
    const refused = refusalText(err, locale === "th");
    if (refused) {
      updateRun(keyRef, (r) => ({
        ...r,
        status: "error",
        stageLabel: "",
        modelLoading: false,
        erpRefusal: refused,
        updatedAt: Date.now(),
      }));
    } else if (!controller.signal.aborted) {
      updateRun(keyRef, (r) => ({
        ...r,
        status: "error",
        stageLabel: "",
        modelLoading: false,
        error: err instanceof Error ? err : new Error("Chat request failed"),
        updatedAt: Date.now(),
      }));
    }
  } finally {
    answered = true;
    // Sign-out clears runClients. Never send an old confirmation token in a new session.
    if (runClients.get(userMsgId) === queryClient) {
      if (pendingForget) void confirmBulkForget(pendingForget.token, pendingForget.conversation_id, false).catch(() => {});
      void queryClient.invalidateQueries({ queryKey: ["ai-harness", "approvals"] });
    }
    if (ownsTurn()) {
      flushRunTokens(keyRef);
      const key = resolveKey(keyRef);
      if (key) cancelBuffer(key);
      const latest = getChatRun(keyRef);
      if (latest?.erpConversationId) syncRunToQueryCache(queryClient, canErp, latest, false);
      void queryClient.invalidateQueries({ queryKey: historyListQuery(canErp, startRun.botId).queryKey, refetchType: latest?.erpConversationId ? "none" : "active" });
    }
  }
}

// A cancelled HTTP response does not imply that the server cancelled the save.
async function reconcileRun(key: string, turn: string, client: QueryClient, canErp: boolean) {
  const run = getChatRun(key);
  if (!run || run.pendingUserMsgId !== turn || !run.checkingSave) return;
  const pending = persist(run);
  const { botId, conversationId: id, source } = run;
  let reply: ChatItem | undefined;
  let checked = false;
  if (!run.saveConfirmed && id && source !== "auto" && pending?.turn === turn) {
    try {
      const messages: ChatItem[] = source === "kb"
        ? (await loadKbConversation(id, botId)).map(m => ({ ...m, source: "kb" }))
        : ((await fetchAIConversation(id, botId))?.messages ?? []).map((m, i) => ({
            ...m, id: id + "-" + i, source: "erp", saved: true,
          }));
      reply = savedReply(messages, pending);
      checked = true;
    } catch {
      // A failed read cannot disprove a save. Keep the local copy for the next refresh.
    }
  }
  if (getChatRun(key)?.pendingUserMsgId !== turn) return;
  const warn = !reply && (run.saveConfirmed === false || (!run.saveConfirmed && run.status === "error" && (checked || !id)));
  const finished = updateRun(key, r => {
    const messages = r.messages
      .filter(m => !warn || m.id !== r.pendingAssistantMsgId || !!m.content.trim())
      .map(m => m.id !== turn ? m : reply ? { ...m, saved: true, unsaved: false } : warn ? { ...m, unsaved: true } : m);
    if (reply) messages.splice(messages.findIndex(m => m.id === turn) + 1, 1, reply);
    return {
      ...r, messages, checkingSave: false,
      ...(reply ? { saveConfirmed: true, status: "done", error: null, aiNeedsMac: false } : {}),
    };
  });
  if (finished) {
    persist(finished);
    syncRunToQueryCache(client, canErp, finished, false);
  }
}
