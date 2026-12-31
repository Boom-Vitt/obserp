import type * as PdfJs from "pdfjs-dist";
import pdfjsUrl from "pdfjs-dist/build/pdf.min.mjs?url";
import workerUrl from "pdfjs-dist/build/pdf.worker.min.mjs?url";
import { AttachmentRejected, attachmentErrorText, DOCUMENT_ACCEPT, fileReviewMessage, isTextDocument, prepareLocalFile } from "../../lib/storageFilesApi";
import { preparePage } from "./pagePrep";
import { KernelRefusal, scanOCR, type OCRScanResult } from "./streamClient";

// The Mac verifies each file before the browser opens it. OCR preparation does not store a chat attachment.
// PDF.js is loaded only for PDFs. Mixed pages keep native text and read graphics separately.
// Contrast adjustments are for preview only. OCR reads the checked, bounded original.
export const ATTACH_ACCEPT = DOCUMENT_ACCEPT;
const ATTACH_MAX_MB = 20;
const PDF_MAX_PAGES = 12;
const PDF_MAX_TEXT = 30_000; // Unicode code points including page markers, like ai_ocr.go.
const MAX_EDGE = 1800; // the kernel takes at most 2400 px a side and 4 million pixels
const PDF_TIMEOUT_MS = 30_000; // a PDF that takes longer to open and render is refused, not retried

type Refusal = "type" | "size" | "pages" | "password" | "unreadable" | "empty" | "refused";
const REFUSALS: Record<Refusal, [th: string, en: string]> = {
  type: ["เลือกรูปถ่าย, PDF, Word (.docx), Excel (.xlsx) หรือไฟล์ข้อความ", "Choose a photo, PDF, Word (.docx), Excel (.xlsx) or text file."],
  size: [
    `ไฟล์ใหญ่เกิน ${ATTACH_MAX_MB} MB ลองลดขนาดหรือแบ่งเอกสารแล้วเลือกอีกครั้ง`,
    `The file is over ${ATTACH_MAX_MB} MB. Reduce its size or split the document.`,
  ],
  pages: [
    `PDF มีเกิน ${PDF_MAX_PAGES} หน้า แนบ PDF ที่ไม่เกิน ${PDF_MAX_PAGES} หน้า`,
    `The PDF has more than ${PDF_MAX_PAGES} pages. Attach one with up to ${PDF_MAX_PAGES} pages.`,
  ],
  password: ["PDF นี้มีรหัสผ่าน เอารหัสผ่านออกก่อนแล้วแนบใหม่", "This PDF has a password. Remove it and attach the file again."],
  unreadable: ["เปิดไฟล์นี้ไม่ได้ แนบไฟล์ PDF, JPG หรือ PNG ที่เปิดได้", "This file could not be opened. Attach a PDF, JPG or PNG that opens."],
  empty: ["ไม่พบข้อความใน PDF นี้ ลองแนบไฟล์ที่ชัดกว่านี้", "No text was found in this PDF. Try a clearer file."],
  refused: ["อ่านไฟล์นี้ไม่ได้ ลองส่งออกรูปใหม่หรือบันทึกเป็น PDF แล้วลองอีกครั้ง", "Cannot read the file. Export the photo again or save the document as PDF."],
};

// The kernel words its refusals in Thai; the English page says them here by code, else the generic sentence.
const KERNEL_EN: Record<string, string> = {
  pdf_text_too_long: "The PDF text is over 30,000 characters. Attach a shorter PDF.",
  scan_failed: "The document could not be read. Try again, or tell your administrator if it keeps failing.",
};

class AttachmentRefused extends Error {
  constructor(readonly reason: Refusal) {
    super(REFUSALS[reason][0]);
    this.name = "AttachmentRefused";
  }
}

/**
 * File review notices are localised by code in both languages. Other kernel refusals
 * can supply a Thai sentence. Never display a code or an HTTP status.
 */
export function refusalText(err: unknown, th: boolean): string | null {
  if (err instanceof AttachmentRejected) return attachmentErrorText(err, th);
  if (err instanceof KernelRefusal) {
    const review = fileReviewMessage(err.code, th);
    if (review) return review;
    return th ? (/[\u0E00-\u0E7F]/.test(err.message) ? err.message : REFUSALS.refused[0]) : KERNEL_EN[err.code] ?? REFUSALS.refused[1];
  }
  return err instanceof AttachmentRefused ? REFUSALS[err.reason][th ? 0 : 1] : null;
}

