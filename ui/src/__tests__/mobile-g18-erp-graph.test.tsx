import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, StrictMode, type ReactNode } from "react";
import { readFileSync } from "node:fs";
import { afterEach, describe, expect, it, vi } from "vitest";
import { AuthContext } from "../components/AuthGate";
import { ToastProvider } from "../components/ToastProvider";
import { RecordView } from "../components/RecordView";
import LazyPdfPreview from "../components/LazyPdfPreview";
import { MobileBranchPicker } from "../components/MobileBranchPicker";
import { MobileInvoiceList } from "../components/finance/MobileInvoiceList";
import { OperationsTab } from "../components/erp-suite/OperationsTab";
import { getFixtureErpOverview } from "../components/erp-suite/fixtures";
import {
  graphDragSlop,
  graphNodeHitRadius,
  pinchStep,
  TOUCH_DRAG_SLOP_PX,
  TOUCH_HIT_RADIUS_PX,
} from "../components/ai/DataFactoryGraphView";
import { I18nProvider } from "../lib/i18n";
import { REVEAL_AMOUNTS, setSessionFlag } from "../lib/mobileHome";
import { readStoredPreference, ThemeProvider, THEME_STORAGE_KEY, useTheme } from "../lib/theme";
import { CrmPage, DealsPage } from "../routes/commercial";
import { ErpHubPage } from "../routes/erp-hub";
import KbManagePage from "../routes/kb-manage";
import { SharedDomainPage } from "../routes/SharedDomainPage";
import { byTestId, FakeDocument, FakeElement, fire, settle, type FakeNode } from "./fakeDom";

vi.mock("@tanstack/react-router", async (original) => ({
  ...(await original<typeof import("@tanstack/react-router")>()),
  Link: ({ children, ...rest }: { children: ReactNode } & Record<string, unknown>) => <a {...rest}>{children}</a>,
  useRouter: () => null,
  useRouterState: () => "/erp",
}));

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

function allElements(node: FakeNode): FakeElement[] {
  return node.childNodes.flatMap((c) => (c instanceof FakeElement ? [c, ...allElements(c)] : []));
}

let unmountActive: (() => void) | undefined;

