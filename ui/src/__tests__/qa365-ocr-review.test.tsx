import { act, useState } from "react";
import { expect, it, vi } from "vitest";
import { AuthContext } from "../components/AuthGate";
import { OcrResultCard } from "../components/ai/AllInOneResultCards";
import { templates } from "../components/ai/OcrTemplates";
import OcrWorkbenchPanel from "../components/ai/OcrWorkbenchPanel";
import type { OCRScanResult } from "../components/ai/streamClient";
import { fire, settle, type FakeElement } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

vi.mock("@tanstack/react-router", async (original) => ({
  ...(await original<typeof import("@tanstack/react-router")>()),
  useSearch: () => ({ scan: "receipt" }),
  useNavigate: () => vi.fn(),
  Link: () => null,
}));
vi.mock("../components/ai/attachments", async (original) => ({
  ...(await original<typeof import("../components/ai/attachments")>()),
  prepareAttachment: async (file: File) => {
    if (file.name === "broken.png") throw new Error("Invalid image");
    return { kind: "image", name: file.name, dataUrl: "data:image/png;base64,YQ==" };
  },
}));

const fields = { vendor: "Original", documentNumber: "R1", date: "2026-12-01", subtotalSatang: 10000, vatSatang: 700, totalSatang: 10700 };
const receipt: OCRScanResult = {
  id: "receipt", fields, raw_text: "Synthetic receipt", warnings: [], duration_ms: 1,
  filename: "receipt.png", mode: "accounting", model: "", engine: "", mime: "image/png",
  width: 10, height: 10, raster_sha256: "", text_sha256: "", created_at: "2026-12-01T00:00:00Z",
};
const value = (el: FakeElement) => (el as unknown as HTMLInputElement).defaultValue;
const edit = (el: FakeElement, text: string) => fire(el, "onChange", { target: { value: text } });
const check = (el: FakeElement) => fire(el, "onChange", { target: { checked: true } });
const expenseFailed = "บันทึกใบเบิกไม่สำเร็จ กรุณาตรวจวันที่ ผู้ขาย หมวดหมู่ และยอดรวม แล้วลองอีกครั้ง";
const digitalFailed = "บันทึกลงฐานข้อมูลดิจิทัลไม่สำเร็จ กรุณาลองใหม่อีกครั้ง";
const refusal = () => json({ error: "review_required", fields: { vatSatang: "Review submitted VAT" } }, 422);
const saved = () => json({ item: { id: "E1", claim_no: "SAVED-A", receipt_replayed: false } }, 201);

function Page() {
  const [open, setOpen] = useState(true);
  return <>
    <button data-testid="toggle" onClick={() => setOpen(!open)}>Toggle</button>
    {open && <OcrWorkbenchPanel />}
  </>;
}

async function mount(overrides: Partial<OCRScanResult> = {}, locale = "th", page = <Page />) {
  const result = { ...receipt, ...overrides };
  const scans: Array<(res: Response) => Promise<void>> = [];
  let delay = "";
  let finish!: (res: Response) => void;
  const records: Array<{ id: string; state: string; data: Record<string, string> }> = [];
  const expenses: unknown[] = [];
  const copy = vi.fn();
  const ui = await mountAiPage(page, (url, init) => {
    if (url.endsWith("/ocr/history") || url.endsWith("/ocr/history?id=receipt")) return json({ items: [{ id: result.id, result, created_at: result.created_at }] });
    if (url.endsWith("/ocr/scan")) return new Promise<Response>((resolve) => scans.push(async (res) => {
      await act(async () => resolve(res));
      await settle();
    }));
    if (delay && url.endsWith(delay)) return new Promise<Response>((resolve) => { finish = resolve; });
    if (url.endsWith("/orm/models")) return json({ models: [{ model_key: "x_digital_document" }] });
    if (url.endsWith("/orm/records/search")) {
      const scan = JSON.parse(String(init?.body)).domain[0].value;
      return json({ items: records.filter((r) => r.data.source_ocr_id === scan).slice(-1) });
    }
    if (url.endsWith("/orm/records")) {
      const record = { ...JSON.parse(String(init?.body)), id: "D" + (records.length + 1) };
      records.push(record);
      return json({ record });
    }
    if (url.endsWith("/finance/expenses")) {
      expenses.push(JSON.parse(String(init?.body)));
      return json({ item: { id: "E1", claim_no: "R1", receipt_replayed: false } }, 201);
    }
    return json({ items: [] });
  }, () => {
    window.localStorage.setItem("obserp:locale", locale);
    Object.assign(navigator, { clipboard: { writeText: copy } });
  });
  const field = (id: string) => elements(ui.container).find((el) => el.getAttribute("id") === id)!;
  const upload = (name: string) => fire(ui.get("workbench-scan-file"), "onChange", { target: { files: [new File(["x"], name)] } });
  const delaySave = (path: string) => {
    delay = path;
    return async (res: Response) => {
      await act(async () => finish(res));
      await settle();
    };
  };
  const reopen = () => ui.click(ui.get("ocr-history-row").firstChild as FakeElement);
  const nextScan = async (id = "new") => {
    await upload("new.png");
    await scans.at(-1)!(json({ ...receipt, id, fields: { ...fields, vendor: "New" } }));
  };
  const prepareExpense = async () => {
    await edit(ui.get("ocr-category"), "Supplies");
    await check(ui.get("ocr-confirm-checkbox"));
  };
  return { ...ui, field, records, expenses, scans, upload, copy, delaySave, reopen, nextScan, prepareExpense };
}

