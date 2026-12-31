import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, type ContextType } from "react";
import { afterAll, beforeAll, describe, expect, it, vi } from "vitest";
import KnowledgePage, { SearchWaitLine } from "../components/ai/KnowledgePage";
import { AuthContext } from "../components/AuthGate";
import { I18nProvider } from "../lib/i18n";
import { byTestId, FakeDocument, fire, settle, type FakeElement } from "./fakeDom";

vi.mock("@tanstack/react-router", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@tanstack/react-router")>()),
  Link: ({ children, to }: { children?: unknown; to?: string }) => <a href={to}>{children as never}</a>,
}));

// A knowledge search after an idle release waits on the embedder: after 10 s the user gets a Thai line, not silence.
const WAIT = "ยังค้นหาอยู่ ระบบกำลังเตรียมโมเดล อาจใช้เวลาสักครู่ ไม่ต้องกดค้นหาซ้ำ";
let doc: FakeDocument;
let createRoot: typeof import("react-dom/client").createRoot;
let searches: string[] = [];
let reply: () => Response | Promise<Response> = () => new Response("{}", { status: 500 });
const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

beforeAll(async () => {
  doc = new FakeDocument();
  const win = Object.assign(new EventTarget() as EventTarget & Record<string, unknown>, { document: doc, HTMLIFrameElement: class {} });
  doc.defaultView = win;
  vi.stubGlobal("window", win);
  vi.stubGlobal("document", doc);
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: string) => {
      if (!String(input).startsWith("/api/v2/ai/knowledge/search")) return json({}, 404);
      searches.push(String(input));
      return reply();
    }),
  );
  ({ createRoot } = await import("react-dom/client"));
});

afterAll(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

async function openPage() {
  searches = [];
  const auth = { status: "authenticated", ready: true, session: { authenticated: true, role: "member", permissions: ["kb:read", "kb:ask"] }, signOut: async () => {}, landing: false, clearLanding: () => {} };
  const container = doc.body.appendChild(doc.createElement("div"));
  const root = createRoot(container as unknown as HTMLElement);
  await act(async () => {
    root.render(
      <QueryClientProvider client={new QueryClient()}>
        <AuthContext.Provider value={auth as unknown as ContextType<typeof AuthContext>}>
          <I18nProvider>
            <KnowledgePage />
          </I18nProvider>
        </AuthContext.Provider>
      </QueryClientProvider>,
    );
  });
  await settle();
  const search = async (q: string) => {
    await fire(byTestId(container, "knowledge-search-input")!, "onChange", { target: { value: q } });
    await fire(byTestId(container, "knowledge-search")!.childNodes[0] as FakeElement, "onSubmit", { preventDefault: () => {} }); // the search form
  };
  return { container, search, unmount: () => act(async () => root.unmount()) };
}

describe("knowledge search wait line", () => {
  it("appears after 10 s of one search, and a new search starts its own 10 s", async () => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    const container = doc.createElement("div");
    const root = createRoot(container as unknown as Element);
    const show = (request: number) => act(async () => root.render(<SearchWaitLine request={request} th />));

    await show(1);
    await act(async () => vi.advanceTimersByTime(9_999));
    expect(container.textContent).toBe("");
    await act(async () => vi.advanceTimersByTime(1));
    expect(container.textContent).toBe(WAIT);

    await show(2); // the next search
    expect(container.textContent).toBe("");
    await act(async () => vi.advanceTimersByTime(9_000));
    await show(3); // replaced nine seconds in
    await act(async () => vi.advanceTimersByTime(1_000));
    expect(container.textContent).toBe("");
    await act(async () => vi.advanceTimersByTime(9_000));
    expect(container.textContent).toBe(WAIT);
    await act(async () => root.unmount());
    vi.useRealTimers();
  });
});

describe("knowledge page search (หน้าความรู้)", () => {
  it("searches the same words again after a failure instead of keeping the error", async () => {
    reply = () => json({ error: "boom" }, 500);
    const { container, search, unmount } = await openPage();
    await search("ลาพักร้อน");
    expect(container.textContent).toContain("ค้นหาไม่สำเร็จ ลองอีกครั้ง");
    reply = () => json({ query: "ลาพักร้อน", hits: [{ kind: "article", title: "นโยบายการลาพักร้อน", excerpt: "ลาได้ปีละ 10 วัน" }] });
    await search("ลาพักร้อน");
    expect(searches).toHaveLength(2);
    expect(container.textContent).not.toContain("ค้นหาไม่สำเร็จ");
    expect(container.textContent).toContain("นโยบายการลาพักร้อน");
    await unmount();
  });

  it("gives a replaced search its own 10 s before the wait line", async () => {
    reply = () => new Promise<Response>(() => {}); // the embedder is still loading
    const { container, search, unmount } = await openPage();
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    try {
      await search("ลาพักร้อน");
      await act(async () => vi.advanceTimersByTimeAsync(9_000));
      await search("ลาป่วย"); // replaces the running search
      await act(async () => vi.advanceTimersByTimeAsync(1_000));
      expect(byTestId(container, "search-wait")).toBeNull();
      await search("ลาป่วย"); // pressing again while it runs neither sends it twice nor restarts the wait
      await act(async () => vi.advanceTimersByTimeAsync(9_000));
      expect(byTestId(container, "search-wait")?.textContent).toBe(WAIT);
      expect(searches).toHaveLength(2);
      await unmount();
    } finally {
      vi.useRealTimers();
    }
  });
});
