import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, type ContextType } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import AiChat, { ErpMessageBubble } from "../components/ai/AiChat";
import { AuthContext } from "../components/AuthGate";
import { I18nProvider } from "../lib/i18n";
import { byTestId, FakeDocument, FakeElement, fire, settle, type FakeNode } from "./fakeDom";

let markdownRenders = 0;
vi.mock("../components/ai/MarkdownView", async (importOriginal) => {
  const orig = await importOriginal<typeof import("../components/ai/MarkdownView")>();
  return {
    ...orig,
    MarkdownView: (props: Parameters<typeof orig.MarkdownView>[0]) => {
      markdownRenders += 1;
      return orig.MarkdownView(props);
    },
  };
});

vi.mock("@tanstack/react-router", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@tanstack/react-router")>()),
  Link: ({ children, to }: { children?: unknown; to?: string }) => <a href={to}>{children as never}</a>,
  useNavigate: () => async () => {},
  useSearch: () => ({}),
}));

let createRoot: typeof import("react-dom/client").createRoot;

const propsOf = (el: FakeElement) =>
  (el as unknown as Record<string, Record<string, unknown>>)[Object.keys(el).find((k) => k.startsWith("__reactProps$"))!];

function findAllByTestId(root: FakeNode, id: string, out: FakeElement[] = []): FakeElement[] {
  if (root instanceof FakeElement && root.getAttribute("data-testid") === id) out.push(root);
  for (const child of root.childNodes) findAllByTestId(child, id, out);
  return out;
}

function formOf(input: FakeElement): FakeElement {
  let n: FakeNode | null = input;
  while (n && n.nodeName !== "FORM") n = n.parentNode;
  return n as FakeElement;
}

