import { fetchAIStatus } from "./streamClient";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef, useState, type DragEvent } from "react";
import { BookOpen, Check, Copy, Eye, FileText, RefreshCw, Search, Upload } from "lucide-react";
import { useAuthSession } from "../AuthGate";
import { useToast } from "../ToastProvider";
import { fetchJSON, HttpError } from "../../lib/api";
import { useI18n } from "../../lib/i18n";
import { saveKbDraft, useKbManageContext } from "../../lib/kbManage";
import { identifyObjects, type VisionIdentifyResponse } from "../../lib/visionClient";
import { aiQueueLine, useAiQueue } from "./aiQueue";
import { prepareAttachment, refusalText } from "./attachments";

import { fileReviewMessage, PHOTO_ACCEPT } from "../../lib/storageFilesApi";

const ERROR_MESSAGES_TH: Record<string, string> = {
  mlx_vision_unavailable: "ระบบวิเคราะห์ภาพยังไม่พร้อม ผู้ดูแลระบบเปิดใช้งานได้ในหน้าตั้งค่า",
  vision_engine_unavailable: "ระบบวิเคราะห์ภาพยังไม่พร้อม ผู้ดูแลระบบเปิดใช้งานได้ในหน้าตั้งค่า",
  invalid_raster: "ไฟล์นี้ใช้ไม่ได้ แนบได้เฉพาะรูปภาพ JPG, PNG หรือ WebP",
  image_required: "กรุณาเลือกรูปภาพก่อนเริ่มวิเคราะห์",
  image_too_large: "ไฟล์รูปภาพมีขนาดใหญ่เกินกำหนด ลองเลือกไฟล์ที่เล็กลง",
  vision_invalid_response: "ไม่สามารถจัดรูปแบบผลวิเคราะห์วัตถุได้ ลองใหม่อีกครั้งด้วยภาพที่ชัดขึ้น",
  ai_busy: "ระบบ AI กำลังทำงานให้ผู้ใช้อื่นอยู่ กรุณารอสักครู่แล้วลองใหม่",
};

const ERROR_MESSAGES_EN: Record<string, string> = {
  mlx_vision_unavailable: "Image analysis is unavailable. Ask an administrator to configure it in Settings.",
  vision_engine_unavailable: "Image analysis is unavailable. Ask an administrator to configure it in Settings.",
  invalid_raster: "Unsupported file. Choose a JPG, PNG, or WebP image.",
  image_required: "Choose an image before running object identification.",
  image_too_large: "Image file is too large. Choose a smaller image.",
  vision_invalid_response: "Could not structure the detected objects. Try again with a clearer image.",
  ai_busy: "The local AI runtime is currently busy. Please wait a moment and try again.",
};

const SCENE_LABELS: Record<string, [th: string, en: string]> = {
  office_desk: ["โต๊ะทำงาน", "Office desk"],
  office: ["สำนักงาน", "Office"],
  warehouse: ["คลังสินค้า", "Warehouse"],
  retail: ["หน้าร้าน / สินค้า", "Retail"],
  workshop: ["พื้นที่ช่าง / อุปกรณ์", "Workshop"],
  facility: ["สถานที่ / อาคาร", "Facility"],
  document: ["เอกสาร", "Document"],
  product: ["สินค้า", "Product"],
  general: ["ทั่วไป", "General"],
};

export function visionErrorMessage(err: unknown, th: boolean): string {
  if (err instanceof HttpError) {
    const code = err.code ?? "";
    const review = fileReviewMessage(code, th);
    if (review) return review;
    if (th) {
      if (ERROR_MESSAGES_TH[code]) return ERROR_MESSAGES_TH[code];
      if (/[\u0E00-\u0E7F]/.test(err.message)) return err.message;
      return "วิเคราะห์วัตถุจากภาพไม่สำเร็จ ลองใหม่อีกครั้ง";
    }
    return ERROR_MESSAGES_EN[code] ?? "Object identification failed. Please try again.";
  }
  return th ? "วิเคราะห์วัตถุจากภาพไม่สำเร็จ ลองใหม่อีกครั้ง" : "Object identification failed. Please try again.";
}