it("uses the edited template for chat and KB while the chat card saves an original-scan draft", async () => {
  const onChat = vi.fn();
  const ui = await mount({}, "en", <OcrResultCard result={receipt} template={templates[0]} onChat={onChat} onDismiss={vi.fn()} />);
  await edit(ui.get("output-vendor"), "Copy only");
  await ui.click("output-chat");
  await ui.click("output-kb");
  await ui.click("ocr-card-save-digital");
  expect(onChat).toHaveBeenCalledWith(expect.stringContaining("Copy only"));
  const article = ui.fetcher.mock.calls.find(([url]) => url.endsWith("/manage/articles"));
  expect(JSON.parse(String(article?.[1]?.body)).body).toContain("Copy only");
  expect(ui.records[0]).toMatchObject({ state: "draft", data: { counterparty: "Original" } });
  expect(ui.get("output-editor").textContent).toContain("Digital drafts use the original scan");
  expect(ui.find("ocr-output-difference")).toBeNull();
});

it("keeps table and JSON edits out of accounting, saves a draft from the form, and reopens the original scan", async () => {
  const ui = await mount();
  const vendor = () => ui.field("ocr-vendor");
  await edit(ui.get("output-vendor"), "Table");
  await ui.click("copy-table");
  expect(ui.copy.mock.calls[0][0]).toContain("ผู้ขาย\tTable");
  expect(value(vendor())).toBe("Original");
  const tableNotice = ui.find("ocr-output-difference")?.textContent;
  await ui.click("output-view");
  const original = JSON.parse(value(ui.get("output-json")));
  await edit(ui.get("output-json"), JSON.stringify({ ...original, vendor: "JSON vendor" }));
  await ui.click("copy-json");
  expect(JSON.parse(ui.copy.mock.calls[1][0]).vendor).toBe("JSON vendor");
  expect(value(vendor())).toBe("Original");
  await edit(vendor(), "Reviewed");
  await edit(ui.field("ocr-raw-text"), "Reviewed text");
  expect(JSON.parse(value(ui.get("output-json"))).vendor).toBe("JSON vendor");
  await ui.click("ocr-save-digital-db");
  expect(ui.records[0]).toMatchObject({ state: "draft", data: { full_text: "Reviewed text", counterparty: "Reviewed", source_ocr_id: "receipt" } });
  expect(JSON.parse(ui.records[0].data.extracted_fields_json).vendor).toBe("Reviewed");
  expect(ui.expenses).toEqual([]);
  const saved = ui.get("ocr-digital-db-saved").textContent;
  await check(ui.get("ocr-confirm-checkbox"));
  expect(ui.get("ocr-digital-db-saved").textContent).toBe(saved);
  await ui.click("toggle");
  ui.client.clear();
  await ui.click("toggle");
  await settle();
  expect(value(vendor())).toBe("Original");
  expect(value(ui.get("output-vendor"))).toBe("Original");
  expect(ui.find("ocr-output-difference")).toBeNull();
  expect(tableNotice).toContain("ผู้ขาย");
  expect(ui.get("output-editor").textContent).toMatch(/คัดลอก.*แชท.*คลังความรู้.*ข้อมูลบัญชี/);
  expect(saved).toContain("ฉบับร่าง");
  expect(ui.get("ocr-digital-db-saved").textContent).toMatch(/ฉบับร่าง.*D1/);
});

it("shows differences in the other direction and keeps the reviewed expense payload independent of incomplete JSON", async () => {
  const ui = await mount({}, "en");
  await edit(ui.field("ocr-vendor"), "Reviewed");
  expect(value(ui.get("output-vendor"))).toBe("Original");
  const notice = ui.find("ocr-output-difference")?.textContent;
  await ui.click("output-view");
  const output = JSON.parse(value(ui.get("output-json")));
  await edit(ui.get("output-json"), JSON.stringify({ ...output, vendor: "Reviewed", total: "107" }));
  expect(ui.find("ocr-output-difference")).toBeNull();
  await edit(ui.get("output-json"), "{");
  expect(value(ui.get("output-json"))).toBe("{");
  expect(ui.find("ocr-output-difference")).toBeNull();
  for (const id of ["copy-table", "copy-json", "output-chat", "output-kb", "output-view"]) expect(ui.get(id).hasAttribute("disabled")).toBe(true);
  await edit(ui.get("ocr-category"), "Supplies");
  expect(ui.get("ocr-save-expense").hasAttribute("disabled")).toBe(true);
  const draft = ui.find("ocr-digital-intent")?.textContent;
  await check(ui.get("ocr-confirm-checkbox"));
  await ui.click("ocr-save-digital-db");
  expect(ui.records[0].state).toBe("verified");
  expect(ui.expenses).toEqual([]);
  await ui.click("ocr-save-expense");
  expect(ui.expenses).toEqual([{
    claim_no: "R1", category: "Supplies", vendor: "Reviewed",
    reviewed_receipt: { scan_id: "receipt", spent_on: fields.date, subtotal_satang: 10000, vat_satang: 700, total_satang: 10700 },
  }]);
  expect(notice).toMatch(/vendor/i);
  expect(draft).toContain("unverified draft");
  expect(ui.get("ocr-digital-intent").textContent).toContain("a verified record");
  expect(ui.get("ocr-digital-db-saved").textContent).toContain("Verified");
  expect(ui.get("ocr-expense-requirements").textContent).toMatch(/vendor.*date.*category.*positive total.*flag/i);
});

