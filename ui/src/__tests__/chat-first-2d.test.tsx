import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  Outlet,
  RouterProvider,
} from "@tanstack/react-router";
import { act } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { AppShell, canShow3d } from "../components/AppShell";
import type { BranchView } from "../components/OrganizationBranches";
import AiChat from "../components/ai/AiChat";
import { OpenBotShellContext, setActiveBotId } from "../lib/aiBotsApi";
import { AuthContext, type SessionInfo } from "../components/AuthGate";
import { historyListQuery, type ChatHistoryEntry } from "../components/ai/chatHistory";
import { I18nProvider } from "../lib/i18n";
import { byTestId, FakeDocument, FakeElement, fire, settle, type FakeNode } from "./fakeDom";

let createRoot: typeof import("react-dom/client").createRoot;

vi.mock("../lib/theme", () => ({
  useTheme: () => ({ resolvedTheme: "light", toggleTheme: () => {} }),
}));
let enable3d = false;
vi.mock("../components/three/webgl", () => ({ supportsWebGL2: () => enable3d }));
vi.mock("../components/World3D", () => ({ default: () => null }));
vi.mock("../components/DisplayModeProvider", () => ({
  useDisplayMode: () => ({ preferred: enable3d ? "3d" : "2d", status: "ready", setMode: () => {}, toggleMode: () => {} }),
}));

const EMOJI_RE = /[\u{1F300}-\u{1FAFF}\u2600-\u27BF]/u;

const OWNER: SessionInfo = {
  authenticated: true,
  email: "owner@example.com",
  role: "owner",
  org_name: "Siam Roastery",
};

const CFO_NO_AI: SessionInfo = {
  authenticated: true,
  email: "cfo@example.com",
  role: "member",
  roles: ["finance_viewer"],
  permissions: ["dashboard:access", "finance:access", "expenses:access"],
  default_home: "/finance",
};

function findAllByTestId(root: FakeNode, id: string, out: FakeElement[] = []): FakeElement[] {
  if (root instanceof FakeElement && root.getAttribute("data-testid") === id) out.push(root);
  for (const child of root.childNodes) findAllByTestId(child, id, out);
  return out;
}

async function renderStaticShell(session: SessionInfo, path: string, history?: ChatHistoryEntry[]) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  if (history) {
    qc.setQueryData(historyListQuery(true).queryKey, history);
  }
  const root = createRootRoute({
    component: () => (
      <QueryClientProvider client={qc}>
        <I18nProvider>
          <AuthContext.Provider
            value={{
              status: "authenticated",
              ready: true,
              session,
              signOut: async () => {},
              landing: false,
              clearLanding: () => {},
            }}
          >
            <AppShell>
              <Outlet />
            </AppShell>
          </AuthContext.Provider>
        </I18nProvider>
      </QueryClientProvider>
    ),
  });
  const children = ["/", "/ai", "/dashboard", "/finance"].map((p) =>
    createRoute({
      getParentRoute: () => root,
      path: p,
      component: () => <div data-testid="page-body">{p}</div>,
    }),
  );
  const router = createRouter({
    routeTree: root.addChildren(children),
    history: createMemoryHistory({ initialEntries: [path] }),
  });
  await router.load();
  const html = renderToStaticMarkup(<RouterProvider router={router} />);
  return { html, router };
}

