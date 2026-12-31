import { act } from "react";
import { expect, it, vi } from "vitest";
import OcrWorkbenchPanel from "../components/ai/OcrWorkbenchPanel";
import type { OCRScanResult } from "../components/ai/streamClient";
import { fire, settle, type FakeElement } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

vi.mock("@tanstack/react-router", async (original) => ({
  ...(await original<typeof import("@tanstack/react-router")>()),
  useSearch: () => ({ scan: "history" }),
}));
vi.mock("../components/ai/attachments", async (original) => ({
  ...(await original<typeof import("../components/ai/attachments")>()),
  prepareAttachment: async (file: File) => ({ kind: "image", name: file.name, dataUrl: "data:image/png;base64,YQ==" }),
}));

// Exact wire text from localai/ocr.go, localai/ocr_fields.go and ai_ocr.go.
const checks: [string, RegExp][] = [
  ["Unverified local AI transcription, not a confidence score. Compare every field with the original; unreadable or ambiguous values stay unknown. Extraction does not save, approve or post anything.", /AI ในเครื่อง.*ยังไม่ได้ตรวจสอบ.*ไม่ใช่คะแนนความมั่นใจ.*ทุกช่อง.*ต้นฉบับ.*อ่านไม่ออก.*กำกวม.*ไม่ระบุ.*ไม่.*บันทึก.*อนุมัติ.*ลงบัญชี/],
  ["VAT is transcribed only, not calculated or certified. Verify tax invoice eligibility, rate, discounts and totals manually.", /VAT.*ถอด.*ไม่ได้คำนวณหรือรับรอง.*ใบกำกับภาษี.*อัตรา.*ส่วนลด.*ยอดรวม.*ด้วยตนเอง/],
  ["VAT differs from 7% of subtotal. Review the applicable rate and original amounts.", /VAT.*ไม่ตรงกับ 7%.*ยอดก่อนภาษี.*อัตรา.*ยอด.*ต้นฉบับ/],
  ["Subtotal plus VAT differs from total. Review discounts and other charges.", /ยอดก่อนภาษี.*VAT.*ไม่ตรงกับยอดรวม.*ส่วนลด.*ค่าใช้จ่ายอื่น/],
  ["Subtotal + VAT does not equal total exactly in satang; subtotal/VAT left unknown. Check discounts and other charges manually.", /ยอดก่อนภาษี.*VAT.*สตางค์.*ไม่ระบุยอดก่อนภาษีและ VAT.*ส่วนลด.*ค่าใช้จ่ายอื่น.*ด้วยตนเอง/],
  ["VAT cannot be checked against a valid total; left unknown.", /ตรวจ.*VAT.*ยอดรวม.*ไม่ระบุ/],
  ["Total must be above zero; left unknown.", /ยอดรวม.*มากกว่า 0.*ไม่ระบุ/],
  ["Foreign or mixed currency found; monetary fields left unknown. THB conversion is never inferred.", /ต่างประเทศ.*หลายสกุล.*ไม่ระบุ.*ไม่.*แปลง.*บาท/],
  ["Line items do not add up to the subtotal. Check each row and any discount against the original.", /รายการ.*ไม่ตรงกับยอดก่อนภาษี.*แต่ละ.*ส่วนลด.*ต้นฉบับ/],
  ["Tax ID checksum failed. Compare all thirteen digits with the original.", /เลขประจำตัวผู้เสียภาษี.*ไม่ผ่าน.*13 หลัก.*ต้นฉบับ/],
  ["A citizen ID on this page fails its checksum. Compare all thirteen digits with the original.", /เลขประจำตัวประชาชน.*หน้านี้.*ไม่ผ่าน.*13 หลัก.*ต้นฉบับ/],
  ["Thai digits are printed on this page. Local OCR often misreads them or rewrites them as wrong Arabic digits; check every ID, date and amount against the original.", /เลขไทย.*OCR ในเครื่อง.*มักอ่านผิด.*อารบิก.*รหัส.*วันที่.*จำนวนเงิน.*ต้นฉบับ/],
  ["Date is invalid or day/month order is ambiguous; left unknown.", /วันที่.*ไม่ถูกต้อง.*วัน.*เดือน.*ไม่ระบุ/],
  ["Structured fields could not be read; use the source text and enter fields manually.", /อ่าน.*ไม่ได้.*ข้อความต้นฉบับ.*กรอก.*ด้วยตนเอง/],
  ["Structured fields did not match the review schema; enter fields manually.", /ไม่ตรงกับรูปแบบ.*ตรวจ.*กรอก.*ด้วยตนเอง/],
  ["No readable text was found in this image. Retake the photo with the whole document in focus and good light, or enter the values manually.", /ไม่พบข้อความ.*ถ่าย.*ทั้งฉบับ.*ชัด.*แสง.*กรอก.*ด้วยตนเอง/],
  ["Prompt-injection patterns detected inside untrusted OCR text; ledger actions remain strictly locked for human review.", /พบ.*คำสั่ง.*OCR.*ไม่น่าเชื่อถือ.*บัญชี.*ล็อก.*คนตรวจสอบ/],
];
checks.push(["Vision model test could not read this image; Tesseract tha+eng was used instead.", /โมเดล AI อ่านภาพนี้ไม่ได้.*ตรวจทุกช่อง/]);
checks.push(["currency: unsupported by the extracted source; left unknown.", /ไม่พบสกุลเงิน.*ไม่ระบุ/]);
checks.push(["Total repeats the printed VAT without its own label; left unknown.", /ยอดรวม.*VAT.*ไม่ระบุ/]);
const unknown = [
  checks[0][0] + " ", checks[2][0].replace("7%", "8%"), "Note: " + checks[1][0],
  "__proto__", "constructor", "<b>123.45</b>", "ข้อความเดิม",
];
const scan: OCRScanResult = {
  id: "history", filename: "history.png", raw_text: "Example", fields: {}, mode: "payment_slip",
  warnings: [], duration_ms: 1, created_at: "2026-12-01T00:00:00Z",
  model: "", engine: "", mime: "image/png", width: 10, height: 10, raster_sha256: "", text_sha256: "",
};
const change = (el: FakeElement, value: string) => fire(el, "onChange", { target: { value } });