it("retains extracted JSON precedence and flags only shared keys of the result template", async () => {
  const ui = await mount({
    output_format: "json",
    extracted_fields: [{ key: "vendor", label: "Supplier", value: "Extracted" }, { key: "other", label: "Notes", value: "Free" }],
  }, "en");
  expect(JSON.parse(value(ui.get("output-json")))).toEqual({ vendor: "Extracted", other: "Free" });
  expect(value(ui.field("ocr-vendor"))).toBe("Original");
  expect(ui.get("ocr-output-difference").getAttribute("role")).toBe("status");
  await edit(ui.get("ocr-template"), "contact");
  expect(ui.get("ocr-output-difference").textContent).toContain("Supplier");
  await edit(ui.get("output-json"), JSON.stringify({ vendor: "Original", other: "Changed", total: "1" }));
  expect(ui.find("ocr-output-difference")).toBeNull();
});

it("compares the printed amount aliases in exact satang without changing the original text", async () => {
  const ui = await mount({
    fields: { ...fields, subtotalSatang: 100000, vatSatang: 7000, totalSatang: 107000 },
    extracted_fields: [
      { key: "subtotal", label: "Base", value: "1,000.00" },
      { key: "vat", label: "VAT", value: "฿70.0" },
      { key: "total", label: "Total", value: "1,070.00" },
      { key: "grand_total", label: "Grand", value: "฿1,070.00" },
      { key: "doc_no", label: "Ref", value: "" },
    ],
  }, "en");
  expect(value(ui.get("output-doc_no"))).toBe("R1");
  expect(ui.find("ocr-output-difference")).toBeNull();
  await edit(ui.field("ocr-total"), "฿1,070.01");
  expect(ui.get("ocr-output-difference").textContent).toContain("Total (total), Grand (grand_total)");
  await edit(ui.field("ocr-total"), "1070");
  expect(ui.find("ocr-output-difference")).toBeNull();
  await edit(ui.field("ocr-total"), "฿1,070.00");
  await ui.prepareExpense();
  await ui.click("ocr-save-expense");
  expect(ui.expenses[0]).toMatchObject({ reviewed_receipt: { total_satang: 107000 } });
});

it("recognizes only unambiguous printed THB amounts and leaves the accounting input alone", async () => {
  const ui = await mount({ fields: { ...fields, totalSatang: 107000 },
    extracted_fields: [{ key: "grand_total", label: "Grand", value: "1,070.00 บาท" }] });
  for (const text of ["1,070.00 บาท", "1070 THB", "THB 1,070.0", "๑,๐๗๐.-", "1,070.00 ฿"]) {
    await edit(ui.get("output-grand_total"), text);
    expect.soft(ui.find("ocr-output-difference")?.textContent, text).toBeUndefined();
    expect(value(ui.get("output-grand_total"))).toBe(text);
    expect(value(ui.field("ocr-total"))).toBe("1070.00");
  }
  for (const text of ["1,070.01 บาท", "1,070.000", "1,07,0", "10฿70", "1070 USD", "1070%", "", "90071992547409.92"]) {
    await edit(ui.get("output-grand_total"), text);
    expect.soft(ui.find("ocr-output-difference")?.textContent, text).toContain("Grand");
  }
  await edit(ui.get("output-grand_total"), "1070");
  await edit(ui.field("ocr-total"), "1,07,0");
  expect(ui.find("ocr-output-difference")?.textContent).toContain("Grand");
  await edit(ui.field("ocr-total"), "");
  expect(ui.get("ocr-output-difference").textContent).toContain("Grand");
  await edit(ui.get("output-grand_total"), "");
  expect(ui.find("ocr-output-difference")).toBeNull();
});

it("does not equate an explicit baht suffix with another currency", async () => {
  const ui = await mount({ fields: { ...fields, currency: "USD" },
    extracted_fields: [{ key: "total", label: "Total", value: "107.00 บาท" }] });
  expect(ui.get("ocr-output-difference").textContent).toContain("Total");
  expect(ui.find("ocr-amount-advice")).toBeNull();
});

it("compares printed Thai dates to ISO without guessing ambiguous Gregorian days or normalizing impossible dates", async () => {
  const ui = await mount({ extracted_fields: [{ key: "date", label: "Issued", value: "1 ธ.ค. 2569" }] }, "en");
  for (const text of ["1 ธ.ค. 2569", "๑ ธันวาคม ๒๕๖๙", "01/12/2569", "2569-12-01", "1 Dec 2026"]) {
    await edit(ui.get("output-date"), text);
    expect.soft(ui.find("ocr-output-difference")?.textContent, text).toBeUndefined();
    expect(value(ui.field("ocr-document-date"))).toBe(fields.date);
  }
  for (const text of ["2 ธ.ค. 2569", "01/12/2026", "12/01/2026", "1/12/69", "31/11/2569", ""]) {
    await edit(ui.get("output-date"), text);
    expect(ui.get("ocr-output-difference").textContent, text).toContain("Issued");
  }
  await edit(ui.get("output-date"), "30/11/2026");
  await edit(ui.field("ocr-document-date"), "2026-11-30");
  expect(ui.find("ocr-output-difference")).toBeNull();
  await edit(ui.field("ocr-document-date"), "2026-11-29");
  expect(ui.get("ocr-output-difference").textContent).toContain("Issued");
});

