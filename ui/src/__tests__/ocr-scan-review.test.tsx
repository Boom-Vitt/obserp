import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, type ContextType } from "react";
import { afterAll, beforeAll, describe, expect, it, vi } from "vitest";
import OcrWorkbenchPanel from "../components/ai/OcrWorkbenchPanel";
import type { OCRHistoryItem, OCRScanResult } from "../components/ai/streamClient";
import { AuthContext } from "../components/AuthGate";
import { I18nProvider } from "../lib/i18n";
import { byTestId, FakeDocument, FakeElement, type FakeNode } from "./fakeDom";

// The panel opens /ocr?scan=<id> from scan history; vi.mock is hoisted, so the id is a literal here.
vi.mock("@tanstack/react-router", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@tanstack/react-router")>()),
  Link: ({ to }: { to: string }) => <a href={to} />,
  useSearch: () => ({ scan: "0b4c7a7e-2d1f-4c55-9a51-5d7b0f3c9e12" }),
}));

const SCAN_ID = "0b4c7a7e-2d1f-4c55-9a51-5d7b0f3c9e12";
// The server's reasons (internal/localai/ocr_validate.go); made-up amounts and IDs only.
const REASON = {
  vatSatang: "ภาษีมูลค่าเพิ่มไม่เท่ากับ 7% ของยอดก่อนภาษี",
  taxId: "เลขตรวจสอบหลักสุดท้ายของเลข 13 หลักไม่ถูกต้อง",
  totalSatang: "ยอดก่อนภาษีบวกภาษีมูลค่าเพิ่มไม่เท่ากับยอดรวม",
  date: "วันที่นี้ไม่มีอยู่จริงในปฏิทิน",
};
const REVIEW_LINE = "มีช่องจากเอกสารสแกนที่ไม่ผ่านการตรวจ: แก้ไขหรือยืนยันทุกช่องที่ติดธงก่อนบันทึก";

let doc: FakeDocument;
let createRoot: typeof import("react-dom/client").createRoot;
let posts: Array<Record<string, unknown>> = [];
let replies: Array<Response | Promise<Response>> = [];
let storedScan: OCRScanResult;

const json = (status: number, body: unknown) =>
  new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

beforeAll(async () => {
  doc = new FakeDocument();
  const win = Object.assign(new EventTarget() as EventTarget & Record<string, unknown>, { document: doc, HTMLIFrameElement: class {} });
  doc.defaultView = win;
  vi.stubGlobal("window", win);
  vi.stubGlobal("document", doc);
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: string, init?: RequestInit) => {
      if (String(input) === `/api/v2/ai/ocr/history?id=${SCAN_ID}`) return json(200, { items: [{ id: SCAN_ID, result: storedScan }] });
      if (String(input) === "/api/v2/finance/expenses" && init?.method === "POST") {
        posts.push(JSON.parse(String(init.body)));
        return replies.shift() ?? json(500, { error: "unexpected" });
      }
      return json(404, { error: "not_found" });
    }),
  );
  ({ createRoot } = await import("react-dom/client"));
});

afterAll(() => {
  vi.unstubAllGlobals();
});

function find(root: FakeNode, match: (el: FakeElement) => boolean): FakeElement {
  for (const child of root.childNodes) {
    if (child instanceof FakeElement && match(child)) return child;
    try {
      return find(child, match);
    } catch {
      // keep looking in the next sibling
    }
  }
  throw new Error("element not found");
}

// The fake DOM has no event dispatch, so call the handler React attached to the element.
async function fire(el: FakeElement, handler: "onChange" | "onClick", target: Record<string, unknown> = {}) {
  const key = Object.keys(el).find((k) => k.startsWith("__reactProps$"))!;
  const props = (el as unknown as Record<string, Record<string, (e: unknown) => void>>)[key];
  await act(async () => props[handler]({ target }));
  for (let i = 0; i < 5; i++) await act(async () => new Promise((r) => setTimeout(r, 0)));
}

