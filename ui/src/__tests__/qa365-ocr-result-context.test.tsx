import { act } from "react";
import { expect, it, vi } from "vitest";
import OcrWorkbenchPanel from "../components/ai/OcrWorkbenchPanel";
import { templates } from "../components/ai/OcrTemplates";
import type { OCRScanResult } from "../components/ai/streamClient";
import { fire, settle, type FakeElement } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

vi.mock("@tanstack/react-router", async (original) => ({
  ...(await original<typeof import("@tanstack/react-router")>()),
  useSearch: () => ({ scan: "history" }),
}));
vi.mock("../components/ai/attachments", async (original) => ({
  ...(await original<typeof import("../components/ai/attachments")>()),
  prepareAttachment: async (file: File) => file.name.endsWith(".pdf")
    ? { kind: "pdf", name: file.name, pages: [{ text: "Invoice text" }] }
    : { kind: "image", name: file.name, dataUrl: "data:image/png;base64,Yg==", original: "data:image/png;base64,YQ==" },
}));

const summary = templates.find(t => t.id === "summary")!;
const order = templates.find(t => t.id === "order")!;
const scan: OCRScanResult = {
  id: "original", filename: "invoice.png", raw_text: "INVOICE 123\nAmount 456", fields: {},
  mode: "general", template_name: summary.name, output_format: "table",
  extracted_fields: summary.fields.map(field => ({ ...field, value: "" })),
  warnings: [], duration_ms: 1, created_at: "2026-12-01T00:00:00Z",
  model: "", engine: "", mime: "image/png", width: 10, height: 10, raster_sha256: "", text_sha256: "",
};
const edit = (el: FakeElement, value: string) => fire(el, "onChange", { target: { value } });
const value = (el: FakeElement) => (el as unknown as HTMLInputElement).defaultValue;

async function mount(overrides: Partial<OCRScanResult> = {}, locale = "en") {
  const result = { ...scan, ...overrides };
  const scans: Array<(response: Response) => void> = [];
  const ui = await mountAiPage(<OcrWorkbenchPanel />, (url, init) => {
    if (url.endsWith("/ocr/history")) return json({ items: [{ id: "history", created_at: scan.created_at, result }] });
    if (url.endsWith("/ocr/history?id=history")) return json({ items: [{ id: "history", created_at: scan.created_at, result: { ...result, id: "history" } }] });
    if (url.endsWith("/ocr/scan")) return new Promise<Response>(resolve => scans.push(resolve));
    if (url.endsWith("/orm/models")) return json({ models: [{ model_key: "x_digital_document" }] });
    if (url.endsWith("/orm/records")) return json({ record: { ...JSON.parse(String(init?.body)), id: "D1" } });
    return json({ items: [] });
  }, () => window.localStorage.setItem("obserp:locale", locale));
  const field = (id: string) => elements(ui.container).find(el => el.getAttribute("id") === id)!;
  const setMode = (mode: string) => edit(elements(ui.container).find(el => el.getAttribute("aria-label") === (locale === "th" ? "ประเภทเอกสาร" : "Document type"))!, mode);
  const upload = (name = "new.png") => fire(ui.get("workbench-scan-file"), "onChange", { target: { files: [new File(["x"], name)] } });
  const finish = async (response: OCRScanResult) => {
    await act(async () => scans.shift()!(json(response)));
    await settle();
  };
  const writes = () => ui.fetcher.mock.calls
    .filter(([url, init]) => init?.method && init.method !== "GET" && !url.endsWith("/orm/records/search"))
    .map(([url, init]) => [init!.method, url, JSON.parse(String(init!.body))]);
  return { ...ui, field, setMode, upload, finish, writes };
}

it.each([{}, { vendor: "ใบเสร็จ", totalSatang: 24500 }])("leaves an ambiguous table blank in the workbench without changing the source %o", async fields => {
  const raw_text = "ใบเสร็จ\nผู้ขาย | ยอดรวม\nร้าน ก | 245.00\nร้าน ข | 400.00";
  const rows = templates[0].fields.map(field => ({ ...field, value: "", source: "table" }));
  const ui = await mount({ mode: "accounting", raw_text, extracted_fields: rows, fields });
  expect(value(ui.field("ocr-raw-text"))).toBe(raw_text);
  for (const key of ["vendor", "total"]) {
    expect(value(ui.get("output-" + key))).toBe("");
    expect(value(ui.field("ocr-" + key))).toBe("");
  }
  expect(ui.writes()).toHaveLength(0);
});