describe("Item 331 Slice B: zero-lag typing, instant send, and fresh ERP history switching", () => {
  const store = new Map<string, string>();
  let doc: FakeDocument;
  let unmount: (() => Promise<void>) | null = null;

  beforeEach(async () => {
    store.clear();
    markdownRenders = 0;
    doc = new FakeDocument();
    const listeners = new Map<string, Set<(e: Event) => void>>();
    const win = {
      document: doc,
      HTMLIFrameElement: class {},
      location: { hostname: "127.0.0.1" },
      localStorage: {
        getItem: (k: string) => store.get(k) ?? null,
        setItem: (k: string, v: string) => void store.set(k, v),
        removeItem: (k: string) => void store.delete(k),
      },
      sessionStorage: { getItem: () => null, setItem: () => {}, removeItem: () => {} },
      addEventListener: (t: string, fn: (e: Event) => void) => {
        if (!listeners.has(t)) listeners.set(t, new Set());
        listeners.get(t)!.add(fn);
      },
      removeEventListener: (t: string, fn: (e: Event) => void) => listeners.get(t)?.delete(fn),
      dispatchEvent: (e: Event) => {
        listeners.get(e.type)?.forEach((fn) => fn(e));
        return true;
      },
      requestAnimationFrame: (cb: FrameRequestCallback) => setTimeout(() => cb(0), 0),
      cancelAnimationFrame: (id: number) => clearTimeout(id),
      setTimeout,
      clearTimeout,
    };
    doc.defaultView = win;
    Object.assign(FakeElement.prototype, { scrollTo() {}, focus() {} });
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    vi.stubGlobal("window", win);
    vi.stubGlobal("document", doc);
    vi.stubGlobal("localStorage", win.localStorage);
    vi.stubGlobal("requestAnimationFrame", win.requestAnimationFrame);
    vi.stubGlobal("cancelAnimationFrame", win.cancelAnimationFrame);
    vi.stubGlobal("navigator", { userAgent: "vitest", mediaDevices: undefined });
    vi.stubGlobal("HTMLElement", FakeElement);
    vi.stubGlobal("Element", FakeElement);
    vi.stubGlobal("ShadowRoot", class {});
    ({ createRoot } = await import("react-dom/client"));
  });

  afterEach(async () => {
    if (unmount) await unmount();
    unmount = null;
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  const json = (body: unknown, status = 200) =>
    new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

  async function mountChat(
    fetchImpl: (url: string, init?: RequestInit) => Promise<Response>,
    client = new QueryClient(),
  ) {
    vi.stubGlobal("fetch", vi.fn((input: string | URL, init?: RequestInit) => fetchImpl(String(input), init)));
    const auth = {
      status: "authenticated",
      ready: true,
      session: { authenticated: true, role: "owner", permissions: ["kb:ask", "assistant:access"] },
      signOut: async () => {},
      landing: false,
      clearLanding: () => {},
    };
    const container = doc.body.appendChild(doc.createElement("div"));
    const root = createRoot(container as unknown as HTMLElement);
    await act(async () =>
      root.render(
        <QueryClientProvider client={client}>
          <AuthContext.Provider value={auth as unknown as ContextType<typeof AuthContext>}>
            <I18nProvider>
              <AiChat variant="page" />
            </I18nProvider>
          </AuthContext.Provider>
        </QueryClientProvider>,
      ),
    );
    await settle();
    unmount = () => act(async () => root.unmount());
    return {
      container,
      client,
      calls: () => (fetch as unknown as ReturnType<typeof vi.fn>).mock.calls.map((c) => `${c[1]?.method ?? "GET"} ${String(c[0])}`),
    };
  }

  it("restores a failed prompt once, clearing the pending record and local turn", async () => {
    const key = "obserp:pending-chat:default:c";
    store.set("obserp.ai.erp_conversation_id", "c");
    store.set(key, JSON.stringify({ scope: "", source: "erp", turn: "u", question: "ถามอีกครั้ง", answer: "", previous: 0, failed: true, voice: false }));
    const { container } = await mountChat(async url => url.endsWith("?id=c") ? json({ item: { id: "c", messages: [] } }) : json([]));
    const banner = byTestId(container, "chat-save-status")!;
    const button = banner.childNodes.find(node => node.nodeName === "BUTTON") as FakeElement;
    await fire(button, "onClick");
    expect(!!byTestId(container, "chat-save-status")).toBe(false);
    expect(byTestId(container, "kb-messages")?.textContent).not.toContain("ถามอีกครั้ง");
    expect(store.has(key)).toBe(false);
    expect(propsOf(byTestId(container, "kb-input")!).value).toBe("ถามอีกครั้ง");
  });

  it("typing 20 characters into kb-input causes 0 additional ErpMessageBubble or MarkdownView renders", async () => {
    store.set("obserp.ai.erp_conversation_id", "erp-1");
    const erpConv = {
      id: "erp-1",
      title: "สรุปยอดขาย",
      updated_at: "2026-12-14T10:00:00Z",
      messages: [
        { role: "user", content: "ขอดูยอดขายเดือนนี้" },
        { role: "assistant", content: "ยอดขายรวมเดือนนี้คือ **125,000 บาท**" },
        { role: "user", content: "เทียบกับเดือนก่อน" },
        { role: "assistant", content: "เพิ่มขึ้น **12%** จากเดือนก่อน" },
      ],
    };

    const bubbleSpy = vi.spyOn(ErpMessageBubble as unknown as { type: (...args: unknown[]) => unknown }, "type");

    const { container } = await mountChat(async (url) => {
      if (url === "/api/v2/ai/chat/warm") return json({ ok: true });
      if (url === "/api/v2/ai/kb/suggestions") return json([]);
      if (url === "/api/v2/ai/queue") return json({ place: 0, seated: false, full: false });
      if (url.startsWith("/api/v2/ai/kb/conversations")) return json([]);
      if (url.startsWith("/api/v2/ai/conversations?id=")) return json({ item: erpConv });
      if (url.startsWith("/api/v2/ai/conversations")) return json({ items: [{ id: erpConv.id, title: erpConv.title, updated_at: erpConv.updated_at, messages: erpConv.messages }] });
      return json({ error: "not_found" }, 404);
    });

    expect(byTestId(container, "kb-messages")?.textContent).toContain("125,000 บาท");

    const bubblesBefore = bubbleSpy.mock.calls.length;
    const markdownBefore = markdownRenders;

    const input = byTestId(container, "kb-input")!;
    let typed = "";
    for (let i = 1; i <= 20; i++) {
      typed += String.fromCharCode(96 + ((i - 1) % 26) + 1);
      await fire(input, "onChange", { target: { value: typed } });
    }

    expect(propsOf(byTestId(container, "kb-input")!).value).toBe(typed);
    expect(bubbleSpy.mock.calls.length - bubblesBefore).toBe(0);
    expect(markdownRenders - markdownBefore).toBe(0);
  });

  it("sending a message displays the user bubble and clears the input immediately before askRoute or createAIConversation resolves", async () => {
    let resolveRoute: ((r: Response) => void) | null = null;
    let resolveCreate: ((r: Response) => void) | null = null;

    const { container } = await mountChat(async (url, init) => {
      const method = init?.method ?? "GET";
      if (url === "/api/v2/ai/chat/warm") return json({ ok: true });
      if (url === "/api/v2/ai/kb/suggestions") return json([]);
      if (url === "/api/v2/ai/queue") return json({ place: 0, seated: false, full: false });
      if (url.startsWith("/api/v2/ai/kb/conversations")) return json([]);
      if (url.startsWith("/api/v2/ai/conversations") && method === "GET") return json({ items: [] });
      if (url === "/api/v2/ai/route" && method === "POST") {
        return await new Promise<Response>((resolve) => {
          resolveRoute = resolve;
        });
      }
      if (url === "/api/v2/ai/conversations" && method === "POST") {
        return await new Promise<Response>((resolve) => {
          resolveCreate = resolve;
        });
      }
      if (url === "/api/v2/ai/chat" && method === "POST") {
        const body = [
          { type: "token", delta: "คำตอบจาก ERP" },
          { type: "done", conversation_id: "erp-fast", saved: true },
        ]
          .map((e) => `${JSON.stringify(e)}\n`)
          .join("");
        return new Response(body, { status: 200, headers: { "Content-Type": "application/x-ndjson" } });
      }
      return json({ error: "not_found" }, 404);
    });

    const input = byTestId(container, "kb-input")!;
    await fire(input, "onChange", { target: { value: "คำถามด่วนมาก" } });
    await act(async () => void (propsOf(formOf(input)).onSubmit as (e: unknown) => void)({ preventDefault() {} }));

    // Before askRoute resolves, user's bubble is already visible and input is already cleared!
    expect(byTestId(container, "kb-messages")?.textContent).toContain("คำถามด่วนมาก");
    expect(propsOf(byTestId(container, "kb-input")!).value).toBe("");

    // Release askRoute -> routes to ERP, still held at createAIConversation.
    await act(async () => resolveRoute?.(json({ route: "erp" })));
    await settle();
    // User bubble must NOT be duplicated while createAIConversation is still pending.
    expect(findAllByTestId(container, "erp-msg-user")).toHaveLength(1);
    expect(findAllByTestId(container, "kb-msg-user")).toHaveLength(0);

    await act(async () => resolveCreate?.(json({ item: { id: "erp-fast", title: "คำถามด่วนมาก", updated_at: "2026-12-14T10:05:00Z", messages: [] } })));
    await settle();
    expect(byTestId(container, "kb-messages")?.textContent).toContain("คำตอบจาก ERP");
    expect(findAllByTestId(container, "erp-msg-user")).toHaveLength(1);
  });

  it("switching to แชทใหม่ and back to an ERP history item with summary-only sidebar fetches ?id=<id> and shows all messages", async () => {
    const summaryOnlyList = [
      { id: "erp-old", title: "ตรวจยอดค้างชำระ", updated_at: "2026-12-14T09:00:00Z", revision: 3 },
    ];
    const fullConv = {
      id: "erp-old",
      title: "ตรวจยอดค้างชำระ",
      updated_at: "2026-12-14T09:00:00Z",
      revision: 3,
      messages: [
        { role: "user", content: "ขอดูบิลค้างชำระ" },
        { role: "assistant", content: "มีบิลค้างชำระ 4 รายการ รวม 88,000 บาท" },
        { role: "user", content: "ใครค้างเยอะสุด" },
        { role: "assistant", content: "บริษัท สยามเทค จำกัด ค้าง 50,000 บาท" },
      ],
    };

    const { container, calls } = await mountChat(async (url, init) => {
      const method = init?.method ?? "GET";
      if (url === "/api/v2/ai/chat/warm") return json({ ok: true });
      if (url === "/api/v2/ai/kb/suggestions") return json([]);
      if (url === "/api/v2/ai/queue") return json({ place: 0, seated: false, full: false });
      if (url.startsWith("/api/v2/ai/kb/conversations")) return json([]);
      if (url === "/api/v2/ai/conversations?summary=1" && method === "GET") return json({ items: summaryOnlyList });
      if (url === "/api/v2/ai/conversations?id=erp-old" && method === "GET") return json({ item: fullConv });
      // Legacy endpoint fallback without messages to simulate stale summary list
      if (url === "/api/v2/ai/conversations" && method === "GET") return json({ items: summaryOnlyList });
      return json({ error: "not_found" }, 404);
    });

    // Sidebar must list the summary-only ERP conversation (no messages field in summary!).
    const items = findAllByTestId(container, "ai-history-item");
    expect(items.some((n) => n.textContent?.includes("ตรวจยอดค้างชำระ"))).toBe(true);
    expect(calls()).toContain("GET /api/v2/ai/conversations?summary=1");

    // Click แชทใหม่ then click back on erp-old.
    await act(async () => void (propsOf(byTestId(container, "kb-new-chat")!).onClick as () => void)());
    await settle();

    const erpItem = findAllByTestId(container, "ai-history-item").find((n) => n.textContent?.includes("ตรวจยอดค้างชำระ"))!;
    await act(async () => void (propsOf(erpItem).onClick as () => void)());
    await settle();

    expect(calls()).toContain("GET /api/v2/ai/conversations?id=erp-old");
    const msgText = byTestId(container, "kb-messages")?.textContent ?? "";
    expect(msgText).toContain("ขอดูบิลค้างชำระ");
    expect(msgText).toContain("บริษัท สยามเทค จำกัด ค้าง 50,000 บาท");
  });

  it("rapidly switching from slow chat A to fast chat B displays B and ignores late response from A", async () => {
    let resolveA: ((r: Response) => void) | null = null;
    const summaryList = [
      { id: "erp-a", title: "แชท A (ช้า)", updated_at: "2026-12-14T10:00:00Z", revision: 1 },
      { id: "erp-b", title: "แชท B (เร็ว)", updated_at: "2026-12-14T09:50:00Z", revision: 1 },
    ];
    const convA = {
      id: "erp-a",
      title: "แชท A (ช้า)",
      updated_at: "2026-12-14T10:00:00Z",
      messages: [
        { role: "user", content: "คำถาม A" },
        { role: "assistant", content: "คำตอบจากแชท A ที่มาช้า" },
      ],
    };
    const convB = {
      id: "erp-b",
      title: "แชท B (เร็ว)",
      updated_at: "2026-12-14T09:50:00Z",
      messages: [
        { role: "user", content: "คำถาม B" },
        { role: "assistant", content: "คำตอบจากแชท B ที่มาเร็ว" },
      ],
    };

    const { container } = await mountChat(async (url) => {
      if (url === "/api/v2/ai/chat/warm") return json({ ok: true });
      if (url === "/api/v2/ai/kb/suggestions") return json([]);
      if (url === "/api/v2/ai/queue") return json({ place: 0, seated: false, full: false });
      if (url.startsWith("/api/v2/ai/kb/conversations")) return json([]);
      if (url === "/api/v2/ai/conversations?summary=1") return json({ items: summaryList });
      if (url === "/api/v2/ai/conversations?id=erp-a") {
        return await new Promise<Response>((resolve) => {
          resolveA = resolve;
        });
      }
      if (url === "/api/v2/ai/conversations?id=erp-b") return json({ item: convB });
      if (url === "/api/v2/ai/conversations") return json({ items: summaryList });
      return json({ error: "not_found" }, 404);
    });

    const itemA = findAllByTestId(container, "ai-history-item").find((n) => n.textContent?.includes("แชท A"))!;
    const itemB = findAllByTestId(container, "ai-history-item").find((n) => n.textContent?.includes("แชท B"))!;

    // Click A (slow), then immediately click B (fast) before A resolves.
    await act(async () => void (propsOf(itemA).onClick as () => void)());
    await act(async () => void (propsOf(itemB).onClick as () => void)());
    await settle();

    expect(byTestId(container, "kb-messages")?.textContent).toContain("คำตอบจากแชท B ที่มาเร็ว");

    // Late A resolves now — must be completely ignored!
    await act(async () => resolveA?.(json({ item: convA })));
    await settle();

    const text = byTestId(container, "kb-messages")?.textContent ?? "";
    expect(text).toContain("คำตอบจากแชท B ที่มาเร็ว");
    expect(text).not.toContain("คำตอบจากแชท A ที่มาช้า");
  });

  it("handles SSE conversation event and preserves newly sent ERP thread across แชทใหม่ -> switch back", async () => {
    const serverMessages: Array<{ role: "user" | "assistant"; content: string }> = [];
    const { container, calls } = await mountChat(async (url, init) => {
      const method = init?.method ?? "GET";
      if (url === "/api/v2/ai/chat/warm") return json({ ok: true });
      if (url === "/api/v2/ai/kb/suggestions") return json([]);
      if (url === "/api/v2/ai/queue") return json({ place: 0, seated: false, full: false });
      if (url.startsWith("/api/v2/ai/kb/conversations")) return json([]);
      if (url === "/api/v2/ai/conversations?summary=1" && method === "GET") {
        return json({
          items: serverMessages.length
            ? [{ id: "erp-sse", title: "สรุปยอดขายจาก SSE", updated_at: "2026-12-14T11:00:00Z", revision: 1 }]
            : [],
        });
      }
      if (url === "/api/v2/ai/conversations?id=erp-sse" && method === "GET") {
        return json({
          item: { id: "erp-sse", title: "สรุปยอดขายจาก SSE", updated_at: "2026-12-14T11:00:00Z", messages: serverMessages },
        });
      }
      if (url === "/api/v2/ai/conversations" && method === "POST") {
        return json({ error: "fallback_to_sse" }, 500);
      }
      if (url === "/api/v2/ai/route" && method === "POST") return json({ route: "erp" });
      if (url === "/api/v2/ai/chat" && method === "POST") {
        serverMessages.push({ role: "user", content: "ขอสรุปยอดขายวันนี้" }, { role: "assistant", content: "ยอดขายวันนี้ 42,000 บาท" });
        const body = [
          { type: "conversation", conversation_id: "erp-sse", title: "สรุปยอดขายจาก SSE" },
          { type: "token", delta: "ยอดขายวันนี้ 42,000 บาท" },
          { type: "done", conversation_id: "erp-sse", saved: true },
        ]
          .map((e) => `${JSON.stringify(e)}\n`)
          .join("");
        return new Response(body, { status: 200, headers: { "Content-Type": "application/x-ndjson" } });
      }
      return json({ error: "not_found" }, 404);
    });

    const input = byTestId(container, "kb-input")!;
    await fire(input, "onChange", { target: { value: "ขอสรุปยอดขายวันนี้" } });
    await act(async () => void (propsOf(formOf(input)).onSubmit as (e: unknown) => void)({ preventDefault() {} }));
    await settle();

    expect(store.get("obserp.ai.erp_conversation_id")).toBe("erp-sse");
    expect(findAllByTestId(container, "ai-history-item").some((n) => n.textContent?.includes("สรุปยอดขายจาก SSE"))).toBe(true);

    // Switch to แชทใหม่ then click back on erp-sse -> all messages remain intact!
    await act(async () => void (propsOf(byTestId(container, "kb-new-chat")!).onClick as () => void)());
    await settle();
    expect(byTestId(container, "kb-empty")).toBeDefined();

    const item = findAllByTestId(container, "ai-history-item").find((n) => n.textContent?.includes("สรุปยอดขายจาก SSE"))!;
    await act(async () => void (propsOf(item).onClick as () => void)());
    await settle();

    expect(calls()).toContain("GET /api/v2/ai/conversations?id=erp-sse");
    expect(byTestId(container, "kb-messages")?.textContent).toContain("ขอสรุปยอดขายวันนี้");
    expect(byTestId(container, "kb-messages")?.textContent).toContain("ยอดขายวันนี้ 42,000 บาท");
  });
});