async function openScan(flags: Record<string, string>, qc = new QueryClient(), permissions: string[] = []) {
  posts = [];
  replies = [];
  const scan = {
    id: SCAN_ID,
    filename: "receipt.png",
    raw_text: "ใบกำกับภาษี",
    fields: { vendor: "ร้านทดสอบ", date: "2026-12-01", subtotalSatang: 100_000, vatSatang: 8_000, totalSatang: 108_000 },
    field_flags: flags,
    warnings: [],
    duration_ms: 1200,
  } as unknown as OCRScanResult;
  storedScan = scan;
  qc.setQueryData(["ai", "ocr", "engines"], { available: true, provider: "mlx", engines: [], tesseract_available: false });
  qc.setQueryData(["ai", "ocr", "history"], { items: [{ id: SCAN_ID, created_at: "2026-12-10T03:00:00Z", result: scan } as OCRHistoryItem] });
  const auth = { status: "authenticated", ready: true, session: { role: "owner", session_id: "review-tab", permissions }, signOut: async () => {}, landing: false, clearLanding: () => {} };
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
  for (let i = 0; i < 5; i++) await act(async () => new Promise((r) => setTimeout(r, 0)));
  const save = () => byTestId(container, "ocr-save-expense")!;
  // Everything else Save needs: a category and the whole-document confirm box.
  await fire(byTestId(container, "ocr-category")!, "onChange", { value: "ค่าวัสดุสำนักงาน" });
  await fire(byTestId(container, "ocr-confirm-checkbox")!, "onChange", { checked: true });
  return { container, save, unmount: () => act(async () => root.unmount()) };
}

it.each([false, true])("an expense saves separately from the template draft even if it completes after close (%s)", async delayed => {
  const cache = new QueryClient();
  const first = await openScan({}, cache);
  await fire(byTestId(first.container, "output-view")!, "onClick");
  await fire(byTestId(first.container, "output-json")!, "onChange", { value: '{"vendor":"edited for copy' });
  const claim = json(201, {item: {id: "e3", claim_no: "RC-3", receipt_replayed: false}});
  let finish = () => {};
  replies = [delayed ? new Promise<Response>(resolve => { finish = () => resolve(claim); }) : claim];
  await fire(first.save(), "onClick");
  expect(posts).toHaveLength(1);
  await fire(find(first.container, el => el.getAttribute("id") === "ocr-vendor"), "onChange", { value: "Edited after saving" });
  await first.unmount();
  await act(async () => finish());
  const reopened = await openScan({}, cache);
  const raw = byTestId(reopened.container, "output-json") as unknown as HTMLTextAreaElement;
  expect(raw?.defaultValue).toBe('{"vendor":"edited for copy');
  expect((find(reopened.container, el => el.getAttribute("id") === "ocr-vendor") as unknown as HTMLInputElement).value).toBe("Edited after saving");
  expect(reopened.save().hasAttribute("disabled")).toBe(true);
  expect(posts).toEqual([]);
  await reopened.unmount();
});

it("allows a corrected attempt after the server explicitly confirms nothing was saved", async () => {
  const ui = await openScan({});
  replies = [json(500, { error: "not_saved" })];
  await fire(ui.save(), "onClick");
  expect(byTestId(ui.container, "ocr-expense-unknown")).toBeNull();
  expect(ui.save().hasAttribute("disabled")).toBe(false);
  await ui.unmount();
});

it.each([408, 500, 503])("does not resubmit a changed amount after an uncertain save (%s)", async status => {
  const cache = new QueryClient();
  const first = await openScan({}, cache);
  replies = [json(status, {})];
  await fire(first.save(), "onClick");
  expect(posts).toHaveLength(1);
  expect(byTestId(first.container, "ocr-expense-unknown")?.textContent).toContain("ตรวจสอบ");
  await fire(find(first.container, el => el.getAttribute("id") === "ocr-total"), "onChange", { value: "200" });
  await first.unmount();
  const again = await openScan({}, cache, status === 408 ? ["notes:access"] : []);
  expect((find(again.container, el => el.getAttribute("id") === "ocr-total") as unknown as HTMLInputElement).value).toBe("200");
  expect(byTestId(again.container, "ocr-expense-unknown")).not.toBeNull();
  expect(again.save().hasAttribute("disabled")).toBe(true);
  await fire(again.save(), "onClick");
  expect(posts).toEqual([]);
  await again.unmount();
});