async function mount(locale: string, warnings: string[] = []) {
  let finish!: (response: Response) => void;
  const ui = await mountAiPage(<OcrWorkbenchPanel />, (url) => {
    if (url.endsWith("/ocr/history") || url.endsWith("/ocr/history?id=history")) return json({ items: [{ id: scan.id, created_at: scan.created_at, result: { ...scan, warnings } }] });
    if (url.endsWith("/ocr/scan")) return new Promise<Response>(resolve => { finish = resolve; });
    return json({ items: [] });
  }, () => window.localStorage.setItem("obserp:locale", locale));
  const zone = ui.get("ocr-dropzone");
  const input = ui.get("workbench-scan-file");
  const initialRequests = ui.fetcher.mock.calls.length;
  const complete = async (warnings: string[]) => {
    await act(async () => finish(json({ ...scan, id: "fresh", filename: "new.png", mode: "accounting", warnings })));
    await settle();
    expect(ui.fetcher.mock.calls.slice(initialRequests).map(([url]) => url).sort()).toEqual([
      "/api/v2/ai/ocr/history", "/api/v2/ai/ocr/scan", "/api/v2/ai/queue", "/api/v2/finance/expenses/approver", "/api/v2/orm/records/search",
    ]);
  };
  return { ...ui, zone, input, initialRequests, complete };
}

