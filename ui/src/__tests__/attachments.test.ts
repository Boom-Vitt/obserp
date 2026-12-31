import { readFileSync } from "node:fs";
import { describe, expect, it, vi } from "vitest";
import { ATTACH_ACCEPT, prepareAttachment, refusalText, sniff } from "../components/ai/attachments";
import { KernelRefusal, scanOCR } from "../components/ai/streamClient";
import { chatErrorEN, chatErrorTH } from "../lib/aiChat";
import { attachmentErrorText, AttachmentRejected } from "../lib/storageFilesApi";

const bytes = (s: string) => Uint8Array.from(s, (c) => c.charCodeAt(0));
const refusal = (file: File) => prepareAttachment(file).then(() => null, (err: unknown) => refusalText(err, true));

describe("attachments", () => {
  it("sends only paired, non-storing requests for text or Office documents and converted photos", async () => {
    const calls: string[] = [];
    const send = vi.spyOn(globalThis, "fetch").mockImplementation(async (_url, init) => {
      const body = init?.body as FormData;
      const mode = String(body.get("scope"));
      expect(body.get("purpose")).toBe(mode);
      expect(body.get("file")).toBeInstanceOf(File);
      calls.push(mode);
      if (mode === "prepare_document") return Response.json({ text: "ยอด 245.00" });
      return new Response("not an image", { headers: { "Content-Type": "image/jpeg" } });
    });
    try {
      const docs = ["docx", "xlsx", "txt", "csv", "tsv", "json", "md"];
      for (const ext of docs) {
        expect(ATTACH_ACCEPT).toContain("." + ext);
        const name = "สลิป." + ext;
        expect(await prepareAttachment(new File(["receipt"], name))).toEqual({ kind: "pdf", name, pages: [{ text: "ยอด 245.00" }] });
      }
      const images = ["\xff\xd8\xff", "\x89PNG\r\n\x1a\n", "RIFF1234WEBP", "0000ftypheic", "0000ftypavif", "GIF89a", "BM", "II*\0", "MM\0*"];
      for (const header of images) {
        expect(await refusal(new File([bytes(header + "sample")], "IMG_5432"))).toMatch(/ตรวจสอบ|ยืนยัน/);
      }
      expect(await refusal(new File(["%PDF-1.7"], "bill.pdf"))).toContain("ยืนยันผลตรวจ");
      expect(calls).toEqual([...docs.map(() => "prepare_document"), ...images.map(() => "prepare_image"), "prepare_pdf"]);
    } finally { send.mockRestore(); }
  });

  it("hands the Mac's exact sanitized image to OCR without canvas recompression", async () => {
    const file = new File([bytes("0000ftypheic")], "IMG_3001.HEIC");
    const checked = bytes("\xff\xd8\xffsanitized\xff\xd9");
    const send = vi.spyOn(globalThis, "fetch").mockImplementation(async () =>
      new Response(checked, { headers: { "Content-Type": "image/jpeg" } }));
    vi.stubGlobal("FileReader", class {
      result = "";
      onload?: () => void;
      async readAsDataURL(blob: Blob) {
        this.result = "data:" + blob.type + ";base64," + Buffer.from(await blob.arrayBuffer()).toString("base64");
        this.onload?.();
      }
    });
    try {
      const ready = await prepareAttachment(file);
      if (ready.kind !== "image") throw new Error("missing prepared image");
      expect(ready.original ?? ready.dataUrl).toBe("data:image/jpeg;base64," + Buffer.from(checked).toString("base64"));
      expect(send).toHaveBeenCalledTimes(1);
    } finally { send.mockRestore(); vi.unstubAllGlobals(); }
  });

  it("reads the type from the first bytes, not the name", () => {
    expect(sniff(bytes("%PDF-1.7\n"))).toBe("application/pdf");
    expect(sniff(bytes("\x89PNG\r\n\x1a\n\0\0"))).toBe("image/png");
    expect(sniff(bytes("\xff\xd8\xff\xe0"))).toBe("image/jpeg");
    expect(sniff(bytes("RIFF\0\0\0\0WEBPVP8 "))).toBe("image/webp");
    expect(sniff(bytes("GIF89a"))).toBeNull();
    expect(sniff(bytes("PK\x03\x04"))).toBeNull();
  });

  it("refuses other files and big ones with a Thai sentence that says what is accepted", async () => {
    expect(await refusal(new File(["only a .pdf name"], "invoice.pdf", { type: "application/pdf" }))).toBe("เลือกรูปถ่าย, PDF, Word (.docx), Excel (.xlsx) หรือไฟล์ข้อความ");
    expect(await refusal(new File([bytes("MZ\x90\x00\x03\x00"), new Uint8Array(4096)], "receipt.jpg", { type: "image/jpeg" }))).toBe("เลือกรูปถ่าย, PDF, Word (.docx), Excel (.xlsx) หรือไฟล์ข้อความ");
    expect(await refusal(new File([new Uint8Array(25 * 1024 * 1024)], "scan.png", { type: "image/png" }))).toBe(
      "ไฟล์ใหญ่เกิน 20 MB ลองลดขนาดหรือแบ่งเอกสารแล้วเลือกอีกครั้ง",
    );
    expect(refusalText(new Error("network"), true)).toBeNull();
  });

  it("shows a kernel refusal as its own sentence, or the generic one, never a code", () => {
    expect(refusalText(new KernelRefusal("ข้อความยาวเกิน"), true)).toBe("ข้อความยาวเกิน");
    expect(refusalText(new KernelRefusal(""), true)).toBe("อ่านไฟล์นี้ไม่ได้ ลองส่งออกรูปใหม่หรือบันทึกเป็น PDF แล้วลองอีกครั้ง");
  });

  // Codex AU1 R4 FOLLOW-UP: the kernel writes its sentence in Thai, so the English page showed Thai verbatim.
  it("shows a kernel refusal in English on the English page", () => {
    const th = "ไฟล์นี้ใช้ไม่ได้ แนบได้เฉพาะไฟล์ PDF, JPG และ PNG (รูปต้องไม่เกิน 3 MB)";
    for (const code of ["invalid_raster_attachment", "invalid_raster", "invalid_pdf_text", "pdf_text_too_long", "image_required",
      "invalid_base64_image", "scan_failed", ""]) {
      const text = refusalText(new KernelRefusal(th, code), false);
      expect(text, code).toMatch(/^[\x20-\x7e]+$/);
      expect(refusalText(new KernelRefusal(th, code), true), code).toBe(th);
    }
    expect(refusalText(new KernelRefusal(th, "invalid_raster_attachment"), false)).toBe("Cannot read the file. Export the photo again or save the document as PDF.");
  });

  // AU1 R5 FOLLOW-UP (D1): a kernel sentence that is not Thai never shows on the Thai page; a typed message is held too.
  it("uses a safe local notice for held content even when the kernel supplied a Thai detail", () => {
    expect(refusalText(new KernelRefusal("Invalid image", "invalid_raster_attachment"), true)).toBe("อ่านไฟล์นี้ไม่ได้ ลองส่งออกรูปใหม่หรือบันทึกเป็น PDF แล้วลองอีกครั้ง");
    expect(refusalText(new KernelRefusal("Invalid image base64.", "invalid_base64_image"), true)).toBe("อ่านไฟล์นี้ไม่ได้ ลองส่งออกรูปใหม่หรือบันทึกเป็น PDF แล้วลองอีกครั้ง");
    expect(refusalText(new KernelRefusal("ข้อความนี้มีชื่อหรือเลขที่ระบุตัวผู้ป่วย", "patient_data_blocked"), true)).not.toContain("ผู้ป่วย");
    expect(refusalText(new KernelRefusal("ข้อความนี้มีชื่อหรือเลขที่ระบุตัวผู้ป่วย", "patient_data_blocked"), false)).not.toMatch(/document|not sent/i);
  });

  it.each([
    [503, "attachment_review_unavailable", "ยังตรวจไฟล์ไม่ได้", "File review is unavailable"],
    [422, "attachment_unreadable", "ไม่พบข้อความที่อ่านได้", "No readable text"],
    [422, "patient_data_blocked", "ยังไม่อนุญาตให้เก็บหรือส่งต่อ", "not approved for storage or sharing"],
    [422, "unsafe_or_unsupported_file", "ยังไม่อนุญาตให้เก็บหรือส่งต่อ", "not approved for storage or sharing"],
  ] as const)("uses the same private-safe notice for OCR, chat and uploads on %s %s", async (status, code, th, en) => {
    const fetch = vi.spyOn(globalThis, "fetch").mockResolvedValue(Response.json({ error: code, message: "ข้อมูลลับ private-detail" }, { status }));
    try {
      const error = await scanOCR({ image_base64: "synthetic" }).catch(e => e);
      expect(fetch).toHaveBeenCalledOnce();
      for (const thai of [true, false]) {
        const message = refusalText(error, thai);
        expect(message).toContain(thai ? th : en);
        if (code === "patient_data_blocked" || code === "unsafe_or_unsupported_file") {
          expect(message).toContain(thai ? "ถ่ายเต็มหน้าในแสงสม่ำเสมอ" : "full page in even light");
        }
        expect(message).not.toMatch(/ข้อมูลลับ|private-detail|patient|ผู้ป่วย|HTTP|422|503/);
        expect(attachmentErrorText(new AttachmentRejected(code), thai)).toBe(message);
        expect((thai ? chatErrorTH : chatErrorEN)({ code })).toBe(message);
      }
    } finally { fetch.mockRestore(); }
  });

  it("ships no PDF.js code that runs strings as code (the CVE-2024-4367 font-path eval)", () => {
    for (const file of ["build/pdf.min.mjs", "build/pdf.worker.min.mjs", "wasm/jbig2_nowasm_fallback.js"]) {
      const code = readFileSync(new URL(`../../node_modules/pdfjs-dist/${file}`, import.meta.url), "utf8");
      expect(code, file).not.toMatch(/[^\w$.](eval|Function)\(/);
    }
  });
});