it.each(["table", "json"] as const)("reopens both editors from the actual history row after %s edits", async (format) => {
  const ui = await mount({ field_flags: { vatSatang: "Original VAT" } });
  await edit(ui.get("output-vendor"), "Template edit");
  if (format === "json") {
    await ui.click("output-view");
    await edit(ui.get("output-json"), "{");
  }
  await edit(ui.field("ocr-vendor"), "Form edit");
  await edit(ui.field("ocr-raw-text"), "Transcript edit");
  await ui.prepareExpense();
  await check(ui.get("ocr-flag-vatSatang-confirm"));
  expect(value(ui.get(format === "json" ? "output-json" : "output-vendor"))).toBe(format === "json" ? "{" : "Template edit");
  await ui.reopen();
  expect(value(ui.field("ocr-vendor"))).toBe("Original");
  expect(value(ui.field("ocr-raw-text"))).toBe(receipt.raw_text);
  expect(value(ui.get("output-vendor"))).toBe("Original");
  expect(ui.find("ocr-output-difference")).toBeNull();
  expect(value(ui.get("ocr-category"))).toBe("");
  expect(ui.get("ocr-review-required")).toBeTruthy();
  expect((ui.get("ocr-confirm-checkbox") as unknown as HTMLInputElement).checked).toBe(false);
});

it("keeps a cancelled pick but clears the preview on invalid replacement and ignores a late scan", async () => {
  const ui = await mount({}, "en");
  await ui.nextScan();
  const preview = () => elements(ui.container).some(el => el.getAttribute("class")?.includes("cl-ocr-preview-img"));
  expect(preview()).toBeTruthy();
  await fire(ui.get("workbench-scan-file"), "onChange", { target: { files: [] } });
  expect(preview()).toBeTruthy();
  expect(value(ui.field("ocr-raw-text"))).toBe(receipt.raw_text);
  await ui.upload("slow.png");
  expect(preview()).toBeTruthy();
  await ui.upload("broken.png");
  expect(preview()).toBe(false);
  expect(!!ui.find("ocr-result-view")).toBe(false);
  expect(ui.container.textContent).toContain("Choose another image or PDF");
  expect(ui.scans).toHaveLength(2);
  await ui.scans[1](json({ ...receipt, id: "slow", raw_text: "Stale response" }));
  expect(!!ui.find("ocr-result-view")).toBe(false);
  expect(ui.container.textContent).not.toContain("Stale response");
  await ui.nextScan("retry");
  expect(preview()).toBeTruthy();
  expect(ui.container.textContent).not.toContain("Choose another image or PDF");
  expect(value(ui.field("ocr-vendor"))).toBe("New");
});

it("keeps a deliberate history selection when a pending file later completes", async () => {
  const ui = await mount();
  await ui.upload("next.png");
  await ui.reopen();
  await edit(ui.get("output-vendor"), "In progress");
  await ui.scans[0](json({ ...receipt, id: "new", fields: { vendor: "New" } }));
  expect(value(ui.get("output-vendor"))).toBe("In progress");
  expect(value(ui.field("ocr-vendor"))).toBe("Original");
  expect(elements(ui.get("ocr-result-view")).some((el) => el.tagName === "IMG")).toBe(false);
});

it("resets the old category once and preserves the new category entered while scanning", async () => {
  const ui = await mount();
  await edit(ui.get("ocr-category"), "Old");
  await ui.upload("next.png");
  expect(value(ui.get("ocr-category"))).toBe("");
  await edit(ui.get("ocr-category"), "Travel");
  await ui.scans[0](json({ ...receipt, id: "new" }));
  expect(value(ui.get("ocr-category"))).toBe("Travel");
});

it("warns after changing VAT from 7 to 70 without confirming, overwriting or blocking a correction", async () => {
  const ui = await mount({ field_flags: { vatSatang: "Review VAT" } });
  const vat = elements(ui.container).find((el) => el.getAttribute("aria-describedby") === "ocr-flag-vatSatang-reason")!;
  expect(ui.find("ocr-amount-advice")).toBeNull();
  await edit(ui.get("ocr-category"), "วัสดุ");
  await check(ui.get("ocr-confirm-checkbox"));
  expect(ui.get("ocr-save-expense").hasAttribute("disabled")).toBe(true);
  await check(ui.get("ocr-flag-vatSatang-confirm"));
  await edit(vat, "70");
  expect(value(vat)).toBe("70");
  expect(value(ui.field("ocr-total"))).toBe("107.00");
  expect(ui.get("ocr-save-expense").hasAttribute("disabled")).toBe(false);
  expect(ui.expenses).toEqual([]);
  expect(ui.get("ocr-amount-advice").getAttribute("role")).toBe("status");
  expect(ui.get("ocr-amount-advice").textContent).toMatch(/ยอดก่อนภาษี.*VAT.*170\.00.*107\.00/);
  expect(ui.get("ocr-output-difference").textContent).toContain("ภาษีมูลค่าเพิ่ม");
  await edit(vat, "7.00");
  expect(ui.find("ocr-amount-advice")).toBeNull();
  expect(ui.find("ocr-output-difference")).toBeNull();
});

