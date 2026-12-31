import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, type ContextType } from "react";
import { afterAll, beforeAll, describe, expect, it, vi } from "vitest";
import OcrWorkbenchPanel from "../components/ai/OcrWorkbenchPanel";
import { AuthContext } from "../components/AuthGate";
import { ToastProvider } from "../components/ToastProvider";
import { I18nProvider } from "../lib/i18n";
import { FakeDocument, FakeElement, type FakeNode } from "./fakeDom";

// Codex review: two scans in flight shared one result slot, and a failed note save or history delete was silent.
vi.mock("@tanstack/react-router", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@tanstack/react-router")>()),
  useSearch: () => ({}),
}));
vi.mock("../components/ai/attachments", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../components/ai/attachments")>()),
  prepareAttachment: async (file: File) => {
    if (file.name === "bad.png") throw new Error("unreadable");
    return { kind: "image", name: file.name, dataUrl: `data:image/png;base64,${file.name}` };
  },
}));

const HIST_ID = "6a1f2c3d-4e5f-4a6b-8c7d-9e0f1a2b3c4d";
let doc: FakeDocument;
let createRoot: typeof import("react-dom/client").createRoot;
const scans: Array<(vendor: string, extra?: Record<string, unknown>) => void> = [];

const json = (status: number, body: unknown) =>
  new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

beforeAll(async () => {
  doc = new FakeDocument();
  const win = Object.assign(new EventTarget() as EventTarget & Record<string, unknown>, { document: doc, HTMLIFrameElement: class {}, setTimeout, clearTimeout });
  doc.defaultView = win;
  vi.stubGlobal("window", win);
  vi.stubGlobal("document", doc);
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.stubGlobal(
    "fetch",
    vi.fn((input: string, init?: RequestInit) => {
      const url = String(input);
      if (url === "/api/v2/ai/ocr/history" || (url === `/api/v2/ai/ocr/history?id=${HIST_ID}` && init?.method !== "DELETE")) {
        return Promise.resolve(json(200, { items: [{ id: HIST_ID, created_at: "2026-12-10T03:00:00Z", result: { filename: "old.png", raw_text: "ใบเสร็จเก่า", fields: {} } }] }));
      }
      if (url === "/api/v2/ai/ocr/scan" && String(init?.body).includes("HN 651187")) return Promise.resolve(json(422, { error: "ocr_patient_data_blocked" }));
      if (url === "/api/v2/ai/ocr/scan") {
        // Each scan waits until the test answers it, so the answers can arrive out of order.
        return new Promise<Response>((resolve) =>
          scans.push((vendor, extra) =>
            resolve(json(200, { id: `scan-${vendor}`, raw_text: `ใบเสร็จ ${vendor}`, fields: { vendor }, warnings: [], duration_ms: 1, ...extra })),
          ),
        );
      }
      if (url === "/api/v2/workspace/notes" && init?.method === "POST") return Promise.resolve(json(500, { error: "internal" }));
      if (url.startsWith("/api/v2/ai/ocr/history?id=") && init?.method === "DELETE") return Promise.resolve(json(500, { error: "internal" }));
      return Promise.resolve(json(404, { error: "not_found" }));
    }),
  );
  ({ createRoot } = await import("react-dom/client"));
});

afterAll(() => {
  vi.unstubAllGlobals();
});

function find(root: FakeNode, match: (el: FakeElement) => boolean): FakeElement | null {
  for (const child of root.childNodes) {
    if (child instanceof FakeElement && match(child)) return child;
    const hit = find(child, match);
    if (hit) return hit;
  }
  return null;
}

const flush = async () => {
  for (let i = 0; i < 8; i++) await act(async () => new Promise((r) => setTimeout(r, 0)));
};

// The fake DOM has no event dispatch, so call the handler React attached to the element.
async function fire(el: FakeElement, handler: "onChange" | "onClick", target: Record<string, unknown> = {}) {
  const key = Object.keys(el).find((k) => k.startsWith("__reactProps$"))!;
  const props = (el as unknown as Record<string, Record<string, (e: unknown) => void>>)[key];
  await act(async () => props[handler]({ target }));
  await flush();
}

