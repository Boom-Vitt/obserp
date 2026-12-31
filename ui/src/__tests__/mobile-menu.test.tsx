import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, createElement, type ReactNode } from "react";
import { afterAll, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { AuthContext, type SessionInfo } from "../components/AuthGate";
import { railLinks } from "../components/AppShell";
import { buildAccess } from "../lib/access";
import { I18nProvider } from "../lib/i18n";
import { MenuPage } from "../routes/menu";
import { byTestId, FakeDocument, FakeElement } from "./fakeDom";

const navigateMock = vi.fn();
const setModeMock = vi.fn();

vi.mock("@tanstack/react-router", () => ({
  Link: ({ to, children, ...rest }: { to: string; children?: ReactNode }) => createElement("a", { href: to, ...rest }, children),
  useNavigate: () => navigateMock,
}));

vi.mock("../components/DisplayModeProvider", () => ({
  useDisplayMode: () => ({ mode: "2d", setMode: setModeMock }),
}));

vi.mock("../components/ToastProvider", () => ({
  useToast: () => ({ pushToast: vi.fn() }),
}));

vi.mock("../components/BrandMarks", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../components/BrandMarks")>();
  return {
    ...actual,
    fetchWorkspaceBrand: vi.fn(async () => ({
      org_id: "org-a",
      org_name: "Demo Clinic",
      has_logo: false,
      role: "owner",
    })),
  };
});

vi.mock("../lib/menu", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../lib/menu")>();
  return {
    ...actual,
    fetchMenuPins: vi.fn(async () => []),
    saveMenuPins: vi.fn(async (keys: string[]) => keys),
  };
});

const EMOJI_RE = /[\u{1F300}-\u{1FAFF}\u2600-\u27BF]/u;