export function formatSceneLabel(sceneType: string | undefined, th: boolean): string {
  const raw = (sceneType ?? "").trim().toLowerCase();
  if (!raw) return th ? "ทั่วไป" : "General";
  const mapped = SCENE_LABELS[raw];
  if (mapped) return mapped[th ? 0 : 1];
  return raw.replace(/[_-]+/g, " ");
}

export function localizedVisionSummary(result: VisionIdentifyResponse, th: boolean): string {
  if (th) return (result.summary_th || result.summary || result.summary_en || "").trim();
  return (result.summary_en || result.summary || result.summary_th || "").trim();
}

export function formatVisionSummaryMarkdown(result: VisionIdentifyResponse, th: boolean): string {
  const heading = th ? "สรุปผลการระบุวัตถุจากภาพ" : "Image Object Identification Summary";
  const summary = localizedVisionSummary(result, th);
  const scene = formatSceneLabel(result.scene_type, th);
  const lines: string[] = [
    `# ${heading}`,
    result.filename ? `${th ? "ไฟล์" : "File"}: ${result.filename}` : "",
    `${th ? "ประเภทภาพ" : "Scene"}: ${scene}`,
    summary ? `\n${summary}` : "",
    "",
    th ? "## รายการวัตถุที่พบ" : "## Detected Objects",
  ].filter((line, idx) => line !== "" || idx >= 3);

  if (result.objects.length === 0) {
    lines.push(th ? "- ไม่พบวัตถุที่ระบุได้ชัดเจน" : "- No distinct objects identified");
  } else {
    for (const obj of result.objects) {
      const pct = `${Math.round(Math.max(0, Math.min(1, obj.confidence)) * 100)}%`;
      const detail = obj.notes ? ` — ${obj.notes}` : "";
      lines.push(`- ${obj.label} (${obj.category}) ×${obj.count} [${pct}]${detail}`);
    }
  }
  return lines.join("\n").trim();
}

function VisionWaitLine({ active, th }: { active: boolean; th: boolean }) {
  const [slow, setSlow] = useState(false);
  const queue = aiQueueLine(useAiQueue(active), th);
  useEffect(() => {
    if (!active) {
      setSlow(false);
      return;
    }
    const timer = setTimeout(() => setSlow(true), 10_000);
    return () => {
      clearTimeout(timer);
      setSlow(false);
    };
  }, [active]);
  if (!queue && !slow) return null;
  return (
    <span className="cl-page-sub text-xs" role="status">
      {queue ?? (th ? "กำลังเตรียมโมเดลวิเคราะห์ภาพ อาจใช้เวลาสักครู่" : "Preparing the vision model; this may take a moment.")}
    </span>
  );
}

