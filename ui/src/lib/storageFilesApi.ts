import { notifyUnauthorized } from "./api";
import { isNativeMobileShell } from "./platform";
import { workspaceFetch, workspaceGeneration } from "./workspaceFetch";

const BASE = "/api/v2/storage/files";
export interface StoredAttachmentRef {
  id: string;
  sha256: string;
  filename: string;
  content_type: string;
  size_bytes: number;
  scan_status: string;
  preview_url: string;
  download_url: string;
}

export class AttachmentRejected extends Error {
  constructor(readonly reason: string) {
    super(reason);
  }
}

// A restored message is untrusted. Only display scanned files from our storage route.
export function storedAttachments(input: unknown): StoredAttachmentRef[] {
  if (!Array.isArray(input)) return [];
  return input.slice(0, 10).flatMap((file) => {
    if (
      !file ||
      typeof file.id !== "string" ||
      !/^[\w.-]+$/.test(file.id) ||
      /^\.+$/.test(file.id) ||
      !["clean", "sanitized"].includes(file.scan_status) ||
      typeof file.filename !== "string" ||
      typeof (file.content_type ?? file.mime_type) !== "string" ||
      typeof file.sha256 !== "string" ||
      !Number.isSafeInteger(file.size_bytes) ||
      file.size_bytes < 0
    )
      return [];
    const download_url = BASE + "/" + encodeURIComponent(file.id);
    const { id, sha256, filename, size_bytes, scan_status } = file;
    const content_type = file.content_type ?? file.mime_type;
    return [{ id, sha256, filename, content_type, size_bytes, scan_status, download_url, preview_url: download_url + "/preview" }];
  });
}

export const PHOTO_ACCEPT = "image/*,.heic,.heif,.avif,.tif,.tiff,.bmp,.gif,.webp,.jfif";
const documents = ["docx", "xlsx", "csv", "tsv", "txt", "md", "markdown", "log", "text", "json"];
export const DOCUMENT_ACCEPT = PHOTO_ACCEPT + ",application/pdf,.pdf,." + documents.join(",.");
export const isTextDocument = (file: File) => documents.some((ext) => file.name.toLowerCase().endsWith("." + ext));

// File checks can fail during preparation, upload or the later request to read a stored file.
// Never display the scanner's details or claim that an existing file was deleted.
const held = ["ยังไม่อนุญาตให้เก็บหรือส่งต่อรายการนี้ ตรวจไฟล์ต้นฉบับ หากเป็นเอกสารทั่วไป ให้ถ่ายเต็มหน้าในแสงสม่ำเสมอ ไม่มีเงาหรือแสงสะท้อน", "This content is not approved for storage or sharing. Check the original. For photos, capture the full page in even light without shadows or glare."] as const;
const reviewMessages: Record<string, readonly [string, string]> = {
  knowledge_fields_unverified: ["ตรวจสอบตัวเลขในเอกสารกับต้นฉบับก่อนนำเข้า เช่น เลขภาษีและยอดรวม", "Check the numbers in the original document, including tax IDs and totals, before importing."],
  attachment_review_unavailable: ["ขณะนี้ยังตรวจไฟล์ไม่ได้ กรุณาลองใหม่ภายหลัง", "File review is unavailable. Try again later."],
  attachment_unreadable: ["ไม่พบข้อความที่อ่านได้ในไฟล์แนบ ลองเลือกไฟล์ที่ชัดขึ้น", "No readable text was found in the attachment. Try a clearer file."],
  patient_data_blocked: held,
  unsafe_or_unsupported_file: held,
};

export function fileReviewMessage(code: unknown, th: boolean): string | undefined {
  return typeof code === "string" && Object.hasOwn(reviewMessages, code) ? reviewMessages[code][th ? 0 : 1] : undefined;
}

export function fileReviewCode(body: { reason?: unknown; code?: unknown; error?: unknown } | null): string | undefined {
  return [body?.reason, body?.code, body?.error].find((code): code is string =>
    typeof code === "string" && Object.hasOwn(reviewMessages, code));
}

