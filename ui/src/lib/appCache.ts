import type { Query, QueryClient, QueryKey } from "@tanstack/react-query";
import { UNAUTHORIZED_EVENT } from "./api";

/**
 * Keeps a few small, safe query results across reloads, so chats, bots and ERP lists paint at once and then
 * revalidate. One IndexedDB store mirrored by a Map read synchronously at start. Entries belong to one
 * [org, user, site] scope: a scope switch, a 401 or clearAppCache() wipes everything. Without IndexedDB the
 * Map alone lasts for the page's lifetime.
 */
const DB_NAME = "obserp-app-cache-v1";
const STORE = "entries";
const MAX_ENTRIES = 60;
const MAX_CHARS = 2_000_000;
const TTL_MS = 24 * 60 * 60_000;
const FLUSH_MS = 250;

const PERSISTED: QueryKey[] = [
  ["ai-chat", "snapshot"],
  ["ai-chat", "thread"],
  // Titles can quote files even when summaries omit the attachment references.
  ["ai", "bots"],
  ["kb", "suggestions"],
  ["workspace", "brand"],
  ["ai", "status"],
  ["library"],
  ["erp"],
];
// Field names whose values must never reach disk: a result carrying one is not persisted at all.
const SECRET_FIELD = /(?:^|_)(?:password|passwd|secret|cookie|token)$|^authorization$|api_?key/i;

interface Row {
  id: string;
  scope: string;
  key: QueryKey;
  json: string;
  at: number;
}

const mem = new Map<string, Row>(); // insertion order is LRU order: oldest first
const dirty = new Map<string, Query>();
let scope: string | null = null;
let loaded: Promise<void> = Promise.resolve();
let flushTimer: ReturnType<typeof setTimeout> | undefined;
let dbPromise: Promise<IDBDatabase | null> | undefined;

const persistable = (key: QueryKey) =>
  PERSISTED.some((prefix) => prefix.every((part, i) => key[i] === part));

// A later reply can quote an earlier upload. Recheck the whole thread, including legacy inline scans.
export function needsFileCheck(messages: unknown): boolean {
  return Array.isArray(messages) && messages.some(m => m?.attachments != null || m?.ocr_context_id ||
    m?.ocr_unavailable || m?.ocr_id || m?.image || m?.doc || m?.review);
}

function unsafeChat(key: QueryKey, data: unknown) {
  return key[0] === "ai-chat" && needsFileCheck(key[1] === "thread" ? data : (data as { messages?: unknown })?.messages);
}

function openDb(): Promise<IDBDatabase | null> {
  dbPromise ??= new Promise((resolve) => {
    if (typeof indexedDB === "undefined") return resolve(null);
    try {
      const req = indexedDB.open(DB_NAME, 1);
      req.onupgradeneeded = () => {
        if (!req.result.objectStoreNames.contains(STORE)) req.result.createObjectStore(STORE, { keyPath: "id" });
      };
      req.onsuccess = () => resolve(req.result);
      req.onerror = () => resolve(null);
    } catch {
      resolve(null);
    }
  });
  return dbPromise;
}

/** Runs one write transaction; storage errors only cost the cache, never the page. */
async function write(fn: (store: IDBObjectStore) => void): Promise<void> {
  const db = await openDb();
  if (!db) return;
  await new Promise<void>((resolve) => {
    try {
      const tx = db.transaction(STORE, "readwrite");
      fn(tx.objectStore(STORE));
      tx.oncomplete = tx.onerror = tx.onabort = () => resolve();
    } catch {
      resolve();
    }
  });
}

async function readAll(): Promise<Row[]> {
  const db = await openDb();
  if (!db) return [];
  return new Promise((resolve) => {
    try {
      const req = db.transaction(STORE, "readonly").objectStore(STORE).getAll();
      req.onsuccess = () => resolve((req.result as Row[]) ?? []);
      req.onerror = () => resolve([]);
    } catch {
      resolve([]);
    }
  });
}

