import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, type ContextType } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, describe, expect, it, vi } from "vitest";
import ObjectIdentifyPanel, {
  formatSceneLabel,
  formatVisionSummaryMarkdown,
  visionErrorMessage,
} from "../components/ai/ObjectIdentifyPanel";
import * as attachments from "../components/ai/attachments";
import { AuthContext } from "../components/AuthGate";
import { ToastProvider } from "../components/ToastProvider";
import { HttpError } from "../lib/api";
import { I18nProvider } from "../lib/i18n";
import { identifyObjects, type VisionIdentifyResponse } from "../lib/visionClient";
import { byTestId, FakeDocument, type FakeElement } from "./fakeDom";

const SAMPLE_RESULT: VisionIdentifyResponse = {
  summary: "พบอุปกรณ์สำนักงาน 2 ประเภทบนโต๊ะทำงาน",
  summary_th: "พบอุปกรณ์สำนักงาน 2 ประเภทบนโต๊ะทำงาน",
  summary_en: "Two office equipment types detected on a desk.",
  scene_type: "office_desk",
  objects: [
    {
      label: "Laptop",
      category: "electronics",
      count: 1,
      confidence: 0.96,
      notes: "Silver laptop open on desk",
      attributes: ["silver", "open"],
    },
    {
      label: "Storage Box",
      category: "packaging",
      count: 3,
      confidence: 0.84,
      notes: "Stacked cardboard cartons",
    },
  ],
  model: "mlx-community/Qwen3.8-27B-4bit",
  elapsed_ms: 1420,
  filename: "office-desk.png",
};

const jsonResponse = (status: number, body: unknown) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });

async function fire(el: FakeElement, handler: "onChange" | "onClick", target: Record<string, unknown> = {}) {
  const key = Object.keys(el).find((k) => k.startsWith("__reactProps$"))!;
  const props = (el as unknown as Record<string, Record<string, (e: unknown) => void>>)[key];
  await act(async () => props[handler]({ target }));
  for (let i = 0; i < 6; i++) await act(async () => new Promise((r) => setTimeout(r, 10)));
}

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe("visionClient", () => {
  it("posts image payload to /api/v2/ai/vision/identify and returns structured objects", async () => {
    const fetchMock = vi.fn(async (url: string, init?: RequestInit) => {
      expect(url).toBe("/api/v2/ai/vision/identify");
      expect(init?.method).toBe("POST");
      const sent = JSON.parse(String(init?.body)) as Record<string, unknown>;
      expect(sent.image_base64).toBe("data:image/png;base64,AAAA");
      expect(sent.prompt).toBe("Count boxes");
      return jsonResponse(200, SAMPLE_RESULT);
    });
    vi.stubGlobal("fetch", fetchMock);

    const out = await identifyObjects({
      image_base64: "data:image/png;base64,AAAA",
      filename: "office-desk.png",
      prompt: "Count boxes",
    });
    expect(out.objects).toHaveLength(2);
    expect(out.objects[0]?.label).toBe("Laptop");
    expect(out.elapsed_ms).toBe(1420);
  });

  it("throws HttpError with fail-closed messages on 422 PHI block", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () =>
        jsonResponse(422, {
          error: "patient_data_blocked",
          message: "เอกสารนี้อาจมีข้อมูลผู้ป่วย",
        }),
      ),
    );

    let caught: unknown;
    try {
      await identifyObjects({ image_base64: "data:image/png;base64,AAAA" });
    } catch (err) {
      caught = err;
    }
    expect(caught).toBeInstanceOf(HttpError);
    expect((caught as HttpError).code).toBe("patient_data_blocked");
    expect((caught as HttpError).status).toBe(422);
    expect(visionErrorMessage(caught, true)).toContain("ยังไม่อนุญาตให้เก็บหรือส่งต่อ");
    expect(visionErrorMessage(caught, true)).not.toContain("patient_data_blocked");
    // The local model reads the picture before its text can be checked, so neither language says it did not.
    expect(visionErrorMessage(caught, true)).not.toContain("ไม่ได้ส่งให้ AI");
    expect(visionErrorMessage(caught, false)).toContain("not approved for storage or sharing");
    expect(visionErrorMessage(new HttpError(503, "ข้อมูลลับ", "attachment_review_unavailable"), true)).toContain("ยังตรวจไฟล์ไม่ได้");
    expect(visionErrorMessage(new HttpError(422, "private", "attachment_unreadable"), false)).toContain("No readable text");
  });

  it("formats scene labels without raw snake_case and renders markdown summary cleanly", () => {
    expect(formatSceneLabel("office_desk", true)).toBe("โต๊ะทำงาน");
    expect(formatSceneLabel("office_desk", false)).toBe("Office desk");
    expect(formatSceneLabel("loading_bay", false)).toBe("loading bay");

    const mdTh = formatVisionSummaryMarkdown(SAMPLE_RESULT, true);
    expect(mdTh).toContain("สรุปผลการระบุวัตถุจากภาพ");
    expect(mdTh).toContain("Laptop (electronics) ×1 [96%]");
    expect(mdTh).toContain("Storage Box (packaging) ×3 [84%]");

    const mdEmpty = formatVisionSummaryMarkdown({ ...SAMPLE_RESULT, objects: [] }, false);
    expect(mdEmpty).toContain("No distinct objects identified");
  });
});