describe("scan review: a flagged field blocks Save until it is corrected or confirmed", () => {
  for (const [key, reason] of Object.entries(REASON)) {
    it(`shows the ${key} flag on its field and keeps Save disabled`, async () => {
      const { container, save, unmount } = await openScan({ [key]: reason });
      expect(byTestId(container, `ocr-flag-${key}`)?.textContent).toContain(reason);
      expect(save().hasAttribute("disabled")).toBe(true);
      expect(byTestId(container, "ocr-review-required")?.textContent).toBe(REVIEW_LINE);
      await unmount();
    });
  }

  it("a clean scan saves as before, with no flag line", async () => {
    const { container, save, unmount } = await openScan({});
    expect(byTestId(container, "ocr-review-required")).toBeNull();
    expect(save().hasAttribute("disabled")).toBe(false);
    await unmount();
  });

  it("confirming the flag enables Save and sends the confirmation", async () => {
    const { container, save, unmount } = await openScan({ vatSatang: REASON.vatSatang });
    await fire(byTestId(container, "ocr-flag-vatSatang-confirm")!, "onChange", { checked: true });
    expect(save().hasAttribute("disabled")).toBe(false);
    expect(byTestId(container, "ocr-review-required")).toBeNull();

    replies = [json(201, { item: { id: "e1", claim_no: "RC-1", receipt_replayed: false } })];
    await fire(save(), "onClick");
    expect(posts[0].reviewed_receipt).toMatchObject({ scan_id: SCAN_ID, confirmed_flags: { vatSatang: "8000" }, vat_satang: 8_000 });
    expect(container.textContent).toContain("บันทึกใบเบิกแล้ว");
    await unmount();
  });

  it("editing a confirmed field lapses the confirmation, so the server checks the new value", async () => {
    const { container, save, unmount } = await openScan({ vatSatang: REASON.vatSatang });
    const confirm = () => byTestId(container, "ocr-flag-vatSatang-confirm")!;
    const ticked = () => (confirm() as unknown as { checked: boolean }).checked;
    await fire(confirm(), "onChange", { checked: true });
    expect(ticked()).toBe(true);
    const vat = find(container, (el) => el.getAttribute("aria-describedby") === "ocr-flag-vatSatang-reason");
    await fire(vat, "onChange", { value: "85.00" });
    expect(ticked()).toBe(false);

    replies = [json(422, { error: "review_required", message: REVIEW_LINE, fields: { vatSatang: REASON.vatSatang } })];
    await fire(save(), "onClick");
    expect(posts[0].reviewed_receipt).toMatchObject({ vat_satang: 8_500 });
    expect(posts[0].reviewed_receipt).not.toHaveProperty("confirmed_flags");
    expect(save().hasAttribute("disabled")).toBe(true);
    await unmount();
  });

  it("a correction the server still refuses flags the field again until it is right", async () => {
    const { container, save, unmount } = await openScan({ vatSatang: REASON.vatSatang });
    const vat = find(container, (el) => el.getAttribute("aria-describedby") === "ocr-flag-vatSatang-reason");
    await fire(vat, "onChange", { value: "70.00" });
    expect(save().hasAttribute("disabled")).toBe(false);

    // 1000 + 70 is not the scanned 1080: the server re-checks the correction and refuses the total.
    replies = [json(422, { error: "review_required", message: REVIEW_LINE, fields: { totalSatang: REASON.totalSatang } })];
    await fire(save(), "onClick");
    expect(posts[0].reviewed_receipt).toMatchObject({ vat_satang: 7_000, total_satang: 108_000 });
    expect(byTestId(container, "ocr-flag-totalSatang")?.textContent).toContain(REASON.totalSatang);
    expect(save().hasAttribute("disabled")).toBe(true);
    expect(container.textContent).toContain(REVIEW_LINE);
    expect(container.textContent).not.toContain("HTTP 422");

    await fire(find(container, (el) => el.getAttribute("id") === "ocr-total"), "onChange", { value: "1070.00" });
    expect(save().hasAttribute("disabled")).toBe(false);
    replies = [json(201, { item: { id: "e2", claim_no: "RC-2", receipt_replayed: false } })];
    await fire(save(), "onClick");
    expect(posts[1].reviewed_receipt).toMatchObject({ vat_satang: 7_000, total_satang: 107_000 });
    expect(container.textContent).toContain("บันทึกใบเบิกแล้ว");
    await unmount();
  });
});
