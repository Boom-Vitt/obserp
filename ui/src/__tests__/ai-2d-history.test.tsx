import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { readFileSync } from "node:fs";
import { act, type ContextType } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import AiChat from "../components/ai/AiChat";
import { AuthContext } from "../components/AuthGate";
import { UNAUTHORIZED_EVENT } from "../lib/api";
import { I18nProvider } from "../lib/i18n";
import { rewindKbConversation, sendKbFeedback } from "../lib/kbAssistant";
import { byTestId, FakeDocument, FakeElement, fire, settle, type FakeNode } from "./fakeDom";

let createRoot: typeof import("react-dom/client").createRoot;

vi.mock("@tanstack/react-router", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@tanstack/react-router")>()),
  Link: ({ children, to }: { children?: unknown; to?: string }) => <a href={to}>{children as never}</a>,
  useNavigate: () => async () => {},
  useSearch: () => ({}),
}));

const propsOf = (el: FakeElement) =>
  (el as unknown as Record<string, Record<string, unknown>>)[Object.keys(el).find((k) => k.startsWith("__reactProps$"))!];

function findAllByTestId(root: FakeNode, id: string, out: FakeElement[] = []): FakeElement[] {
  if (root instanceof FakeElement && root.getAttribute("data-testid") === id) out.push(root);
  for (const child of root.childNodes) findAllByTestId(child, id, out);
  return out;
}