describe("ObjectIdentifyPanel", () => {
  it("renders Cream Ledger general-business Thai UI without model IDs or hospital-only copy", () => {
    const qc = new QueryClient();
    const html = renderToStaticMarkup(
      <QueryClientProvider client={qc}>
        <I18nProvider>
          <ToastProvider>
            <ObjectIdentifyPanel />
          </ToastProvider>
        </I18nProvider>
      </QueryClientProvider>,
    );

    expect(html).toContain('data-testid="object-identify-panel"');
    expect(html).toContain("ระบุวัตถุจากภาพด้วย AI ในเครื่อง");
    expect(html).toContain('data-testid="vision-camera-btn"');
    expect(html).toContain('data-testid="vision-dropzone"');
    expect(html).not.toContain("Qwen");
    expect(html).not.toContain("mlx-community/");
    expect(html).not.toContain("โรงพยาบาล");
    expect(html).not.toContain("ผู้ป่วย");
  });

  it("uploads an image, displays detected objects table, and saves summary to notes", async () => {
    const doc = new FakeDocument();
    const win = Object.assign(new EventTarget() as EventTarget & Record<string, unknown>, {
      document: doc,
      HTMLIFrameElement: class {},
      setTimeout: globalThis.setTimeout.bind(globalThis),
      clearTimeout: globalThis.clearTimeout.bind(globalThis),
    });
    doc.defaultView = win;
    vi.stubGlobal("window", win);
    vi.stubGlobal("document", doc);
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);

    const postedNotes: Array<Record<string, unknown>> = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: string, init?: RequestInit) => {
        if (String(input) === "/api/v2/ai/vision/identify" && init?.method === "POST") {
          return jsonResponse(200, SAMPLE_RESULT);
        }
        if (String(input) === "/api/v2/workspace/notes" && init?.method === "POST") {
          postedNotes.push(JSON.parse(String(init.body)));
          return jsonResponse(201, { item: { id: "note-1" } });
        }
        if (String(input) === "/api/v2/kb/manage/context") {
          return jsonResponse(200, { permissions: ["kb:author"], departments: [] });
        }
        if (String(input) === "/api/v2/ai/queue") {
          return jsonResponse(200, { active: 0, waiting: 0, position: 0 });
        }
        return jsonResponse(200, {});
      }),
    );

    vi.spyOn(attachments, "prepareAttachment").mockResolvedValue({
      kind: "image",
      name: "office-desk.png",
      dataUrl: "data:image/png;base64,iVBORw0KGgo=",
    });

    const { createRoot } = await import("react-dom/client");
    const host = doc.createElement("div");
    doc.body.appendChild(host);
    const root = createRoot(host as unknown as Element);
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
    const auth = {
      status: "authenticated",
      ready: true,
      session: { role: "owner", email: "owner@creamledger.local" },
      signOut: async () => {},
      landing: false,
      clearLanding: () => {},
    } as unknown as ContextType<typeof AuthContext>;

    await act(async () => {
      root.render(
        <QueryClientProvider client={qc}>
          <AuthContext.Provider value={auth}>
            <I18nProvider>
              <ToastProvider>
                <ObjectIdentifyPanel />
              </ToastProvider>
            </I18nProvider>
          </AuthContext.Provider>
        </QueryClientProvider>,
      );
    });

    const fileInput = byTestId(host, "vision-file-input")!;
    const fakeFile = new File([new Uint8Array([0x89, 0x50, 0x4e, 0x47])], "office-desk.png", {
      type: "image/png",
    });

    await fire(fileInput, "onChange", { files: [fakeFile], value: "" });

    const resultView = byTestId(host, "vision-result-view");
    expect(resultView).not.toBeNull();
    const renderedText = resultView!.textContent;
    expect(renderedText).toContain("Laptop");
    expect(renderedText).toContain("Storage Box");
    expect(renderedText).toContain("96%");
    expect(renderedText).toContain("โต๊ะทำงาน");
    expect(renderedText).not.toContain("office_desk");
    expect(renderedText).not.toContain("mlx-community/");

    const saveBtn = byTestId(host, "vision-save-note-btn");
    expect(saveBtn).not.toBeNull();
    await fire(saveBtn!, "onClick");

    expect(postedNotes).toHaveLength(1);
    expect(String(postedNotes[0]?.title)).toContain("office-desk.png");

    await act(async () => {
      root.unmount();
    });
  });

  it("refuses PDF files cleanly without calling the vision API", async () => {
    const doc = new FakeDocument();
    const win = Object.assign(new EventTarget() as EventTarget & Record<string, unknown>, {
      document: doc,
      HTMLIFrameElement: class {},
      setTimeout: globalThis.setTimeout.bind(globalThis),
      clearTimeout: globalThis.clearTimeout.bind(globalThis),
    });
    doc.defaultView = win;
    vi.stubGlobal("window", win);
    vi.stubGlobal("document", doc);
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);

    const fetchMock = vi.fn(async () => jsonResponse(200, {}));
    vi.stubGlobal("fetch", fetchMock);
    vi.spyOn(attachments, "prepareAttachment").mockResolvedValue({
      kind: "pdf",
      name: "report.pdf",
      pages: [{ text: "hello" }],
    });

    const { createRoot } = await import("react-dom/client");
    const host = doc.createElement("div");
    doc.body.appendChild(host);
    const root = createRoot(host as unknown as Element);
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });

    await act(async () => {
      root.render(
        <QueryClientProvider client={qc}>
          <I18nProvider>
            <ToastProvider>
              <ObjectIdentifyPanel />
            </ToastProvider>
          </I18nProvider>
        </QueryClientProvider>,
      );
    });

    const fileInput = byTestId(host, "vision-file-input")!;
    const pdfFile = new File(["%PDF-1.7"], "report.pdf", { type: "application/pdf" });
    await fire(fileInput, "onChange", { files: [pdfFile], value: "" });

    const errBox = byTestId(host, "vision-error");
    expect(errBox?.textContent).toContain("JPG, PNG หรือ WebP");
    expect(fetchMock).not.toHaveBeenCalledWith("/api/v2/ai/vision/identify", expect.anything());

    await act(async () => {
      root.unmount();
    });
  });
});