it.each([["en", "sheet.XLSX"], ["th", "invoice.docx"]])("explains what the Office scan skipped in %s", async (locale, filename) => {
  const ui = await mount({ filename }, locale);
  expect(ui.get("ocr-office-notice").textContent).toMatch(locale === "th" ? /เฉพาะข้อความและข้อมูลในเซลล์.*รูปแทรก/ : /only text and cell values.*embedded images/i);
});

it.each(["en", "th"])("distinguishes the opened summary from the next receipt and tracks editable blanks in %s", async locale => {
  const ui = await mount({}, locale);
  const th = locale === "th";
  const initialRequests = ui.fetcher.mock.calls.length;
  expect(["title", "doc_type", "date", "key_points", "action_items"].map(key => value(ui.get("output-" + key)))).toEqual(["", "", "", "", ""]);
  expect(value(ui.field("ocr-raw-text"))).toBe(scan.raw_text);
  expect(ui.get("ocr-next-scan").textContent).toMatch(th ? /ครั้งถัดไป.*ใบเสร็จ/ : /next scan.*accounting/i);
  const opened = ui.get("ocr-result-context").textContent;
  expect(opened).toMatch(th ? /ผลสแกน.*ทั่วไป.*เทมเพลต.*สรุปเอกสารทั่วไป/ : /opened scan.*general.*template.*document summary/i);
  expect(ui.get("ocr-empty-output").getAttribute("role")).toBe("status");
  expect(ui.get("ocr-empty-output").textContent).toMatch(th ? /อ่านข้อความ.*ช่อง.*ว่าง/ : /text.*template fields.*empty/i);
  await edit(ui.get("output-title"), "Reviewed");
  await edit(ui.get("ocr-template"), "contact");
  await ui.setMode("payment_slip");
  expect(ui.get("ocr-next-scan").textContent).toMatch(th ? /สลิปโอนเงิน/ : /payment slip/i);
  expect(ui.find("ocr-empty-output")).toBeNull();
  expect(ui.get("ocr-result-context").textContent).toBe(opened);
  expect(value(ui.get("output-title"))).toBe("Reviewed");
  await edit(ui.get("output-title"), "   ");
  expect(ui.find("ocr-empty-output")).toBeTruthy();
  await ui.click("output-view");
  const fields = JSON.parse(value(ui.get("output-json")));
  await edit(ui.get("output-json"), "{");
  expect(ui.find("ocr-empty-output")).toBeNull();
  await edit(ui.get("output-json"), JSON.stringify({ ...fields, title: 0 }));
  expect(ui.find("ocr-empty-output")).toBeNull();
  expect(ui.fetcher).toHaveBeenCalledTimes(initialRequests);
  expect(ui.writes()).toEqual([]);
});

it.each(["th", "en"])("checks typed template values without rewriting empty line items in %s", async locale => {
  const ui = await mount({
    template_name: order.name, fields: { lineItems: [] },
    extracted_fields: order.fields.map(field => ({ ...field, value: "" })),
  }, locale);
  expect(value(ui.get("output-line_items"))).toBe("[]");
  expect(ui.get("ocr-empty-output").getAttribute("role")).toBe("status");
  await ui.click("output-view");
  const editor = ui.get("output-json");
  const fields = JSON.parse(value(editor));
  expect(fields.line_items).toEqual([]);
  for (const line_items of [[], {}, null, " \t "]) {
    const raw = JSON.stringify({ ...fields, line_items, unrelated: "ignored" });
    await edit(editor, raw);
    expect(ui.find("ocr-empty-output")).toBeTruthy();
    expect(value(editor)).toBe(raw);
  }
  for (const line_items of [0, false, [{ description: "Item" }], { count: 0 }, "[]", "{}", "null"]) {
    await edit(editor, JSON.stringify({ ...fields, line_items }));
    expect(ui.find("ocr-empty-output")).toBeNull();
  }
  for (const invalid of ["{", "{}"]) {
    await edit(editor, invalid);
    expect(ui.find("ocr-empty-output")).toBeNull();
    expect(ui.get("copy-json").hasAttribute("disabled")).toBe(true);
    expect(value(editor)).toBe(invalid);
  }
  expect(ui.writes()).toEqual([]);
});

it.each([
  { raw_text: "  " },
  { extracted_fields: [{ key: "title", label: "Title", value: "Partial" }, { key: "date", label: "Date", value: "" }] },
  { extracted_fields: [{ key: "title", label: "Title", value: "0" }] },
  { extracted_fields: [{ key: "total", label: "Total", value: "" }], fields: { totalSatang: 0 } },
])("does not report empty output without readable text or with an effective value %o", async overrides => {
  const ui = await mount(overrides);
  expect(ui.get("output-editor")).toBeTruthy();
  expect(ui.find("ocr-empty-output")).toBeNull();
  expect(ui.writes()).toEqual([]);
});

