import { readStored, writeStored, type AiSource } from "../../lib/aiChat";
import type { ActiveChatRun, ChatItem } from "./chatStreamStore";

// Only the unfinished text turn belongs on disk. Never persist attachment bytes, tool inputs or history.
interface PendingTurn {
  scope: string;
  source: AiSource;
  turn: string;
  question: string;
  answer: string;
  previous: number;
  failed?: boolean;
  voice?: boolean;
}

const key = (botId: string | null, id: string | null) => `obserp:pending-chat:${botId ?? "default"}:${id ?? "new"}`;

export function readPending(botId: string | null, id: string | null, scope: string): PendingTurn | null {
  try {
    const p = JSON.parse(readStored(key(botId, id)) ?? "null");
    if (p?.scope === scope && (p.source === "erp" || p.source === "kb") && typeof p.turn === "string"
      && typeof p.question === "string" && typeof p.answer === "string" && Number.isInteger(p.previous)) return p;
  } catch { /* Ignore an incomplete record. */ }
  return null;
}

export function forgetPending(botId: string | null, id: string | null, scope: string, turn?: string) {
  const pending = readPending(botId, id, scope);
  if (pending && (!turn || pending.turn === turn)) writeStored(key(botId, id), null);
}

export function persistPending(run: ActiveChatRun) {
  const { botId, conversationId, pendingUserMsgId: turn, scope } = run;
  const index = run.messages.findIndex(m => m.id === turn);
  if (index < 0 || run.saveConfirmed) {
    forgetPending(botId, conversationId, scope, turn);
    return;
  }
  const user = run.messages[index];
  const record: PendingTurn = {
    scope, turn, source: user.source, question: user.content,
    failed: user.unsaved === true,
    voice: user.voice,
    answer: run.messages[index + 1]?.content ?? "",
    previous: run.messages.slice(0, index).filter(m => m.source === user.source && m.role === "user").length,
  };
  writeStored(key(botId, conversationId), JSON.stringify(record));
  return record;
}

// A repeated question in an earlier turn must never acknowledge this one.
export function savedReply(messages: ChatItem[], pending: PendingTurn) {
  let previous = pending.previous;
  const index = messages.findIndex(m => m.role === "user" && previous-- === 0);
  const prompt = messages[index]?.content;
  if (index < 0 || messages[index].voice !== pending.voice ||
    (prompt !== pending.question && !pending.question.startsWith(prompt + "\n[") && !prompt.endsWith("] " + pending.question))) return;
  // A typed confirmation and a spoken request can be identical without being retries.
  let next = index + 1;
  while (messages[next]?.role === "user" && messages[next].content === prompt && messages[next].voice === pending.voice) next++;
  const answer = messages[next];
  if (answer?.role === "assistant" && answer.content.trim()) return answer;
}

export function recoverPending(messages: ChatItem[], botId: string | null, id: string | null, scope: string, source: AiSource): ChatItem[] {
  const pending = readPending(botId, id, scope);
  if (!pending || pending.source !== source) return messages;
  if (savedReply(messages, pending)) {
    forgetPending(botId, id, scope, pending.turn);
    return messages;
  }
  const next = [...messages];
  while (next.at(-1)?.role === "user" && next.at(-1)?.content === pending.question && next.at(-1)?.voice === pending.voice) next.pop();
  next.push({ source, id: pending.turn, role: "user", content: pending.question, unsaved: pending.failed === true, voice: pending.voice });
  if (pending.answer) next.push({ source, id: pending.turn + "-reply", role: "assistant", content: pending.answer });
  return next;
}

// The unsent composer text of each chat outlives the page in memory and in this tab's sessionStorage.
const drafts = new Map<string, string>();
const draftStorageKey = (key: string) => `obserp:chat-draft:${key}`;

export function readDraft(key: string): string {
  if (drafts.has(key)) return drafts.get(key)!;
  try {
    return window.sessionStorage.getItem(draftStorageKey(key)) ?? "";
  } catch {
    return "";
  }
}

/** Tests and a fresh session start with no in-memory drafts. */
export function clearDrafts() {
  drafts.clear();
}

export function writeDraft(key: string, text: string) {
  if (text) drafts.set(key, text);
  else drafts.delete(key);
  try {
    if (text) window.sessionStorage.setItem(draftStorageKey(key), text);
    else window.sessionStorage.removeItem(draftStorageKey(key));
  } catch {
    /* Private mode or a full quota keeps the in-memory copy only. */
  }
}