export function attachmentErrorText(error: AttachmentRejected, th: boolean): string {
  const review = fileReviewMessage(error.reason, th);
  if (review) return review;
  switch (error.reason) {
    case "file_unreadable": return th ? "เปิดไฟล์ในเครื่องไม่ได้ รอให้รูปโหลดจาก iCloud เสร็จแล้วเลือกอีกครั้ง" : "Cannot read this file. Let it finish downloading to your device, then select it again.";
    case "connection_lost": return th ? "ติดต่อ Mac ไม่ได้ ตรวจสอบเครือข่ายและดูว่ามีรายการแล้วหรือยังก่อนลองใหม่" : "Cannot reach the Mac. Check the connection and look for the file before retrying.";
    case "login_required": return th ? "กรุณาเข้าสู่ระบบอีกครั้งก่อนแนบไฟล์" : "Sign in again before attaching a file.";
    case "room_unavailable": return th ? "แนบไฟล์ในห้องนี้ไม่ได้ ตรวจสอบสาขาหรือเปิดแชทใหม่แล้วแนบอีกครั้ง" : "This chat cannot accept files. Check your branch or start a new chat and reattach the file.";
    case "service_unavailable": return th ? "ระบบรับไฟล์บน Mac ยังไม่พร้อม ตรวจสอบการเชื่อมต่อแล้วลองใหม่" : "The Mac file service is unavailable. Check the connection and try again.";
    case "upload_invalid": return th ? "Mac อ่านข้อมูลที่ส่งมาไม่ได้ ลองเลือกไฟล์จากแอปไฟล์อีกครั้ง" : "The Mac could not read this upload. Choose the original from Files and try again.";
    case "empty_file": return th ? "ไฟล์ว่าง ลองเลือกรูปหรือเอกสารต้นฉบับอีกครั้ง" : "The file is empty. Select the original file again.";
    case "file_too_large": return th ? "ไฟล์หรือภาพใหญ่เกินไป ลองลดขนาดหรือแบ่งเอกสาร" : "This file or image is too large. Reduce the resolution or split the document.";
    case "unsupported_image": return th ? "เปิดภาพนี้ไม่ได้ ลองเลือกรูปนิ่งหรือส่งออกเป็น JPEG หรือ PNG" : "Cannot read this image. Select a still photo or export as JPEG or PNG.";
    case "unsupported_document": return th ? "ยังอ่านเอกสารชนิดนี้ไม่ได้ ลองบันทึกเป็น PDF ก่อน" : "Unsupported document. Save it as a PDF and try again.";
    case "office_media": return th ? "แนบไฟล์นี้ไม่ได้ เพราะมีรูปแทรกหรือส่วนที่ตรวจไม่ได้ ลองสแกนเฉพาะข้อความและสแกนรูปแยกกัน" : "This file contains embedded images or other unchecked parts. Scan the text and images separately.";
    case "text_too_long": return th ? "ข้อความยาวเกิน 30,000 ตัวอักษร แบ่งเอกสารแล้วลองอีกครั้ง" : "Text exceeds 30,000 characters. Split the document and try again.";
    case "access_denied": return th ? "บัญชีนี้ไม่มีสิทธิ์แนบไฟล์ในพื้นที่นี้" : "Your account cannot attach files in this workspace.";
    case "scan_not_verified": return th ? "ยืนยันผลตรวจไฟล์ไม่ได้ กรุณาลองใหม่" : "File verification did not complete. Try again.";
    case "choose_operating_site": return th ? "เลือกสาขาที่ทำงานก่อน แล้วแนบไฟล์อีกครั้ง" : "Choose your branch before attaching the file.";
    case "operating_site_changed": return th ? "สาขาเปลี่ยนแล้ว ตรวจสอบสาขาก่อนแนบไฟล์อีกครั้ง" : "Your branch changed. Check it before attaching the file again.";
    case "identity_changed": return th ? "บัญชีเปลี่ยนแล้ว ตรวจสอบบัญชีก่อนแนบไฟล์อีกครั้ง" : "Your account changed. Check it before attaching the file again.";
    default: return th ? "ตรวจสอบไฟล์ไม่ผ่าน ลองถ่ายในแสงสม่ำเสมอ หรือเลือกไฟล์ต้นฉบับที่ไม่ติดรหัสผ่าน" : "Could not verify this file. Try a photo in even lighting or an original file without a password.";
  }
}

