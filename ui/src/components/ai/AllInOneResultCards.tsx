import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { BookOpen, FileText, ReceiptText, ScanSearch, X } from "lucide-react";
import { useCallback, useLayoutEffect, useRef, useState, type ReactNode, type Ref } from "react";
import { useAccess, useAuthSession } from "../AuthGate";
import { ChatReceipt, type ChatReceiptHandle } from "./ChatReceipt";
import { workspaceFetch } from "../../lib/workspaceFetch";
import { AttachmentRejected, type StoredAttachmentRef } from "../../lib/storageFilesApi";
import { OfficeScanNotice, OutputEditor, scanForReview, type OutputTemplate } from "./OcrTemplates";
import { refreshOcrQueue } from "../../lib/aiHome";
import { useI18n } from "../../lib/i18n";
import { saveKbDraft } from "../../lib/kbManage";
import { formatSatangTHB } from "../../lib/money";
import type { VisionIdentifyResponse } from "../../lib/visionClient";
import { prepareAttachment, refusalText, scanPdf, type PreparedAttachment } from "./attachments";
import { saveOcrToDigitalDb } from "./ocrDigitalDb";
import { SCAN_FAILED_TH, scanOCR, type OCRScanResult } from "./streamClient";
import { suggestTitleFromTranscript } from "./VoiceToKbButton";

export type { ChatReceiptHandle } from "./ChatReceipt";

export type ComposerIntent = "ask" | "ocr" | "object";

/** Where a send goes: an attached image with the OCR or object chip picked goes to that tool, else to the chat. */
export function composerIntentRoute(intent: ComposerIntent, hasImage: boolean): ComposerIntent {
  return hasImage ? intent : "ask";
}

/** Elapsed seconds as mm:ss for the dictation timer. */
export function formatTimer(totalSec: number): string {
  const s = Math.max(0, Math.floor(totalSec));
  return `${String(Math.floor(s / 60)).padStart(2, "0")}:${String(s % 60).padStart(2, "0")}`;
}

export type ObjectRow = { key: string; item: string; count: number; pct: number };

/** The object table's rows: a label (else category), a count of at least 1 and a 0-100 confidence. */
export function objectRows(result: Pick<VisionIdentifyResponse, "objects">): ObjectRow[] {
  return (result.objects ?? []).map((o, i) => ({
    key: `${i}-${o.label}`,
    item: (o.label || o.category || "-").trim(),
    count: Number.isFinite(o.count) && o.count > 0 ? Math.round(o.count) : 1,
    pct: Math.round(Math.max(0, Math.min(1, Number(o.confidence) || 0)) * 100),
  }));
}

/** The scanned fields worth a glance, in reading order; empty ones are left out. */
export function ocrRows(result: Pick<OCRScanResult, "fields">, th: boolean): Array<[label: string, value: string]> {
  const f = result.fields ?? {};
  const rows: Array<[string, string | null | undefined]> = [
    [th ? "ผู้ขาย / ร้านค้า" : "Vendor", f.vendor],
    [th ? "วันที่" : "Date", f.date],
    [th ? "เลขที่เอกสาร" : "Document no.", f.documentNumber],
    [th ? "เลขผู้เสียภาษี" : "Tax ID", f.taxId],
    [th ? "ภาษีมูลค่าเพิ่ม" : "VAT", typeof f.vatSatang === "number" ? formatSatangTHB(f.vatSatang) : null],
    [th ? "ยอดรวม" : "Total", typeof f.totalSatang === "number" ? formatSatangTHB(f.totalSatang) : null],
  ];
  return rows.filter((r): r is [string, string] => typeof r[1] === "string" && r[1].trim() !== "");
}

// Same wording as OcrWorkbenchPanel's scanErrorText; importing that would pull the whole /ocr page into the chat chunk.
function scanError(err: unknown, th: boolean, step: "scan" | "file"): string {
  const refused = refusalText(err, th);
  if (refused) return refused;
  if (step === "file") return th ? "เปิดไฟล์นี้ไม่ได้ ลองเลือกไฟล์รูปภาพหรือ PDF อื่น" : "Could not open this file. Choose another image or PDF.";
  return th ? SCAN_FAILED_TH : "Scan failed. Try again, or tell your administrator if it keeps failing.";
}

export type FlowCard =
  | { kind: "pending" }
  | { kind: "error"; text: string }
  | { kind: "ocr"; result: OCRScanResult; template: OutputTemplate; preview?: string };

