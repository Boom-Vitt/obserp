import { FileText, X } from "lucide-react";
import { lazy, Suspense, useEffect, useRef, useState } from "react";
import type { AiSource } from "../../lib/aiChat";
import { useI18n } from "../../lib/i18n";
import { AttachmentRejected, attachmentErrorText, DOCUMENT_ACCEPT, storedAttachments, uploadStoredAttachment, type StoredAttachmentRef } from "../../lib/storageFilesApi";
import type { PreparedAttachment } from "./attachments";
import { preparedForResend } from "./chatStreamStore";
import { prepareScannedAttachment } from "./AllInOneResultCards";

const Preview = lazy(() => import("./AttachmentPreviewModal"));
export const FILE_ACCEPT = DOCUMENT_ACCEPT + ",.wav,.wave,.m4a,.mp3,.ogg,.oga,.opus,.weba,.webm";

interface Slot {
  controller: AbortController;
  source?: AiSource;
  filename?: string;
  file?: StoredAttachmentRef;
  prepared?: PreparedAttachment;
}

export function useChatAttachments(botId: string | null, erpId: string | null, kbId: string | null, canErp: boolean) {
  const th = useI18n().locale === "th";
  const [slots, setSlots] = useState<Slot[]>([]);
  const current = useRef<Slot[]>([]);
  const [error, setError] = useState("");
  function update(next: Slot[]) {
    current.current = next;
    setSlots(next);
  }
  function clear(refs: StoredAttachmentRef[] = [], source?: AiSource) {
    current.current.forEach((slot) => slot.controller.abort());
    const prepared = canErp && source !== "kb" ? preparedForResend(refs) : undefined;
    update(storedAttachments(refs).map((file) => ({ file, source, prepared, controller: new AbortController() })));
    setError("");
  }
  useEffect(() => () => current.current.forEach((slot) => slot.controller.abort()), []);
  function remove(slot: Slot) {
    slot.controller.abort();
    update(current.current.filter((s) => s !== slot));
  }
  function add(input: FileList) {
    if (!input.length) return;
    const files = Array.from(input);
    const capacity = 10 - current.current.length;
    setError(files.length > capacity ? (th ? "แนบได้สูงสุด 10 ไฟล์" : "Attach up to 10 files.") : "");
    // Files uploaded with a conversation ID can only be used there. New chats can still route automatically.
    const source = current.current.find(slot => slot.source)?.source ?? (canErp && erpId ? "erp" : kbId ? "kb" : undefined);
    const kb = source === "kb";
    const conversationId = kb ? kbId : erpId;
    const batch: Slot[] = files.slice(0, capacity).map(file => ({ controller: new AbortController(), filename: file.name, source }));
    update([...current.current, ...batch]);
    batch.forEach(async (slot, index) => {
      const file = files[index];
      const { signal } = slot.controller;
      try {
        const ref = await uploadStoredAttachment(file, { botId, conversationId, signal, purpose: kb ? "kb" : "chat" });
        if (signal.aborted) return;
        // Retain the existing receipt handoff for a single photo/PDF. Other files use stored references only.
        const prepare = canErp && !kb && current.current.length === 1 && ["application/pdf", "image/jpeg", "image/png", "image/webp"].includes(ref.content_type);
        const prepared = prepare ? await prepareScannedAttachment(file, ref, signal).catch(() => undefined) : undefined;
        if (signal.aborted) return;
        if (current.current.some(({ file }) => file && (file.id === ref.id ||
          (file.filename === ref.filename && ref.sha256 && file.sha256 === ref.sha256)))) {
          remove(slot);
          setError(previous => previous || (th ? "แนบไฟล์นี้แล้วในฉบับร่าง" : "This file is already in the draft."));
          return;
        }
        update(current.current.map((s) => (s === slot ? { ...slot, file: ref, prepared } : s)));
      } catch (err) {
        if (signal.aborted) return;
        remove(slot);
        setError(
          err instanceof AttachmentRejected
            ? attachmentErrorText(err, th)
            : th
              ? "อัปโหลดไม่สำเร็จ ลองใหม่อีกครั้ง"
              : "Upload failed. Try again.",
        );
      }
    });
  }
  const files = slots.flatMap((s) => (s.file ? [s.file] : []));
  return {
    slots,
    files,
    source: slots.find(slot => slot.source)?.source,
    prepared: slots.length === 1 ? slots[0].prepared : undefined,
    uploading: files.length < slots.length,
    error,
    dismiss: () => setError(""),
    add,
    remove,
    clear,
  };
}

