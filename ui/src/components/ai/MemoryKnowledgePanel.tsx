import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { Brain, Check, Pencil, Plus, ShieldCheck, Trash2, X } from "lucide-react";
import { useAuthSession } from "../AuthGate";
import { useToast } from "../ToastProvider";
import { useI18n } from "../../lib/i18n";
import {
  createMemory,
  deleteMemory,
  listMemories,
  updateMemory,
  type AIMemoryItem,
  type MemoryKind,
} from "./streamClient";
import { refreshAfterChange } from "../../lib/refreshAfterChange";

export function MemoryKnowledgePanel() {
  const { locale } = useI18n();
  const th = locale === "th";
  const { ready, session } = useAuthSession();
  const queryClient = useQueryClient();
  const { pushToast } = useToast();

  const [searchQ, setSearchQ] = useState("");
  const [kindFilter, setKindFilter] = useState<string>("all");
  const [newContent, setNewContent] = useState("");
  const [newKind, setNewKind] = useState<MemoryKind>("fact");
  const [guardError, setGuardError] = useState<string | null>(null);

  const [editingId, setEditingId] = useState<string | null>(null);
  const [editContent, setEditContent] = useState("");
  const [editKind, setEditKind] = useState<MemoryKind>("fact");
  const [editRev, setEditRev] = useState(0);

  const memoriesQuery = useQuery({
    queryKey: ["ai", "memories", searchQ, kindFilter, ...(session?.operating_site ? [session.operating_site] : [])],
    queryFn: () => listMemories(searchQ, kindFilter),
    enabled: ready,
    staleTime: 10_000,
    retry: false,
  });

  const addMutation = useMutation({
    mutationFn: () => createMemory(newContent, newKind),
    onSuccess: (res) => {
      setNewContent("");
      setGuardError(null);
      pushToast(
        res.deduplicated
          ? th
            ? "มีความจำนี้บันทึกไว้อยู่แล้ว"
            : "Memory already exists"
          : th
            ? "บันทึกความจำระยะยาวแล้ว"
            : "Saved to long-term memory",
        "success",
      );
      void refreshAfterChange(queryClient, ["ai", "memories"]);
    },
    onError: (err) => {
      const code = err instanceof Error ? err.message : "save_failed";
      setGuardError(translateMemoryGuardError(code, th));
    },
  });

  const patchMutation = useMutation({
    mutationFn: () => updateMemory(editingId!, editRev, editContent, editKind),
    onSuccess: () => {
      setEditingId(null);
      setGuardError(null);
      pushToast(th ? "อัปเดตความจำแล้ว" : "Memory updated", "success");
      void refreshAfterChange(queryClient, ["ai", "memories"]);
    },
    onError: (err) => {
      const code = err instanceof Error ? err.message : "update_failed";
      setGuardError(translateMemoryGuardError(code, th));
    },
  });

  const delMutation = useMutation({
    mutationFn: (id: string) => deleteMemory(id),
    onError: () => pushToast(th ? "ลบความจำไม่สำเร็จ ลองอีกครั้ง" : "Could not delete memory. Try again.", "error"),
    onSuccess: () => {
      pushToast(th ? "ลบความจำแล้ว" : "Memory removed", "success");
      void refreshAfterChange(queryClient, ["ai", "memories"]);
    },
  });

  const handleAdd = (e: FormEvent) => {
    e.preventDefault();
    if (!newContent.trim()) return;
    addMutation.mutate();
  };

  const beginEdit = (item: AIMemoryItem) => {
    setEditingId(item.id);
    setEditContent(item.content);
    const k = item.kind === "preference" || item.kind === "decision" ? item.kind : "fact";
    setEditKind(k);
    setEditRev(item.revision);
    setGuardError(null);
  };

  const items = memoriesQuery.data?.items ?? [];

  return (
    <div className="space-y-3" data-testid="memory-knowledge-panel">
      <div className="cl-card space-y-3">
        <div className="cl-page-head">
          <div>
            <h2 className="cl-brand-mark text-base font-bold">
              <Brain size={16} />
              <span>{th ? "ความจำระยะยาว AI & ดัชนี Page-AEAD FTS5" : "Long-Term AI Memory & Page-AEAD FTS5"}</span>
            </h2>
            <p className="cl-page-sub text-xs">
              {th
                ? "AI จะดึงความจำที่ยืนยันแล้วมาประกอบการตอบทุกครั้ง · บล็อกรหัสผ่านและเลขส่วนบุคคล >= 9 หลักอัตโนมัติ"
                : "Recalled automatically on every AI turn · Strictly blocks secrets, >= 9-digit PII, and prompt injection."}
            </p>
          </div>
          {/* The count and store badges show only once the list has answered. */}
          {memoriesQuery.data ? (
            <div className="cl-row">
              <span className="cl-badge tabular-nums">
                {memoriesQuery.data.total ?? items.length} / {memoriesQuery.data.max_memories ?? 100}
              </span>
              <span className="cl-badge">
                <ShieldCheck size={13} />
                {memoriesQuery.data.harness_db_active
                  ? th
                    ? "SQLite FTS5 เข้ารหัสเปิดอยู่"
                    : "Encrypted FTS5 Active"
                  : "PostgreSQL RLS"}
              </span>
            </div>
          ) : null}
        </div>

        <form onSubmit={handleAdd} className="cl-row">
          <select
            className="cl-input"
            value={newKind}
            onChange={(e) => setNewKind(e.target.value as MemoryKind)}
            aria-label="Memory kind"
          >
            <option value="fact">{th ? "ข้อเท็จจริง (Fact)" : "Fact"}</option>
            <option value="preference">{th ? "ความชอบ (Preference)" : "Preference"}</option>
            <option value="decision">{th ? "ข้อตกลง (Decision)" : "Decision"}</option>
          </select>
          <input
            name="memory_content"
            className="cl-input flex-1"
            placeholder={
              th
                ? "เช่น ค่า VAT มาตรฐานคือ 7% และสรุปเป็นภาษาไทยกระชับ..."
                : "e.g. Standard VAT rate is 7%; summarize financials with exact THB..."
            }
            value={newContent}
            onChange={(e) => setNewContent(e.target.value)}
            maxLength={500}
          />
          <button
            type="submit"
            className="cl-btn cl-btn-primary"
            disabled={addMutation.isPending || !newContent.trim()}
            data-testid="add-memory-btn"
          >
            <Plus size={14} />
            {th ? "จำเรื่องนี้" : "Remember"}
          </button>
        </form>

        {guardError ? (
          <div className="cl-auth-alert text-xs" role="alert" data-testid="memory-guard-error">
            {guardError}
          </div>
        ) : null}
      </div>

      <div className="cl-card space-y-3">
        <div className="cl-row">
          <input
            type="search"
            className="cl-input flex-1"
            placeholder={th ? "ค้นหาความจำระยะยาว..." : "Filter saved memories..."}
            value={searchQ}
            onChange={(e) => setSearchQ(e.target.value)}
          />
          <select
            className="cl-input"
            value={kindFilter}
            onChange={(e) => setKindFilter(e.target.value)}
            aria-label="Filter memory kind"
          >
            <option value="all">{th ? "ทุกประเภท" : "All kinds"}</option>
            <option value="fact">Fact</option>
            <option value="preference">Preference</option>
            <option value="decision">Decision</option>
          </select>
        </div>

        {memoriesQuery.isError ? (
          <p className="cl-page-sub text-xs" role="alert">
            {memoriesQuery.error instanceof Error ? memoriesQuery.error.message : String(memoriesQuery.error)}
          </p>
        ) : memoriesQuery.isPending ? (
          <p className="cl-page-sub text-xs">{th ? "กำลังโหลด…" : "Loading…"}</p>
        ) : items.length === 0 ? (
          <p className="cl-page-sub text-xs">
            {th
              ? "ยังไม่มีความจำระยะยาว — เพิ่มด้านบนหรือพิมพ์ \"จำไว้ว่า ...\" / \"Remember that ...\" ในแชท AI"
              : "No memories yet — add above or say \"Remember that ...\" inside AI Chat."}
          </p>
        ) : (
          <div className="space-y-2">
            {items.map((item) => {
              const isEditing = editingId === item.id;
              return (
                <div
                  key={item.id}
                  data-testid="memory-item"
                  className="rounded-lg border border-[var(--border)] bg-[var(--stage)] p-3 text-sm"
                >
                  {isEditing ? (
                    <div className="cl-row">
                      <select
                        className="cl-input"
                        value={editKind}
                        onChange={(e) => setEditKind(e.target.value as MemoryKind)}
                      >
                        <option value="fact">Fact</option>
                        <option value="preference">Preference</option>
                        <option value="decision">Decision</option>
                      </select>
                      <input
                        className="cl-input flex-1"
                        value={editContent}
                        onChange={(e) => setEditContent(e.target.value)}
                      />
                      <button
                        type="button"
                        className="cl-btn cl-btn-primary"
                        disabled={patchMutation.isPending}
                        onClick={() => patchMutation.mutate()}
                      >
                        <Check size={14} />
                      </button>
                      <button type="button" className="cl-btn" onClick={() => setEditingId(null)}>
                        <X size={14} />
                      </button>
                    </div>
                  ) : (
                    <div className="flex flex-wrap items-start justify-between gap-2">
                      <div className="space-y-1 flex-1 min-w-0">
                        <div className="flex flex-wrap items-center gap-2 text-xs">
                          <span className="cl-badge">{item.kind}</span>
                          {session?.operating_site && <span className="cl-badge">{th ? "สาขา" : "Site"} {session.operating_site}</span>}
                          <span className="text-[var(--muted-ink)] tabular-nums">
                            rev {item.revision} · {(item.confidence * 100).toFixed(0)}%
                          </span>
                        </div>
                        <p className="m-0 break-words">{item.content}</p>
                      </div>
                      <div className="cl-row">
                        <button
                          type="button"
                          className="cl-btn"
                          aria-label={`Edit memory ${item.id}`}
                          onClick={() => beginEdit(item)}
                        >
                          <Pencil size={13} />
                        </button>
                        <button
                          type="button"
                          className="cl-btn"
                          aria-label={`Delete memory ${item.id}`}
                          disabled={delMutation.isPending}
                          onClick={() => delMutation.mutate(item.id)}
                        >
                          <Trash2 size={13} />
                        </button>
                      </div>
                    </div>
                  )}
                </div>
              );
            })}
          </div>
        )}
      </div>
    </div>
  );
}