// Never send the original bytes to vision after the scanner has replaced them.
export async function prepareScannedAttachment(file: File, ref: StoredAttachmentRef, signal: AbortSignal) {
  if (ref.scan_status === "sanitized") {
    const res = await workspaceFetch(ref.preview_url, { signal });
    if (!res.ok) throw new Error("Preview unavailable");
    file = new File([await res.blob()], ref.filename, { type: ref.content_type });
  } else if (ref.scan_status !== "clean") {
    throw new AttachmentRejected("scan_not_verified");
  }
  signal.throwIfAborted();
  return prepareAttachment(file, signal, ref.content_type);
}

export function useComposerFlows() {
  const { locale } = useI18n();
  const th = locale === "th";
  const queryClient = useQueryClient();
  const [card, setCard] = useState<FlowCard | null>(null);
  const upload = useRef<AbortController | null>(null);
  const { ready, session } = useAuthSession();
  useLayoutEffect(() => {
    setCard(null);
    return () => upload.current?.abort();
  }, [ready, session?.org_id, session?.user_id, session?.session_id, session?.operating_site]);

  const runFile = async (file: File, template: OutputTemplate) => {
    upload.current?.abort();
    upload.current = new AbortController();
    const { signal } = upload.current;
    const live = () => !signal.aborted;
    setCard({kind:"pending"});
    let prepared: PreparedAttachment;
    try {
      prepared = await prepareAttachment(file, signal);
    } catch (err) {
      if (live()) setCard({kind:"error", text: scanError(err, th, "file")});
      return;
    }
    if (!live()) return;
    const mode = template.id === "receipt" ? "accounting" : "general";
    try {
      const result = prepared.kind === "pdf"
        ? await scanPdf(prepared, mode, live, template)
        : await scanOCR({image_base64: prepared.original ?? prepared.dataUrl, filename: prepared.name, mode, save_history:true, output_template:template});
      if (!result.id && result.raw_text?.trim() === "") throw new AttachmentRejected("attachment_unreadable");
      if (result.id) void refreshOcrQueue(queryClient);
      // Only the validated raster actually read, kept in this card and out of the OCR result.
      const page = prepared.kind === "pdf" && prepared.pages.length === 1 ? prepared.pages[0] : undefined;
      const preview = prepared.kind === "image" ? prepared.dataUrl : page && "image" in page ? page.image : undefined;
      if (live()) setCard({kind:"ocr", result, template, preview: mode === "accounting" ? preview : undefined});
    } catch (err) {
      if (live()) setCard({kind:"error", text:scanError(err,th,"scan")});
    }
  };

  const dismiss = useCallback(() => {
    upload.current?.abort();
    setCard(null);
  }, []);
  return { card, runFile, dismiss };
}

function CardShell({ testId, title, th, onDismiss, children }: { testId: string; title: string; th: boolean; onDismiss: () => void; children: ReactNode }) {
  return (
    <section className="cl-aio-card" data-testid={testId} aria-label={title}>
      <header className="cl-aio-card-head">
        <strong>{title}</strong>
        <button type="button" className="cl-aio-dismiss" aria-label={th ? "ปิดการ์ดนี้" : "Dismiss"} onClick={onDismiss}>
          <X size={14} aria-hidden />
        </button>
      </header>
      {children}
    </section>
  );
}

function SaveLine({ ok, failed, okText, th }: { ok: boolean; failed: boolean; okText: string; th: boolean }) {
  if (ok) return <p className="cl-aio-note" role="status">{okText}</p>;
  if (failed) return <p className="cl-auth-alert text-xs" role="alert">{th ? "บันทึกไม่สำเร็จ ลองใหม่อีกครั้ง" : "Could not save. Try again."}</p>;
  return null;
}

