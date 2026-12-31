import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, type ReactNode } from "react";
import { afterEach, vi } from "vitest";
import { AuthContext } from "../components/AuthGate";
import { clearDrafts } from "../components/ai/pendingChat";
import { ToastProvider } from "../components/ToastProvider";
import { I18nProvider } from "../lib/i18n";
import { byTestId, FakeDocument, FakeElement, fire, settle, type FakeNode } from "./fakeDom";

export const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
export function elements(node: FakeNode): FakeElement[] {
  return node.childNodes.flatMap(child => child instanceof FakeElement ? [child, ...elements(child)] : []);
}

const cleanups: (() => void)[] = [];
afterEach(async () => {
  // Tests may open more than one editor. Drain queued cache notifications before removing the DOM.
  await act(async () => { for (const cleanup of cleanups.splice(0)) cleanup(); });
  await settle();
  clearDrafts();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

export async function mountAiPage(page: ReactNode, respond: (url: string, init?: RequestInit) => Response | Promise<Response>, setup?: (client: QueryClient) => void) {
  const doc = new FakeDocument();
  const memory = new Map<string, string>();
  const storage = {
    getItem: (k: string) => memory.get(k) ?? null,
    setItem: (k: string, v: string) => memory.set(k, v),
    removeItem: (k: string) => memory.delete(k),
  };
  const win = Object.assign(new EventTarget(), {
    document: doc, HTMLIFrameElement: class {}, location: { hostname: "localhost", search: "" },
    localStorage: storage, sessionStorage: storage, innerHeight: 630, scrollTo: vi.fn(),
    requestAnimationFrame: (cb: FrameRequestCallback) => setTimeout(() => cb(0), 0),
    cancelAnimationFrame: clearTimeout, setTimeout, clearTimeout, setInterval, clearInterval,
  });
  doc.defaultView = win;
  Object.assign(doc.documentElement, { dataset: {} });
  const fetcher = vi.fn(async (input: string, init?: RequestInit) => respond(String(input), init));
  for (const [k, v] of Object.entries({
    window: win, document: doc, IS_REACT_ACT_ENVIRONMENT: true, fetch: fetcher, localStorage: storage,
    HTMLElement: FakeElement, Element: FakeElement, ShadowRoot: class {}, navigator: { userAgent: "vitest" },
    requestAnimationFrame: win.requestAnimationFrame, cancelAnimationFrame: win.cancelAnimationFrame,
  })) vi.stubGlobal(k, v);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  setup?.(client);
  const { createRoot } = await import("react-dom/client");
  const container = doc.body.appendChild(doc.createElement("div"));
  const root = createRoot(container as unknown as HTMLElement);
  cleanups.push(() => { root.unmount(); client.clear(); });
  await act(async () => root.render(
    <QueryClientProvider client={client}>
      <AuthContext.Provider value={{ status: "authenticated", ready: true, session: { authenticated: true, email: "owner@example.com", role: "owner", permissions: ["platform:access", "kb:ask", "assistant:access", "assistant:create"] }, signOut: async () => {}, landing: false, clearLanding: () => {} }}>
        <I18nProvider><ToastProvider>{page}</ToastProvider></I18nProvider>
      </AuthContext.Provider>
    </QueryClientProvider>
  ));
  await settle();
  const find = (id: string) => byTestId(container, id);
  const get = (id: string) => {
    const el = find(id);
    if (!el) throw new Error("Missing " + id);
    return el;
  };
  const click = async (target: string | FakeElement) => {
    const el = typeof target === "string" ? get(target) : target;
    if (el.hasAttribute("disabled")) throw new Error("Disabled " + el.textContent);
    if (el.getAttribute("type") === "submit") {
      let form = el.parentNode;
      while (form && form.nodeName !== "FORM") form = form.parentNode;
      await fire(form as FakeElement, "onSubmit", { preventDefault() {} });
    } else await fire(el, "onClick", { preventDefault() {}, stopPropagation() {} });
  };
  return { find, get, click, container, fetcher, memory, client, win };
}