export default function ObjectIdentifyPanel() {
  const { locale } = useI18n();
  const th = locale === "th";
  const { ready } = useAuthSession();
  const status = useQuery({ queryKey: ["ai", "status"], queryFn: fetchAIStatus, enabled: ready, retry: false, staleTime: 20_000 });
  const models = status.data?.vision_models ?? [];
  const [selected, setSelected] = useState("");
  const model = models.includes(selected) ? selected : models[0];
  const kbCtx = useKbManageContext(ready);
  const canAuthorKb = Boolean(kbCtx.data?.permissions?.includes("kb:author"));
  const queryClient = useQueryClient();
  const { pushToast } = useToast();
  const fileInputRef = useRef<HTMLInputElement>(null);
  const cameraInputRef = useRef<HTMLInputElement>(null);
  const seqRef = useRef(0);
  const preparation = useRef<AbortController | null>(null);
  useEffect(() => () => {
    seqRef.current++;
    preparation.current?.abort();
  }, []);

  const [dragging, setDragging] = useState(false);
  const [preparing, setPreparing] = useState(false);
  const [filename, setFilename] = useState("");
  const [previewUrl, setPreviewUrl] = useState("");
  const [focusPrompt, setFocusPrompt] = useState("");
  const [errorText, setErrorText] = useState<string | null>(null);
  const [result, setResult] = useState<VisionIdentifyResponse | null>(null);
  const [copied, setCopied] = useState(false);

  const identifyMutation = useMutation({
    retry: false,
    mutationFn: (vars: { seq: number; image_base64: string; filename: string; prompt?: string }) =>
      identifyObjects({
        ...(model && { model }),
        image_base64: vars.image_base64,
        filename: vars.filename,
        prompt: vars.prompt?.trim() || undefined,
      }),
    onSuccess: (data, vars) => {
      if (vars.seq !== seqRef.current) return;
      // A malformed response must not look like a successful empty list.
      if (
        !Array.isArray(data?.objects) || !Number.isFinite(data.elapsed_ms) ||
        typeof data.summary !== "string" ||
        [data.summary_th, data.summary_en, data.scene_type, data.filename].some(v => v !== undefined && typeof v !== "string") ||
        data.objects.some(obj =>
          typeof obj?.label !== "string" || !obj.label.trim() || typeof obj.category !== "string" ||
          !Number.isInteger(obj.count) || obj.count < 1 || !Number.isFinite(obj.confidence) || typeof obj.notes !== "string"
        )
      ) {
        setErrorText((th ? ERROR_MESSAGES_TH : ERROR_MESSAGES_EN).vision_invalid_response);
        return;
      }
      setErrorText(null);
      setResult(data);
    },
    onError: (err, vars) => {
      if (vars.seq !== seqRef.current) return;
      setResult(null);
      setErrorText(visionErrorMessage(err, th));
    },
  });

  const saveNoteMutation = useMutation({
    mutationFn: () => {
      if (!result) throw new Error("no result");
      const summary = localizedVisionSummary(result, th);
      const countTotal = result.objects.reduce((sum, item) => sum + Math.max(1, item.count), 0);
      const titleBase = `${th ? "ระบุวัตถุ" : "Object ID"}: ${result.filename || filename || (th ? "ภาพถ่าย" : "Photo")} (${countTotal})`;
      const tagSummary = (summary || result.objects.map((o) => `${o.label} x${o.count}`).join(", "))
        .replace(/\s+/g, " ")
        .trim()
        .slice(0, 190);
      return fetchJSON<{ item: Record<string, unknown> }>("/api/v2/workspace/notes", {
        method: "POST",
        body: JSON.stringify({
          title: titleBase.slice(0, 195),
          tags: tagSummary,
        }),
      });
    },
    onSuccess: () => {
      pushToast(th ? "บันทึกผลวิเคราะห์เป็นโน้ตแล้ว" : "Saved summary to notes", "success");
      void queryClient.invalidateQueries({ queryKey: ["module", "/api/v2/workspace/notes"] });
    },
    onError: () => {
      pushToast(th ? "บันทึกโน้ตไม่สำเร็จ ลองใหม่อีกครั้ง" : "Could not save to notes. Try again.", "error");
    },
  });

  const saveKbDraftMutation = useMutation({
    mutationFn: () => {
      if (!result) throw new Error("no result");
      const title = `${th ? "บันทึกการระบุวัตถุ" : "Object Identification"}: ${result.filename || filename || (th ? "ภาพถ่าย" : "Photo")}`;
      const body = formatVisionSummaryMarkdown(result, th);
      return saveKbDraft(title, body, [result.scene_type || "general"]);
    },
    onSuccess: () => {
      pushToast(th ? "บันทึกเป็นฉบับร่างคลังความรู้แล้ว" : "Saved as Knowledge Base draft", "success");
    },
    onError: () => {
      pushToast(
        th ? "บันทึกฉบับร่างคลังความรู้ไม่สำเร็จ ลองใหม่อีกครั้ง" : "Could not save Knowledge Base draft.",
        "error",
      );
    },
  });

  async function handleFile(file: File) {
    // A new selection supersedes the previous image even if preparation fails.
    const seq = ++seqRef.current;
    preparation.current?.abort();
    preparation.current = new AbortController();
    identifyMutation.reset();
    setPreparing(true);
    setFilename("");
    setPreviewUrl("");
    setResult(null);
    setErrorText(null);
    setCopied(false);
    try {
      const prepared = await prepareAttachment(file, preparation.current.signal);
      if (seq !== seqRef.current) return;
      if (prepared.kind !== "image") {
        setErrorText(
          th
            ? "การระบุวัตถุรองรับเฉพาะไฟล์รูปภาพ JPG, PNG หรือ WebP เท่านั้น"
            : "Object identification supports JPG, PNG, or WebP images only.",
        );
        return;
      }
      // Both versions are re-encoded canvases. Skip OCR's document rotation and cropping for photos.
      const photo = prepared.original ?? prepared.dataUrl;
      setFilename(prepared.name);
      setPreviewUrl(photo);
      identifyMutation.mutate({
        seq,
        image_base64: photo,
        filename: prepared.name,
        prompt: focusPrompt,
      });
    } catch (err) {
      if (seq !== seqRef.current) return;
      const refused = refusalText(err, th);
      setErrorText(
        refused ??
          (th
            ? "เปิดไฟล์รูปภาพนี้ไม่ได้ ลองเลือกรูปภาพ JPG, PNG หรือ WebP อื่น"
            : "Could not open this image. Choose another JPG, PNG, or WebP file."),
      );
    } finally {
      if (seq === seqRef.current) setPreparing(false);
    }
  }

  function handleDrop(e: DragEvent<HTMLDivElement>) {
    e.preventDefault();
    setDragging(false);
    const file = e.dataTransfer.files?.[0];
    if (file) void handleFile(file);
  }

  function handleReanalyze() {
    if (!previewUrl) return;
    setResult(null);
    setErrorText(null);
    setCopied(false);
    const seq = ++seqRef.current;
    identifyMutation.mutate({
      seq,
      image_base64: previewUrl,
      filename: filename || "image.png",
      prompt: focusPrompt,
    });
  }

  async function handleCopySummary() {
    if (!result) return;
    const seq = seqRef.current;
    const text = formatVisionSummaryMarkdown(result, th);
    try {
      await navigator.clipboard.writeText(text);
      if (seq !== seqRef.current) return;
      setCopied(true);
      pushToast(th ? "คัดลอกสรุปผลการระบุวัตถุแล้ว" : "Copied identification summary", "success");
      setTimeout(() => { if (seq === seqRef.current) setCopied(false); }, 2000);
    } catch {
      if (seq !== seqRef.current) return;
      pushToast(th ? "คัดลอกไม่สำเร็จ กรุณาลองใหม่" : "Could not copy summary", "error");
    }
  }

  if (status.isError) return <div className="cl-card" role="alert">
    {th ? "โหลดรายการโมเดลไม่สำเร็จ" : "Could not load vision models."}
    <button type="button" className="cl-btn min-h-11" onClick={() => void status.refetch()}>{th ? "ลองใหม่" : "Retry"}</button>
  </div>;
  if (status.data?.vision_models !== undefined && !models.length) return (
    <p className="cl-card" role="status">{th ? "ยังไม่ได้ติดตั้งโมเดลวิเคราะห์ภาพ โปรดติดต่อผู้ดูแลระบบ" : "No vision model installed. Contact an administrator."}</p>
  );

  const totalCount = result ? result.objects.reduce((sum, obj) => sum + Math.max(1, obj.count), 0) : 0;
  const summaryText = result ? localizedVisionSummary(result, th) : "";
  const analyzing = Boolean(previewUrl && !result && !errorText);

  return (
    <div className="space-y-4" data-testid="object-identify-panel">
      <div className="cl-card space-y-3">
        {models.length > 0 && <label className="grid min-w-0 gap-1">
          {th ? "โมเดลวิเคราะห์ภาพ" : "Vision model"}
          <select className="cl-input min-h-11 min-w-0 max-w-full text-base" data-testid="vision-model" value={model} disabled={identifyMutation.isPending} onChange={event => setSelected(event.target.value)}>
            {models.map(name => <option key={name} value={name}>{name}</option>)}
          </select>
        </label>}
        <div className="cl-page-head">
          <div>
            <h2 className="cl-brand-mark text-base font-bold">
              <Search size={16} />
              <span>{th ? "ระบุวัตถุจากภาพด้วย AI ในเครื่องขององค์กร" : "Identify objects with your organisation's AI"}</span>
            </h2>
            <p className="cl-page-sub text-xs">
              {th
                ? "เลือกภาพเพื่อแยกประเภท นับจำนวน และสรุปรายละเอียดวัตถุ ถ่ายภาพได้หากอุปกรณ์รองรับ"
                : "Choose an image to classify, count, and summarize objects. You can take a photo if your device supports it."}
            </p>
          </div>
          <div className="cl-row">
            <button
              type="button"
              className="cl-btn"
              disabled={identifyMutation.isPending}
              onClick={() => cameraInputRef.current?.click()}
              data-testid="vision-camera-btn"
            >
              <Eye size={14} />
              {th ? "เลือกภาพ" : "Choose image"}
            </button>
            <input
              ref={cameraInputRef}
              type="file"
              accept="image/*"
              capture="environment"
              className="hidden"
              onChange={(e) => {
                const file = e.target.files?.[0];
                e.target.value = "";
                if (file) void handleFile(file);
              }}
            />
          </div>
        </div>

        <div className="flex flex-wrap items-end gap-2">
          <div className="min-w-0 flex-1">
            <label className="cl-auth-label" htmlFor="vision-focus-prompt">
              {th ? "คำแนะนำเพิ่มเติม (ไม่บังคับ)" : "Optional focus prompt"}
            </label>
            <input
              id="vision-focus-prompt"
              type="text"
              maxLength={400}
              className="cl-input w-full"
              value={focusPrompt}
              onChange={(e) => setFocusPrompt(e.target.value)}
              placeholder={th ? "เช่น นับกล่อง, ตรวจอุปกรณ์" : "e.g. count boxes, check gear"}
              data-testid="vision-focus-input"
            />
          </div>
          {previewUrl ? (
            <button
              type="button"
              className="cl-btn cl-btn-primary"
              disabled={identifyMutation.isPending}
              onClick={handleReanalyze}
              data-testid="vision-reanalyze-btn"
            >
              <RefreshCw size={14} />
              {th ? "วิเคราะห์อีกครั้ง" : "Re-analyze"}
            </button>
          ) : null}
        </div>

        <div
          className={`cl-ocr-dropzone${dragging ? " is-active" : ""}`}
          onDragOver={(e) => {
            e.preventDefault();
            setDragging(true);
          }}
          onDragLeave={() => setDragging(false)}
          onDrop={handleDrop}
          onClick={() => fileInputRef.current?.click()}
          role="button"
          tabIndex={0}
          data-testid="vision-dropzone"
          onKeyDown={(e) => {
            if (e.key === "Enter" || e.key === " ") {
              e.preventDefault();
              fileInputRef.current?.click();
            }
          }}
        >
          <input
            ref={fileInputRef}
            type="file"
            accept={PHOTO_ACCEPT}
            className="hidden"
            data-testid="vision-file-input"
            onChange={(e) => {
              const file = e.target.files?.[0];
              e.target.value = "";
              if (file) void handleFile(file);
            }}
          />
          <div className="flex flex-col items-center gap-2" data-wrap-ok>
            <Upload size={22} className="text-[var(--ring)]" />
            <strong className="text-sm">
              {analyzing
                ? th
                  ? `กำลังวิเคราะห์วัตถุใน ${filename}…`
                  : `Identifying objects in ${filename}…`
                : th
                  ? "ลากรูปภาพ เช่น HEIC, JPG, PNG หรือ WebP มาวาง หรือคลิกเพื่อเลือกไฟล์"
                  : "Drop a photo such as HEIC, JPG, PNG or WebP here, or click to choose a file"}
            </strong>
            {analyzing && <VisionWaitLine active th={th} />}
            <span className="cl-page-sub text-xs">
              {th
                ? "เมื่อใช้มือถือ ระบบจะส่งภาพต้นฉบับไปยัง Mac ขององค์กรเพื่อตรวจและย่อภาพ"
                : "On mobile, the app sends the original image to your organisation's Mac for checking and resizing."}
            </span>
          </div>
        </div>

        {preparing && <p className="cl-page-sub text-xs" role="status">{th ? "กำลังเตรียมภาพ…" : "Preparing image…"}</p>}
        {errorText ? (
          <div className="cl-auth-alert text-xs" role="alert" data-testid="vision-error">
            {errorText}
          </div>
        ) : null}
      </div>

      {previewUrl || result ? (
        <div className="cl-ocr-grid" data-testid="vision-result-view">
          <div className="cl-card space-y-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <strong className="text-sm">{th ? "ภาพตัวอย่างและสรุปผล" : "Image Preview & Summary"}</strong>
              {result ? (
                <div className="flex flex-wrap items-center gap-1.5">
                  <span className="cl-badge" data-testid="vision-scene-badge">
                    {formatSceneLabel(result.scene_type, th)}
                  </span>
                  <span className="cl-badge tabular-nums">
                    {th
                      ? `ใช้เวลา ${(result.elapsed_ms / 1000).toFixed(1)} วินาที`
                      : `${(result.elapsed_ms / 1000).toFixed(1)} s`}
                  </span>
                </div>
              ) : null}
            </div>

            {previewUrl ? (
              <img
                src={previewUrl}
                alt={filename || (th ? "ภาพที่อัปโหลดเพื่อระบุวัตถุ" : "Uploaded image for object identification")}
                className="cl-ocr-preview-img"
                data-testid="vision-preview-img"
              />
            ) : null}

            {summaryText ? (
              <div className="space-y-1">
                <span className="cl-auth-label">{th ? "สรุปจาก AI" : "AI Summary"}</span>
                <p className="text-sm leading-relaxed" data-testid="vision-summary-text">
                  {summaryText}
                </p>
              </div>
            ) : null}
          </div>

          <div className="cl-card space-y-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <strong className="text-sm">{th ? "รายการวัตถุที่ตรวจพบ" : "Detected Objects"}</strong>
              {result ? (
                <span className="cl-badge tabular-nums" role="status" data-testid="vision-count-badge">
                  {th
                    ? `${result.objects.length} รายการ · รวม ${totalCount} ชิ้น`
                    : `${result.objects.length} types · ${totalCount} total`}
                </span>
              ) : null}
            </div>

            {result ? (
              result.objects.length === 0 ? (
                <p className="cl-page-sub text-xs" data-testid="vision-empty-objects">
                  {th
                    ? "ไม่พบวัตถุที่ระบุได้ชัดเจนในภาพนี้ ลองถ่ายภาพให้ใกล้ขึ้นหรือเพิ่มแสงสว่าง"
                    : "No distinct objects were clearly identified. Try a closer or better-lit photo."}
                </p>
              ) : (
                <div className="cl-table-wrap min-w-0 overflow-x-auto">
                  <table className="cl-table cl-table-stack" data-testid="vision-objects-table">
                    <thead>
                      <tr>
                        <th>{th ? "วัตถุ" : "Object"}</th>
                        <th>{th ? "หมวดหมู่" : "Category"}</th>
                        <th>{th ? "จำนวน" : "Count"}</th>
                        <th>{th ? "ความมั่นใจ" : "Confidence"}</th>
                        <th>{th ? "รายละเอียด" : "Notes"}</th>
                      </tr>
                    </thead>
                    <tbody>
                      {result.objects.map((obj, idx) => (
                        <tr key={`${obj.label}-${idx}`}>
                          <td data-label={th ? "วัตถุ" : "Object"} className="font-medium">
                            {obj.label}
                          </td>
                          <td data-label={th ? "หมวดหมู่" : "Category"}>
                            <span className="cl-badge">{obj.category}</span>
                          </td>
                          <td data-label={th ? "จำนวน" : "Count"} className="tabular-nums">
                            {obj.count}
                          </td>
                          <td data-label={th ? "ความมั่นใจ" : "Confidence"} className="tabular-nums">
                            {Math.round(Math.max(0, Math.min(1, obj.confidence)) * 100)}%
                          </td>
                          <td data-label={th ? "รายละเอียด" : "Notes"} className="text-xs">
                            {obj.notes || "—"}
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )
            ) : (
              <p className="cl-page-sub text-xs" role="status">
                {errorText
                  ? th
                    ? "วิเคราะห์ไม่สำเร็จ ดูข้อความด้านบนหรือเลือกภาพอื่น"
                    : "Analysis failed. Check the message above or choose another image."
                  : th ? "กำลังประมวลผลภาพ..." : "Processing image..."}
              </p>
            )}

            {result ? (
              <div className="flex flex-wrap items-center gap-2 pt-1">
                <p id="vision-output-help" className="cl-page-sub w-full text-xs">
                  {th
                    ? "ผลนี้จะหายเมื่อออกจากหน้านี้ คัดลอกสรุปพร้อมประเภทภาพและรายละเอียดวัตถุได้ ส่วนโน้ตใช้ชื่อไฟล์และจำนวนรวมเป็นชื่อเรื่อง ใช้สรุปย่อหรือชื่อและจำนวนวัตถุเป็นแท็ก"
                    : "This result clears when you leave this panel. Copy includes the scene, summary and object details. Notes use the filename and total for the title, with short tags from the summary or object names and counts."}
                </p>
                <button
                  type="button"
                  className="cl-btn"
                  aria-describedby="vision-output-help"
                  onClick={() => void handleCopySummary()}
                  data-testid="vision-copy-btn"
                >
                  {copied ? <Check size={14} /> : <Copy size={14} />}
                  {copied ? (th ? "คัดลอกแล้ว" : "Copied") : th ? "คัดลอกสรุป" : "Copy summary"}
                </button>
                <button
                  type="button"
                  className="cl-btn"
                  aria-describedby="vision-output-help"
                  disabled={saveNoteMutation.isPending}
                  onClick={() => saveNoteMutation.mutate()}
                  data-testid="vision-save-note-btn"
                >
                  <FileText size={14} />
                  {th ? "บันทึกเป็นโน้ต" : "Save to notes"}
                </button>
                {canAuthorKb ? (
                  <button
                    type="button"
                    className="cl-btn"
                    disabled={saveKbDraftMutation.isPending}
                    onClick={() => saveKbDraftMutation.mutate()}
                    data-testid="vision-save-kb-btn"
                  >
                    <BookOpen size={14} />
                    {th ? "บันทึกฉบับร่างคลังความรู้" : "Save KB draft"}
                  </button>
                ) : null}
              </div>
            ) : null}
          </div>
        </div>
      ) : null}
    </div>
  );
}