// An image-only layer must never be used as the original receipt for a claim.
export type PdfPage = { text: string; scan?: string } | { image: string; original?: string };
// ocr_id: the PDF was already scanned (an earlier chat turn); pages is then empty.
export type PreparedPdf = { kind: "pdf"; name: string; pages: PdfPage[]; ocr_id?: string };
export type PreparedAttachment = { kind: "image"; name: string; dataUrl: string; original?: string } | PreparedPdf;

export async function prepareAttachment(file: File, signal?: AbortSignal, previewType?: string): Promise<PreparedAttachment> {
  if (file.size > ATTACH_MAX_MB * 1024 * 1024) throw new AttachmentRefused("size");
  if (!file.size) throw new AttachmentRejected("empty_file");
  signal?.throwIfAborted();
  if (!previewType && isTextDocument(file)) {
    const res = await prepareLocalFile(file, "prepare_document", signal);
    const data = await res.json().catch(() => null);
    if (typeof data?.text !== "string" || !data.text.trim() || [...data.text].length > PDF_MAX_TEXT)
      throw new AttachmentRejected("scan_not_verified");
    return { kind: "pdf", name: file.name, pages: [{ text: data.text }] };
  }
  const bytes = new Uint8Array(await file.slice(0, 12).arrayBuffer());
  signal?.throwIfAborted();
  const type = sniff(bytes);
  if (previewType && type !== previewType) throw new AttachmentRejected("scan_not_verified");
  if (type === "application/pdf") {
    const pdf = previewType ? file : await (await prepareLocalFile(file, "prepare_pdf", signal)).blob();
    if (!previewType && (pdf.type !== type || pdf.size > ATTACH_MAX_MB * 1024 * 1024 || sniff(new Uint8Array(await pdf.slice(0, 12).arrayBuffer())) !== type))
      throw new AttachmentRejected("scan_not_verified");
    signal?.throwIfAborted();
    return { kind: "pdf", name: file.name, pages: await readPdf(new Uint8Array(await pdf.arrayBuffer())) };
  }
  let blob: Blob;
  if (previewType && type) {
    blob = file.slice(0, file.size, type);
  } else {
    if (!hasPhotoHeader(bytes, type)) throw new AttachmentRefused("type");
    const res = await prepareLocalFile(file, "prepare_image", signal);
    blob = await res.blob();
    const header = new Uint8Array(await blob.slice(0, 12).arrayBuffer());
    if (blob.size > 3 * 1024 * 1024 || !["image/jpeg", "image/png"].includes(blob.type) || sniff(header) !== blob.type)
      throw new AttachmentRejected("scan_not_verified");
    signal?.throwIfAborted();
    // prepare_image already returned a bounded, oriented, metadata-free raster.
    // Re-encoding in WebKit changes the pixels and breaks the second OCR check.
    const dataUrl = await new Promise<string>((resolve, reject) => {
      const reader = new FileReader();
      reader.onerror = () => reject(new AttachmentRefused("unreadable"));
      reader.onload = () => typeof reader.result === "string"
        ? resolve(reader.result) : reject(new AttachmentRefused("unreadable"));
      reader.readAsDataURL(blob);
    });
    signal?.throwIfAborted();
    return { kind: "image", name: file.name, dataUrl };
  }
  const { image, original } = await shrinkImage(blob);
  return { kind: "image", name: file.name, dataUrl: image, original };
}

// A picker hint only. The Mac must still validate and decode the original file.
export function hasPhotoHeader(bytes: Uint8Array, type = sniff(bytes)): boolean {
  return type ? type.startsWith("image/") : /^(?:BM|GIF8[79]a|II\*\0|MM\0\*|[\s\S]{4}ftyp)/.test(String.fromCharCode(...bytes));
}

export function sniff(b: Uint8Array): string | null {
  const at = (s: string, offset = 0) => [...s].every((c, i) => b[offset + i] === c.charCodeAt(0));
  if (at("%PDF-")) return "application/pdf";
  if (at("\x89PNG\r\n\x1a\n")) return "image/png";
  if (at("\xff\xd8\xff")) return "image/jpeg";
  if (at("RIFF") && at("WEBP", 8)) return "image/webp";
  return null;
}

