import { QueryClient, QueryClientProvider, useQueryClient } from "@tanstack/react-query";
import { act } from "react";
import { afterAll, afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import type { SessionInfo } from "../components/AuthGate";
import { BranchWorkspace } from "../components/BranchWorkspace";
import { branchEndpoint, type BranchDirectory } from "../lib/branches";
import { I18nProvider } from "../lib/i18n";
import { checkServedBuild, holdReload, watchServedBuild } from "../lib/servedBuild";
import { SCOPE_CHANGED } from "../lib/workspaceFetch";
import { queryClient } from "../router";
import { FakeDocument, settle } from "./fakeDom";

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

const SESSION: SessionInfo = {
  authenticated: true,
  user_id: "u-1",
  session_id: "s-1",
  org_id: "org-1",
  operating_site: "HQ",
};

const DIRECTORY: BranchDirectory = {
  org_id: "org-1",
  selected_site_code: "HQ",
  selection: "saved",
  branches: [
    { site_code: "HQ", name: "สำนักงานใหญ่", parent_site_code: null, selectable: true },
    { site_code: "EAST", name: "สาขาตะวันออก", parent_site_code: "HQ", selectable: true },
  ],
};

class EventFakeDocument extends FakeDocument {
  private events = new EventTarget();
  visibilityState: DocumentVisibilityState = "visible";
  override addEventListener(type?: string, listener?: EventListenerOrEventListenerObject) {
    if (type && listener) this.events.addEventListener(type, listener);
  }
  override removeEventListener(type?: string, listener?: EventListenerOrEventListenerObject) {
    if (type && listener) this.events.removeEventListener(type, listener);
  }
  dispatchEvent(event: Event) {
    return this.events.dispatchEvent(event);
  }
  hasFocus() {
    return false;
  }
}

let doc: EventFakeDocument;
let win: EventTarget & Record<string, unknown>;
let createRoot: typeof import("react-dom/client").createRoot;

beforeAll(async () => {
  doc = new EventFakeDocument();
  win = Object.assign(new EventTarget() as EventTarget & Record<string, unknown>, {
    document: doc,
    HTMLIFrameElement: class {},
    setInterval: () => 0,
  });
  doc.defaultView = win;
  vi.stubGlobal("window", win);
  vi.stubGlobal("document", doc);
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  ({ createRoot } = await import("react-dom/client"));
});

afterEach(() => {
  vi.restoreAllMocks();
  doc.visibilityState = "visible";
  doc.body.textContent = "";
});

afterAll(() => {
  vi.unstubAllGlobals();
});

async function mountWorkspace(
  initial: SessionInfo,
  parentClient = new QueryClient({ defaultOptions: { queries: { refetchOnWindowFocus: false, retry: false, staleTime: 30_000 } } }),
  checkSession = vi.fn(async () => {}),
) {
  let childClient: QueryClient | null = null;
  let renderedSite: string | null = null;
  function Probe({ site }: { site: string | null }) {
    childClient = useQueryClient();
    renderedSite = site;
    return <div data-testid="workspace-ready">{site ?? "all"}</div>;
  }
  const container = doc.body.appendChild(doc.createElement("div"));
  const root = createRoot(container as unknown as HTMLElement);
  await act(async () => {
    root.render(
      <QueryClientProvider client={parentClient}>
        <I18nProvider>
          <BranchWorkspace initial={initial} checkSession={checkSession}>
            {(session) => <Probe site={session.operating_site ?? null} />}
          </BranchWorkspace>
        </I18nProvider>
      </QueryClientProvider>,
    );
  });
  await settle();
  return {
    unmount: async () => {
      await act(async () => root.unmount());
      container.parentNode?.removeChild(container);
    },
    getChildClient: () => childClient,
    getRenderedSite: () => renderedSite,
    checkSession,
  };
}

describe("frontend boot and router performance (#328-B)", () => {
  it("BranchWorkspace initial mount reuses initial session and skips redundant GET /api/auth/session", async () => {
    const calls: string[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: string) => {
        const url = String(input);
        calls.push(url);
        if (url === branchEndpoint) return json(DIRECTORY);
        if (url === "/api/auth/session") return json(SESSION);
        return json({ error: "not_found" }, 404);
      }),
    );

    const mounted = await mountWorkspace(SESSION);
    try {
      expect(mounted.getRenderedSite()).toBe("HQ");
      expect(calls.filter((u) => u === "/api/auth/session")).toHaveLength(0);
      expect(calls.filter((u) => u === branchEndpoint)).toHaveLength(1);
      expect(mounted.getChildClient()?.getDefaultOptions().queries?.staleTime).toBe(30_000);
    } finally {
      await mounted.unmount();
    }
  });

  it("BranchWorkspace falls back to fetching /api/auth/session when initial session mismatches branch directory", async () => {
    const calls: string[] = [];
    const switchedDir: BranchDirectory = { ...DIRECTORY, selected_site_code: "EAST" };
    const switchedSession: SessionInfo = { ...SESSION, operating_site: "EAST" };
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: string) => {
        const url = String(input);
        calls.push(url);
        if (url === branchEndpoint) return json(switchedDir);
        if (url === "/api/auth/session") return json(switchedSession);
        return json({ error: "not_found" }, 404);
      }),
    );

    const mounted = await mountWorkspace(SESSION);
    try {
      expect(mounted.getRenderedSite()).toBe("EAST");
      expect(calls.filter((u) => u === "/api/auth/session")).toHaveLength(1);
      expect(calls.filter((u) => u === branchEndpoint)).toHaveLength(2);
    } finally {
      await mounted.unmount();
    }
  });

  it("BranchWorkspace coalesces rapid focus + visibilitychange events within 30s and keeps SCOPE_CHANGED immediate", async () => {
    let now = 1_700_000_000_000;
    vi.spyOn(Date, "now").mockImplementation(() => now);
    const calls: string[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: string) => {
        const url = String(input);
        calls.push(url);
        if (url === branchEndpoint) return json(DIRECTORY);
        if (url === "/api/auth/session") return json(SESSION);
        return json({ error: "not_found" }, 404);
      }),
    );

    const mounted = await mountWorkspace(SESSION);
    try {
      calls.length = 0;

      // Rapid focus + visibilitychange within 30s coalesce into one refresh.
      await act(async () => {
        win.dispatchEvent(new Event("focus"));
        doc.dispatchEvent(new Event("visibilitychange"));
        now += 5_000;
        win.dispatchEvent(new Event("focus"));
      });
      await settle();
      expect(calls.filter((u) => u === "/api/auth/session")).toHaveLength(1);
      expect(calls.filter((u) => u === branchEndpoint)).toHaveLength(1);

      // After 30s cooldown expires, a resume event refreshes once again.
      now += 30_000;
      await act(async () => {
        doc.dispatchEvent(new Event("visibilitychange"));
      });
      await settle();
      expect(calls.filter((u) => u === "/api/auth/session")).toHaveLength(2);
      expect(calls.filter((u) => u === branchEndpoint)).toHaveLength(2);

      // Explicit scope reconciliation stays immediate even within the 30s resume cooldown.
      now += 1_000;
      await act(async () => {
        win.dispatchEvent(new Event(SCOPE_CHANGED));
      });
      await settle();
      expect(calls.filter((u) => u === "/api/auth/session")).toHaveLength(3);
      expect(calls.filter((u) => u === branchEndpoint)).toHaveLength(3);
    } finally {
      await mounted.unmount();
    }
  });

  it("watchServedBuild coalesces rapid focus + visibilitychange checks within 30s while keeping direct checkServedBuild immediate", async () => {
    let now = 1_700_000_000_000;
    vi.spyOn(Date, "now").mockImplementation(() => now);
    const on = new Map<string, () => void>();
    const listen = (type: string, fn: () => void) => void on.set(type, fn);
    const page = `<script type="module" crossorigin src="/assets/index-old.js"></script>`;
    const fakeDoc = { visibilityState: "visible", addEventListener: listen, head: { innerHTML: page }, hasFocus: () => false };
    const fetchMock = vi.fn(async () => new Response(page));
    const prevDoc = globalThis.document;
    const prevWin = globalThis.window;
    vi.stubGlobal("document", fakeDoc);
    vi.stubGlobal("window", { addEventListener: listen, setInterval: () => 0 });
    vi.stubGlobal("fetch", fetchMock);
    try {
      watchServedBuild();

      on.get("visibilitychange")?.();
      on.get("focus")?.();
      now += 10_000;
      on.get("focus")?.();
      expect(fetchMock).toHaveBeenCalledTimes(1);

      now += 25_000;
      on.get("focus")?.();
      expect(fetchMock).toHaveBeenCalledTimes(2);

      // Direct manual check bypasses resume cooldown.
      await checkServedBuild(() => {});
      expect(fetchMock).toHaveBeenCalledTimes(3);

      // Held focus checks (draft/recording/upload) skip network and do not consume the 30s cooldown.
      now += 35_000;
      const release = holdReload();
      on.get("focus")?.();
      expect(fetchMock).toHaveBeenCalledTimes(3);
      release();
      on.get("focus")?.();
      expect(fetchMock).toHaveBeenCalledTimes(4);
    } finally {
      vi.stubGlobal("document", prevDoc);
      vi.stubGlobal("window", prevWin);
    }
  });

  it("router QueryClient sets default staleTime to 60_000ms and gcTime to 30 minutes", () => {
    expect(queryClient).toBeInstanceOf(QueryClient);
    expect(queryClient.getDefaultOptions().queries?.staleTime).toBe(60_000);
    expect(queryClient.getDefaultOptions().queries?.gcTime).toBe(30 * 60_000);
    expect(queryClient.getDefaultOptions().queries?.refetchOnWindowFocus).toBe(false);
    expect(queryClient.getDefaultOptions().queries?.retry).toBe(false);
  });
});