it("uses integer satang, respects line/cash tolerances and inclusive totals, and skips incomplete or unsafe inputs", async () => {
  const ui = await mount({ fields: { ...fields, lineItems: [{ description: "A" }, { description: "B" }] } }, "en");
  const vat = ui.field("ocr-vat");
  const total = ui.field("ocr-total");
  for (const text of ["", "oops", "7.000", "-1", "90071992547409.92"]) {
    await edit(vat, text);
    expect(ui.find("ocr-amount-advice")).toBeNull();
  }
  await edit(vat, "0");
  expect(ui.get("ocr-amount-advice").textContent).toMatch(/subtotal.*VAT.*100\.00.*107\.00/i);
  expect(vat.getAttribute("aria-describedby")).toBe("ocr-amount-advice");
  await edit(vat, "฿1,007.00");
  expect(ui.get("ocr-amount-advice").textContent).toContain("1,107.00");
  await edit(vat, "7.00");
  for (const text of ["100.00", "107.02", "107.25", "108.00"]) {
    await edit(total, text);
    expect(ui.find("ocr-amount-advice"), text).toBeNull();
  }
  await edit(total, "107.03");
  expect(ui.get("ocr-amount-advice").textContent).toContain("107.03");
  await edit(total, "107.00");
  expect(ui.find("ocr-amount-advice")).toBeNull();
  expect(vat.getAttribute("aria-describedby")).toBeNull();
});

it.each([
  { fields: { ...fields, currency: "USD" } },
  { fields: { ...fields, whtSatang: 300 } },
  { raw_text: "Discount 3.00" },
  { raw_text: "ค่าบริการ 10% 10.00" },
  { raw_text: "VATable amount 90.00" },
])("leaves ambiguous amounts to the server for %o", async (extra) => {
  const ui = await mount(extra);
  await edit(ui.field("ocr-total"), "125.00");
  expect(ui.find("ocr-amount-advice")).toBeNull();
});

it("clears stale advice and edits when a new contact scan wins a race", async () => {
  const ui = await mount();
  await edit(ui.get("output-vendor"), "Local");
  await edit(ui.field("ocr-total"), "50");
  expect(ui.get("ocr-amount-advice")).toBeTruthy();
  await ui.upload("old.png");
  await edit(ui.get("ocr-template"), "contact");
  await ui.upload("new.png");
  expect(ui.find("ocr-output-difference")).toBeNull();
  expect(ui.find("ocr-amount-advice")).toBeNull();
  await ui.scans[1](json({ ...receipt, id: "new", fields: { vendor: "New" }, extracted_fields: [{ key: "company", label: "Company", value: "Other" }] }));
  await ui.scans[0](json({ ...receipt, id: "old" }));
  expect(value(ui.get("output-company"))).toBe("Other");
  expect(value(ui.field("ocr-vendor"))).toBe("New");
  expect(ui.find("ocr-output-difference")).toBeNull();
  expect(ui.find("ocr-amount-advice")).toBeNull();
});

it("keeps an earlier digital save response off the next scan and its cache entry", async () => {
  const ui = await mount();
  const finish = ui.delaySave("/orm/records");
  await check(ui.get("ocr-confirm-checkbox"));
  await ui.click("ocr-save-digital-db");
  await ui.upload("new.png");
  await ui.scans[0](json({ ...receipt, id: "new", fields: { vendor: "New" } }));
  await finish(json({ record: { id: "D1", state: "verified", data: { source_ocr_id: "receipt" } } }));
  expect(value(ui.field("ocr-vendor"))).toBe("New");
  expect.soft(ui.find("ocr-digital-db-saved")?.textContent).toBeUndefined();
  expect.soft(ui.client.getQueryData(["orm", "digital-document", "new"])).toBeNull();
  expect(ui.client.getQueryData(["orm", "digital-document", "receipt"])).toMatchObject({ id: "D1" });
});

it("does not let an older digital lookup replace a newly saved record on reopen", async () => {
  const ui = await mount();
  const finish = ui.delaySave("/orm/records/search");
  const key = ["orm", "digital-document", "receipt"];
  void ui.client.invalidateQueries({ queryKey: key });
  await settle();
  await ui.click("ocr-save-digital-db");
  await finish(json({ items: [] }));
  await ui.reopen();
  expect(ui.client.getQueryData(key)).toMatchObject({ id: "D1" });
  expect(ui.get("ocr-digital-db-saved").textContent).toContain("D1");
});

it("does not conflate digital saves of two identical unkeyed scans", async () => {
  const ui = await mount();
  await ui.nextScan("");
  await edit(ui.get("output-vendor"), "Copy only");
  const finish = ui.delaySave("/orm/records");
  await ui.click("ocr-save-digital-db");
  await ui.nextScan("");
  await finish(json({ record: { id: "UNKEYED", state: "draft" } }));
  expect(value(ui.get("output-vendor"))).toBe("New");
  expect(ui.get("ocr-workbench-panel").textContent).not.toContain("UNKEYED");
  expect(ui.client.getQueryData(["orm", "digital-document", ""])).toBeUndefined();
});

it.each([201, 422, 500])("does not apply an earlier expense response (%i) to the next scan", async (status) => {
  const ui = await mount();
  const finish = ui.delaySave("/finance/expenses");
  await edit(ui.get("ocr-category"), "Supplies");
  await check(ui.get("ocr-confirm-checkbox"));
  await ui.click("ocr-save-expense");
  await ui.upload("new.png");
  await ui.scans[0](json({ ...receipt, id: "new", fields: { ...fields, vendor: "New" } }));
  await finish(status === 201 ? saved() : status === 422 ? refusal() : json({}, 500));
  expect(ui.get("ocr-workbench-panel").textContent).not.toMatch(/SAVED-A|Review submitted VAT/);
  expect(ui.get("ocr-workbench-panel").textContent).not.toContain(expenseFailed);
  expect(elements(ui.get("ocr-result-view")).filter((el) => el.getAttribute("role") === "alert").map((el) => el.textContent)).toEqual([]);
  expect(ui.find("ocr-flag-vatSatang")).toBeNull();
  expect(ui.find("ocr-review-required")).toBeNull();
  expect(ui.get("ocr-save-expense").hasAttribute("disabled")).toBe(true);
  await edit(ui.get("ocr-category"), "Supplies");
  await check(ui.get("ocr-confirm-checkbox"));
  expect(ui.get("ocr-save-expense").hasAttribute("disabled")).toBe(false);
});