afterEach(async () => {
  await act(async () => unmountActive?.());
  unmountActive = undefined;
  setSessionFlag(REVEAL_AMOUNTS, false);
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

async function mountPage(
  node: ReactNode,
  opts: {
    respond?: (url: string, init?: RequestInit) => Response | Promise<Response>;
    session?: Record<string, unknown>;
    search?: string;
    innerWidth?: number;
    nativeShell?: boolean;
    strictMode?: boolean;
    withPortalHost?: boolean;
    setup?: (win: Record<string, unknown>, doc: FakeDocument, client: QueryClient) => void;
  } = {},
) {
  const doc = new FakeDocument();
  const portalHost = opts.withPortalHost ? (doc.body.appendChild(doc.createElement("div")) as FakeElement) : null;
  if (portalHost) portalHost.setAttribute("id", "cl-portal-root");
  Object.assign(doc, {
    getElementById: (id: string) => (id === "cl-portal-root" ? portalHost : null),
    querySelector: () => null,
  });

  const mem = new Map<string, string>();
  const storage = {
    getItem: (k: string) => mem.get(k) ?? null,
    setItem: (k: string, v: string) => mem.set(k, v),
    removeItem: (k: string) => mem.delete(k),
  };

  const win = Object.assign(new EventTarget(), {
    document: doc,
    HTMLIFrameElement: class {},
    location: { origin: "http://127.0.0.1:3000", hostname: "127.0.0.1", search: opts.search ?? "" },
    localStorage: storage,
    sessionStorage: storage,
    innerWidth: opts.innerWidth ?? 390,
    innerHeight: 844,
    setTimeout,
    clearTimeout,
    setInterval,
    clearInterval,
    requestAnimationFrame: (cb: FrameRequestCallback) => setTimeout(() => cb(0), 0),
    cancelAnimationFrame: clearTimeout,
    ...(opts.nativeShell
      ? { webkit: { messageHandlers: { obserpNative: { postMessage: vi.fn() } } } }
      : {}),
  }) as unknown as Record<string, unknown>;
  doc.defaultView = win;
  Object.assign(doc.documentElement, { dataset: {} });

  const fetcher = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) =>
    opts.respond ? opts.respond(String(input), init) : json({ items: [] }),
  );

  for (const [k, v] of Object.entries({
    window: win,
    document: doc,
    IS_REACT_ACT_ENVIRONMENT: true,
    fetch: fetcher,
    localStorage: storage,
    sessionStorage: storage,
    HTMLElement: FakeElement,
    Element: FakeElement,
    ShadowRoot: class {},
    navigator: { userAgent: "vitest" },
    requestAnimationFrame: win.requestAnimationFrame,
    cancelAnimationFrame: win.cancelAnimationFrame,
  })) {
    vi.stubGlobal(k, v);
  }

  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  opts.setup?.(win, doc, client);

  const { createRoot } = await import("react-dom/client");
  const container = doc.body.appendChild(doc.createElement("div")) as FakeElement;
  const root = createRoot(container as unknown as Element);
  unmountActive = () => {
    root.unmount();
    client.clear();
  };

  const session = {
    authenticated: true,
    email: "owner@example.com",
    role: "owner",
    permissions: ["*"],
    inbox_access: true,
    ...opts.session,
  };

  const tree = (
    <QueryClientProvider client={client}>
      <AuthContext.Provider
        value={{
          status: "authenticated",
          ready: true,
          session: session as never,
          signOut: async () => {},
          landing: false,
          clearLanding: () => {},
        }}
      >
        <I18nProvider>
          <ToastProvider>{node}</ToastProvider>
        </I18nProvider>
      </AuthContext.Provider>
    </QueryClientProvider>
  );

  await act(async () => {
    root.render(opts.strictMode ? <StrictMode>{tree}</StrictMode> : tree);
  });
  await settle();

  return { container, portalHost, doc, win, client, fetcher };
}

describe("G18 Wave 4 — CRM & Deals mobile polish", () => {
  it("renders Channels setup on native mobile when ?tab=channels instead of looping back to Settings", async () => {
    const { container } = await mountPage(<CrmPage />, {
      nativeShell: true,
      search: "?tab=channels",
      respond: (url) => {
        if (url.includes("/api/v2/commercial/inbox/overview")) {
          return json({
            meta: { connected: false, channels: [] },
            callback_urls: { tailscale: "https://example.ts.net/callback", custom: "" },
            threads: [],
          });
        }
        return json({ items: [] });
      },
    });
    const tabs = allElements(container).filter((el) => el.getAttribute("role") === "tab");
    expect(tabs.length).toBeGreaterThanOrEqual(2);
    expect(container.textContent).not.toContain("ผู้ดูแลสามารถผูกเพจได้ที่เมนูตั้งค่า");
  });

  it("renders outgoing CRM observer bubble metadata with inherited contrast, 44px filter pills, and ShellPortal backdrop", async () => {
    const { container, portalHost } = await mountPage(<CrmPage />, {
      nativeShell: true,
      withPortalHost: true,
      respond: (url) => {
        if (url.includes("/api/v2/commercial/inbox/overview")) {
          return json({
            meta: { connected: true, channels: [{ id: "ch-1", platform: "facebook", active: true }] },
            threads: [
              {
                id: "th-1",
                title: "Order inquiry",
                display_name: "Somchai",
                platform: "facebook",
                status: "open",
                unread: false,
                last_message: "Hello",
              },
            ],
          });
        }
        if (url.includes("/api/v2/commercial/inbox/thread")) {
          return json({
            thread: { id: "th-1", title: "Order inquiry", status: "open" },
            messages: [
              { id: "m-1", direction: "in", body: "Hi", happened_at: "2026-12-15T00:00:00Z" },
              { id: "m-2", direction: "out", body: "Sure!", happened_at: "2026-12-15T00:01:00Z" },
            ],
          });
        }
        return json({ items: [], data: { segments: [] } });
      },
    });

    const filterBtns = allElements(container).filter(
      (el) => el.nodeName === "BUTTON" && (el.textContent === "ทั้งหมด" || el.textContent === "open"),
    );
    expect(filterBtns.length).toBeGreaterThan(0);
    for (const btn of filterBtns) {
      expect(parseFloat(String(btn.style.minHeight))).toBeGreaterThanOrEqual(44);
    }

    const threadBtn = allElements(container).find(
      (el) => el.nodeName === "BUTTON" && el.textContent.includes("Somchai"),
    )!;
    expect(threadBtn).toBeTruthy();
    await fire(threadBtn, "onClick");

    expect(portalHost).toBeTruthy();
    const portalEls = allElements(portalHost!);
    const backdrop = portalEls.find((el) => (el.getAttribute("class") ?? "").includes("cl-modal-backdrop"));
    expect(backdrop).toBeTruthy();

    const outBubble = portalEls.find((el) => (el.getAttribute("class") ?? "").includes("cl-exec-msg-user"));
    expect(outBubble).toBeTruthy();
    const metaEl = allElements(outBubble!)[0];
    expect(metaEl.getAttribute("class") ?? "").toContain("opacity-80");
    expect(metaEl.getAttribute("class") ?? "").not.toContain("text-[var(--muted-ink)]");
  });

  it("defaults DealsPage viewMode to table on narrow mobile viewports (<=768px)", async () => {
    const { container } = await mountPage(<DealsPage />, {
      innerWidth: 390,
      respond: () => json({ items: [{ id: "d-1", title: "Enterprise Renewal", stage: "proposal", value_satang: 500000 }] }),
    });
    const tableBtn = allElements(container).find(
      (el) => el.nodeName === "BUTTON" && el.textContent.includes("ตาราง"),
    );
    expect(tableBtn?.getAttribute("class") ?? "").toContain("cl-btn-primary");
  });
});