export function AttachmentStrip({ files, draft }: { files?: StoredAttachmentRef[]; draft?: ReturnType<typeof useChatAttachments> }) {
  const th = useI18n().locale === "th";
  const [preview, setPreview] = useState<StoredAttachmentRef>();
  const entries = draft?.slots ?? storedAttachments(files).map((file) => ({ file }));
  if (!entries.length && !draft?.error) return null;
  function thumbnail(index: number, file: StoredAttachmentRef) {
    const ready = draft?.slots[index]?.prepared;
    return ready?.kind === "image" ? ready.original ?? ready.dataUrl : file.preview_url;
  }
  return (
    <>
      {draft?.error && (
        <div role="alert" className="cl-auth-alert ob-blocked mb-2 leading-relaxed" data-testid="attachment-error">
          <span className="min-w-0 wrap-anywhere">{draft.error}</span>
          <button type="button" className="cl-btn shrink-0" aria-label={th ? "ปิด" : "Dismiss"} onClick={draft.dismiss}>
            <X size={14} />
          </button>
        </div>
      )}
      <div className="ob-files" style={{ WebkitOverflowScrolling: "touch", overscrollBehaviorX: "contain" }}>
        {draft && entries.length > 0 && <small className="shrink-0 self-center tabular-nums">{entries.length}/10</small>}
        {entries.map(({ file }, i) => (
          <div className="ob-file" key={(file?.id ?? "upload") + i}>
            {file ? (
              <button type="button" data-testid={`attachment-${file.id}`} onClick={() => setPreview(file)}>
                {file.content_type.startsWith("image/") ? <img src={thumbnail(i, file)} alt="" loading="lazy" /> : <FileText size={23} />}
                <span>
                  <strong>{file.filename}</strong>
                  <small className="ob-verified">
                    {Math.ceil(file.size_bytes / 1024)} KB · {th ? "ผ่านการสแกน" : "Scanned"}
                  </small>
                </span>
              </button>
            ) : (
              <small role="status" className="min-w-0">
                <strong>{draft?.slots[i].filename}</strong>
                {th ? "กำลังสแกน…" : "Scanning…"}
              </small>
            )}
            {draft && (
              <button
                type="button"
                aria-label={(th ? "เอาออก " : "Remove ") + (file?.filename ?? draft.slots[i].filename ?? i + 1)}
                data-testid={`remove-${file?.id ?? i}`}
                onClick={() => draft.remove(draft.slots[i])}
              >
                <X size={15} />
              </button>
            )}
          </div>
        ))}
      </div>
      {entries.length > 0 && (
        <div className="min-w-0 shrink-0 text-xs">
          <details data-testid="attachment-names">
            <summary className="min-h-11 cursor-pointer py-3 font-medium">
              {draft
                ? (th ? "ชื่อไฟล์เต็มในฉบับร่าง" : "Full file names in this draft")
                : (th ? "ชื่อไฟล์เต็มที่แนบกับข้อความนี้" : "Full file names for this message")}
            </summary>
            <ul tabIndex={0} className="max-h-[20dvh] list-disc overflow-y-auto pl-5 whitespace-pre-wrap wrap-anywhere">
              {entries.map(({ file }, i) => (
                <li key={i}><bdi>{file?.filename ?? draft?.slots[i].filename}</bdi></li>
              ))}
            </ul>
          </details>
          {entries.some(({ file }) => file) && (
            <p className="m-0">
              {th ? "การสแกนไม่ได้ยืนยันว่า AI อ่านไฟล์แล้ว" : "A scan doesn’t confirm that AI read the file."}
              {!draft && (th
                ? " คำถามใหม่ไม่ได้แนบไฟล์เดิมอัตโนมัติ หากขาดไฟล์ที่ต้องใช้ ให้แนบอีกครั้ง"
                : " New questions don’t include these files automatically. Reattach any missing files you need.")}
            </p>
          )}
        </div>
      )}
      {preview && entries.some(({ file }) => file?.id === preview.id) && (
        <Suspense fallback={null}>
          <Preview file={preview} onClose={() => setPreview(undefined)} />
        </Suspense>
      )}
    </>
  );
}