describe("MenuPage (OpenBot mobile, zero 3D on mobile)", () => {
  let doc: FakeDocument;
  let win: EventTarget & Record<string, unknown>;
  let createRoot: typeof import("react-dom/client").createRoot;
  let mobileViewport = false;

  beforeAll(async () => {
    doc = new FakeDocument();
    win = Object.assign(new EventTarget() as EventTarget & Record<string, unknown>, {
      document: doc,
      HTMLIFrameElement: class {},
      innerWidth: 1280,
      matchMedia: (query: string) => ({
        matches: query.includes("max-width: 768px") ? mobileViewport : false,
        media: query,
        addEventListener: () => {},
        removeEventListener: () => {},
        addListener: () => {},
        removeListener: () => {},
      }),
    });
    doc.defaultView = win;
    vi.stubGlobal("window", win);
    vi.stubGlobal("document", doc);
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    ({ createRoot } = await import("react-dom/client"));
  });

  beforeEach(() => {
    delete win.obserpNativeAndroid;
    delete win.webkit;
    mobileViewport = false;
    win.innerWidth = 1280;
  });

  afterAll(() => vi.unstubAllGlobals());

  const ownerSession: SessionInfo = {
    authenticated: true,
    org_id: "org-a",
    user_id: "user-a",
    session_id: "s-1",
    role: "owner",
    roles: ["owner"],
  };

  async function mountMenu(session: SessionInfo = ownerSession) {
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    qc.setQueryData(["workspace", "brand"], {
      org_id: session.org_id ?? "org-a",
      org_name: "Demo Clinic",
      has_logo: false,
      role: session.role ?? "owner",
    });
    qc.setQueryData(["workspace", "menu-pins", session.org_id, session.user_id], []);
    const container = doc.body.appendChild(doc.createElement("div"));
    const root = createRoot(container as unknown as HTMLElement);
    await act(async () => {
      root.render(
        createElement(
          QueryClientProvider,
          { client: qc },
          createElement(
            AuthContext.Provider,
            { value: { status: "authenticated", ready: true, session, signOut: async () => {}, landing: false, clearLanding: () => {} } },
            createElement(I18nProvider, null, createElement(MenuPage)),
          ),
        ),
      );
    });
    return { container, root, qc };
  }

  const click = async (el: FakeElement | null) => {
    const key = Object.keys(el!).find((k) => k.startsWith("__reactProps$"))!;
    await act(async () => (el as unknown as Record<string, { onClick: () => void }>)[key].onClick());
  };

  it("hides 3D Campus on native mobile shell and renders official ObserpBrandMark + OpenBot hub with zero emojis", async () => {
    win.obserpNativeAndroid = {};
    mobileViewport = true;
    win.innerWidth = 390;

    const { container, root } = await mountMenu();

    expect(byTestId(container, "menu-3d-campus")).toBeNull();
    const mark = byTestId(container, "menu-brandmark");
    expect(mark).not.toBeNull();
    expect(mark?.getAttribute("src")).toBe("/brandmark.png");
    expect(byTestId(container, "page-title")?.textContent).toBe("เมนูและเครื่องมือ");

    // Quick TH/EN toggle in header
    const localeBtn = byTestId(container, "menu-head-locale");
    expect(localeBtn).not.toBeNull();
    await click(localeBtn);
    expect(byTestId(container, "page-title")?.textContent).toBe("Tools & Menu");

    // OpenBot hero cards
    expect(byTestId(container, "menu-workspace-hub")).not.toBeNull();
    expect(byTestId(container, "menu-hub-ai")?.getAttribute("href")).toBe("/ai");
    expect(byTestId(container, "menu-hub-factory")?.getAttribute("href")).toBe("/data-factory");
    // AI quick tools now live in the chat composer's + menu, not on /menu.
    expect(byTestId(container, "menu-ai-functions")).toBeNull();

    // Zero emojis anywhere in rendered UI text
    expect(EMOJI_RE.test(container.textContent)).toBe(false);

    await act(async () => root.unmount());
  });

  it("hides 3D Campus on narrow mobile web viewports (<= 768px) even without the native bridge", async () => {
    mobileViewport = true;
    win.innerWidth = 375;

    const { container, root } = await mountMenu();
    expect(byTestId(container, "menu-3d-campus")).toBeNull();
    await act(async () => root.unmount());
  });

  it("keeps 3D Campus available on desktop browsers (> 768px, non-native)", async () => {
    mobileViewport = false;
    win.innerWidth = 1280;

    const { container, root } = await mountMenu();
    expect(byTestId(container, "menu-3d-campus")).not.toBeNull();
    await act(async () => root.unmount());
  });

  it("uses the signed-in IT role for desktop menu links and hides denied entries from members", async () => {
    for (const roles of [["technology_ops"], ["member"]]) {
      const { container, root } = await mountMenu({ ...ownerSession, role: "member", roles, permissions: [] });
      expect(!!byTestId(container, "menu-hub-factory")).toBe(roles.includes("technology_ops"));
      expect(byTestId(container, "menu-item-remote")).toBeNull();
      await act(async () => root.unmount());
    }
  });

  it("promotes /acl directly into RAIL_LINKS after /data-factory for owner/IT and hides it for ordinary staff", () => {
    const ownerRail = railLinks(buildAccess({ role: "owner", roles: ["owner"], permissions: [] }), false).map((l) => l.to);
    expect(ownerRail).toContain("/acl");
    expect(ownerRail.indexOf("/acl")).toBe(ownerRail.indexOf("/data-factory") + 1);

    const ownerMobileRail = railLinks(buildAccess({ role: "owner", roles: ["owner"], permissions: [] }), true).map((l) => l.to);
    expect(ownerMobileRail).toContain("/acl");
    expect(ownerMobileRail).not.toContain("/reminders");

    const itRail = railLinks(buildAccess({ role: "technology_ops", roles: ["technology_ops"], permissions: ["assistant:access"] }), true).map((l) => l.to);
    expect(itRail).toContain("/acl");

    const staffRail = railLinks(buildAccess({ role: "member", roles: ["member"], permissions: ["assistant:access", "dashboard:access"] }), true).map((l) => l.to);
    expect(staffRail).not.toContain("/acl");
  });
});