function translateMemoryGuardError(code: string, th: boolean): string {
  switch (code) {
    case "memory_secret_blocked":
      return th
        ? "ปฏิเสธการบันทึก: ตรวจพบรหัสผ่าน API Key หรือ Token (ASI04 Guard)"
        : "Blocked: Secrets, API keys, or tokens cannot be stored in AI memory.";
    case "memory_pii_digits_blocked":
      return th
        ? "ปฏิเสธการบันทึก: ห้ามเก็บเลขประจำตัว/เลขบัญชี >= 9 หลักในความจำ AI (PDPA)"
        : "Blocked: 9+ consecutive digit identifiers (National ID, bank account, card) cannot be stored in AI memory.";
    case "memory_injection_blocked":
      return th
        ? "ปฏิเสธการบันทึก: ตรวจพบรูปแบบคำสั่งแทรกแซง (Prompt Injection)"
        : "Blocked: Prompt-injection phrasing detected.";
    case "memory_too_short":
      return th ? "ข้อความสั้นเกินไป (อย่างน้อย 3 ตัวอักษร)" : "Memory text is too short (minimum 3 characters).";
    case "memory_too_long":
      return th ? "ข้อความยาวเกิน 500 ตัวอักษร" : "Memory exceeds 500 characters.";
    default:
      return code;
  }
}