// Scanned PDFs may already have an invisible text layer over the same printed lines.
function mergePageText(text: string, read: string) {
  if (!read.trim()) return text;
  const key = (line: string) => line.normalize("NFC").toLowerCase().replace(/\s+/g, "").replace(/(\d),(?=\d{3}(?!\d))/g, "$1");
  const typed = new Set(text.split(/\r?\n/).map(key));
  const extra = read.split(/\r?\n/).filter(line => line.trim() && !typed.has(key(line)));
  return [text, ...extra].join("\n");
}

/**
 * One saved scan for a PDF. A one-page scan goes through the scan as an image, like a photo. Otherwise the pages'
 * text, with scanned pages read by the OCR first, is joined in page order and scanned as text, each page under a
 * "--- หน้า n ---" line that the kernel uses for the fields' pages and the chat for "หน้า n" (ai_ocr.go pageMarker).
 * live() is asked before every request: once the caller's chat or scan has ended (New Chat, a closed panel, sign-out),
 * no later page is read and nothing is saved under whoever is signed in by then.
 */
export async function scanPdf(pdf: PreparedPdf, mode: "accounting" | "payment_slip" | "general", live: () => boolean = () => true, output_template?: Parameters<typeof scanOCR>[0]["output_template"]): Promise<OCRScanResult> {
  const scan = (req: Parameters<typeof scanOCR>[0]) => {
    if (!live()) throw new DOMException("aborted", "AbortError");
    return scanOCR(req.save_history ? { ...req, output_template } : req);
  };
  const [first] = pdf.pages;
  if (pdf.pages.length === 1 && "image" in first) {
    return scan({ image_base64: first.original ?? first.image, filename: pdf.name, mode, save_history: true });
  }
  const texts: string[] = [];
  for (const page of pdf.pages) {
    const image = "image" in page ? page.original ?? page.image : page.scan;
    const read = image === undefined ? "" : (await scan({ image_base64: image, filename: pdf.name, mode: "general", save_history: false })).raw_text;
    if (typeof read !== "string") throw new AttachmentRefused("unreadable");
    texts.push("text" in page ? mergePageText(page.text, read) : read);
  }
  if (!texts.some((t) => t.trim())) throw new AttachmentRefused("empty");
  const text = pdf.pages.length === 1 ? texts[0].trim() : texts.map((t, i) => `--- หน้า ${i + 1} ---\n${t.trim()}`).join("\n\n");
  if (text.length > PDF_MAX_TEXT && (text.length > 2 * PDF_MAX_TEXT || [...text].length > PDF_MAX_TEXT))
    throw new AttachmentRejected("text_too_long");
  const res = await scan({ text, filename: pdf.name, mode, save_history: true });
  // D3 (F16): a page with no text was dropped silently; name it so the reviewer can rescan.
  const blank = texts.flatMap((t, i) => (t.trim() ? [] : [i + 1]));
  return blank.length ? { ...res, blank_pages: blank } : res;
}

async function readPdf(data: Uint8Array): Promise<PdfPage[]> {
  // PDF.js ships as its own unchanged files, licence header included (NOTICE), not re-minified into the app.
  const pdfjs: typeof PdfJs = await import(/* @vite-ignore */ pdfjsUrl);
  pdfjs.GlobalWorkerOptions.workerSrc = workerUrl;
  // The app's CSP allows no WebAssembly; the decoder for black-and-white scans (JBIG2, CCITT) is the plain-JS
  // build that vite.config.ts copies to /pdfjs/. No isEvalSupported: PDF.js 6 removed that option together with the
  // font-path eval it guarded (CVE-2024-4367), attachments.test.ts checks no eval ships, and the CSP forbids eval.
  const task = pdfjs.getDocument({ data, useWasm: false, stopAtErrors: true, wasmUrl: new URL("/pdfjs/", location.href).href });
  const op = pdfjs.OPS;
  const images = new Set([
    op.paintXObject, op.paintImageXObject, op.paintInlineImageXObject, op.paintInlineImageXObjectGroup,
    op.paintImageMaskXObject, op.paintImageMaskXObjectGroup, op.paintImageMaskXObjectRepeat,
    op.paintImageXObjectRepeat, op.paintSolidColorImageMask,
  ]);
  const glyphs = new Set([op.showText, op.showSpacedText, op.nextLineShowText, op.nextLineSetSpacingShowText]);
  // No onPassword: a password PDF fails once with PasswordException. Destroying the task on the timeout makes
  // whatever PDF.js is doing reject, and every failure becomes one refusal.
  const timer = setTimeout(() => void task.destroy(), PDF_TIMEOUT_MS);
  try {
    const doc = await task.promise;
    if (doc.numPages > PDF_MAX_PAGES) throw new AttachmentRefused("pages");
    const pages: PdfPage[] = [];
    for (let n = 1; n <= doc.numPages; n++) {
      const page = await doc.getPage(n);
      const { items } = await page.getTextContent();
      const text = items.map((i) => ("str" in i ? i.str + (i.hasEOL ? "\n" : "") : "")).join("").trim();
      const letters = readableLetters(text);
      if (letters && (await page.getOperatorList()).fnArray.some(code => images.has(code))) {
        // Suppress text painting only, keeping image transforms, masks and drawing order.
        const raster = await renderPage(page, glyphs);
        pages.push({ text, scan: raster.original ?? raster.image });
      } else {
        pages.push(letters >= 20 ? { text } : await renderPage(page));
      }
      page.cleanup();
    }
    return pages;
  } catch (err) {
    if (err instanceof AttachmentRefused) throw err;
    throw new AttachmentRefused((err as Error | null)?.name === "PasswordException" ? "password" : "unreadable");
  } finally {
    clearTimeout(timer);
    void task.destroy();
  }
}