describe("2D chat-first formal redesign (332-C)", () => {
  const listeners = new Map<string, Set<(e: Event) => void>>();
  let doc: FakeDocument;
  let unmount: (() => Promise<void>) | null = null;

  beforeEach(async () => {
    enable3d = false;
    listeners.clear();
    doc = new FakeDocument();
    const win = {
      document: doc,
      HTMLIFrameElement: class {},
      innerWidth: 1440,
      screen: { width: 1440, height: 900 },
      location: { hostname: "127.0.0.1", pathname: "/", href: "http://127.0.0.1/", origin: "http://127.0.0.1", search: "", hash: "" },
      scrollTo: () => {},
      localStorage: { getItem: () => null, setItem: () => {}, removeItem: () => {} },
      sessionStorage: { getItem: () => null, setItem: () => {}, removeItem: () => {} },
      matchMedia: () => ({ matches: false, addEventListener: () => {}, removeEventListener: () => {} }),
      addEventListener: (t: string, fn: (e: Event) => void) => {
        if (!listeners.has(t)) listeners.set(t, new Set());
        listeners.get(t)!.add(fn);
      },
      removeEventListener: (t: string, fn: (e: Event) => void) => {
        listeners.get(t)?.delete(fn);
      },
      dispatchEvent: (e: Event) => {
        for (const fn of [...(listeners.get(e.type) ?? [])]) fn(e);
        return !e.defaultPrevented;
      },
    };
    doc.defaultView = win;
    vi.stubGlobal("window", win);
    vi.stubGlobal("self", win);
    vi.stubGlobal("scrollTo", () => {});
    vi.stubGlobal("document", doc);
    vi.stubGlobal("localStorage", win.localStorage);
    vi.stubGlobal("ResizeObserver", class { observe() {} disconnect() {} });
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    vi.stubGlobal(
      "fetch",
      vi.fn(async () =>
        new Response(
          JSON.stringify({ permissions: [], departments: [], items: [], conversations: [], org_id: "org-1", org_name: "Siam Roastery", has_logo: false }),
          { status: 200, headers: { "content-type": "application/json" } },
        ),
      ),
    );
    ({ createRoot } = await import("react-dom/client"));
  });

  afterEach(async () => {
    await unmount?.();
    unmount = null;
    vi.unstubAllGlobals();
  });

  async function mountShell(session: SessionInfo, initialPath: string, history: ChatHistoryEntry[] = [], branches?: BranchView) {
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    qc.setQueryData(historyListQuery(true).queryKey, history);
    qc.setQueryData(historyListQuery(false).queryKey, history);
    qc.setQueryData(["workspace", "brand"], { org_id: "org-1", org_name: "Siam Roastery", has_logo: false });

    const rootRoute = createRootRoute({
      component: () => (
        <QueryClientProvider client={qc}>
          <I18nProvider>
            <AuthContext.Provider
              value={{
                status: "authenticated",
                ready: true,
                session,
                branches,
                signOut: async () => {},
                landing: false,
                clearLanding: () => {},
              }}
            >
              <AppShell>
                <Outlet />
              </AppShell>
            </AuthContext.Provider>
          </I18nProvider>
        </QueryClientProvider>
      ),
    });
    const routes = ["/", "/ai", "/dashboard", "/finance"].map((p) =>
      createRoute({
        getParentRoute: () => rootRoute,
        path: p,
        component: () => <div data-testid="page-body">{p}</div>,
      }),
    );
    const memHistory = createMemoryHistory({ initialEntries: [initialPath] });
    const router = createRouter({ routeTree: rootRoute.addChildren(routes), history: memHistory });
    await router.load();

    const container = doc.createElement("div");
    doc.body.appendChild(container);
    const root = createRoot(container as unknown as Element);
    await act(async () => {
      root.render(<RouterProvider router={router} />);
    });
    await settle();
    await settle();
    unmount = async () => {
      await act(async () => {
        root.unmount();
      });
    };
    return { container, router, memHistory };
  }

  const north = { code: "N", name: "เชียงใหม่", selectable: true };
  const parent = { code: "P", name: "ส่วนกลาง", selectable: false };
  const directory = (): BranchView => ({
    roots: [], sites: [parent, north, { code: "S", name: "ภูเก็ต", selectable: true }],
    selectedId: "N", selection: "saved", switching: false, remembered: true, select: vi.fn(),
  });

  it.each([
    [320, "/ai", false], [320, "/finance", false], [800, "/finance", false],
    [1440, "/ai", false], [1440, "/finance", true],
  ] as const)("keeps one branch picker in the top bar at %ipx %s (3D %s)", async (width, path, world) => {
    Object.assign(window, { innerWidth: width });
    enable3d = world;
    const view = directory();
    const { container } = await mountShell(OWNER, path, [], view);
    if (width === 800) await fire(byTestId(container, "sidebar-toggle")!, "onClick");
    if (world) expect(byTestId(container, "shell-3d")).toBeTruthy();
    const chips = findAllByTestId(container, "branch-chip");
    expect(chips).toHaveLength(1);
    expect(chips[0].textContent).toContain(north.name);
    expect(byTestId(container, "app-rail")?.contains(chips[0])).not.toBe(true);
    await fire(chips[0], "onClick");
    expect(byTestId(container, "branch-card-P")).toBeNull();
    expect(byTestId(container, "branch-card-all")).toBeTruthy();
    await fire(byTestId(container, "branch-card-S")!, "onClick");
    expect(view.select).toHaveBeenCalledExactlyOnceWith("S", true);
  });

  it("keeps branch selection directly in an iPhone chat and in More, even from overview with one grant", async () => {
    Object.assign(window, { innerWidth: 320, webkit: { messageHandlers: { obserpNative: {} } } });
    const view: BranchView = { ...directory(), selectedId: null, selection: "none", sites: [parent, north] };
    const { container } = await mountShell(OWNER, "/ai", [], view);
    await fire(byTestId(container, "hub-new-chat")!, "onClick");
    expect(byTestId(container, "branch-chip")?.textContent).toContain("ทุกสาขา");
    await fire(byTestId(container, "chat-more-menu")!, "onClick");
    await fire(byTestId(container, "more-branch")!, "onClick");
    await fire(byTestId(container, "branch-card-N")!, "onClick");
    expect(view.select).toHaveBeenCalledExactlyOnceWith("N", true);
  });

  it("lets the owner check their one branch without offering a false overview", async () => {
    const view: BranchView = { ...directory(), selection: "only_grant", sites: [parent, north] };
    const { container } = await mountShell(OWNER, "/ai", [], view);
    const chip = byTestId(container, "branch-chip")!;
    expect(chip.textContent).toContain("เลือกสาขา");
    await fire(chip, "onClick");
    expect(byTestId(container, "branch-card-N")?.getAttribute("aria-current")).toBe("true");
    expect(byTestId(container, "branch-card-all")).toBeNull();
  });

  it.each([
    ["N", ["N"], false],
    [null, ["N"], false],
    [null, ["N", "S", ""], true],
    [null, ["N", "S", "N"], false],
  ] as const)("shows a verified overview only, selected %s rows %j", async (selectedId, keys, complete) => {
    const view: BranchView = { ...directory(), selectedId, selection: selectedId ? "saved" : "none" };
    const { container } = await mountShell(OWNER, "/finance", [], view);
    vi.stubGlobal("ResizeObserver", undefined);
    const branches = keys.map((site_code, i) => ({ site_code, open_count: i + 1, open_satang: 10000 * (i + 1), overdue_count: 0, overdue_satang: 0 }));
    vi.stubGlobal("fetch", vi.fn(async () => Response.json({ branches, items: [] })));
    await fire(byTestId(container, "branch-chip")!, "onClick");
    await settle();
    await settle();
    const card = byTestId(container, "branch-card-all")!;
    expect(card).toBeTruthy();
    if (keys.length === new Set(keys).size) expect(byTestId(container, "branch-card-N")?.textContent).toContain("ค้าง 1 ใบ");
    else expect(byTestId(container, "branch-card-amount")).toBeNull();
    if (complete) expect(card.textContent).toContain("ค้าง 6 ใบ");
    else expect(byTestId(card, "branch-card-amount")).toBeNull();
    await fire(card, "onClick");
    if (selectedId) expect(view.select).toHaveBeenCalledExactlyOnceWith(null, true);
  });

  it("keeps the iPhone chat branch visible and tappable without adding grants", async () => {
    Object.assign(window, { innerWidth: 390, webkit: { messageHandlers: { obserpNative: {} } } });
    const view: BranchView = { ...directory(), selection: "only_grant", sites: [parent, north] };
    const { container } = await mountShell({ ...OWNER, role: "member", bot_only_mode: true }, "/ai", [], view);
    const chip = byTestId(container, "branch-chip")!;
    expect(chip.tagName).toBe("BUTTON");
    await fire(chip, "onClick");
    expect(byTestId(container, "branch-card-N")?.getAttribute("aria-current")).toBe("true");
    expect(byTestId(container, "branch-card-all")).toBeNull();
    expect(byTestId(container, "branch-card-P")).toBeNull();
  });

  it("never changes a saved branch just by mounting a second device's picker", async () => {
    Object.assign(window, { innerWidth: 390, webkit: { messageHandlers: { obserpNative: {} } } });
    const view: BranchView = { ...directory(), remembered: false, selection: "saved" };
    const { container } = await mountShell({ ...OWNER, session_id: "second-device" }, "/ai", [], view);
    expect(byTestId(container, "branch-picker")).toBeTruthy();
    expect(view.select).not.toHaveBeenCalled();
  });

  it("shows measured host percentages, preserving zero and marking unavailable values", async () => {
    Object.assign(window, { innerWidth: 1440 });
    vi.mocked(fetch).mockImplementation(async () => Response.json({ cpu: 0, gpu: null, ram: 67 }));
    const { container } = await mountShell(OWNER, "/ai");
    const status = byTestId(container, "rail-ai-status")!;
    expect(status.textContent).toMatch(/CPU\s*0%/);
    expect(status.textContent).toMatch(/GPU\s*–/);
    expect(status.textContent).toMatch(/RAM\s*67%/);
  });

  it("shows the sole grant as a status, without a false switch action", async () => {
    const view: BranchView = { ...directory(), selection: "only_grant", sites: [parent, north] };
    const { container } = await mountShell(CFO_NO_AI, "/finance", [], view);
    const chip = byTestId(container, "branch-chip");
    expect(chip?.textContent).toContain(north.name);
    expect(chip?.tagName).toBe("SPAN");
    expect(chip?.hasAttribute("aria-haspopup")).toBe(false);
  });

  it("keeps first-login selection mandatory on native phones and disables it during a switch", async () => {
    Object.assign(window, { innerWidth: 320, webkit: { messageHandlers: { obserpNative: {} } } });
    const view = { ...directory(), remembered: false, switching: true, sessionId: "switching" };
    const { container } = await mountShell({ ...OWNER, session_id: view.sessionId }, "/ai", [], view);
    expect(byTestId(container, "branch-chip")?.hasAttribute("disabled")).toBe(true);
    expect(byTestId(container, "branch-card-S")?.hasAttribute("disabled")).toBe(true);
    expect(view.select).not.toHaveBeenCalled();
  });

  it("keeps bot-only branch choices limited to the granted sites in English", async () => {
    Object.assign(window, { innerWidth: 320 });
    vi.spyOn(window.localStorage, "getItem").mockImplementation(key => key === "obserp:locale" ? "en" : null);
    const { container } = await mountShell({ ...OWNER, role: "member", bot_only_mode: true }, "/ai", [], directory());
    const chip = byTestId(container, "branch-chip");
    expect(chip?.getAttribute("aria-label")).toContain("Switch branch");
    await fire(chip!, "onClick");
    expect(byTestId(container, "branch-picker")?.textContent).toContain("Choose a branch");
    expect(byTestId(container, "branch-card-all")).toBeNull();
    expect(byTestId(container, "branch-card-P")).toBeNull();
    expect(byTestId(container, "branch-card-S")).toBeTruthy();
    expect(byTestId(container, "amount-eye-toggle")).toBeNull();
  });

  it("disables 3D on native mobile shells while keeping desktop > 768 with WebGL2", () => {
    expect(canShow3d(true, true, 402, 402)).toBe(false);
    expect(canShow3d(true, true, 874, 402)).toBe(false);
    expect(canShow3d(true, true, 1194, 834)).toBe(false);
    expect(canShow3d(true, false, 1440, 900)).toBe(true);
    expect(canShow3d(true, false, 768, 768)).toBe(false);
    expect(canShow3d(false, false, 1440, 900)).toBe(false);
  });

  it("redirects bare / in 2D mode to /ai when user can access /ai, and falls back to access.home otherwise", async () => {
    const ownerRun = await mountShell(OWNER, "/");
    expect(ownerRun.router.state.location.pathname).toBe("/ai");
    await unmount?.();
    unmount = null;

    const cfoRun = await mountShell(CFO_NO_AI, "/");
    expect(cfoRun.router.state.location.pathname).toBe("/finance");
  });

  it("renders the 52px rail, bot/thread panel, grouped history and live stream dot on /ai", async () => {
    const nowIso = new Date().toISOString();
    const olderIso = new Date(Date.now() - 3 * 86_400_000).toISOString();
    const entries: ChatHistoryEntry[] = [
      { key: "kb:today-1", source: "kb", id: "today-1", title: "สรุปยอดขายวันนี้", updated_at: nowIso },
      { key: "erp:old-2", source: "erp", id: "old-2", title: "รายงานลูกหนี้เดือนก่อน", updated_at: olderIso },
    ];

    const { container } = await mountShell(OWNER, "/ai", entries);

    const brand = byTestId(container, "obserp-brandmark");
    expect(brand?.getAttribute("src")).toBe("/brandmark.png");

    const newChatBtn = byTestId(container, "sidebar-new-chat");
    expect(newChatBtn).not.toBeNull();
    expect(newChatBtn?.getAttribute("aria-label")).toBe("แชทใหม่");
    expect(byTestId(container, "bot-thread-panel")).not.toBeNull();

    // Rail: RBAC destinations only, no ERP accordions.
    const rail = byTestId(container, "app-rail");
    expect(rail).not.toBeNull();
    expect(byTestId(container, "rail-link-ai")?.getAttribute("aria-current")).toBe("page");
    expect(byTestId(container, "rail-link-erp")).not.toBeNull();
    expect(byTestId(container, "erp-tools-drawer")).toBeNull();

    const historyBox = byTestId(container, "sidebar-chat-history");
    expect(historyBox).not.toBeNull();
    expect(historyBox?.textContent).toContain("วันนี้");
    expect(historyBox?.textContent).toContain("ก่อนหน้านี้");
    expect(findAllByTestId(container, "sidebar-chat-item")).toHaveLength(2);

    // No live dot initially; appears when obserp:ai-streams-changed reports active key.
    expect(findAllByTestId(container, "sidebar-chat-live-dot")).toHaveLength(0);
    await act(async () => {
      window.dispatchEvent(new CustomEvent("obserp:ai-streams-changed", { detail: { activeKeys: ["kb:today-1"] } }));
    });
    expect(findAllByTestId(container, "sidebar-chat-live-dot")).toHaveLength(1);

    // Clicking แชทใหม่ dispatches obserp:ai-new-chat.
    let newChatEvents = 0;
    window.addEventListener("obserp:ai-new-chat", () => {
      newChatEvents += 1;
    });
    await fire(newChatBtn!, "onClick");
    expect(newChatEvents).toBe(1);

    // Clicking a history row dispatches obserp:ai-open-chat with { id, source }.
    let openedDetail: { id?: string; source?: string } | null = null;
    window.addEventListener("obserp:ai-open-chat", (e) => {
      openedDetail = (e as CustomEvent<{ id?: string; source?: string }>).detail;
    });
    const items = findAllByTestId(container, "sidebar-chat-item");
    await fire(items[0], "onClick");
    expect(openedDetail).toMatchObject({ id: "today-1", source: "kb" });
  });

  it("shows the bot panel on /ai, the module nav on ERP pages like /finance, and contains zero emojis", async () => {
    const aiStatic = await renderStaticShell(OWNER, "/ai");
    expect(aiStatic.html).toContain('data-testid="app-rail"');
    expect(aiStatic.html).toContain('data-testid="bot-thread-panel"');
    expect(aiStatic.html).toMatch(/class="cl-shell is-2d-chat-first[" ]/);
    expect(aiStatic.html).not.toContain('data-testid="erp-tools-drawer"');
    expect(EMOJI_RE.test(aiStatic.html)).toBe(false);

    const financeStatic = await renderStaticShell(OWNER, "/finance");
    expect(financeStatic.html).toContain('data-testid="app-rail"');
    expect(financeStatic.html).not.toContain('data-testid="bot-thread-panel"');
    expect(financeStatic.html).toContain('data-testid="sidebar-nav"');
    expect(EMOJI_RE.test(financeStatic.html)).toBe(false);
  });

  it("keeps the active module mounted when rotating across the 3D breakpoint", async () => {
    enable3d = true;
    window.innerWidth = 390;
    const { container } = await mountShell(OWNER, "/finance");
    const page = byTestId(container, "page-body");
    expect(page).not.toBeNull();
    for (const width of [844, 390]) {
      window.innerWidth = width;
      await act(async () => { window.dispatchEvent(new Event("resize")); });
      await settle();
      expect(!!byTestId(container, "shell-3d")).toBe(width === 844);
      expect(byTestId(container, "page-body") === page).toBe(true);
    }
  });

  it("renders desktop rail + panel cleanly at 800px (769px-839px) without is-openbot-mobile, and mobile shell at 768px", async () => {
    const origWidth = window.innerWidth;
    try {
      Object.defineProperty(window, "innerWidth", { value: 800, configurable: true, writable: true });
      const narrowDesktop = await mountShell(OWNER, "/ai");
      const shellEl = narrowDesktop.container.childNodes[0] as FakeElement;
      expect(shellEl.getAttribute("class")).toContain("is-2d-chat-first");
      expect(shellEl.getAttribute("class")).not.toContain("is-openbot-mobile");
      expect(byTestId(narrowDesktop.container, "app-rail")).not.toBeNull();
      expect(byTestId(narrowDesktop.container, "bot-thread-panel")).not.toBeNull();
      expect(byTestId(narrowDesktop.container, "sidebar-toggle")).not.toBeNull();
      await unmount?.();
      unmount = null;

      Object.defineProperty(window, "innerWidth", { value: 768, configurable: true, writable: true });
      const mobile = await mountShell(OWNER, "/ai");
      const mobileShellEl = mobile.container.childNodes[0] as FakeElement;
      expect(mobileShellEl.getAttribute("class")).toContain("is-openbot-mobile");
      expect(byTestId(mobile.container, "app-rail")).toBeNull();
    } finally {
      Object.defineProperty(window, "innerWidth", { value: origWidth, configurable: true, writable: true });
    }
  });

  it("suppresses the redundant ai-chat-head strip inside OpenBotShellContext on /ai page while keeping it in panel mode", async () => {
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const rootRoute = createRootRoute({ component: () => <Outlet /> });
    const aiRoute = createRoute({
      getParentRoute: () => rootRoute,
      path: "/ai",
      component: () => (
        <OpenBotShellContext.Provider value={true}>
          <AiChat variant="page" />
        </OpenBotShellContext.Provider>
      ),
    });
    const router = createRouter({
      routeTree: rootRoute.addChildren([aiRoute]),
      history: createMemoryHistory({ initialEntries: ["/ai"] }),
    });
    const container = document.createElement("div") as unknown as FakeElement;
    document.body.appendChild(container as unknown as Node);
    const root = createRoot(container as unknown as Element);
    await act(async () => {
      root.render(
        <QueryClientProvider client={queryClient}>
          <AuthContext.Provider value={{ status: "authenticated", session: OWNER, ready: true, signOut: async () => {}, landing: false, clearLanding: () => {} }}>
            <I18nProvider>
              <RouterProvider router={router} />
            </I18nProvider>
          </AuthContext.Provider>
        </QueryClientProvider>,
      );
    });
    await settle();
    expect(byTestId(container, "ai-chat")).not.toBeNull();
    expect(byTestId(container, "ai-chat-head")).toBeNull();
    expect(byTestId(container, "ai-history-toggle")).toBeNull();
    expect(byTestId(container, "kb-new-chat")).toBeNull();
    expect(byTestId(container, "page-title")).not.toBeNull();
    await act(async () => {
      root.unmount();
    });

    // Panel mode (AI side drawer) inside OpenBotShellContext must keep its header and history toggle.
    const panelContainer = document.createElement("div") as unknown as FakeElement;
    document.body.appendChild(panelContainer as unknown as Node);
    const panelRoot = createRoot(panelContainer as unknown as Element);
    const panelRouter = createRouter({
      routeTree: rootRoute.addChildren([
        createRoute({
          getParentRoute: () => rootRoute,
          path: "/ai",
          component: () => (
            <OpenBotShellContext.Provider value={true}>
              <AiChat variant="panel" onClose={() => {}} />
            </OpenBotShellContext.Provider>
          ),
        }),
      ]),
      history: createMemoryHistory({ initialEntries: ["/ai"] }),
    });
    await act(async () => {
      panelRoot.render(
        <QueryClientProvider client={queryClient}>
          <AuthContext.Provider value={{ status: "authenticated", session: OWNER, ready: true, signOut: async () => {}, landing: false, clearLanding: () => {} }}>
            <I18nProvider>
              <RouterProvider router={panelRouter} />
            </I18nProvider>
          </AuthContext.Provider>
        </QueryClientProvider>,
      );
    });
    await settle();
    expect(byTestId(panelContainer, "ai-chat-head")).not.toBeNull();
    expect(byTestId(panelContainer, "ai-history-toggle")).not.toBeNull();
    expect(byTestId(panelContainer, "kb-new-chat")).not.toBeNull();
    await act(async () => {
      panelRoot.unmount();
    });
  });

  it("clears ephemeral All-in-One composer result cards and pending errors when switching active bot or thread", async () => {
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const rootRoute = createRootRoute({ component: () => <Outlet /> });
    const aiRoute = createRoute({
      getParentRoute: () => rootRoute,
      path: "/ai",
      component: () => <AiChat variant="page" />,
    });
    const router = createRouter({
      routeTree: rootRoute.addChildren([aiRoute]),
      history: createMemoryHistory({ initialEntries: ["/ai"] }),
    });
    const container = document.createElement("div") as unknown as FakeElement;
    document.body.appendChild(container as unknown as Node);
    const root = createRoot(container as unknown as Element);
    setActiveBotId("bot-alpha");
    await act(async () => {
      root.render(
        <QueryClientProvider client={queryClient}>
          <AuthContext.Provider value={{ status: "authenticated", session: OWNER, ready: true, signOut: async () => {}, landing: false, clearLanding: () => {} }}>
            <I18nProvider>
              <RouterProvider router={router} />
            </I18nProvider>
          </AuthContext.Provider>
        </QueryClientProvider>,
      );
    });
    await settle();

    // Trigger a scan error and verify the next thread never inherits it.
    const flowInput = byTestId(container, "composer-flow-input")!;
    (flowInput as unknown as { click?: () => void }).click = () => {};
    const plusBtn = byTestId(container, "composer-plus")!;
    await fire(plusBtn, "onClick");
    const ocrAction = byTestId(container, "composer-action-ocr")!;
    await fire(ocrAction, "onClick");
    const badFile = new File(["not-an-image"], "note.txt", { type: "text/plain" });
    await fire(flowInput, "onChange", { target: { files: [badFile], value: "note.txt" } });
    await settle();
    expect(byTestId(container, "composer-flow-error")).not.toBeNull();

    // Switching active bot must immediately clear the ephemeral composer card.
    await act(async () => {
      setActiveBotId("bot-beta");
    });
    await settle();
    expect(byTestId(container, "composer-flow-error")).toBeNull();

    // The next bot owns a fresh composer and file input.
    const nextInput = byTestId(container, "composer-flow-input")!;
    Object.assign(nextInput, { click() {} });
    await fire(byTestId(container, "composer-plus")!, "onClick");
    await fire(byTestId(container, "composer-action-ocr")!, "onClick");
    await fire(nextInput, "onChange", { target: { files: [badFile], value: "note.txt" } });
    await settle();
    expect(byTestId(container, "composer-flow-error")).not.toBeNull();

    await act(async () => {
      window.dispatchEvent(new CustomEvent("obserp:ai-new-chat", { cancelable: true }));
    });
    await settle();
    expect(byTestId(container, "composer-flow-error")).toBeNull();

    setActiveBotId(null);
    await act(async () => {
      root.unmount();
    });
  });
});