it.each(["same", "next", "reopen", "return", "unkeyed"])("isolates the actual delayed digital error on %s scan", async (path) => {
  const ui = await mount();
  if (path === "unkeyed") await ui.nextScan("");
  const finish = ui.delaySave("/orm/records");
  await ui.click("ocr-save-digital-db");
  if (path === "next" || path === "return") await ui.nextScan();
  if (path === "unkeyed") await ui.nextScan("");
  if (path === "reopen" || path === "return") await ui.reopen();
  await finish(json({}, 500));
  if (path !== "next" && path !== "unkeyed") {
    expect(ui.get("ocr-digital-db-error").textContent).toBe(digitalFailed);
    await ui.reopen();
  }
  expect(ui.find("ocr-digital-db-error")?.textContent).toBeUndefined();
  expect(ui.get("ocr-workbench-panel").textContent).not.toContain(digitalFailed);
});

it.each(["same", "reopen", "return"])("keeps the generic expense failure only on the matching %s review", async (path) => {
  const ui = await mount();
  const finish = ui.delaySave("/finance/expenses");
  await ui.prepareExpense();
  await ui.click("ocr-save-expense");
  if (path === "return") await ui.nextScan();
  if (path !== "same") {
    await ui.reopen();
    await ui.prepareExpense();
  }
  await finish(json({}, 400));
  expect(ui.get("ocr-workbench-panel").textContent).toContain(expenseFailed);
  await ui.reopen();
  await ui.prepareExpense();
  expect(ui.get("ocr-workbench-panel").textContent).not.toContain(expenseFailed);
});

it.each(["same", "reopen", "return"])("requires fresh confirmation for the matching %s receipt on delayed 422", async (path) => {
  const ui = await mount({ field_flags: { date: "Check original date" } });
  const finish = ui.delaySave("/finance/expenses");
  await ui.prepareExpense();
  await check(ui.get("ocr-flag-date-confirm"));
  await ui.click("ocr-save-expense");
  if (path === "return") await ui.nextScan();
  if (path !== "same") await ui.reopen();
  await finish(refusal());
  expect(ui.get("ocr-workbench-panel").textContent).toContain(expenseFailed);
  expect(ui.get("ocr-flag-vatSatang").textContent).toContain("Review submitted VAT");
  expect(ui.get("ocr-review-required")).toBeTruthy();
  await ui.prepareExpense();
  await check(ui.get("ocr-flag-vatSatang-confirm"));
  if (path !== "same") {
    expect(ui.get("ocr-save-expense").hasAttribute("disabled")).toBe(true);
    await check(ui.get("ocr-flag-date-confirm"));
  }
  expect(ui.get("ocr-save-expense").hasAttribute("disabled")).toBe(false);
});

it.each(["edit", "reopen"])("keeps a 422 tied to the submitted amounts after a different %s", async (path) => {
  const ui = await mount({}, "en");
  const finish = ui.delaySave("/finance/expenses");
  await ui.prepareExpense();
  await edit(ui.field("ocr-vat"), "8.00");
  await ui.click("ocr-save-expense");
  if (path === "reopen") await ui.reopen();
  else await edit(ui.field("ocr-vat"), "7.00");
  await finish(refusal());
  expect(value(ui.field("ocr-vat"))).toBe("7.00");
  expect(ui.find("ocr-flag-vatSatang")).toBeNull();
  expect(ui.get("ocr-workbench-panel").textContent).not.toContain("Could not save the expense. Check the date");
  expect(ui.get("ocr-workbench-panel").textContent).toMatch(/earlier values.*Review submitted VAT/i);
  await ui.prepareExpense();
  expect(ui.get("ocr-save-expense").hasAttribute("disabled")).toBe(false);
  await edit(ui.field("ocr-vat"), "8");
  expect(ui.get("ocr-flag-vatSatang").textContent).toContain("Review submitted VAT");
  expect(ui.get("ocr-save-expense").hasAttribute("disabled")).toBe(true);
});

it("keeps the server's VAT check when returning after it arrived on B, without reviving the old banner", async () => {
  const ui = await mount();
  const finish = ui.delaySave("/finance/expenses");
  await ui.prepareExpense();
  await ui.click("ocr-save-expense");
  await ui.nextScan();
  await finish(refusal());
  expect(ui.find("ocr-flag-vatSatang")).toBeNull();
  await ui.reopen();
  await ui.prepareExpense();
  expect(ui.get("ocr-workbench-panel").textContent).not.toContain(expenseFailed);
  expect(ui.get("ocr-flag-vatSatang").textContent).toContain("Review submitted VAT");
  await edit(ui.field("ocr-document-date"), "2026-12-02");
  expect(ui.get("ocr-save-expense").hasAttribute("disabled")).toBe(true);
  await check(ui.get("ocr-flag-vatSatang-confirm"));
  expect(ui.get("ocr-save-expense").hasAttribute("disabled")).toBe(false);
});