describe("2D Ask AI interactivity, chat history and auth cleanup (item 314)", () => {
  const store = new Map<string, string>();
  let doc: FakeDocument;
  let unmount: (() => Promise<void>) | null = null;
  let holdRoute = false;
  let releaseRoute: (() => void) | null = null;

  beforeEach(async () => {
    store.clear();
    holdRoute = false;
    releaseRoute = null;
    doc = new FakeDocument();
    const listeners = new Map<string, Set<(e: Event) => void>>();
    const win = {
      document: doc,
      HTMLIFrameElement: class {},
      location: { hostname: "127.0.0.1" },
      localStorage: {
        getItem: (k: string) => store.get(k) ?? null,
        setItem: (k: string, v: string) => {
          store.set(k, v);
        },
        removeItem: (k: string) => {
          store.delete(k);
        },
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

  async function mountPage(variant: "page" | "panel" = "page", client = new QueryClient(), wait = true) {
    const kbThreads: Record<string, { title: string; updated_at: string; messages: Array<Record<string, unknown>> }> = {
      "kb-1": {
        title: "นโยบายวันลาพักร้อน",
        updated_at: "2026-12-13T10:00:00Z",
        messages: [
          { id: "m1-q", role: "user", content: "พนักงานมีสิทธิลาพักร้อนกี่วันต่อปี" },
          { id: "m1-a", role: "assistant", content: "ลาพักร้อนได้ 10 วันทำงานต่อปี", citations: [] },
        ],
      },
      "kb-2": {
        title: "การเบิกค่าเดินทาง",
        updated_at: "2026-12-13T11:00:00Z",
        messages: [
          { id: "m2-q", role: "user", content: "เบิกค่าเดินทางอย่างไร" },
          { id: "m2-a", role: "assistant", content: "ยื่นใบเบิกภายใน 7 วันหลังเดินทาง", citations: [] },
        ],
      },
    };
    const erpThreads = [
      {
        id: "erp-1",
        title: "ยอดบิลค้างชำระเดือนนี้",
        updated_at: "2026-12-13T09:00:00Z",
        messages: [
          { role: "user", content: "ดูยอดบิลค้างชำระ" },
          { role: "assistant", content: "มีบิลค้างชำระ 2 ใบ" },
        ],
      },
    ];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: string | URL, init?: RequestInit) => {
        const url = String(input);
        const method = init?.method ?? "GET";
        if (url === "/api/v2/ai/chat/warm") return json({ ok: true });
        if (url === "/api/v2/ai/kb/suggestions") return json([]);
        if (url === "/api/v2/ai/queue") return json({ place: 0, seated: false, full: false });
        if (url.startsWith("/api/v2/ai/kb/conversations?")) {
          const list = Object.entries(kbThreads)
            .map(([id, t]) => ({ conversation_id: id, title: t.title, updated_at: t.updated_at }))
            .sort((a, b) => b.updated_at.localeCompare(a.updated_at));
          const lim = Number(new URL(url, "http://127.0.0.1").searchParams.get("limit") ?? "20");
          return json(list.slice(0, lim));
        }
        const kbMatch = /^\/api\/v2\/ai\/kb\/conversations\/([^/?]+)$/.exec(url);
        if (kbMatch && method === "GET") {
          const t = kbThreads[kbMatch[1]];
          return t ? json({ conversation_id: kbMatch[1], title: t.title, messages: t.messages }) : json({ error: "not_found" }, 404);
        }
        if (url.startsWith("/api/v2/ai/conversations") && method === "GET") {
          const id = new URL(url, "http://127.0.0.1").searchParams.get("id");
          if (id) {
            const item = erpThreads.find((c) => c.id === id);
            return item ? json({ item }) : json({ error: "not_found" }, 404);
          }
          return json({ items: erpThreads });
        }
        if (url === "/api/v2/ai/route" && method === "POST") {
          if (holdRoute) {
            return await new Promise<Response>((resolve, reject) => {
              init?.signal?.addEventListener("abort", () => reject(new DOMException("aborted", "AbortError")));
              releaseRoute = () => resolve(json({ route: "kb" }));
            });
          }
          return json({ route: "kb" });
        }
        if (url.split("?")[0] === "/api/v2/ai/kb/ask" && method === "POST") {
          const { question } = JSON.parse(String(init?.body ?? "{}")) as { question: string };
          return json({ conversation_id: "kb-new", message_id: "m-new", answer: `ตอบ: ${question}`, refused: false, citations: [], suggest_ticket: false });
        }
        return json({ error: "not_found" }, 404);
      }),
    );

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
              <AiChat variant={variant} onClose={variant === "panel" ? () => {} : undefined} />
            </I18nProvider>
          </AuthContext.Provider>
        </QueryClientProvider>,
      ),
    );
    if (wait) await settle();
    unmount = () => act(async () => root.unmount());
    return { container, client, fetched: () => (fetch as unknown as ReturnType<typeof vi.fn>).mock.calls.map((c) => String(c[0])) };
  }

  const click = async (el: FakeElement) => {
    await act(async () => void (propsOf(el).onClick as () => void)());
    await settle();
  };
  const headControls = (root: FakeNode) => {
    const head = byTestId(root, "ai-chat-head");
    return head ? ["ai-history-toggle", "page-title", "kb-processing-place", "kb-new-chat", "ai-panel-close"].filter((id) => byTestId(head, id)) : [];
  };

  it("AppShell 3D page wrapper avoids dynamic display:contents mutation across 3D->2D", () => {
    const shell = readFileSync(new URL("../components/AppShell.tsx", import.meta.url), "utf8");
    expect(shell).not.toContain('display: "contents"');
  });

  it("AuthGate resetToSignIn clears stored AI conversation pointers", () => {
    const gate = readFileSync(new URL("../components/AuthGate.tsx", import.meta.url), "utf8");
    expect(gate).toContain("kb.conversation_id");
    expect(gate).toContain("ai.erp_conversation_id");
  });

  it("shows server-backed chat history sidebar on 2D page and switches conversations cleanly", async () => {
    const { container } = await mountPage();
    const sidebar = byTestId(container, "ai-history-sidebar");
    expect(sidebar).toBeDefined();
    const items = findAllByTestId(container, "ai-history-item");
    expect(items.length).toBe(3);
    // Newest conversation (kb-2) is active first.
    expect(byTestId(container, "kb-messages")?.textContent).toContain("ยื่นใบเบิกภายใน 7 วันหลังเดินทาง");

    // Click kb-1 ("นโยบายวันลาพักร้อน") in history list.
    const leaveItem = items.find((n) => n.textContent?.includes("นโยบายวันลาพักร้อน"))!;
    await act(async () => void (propsOf(leaveItem).onClick as () => void)());
    await settle();
    expect(byTestId(container, "kb-messages")?.textContent).toContain("ลาพักร้อนได้ 10 วันทำงานต่อปี");

    const remove = byTestId(container, "active-chat-delete")!;
    expect(remove.textContent).toContain("ลบแชท");
    await act(async () => void (propsOf(remove).onClick as () => void)());
    expect(byTestId(container, "chat-action-dialog")?.textContent).toContain("นโยบายวันลาพักร้อน");
    await act(async () => void (propsOf(byTestId(container, "chat-action-cancel")!).onClick as () => void)());
    expect(byTestId(container, "kb-messages")?.textContent).toContain("ลาพักร้อนได้ 10 วันทำงานต่อปี");

    // Click erp-1 ("ยอดบิลค้างชำระเดือนนี้") in history list.
    const erpItem = items.find((n) => n.textContent?.includes("ยอดบิลค้างชำระเดือนนี้"))!;
    await act(async () => void (propsOf(erpItem).onClick as () => void)());
    await settle();
    expect(byTestId(container, "kb-messages")?.textContent).toContain("มีบิลค้างชำระ 2 ใบ");

    expect(byTestId(container, "active-chat-rename")?.textContent).toContain("เปลี่ยนชื่อ");
    expect(byTestId(container, "active-chat-delete")?.getAttribute("aria-label")).toContain("ยอดบิลค้างชำระเดือนนี้");

    // Clicking แชทใหม่ clears the active thread while keeping history visible.
    await act(async () => void (propsOf(byTestId(container, "kb-new-chat")!).onClick as () => void)());
    await settle();
    expect(byTestId(container, "kb-empty")).toBeDefined();
    expect(findAllByTestId(container, "active-chat-delete")).toHaveLength(0);
    expect(findAllByTestId(container, "ai-history-item").length).toBe(3);
  });

  it("the drawer and /ai share one header: history toggle, title, processing place and new chat", async () => {
    const page = await mountPage("page");
    expect(headControls(page.container)).toEqual(["ai-history-toggle", "page-title", "kb-processing-place", "kb-new-chat"]);
    await unmount!();
    unmount = null;
    const panel = await mountPage("panel");
    // Same header; the drawer adds only its close button (and no page h1, which the page under it owns).
    expect(headControls(panel.container)).toEqual(["ai-history-toggle", "kb-processing-place", "kb-new-chat", "ai-panel-close"]);
    expect(byTestId(panel.container, "kb-processing-place")?.textContent).toBe(byTestId(page.container, "kb-processing-place")?.textContent ?? "ประมวลผลบนเครื่องนี้");
  });

  it("the drawer's ประวัติแชท toggle opens the same server chat list and switches conversations", async () => {
    const { container, fetched } = await mountPage("panel");
    const listed = () => fetched().filter((u) => u.startsWith("/api/v2/ai/kb/conversations?limit=30"));
    const toggle = byTestId(container, "ai-history-toggle")!;
    expect(toggle.textContent).toContain("ประวัติแชท");
    expect(propsOf(toggle)["aria-expanded"]).toBe(false);
    expect(byTestId(container, "ai-history-sidebar")).toBeNull();
    // A closed drawer history asks the server for nothing.
    expect(listed()).toEqual([]);

    await click(toggle);
    expect(listed()).toHaveLength(1);
    expect(propsOf(byTestId(container, "ai-history-toggle")!)["aria-expanded"]).toBe(true);
    const items = findAllByTestId(container, "ai-history-item");
    expect(items.map((n) => n.textContent)).toEqual(["การเบิกค่าเดินทาง", "นโยบายวันลาพักร้อน", "ยอดบิลค้างชำระเดือนนี้"]);

    await click(items.find((n) => n.textContent?.includes("นโยบายวันลาพักร้อน"))!);
    expect(byTestId(container, "kb-messages")?.textContent).toContain("ลาพักร้อนได้ 10 วันทำงานต่อปี");
    // In the drawer the list covers the chat, so picking a chat closes it.
    expect(byTestId(container, "ai-history-sidebar")).toBeNull();
  });

  it("closing the drawer and opening /ai shows the same conversation at once, with no restore round trip", async () => {
    const client = new QueryClient();
    const drawer = await mountPage("panel", client);
    await click(byTestId(drawer.container, "ai-history-toggle")!);
    await click(findAllByTestId(drawer.container, "ai-history-item").find((n) => n.textContent?.includes("นโยบายวันลาพักร้อน"))!);
    await unmount!();
    unmount = null;

    const page = await mountPage("page", client, false);
    expect(byTestId(page.container, "kb-messages")?.textContent).toContain("ลาพักร้อนได้ 10 วันทำงานต่อปี");
    await settle();
    expect(page.fetched().filter((u) => u.includes("/api/v2/ai/kb/conversations/"))).toEqual([]);
    const active = findAllByTestId(page.container, "ai-history-item").find((n) => propsOf(n)["aria-current"] === "true");
    expect(active?.textContent).toBe("นโยบายวันลาพักร้อน");
  });

  it("shows Stop during stalled /api/v2/ai/route and cancels cleanly so composer never locks up", async () => {
    const { container } = await mountPage();
    holdRoute = true;
    const input = byTestId(container, "kb-input")!;
    await fire(input, "onChange", { target: { value: "คำถามที่กำลังจัดเส้นทาง" } });
    let form: FakeNode | null = input;
    while (form && form.nodeName !== "FORM") form = form.parentNode;
    await act(async () => void (propsOf(form as FakeElement).onSubmit as (e: unknown) => void)({ preventDefault() {} }));
    await settle();

    // Stop button must appear while routing so the user is never stuck with a disabled Ask button.
    const stopBtn = byTestId(container, "ai-stop");
    expect(stopBtn).toBeDefined();
    await act(async () => void (propsOf(stopBtn!).onClick as () => void)());
    await settle();
    expect(byTestId(container, "ai-stop")).toBeNull();
    expect(propsOf(byTestId(container, "kb-send")!).disabled).toBe(false);
    releaseRoute?.();
  });

  it("sendKbFeedback and rewindKbConversation dispatch UNAUTHORIZED_EVENT on HTTP 401", async () => {
    const heard = vi.fn();
    window.addEventListener(UNAUTHORIZED_EVENT, heard);
    vi.stubGlobal("fetch", vi.fn(async () => json({ error: "unauthorized" }, 401)));

    await expect(sendKbFeedback("m-1", true)).rejects.toThrow(/401/);
    await expect(rewindKbConversation("c-1", "")).rejects.toThrow(/401/);
    expect(heard).toHaveBeenCalledTimes(2);
  });
});
