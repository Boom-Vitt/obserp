import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, type ContextType } from "react";
import { afterAll, beforeAll, describe, expect, it, vi } from "vitest";
import { RagSearchPanel } from "../components/ai/RagSearchPanel";
import KnowledgePage from "../components/ai/KnowledgePage";
import { AuthContext, type SessionInfo } from "../components/AuthGate";
import { I18nProvider } from "../lib/i18n";
import { ToastProvider } from "../components/ToastProvider";
import { byTestId, FakeDocument, FakeElement, fire, settle, type FakeNode } from "./fakeDom";

vi.mock("../components/ai/DataFactoryPanel", () => ({ default: () => null }));

vi.mock("@tanstack/react-router", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@tanstack/react-router")>()),
  Link: ({ children, to, search, params }: { children?: React.ReactNode; to: string; search?: { article: string }; params?: { noteId: string } }) =>
    <a href={to} data-article={search?.article} data-note={params?.noteId}>{children}</a>,
}));

function elements(node: FakeNode): FakeElement[] {
  return node.childNodes.flatMap(child => child instanceof FakeElement ? [child, ...elements(child)] : []);
}

let doc: FakeDocument;
let createRoot: typeof import("react-dom/client").createRoot;
let searches: string[] = [];
let reply: (url: string) => Response | Promise<Response> = () => new Response("{}", { status: 500 });
const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
const found = (title: string) =>
  json({ query: "", terms: [], vector_active: false, indexed_sources: 1, indexed_chunks: 1, harness_db_active: false, hits: [{ source_kind: "note", source_id: "n1", title, content: "", href: "/notes", match_kind: "bm25", score: 0.5 }] });

beforeAll(async () => {
  doc = new FakeDocument();
  const win = Object.assign(new EventTarget() as EventTarget & Record<string, unknown>, {
    document: doc,
    HTMLIFrameElement: class {},
    setTimeout: (cb: () => void, ms?: number) => setTimeout(cb, ms),
    clearTimeout: (id: number) => clearTimeout(id),
  });
  doc.defaultView = win;
  vi.stubGlobal("window", win);
  vi.stubGlobal("document", doc);
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: string, init?: RequestInit) => {
      if (String(input).startsWith("/api/v2/ai/rag/search")) searches.push(String(init?.body ?? input));
      return reply(String(input));
    }),
  );
  ({ createRoot } = await import("react-dom/client"));
});

afterAll(() => {
  vi.unstubAllGlobals();
});

async function openPanel(client = new QueryClient(), page = false, session: Partial<SessionInfo> = { role: "owner" }) {
  searches = [];
  const auth = { status: "authenticated", ready: true, session, signOut: async () => {}, landing: false, clearLanding: () => {} };
  const container = doc.body.appendChild(doc.createElement("div"));
  const root = createRoot(container as unknown as HTMLElement);
  await act(async () => {
    root.render(
      <QueryClientProvider client={client}>
        <I18nProvider>
          <AuthContext.Provider value={auth as unknown as ContextType<typeof AuthContext>}>
            <ToastProvider>
              {page ? <KnowledgePage /> : <RagSearchPanel />}
            </ToastProvider>
          </AuthContext.Provider>
        </I18nProvider>
      </QueryClientProvider>,
    );
  });
  await settle();
  const search = async (q: string) => {
    await fire(byTestId(container, "rag-search-input")!, "onChange", { target: { value: q } });
    await fire(byTestId(container, "rag-search-form")!, "onSubmit", { preventDefault: () => {} });
  };
  const reindex = () => fire(byTestId(container, "rag-reindex-btn")!, "onClick");
  return { container, search, reindex, unmount: () => act(async () => root.unmount()) };
}

