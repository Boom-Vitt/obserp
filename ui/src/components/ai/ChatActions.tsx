import { useQueryClient } from "@tanstack/react-query";
import { MoreHorizontal, Pencil, Trash2 } from "lucide-react";
import { useEffect, useId, useRef, useState } from "react";
import { readStored, writeStored } from "../../lib/aiChat";
import { botsQueryKey } from "../../lib/aiBotsApi";
import { fetchJSON } from "../../lib/api";
import { useI18n } from "../../lib/i18n";
import { useAuthSession } from "../AuthGate";
import { chatKeys, chatScope, chatDraftKey, chatSnapshotKey, chatThreadCacheKey, deleteErpConversation, deleteKbConversation,
  historyListQuery, scopedRunKey, type ChatHistoryEntry } from "./chatHistory";
import { forgetPending, writeDraft } from "./pendingChat";

export function ChatTime({ value, user }: { value?: string; user?: boolean }) {
  const { locale } = useI18n();
  if (!value || !Number.isFinite(Date.parse(value))) return null;
  const date = new Date(value);
  const lang = locale === "th" ? "th-TH" : "en-US";
  const full = date.toLocaleString(lang, { dateStyle: "long", timeStyle: "long" });
  const today = date.toDateString() === new Date().toDateString();
  return <time dateTime={date.toISOString()} title={full} aria-label={full}
    className={user ? "cl-chat-time text-right" : "cl-chat-time"}>
    {date.toLocaleString(lang, { dateStyle: today ? undefined : "short", timeStyle: "short" })}
  </time>;
}