describe("G18 Wave 4 — MobileInvoiceList amount reveal toggle", () => {
  it("masks amounts when REVEAL_AMOUNTS is off and reveals real amounts when enabled", async () => {
    const invoices = [
      {
        id: "inv-1",
        doc_no: "INV-2026-12-000123",
        client_name: "บริษัท ทดสอบ จำกัด",
        net_satang: 123450,
        status: "issued",
        due_date: "2026-12-31",
      },
    ];
    const { container } = await mountPage(<MobileInvoiceList invoices={invoices} onOpen={() => {}} />);

    const findAmount = () =>
      allElements(container).find((el) => (el.getAttribute("class") ?? "").includes("cl-minv-amount"))!;

    expect(findAmount().textContent).toBe("฿•••••");
    expect(findAmount().getAttribute("aria-label")).toBe("ยอดเงินถูกซ่อน");

    await act(async () => {
      setSessionFlag(REVEAL_AMOUNTS, true);
    });
    expect(findAmount().textContent).toBe("฿1,234.50");
    expect(findAmount().getAttribute("aria-label")).toBeNull();

    await act(async () => {
      setSessionFlag(REVEAL_AMOUNTS, false);
    });
    expect(findAmount().textContent).toBe("฿•••••");
  });
});

describe("G18 Wave 4 — StrictMode native <dialog> safety & sticky 44px X close", () => {
  function installStrictDialogProto() {
    const proto = FakeElement.prototype as FakeElement & {
      open?: boolean;
      showModal?: () => void;
      close?: () => void;
    };
    const prevShow = proto.showModal;
    const prevClose = proto.close;
    const calls = { show: 0, close: 0 };
    proto.showModal = function (this: FakeElement & { open?: boolean }) {
      calls.show += 1;
      if (this.open) {
        const err = new Error("Failed to execute 'showModal' on 'HTMLDialogElement': The element already has an 'open' attribute.");
        err.name = "InvalidStateError";
        throw err;
      }
      this.open = true;
    };
    proto.close = function (this: FakeElement & { open?: boolean }) {
      calls.close += 1;
      this.open = false;
    };
    return {
      calls,
      restore: () => {
        proto.showModal = prevShow;
        proto.close = prevClose;
      },
    };
  }

  it("mounts RecordView under StrictMode without InvalidStateError and renders a 44px sticky close button", async () => {
    const guard = installStrictDialogProto();
    try {
      const { container } = await mountPage(
        <RecordView onClose={() => {}} fields={[{ label: "ชื่อ", value: "บริษัท ตัวอย่าง" }]} />,
        { strictMode: true },
      );
      const dialog = byTestId(container, "record-view") as (FakeElement & { open?: boolean }) | null;
      expect(dialog?.open).toBe(true);
      expect(guard.calls.show).toBeGreaterThanOrEqual(2);
      const closeBtn = allElements(dialog!).find((el) => el.nodeName === "BUTTON")!;
      expect(parseFloat(String(closeBtn.style.minHeight))).toBeGreaterThanOrEqual(44);
      expect(parseFloat(String(closeBtn.style.minWidth))).toBeGreaterThanOrEqual(44);
    } finally {
      guard.restore();
    }
  });

  it("mounts SharedDomainPage SelectedRecord dialog under StrictMode without InvalidStateError", async () => {
    const guard = installStrictDialogProto();
    try {
      const { container } = await mountPage(
        <SharedDomainPage
          routeKey="vendors"
          endpoint="/api/v2/finance/vendors"
          columns={[{ key: "name", label: "Name" }]}
        />,
        {
          strictMode: true,
          respond: () => json({ items: [{ id: "v-1", name: "Acme Co." }] }),
        },
      );
      const selectBtn = allElements(container).find(
        (el) => el.nodeName === "BUTTON" && el.textContent.includes("เลือกแถว"),
      )!;
      await fire(selectBtn, "onClick");
      const checkbox = allElements(container).find(
        (el) => el.nodeName === "INPUT" && ((el as FakeElement & { type?: string }).type === "checkbox" || el.getAttribute("type") === "checkbox"),
      )!;
      await fire(checkbox, "onChange", { currentTarget: { checked: true } });
      const reviewBtn = allElements(container).find(
        (el) => el.nodeName === "BUTTON" && el.textContent.includes("ตรวจรายการที่เลือก"),
      )!;
      await fire(reviewBtn, "onClick");

      const dialog = allElements(container).find((el) => el.nodeName === "DIALOG") as (FakeElement & { open?: boolean }) | undefined;
      expect(dialog?.open).toBe(true);
      const xBtn = allElements(dialog!).find(
        (el) => el.nodeName === "BUTTON" && el.getAttribute("aria-label") === "ปิด",
      );
      expect(xBtn).toBeTruthy();
      expect(parseFloat(String(xBtn?.style.minHeight))).toBeGreaterThanOrEqual(44);
    } finally {
      guard.restore();
    }
  });

  it("mounts OperationsTab TicketDialog under StrictMode without InvalidStateError and closes on backdrop click", async () => {
    const guard = installStrictDialogProto();
    try {
      const data = getFixtureErpOverview().operations;
      const ticket = { ...data.helpdesk_tickets[0], ticket_no: "HD-1", status: "OPEN" as const, subject: "Printer jam", department: "IT" };
      const { container } = await mountPage(
        <OperationsTab data={{ ...data, helpdesk_tickets: [ticket] }} />,
        {
          strictMode: true,
          session: { permissions: ["tickets:access", "tickets:edit"] },
        },
      );
      const openBtn = byTestId(container, "helpdesk-resolve-HD-1")!;
      await fire(openBtn, "onClick");

      const dialog = allElements(container).find((el) => el.nodeName === "DIALOG") as (FakeElement & { open?: boolean }) | undefined;
      expect(dialog?.open).toBe(true);
      const xBtn = allElements(dialog!).find(
        (el) => el.nodeName === "BUTTON" && (el.getAttribute("aria-label") === "ปิด" || el.getAttribute("aria-label") === "Close"),
      );
      expect(xBtn).toBeTruthy();
      expect(parseFloat(String(xBtn?.style.minHeight))).toBeGreaterThanOrEqual(44);

      await fire(dialog!, "onClick", { target: dialog, currentTarget: dialog });
      expect(dialog?.open).toBe(false);
    } finally {
      guard.restore();
    }
  });
});

