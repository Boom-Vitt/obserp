import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, type ContextType } from "react";
import { afterAll, beforeAll, describe, expect, it, vi } from "vitest";
import OcrWorkbenchPanel from "../components/ai/OcrWorkbenchPanel";
import type { OCRHistoryItem, OCRScanResult } from "../components/ai/streamClient";
import { AuthContext } from "../components/AuthGate";
import { I18nProvider } from "../lib/i18n";
import {
  DIGITAL_DOC_MODEL_KEY,
  DIGITAL_DOC_TEMPLATE_ID,
  ensureDigitalDocumentModel,
  findSavedDigitalDocumentByScanId,
  saveOcrToDigitalDb,
} from "../lib/ocrDigitalDb";
import { byTestId, FakeDocument, FakeElement } from "./fakeDom";

const SCAN_ID = "0b4c7a7e-2d1f-4c55-9a51-5d7b0f3c9e99";

vi.mock("@tanstack/react-router", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@tanstack/react-router")>()),
  Link: ({ to }: { to: string }) => <a href={to} />,
  useSearch: () => ({ scan: SCAN_ID }),
}));

const LONG_OCR_TEXT =
  "ใบกำกับภาษี/ใบเสร็จรับเงิน บริษัท สยามออฟฟิศ ซัพพลาย จำกัด เลขประจำตัวผู้เสียภาษี 0105556001234 " +
  "รายการที่ 1 กระดาษถ่ายเอกสาร A4 จำนวน 20 รีม ราคา 2,400.00 บาท " +
  "รายการที่ 2 หมึกพิมพ์เลเซอร์สีดำ จำนวน 4 กล่อง ราคา 7,600.00 บาท " +
  "รายการที่ 3 แฟ้มเอกสารสันกว้าง จำนวน 30 แฟ้ม ราคา 1,800.00 บาท " +
  "รายการที่ 4 อุปกรณ์สำนักงานและเครื่องเขียนประจำไตรมาส จำนวน 1 ชุด ราคา 3,200.00 บาท " +
  "หมายเหตุ: จัดส่งครบถ้วนตามใบสั่งซื้อ PO-2026-0412 ณ อาคารสำนักงานใหญ่ ชั้น 5 พร้อมรับประกันสินค้า 1 ปี " +
  "ยอดรวมก่อนภาษี 15,000.00 บาท ภาษีมูลค่าเพิ่ม 7% 1,050.00 บาท ยอดรวมสุทธิ 16,050.00 บาท " +
  "ลงชื่อผู้รับสินค้าและผู้ตรวจสอบเอกสารครบถ้วนเรียบร้อยแล้ว";

const json = (status: number, body: unknown) =>
  new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

let doc: FakeDocument;
let createRoot: typeof import("react-dom/client").createRoot;

beforeAll(async () => {
  doc = new FakeDocument();
  const win = Object.assign(new EventTarget() as EventTarget & Record<string, unknown>, {
    document: doc,
    HTMLIFrameElement: class {},
  });
  doc.defaultView = win;
  vi.stubGlobal("window", win);
  vi.stubGlobal("document", doc);
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  ({ createRoot } = await import("react-dom/client"));
});

afterAll(() => {
  vi.unstubAllGlobals();
});

async function fire(el: FakeElement, handler: "onClick" | "onChange", target: Record<string, unknown> = {}) {
  const key = Object.keys(el).find((k) => k.startsWith("__reactProps$"))!;
  const props = (el as unknown as Record<string, Record<string, (e: unknown) => void>>)[key];
  await act(async () => props[handler]({ target }));
  for (let i = 0; i < 6; i++) await act(async () => new Promise((r) => setTimeout(r, 0)));
}