export function OcrResultCard({ result: scan, template, onChat, onDismiss, onLeave, correctionRef, preview }: {
  result: OCRScanResult; template: OutputTemplate; onChat: (text:string) => void; onDismiss: () => void; onLeave?: () => void;
  correctionRef?: Ref<ChatReceiptHandle>;
  preview?: string;
}) {
  const { locale } = useI18n();
  const th = locale === "th";
  const access = useAccess();
  const { ready, session } = useAuthSession();
  const result = scanForReview(scan);
  const canReview = ready && session?.authenticated && session.org_id?.trim() && session.user_id?.trim()
    && access.canPath("/self-service") && !access.auditor && access.can("expenses", "create")
    && template.id === "receipt" && result.mode === "accounting" && !!result.raw_text?.trim()
    && (!result.fields?.currency || result.fields.currency.toUpperCase() === "THB");
  const navigate = useNavigate();
  const flags = Object.keys(result.field_flags ?? {}).length;
  const save = useMutation({
    mutationFn: () =>
      saveOcrToDigitalDb({
        documentType: result.mode,
        documentDate: result.fields?.date ?? undefined,
        referenceNo: result.fields?.documentNumber ?? undefined,
        counterparty: result.fields?.vendor ?? undefined,
        filename: result.filename,
        rawText: result.raw_text,
        extractedFields: { ...result.fields },
        sourceOcrId: result.id || undefined,
        tags: result.mode,
        fieldMeta: result.field_meta,
        verified: false,
      }),
  });
  const openScan = () => {
    onLeave?.();
    void navigate({ to: "/ocr", search: { scan: result.id } as never });
  };
  const output = (onReceiptEdit?: (changes: Record<string, string> | null) => void, receiptValues?: Record<string, string>) => <>
      <OutputEditor result={result} template={template} onChat={onChat} onReceiptEdit={onReceiptEdit} receiptValues={receiptValues} />
      {flags ? <p className="cl-aio-note">{th ? `มี ${flags} ช่องที่ต้องตรวจก่อนบันทึก` : `${flags} field(s) need checking before saving`}</p> : null}
      {result.save_error || !result.id ? (
        <p className="cl-aio-note" role="note">{canReview
          ? th ? "ไม่ได้บันทึกผลสแกน ใช้ข้อมูลที่ตรวจแล้วเบิกในแชตโดยไม่แนบรูปได้" : "Scan not stored. You can claim from checked details without an attachment."
          : th ? "ผลสแกนนี้ยังไม่ได้บันทึก จึงสร้างใบเบิกหรือเปิดตรวจละเอียดไม่ได้" : "This scan was not stored, so it cannot become an expense or be reviewed."}</p>
      ) : null}
      <div className="cl-aio-actions [&>.cl-btn]:max-w-full [&>.cl-btn]:whitespace-normal! [&>.cl-btn]:[overflow-wrap:anywhere]">
        <button type="button" className="cl-btn" disabled={!result.raw_text?.trim() || save.isPending || save.isSuccess} onClick={() => save.mutate()} data-testid="ocr-card-save-digital">
          <FileText size={14} aria-hidden />
          {th ? "บันทึกเป็นเอกสารดิจิทัล" : "Save as digital document"}
        </button>
        {!canReview && access.can("expenses", "create") && result.id ? (
          <button type="button" className="cl-btn" onClick={openScan} data-testid="ocr-card-expense">
            <ReceiptText size={14} aria-hidden />
            {th ? "สร้างใบเบิกค่าใช้จ่าย" : "Create expense claim"}
          </button>
        ) : null}
        {result.id ? (
          <Link to={"/ocr" as never} search={{ scan: result.id } as never} className="cl-btn" onClick={() => onLeave?.()} data-testid="ocr-card-review">
            <ScanSearch size={14} aria-hidden />
            {th ? "เปิดตรวจละเอียด" : "Open full review"}
          </Link>
        ) : null}
      </div>
      <SaveLine ok={save.isSuccess} failed={save.isError} okText={th ? "บันทึกลงฐานข้อมูลดิจิทัลแล้ว" : "Saved to the digital database"} th={th} />
  </>;
  return (
    <CardShell testId="ocr-result-card" title={`${th ? "ผลสแกนเอกสาร" : "Scanned document"}${result.filename ? ` · ${result.filename}` : ""}`} th={th} onDismiss={onDismiss}>
      <OfficeScanNotice filename={result.filename} />
      {canReview ? <ChatReceipt key={result.id || result.created_at} scan={result} preview={preview} correctionRef={correctionRef}>{output}</ChatReceipt> : output()}
    </CardShell>
  );
}

export function TranscriptCard({ text, onDismiss }: { text: string; onDismiss: () => void }) {
  const th = useI18n().locale === "th";
  const save = useMutation({
    mutationFn: () => saveKbDraft(suggestTitleFromTranscript("", text), text, ["voice"]),
    onSuccess: onDismiss,
  });
  return (
    <div className="cl-chat-note" role="status" data-testid="kb-voice-note">
      <button type="button" className="cl-btn min-w-0 whitespace-normal! [overflow-wrap:anywhere]" disabled={save.isPending} onClick={() => save.mutate()} data-testid="transcript-card-save">
        <BookOpen size={14} aria-hidden />
        {th ? "บันทึกเสียงนี้เข้าคลังความรู้?" : "Save this transcript to the knowledge base?"}
      </button>
      {save.isError && <span role="alert">{th ? "บันทึกไม่ได้ ตรวจสอบสิทธิ์แล้วลองใหม่" : "Check your permissions and retry."}</span>}
      <button type="button" className="cl-btn cl-composer-round" data-testid="kb-voice-dismiss" aria-label={th ? "ปิด" : "Dismiss"} onClick={onDismiss}>
        <X size={14} aria-hidden />
      </button>
    </div>
  );
}