it.each(["th", "en"])("keeps buyer-like vendor text editable and asks for a source check in %s", async locale => {
  const ui = await mount({
    mode: "accounting", raw_text: "INVOICE\nBuyer: Example Buyer", template_name: templates[0].name,
    fields: { vendor: "Example Buyer" }, extracted_fields: [{ key: "vendor", label: "Vendor", value: "Example Buyer" }],
  }, locale);
  await edit(ui.get("ocr-template"), "summary");
  expect(value(ui.field("ocr-vendor"))).toBe("Example Buyer");
  expect(value(ui.get("output-vendor"))).toBe("Example Buyer");
  expect(ui.get("ocr-vendor-check").textContent).toMatch(locale === "th" ? /เอกสารต้นฉบับ.*ผู้ขาย.*ผู้ซื้อ/ : /source document.*seller.*buyer/i);
  await edit(ui.field("ocr-vendor"), "Reviewed supplier");
  expect(value(ui.get("output-vendor"))).toBe("Example Buyer");
  expect(ui.get("ocr-save-expense").hasAttribute("disabled")).toBe(true);
  expect(ui.writes()).toEqual([]);
});

it.each(["general", "accounting"])("saves the opened %s history mode and category after changing the next scan", async mode => {
  const ui = await mount({ mode });
  await ui.setMode("payment_slip");
  await edit(ui.get("ocr-category"), "  Travel  ");
  await edit(ui.field("ocr-raw-text"), "Reviewed text");
  expect(ui.writes()).toEqual([]);
  await ui.click("ocr-save-digital-db");
  expect(ui.writes()).toEqual([["POST", "/api/v2/orm/records", {
    model_key: "x_digital_document", state: "draft",
    data: { title: "invoice.png", document_type: mode, full_text: "Reviewed text", source_ocr_id: "history",
      tags: mode + ", Travel", extracted_fields_json: JSON.stringify({ category: "  Travel  " }) },
  }]]);
  await edit(ui.get("ocr-template"), "receipt");
  expect(ui.get("ocr-digital-db-saved").textContent).toContain("D1");
});

it("uses the returned fresh mode when it differs from both request and subsequent picker, without changing the request", async () => {
  const ui = await mount();
  await edit(ui.get("ocr-template"), "summary");
  await ui.upload();
  await edit(ui.get("ocr-template"), "receipt");
  await ui.finish({ ...scan, id: "fresh", filename: "new.png", mode: "payment_slip" });
  const request = ["POST", "/api/v2/ai/ocr/scan", {
    output_template: summary, image_base64: "data:image/png;base64,YQ==", filename: "new.png", mode: "general", save_history: true,
  }];
  expect(ui.writes()).toEqual([request]);
  await ui.click("ocr-save-digital-db");
  expect(ui.writes()).toEqual([request, ["POST", "/api/v2/orm/records", {
    model_key: "x_digital_document", state: "draft",
    data: { title: "new.png", document_type: "payment_slip", full_text: scan.raw_text, source_ocr_id: "fresh", tags: "payment_slip" },
  }]]);
  expect(ui.get("ocr-result-context").textContent).toMatch(/payment slip.*document summary/i);
  expect(ui.find("ocr-empty-output")).toBeTruthy();
});

it("keeps a fresh text PDF's selected template and result mode after picking the next receipt", async () => {
  const ui = await mount();
  await edit(ui.get("ocr-template"), "order");
  await ui.upload("order.pdf");
  await edit(ui.get("ocr-template"), "receipt");
  await ui.finish({ ...scan, id: "pdf", filename: "order.pdf", raw_text: "Invoice text",
    template_name: order.name, extracted_fields: undefined });
  expect(ui.get("ocr-next-scan").textContent).toMatch(/accounting/i);
  expect(ui.get("ocr-result-context").textContent).toMatch(/general.*template.*invoice \/ purchase order/i);
  expect(ui.get("ocr-result-context").textContent).not.toMatch(/receipt|editor template/i);
  expect(ui.get("output-line_items")).toBeTruthy();
  const request = ["POST", "/api/v2/ai/ocr/scan", {
    output_template: order, text: "Invoice text", filename: "order.pdf", mode: "general", save_history: true,
  }];
  expect(ui.writes()).toEqual([request]);
  await ui.click("ocr-save-digital-db");
  expect(ui.writes()).toEqual([request, ["POST", "/api/v2/orm/records", {
    model_key: "x_digital_document", state: "draft",
    data: { title: "order.pdf", document_type: "general", full_text: "Invoice text", source_ocr_id: "pdf", tags: "general" },
  }]]);
});