it.each([
  ["th", "workbench-camera", 503, "attachment_review_unavailable", "ยังตรวจไฟล์ไม่ได้"],
  ["en", "workbench-scan-file", 422, "unsafe_or_unsupported_file", "not approved for storage or sharing"],
] as const)("shows %s review errors once on %s", async (locale, input, status, error, hint) => {
  const ui = await mount(locale);
  ui.fetcher.mockResolvedValueOnce(json({ error, message: "ชื่อเดิม private-detail" }, status));
  await fire(ui.get(input), "onChange", { target: { files: [new File(["scan"], "new.png")] } });
  expect(ui.get("ocr-problem").textContent).toContain(hint);
  expect(ui.container.textContent).not.toMatch(/ชื่อเดิม|private-detail|attachment_review_unavailable|unsafe_or_unsupported_file/);
  expect(ui.fetcher.mock.calls.filter(([url]) => url.endsWith("/ocr/scan"))).toHaveLength(1);
});

it.each([
  { id: "fresh", raw_text: "   " },
  { id: "", raw_text: "text", save_error: "ocr_history_save_failed" },
])("does not call an empty or unsaved scan complete even when the file was sanitized ($id)", async result => {
  const ui = await mount("en");
  ui.fetcher.mockResolvedValueOnce(json({ ...scan, ...result, scan_status: "sanitized" }));
  await fire(ui.input, "onChange", { target: { files: [new File(["scan"], "new.png")] } });
  expect(ui.get("ocr-scan-notice").textContent).toMatch(/no readable text|not stored/i);
  expect(ui.container.ownerDocument!.body.textContent).not.toContain("Scan complete");
});

it.each(["th", "en"])("tracks the next mode and template independently of the opened slip in %s", async locale => {
  const ui = await mount(locale);
  const th = locale === "th";
  const mode = elements(ui.container).find(el => el.getAttribute("aria-label") === (th ? "ประเภทเอกสาร" : "Document type"))!;
  const opened = ui.get("ocr-result-context").textContent;
  expect(ui.zone.textContent).toContain(th ? "ไฟล์ต้นฉบับไปยัง Mac ขององค์กร" : "original file to your organisation's Mac");
  expect(ui.container.textContent).not.toMatch(/on-device AI|on this device/);
  expect(opened).toMatch(th ? /สลิป/ : /payment slip/i);
  for (const ext of ["application/pdf", "image/*", ".heic", ".docx", ".xlsx", ".txt", ".csv"])
    expect(ui.input.getAttribute("accept")?.split(",")).toContain(ext);
  const guidance = (label: RegExp, other: RegExp) => {
    expect(ui.zone.textContent).toMatch(label);
    expect(ui.zone.textContent).not.toMatch(other);
    expect(ui.zone.textContent).toMatch(th ? /เลือกรูปถ่าย.*PDF.*Word.*Excel.*ข้อความ.*ลากไฟล์มาวาง/ : /choose or drop a photo.*PDF.*Word.*Excel.*text file/i);
  };
  await change(mode, "general");
  await change(ui.get("ocr-template"), "summary");
  guidance(th ? /เอกสารทั่วไป/ : /general document/i, /ใบเสร็จ|สลิป|receipt|invoice|slip/i);
  await change(mode, "payment_slip");
  guidance(th ? /สลิปโอนเงิน/ : /payment slip/i, /ใบเสร็จ|ทั่วไป|receipt|invoice|general/i);
  await change(ui.get("ocr-template"), "receipt");
  guidance(th ? /ใบเสร็จ.*ใบกำกับภาษี/ : /tax invoice/i, /สลิป|ทั่วไป|slip|general/i);
  await change(ui.get("ocr-template"), "contact");
  guidance(th ? /เอกสารทั่วไป/ : /general document/i, /ใบเสร็จ|สลิป|receipt|invoice|slip/i);
  expect(ui.get("ocr-result-context").textContent).toBe(opened);
  expect(ui.fetcher).toHaveBeenCalledTimes(ui.initialRequests);
});