describe("ocrDigitalDb helper", () => {
  it("installs enterprise_digital_document template when missing and persists >500-char text verbatim", async () => {
    expect(LONG_OCR_TEXT.length).toBeGreaterThan(500);
    const calls: Array<{ url: string; method: string; body?: Record<string, unknown> }> = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: string, init?: RequestInit) => {
        const url = String(input);
        const method = init?.method ?? "GET";
        const body = init?.body ? JSON.parse(String(init.body)) : undefined;
        calls.push({ url, method, body });
        if (url === "/api/v2/orm/models" && method === "GET") {
          return json(200, { ok: true, models: [], templates: [] });
        }
        if (url === "/api/v2/orm/templates/install" && method === "POST") {
          return json(200, { ok: true, model: { model_key: DIGITAL_DOC_MODEL_KEY } });
        }
        if (url === "/api/v2/orm/records" && method === "POST") {
          return json(200, {
            ok: true,
            record: {
              model_key: DIGITAL_DOC_MODEL_KEY,
              id: "DOC-2026-9001",
              state: body.state,
              data: body.data,
              revision: 1,
              created_by: "u1",
              updated_by: "u1",
              created_at: "2026-12-13T12:00:00Z",
              updated_at: "2026-12-13T12:00:00Z",
            },
          });
        }
        return json(404, { error: "not_found" });
      }),
    );

    const saved = await saveOcrToDigitalDb({
      documentType: "accounting",
      documentDate: "2026-12-13",
      referenceNo: "INV-2026-0412",
      counterparty: "บริษัท สยามออฟฟิศ ซัพพลาย จำกัด",
      filename: "invoice.png",
      rawText: LONG_OCR_TEXT,
      extractedFields: { vendor: "บริษัท สยามออฟฟิศ ซัพพลาย จำกัด", totalBaht: "16050.00" },
      sourceOcrId: SCAN_ID,
      tags: "accounting, office",
      fieldMeta: { vendor: { confidence: 0.94 }, totalSatang: { confidence: 0.96 } },
      verified: true,
    });

    expect(saved.record.id).toBe("DOC-2026-9001");
    expect(saved.studioHref).toBe("/studio");

    expect(calls.map((c) => `${c.method} ${c.url}`)).toEqual([
      "GET /api/v2/orm/models",
      "POST /api/v2/orm/templates/install",
      "POST /api/v2/orm/records",
    ]);
    expect(calls[1].body).toEqual({ template_id: DIGITAL_DOC_TEMPLATE_ID });

    const recordData = calls[2].body?.data as Record<string, unknown>;
    expect(recordData.full_text).toBe(LONG_OCR_TEXT);
    expect(String(recordData.full_text).length).toBeGreaterThan(500);
    expect(recordData.source_ocr_id).toBe(SCAN_ID);
    expect(recordData.confidence).toBe(9500);
    expect(JSON.parse(String(recordData.extracted_fields_json))).toEqual({
      vendor: "บริษัท สยามออฟฟิศ ซัพพลาย จำกัด",
      totalBaht: "16050.00",
    });
  });

  it("skips template install when x_digital_document is already installed", async () => {
    const fetchMock = vi.fn(async (input: string) => {
      if (String(input) === "/api/v2/orm/models") {
        return json(200, { ok: true, models: [{ model_key: DIGITAL_DOC_MODEL_KEY }], templates: [] });
      }
      return json(500, { error: "unexpected_call" });
    });
    vi.stubGlobal("fetch", fetchMock);

    const res = await ensureDigitalDocumentModel();
    expect(res).toEqual({ installed: false, modelKey: DIGITAL_DOC_MODEL_KEY });
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  it("rejects empty text without calling the network", async () => {
    const fetchMock = vi.fn();
    vi.stubGlobal("fetch", fetchMock);
    await expect(saveOcrToDigitalDb({ rawText: "   " })).rejects.toThrow("Document text is empty");
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it("returns null gracefully from findSavedDigitalDocumentByScanId when model is missing (404)", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => json(404, { error: "model_not_found" })));
    const found = await findSavedDigitalDocumentByScanId(SCAN_ID);
    expect(found).toBeNull();
  });
});