it("reopening history supersedes a pending receipt and keeps the original summary", async () => {
  const ui = await mount();
  await edit(ui.get("output-title"), "Old edit");
  await ui.upload();
  expect(ui.find("ocr-result-context")).toBeNull();
  await ui.click(ui.get("ocr-history-row").firstChild as FakeElement);
  await ui.finish({ ...scan, id: "stale", mode: "accounting", fields: { vendor: "Late" }, template_name: templates[0].name });
  expect(ui.writes()).toEqual([["POST", "/api/v2/ai/ocr/scan", expect.objectContaining({ mode: "accounting", output_template: templates[0] })]]);
  expect(value(ui.get("output-title"))).toBe("");
  expect(ui.find("ocr-vendor-check")).toBeNull();
  expect(ui.get("ocr-result-context").textContent).toMatch(/general.*document summary/i);
  expect(ui.find("ocr-empty-output")).toBeTruthy();
});

it.each([undefined, "unknown"])("keeps the picker fallback for legacy mode %s without claiming it was recorded", async mode => {
  const ui = await mount({ mode, template_name: "Custom sheet" });
  await ui.setMode("payment_slip");
  await ui.click("ocr-save-digital-db");
  expect(ui.writes()).toEqual([["POST", "/api/v2/orm/records", {
    model_key: "x_digital_document", state: "draft",
    data: { title: "invoice.png", document_type: "payment_slip", full_text: scan.raw_text, source_ocr_id: "history", tags: "payment_slip" },
  }]]);
  expect(ui.get("ocr-result-context").textContent).toMatch(/mode unavailable.*digital records use.*payment slip.*custom sheet/i);
});

it("distinguishes a legacy editor fallback from a recorded template", async () => {
  const ui = await mount({ template_name: undefined, extracted_fields: undefined, fields: { vendor: "Legacy shop", totalSatang: 24500 } });
  expect(value(ui.get("output-vendor"))).toBe("Legacy shop");
  expect(value(ui.get("output-total"))).toBe("245.00");
  expect(ui.get("ocr-result-context").textContent).toMatch(/general.*editor template.*receipt/i);
  expect(ui.writes()).toEqual([]);
});

it.each(["th", "en"])("separates a legacy recorded name from the fallback editor in %s", async locale => {
  const th = locale === "th";
  const ui = await mount({
    mode: "unknown", template_name: "Travel sheet", extracted_fields: th ? [] : undefined,
  }, locale);
  await edit(ui.get("ocr-template"), "summary");
  const context = ui.get("ocr-result-context").textContent;
  expect(context).toMatch(th
    ? /ไม่พบข้อมูลโหมด.*เทมเพลตที่บันทึก.*Travel sheet.*เทมเพลตที่ใช้แก้ไข.*ใบเสร็จ/
    : /mode unavailable.*recorded template.*travel sheet.*editor template.*receipt/i);
  expect(ui.get("output-vendor")).toBeTruthy();
  expect(ui.find("output-title")).toBeNull();
  expect(ui.writes()).toEqual([]);
});

it("shows the receipt name only once when the recorded and fallback templates agree", async () => {
  const ui = await mount({ template_name: templates[0].name, extracted_fields: undefined });
  expect(ui.get("ocr-result-context").textContent.match(/receipt/gi)).toHaveLength(1);
  expect(ui.get("ocr-result-context").textContent).not.toMatch(/editor template/i);
});

it("preserves a custom name that matches a built-in with different fields", async () => {
  const ui = await mount({ extracted_fields: [{ key: "memo", label: "Memo", value: "Details" }] });
  expect(ui.get("ocr-result-context").textContent).toContain(summary.name);
  expect(value(ui.get("output-memo"))).toBe("Details");
});

it.each([
  ["th", "ชื่อลูกค้า： บริษัท ตัวอย่าง", "บริษัท ตัวอย่าง", true],
  ["en", "Buyer: Example Buyer", "Example Buyer", true],
  ["en", "Buyer: Example Buyer\nSeller: Example", "Example", false],
  ["th", "ผู้ขาย: บริษัท ตัวอย่าง", "บริษัท ตัวอย่าง", false],
] as const)("flags only an exact buyer label match in %s %s", async (locale, raw_text, vendor, conflict) => {
  const ui = await mount({
    mode: "accounting", raw_text, template_name: templates[0].name,
    fields: { vendor }, extracted_fields: [{ key: "vendor", label: "Vendor", value: vendor }],
  }, locale);
  expect(Boolean(ui.find("ocr-buyer-match"))).toBe(conflict);
  expect(value(ui.field("ocr-vendor"))).toBe(vendor);
  expect(ui.writes()).toEqual([]);
});