it.each(["th", "en"])("keeps permanent numbered field and format labels without saving in %s", async locale => {
  const ui = await mount(locale);
  const th = locale === "th";
  await ui.click("ocr-template-new");
  await ui.click("template-add");
  for (const i of [0, 1]) {
    const key = ui.get("template-key-" + i);
    const label = ui.get("template-label-" + i);
    await change(key, "field_" + i);
    await change(label, "Name " + i);
    expect(key.parentNode?.textContent).toBe((th ? "คีย์ " : "Field key ") + (i + 1));
    expect(label.parentNode?.textContent).toBe((th ? "ป้ายชื่อ " : "Field label ") + (i + 1));
  }
  expect(ui.get("template-format").parentNode?.nodeName).toBe("LABEL");
  expect(ui.get("template-format").parentNode?.textContent).toContain(th ? "รูปแบบ" : "Format");
  expect(ui.fetcher).toHaveBeenCalledTimes(ui.initialRequests);
});

it.each(["th", "en"])("keeps click, keyboard, drop and pending behavior in %s", async locale => {
  const ui = await mount(locale);
  const click = vi.fn();
  Object.assign(ui.input, { click });
  expect(ui.zone.getAttribute("role")).toBe("button");
  expect(ui.zone.getAttribute("tabindex")).toBe("0");
  await ui.click(ui.zone);
  const preventDefault = vi.fn();
  // The fake DOM helper dispatches any attached handler but its type lists only common events.
  const dispatch = fire as (el: FakeElement, name: string, event: Record<string, unknown>) => Promise<void>;
  for (const key of ["Enter", " ", "Escape"]) await dispatch(ui.zone, "onKeyDown", { key, preventDefault });
  expect(click).toHaveBeenCalledTimes(3);
  expect(preventDefault).toHaveBeenCalledTimes(2);
  expect(ui.fetcher).toHaveBeenCalledTimes(ui.initialRequests);
  await dispatch(ui.zone, "onDrop", { preventDefault, dataTransfer: { files: [new File(["x"], "new.png")] } });
  expect(preventDefault).toHaveBeenCalledTimes(3);
  await change(ui.get("ocr-template"), "summary");
  expect(ui.zone.textContent).toContain(locale === "th" ? "กำลังสแกน new.png" : "Scanning new.png");
  expect(ui.zone.textContent).not.toContain("PDF");
  await ui.complete([]);
  expect(ui.zone.textContent).toMatch(locale === "th" ? /เอกสารทั่วไป/ : /general document/i);
});

it.each(["th", "en"])("displays exact audit checks in order and keeps unknowns as text in history and fresh scans in %s", async locale => {
  const th = locale === "th";
  const warnings = [...checks.map(([source]) => source), ...unknown, checks[0][0]];
  const ui = await mount(locale, warnings);
  const audit = (expected: (RegExp | string)[]) => {
    const summary = elements(ui.container).find(el => el.nodeName === "SUMMARY" && el.textContent.includes(th ? "ข้อสังเกตและการตรวจสอบ" : "Audit & Validation Notes"))!;
    expect(summary.textContent).toContain("(" + expected.length + ")");
    const rows = elements(summary.parentNode!).filter(el => el.nodeName === "LI");
    expect(rows.map(row => row.textContent)).toEqual(expected.map(value => typeof value === "string" ? value : expect.stringMatching(value)));
    expect(rows.flatMap(elements)).toEqual([]);
  };
  const translated = checks.map(([source, thai]) => th ? thai : source);
  audit([...translated, ...unknown, translated[0]]);
  expect(ui.fetcher).toHaveBeenCalledTimes(ui.initialRequests);
  await fire(ui.input, "onChange", { target: { files: [new File(["x"], "new.png")] } });
  await ui.complete([checks[1][0], ...unknown, checks[0][0]]);
  audit([translated[1], ...unknown, translated[0]]);
});