it("does not clear a new explicit confirmation for a different VAT value", async () => {
  const ui = await mount({ field_flags: { vatSatang: "Original VAT" } });
  const finish = ui.delaySave("/finance/expenses");
  await ui.prepareExpense();
  await edit(ui.field("ocr-vat"), "8.00");
  await check(ui.get("ocr-flag-vatSatang-confirm"));
  await ui.click("ocr-save-expense");
  await ui.reopen();
  await ui.prepareExpense();
  await check(ui.get("ocr-flag-vatSatang-confirm"));
  await finish(refusal());
  expect(ui.get("ocr-flag-vatSatang").textContent).toContain("Original VAT");
  expect(ui.get("ocr-save-expense").hasAttribute("disabled")).toBe(false);
  await edit(ui.field("ocr-vat"), "8.00");
  expect(ui.get("ocr-save-expense").hasAttribute("disabled")).toBe(true);
});

it.each(["digital", "expense"])("qualifies a delayed %s failure after the submitted values changed", async (kind) => {
  const ui = await mount({}, "en");
  await ui.prepareExpense();
  const finish = ui.delaySave(kind === "digital" ? "/orm/records" : "/finance/expenses");
  await ui.click(kind === "digital" ? "ocr-save-digital-db" : "ocr-save-expense");
  await edit(ui.get("ocr-category"), "Changed");
  await finish(json({}, 500));
  const panel = ui.get("ocr-workbench-panel").textContent;
  expect(panel).toContain("earlier values");
  expect(panel).not.toMatch(/Could not save the expense\. Check|Could not save to the Digital Database\. Try/);
  await ui.nextScan();
  expect(ui.get("ocr-workbench-panel").textContent).not.toContain("earlier values");
});

it.each([true, false])("matches a delayed expense success by the submitted values after returning to A (match %s)", async (match) => {
  const ui = await mount({}, "en");
  const finish = ui.delaySave("/finance/expenses");
  await ui.prepareExpense();
  await ui.click("ocr-save-expense");
  await ui.nextScan();
  await ui.reopen();
  await edit(ui.get("ocr-category"), match ? "Supplies" : "Travel");
  await finish(saved());
  const text = ui.get("ocr-workbench-panel").textContent;
  if (match) expect(text).toContain("Saved expense SAVED-A");
  else {
    expect(text).not.toContain("Saved expense SAVED-A");
    expect(text).toMatch(/earlier values.*SAVED-A/i);
  }
});

it.each([true, false])("distinguishes a delayed digital record for earlier values from this review (match %s)", async (match) => {
  const ui = await mount({}, "en");
  const finish = ui.delaySave("/orm/records");
  await edit(ui.field("ocr-raw-text"), "Submitted");
  await ui.click("ocr-save-digital-db");
  await ui.reopen();
  if (match) await edit(ui.field("ocr-raw-text"), "Submitted");
  await finish(json({ record: { id: "D1", state: "draft", data: { source_ocr_id: "receipt" } } }));
  expect(ui.client.getQueryData(["orm", "digital-document", "receipt"])).toMatchObject({ id: "D1" });
  if (match) expect(ui.get("ocr-digital-db-saved").textContent).toContain("Saved to Digital Database");
  else {
    expect(ui.find("ocr-digital-db-saved")).toBeNull();
    expect(ui.get("ocr-workbench-panel").textContent).toMatch(/earlier values.*D1/i);
  }
});

it("keeps the verification intent submitted with a pending digital save separate from the current checkbox", async () => {
  const ui = await mount({}, "en");
  const finish = ui.delaySave("/orm/records");
  await check(ui.get("ocr-confirm-checkbox"));
  await ui.click("ocr-save-digital-db");
  await ui.reopen();
  await finish(json({ record: { id: "D1", state: "verified", data: { source_ocr_id: "receipt" } } }));
  expect(ui.find("ocr-digital-db-saved")?.textContent).toBeUndefined();
  expect(ui.get("ocr-workbench-panel").textContent).toMatch(/earlier values.*D1/i);
  expect(ui.get("ocr-digital-intent").textContent).toContain("an unverified draft");
});

it("keeps expense controls and instructions behind create access and allows text-only drafts with pending flags", async () => {
  const session = { authenticated: true, email: "member@example.com", role: "member", permissions: ["assistant:access"] };
  const ui = await mountAiPage(
    <AuthContext.Provider value={{ status: "authenticated", ready: true, session, signOut: async () => {}, landing: false, clearLanding: () => {} }}>
      <OcrWorkbenchPanel />
    </AuthContext.Provider>,
    (url) => url.endsWith("/ocr/history") || url.endsWith("/ocr/history?id=receipt")
      ? json({ items: [{ id: "receipt", result: { ...receipt, fields: {}, field_flags: { date: "Review" } }, created_at: "2026-12-01T00:00:00Z" }] })
      : json({ items: [] }),
  );
  expect(ui.find("ocr-save-expense")).toBeNull();
  expect(ui.find("ocr-expense-requirements")).toBeNull();
  expect(ui.get("ocr-review-required")).toBeTruthy();
  expect(ui.get("ocr-save-digital-db").hasAttribute("disabled")).toBe(false);
  const transcript = elements(ui.container).find((el) => el.getAttribute("id") === "ocr-raw-text")!;
  await edit(transcript, "  ");
  expect(ui.get("ocr-save-digital-db").hasAttribute("disabled")).toBe(true);
});

const CLAIM = "457aa1e7-71a3-4077-93c9-47709040d627";
const sentClaim = { id: CLAIM, claim_no: "EXP-1", claimant: "Mali", status: "submitted", total_satang: 10700, submitted_at: "2026-12-20T02:00:00Z",
  category: "Supplies", vendor: null, document_no: null, has_picture: false, approver: "Somchai", can_edit: false,
  seen_before: { seen: false, same_picture: false, numbers: [] }, history: [],
  lines: [], can_decide: false, can_submit: false, note: null };