/** JSON for a result that is safe to keep: secrets refuse the whole result, binary and data URLs are left out. */
function safeJson(data: unknown): string | null {
  if (data === undefined) return null;
  try {
    return JSON.stringify(data, (field, value) => {
      if (field && SECRET_FIELD.test(field)) throw new Error("secret");
      if (value instanceof ArrayBuffer || ArrayBuffer.isView(value)) return undefined;
      if (typeof Blob !== "undefined" && value instanceof Blob) return undefined;
      if (typeof value === "string" && value.startsWith("data:") && value.length > 1024) return undefined;
      return value;
    });
  } catch {
    return null;
  }
}

function wipe() {
  mem.clear();
  dirty.clear();
  clearTimeout(flushTimer);
  flushTimer = undefined;
  void write((store) => store.clear());
}

function flush() {
  flushTimer = undefined;
  if (scope === null) return dirty.clear();
  const puts: Row[] = [];
  const drops: string[] = [];
  for (const [id, query] of dirty) {
    const json = unsafeChat(query.queryKey, query.state.data) ? null : safeJson(query.state.data);
    mem.delete(id);
    if (json === null || json.length > MAX_CHARS) drops.push(id);
    else {
      const row: Row = { id, scope, key: query.queryKey, json, at: Date.now() };
      mem.set(id, row);
      puts.push(row);
    }
  }
  dirty.clear();
  let total = 0;
  for (const row of mem.values()) total += row.json.length;
  for (const [id, row] of mem) {
    if (mem.size <= MAX_ENTRIES && total <= MAX_CHARS) break;
    mem.delete(id);
    total -= row.json.length;
    drops.push(id);
  }
  void write((store) => {
    for (const row of puts) if (mem.has(row.id)) store.put(row);
    for (const id of drops) store.delete(id);
  });
}

/** Names whose cache is in use; a different scope than before wipes the old one first. */
export function setAppCacheScope(next: string): Promise<void> {
  if (next === scope) return loaded;
  if (scope !== null) wipe();
  scope = next;
  loaded = readAll().then((rows) => {
    if (scope !== next) return;
    const now = Date.now();
    const stale: string[] = [];
    for (const row of rows.sort((a, b) => a.at - b.at)) {
      if (row.scope !== next || now - row.at > TTL_MS || !persistable(row.key)) stale.push(row.id);
      else if (!mem.has(row.id)) {
        try {
          if (row.key[0] === "ai-chat" && unsafeChat(row.key, JSON.parse(row.json))) stale.push(row.id);
          else mem.set(row.id, row);
        } catch {
          stale.push(row.id);
        }
      }
    }
    if (stale.length) void write((store) => stale.forEach((id) => store.delete(id)));
  });
  return loaded;
}

/** Seeds the client with saved results (they revalidate as stale) and keeps saving allowed keys. */
export function persistAppCache(client: QueryClient): () => void {
  const now = Date.now();
  for (const row of mem.values()) {
    if (now - row.at > TTL_MS || client.getQueryData(row.key) !== undefined) continue;
    client.setQueryData(row.key, JSON.parse(row.json), { updatedAt: row.at });
  }
  return client.getQueryCache().subscribe((event) => {
    const query = event.query;
    if (!persistable(query.queryKey)) return;
    if (event.type === "removed") {
      dirty.delete(query.queryHash);
      if (mem.delete(query.queryHash)) void write((store) => store.delete(query.queryHash));
      return;
    }
    if (event.type !== "updated" || event.action.type !== "success") return;
    dirty.set(query.queryHash, query);
    flushTimer ??= setTimeout(flush, FLUSH_MS);
  });
}

/** Sign-out, lock, a 401 or a switch of organisation or user. */
export function clearAppCache() {
  wipe();
}

if (typeof window !== "undefined") window.addEventListener(UNAUTHORIZED_EVENT, clearAppCache);