async function mount() {
  const qc = new QueryClient();
  qc.setQueryData(["ai", "ocr", "engines"], { available: true, provider: "mlx", engines: [], tesseract_available: false });
  const auth = { status: "authenticated", ready: true, session: { role: "owner" }, signOut: async () => {}, landing: false, clearLanding: () => {} };
  const container = doc.body.appendChild(doc.createElement("div"));
  const root = createRoot(container as unknown as HTMLElement);
  await act(async () => {
    root.render(
      <QueryClientProvider client={qc}>
        <I18nProvider>
          <AuthContext.Provider value={auth as unknown as ContextType<typeof AuthContext>}>
            <ToastProvider>
              <OcrWorkbenchPanel />
            </ToastProvider>
          </AuthContext.Provider>
        </I18nProvider>
      </QueryClientProvider>,
    );
  });
  await flush();
  return { container, unmount: () => act(async () => root.unmount()) };
}

describe("OCR workbench: overlapping scans and silent failures", () => {
  it("keeps the newer scan when the older one answers last", async () => {
    const { container, unmount } = await mount();
    const input = find(container, (el) => (el as unknown as { type?: string }).type === "file")!;
    await fire(input, "onChange", { files: [new File(["a"], "a.png")] });
    await fire(input, "onChange", { files: [new File(["b"], "b.png")] });
    expect(scans).toHaveLength(2);

    scans[1]("ร้านบี");
    await flush();
    scans[0]("ร้านเอ");
    await flush();

    const vendor = find(container, (el) => el.getAttribute("id") === "ocr-vendor") as unknown as { value: string };
    expect(vendor.value).toBe("ร้านบี");
    await unmount();
  });

  // D3 (AU3 re-check): file B failed to open while scan A ran, and A's "scanning" line stayed beside B's error.
  it("drops the running scan's status when the next file cannot be opened", async () => {
    scans.length = 0;
    const { container, unmount } = await mount();
    const input = find(container, (el) => (el as unknown as { type?: string }).type === "file")!;
    await fire(input, "onChange", { files: [new File(["a"], "a.png")] });
    expect(container.textContent).toContain("กำลังสแกน a.png");
    await fire(input, "onChange", { files: [new File(["x"], "bad.png")] });
    expect(container.textContent).not.toContain("กำลังสแกน");
    expect(container.textContent).toContain("เปิดไฟล์นี้ไม่ได้");
    scans[0]("ร้านเอ");
    await flush();
    expect(container.textContent).toContain("เปิดไฟล์นี้ไม่ได้");
    await unmount();
  });

  // D3 (F15): a confirmed receipt stayed saveable while the preview already showed the next file.
  it("clears the confirmation of the previous receipt when another file is chosen", async () => {
    scans.length = 0;
    const { container, unmount } = await mount();
    const input = find(container, (el) => (el as unknown as { type?: string }).type === "file")!;
    await fire(input, "onChange", { files: [new File(["a"], "a.png")] });
    scans[0]("ร้านเอ");
    await flush();
    const box = () => find(container, (el) => el.getAttribute("data-testid") === "ocr-confirm-checkbox");
    await fire(box()!, "onChange", { checked: true });
    expect((box() as unknown as { checked: boolean }).checked).toBe(true);
    await fire(input, "onChange", { files: [new File(["b"], "b.png")] });
    expect((box() as unknown as { checked?: boolean } | null)?.checked ?? false).toBe(false);
    await unmount();
  });

  it("says in Thai when saving the note or deleting a history entry fails", async () => {
    scans.length = 0;
    const { container, unmount } = await mount();
    const input = find(container, (el) => (el as unknown as { type?: string }).type === "file")!;
    await fire(input, "onChange", { files: [new File(["c"], "c.png")] });
    scans[0]("ร้านซี");
    await flush();

    await fire(find(container, (el) => el.tagName === "BUTTON" && el.textContent === "บันทึกเป็นโน้ต")!, "onClick");
    await fire(find(container, (el) => el.getAttribute("aria-label") === "ลบ old.png")!, "onClick");

    const toasts = find(doc.body, (el) => (el.getAttribute("class") ?? "").includes("cl-toast-stack"))?.textContent ?? "";
    expect(toasts).toContain("บันทึกโน้ตไม่สำเร็จ");
    expect(toasts).toContain("ลบประวัติการสแกนไม่สำเร็จ");
    await unmount();
  });

  // D3 (F17): a blank scan or one the server did not store answered "scan complete" and kept the expense save open.
  it("asks for a retake and keeps the expense save shut when the scan has no stored ID", async () => {
    scans.length = 0;
    const { container, unmount } = await mount();
    const input = find(container, (el) => (el as unknown as { type?: string }).type === "file")!;
    const save = () => ({ disabled: find(container, (el) => el.getAttribute("data-testid") === "ocr-save-expense")!.getAttribute("disabled") != null });
    const fill = async () => {
      await fire(find(container, (el) => el.getAttribute("data-testid") === "ocr-category")!, "onChange", { value: "วัสดุ" });
      await fire(find(container, (el) => el.getAttribute("data-testid") === "ocr-confirm-checkbox")!, "onChange", { checked: true });
    };
    const fields = { vendor: "ร้านดี", date: "2026-12-01", totalSatang: 10000 };

    await fire(input, "onChange", { files: [new File(["d"], "d.png")] });
    scans[0]("ร้านดี", { fields });
    await fill();
    expect(save().disabled).toBe(false);

    await fire(input, "onChange", { files: [new File(["e"], "e.png")] });
    scans[1]("ร้านดี", { id: "", fields, save_error: "ocr_history_save_failed" });
    await flush();
    await fill();
    expect(container.textContent).toContain("ผลสแกนนี้ยังไม่ได้บันทึก");
    expect(save().disabled).toBe(true);

    await fire(input, "onChange", { files: [new File(["f"], "f.png")] });
    scans[2]("", { id: "", raw_text: "", fields: {} });
    await flush();
    expect(container.textContent).toContain("ไม่พบข้อความในภาพ");
    expect(save().disabled).toBe(true);
    await unmount();
  });

  // D3 (F16): the browser fires no change for the same file again, so a failed file could not be re-picked.
  it("clears the file input so the same file can be picked again, and offers a rescan", async () => {
    scans.length = 0;
    const { container, unmount } = await mount();
    const input = find(container, (el) => (el as unknown as { type?: string }).type === "file")!;
    const target = { files: [new File(["g"], "g.png")], value: "C:\\fakepath\\g.png" };
    await fire(input, "onChange", target);
    expect(target.value).toBe("");
    scans[0]("", { id: "", raw_text: "", fields: {} });
    await flush();
    await fire(find(container, (el) => el.getAttribute("data-testid") === "ocr-rescan")!, "onClick");
    expect(scans).toHaveLength(2);
    await unmount();
  });
  // D3c: a second file the server refuses for its patient name kept the first page's text, so Ask AI sent it with that name.
  it("clears the previous page's text so Ask AI cannot send it with the next file's name", async () => {
    scans.length = 0;
    const { container, unmount } = await mount();
    const asked: string[] = [];
    window.addEventListener("obserp:ask-ai", (e) => asked.push((e as CustomEvent<{ prompt: string }>).detail.prompt));
    const input = find(container, (el) => (el as unknown as { type?: string }).type === "file")!;
    await fire(input, "onChange", { files: [new File(["a"], "a.png")] });
    scans[0]("ร้านเอ");
    await flush();
    await fire(input, "onChange", { files: [new File(["h"], "HN 651187.png")] });
    const ask = find(container, (el) => el.tagName === "BUTTON" && (el.textContent ?? "").includes("ถาม AI เรื่องเอกสารนี้"))!;
    expect(ask.getAttribute("disabled") ?? (ask as unknown as { disabled?: boolean }).disabled).not.toBe(false);
    await fire(ask, "onClick");
    expect(asked.filter((p) => p.includes("651187") || p.includes("ร้านเอ"))).toEqual([]);
    await unmount();
  });
  // D3e: picking a saved scan after the server refused an HN file kept that file's name, so Ask AI and the note sent it.
  it("names a saved scan by its own file, not a refused file picked before it", async () => {
    scans.length = 0;
    vi.mocked(fetch).mockClear();
    const { container, unmount } = await mount();
    const asked: string[] = [];
    window.addEventListener("obserp:ask-ai", (e) => asked.push((e as CustomEvent<{ prompt: string }>).detail.prompt));
    const input = find(container, (el) => (el as unknown as { type?: string }).type === "file")!;
    await fire(input, "onChange", { files: [new File(["h"], "HN 651187.png")] });
    const row = find(container, (el) => el.tagName === "BUTTON" && (el.textContent ?? "").includes("old.png"))!;
    await fire(row, "onClick");
    await fire(find(container, (el) => el.tagName === "BUTTON" && (el.textContent ?? "").includes("ถาม AI เรื่องเอกสารนี้"))!, "onClick");
    await fire(find(container, (el) => el.tagName === "BUTTON" && (el.textContent ?? "").includes("บันทึกเป็นโน้ต"))!, "onClick");
    const notes = vi.mocked(fetch).mock.calls.filter(([u]) => String(u) === "/api/v2/workspace/notes").map(([, i]) => String(i?.body));
    expect(asked.length).toBe(1);
    expect(notes.length).toBe(1);
    expect([...asked, ...notes].filter((p) => p.includes("651187"))).toEqual([]);
    expect(asked[0]).toContain("old.png");
    await unmount();
  });
});