describe("detailed knowledge search (ค้นหาแบบละเอียด)", () => {
  const id = "22222222-2222-4222-8222-222222222201";
  const article = { source_kind: "kb_article", source_id: id, title: "Policy", content: "Excerpt", href: `/kb/articles/${id}`, match_kind: "bm25", score: 0.5 };

  it("maps only supported matching targets to registered routes and keeps unknown paths out of the UI", async () => {
    const bad = [
      { href: "/unknown" }, { href: undefined }, { href: "https://example.invalid" },
      { href: `/kb/articles/${id}x` }, { source_id: "bad", href: "/kb/articles/bad" },
      { source_kind: "unknown" }, { source_id: id.replace(/1$/, "2") },
    ];
    reply = () => json({ hits: [article, { ...article, href: `/ai?article=${id}` },
      { ...article, source_kind: "note", href: `/notes/${id}` }, ...bad.map(value => ({ ...article, ...value }))] });
    const ui = await openPanel();
    await ui.search("policy");
    const links = elements(ui.container).filter(el => el.nodeName === "A");
    expect(links.map(el => [el.getAttribute("href"), el.getAttribute("data-article"), el.getAttribute("data-note")]))
      .toEqual([["/ai", id, null], ["/ai", id, null], ["/notes/$noteId", null, id]]);
    expect(ui.container.textContent).toContain("บทความ");
    expect(ui.container.textContent).not.toMatch(/kb_article|\/unknown|example\.invalid/);
    expect(ui.container.textContent.match(/เปิดต้นทางไม่ได้/g)).toHaveLength(bad.length);
    await ui.unmount();
    const denied = await openPanel(new QueryClient(), false, { role: "member", permissions: [] });
    await denied.search("policy");
    expect(elements(denied.container).some(el => el.nodeName === "A")).toBe(false);
    expect(denied.container.textContent).toContain("เปิดต้นทางไม่ได้");
    await denied.unmount();
  });

  it("returns to the open detailed tab and latest submitted results only within the workspace", async () => {
    const client = new QueryClient();
    reply = url => url.includes("/rag/search") ? json({ hits: [{ ...article, title: url.includes("shift%20a") ? "Old document" : "Policy" }] })
      : url.includes("/categories") ? json({ categories: [] }) : json({ status: { state: "ready", files: [] } });
    const first = await openPanel(client, true);
    const advanced = byTestId(first.container, "knowledge-advanced")!;
    await fire(advanced, "onToggle", { currentTarget: { open: true } });
    await fire(elements(advanced).find(el => el.nodeName === "BUTTON" && el.textContent === "ค้นหาแบบละเอียด")!, "onClick");
    await first.search("shift a");
    await fire(byTestId(first.container, "rag-search-input")!, "onChange", { target: { value: "shift b" } });
    expect(first.container.textContent).toContain("shift a");
    expect(first.container.textContent).toContain("Old document");
    await first.search("shift b");
    expect(searches).toEqual(["/api/v2/ai/rag/search?q=shift%20a&limit=12", "/api/v2/ai/rag/search?q=shift%20b&limit=12"]);
    await first.unmount();
    const back = await openPanel(client, true);
    expect(byTestId(back.container, "rag-search-input")).toHaveProperty("value", "shift b");
    expect(byTestId(back.container, "rag-hit-card")?.textContent).toContain("Policy");
    expect(back.container.textContent).toContain("shift b");
    expect(back.container.textContent).not.toContain("shift a");
    expect(back.container.textContent).not.toContain("Old document");
    expect(searches).toEqual([]);
    await back.unmount();
    const other = await openPanel(new QueryClient(), true);
    expect(byTestId(other.container, "rag-search-panel")).toBeNull();
    expect(other.container.textContent).not.toContain("shift b");
    await other.unmount();
  });

  it("does not reuse a search for another user or branch even if a client survives the remount", async () => {
    const client = new QueryClient();
    const session = { role: "owner", org_id: "org", user_id: "one", operating_site: "east" };
    reply = () => found("east document");
    const first = await openPanel(client, false, session);
    await first.search("local");
    await first.unmount();
    for (const change of [{ user_id: "two" }, { operating_site: "west" }, { org_id: "other" }]) {
      const next = await openPanel(client, false, { ...session, ...change });
      expect(next.container.textContent).not.toMatch(/east document|local/);
      expect(searches).toEqual([]);
      await next.unmount();
    }
  });

  it("never labels a response for a different query as the new result", async () => {
    reply = () => json({ query: "other", hits: [article] });
    const ui = await openPanel();
    await ui.search("current");
    expect(ui.container.textContent).not.toContain("Policy");
    expect(byTestId(ui.container, "rag-search-error")).toBeTruthy();
    await ui.unmount();
  });

  it("keeps the new request on remount, ignores a late earlier answer and retries the same failure", async () => {
    const client = new QueryClient();
    const pending: ((r: Response) => void)[] = [];
    reply = () => new Promise<Response>(resolve => pending.push(resolve));
    const first = await openPanel(client);
    await first.search("older");
    await first.search("newer");
    await first.unmount();
    const back = await openPanel(client);
    expect(back.container.textContent).toContain("กำลังค้นหา");
    expect(back.container.textContent).toContain("newer");
    expect(pending).toHaveLength(2);
    await act(async () => { pending[1](json({ error: "private" }, 503)); pending[0](found("obsolete")); });
    await settle();
    expect(byTestId(back.container, "rag-search-error")).toBeTruthy();
    expect(back.container.textContent).not.toMatch(/obsolete|private/);
    await back.unmount();
    const failed = await openPanel(client);
    expect(byTestId(failed.container, "rag-search-error")).toBeTruthy();
    reply = () => found("recovered");
    await failed.search("newer");
    expect(failed.container.textContent).toContain("recovered");
    expect(searches).toHaveLength(1);
    await failed.unmount();
  });

  it("waits for the user's own words instead of searching an English sample on open", async () => {
    const { unmount } = await openPanel();
    expect(searches).toEqual([]);
    await unmount();
  });

  it("says in Thai that the search failed, with a next step, never as an empty result or a raw error", async () => {
    reply = () => new Response(JSON.stringify({ error: "pq: relation rag_chunks does not exist" }), { status: 500, headers: { "Content-Type": "application/json" } });
    const { container, search, unmount } = await openPanel();
    await search("ลาพักร้อน");
    const failed = byTestId(container, "rag-search-error")?.textContent ?? "";
    expect(failed).toContain("ค้นหาไม่สำเร็จ");
    expect(failed).toContain("ลองค้นหาอีกครั้ง");
    expect(container.textContent).not.toContain("rag_chunks");
    expect(container.textContent).not.toContain("ไม่พบข้อมูลตรงคำค้น");
    await unmount();
  });

  it("shows the server's Thai notice when the meaning model is not loaded", async () => {
    const notice = "ตอนนี้ยังไม่ได้โหลดโมเดลค้นหาตามความหมาย จึงค้นจากคำที่ตรงกันเท่านั้น";
    reply = () =>
      new Response(JSON.stringify({ query: "ลา", terms: ["ลา"], vector_active: false, indexed_sources: 0, indexed_chunks: 0, harness_db_active: false, hits: [], notice }), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      });
    const { container, search, unmount } = await openPanel();
    await search("ลา");
    expect(byTestId(container, "rag-search-notice")?.textContent).toBe(notice);
    await unmount();
  });

  it("searches the same words again after a failure instead of keeping the error", async () => {
    reply = () => json({ error: "boom" }, 500);
    const { container, search, unmount } = await openPanel();
    await search("ลาพักร้อน");
    expect(byTestId(container, "rag-search-error")).not.toBeNull();
    reply = () => found("นโยบายการลาพักร้อน");
    await search("ลาพักร้อน");
    expect(searches).toHaveLength(2);
    expect(byTestId(container, "rag-search-error")).toBeNull();
    expect(container.textContent).toContain("นโยบายการลาพักร้อน");
    await unmount();
  });

  it("re-indexing before any search fetches no empty query, and a failed re-index says so in Thai", async () => {
    let indexReply = () => json({ indexed_sources: 2, indexed_chunks: 5 });
    reply = (url) => (url.startsWith("/api/v2/ai/rag/index") ? indexReply() : found("ลาพักร้อน"));
    const { container, reindex, unmount } = await openPanel();
    await reindex();
    expect(container.textContent).toContain("สร้างดัชนีใหม่แล้ว (2 เอกสาร · 5 ส่วน)");
    expect(searches).toEqual([]);
    indexReply = () => json({ error: "boom" }, 500);
    await reindex();
    expect(container.textContent).toContain("สร้างดัชนีไม่สำเร็จ ลองกดอีกครั้งในอีกสักครู่");
    expect(searches).toEqual([]);
    await unmount();
  });

  it("gives a replaced search its own 10 s before the wait line", async () => {
    reply = () => new Promise<Response>(() => {}); // the embedder is still loading
    const { container, search, unmount } = await openPanel();
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    try {
      await search("ลาพักร้อน");
      await act(async () => vi.advanceTimersByTimeAsync(9_000));
      await search("ลาป่วย"); // replaces the running search
      await act(async () => vi.advanceTimersByTimeAsync(1_000));
      expect(byTestId(container, "search-wait")).toBeNull();
      await search("ลาป่วย"); // pressing again while it runs neither sends it twice nor restarts the wait
      await act(async () => vi.advanceTimersByTimeAsync(9_000));
      expect(byTestId(container, "search-wait")).not.toBeNull();
      expect(searches).toHaveLength(2);
      await unmount();
    } finally {
      vi.useRealTimers();
    }
  });
});