export function ChatActions({ entry, botId, canErp, streaming, current = false }: {
  entry: ChatHistoryEntry; botId: string | null; canErp: boolean; streaming: boolean; current?: boolean;
}) {
  const { locale } = useI18n();
  const th = locale === "th";
  const { session } = useAuthSession();
  const client = useQueryClient();
  const [mode, setMode] = useState<"menu" | "rename" | "delete" | null>(null);
  const [title, setTitle] = useState("");
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState(false);
  const dialog = useRef<HTMLDialogElement>(null);
  const heading = useId();
  const input = useRef<HTMLInputElement>(null);
  const pending = entry.key.startsWith("pending:");
  const label = entry.title.trim() || (th ? "แชทไม่มีชื่อ" : "Untitled chat");
  const rename = th ? "เปลี่ยนชื่อแชท" : "Rename chat";
  const remove = th ? "ลบแชท" : "Delete chat";
  const trimmed = title.trim();
  const invalid = !trimmed || [...trimmed].length > 120 || [...trimmed].some(c => c < " " || c === "\u007f");
  useEffect(() => {
    if (mode && !dialog.current?.open) dialog.current?.showModal?.();
    if (mode === "rename") input.current?.select?.();
  }, [mode]);
  const close = () => {
    dialog.current?.close?.();
    setMode(null);
    setFailed(false);
  };
  const submit = async () => {
    if (busy || streaming || (mode !== "rename" && mode !== "delete") || (mode === "rename" && invalid)) return;
    setBusy(true);
    setFailed(false);
    try {
      const runs = await import("./chatStreamStore");
      if (!dialog.current) return;
      const key = scopedRunKey(entry.key, botId);
      if (runs.isRunActive(runs.getChatRun(key))) throw new Error("busy");
      const listKey = historyListQuery(canErp, botId).queryKey;
      const id = encodeURIComponent(entry.id);
      let savedTitle = "";
      if (mode === "rename" && !pending) {
        const url = entry.source === "kb" ? `/api/v2/ai/kb/conversations/${id}/title` : `/api/v2/ai/conversations?id=${id}`;
        const { item } = await fetchJSON<{ item: { title: string; id: string } }>(url, {
          method: "PATCH", body: JSON.stringify({ title: trimmed }),
        });
        if (item.id !== entry.id || !item.title) throw new Error("missing title");
        savedTitle = item.title;
      } else {
        if (!pending) {
          if (entry.source === "kb") await deleteKbConversation(entry.id);
          else await deleteErpConversation(entry.id);
        }
        runs.abortAndRemoveRun(key);
        const scope = chatScope(session);
        forgetPending(botId, pending ? null : entry.id, scope);
        writeDraft(chatDraftKey(scope, botId, pending ? "new" : entry.key), "");
        const { kbKey, erpKey, orderKey } = chatKeys(botId, scope);
        const pointer = entry.source === "kb" ? kbKey : erpKey;
        if (readStored(pointer) === entry.id) {
          writeStored(pointer, null);
          writeStored(orderKey, null);
        }
        window.dispatchEvent(new CustomEvent("obserp:chat-deleted", { detail: { entry, botId } }));
        client.removeQueries({ queryKey: chatThreadCacheKey(entry.source, entry.id, botId) });
        client.removeQueries({ queryKey: chatSnapshotKey(botId) });
      }
      await client.cancelQueries({ queryKey: listKey });
      client.setQueryData<ChatHistoryEntry[]>(listKey, list => list?.flatMap(row =>
        row.key !== entry.key ? [row] : savedTitle ? [{ ...row, title: savedTitle }] : []));
      close();
      if (mode === "delete") requestAnimationFrame(() => document.querySelector<HTMLElement>(
        '[data-testid="ai-history-toggle"], [data-testid="sidebar-new-chat"], [data-testid="kb-input"]',
      )?.focus());
      void client.invalidateQueries({ queryKey: listKey });
      void client.invalidateQueries({ queryKey: botsQueryKey });
    } catch {
      setFailed(true);
    } finally {
      setBusy(false);
    }
  };
  const blocked = busy || streaming;
  return <>
    {current ? (
      <>
        <button type="button" className="cl-btn" data-testid="active-chat-rename" aria-haspopup="dialog"
          aria-label={rename + " " + label} disabled={blocked} onClick={() => { setTitle(entry.title); setMode("rename"); }}>
          <Pencil size={15} aria-hidden />{th ? "เปลี่ยนชื่อ" : "Rename"}
        </button>
        <button type="button" className="cl-btn" data-testid="active-chat-delete" aria-haspopup="dialog"
          aria-label={remove + " " + label} disabled={blocked} onClick={() => setMode("delete")}>
          <Trash2 size={15} aria-hidden />{remove}
        </button>
      </>
    ) : (
      <button type="button" className="cl-chat-actions" data-testid="chat-actions" aria-haspopup="dialog"
        aria-label={(th ? "จัดการแชท " : "Manage chat ") + label}
        disabled={blocked} onClick={() => { setTitle(entry.title); setMode("menu"); }}>
        <MoreHorizontal size={18} aria-hidden />
      </button>
    )}
    {mode && <dialog ref={dialog} data-testid="chat-action-dialog" className="cl-chat-action-dialog" aria-labelledby={heading}
      onCancel={e => { e.preventDefault(); if (!busy) close(); }}>
      <h3 className="font-semibold break-words" id={heading}>{label}</h3>
      {mode === "menu" ? <>
        {!pending && <button className="cl-btn" type="button" data-testid="chat-rename" onClick={() => setMode("rename")}>{rename}</button>}
        <button className="cl-btn" type="button" data-testid="ai-history-delete" onClick={() => setMode("delete")}>{remove}</button>
      </> : mode === "rename" ? <>
        <label>{rename}
          <input ref={input} className="cl-input w-full" data-testid="chat-title-input" value={title} disabled={busy}
            aria-invalid={invalid} onChange={e => setTitle(e.target.value)}
            onKeyDown={e => { if (e.key === "Enter" && !e.nativeEvent.isComposing) { e.preventDefault(); void submit(); } }} />
        </label>
        <small>{th ? "ใช้ 1–120 ตัวอักษร" : "Use 1–120 characters"}</small>
        <button className="cl-btn cl-btn-primary" type="button" disabled={invalid || blocked}
          data-testid="chat-save-title" onClick={() => void submit()}>{th ? "บันทึก" : "Save"}</button>
      </> : <>
        <p>{th ? "ลบแชทนี้และข้อความทั้งหมดถาวรใช่ไหม? เอกสารที่อ้างอิงจะยังอยู่" :
          "Permanently delete this chat and its messages? Referenced documents will remain."}</p>
        <button type="button" className="cl-btn cl-confirm-delete" disabled={blocked} data-testid="chat-confirm-delete" onClick={() => void submit()}>{remove}</button>
      </>}
      {failed && <p role="alert">{th ? "ดำเนินการไม่สำเร็จ โปรดลองอีกครั้ง" : "Could not complete the change. Please retry."}</p>}
      <button type="button" className="cl-btn" disabled={busy} data-testid="chat-action-cancel" onClick={close}>{th ? "ยกเลิก" : "Cancel"}</button>
    </dialog>}
  </>;
}