async function sendFile(file: File, body: FormData, signal?: AbortSignal, url = BASE) {
  signal?.throwIfAborted();
  let data: Blob = file;
  if (isNativeMobileShell()) {
    if (!file.size) throw new AttachmentRejected("empty_file");
    if (file.size > 25 * 1024 * 1024) throw new AttachmentRejected("file_too_large");
    // WebKit's picker may release the temporary URL as soon as the input resets.
    const scope = workspaceGeneration();
    const bytes = await file.arrayBuffer().catch(() => null);
    signal?.throwIfAborted();
    if (scope !== workspaceGeneration()) throw new AttachmentRejected("operating_site_changed");
    if (!bytes || bytes.byteLength !== file.size) throw new AttachmentRejected("file_unreadable");
    data = new Blob([bytes], { type: file.type });
  }
  body.set("file", data, file.name || "upload");
  const response = await workspaceFetch(url, { method: "POST", credentials: "same-origin", body, signal }).catch(error => {
    if (signal?.aborted || error?.name === "AbortError") throw error;
    throw new AttachmentRejected("connection_lost");
  });
  if (response.ok) return response;
  if (response.status === 401) { notifyUnauthorized(); throw new AttachmentRejected("login_required"); }
  if (response.status === 400) throw new AttachmentRejected("upload_invalid");
  if (response.status === 403) throw new AttachmentRejected("access_denied");
  if (response.status === 404 && url === BASE && (body.has("conversation_id") || body.has("bot_id"))) throw new AttachmentRejected("room_unavailable");
  if (response.status === 413) throw new AttachmentRejected("file_too_large");
  if (response.status === 422 || response.status === 409 || response.status === 503) {
    const data = await response.json().catch(() => null);
    const review = fileReviewCode(data);
    if (response.status === 503 && !review) throw new AttachmentRejected("service_unavailable");
    const reason = review ?? data?.reason ?? data?.code ?? data?.error;
    throw new AttachmentRejected(typeof reason === "string" ? reason.slice(0, 120) : "attachment_rejected");
  }
  throw new AttachmentRejected("service_unavailable");
}

export async function uploadDriveFile(file: File) {
  const response = await sendFile(file, new FormData(), undefined, "/api/v2/workspace/drive");
  if (response.status !== 201 || !(await response.json()).item?.id) throw new AttachmentRejected("scan_not_verified");
}

export async function prepareLocalFile(file: File, purpose: "prepare_document" | "prepare_image" | "prepare_pdf", signal?: AbortSignal) {
  const body = new FormData();
  body.set("purpose", purpose);
  body.set("scope", purpose);
  const response = await sendFile(file, body, signal);
  if (response.status !== 200) throw new AttachmentRejected("scan_not_verified");
  return response;
}

interface UploadOptions {
  purpose?: string;
  conversationId?: string | null;
  botId?: string | null;
  signal?: AbortSignal;
}

export async function uploadStoredAttachment(file: File, opts: UploadOptions = {}): Promise<StoredAttachmentRef> {
  const body = new FormData();
  body.set("purpose", opts.purpose ?? "chat");
  body.set("scope", opts.purpose === "kb" ? "kb" : "chat");
  if (opts.conversationId) body.set("conversation_id", opts.conversationId);
  if (opts.botId) body.set("bot_id", opts.botId);
  const response = await sendFile(file, body, opts.signal);
  const data = await response.json().catch(() => null);
  const [ref] = storedAttachments([data?.item ?? data?.file ?? data]);
  if (!ref) throw new AttachmentRejected("scan_not_verified");
  return ref;
}