async function saveThen(submit: (n: number) => Response, seen: unknown = { seen: false, same_picture: false, numbers: [] }, replayed: unknown = false) {
  const ui = await mount({}, "en");
  const calls: [string, unknown][] = [];
  const answered = ui.fetcher.getMockImplementation()!;
  ui.fetcher.mockImplementation(async (url, init) => {
    if (init?.method !== "POST" || !url.includes("/finance/expenses")) return answered(url, init);
    if (url.endsWith("/seen")) return json(seen);
    calls.push([url, JSON.parse(String(init.body))]);
    return url.endsWith("/submit") ? submit(calls.length) : json({ item: { id: CLAIM, claim_no: "EXP-1", receipt_replayed: replayed === "missing" ? undefined : replayed } }, 201);
  });
  await ui.prepareExpense();
  const warning = ui.find("repeat-receipt")?.textContent;
  const button = ui.get("ocr-save-expense").textContent;
  await ui.click("ocr-save-expense");
  const link = () => elements(ui.get("ocr-expense-sent")).find((el) => el.tagName === "A")?.getAttribute("href");
  return { ...ui, calls, link, warning, button, sent: () => ui.get("ocr-expense-sent").textContent };
}

it.each([null, "false", 0, "missing"])("requires an explicit boolean from the server before sending (%s)", async invalid => {
  const ui = await saveThen(() => json(sentClaim), undefined, invalid);
  expect(ui.calls.map(([url]) => url)).toEqual(["/api/v2/finance/expenses"]);
  expect(ui.find("ocr-expense-unknown")).not.toBeNull();
  expect(ui.find("ocr-expense-sent")).toBeNull();
});

it("links a replayed expense without sending it or claiming the new edits were saved", async () => {
  const ui = await saveThen(() => json(sentClaim), undefined, true);
  const create = ui.fetcher.mock.calls.find(([url, init]) => url.endsWith("/finance/expenses") && init?.method === "POST");
  expect(new Headers(create?.[1]?.headers).get("X-Obserp-Receipt-Replay")).toBe("1");
  expect(ui.calls.map(([url]) => url)).toEqual(["/api/v2/finance/expenses"]);
  expect(ui.find("ocr-expense-sent")).toBeNull();
  const replay = ui.get("ocr-expense-replayed");
  expect(replay.textContent).toContain("EXP-1");
  expect(elements(replay).find(el => el.tagName === "A")?.getAttribute("href")).toBe("/expenses/" + CLAIM);
  expect(ui.get("ocr-workbench-panel").textContent).not.toContain("Saved expense");
  expect(ui.get("ocr-save-expense").hasAttribute("disabled")).toBe(true);
});

it("links the original claim on returning after a late replay", async () => {
  const ui = await mount({}, "en");
  const finish = ui.delaySave("/finance/expenses");
  await ui.prepareExpense();
  await ui.click("ocr-save-expense");
  await ui.nextScan();
  await finish(json({ item: { id: CLAIM, claim_no: "EXP-1", receipt_replayed: true } }, 201));
  expect(ui.find("ocr-expense-replayed")).toBeNull();
  await ui.reopen();
  expect(ui.get("ocr-expense-replayed").textContent).toContain("EXP-1");
  expect(ui.find("ocr-expense-sent")).toBeNull();
});

it("sends a confirmed receipt to the manager right after it is saved", async () => {
  const ui = await saveThen(() => json(sentClaim));
  expect(ui.calls.map(([url]) => url)).toEqual(["/api/v2/finance/expenses", "/api/v2/finance/expenses/submit"]);
  expect(ui.calls[1][1]).toEqual({ id: CLAIM });
  expect(ui.sent()).toContain("Sent to your manager");
  expect(ui.link()).toBe("/expenses/" + CLAIM);
});

it("warns about a receipt claimed before, without saying whose, and still lets it be sent", async () => {
  const own = await saveThen(() => json(sentClaim), { seen: true, same_picture: false, numbers: ["EXP-7"] });
  expect(own.warning).toContain("EXP-7");
  expect(own.button).toBe("Different receipt: save and send");
  expect(own.calls).toHaveLength(2);
  const other = await saveThen(() => json(sentClaim), { seen: true, same_picture: true, numbers: [] });
  expect(other.warning).toContain("This receipt photo was already claimed");
  expect(other.warning).toContain("Someone else");
});

it("says the receipt is only a draft, and why, when no manager is set", async () => {
  const ui = await saveThen(() => json({ error: "no_manager" }, 422));
  expect(ui.sent()).toContain("Saved as a draft, not sent. Your manager is not set yet, so it cannot be sent.");
  expect(ui.sent()).not.toContain("Sent to your manager");
  expect(ui.link()).toBe("/expenses/" + CLAIM);
});

it("sends the saved claim again after a failed send, without saving a second one", async () => {
  const ui = await saveThen((n) => n === 2 ? json({ error: "internal_error" }, 500) : json(sentClaim));
  expect(ui.sent()).toContain("Saved as a draft, not sent.");
  expect(ui.get("ocr-save-expense").hasAttribute("disabled")).toBe(true);
  await ui.click(elements(ui.get("ocr-expense-sent")).find((el) => el.textContent === "Send again")!);
  expect(ui.calls.map(([url]) => url.split("/expenses")[1])).toEqual(["", "/submit", "/submit"]);
  expect(ui.sent()).toContain("Sent to your manager");
});