describe("re-indexing during a search ends on a result from the new index", () => {
  // The server answers each search with the index version it arrived at; each step is one user or server event.
  type Step = "search" | "reindex" | "index-done" | "index-fails" | "searches-land" | "searches-land-newest-first";
  const rows: Array<[string, Step[], { shows: number; searches: number }]> = [
    ["re-index while the first search runs", ["search", "reindex", "index-done", "searches-land"], { shows: 1, searches: 2 }],
    ["same, the old answer lands last", ["search", "reindex", "index-done", "searches-land-newest-first"], { shows: 1, searches: 2 }],
    ["search sent while the re-index runs", ["reindex", "search", "index-done", "searches-land"], { shows: 1, searches: 2 }],
    ["two re-indexes during one search", ["search", "reindex", "index-done", "reindex", "index-done", "searches-land"], { shows: 2, searches: 3 }],
    ["re-index after the result is on screen", ["search", "searches-land", "reindex", "index-done", "searches-land"], { shows: 1, searches: 2 }],
    // Must still pass: no extra search when nothing changed or nothing was asked.
    ["re-index before any search", ["reindex", "index-done"], { shows: -1, searches: 0 }],
    ["search after the re-index finished", ["reindex", "index-done", "search", "searches-land"], { shows: 1, searches: 1 }],
    ["failed re-index during a search", ["search", "reindex", "index-fails", "searches-land"], { shows: 0, searches: 1 }],
  ];

  it.each(rows)("%s", async (_name, steps, want) => {
    let version = 0;
    let searchesPending: Array<() => void> = [];
    let indexPending: Array<(ok: boolean) => void> = [];
    reply = (url) =>
      url.startsWith("/api/v2/ai/rag/index")
        ? new Promise<Response>((resolve) =>
            indexPending.push((ok) => {
              if (ok) version += 1;
              resolve(ok ? json({ indexed_sources: 1, indexed_chunks: 1 }) : json({ error: "boom" }, 500));
            }),
          )
        : ((v) => new Promise<Response>((resolve) => searchesPending.push(() => resolve(found(`ดัชนีรุ่น ${v}`)))))(version);
    const { container, search, reindex, unmount } = await openPanel();
    const land = async (list: Array<() => void>) => {
      for (const r of list) await act(async () => r());
      await settle();
    };
    for (const step of steps) {
      if (step === "search") await search("ลาพักร้อน");
      if (step === "reindex") await reindex();
      if (step === "index-done" || step === "index-fails") {
        const done = indexPending.shift()!;
        await act(async () => done(step === "index-done"));
        await settle();
      }
      if (step === "searches-land" || step === "searches-land-newest-first") {
        const all = searchesPending;
        searchesPending = [];
        await land(step === "searches-land" ? all : [...all].reverse());
      }
    }
    // Anything the refresh sent after the last step lands too.
    await land(searchesPending.splice(0));
    indexPending = [];
    const shown = [...(container.textContent ?? "").matchAll(/ดัชนีรุ่น (\d+)/g)].map((m) => Number(m[1]));
    expect(shown).toEqual(want.shows < 0 ? [] : [want.shows]);
    expect(searches).toHaveLength(want.searches);
    if (steps.includes("index-fails")) expect(container.textContent).toContain("สร้างดัชนีไม่สำเร็จ");
    await unmount();
  });
});