// Old Thai fonts without a Unicode map give symbols instead of letters; such a page is read by the OCR like a scan.
function readableLetters(text: string) {
  const letters = text.match(/[฀-๿A-Za-z0-9]/g)?.length ?? 0;
  return letters * 2 >= text.replace(/\s/g, "").length ? letters : 0;
}

async function renderPage(page: PdfJs.PDFPageProxy, skip?: Set<number>) {
  const base = page.getViewport({ scale: 1 });
  const viewport = page.getViewport({ scale: MAX_EDGE / Math.max(base.width, base.height) });
  const canvas = sizedCanvas(viewport.width, viewport.height);
  await page.render({ canvas, viewport, operationsFilter: skip ? (i, list) => !skip.has(list.fnArray[i]) : undefined }).promise;
  return prepared(canvas);
}

// The `<img>` decode applies the photo's EXIF orientation (image-orientation: from-image is the default).
async function shrinkImage(blob: Blob) {
  const url = URL.createObjectURL(blob);
  try {
    const img = await new Promise<HTMLImageElement>((resolve, reject) => {
      const el = new Image();
      el.onload = () => resolve(el);
      el.onerror = () => reject(new AttachmentRefused("unreadable"));
      el.src = url;
    });
    const scale = Math.min(1, MAX_EDGE / Math.max(img.width, img.height));
    const canvas = sizedCanvas(img.width * scale, img.height * scale);
    const ctx = canvas.getContext("2d");
    if (!ctx) throw new AttachmentRefused("unreadable");
    ctx.drawImage(img, 0, 0, canvas.width, canvas.height);
    return prepared(canvas);
  } finally {
    URL.revokeObjectURL(url);
  }
}

function prepared(canvas: HTMLCanvasElement): { image: string; original?: string } {
  const ctx = canvas.getContext("2d", { willReadFrequently: true });
  if (!ctx) throw new AttachmentRefused("unreadable");
  const { image, steps } = preparePage(ctx.getImageData(0, 0, canvas.width, canvas.height));
  if (!steps.length) return { image: encodeCanvas(canvas) };
  const out = sizedCanvas(image.width, image.height);
  const octx = out.getContext("2d");
  const pixels = octx?.createImageData(image.width, image.height);
  if (!octx || !pixels) throw new AttachmentRefused("unreadable");
  pixels.data.set(image.data);
  octx.putImageData(pixels, 0, 0);
  return { image: encodeCanvas(out), original: encodeCanvas(canvas) };
}

function sizedCanvas(w: number, h: number) {
  const canvas = document.createElement("canvas");
  canvas.width = Math.max(1, Math.round(w));
  canvas.height = Math.max(1, Math.round(h));
  return canvas;
}

// Lossless PNG suits receipts and scans; JPEG 0.9 when the PNG would pass the kernel's 3 MiB.
function encodeCanvas(canvas: HTMLCanvasElement) {
  const png = canvas.toDataURL("image/png");
  return png.length > 2_800_000 ? canvas.toDataURL("image/jpeg", 0.9) : png;
}