describe("G18 Wave 4 — DataFactoryGraphView touch hit radius & pinch-zoom helpers", () => {
  it("enforces >=22px touch hit radius, 12px touch drag slop, and accurate pinch-zoom geometry", () => {
    expect(TOUCH_HIT_RADIUS_PX).toBeGreaterThanOrEqual(22);
    expect(TOUCH_DRAG_SLOP_PX).toBe(12);
    expect(graphNodeHitRadius(3, 0.5, "touch")).toBeGreaterThanOrEqual(22);
    expect(graphNodeHitRadius(30, 1, "touch")).toBeGreaterThanOrEqual(34);
    expect(graphNodeHitRadius(3, 0.5, "mouse")).toBe(10);
    expect(graphDragSlop("touch")).toBe(12);
    expect(graphDragSlop("mouse")).toBe(4);

    const step = pinchStep({ x: 100, y: 200 }, { x: 200, y: 200 }, 50);
    expect(step.dist).toBe(100);
    expect(step.cx).toBe(150);
    expect(step.cy).toBe(200);
    expect(step.factor).toBeCloseTo(2);
  });
});

describe("G18 Wave 4 — Native theme boot sync", () => {
  it("honors window.__obserpThemeMode and Android getThemeMode() on cold boot without wiping", async () => {
    const store = new Map<string, string>();
    const setThemeMode = vi.fn();
    const postMessage = vi.fn();
    vi.stubGlobal("window", {
      __obserpThemeMode: "light",
      localStorage: {
        getItem: (k: string) => store.get(k) ?? null,
        setItem: (k: string, v: string) => store.set(k, v),
      },
    });
    expect(readStoredPreference()).toBe("light");

    vi.stubGlobal("window", {
      localStorage: {
        getItem: (k: string) => store.get(k) ?? null,
        setItem: (k: string, v: string) => store.set(k, v),
      },
      obserpNativeAndroid: { getThemeMode: () => "dark", setThemeMode },
    });
    expect(readStoredPreference()).toBe("dark");

    function Probe() {
      const { preference, resolvedTheme } = useTheme();
      return <span data-testid="theme-probe">{preference}:{resolvedTheme}</span>;
    }

    const { container } = await mountPage(
      <ThemeProvider>
        <Probe />
      </ThemeProvider>,
      {
        nativeShell: true,
        setup: (win) => {
          win.__obserpThemeMode = "light";
          win.webkit = { messageHandlers: { obserpNative: { postMessage } } };
          win.obserpNativeAndroid = { getThemeMode: () => "light", setThemeMode };
        },
      },
    );
    expect(byTestId(container, "theme-probe")?.textContent).toBe("light:light");
    expect(setThemeMode).toHaveBeenCalledWith("light");
    expect(postMessage).toHaveBeenCalledWith(expect.objectContaining({ action: "setTheme", preference: "light", resolved: "light" }));
    expect(window.localStorage.getItem(THEME_STORAGE_KEY)).toBe("light");
  });
});

