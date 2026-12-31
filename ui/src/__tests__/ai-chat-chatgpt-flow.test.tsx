import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, type ContextType } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import AiChat, { ErpMessageBubble, KbMessageBubble } from "../components/ai/AiChat";
import { resetChatStreamStore } from "../components/ai/chatStreamStore";
import { AuthContext } from "../components/AuthGate";
import { I18nProvider } from "../lib/i18n";
import { byTestId, FakeDocument, FakeElement, fire, settle, type FakeNode } from "./fakeDom";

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

function controlledStream(contentType: string) {
  const encoder = new TextEncoder();
  let ctrl!: ReadableStreamDefaultController<Uint8Array>;
  const stream = new ReadableStream<Uint8Array>({
    start(c) {
      ctrl = c;
    },
  });
  const response = new Response(stream, { status: 200, headers: { "Content-Type": contentType } });
  return {
    response,
    push: (chunk: string) => ctrl.enqueue(encoder.encode(chunk)),
    close: () => ctrl.close(),
  };
}

describe("Item 332 Slice B: ChatGPT-style zero-blank streaming, multi-thread background chat, and Fork UI", () => {
  const store = new Map<string, string>();
  let doc: FakeDocument;
  let unmount: (() => Promise<void>) | null = null;

  beforeEach(async () => {
    resetChatStreamStore();
    store.clear();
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
      matchMedia: () => ({ matches: true, addEventListener() {}, removeEventListener() {} }),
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
    resetChatStreamStore();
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
    return { container, client };
  }

  async function sendQuestion(container: FakeNode, text: string) {
    const input = byTestId(container, "kb-input")!;
    await fire(input, "onChange", { target: { value: text } });
    await act(async () => void (propsOf(formOf(input)).onSubmit as (e: unknown) => void)({ preventDefault() {} }));
  }

  it("zero blank screen: renders an immediate assistant status/typing bubble at t=0ms before /api/v2/ai/route resolves", async () => {
    let resolveRoute: ((r: Response) => void) | null = null;
    const kbStream = controlledStream("text/event-stream");

    const { container } = await mountChat(async (url, init) => {
      const method = init?.method ?? "GET";
      if (url === "/api/v2/ai/chat/warm") return json({ ok: true });
      if (url === "/api/v2/ai/kb/suggestions") return json([]);
      if (url === "/api/v2/ai/queue") return json({ place: 0, seated: false, full: false });
      if (url.startsWith("/api/v2/ai/kb/conversations")) return json([]);
      if (url.startsWith("/api/v2/ai/conversations")) return json({ items: [] });
      if (url === "/api/v2/ai/route" && method === "POST") {
        return await new Promise<Response>((resolve) => {
          resolveRoute = resolve;
        });
      }
      if (url.startsWith("/api/v2/ai/kb/ask") && method === "POST") {
        return kbStream.response;
      }
      return json({ error: "not_found" }, 404);
    });

    await sendQuestion(container, "คำถามทดสอบไร้หน้าว่าง");

    expect(byTestId(container, "kb-messages")?.textContent).toContain("คำถามทดสอบไร้หน้าว่าง");
    expect(byTestId(container, "ai-stage-status")).not.toBeNull();
    expect(byTestId(container, "ai-stage-status")?.textContent).toMatch(/กำลัง/);

    await act(async () => resolveRoute?.(json({ route: "kb" })));
    await settle();
    await act(async () => {
      kbStream.push(`data: ${JSON.stringify({ type: "conversation", conversation_id: "kb-zero-1" })}\n\n`);
      kbStream.push(`data: ${JSON.stringify({ type: "token", delta: "คำตอบแบบสตรีม " })}\n\n`);
    });
    await settle();
    expect(byTestId(container, "kb-messages")?.textContent).toContain("คำตอบแบบสตรีม");

    await act(async () => {
      kbStream.push(
        `data: ${JSON.stringify({
          type: "done",
          conversation_id: "kb-zero-1",
          message_id: "m-zero-1",
          answer: "คำตอบแบบสตรีม ครบถ้วน",
          refused: false,
          citations: [],
          suggest_ticket: false,
        })}\n\n`,
      );
      kbStream.close();
    });
    await settle();
    expect(byTestId(container, "kb-messages")?.textContent).toContain("คำตอบแบบสตรีม ครบถ้วน");
  });

  it("background multi-thread New Chat: keeps Chat A streaming without aborting, runs Chat B concurrently, shows live dot in sidebar, re-attaches live, and scopes Stop to Chat B", async () => {
    const streamA = controlledStream("text/event-stream");
    const streamB = controlledStream("text/event-stream");
    let signalA: AbortSignal | null | undefined;
    let signalB: AbortSignal | null | undefined;

    const { container } = await mountChat(async (url, init) => {
      const method = init?.method ?? "GET";
      if (url === "/api/v2/ai/chat/warm") return json({ ok: true });
      if (url === "/api/v2/ai/kb/suggestions") return json([]);
      if (url === "/api/v2/ai/queue") return json({ place: 0, seated: false, full: false });
      if (url.startsWith("/api/v2/ai/kb/conversations")) return json([]);
      if (url.startsWith("/api/v2/ai/conversations")) return json({ items: [] });
      if (url === "/api/v2/ai/route" && method === "POST") return json({ route: "kb" });
      if (url.startsWith("/api/v2/ai/kb/ask") && method === "POST") {
        const { question } = JSON.parse(String(init?.body ?? "{}")) as { question: string };
        if (question === "งาน A") {
          signalA = init?.signal;
          return streamA.response;
        }
        signalB = init?.signal;
        return streamB.response;
      }
      return json({ error: "not_found" }, 404);
    });

    await sendQuestion(container, "งาน A");
    await settle();
    await act(async () => {
      streamA.push(`data: ${JSON.stringify({ type: "conversation", conversation_id: "kb-a", title: "งาน A" })}\n\n`);
      streamA.push(`data: ${JSON.stringify({ type: "token", delta: "A-1 " })}\n\n`);
    });
    await settle();
    expect(byTestId(container, "kb-messages")?.textContent).toContain("A-1");

    await act(async () => void (propsOf(byTestId(container, "kb-new-chat")!).onClick as () => void)());
    await settle();
    expect(signalA?.aborted).toBe(false);
    expect(byTestId(container, "kb-empty")).not.toBeNull();

    const sidebar = byTestId(container, "ai-history-sidebar")!;
    expect(byTestId(sidebar, "chat-history-streaming-dot")).not.toBeNull();
    expect(sidebar.textContent).toContain("งาน A");

    await sendQuestion(container, "งาน B");
    await settle();
    await act(async () => {
      streamB.push(`data: ${JSON.stringify({ type: "conversation", conversation_id: "kb-b", title: "งาน B" })}\n\n`);
      streamB.push(`data: ${JSON.stringify({ type: "token", delta: "B-1 " })}\n\n`);
      streamA.push(`data: ${JSON.stringify({ type: "token", delta: "A-2-bg " })}\n\n`);
    });
    await settle();

    expect(byTestId(container, "kb-messages")?.textContent).toContain("B-1");
    expect(byTestId(container, "kb-messages")?.textContent).not.toContain("A-2-bg");

    await act(async () => void (propsOf(byTestId(container, "ai-stop")!).onClick as () => void)());
    await settle();
    expect(signalB?.aborted).toBe(true);
    expect(signalA?.aborted).toBe(false);

    const itemA = findAllByTestId(container, "ai-history-item").find((n) => n.textContent?.includes("งาน A"))!;
    await act(async () => void (propsOf(itemA).onClick as () => void)());
    await settle();

    expect(byTestId(container, "kb-messages")?.textContent).toContain("A-1 A-2-bg");

    await act(async () => {
      streamA.push(`data: ${JSON.stringify({ type: "token", delta: "A-3-live" })}\n\n`);
      streamA.push(
        `data: ${JSON.stringify({
          type: "done",
          conversation_id: "kb-a",
          message_id: "m-a-final",
          answer: "A-1 A-2-bg A-3-live",
          refused: false,
          citations: [],
          suggest_ticket: false,
        })}\n\n`,
      );
      streamA.close();
    });
    await settle();
    expect(byTestId(container, "kb-messages")?.textContent).toContain("A-1 A-2-bg A-3-live");
    expect(byTestId(sidebar, "chat-history-streaming-dot")).toBeNull();
  });

  it.each(["text", "readable files", "missing files", "new chat"])("Fork (แยกแชท) through message #1 · %s", async (scenario) => {
    let release!: () => void;
    const wait = new Promise<void>(resolve => { release = resolve; });
    let checked = false;
    store.set("obserp.ai.erp_conversation_id", "erp-orig");
    const origConv = {
      id: "erp-orig",
      title: "คุยเรื่องยอดขาย",
      updated_at: "2026-12-14T09:00:00Z",
      messages: [
        { role: "user", content: "ถามรอบ 1", ...(scenario === "text" ? {} : {
          attachments: [{id: "file1", sha256: "a".repeat(64), scan_status: "clean", content_type: "image/jpeg", size_bytes: 200, filename: "doc.jpg"}],
        }) },
        { role: "assistant", content: "ตอบรอบ 1" },
        { role: "user", content: "ถามรอบ 2" },
        { role: "assistant", content: "ตอบรอบ 2" },
      ],
    };
    const forkedConv = {
      id: "erp-fork-1",
      source: "erp",
      title: "คุยเรื่องยอดขาย (แยกแชท)",
      updated_at: "2026-12-14T10:00:00Z",
      messages: [
        { role: "user", content: "ถามรอบ 1" },
        { role: "assistant", content: "ตอบรอบ 1" },
      ],
    };
    let forkPayload: Record<string, unknown> | null = null;
    const erpSummaryList = [{ id: origConv.id, title: origConv.title, updated_at: origConv.updated_at }];

    const { container } = await mountChat(async (url, init) => {
      const method = init?.method ?? "GET";
      if (url === "/api/v2/ai/chat/warm") return json({ ok: true });
      if (url === "/api/v2/ai/kb/suggestions") return json([]);
      if (url === "/api/v2/ai/queue") return json({ place: 0, seated: false, full: false });
      if (url.startsWith("/api/v2/ai/kb/conversations")) return json([]);
      if (url === "/api/v2/ai/conversations?summary=1" && method === "GET") {
        return json({ items: erpSummaryList });
      }
      if (url === "/api/v2/ai/conversations?id=erp-orig" && method === "GET") return json({ item: origConv });
      if (url === "/api/v2/ai/conversations?id=erp-fork-1" && method === "GET") {
        checked = true;
        if (scenario === "missing files") return json({error: "forbidden"}, 403);
        return json({ item: { ...forkedConv, messages: origConv.messages.slice(0, 2) } });
      }
      if (url === "/api/v2/ai/conversations/fork" && method === "POST") {
        forkPayload = JSON.parse(String(init?.body ?? "{}")) as Record<string, unknown>;
        erpSummaryList.unshift({ id: forkedConv.id, title: forkedConv.title, updated_at: forkedConv.updated_at });
        if (scenario === "new chat") await wait;
        return json(forkedConv);
      }
      return json({ error: "not_found" }, 404);
    });

    const forkBtns = findAllByTestId(container, "ai-fork-turn");
    expect(forkBtns.length).toBeGreaterThanOrEqual(2);

    await act(async () => void (propsOf(forkBtns[0]).onClick as () => void)());
    await settle();

    expect(forkPayload).toEqual({
      source: "erp",
      conversation_id: "erp-orig",
      through_index: 1,
    });

    if (scenario === "new chat") {
      await act(async () => void window.dispatchEvent(new CustomEvent("obserp:ai-new-chat")));
      await act(async () => release());
      await settle();
      expect(store.get("obserp.ai.erp_conversation_id")).not.toBe("erp-fork-1");
    }
    const msgText = byTestId(container, "kb-messages")?.textContent ?? "";
    if (scenario === "missing files" || scenario === "readable files") expect(checked).toBe(true);
    if (scenario === "missing files" || scenario === "new chat") {
      expect(msgText).not.toContain("ตอบรอบ 1");
      return;
    }
    expect(msgText).toContain("ตอบรอบ 1");
    expect(msgText).not.toContain("ตอบรอบ 2");
    expect(store.get("obserp.ai.erp_conversation_id")).toBe("erp-fork-1");

    const items = findAllByTestId(container, "ai-history-item").map((n) => n.textContent ?? "");
    expect(items.some((t) => t.includes("คุยเรื่องยอดขาย (แยกแชท)"))).toBe(true);
    expect(items.some((t) => t.includes("คุยเรื่องยอดขาย"))).toBe(true);
  });

  it("zero typing lag preserved: typing 20 chars in AiComposer triggers 0 ErpMessageBubble or KbMessageBubble re-renders", async () => {
    store.set("obserp.kb.conversation_id", "kb-memo-1");
    const kbMsgs = [
      { id: "m1", role: "user", content: "ลาพักร้อนกี่วัน" },
      { id: "m2", role: "assistant", content: "10 วันทำงานต่อปี" },
    ];
    const kbSpy = vi.spyOn(KbMessageBubble as unknown as { type: (...args: unknown[]) => unknown }, "type");
    const erpSpy = vi.spyOn(ErpMessageBubble as unknown as { type: (...args: unknown[]) => unknown }, "type");

    const { container } = await mountChat(async (url) => {
      if (url === "/api/v2/ai/chat/warm") return json({ ok: true });
      if (url === "/api/v2/ai/kb/suggestions") return json([]);
      if (url === "/api/v2/ai/queue") return json({ place: 0, seated: false, full: false });
      if (url.startsWith("/api/v2/ai/kb/conversations/kb-memo-1")) return json({ messages: kbMsgs });
      if (url.startsWith("/api/v2/ai/kb/conversations")) return json([{ conversation_id: "kb-memo-1", title: "ลาพักร้อนกี่วัน", updated_at: "2026-12-14T10:00:00Z" }]);
      if (url.startsWith("/api/v2/ai/conversations")) return json({ items: [] });
      return json({ error: "not_found" }, 404);
    });

    const kbBefore = kbSpy.mock.calls.length;
    const erpBefore = erpSpy.mock.calls.length;
    const input = byTestId(container, "kb-input")!;
    let typed = "";
    for (let i = 1; i <= 20; i++) {
      typed += String.fromCharCode(96 + i);
      await fire(input, "onChange", { target: { value: typed } });
    }
    expect(kbSpy.mock.calls.length - kbBefore).toBe(0);
    expect(erpSpy.mock.calls.length - erpBefore).toBe(0);
  });

  it("Slice 332-C event bridge: obserp:ai-streams-changed emits activeKeys, obserp:ai-new-chat detaches without aborting, and obserp:ai-open-chat re-attaches live", async () => {
    const streamA = controlledStream("text/event-stream");
    let signalA: AbortSignal | null | undefined;
    const streamEvents: Array<{ activeKeys: string[]; pending: Array<{ key: string; title: string }> }> = [];
    const onStreams = (ev: Event) => {
      streamEvents.push((ev as CustomEvent<{ activeKeys: string[]; pending: Array<{ key: string; title: string }> }>).detail);
    };
    window.addEventListener("obserp:ai-streams-changed", onStreams);

    try {
      const { container } = await mountChat(async (url, init) => {
        const method = init?.method ?? "GET";
        if (url === "/api/v2/ai/chat/warm") return json({ ok: true });
        if (url === "/api/v2/ai/kb/suggestions") return json([]);
        if (url === "/api/v2/ai/queue") return json({ place: 0, seated: false, full: false });
        if (url.startsWith("/api/v2/ai/kb/conversations")) return json([]);
        if (url.startsWith("/api/v2/ai/conversations")) return json({ items: [] });
        if (url === "/api/v2/ai/route" && method === "POST") return json({ route: "kb" });
        if (url.startsWith("/api/v2/ai/kb/ask") && method === "POST") {
          signalA = init?.signal;
          return streamA.response;
        }
        return json({ error: "not_found" }, 404);
      });

      await sendQuestion(container, "เชื่อมแถบข้าง 2D");
      await settle();
      await act(async () => {
        streamA.push(`data: ${JSON.stringify({ type: "conversation", conversation_id: "kb-bridge-1", title: "เชื่อมแถบข้าง 2D" })}\n\n`);
        streamA.push(`data: ${JSON.stringify({ type: "token", delta: "กำลังสตรีม " })}\n\n`);
      });
      await settle();

      expect(streamEvents.some((e) => e.activeKeys.includes("kb:kb-bridge-1"))).toBe(true);

      // Dispatch obserp:ai-new-chat -> switches to empty chat without aborting streamA.
      await act(async () => void window.dispatchEvent(new CustomEvent("obserp:ai-new-chat")));
      await settle();
      expect(signalA?.aborted).toBe(false);
      expect(byTestId(container, "kb-empty")).not.toBeNull();

      // Feed background token while detached, then dispatch obserp:ai-open-chat -> re-attaches live!
      await act(async () => {
        streamA.push(`data: ${JSON.stringify({ type: "token", delta: "ต่อเนื่อง" })}\n\n`);
      });
      await settle();
      await act(async () =>
        void window.dispatchEvent(
          new CustomEvent("obserp:ai-open-chat", { detail: { id: "kb-bridge-1", source: "kb" } }),
        ),
      );
      await settle();
      expect(byTestId(container, "kb-messages")?.textContent).toContain("กำลังสตรีม ต่อเนื่อง");

      await act(async () => {
        streamA.push(
          `data: ${JSON.stringify({
            type: "done",
            conversation_id: "kb-bridge-1",
            message_id: "m-bridge-1",
            answer: "กำลังสตรีม ต่อเนื่อง",
            refused: false,
            citations: [],
            suggest_ticket: false,
          })}\n\n`,
        );
        streamA.close();
      });
      await settle();
      expect(streamEvents.at(-1)?.activeKeys).toEqual([]);
    } finally {
      window.removeEventListener("obserp:ai-streams-changed", onStreams);
    }
  });
});