describe("OcrWorkbenchPanel Save to Digital Database flow", () => {
  async function mountPanel(fetchImpl: (input: string, init?: RequestInit) => Promise<Response>) {
    const scan = {
      id: SCAN_ID,
      filename: "invoice-long.png",
      raw_text: LONG_OCR_TEXT,
      fields: {
        vendor: "บริษัท สยามออฟฟิศ ซัพพลาย จำกัด",
        documentNumber: "INV-2026-0412",
        date: "2026-12-13",
        totalSatang: 1_605_000,
      },
      warnings: [],
      duration_ms: 950,
    } as unknown as OCRScanResult;
    vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) =>
      url === `/api/v2/ai/ocr/history?id=${SCAN_ID}`
        ? json(200, { items: [{ id: SCAN_ID, result: scan }] })
        : fetchImpl(url, init)));

    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    qc.setQueryData(["ai", "ocr", "engines"], { available: true, provider: "mlx", engines: [], tesseract_available: false });
    qc.setQueryData(["ai", "ocr", "history"], {
      items: [{ id: SCAN_ID, created_at: "2026-12-13T05:00:00Z", result: scan } as OCRHistoryItem],
    });
    const auth = {
      status: "authenticated",
      ready: true,
      session: { role: "owner" },
      signOut: async () => {},
      landing: false,
      clearLanding: () => {},
    };
    const container = doc.body.appendChild(doc.createElement("div"));
    const root = createRoot(container as unknown as HTMLElement);
    await act(async () => {
      root.render(
        <QueryClientProvider client={qc}>
          <I18nProvider>
            <AuthContext.Provider value={auth as unknown as ContextType<typeof AuthContext>}>
              <OcrWorkbenchPanel />
            </AuthContext.Provider>
          </I18nProvider>
        </QueryClientProvider>,
      );
    });
    for (let i = 0; i < 6; i++) await act(async () => new Promise((r) => setTimeout(r, 0)));
    return {
      container,
      unmount: async () => {
        await act(async () => root.unmount());
      },
    };
  }

  it("saves full >500-char OCR text to x_digital_document and shows confirmation + record ID on save & reload", async () => {
    let storedRecord: Record<string, unknown> | null = null;
    const fetchHandler = async (input: string, init?: RequestInit) => {
      const url = String(input);
      const method = init?.method ?? "GET";
      if (url === "/api/v2/orm/records/search" && method === "POST") {
        return json(200, { ok: true, model_key: DIGITAL_DOC_MODEL_KEY, items: storedRecord ? [storedRecord] : [], total: storedRecord ? 1 : 0, has_more: false });
      }
      if (url === "/api/v2/orm/models" && method === "GET") {
        return json(200, { ok: true, models: [{ model_key: DIGITAL_DOC_MODEL_KEY }], templates: [] });
      }
      if (url === "/api/v2/orm/records" && method === "POST") {
        const body = JSON.parse(String(init?.body));
        storedRecord = {
          model_key: DIGITAL_DOC_MODEL_KEY,
          id: "DOC-2026-5555",
          state: body.state,
          data: body.data,
          revision: 1,
          created_by: "u1",
          updated_by: "u1",
          created_at: "2026-12-13T12:00:00Z",
          updated_at: "2026-12-13T12:00:00Z",
        };
        return json(200, { ok: true, record: storedRecord });
      }
      return json(404, { error: "not_found" });
    };

    const first = await mountPanel(fetchHandler);
    const saveBtn = byTestId(first.container, "ocr-save-digital-db")!;
    expect(saveBtn).toBeTruthy();
    expect(saveBtn.hasAttribute("disabled")).toBe(false);

    await fire(saveBtn, "onClick");

    expect(storedRecord).not.toBeNull();
    const savedData = (storedRecord as unknown as { data: Record<string, unknown> }).data;
    expect(savedData.full_text).toBe(LONG_OCR_TEXT);
    expect(String(savedData.full_text).length).toBeGreaterThan(500);

    const status = byTestId(first.container, "ocr-digital-db-saved");
    expect(status?.textContent).toContain("DOC-2026-5555");
    expect(status?.textContent).toContain("เปิดดูในฐานข้อมูล");
    await first.unmount();

    // Simulate reload: fresh QueryClient and mounted panel loads the saved record ID via /api/v2/orm/records/search.
    const reloaded = await mountPanel(fetchHandler);
    const reloadedStatus = byTestId(reloaded.container, "ocr-digital-db-saved");
    expect(reloadedStatus?.textContent).toContain("DOC-2026-5555");
    await reloaded.unmount();
  });

  it("shows a clean error alert when Digital Database save fails", async () => {
    const panel = await mountPanel(async (input: string, init?: RequestInit) => {
      const url = String(input);
      const method = init?.method ?? "GET";
      if (url === "/api/v2/orm/records/search") {
        return json(404, { error: "model_not_found" });
      }
      if (url === "/api/v2/orm/models" && method === "GET") {
        return json(200, { ok: true, models: [{ model_key: DIGITAL_DOC_MODEL_KEY }], templates: [] });
      }
      if (url === "/api/v2/orm/records" && method === "POST") {
        return json(403, { error: "forbidden", message: "missing record:write" });
      }
      return json(404, { error: "not_found" });
    });

    const saveBtn = byTestId(panel.container, "ocr-save-digital-db")!;
    await fire(saveBtn, "onClick");

    const errBox = byTestId(panel.container, "ocr-digital-db-error");
    expect(errBox?.textContent).toContain("ไม่มีสิทธิ์");
    await panel.unmount();
  });
});