describe("G18 Wave 4 — Portals, ERP Hub touch targets, KB Manage & Settings dark borders", () => {
  it("portals LazyPdfPreview and renders Thai i18n labels", async () => {
    const { portalHost } = await mountPage(
      <LazyPdfPreview
        title="รายงาน"
        docNo="INV-1"
        subtotalBaht="100.00"
        vatBaht="7.00"
        whtBaht="3.00"
        netBaht="104.00"
        onClose={() => {}}
      />,
      { withPortalHost: true },
    );
    expect(byTestId(portalHost!, "pdf-preview-modal")).toBeTruthy();
    expect(portalHost!.textContent).toContain("ปิด");
    expect(portalHost!.textContent).toContain("ภาษีมูลค่าเพิ่ม");
  });

  it("portals MobileBranchPicker backdrop into #cl-portal-root", async () => {
    const { portalHost } = await mountPage(
      <MobileBranchPicker
        view={{
          roots: [],
          sites: [{ code: "HQ", name: "สำนักงานใหญ่", selectable: true }],
          selectedId: "HQ",
          selection: "none",
          remembered: false,
          switching: false,
          select: () => {},
        }}
        orgName="Test Org"
        sessionId="s-1"
        canSeeAll={true}
        canSeeFinance={false}
        forced={false}
        onClose={() => {}}
      />,
      { withPortalHost: true },
    );
    expect(byTestId(portalHost!, "branch-picker")).toBeTruthy();
  });

  it("gives ErpHubPage group accordion toggle buttons min-height 44px", async () => {
    const { container } = await mountPage(<ErpHubPage />);
    const toggles = allElements(container).filter((el) =>
      (el.getAttribute("data-testid") ?? "").startsWith("erp-group-toggle-"),
    );
    expect(toggles.length).toBeGreaterThan(0);
    for (const btn of toggles) {
      expect(parseFloat(String(btn.style.minHeight))).toBeGreaterThanOrEqual(44);
    }
  });

  it("renders KbManagePage inside <section> (no nested <main>), handles onEdit error, and auto-starts voice on kb-new-voice", async () => {
    let failArticle = true;
    const { container } = await mountPage(<KbManagePage />, {
      respond: (url) => {
        if (url === "/api/v2/kb/manage/context") {
          return json({
            permissions: ["kb:author"],
            departments: [{ id: "d1", name: "Ops" }],
            audience: { departments: [], branches: [], roles: ["member"], reviewers: [] },
          });
        }
        if (url === "/api/v2/kb/manage/articles") {
          return json({
            articles: [
              {
                id: "a1",
                title: "SOP 1",
                category: "ops",
                tags: [],
                status: "draft",
                department_id: "d1",
                confidentiality: "general",
                audience_everyone: true,
                audience_roles: [],
                audience_department_ids: [],
                audience_branch_codes: [],
                review_note: null,
                version: 1,
                updated_at: "2026-12-15T00:00:00Z",
              },
            ],
          });
        }
        if (url === "/api/v2/kb/manage/articles/a1" && failArticle) {
          return json({ error: "boom" }, 500);
        }
        return json([]);
      },
    });
    const root = byTestId(container, "kb-manage")!;
    expect(root.nodeName).toBe("SECTION");
    expect(allElements(container).filter((el) => el.nodeName === "MAIN")).toHaveLength(0);

    const titleBtn = allElements(container).find(
      (el) => el.nodeName === "BUTTON" && el.textContent.includes("SOP 1"),
    )!;
    await fire(titleBtn, "onClick");
    const editBtn = byTestId(container, "kb-edit")!;
    await fire(editBtn, "onClick");
    expect(byTestId(container, "kb-error")?.textContent).toBeTruthy();

    failArticle = false;
    const voiceBtnClick = vi.fn();
    const origCreate = FakeDocument.prototype.createElement;
    vi.spyOn(FakeDocument.prototype, "createElement").mockImplementation(function (this: FakeDocument, tag: string) {
      const el = origCreate.call(this, tag);
      if (tag === "form") {
        (el as FakeElement & { querySelector?: (sel: string) => unknown }).querySelector = (sel: string) =>
          sel.includes("voice-to-kb-btn") ? { disabled: false, getAttribute: () => "false", click: voiceBtnClick } : null;
      }
      return el;
    });
    await fire(byTestId(container, "kb-new-voice")!, "onClick");
    expect(voiceBtnClick).toHaveBeenCalledTimes(1);
  });

  it("uses semantic danger token and dark-safe border token in ops settings local AI cards", () => {
    const src = readFileSync(new URL("../routes/ops/index.tsx", import.meta.url), "utf8");
    expect(src).not.toContain("text-red-600");
    expect(src).toContain("text-[var(--danger)]");
    expect(src.match(/rounded border border-\[var\(--border\)\]/g)?.length ?? 0).toBeGreaterThanOrEqual(4);
  });
});
