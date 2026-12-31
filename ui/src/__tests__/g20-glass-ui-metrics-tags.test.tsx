import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, createElement, type ReactNode } from "react";
import { readFileSync } from "node:fs";
import { afterEach, describe, expect, it, vi } from "vitest";
import { AppShell, railLinks, resolveRoleIdentity } from "../components/AppShell";
import { AuthContext, type SessionInfo } from "../components/AuthGate";
import AiChat, { extractAnswerMetrics } from "../components/ai/AiChat";
import { contrastRatio } from "../components/ai/dataFactoryGraphModel";
import { MetricStrip, type MetricItem } from "../components/ui/MetricStrip";
import { buildAccess } from "../lib/access";
import { botsQueryKey, canManageBots, type AiBot, type ListBotsResponse } from "../lib/aiBotsApi";
import { I18nProvider } from "../lib/i18n";
import { ToastProvider } from "../components/ToastProvider";
import { HomeKpis } from "../routes/dashboard";
import { ErpHubPage } from "../routes/erp-hub";
import { byTestId, FakeDocument, FakeElement, settle } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

vi.mock("../lib/theme", () => ({ useTheme: () => ({ resolvedTheme: "light", toggleTheme: vi.fn() }) }));
vi.mock("../components/three/webgl", () => ({ supportsWebGL2: () => false }));
vi.mock("../components/DisplayModeProvider", () => ({
  useDisplayMode: () => ({ preferred: "2d", status: "ready", setMode: vi.fn() }),
}));

const routeMock = vi.fn(() => "/ai");
vi.mock("@tanstack/react-router", async (original) => ({
  ...(await original<typeof import("@tanstack/react-router")>()),
  Link: ({ to, children, ...rest }: { to?: string; children?: ReactNode } & Record<string, unknown>) =>
    createElement("a", { href: to, ...rest }, children),
  useRouterState: () => routeMock(),
  useNavigate: () => vi.fn(async () => {}),
  useSearch: () => ({}),
}));

const EMOJI_RE = /[\u{1F300}-\u{1FAFF}\u2600-\u27BF]/u;

const styles = (file: string) => readFileSync(new URL(`../styles/${file}.css`, import.meta.url), "utf8");

function ruleBlock(css: string, selector: string): string {
  const clean = css.replace(/\/\*[\s\S]*?\*\//g, "");
  return Array.from(clean.matchAll(/([^{}]+)\{([^{}]+)\}/g))
    .filter(([, selectors]) =>
      selectors
        .split(",")
        .map((s) => s.trim().replace(/\s+/g, " "))
        .includes(selector),
    )
    .map(([, , body]) => body)
    .join("\n");
}

function themeToken(block: string, name: string): string {
  const m = block.match(new RegExp(`${name}:\\s*([^;]+);`));
  if (!m) throw new Error(`Missing CSS token ${name}`);
  return m[1].trim();
}

function parseAlpha(rgba: string): number {
  const m = rgba.match(/rgba?\([^,]+,[^,]+,[^,]+,\s*([0-9.]+)\s*\)/) ?? rgba.match(/\/\s*([0-9.]+)(%?)\s*\)/);
  if (!m) throw new Error(`Cannot parse alpha from ${rgba}`);
  const val = Number(m[1]);
  return m[2] === "%" ? val / 100 : val;
}

const sampleBot: AiBot = {
  id: "bot-main",
  org_id: "org-1",
  name: "ERP Assistant",
  description: "Main assistant",
  icon_key: "bot",
  color_hex: "#d97706",
  soul_md: "# Persona",
  visibility: "org",
  is_system_default: true,
  tools: [],
  effective_tools: [],
  rag_scope: {},
  memory_enabled: true,
  revision: 1,
  pinned: true,
  sort_order: 0,
  can_manage: false,
  memory_count: 0,
};

afterEach(() => {
  routeMock.mockReturnValue("/ai");
  vi.restoreAllMocks();
});

describe("G20 W1-B: Glass UI tokens, geometry, 120Hz performance & WCAG AA contrast", () => {
  const cream = styles("cream-ledger");
  const mobile = styles("mobile-openbot");

  it("defines translucent Glass tokens (alpha >= 0.78), rounded geometry and reduced-transparency fallback", () => {
    const light = ruleBlock(cream, ":root");
    const dark = ruleBlock(cream, '[data-theme="dark"]');
    const mediaDark = ruleBlock(cream, ':root:not([data-theme="light"])');

    expect(themeToken(light, "--radius-card")).toBe("18px");
    expect(themeToken(light, "--radius-sheet")).toBe("22px");
    expect(themeToken(light, "--radius-pill")).toBe("999px");

    for (const block of [light, dark, mediaDark]) {
      expect(parseAlpha(themeToken(block, "--glass-bg"))).toBeGreaterThanOrEqual(0.78);
      expect(parseAlpha(themeToken(block, "--glass-bg-strong"))).toBeGreaterThanOrEqual(0.82);
      expect(themeToken(block, "--glass-border")).toBeTruthy();
      expect(themeToken(block, "--glass-shadow")).toBeTruthy();
    }

    expect(cream).toMatch(/@media\s*\(\s*prefers-reduced-transparency:\s*reduce\s*\)/);
    const reducedSection = cream.split(/@media\s*\(\s*prefers-reduced-transparency:\s*reduce\s*\)\s*\{/)[1] ?? "";
    expect(reducedSection).toContain("backdrop-filter: none");
    expect(reducedSection).toContain("--glass-bg: var(--card)");
  });

  it("applies backdrop-filter ONLY to shell chrome and metric cards — NEVER to message streams, bubbles, or table rows", () => {
    const combined = `${cream}\n${mobile}`;
    const clean = combined.replace(/\/\*[\s\S]*?\*\//g, "");

    const requiredGlass = [
      ".cl-topbar",
      ".cl-exec-topbar",
      ".cl-ob-topbar",
      ".cl-sidebar",
      ".cl-ai-composer-shell",
      ".cl-modal",
      "dialog.ob-sheet",
      ".cl-metric-card",
    ];
    for (const sel of requiredGlass) {
      const matched = Array.from(clean.matchAll(/([^{}]+)\{([^{}]+)\}/g)).some(
        ([, selectors, body]) =>
          selectors.includes(sel) && /backdrop-filter:\s*blur\(14px\)\s+saturate\(135%\)/.test(body),
      );
      expect(matched, `Expected blur(14px) saturate(135%) on ${sel}`).toBe(true);
    }

    // HARD 120Hz MOBILE PERFORMANCE RULE: never blur scrolling messages, bubbles, or table rows
    for (const [, selectors, body] of clean.matchAll(/([^{}]+)\{([^{}]+)\}/g)) {
      if (/backdrop-filter:\s*(?!none)/.test(body)) {
        expect(selectors).not.toMatch(/\.cl-ai-messages\b|\.cl-ai-msg\b|\.cl-exec-msg\b|\.cl-table\b|\btr\b/);
      }
    }
  });

  it("defines semantic color tokens (positive/warning/danger/info) with >= 4.5:1 WCAG AA contrast in Light and Dark", () => {
    const light = ruleBlock(cream, ":root");
    const dark = ruleBlock(cream, '[data-theme="dark"]');
    const mediaDark = ruleBlock(cream, ':root:not([data-theme="light"])');

    for (const block of [light, dark, mediaDark]) {
      const stage = themeToken(block, "--stage");
      const card = themeToken(block, "--card");
      for (const tone of ["positive", "warning", "danger", "info"] as const) {
        const fg = themeToken(block, `--tone-${tone}`);
        expect(themeToken(block, `--tone-${tone}-bg`)).toBeTruthy();
        expect(contrastRatio(fg, stage), `--tone-${tone} vs --stage`).toBeGreaterThanOrEqual(4.5);
        expect(contrastRatio(fg, card), `--tone-${tone} vs --card`).toBeGreaterThanOrEqual(4.5);
      }
    }
  });

  it("sets crisp assistant markdown typography (line-height: 1.55 and tabular-nums)", () => {
    const mdRule = ruleBlock(cream, ".cl-ai-msg.is-assistant .cl-md");
    expect(mdRule).toContain("line-height: 1.55");
    expect(mdRule).toContain("tabular-nums");
  });
});

describe("G20 W1-B: MetricStrip, Dashboard KPIs & ERP Hub semantic metrics", () => {
  it.each([
    [2, [2]], [5, [5]], [6, [3, 3]], [7, [4, 3]], [8, [4, 4]], [11, [4, 4, 3]],
  ] as const)("balances %i metrics without short trailing rows", async (count, expected) => {
    const items = Array.from({ length: count }, (_, i) => ({
      key: String(i), label: String(i), value: i, tone: "info" as const,
    }));
    const { container } = await mountAiPage(<MetricStrip items={items} />, () => json({}));
    const rows = elements(container).filter((el) => el.getAttribute("class") === "cl-metric-row");
    expect(rows.map((row) => row.childNodes.length)).toEqual(expected);
  });

  it("renders MetricStrip with bold tabular-nums values, semantic tones, icons (never color-only), and zero emojis", async () => {
    const items: MetricItem[] = [
      { key: "rev", label: "รายได้เดือนนี้", value: "฿1,250,000", subtitle: "ออกใบแจ้งหนี้แล้ว", tone: "positive", badge: "ปกติ" },
      { key: "pending", label: "รออนุมัติ", value: "4 รายการ", tone: "warning", badge: "รอดำเนินการ" },
      { key: "overdue", label: "เกินกำหนด", value: "฿48,500", tone: "danger", badge: "เร่งด่วน" },
      { key: "docs", label: "เอกสารทั้งหมด", value: 128, tone: "info" },
    ];
    const { container } = await mountAiPage(<MetricStrip items={items} testId="demo-metrics" />, () => json({}));
    const strip = byTestId(container, "demo-metrics");
    expect(strip).not.toBeNull();
    const cards = elements(strip!).filter((el) => (el.getAttribute("class") ?? "").includes("cl-metric-card"));
    expect(cards).toHaveLength(4);
    expect(cards.map((c) => c.getAttribute("data-tone"))).toEqual(["positive", "warning", "danger", "info"]);
    for (const card of cards) {
      expect(elements(card).some((el) => el.nodeName.toLowerCase() === "svg")).toBe(true);
      expect(elements(card).some((el) => (el.getAttribute("class") ?? "").includes("tabular-nums"))).toBe(true);
    }
    expect(EMOJI_RE.test(container.textContent)).toBe(false);
  });

  it("upgrades HomeKpis and ErpHubPage summary headers to MetricStrip cards", async () => {
    const { container } = await mountAiPage(
      <HomeKpis
        kpis={[
          { key: "revenue", label: "รายได้", value: "฿950,000", to: "/finance", tone: "positive" },
          { key: "receivable", label: "ลูกหนี้ค้างรับ", value: "฿120,000", to: "/finance", tone: "warning" },
        ]}
      />,
      () => json({}),
    );
    const rev = byTestId(container, "kpi-revenue");
    expect(rev?.getAttribute("class")).toContain("cl-metric-card");
    expect(rev?.getAttribute("data-tone")).toBe("positive");

    const hub = await mountAiPage(<ErpHubPage />, (url) => {
      if (url.includes("/api/v2/erp/hub-summary")) {
        return json({
          modules: {
            finance: { invoices: 12, unpaid: 3, overdue: 2 },
            expenses: { total: 8, pending: 4 },
            inventory: { products: 50, low_stock: 3, expiring_lots: 1 },
          },
        });
      }
      if (url.includes("/api/v2/finance/overview")) {
        return json({ snapshot: { invoiced_total_satang: 50000000, cash_baht: "120000" } });
      }
      return json({ items: [] });
    });
    expect(byTestId(hub.container, "erp-hub-pulse")).not.toBeNull();
    expect(byTestId(hub.container, "erp-hub-kpis")).not.toBeNull();
    expect(EMOJI_RE.test(hub.container.textContent)).toBe(false);
  });
});

describe("G20 W1-B: AiChat automatic Metric Callout Strip", () => {
  it("extracts structured ERP currency & KPI figures with accurate semantic tones and skips plain prose/code", () => {
    const answer = [
      "สรุปสถานะการเงินประจำเดือน:",
      "- รายได้รวม: 1,450,000 บาท",
      "- บิลเกินกำหนด: 2 ใบแจ้งหนี้",
      "- ค่าใช้จ่ายรออนุมัติ: 3 รายการ",
      "- ใบแจ้งหนี้ค้างชำระ: 85,000 บาท",
    ].join("\n");
    const metrics = extractAnswerMetrics(answer, true);
    expect(metrics.length).toBeGreaterThanOrEqual(3);
    expect(metrics.length).toBeLessThanOrEqual(4);
    expect(metrics.find((m) => String(m.value).includes("1,450,000"))?.tone).toBe("positive");
    expect(metrics.find((m) => m.label.includes("เกินกำหนด"))?.tone).toBe("danger");
    expect(metrics.find((m) => m.label.includes("รออนุมัติ"))?.tone).toBe("warning");

    // Plain prose without ERP figures returns empty
    expect(extractAnswerMetrics("สวัสดีครับ มีอะไรให้ช่วยไหมครับ", true)).toEqual([]);
    // Code blocks ignored
    expect(extractAnswerMetrics("```json\n{\"amount\": \"5000 บาท\"}\n```", true)).toEqual([]);
  });

  it.each([
    ["ราคาชิ้นละ 125 บาท × 4 ชิ้น ลด 10% ยอดสุทธิ 450 บาท", []],
    ["ราคาต่อหน่วย: 125 บาท\nยอดสุทธิ: 450 บาท", ["450 บาท"]],
    ["Unit price: ฿125\nNet total: ฿450", ["฿450"]],
    ["Price per item: THB 125\nNet amount: THB 450", ["THB 450"]],
    ["ยอดสุทธิต่อชิ้น: 125 บาท\nยอดรวมสุทธิ 450 บาท", ["450 บาท"]],
    ["ราคาสุทธิต่อกล่อง: 125 บาท\nชำระแล้ว: 450 บาท", ["450 บาท"]],
    ["ใบแจ้งหนี้: 2 รายการ\nใบแจ้งหนี้: 2 รายการ", ["2 รายการ"]],
    ["ยอดสุทธิ: 450 บาท\n125 บาทต่อหน่วย", ["450 บาท"]],
    ["Invoice: 2 items at 125 THB each\nTotal after discount: 450 THB", ["450 THB"]],
    ["ราคา: 125 บาท/ชิ้น\n**ยอดหลังหักส่วนลด:** 450.00 บาท", ["450.00 บาท"]],
    ["4 ชิ้น × 125 บาท = 500 บาท\nสุทธิ: 450 บาท", ["450 บาท"]],
    ["Total: 125 THB or 450 THB", []],
    ["Invoice total: ฿125–฿450", []],
    ["รายได้: -125 บาท", []],
    ["ยอดรวม: 1,2 บาท", []],
    ["ยอดรวม: 125.905 บาท", []],
    ["ยอดรวม: 1,000 บาท\nยอดรวม: 2,000 บาท", []],
    ["ยอดรวม: 450 บาท\nรายได้: 900 บาท\nเงินสด: ฿1,000\nสต็อก: 4 ชิ้น\nรออนุมัติ: 3 รายการ", ["450 บาท", "900 บาท", "฿1,000", "4 ชิ้น"]],
    ["รายได้: 0 บาท\nPending: 2 invoices\nCash: ฿1,250.50", ["0 บาท", "2 invoices", "฿1,250.50"]],
  ] as const)("promotes only standalone labeled figures in %s", (answer, values) => {
    expect(extractAnswerMetrics(answer, true).map(m => m.value)).toEqual(values);
  });

  it("renders compact MetricStrip callout inside completed ERP assistant answers", async () => {
    const answer = "สรุปใบแจ้งหนี้:\n- รายได้รวม: 420,000 บาท\n- ใบแจ้งหนี้เกินกำหนด: 2 รายการ\n- รออนุมัติ: 3 รายการ";
    const { container } = await mountAiPage(
      <AiChat />,
      (url) => {
        if (url.includes("/api/v2/ai/conversations?id=erp-1")) {
          return json({
            item: {
              id: "erp-1",
              title: "สรุปใบแจ้งหนี้",
              messages: [
                { role: "user", content: "สรุปใบแจ้งหนี้เดือนนี้" },
                { role: "assistant", content: answer },
              ],
            },
          });
        }
        if (url.includes("/api/v2/ai/conversations")) return json({ items: [{ id: "erp-1", title: "สรุปใบแจ้งหนี้" }] });
        if (url.includes("/api/v2/ai/bots")) return json({ items: [sampleBot], org_id: "org-1", can_publish: true });
        return json({ items: [], permissions: [] });
      },
      () => {
        Object.assign(FakeElement.prototype, { scrollTo: vi.fn() });
        localStorage.setItem("obserp.ai.erp_conversation_id", "erp-1");
      },
    );
    const callout = byTestId(container, "ai-answer-metrics");
    expect(callout).not.toBeNull();
    expect(callout?.textContent).toContain("420,000");
    expect(EMOJI_RE.test(callout?.textContent ?? "")).toBe(false);
  });
});

describe("G20 W1-B: Role Identity Tag, /acl Rail Promotion & Staff Bot Creation Hiding", () => {
  it("resolves role identity tags cleanly for owner, technology_ops, admin, and staff", () => {
    expect(resolveRoleIdentity({ role: "owner", roles: ["owner"] }, undefined, true)).toMatchObject({
      tier: "owner",
      label: "เจ้าของบริษัท",
    });
    expect(resolveRoleIdentity({ role: "technology_ops", roles: ["technology_ops"] }, undefined, true)).toMatchObject({
      tier: "it",
      label: "ฝ่าย IT",
    });
    expect(resolveRoleIdentity({ role: "admin", roles: ["admin"] }, undefined, true)).toMatchObject({
      tier: "admin",
      label: "ผู้ดูแล",
    });
    expect(resolveRoleIdentity({ role: "accountant", roles: ["member", "accountant"] }, undefined, true)).toMatchObject({
      tier: "staff",
      label: "บัญชี",
    });
    expect(resolveRoleIdentity({ role: "member", roles: ["member"] }, undefined, false)).toMatchObject({
      tier: "staff",
      label: "Staff",
    });
  });

  it("promotes /acl right after /data-factory for owner, admin and technology_ops, and hides it for staff", () => {
    const ownerPaths = railLinks(buildAccess({ role: "owner", roles: ["owner"], permissions: [] }), false).map((l) => l.to);
    expect(ownerPaths.indexOf("/acl")).toBe(ownerPaths.indexOf("/data-factory") + 1);

    const itPaths = railLinks(buildAccess({ role: "technology_ops", roles: ["technology_ops"], permissions: ["assistant:access"] }), false).map((l) => l.to);
    expect(itPaths).toContain("/acl");

    const staffPaths = railLinks(buildAccess({ role: "member", roles: ["member"], permissions: ["assistant:access", "dashboard:access"] }), false).map((l) => l.to);
    expect(staffPaths).not.toContain("/acl");
  });

  it("gates bot creation via ListBotsResponse.can_create with fallback to owner/admin/technology_ops roles", () => {
    expect(canManageBots({ can_create: false } as ListBotsResponse, ["owner"])).toBe(false);
    expect(canManageBots({ can_create: true } as ListBotsResponse, ["member"])).toBe(true);
    expect(canManageBots({ is_owner: true } as ListBotsResponse, ["member"])).toBe(true);
    expect(canManageBots({ is_it_admin: true } as ListBotsResponse, ["member"])).toBe(true);
    expect(canManageBots(undefined, ["owner"])).toBe(true);
    expect(canManageBots(undefined, ["technology_ops"])).toBe(true);
    expect(canManageBots(undefined, ["admin"])).toBe(true);
    expect(canManageBots(undefined, ["member", "accountant"])).toBe(false);
  });

  async function mountShellWithSession(
    session: SessionInfo,
    opts: { width: number; botsRes?: Partial<ListBotsResponse> },
  ) {
    const doc = new FakeDocument();
    const portal = doc.body.appendChild(doc.createElement("div")) as FakeElement;
    portal.setAttribute("id", "cl-portal-root");
    Object.assign(doc, {
      getElementById: (id: string) => (id === "cl-portal-root" ? portal : null),
      querySelector: () => null,
    });
    const win = Object.assign(new EventTarget(), {
      document: doc,
      HTMLIFrameElement: class {},
      innerWidth: opts.width,
      innerHeight: 844,
      screen: { width: opts.width, height: 844 },
      location: { origin: "http://127.0.0.1:3000", protocol: "http:", host: "127.0.0.1:3000", hostname: "127.0.0.1", search: "" },
      matchMedia: () => ({ matches: false, addEventListener: () => {}, removeEventListener: () => {} }),
      setTimeout,
      clearTimeout,
      requestAnimationFrame: (cb: FrameRequestCallback) => setTimeout(() => cb(0), 0),
      cancelAnimationFrame: clearTimeout,
    });
    doc.defaultView = win;
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    qc.setQueryData(botsQueryKey, {
      items: [sampleBot],
      org_id: "org-1",
      can_publish: session.role === "owner",
      ...opts.botsRes,
    });
    qc.setQueryData(["workspace", "brand"], {
      org_id: "org-1",
      org_name: "Test Org",
      has_logo: false,
      role: session.role,
    });

    vi.stubGlobal("window", win);
    vi.stubGlobal("document", doc);
    vi.stubGlobal("location", win.location);
    vi.stubGlobal("WebSocket", undefined);
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    vi.stubGlobal("fetch", vi.fn(async () => json({ items: [], permissions: [] })));
    const { createRoot } = await import("react-dom/client");
    const container = doc.body.appendChild(doc.createElement("div")) as FakeElement;
    const root = createRoot(container as unknown as HTMLElement);
    await act(async () => {
      root.render(
        <QueryClientProvider client={qc}>
          <AuthContext.Provider
            value={{ status: "authenticated", ready: true, session, signOut: async () => {}, landing: false, clearLanding: () => {} }}
          >
            <I18nProvider>
              <ToastProvider>
                <AppShell>chat</AppShell>
              </ToastProvider>
            </I18nProvider>
          </AuthContext.Provider>
        </QueryClientProvider>,
      );
    });
    await settle();
    return {
      container,
      unmount: async () => {
        await act(async () => root.unmount());
        vi.unstubAllGlobals();
      },
    };
  }

  it("shows Role Identity Tag, /acl rail tab, and bot creation/inspector controls for Owner and IT Admin on desktop", async () => {
    const owner: SessionInfo = {
      authenticated: true,
      org_id: "org-1",
      user_id: "u-owner",
      session_id: "s-1",
      role: "owner",
      roles: ["owner"],
      permissions: ["assistant:access", "assistant:create"],
    };
    const run = await mountShellWithSession(owner, { width: 1280 });
    try {
      const badge = byTestId(run.container, "shell-role-badge");
      expect(badge).not.toBeNull();
      expect(badge?.textContent).toBe("เจ้าของบริษัท");
      expect(byTestId(run.container, "rail-link-acl")).not.toBeNull();
      expect(byTestId(run.container, "bot-create-trigger")).not.toBeNull();
      expect(byTestId(run.container, "bot-inspector-toggle")).not.toBeNull();
      expect(EMOJI_RE.test(run.container.textContent)).toBe(false);
    } finally {
      await run.unmount();
    }

    const itAdmin: SessionInfo = {
      authenticated: true,
      org_id: "org-1",
      user_id: "u-it",
      session_id: "s-2",
      role: "technology_ops",
      roles: ["technology_ops"],
      permissions: ["assistant:access"],
    };
    const itRun = await mountShellWithSession(itAdmin, { width: 1280 });
    try {
      expect(byTestId(itRun.container, "shell-role-badge")?.textContent).toBe("ฝ่าย IT");
      expect(byTestId(itRun.container, "rail-link-acl")).not.toBeNull();
      expect(byTestId(itRun.container, "bot-create-trigger")).not.toBeNull();
    } finally {
      await itRun.unmount();
    }
  });

  it("hides /acl rail tab and bot creation / SOUL inspector controls for ordinary staff on desktop and mobile (390px)", async () => {
    const staff: SessionInfo = {
      authenticated: true,
      org_id: "org-1",
      user_id: "u-staff",
      session_id: "s-3",
      role: "member",
      roles: ["member"],
      permissions: ["assistant:access", "assistant:create", "dashboard:access"],
    };
    const desk = await mountShellWithSession(staff, { width: 1280 });
    try {
      expect(byTestId(desk.container, "shell-role-badge")?.textContent).toContain("พนักงาน");
      expect(byTestId(desk.container, "rail-link-acl")).toBeNull();
      expect(byTestId(desk.container, "bot-create-trigger")).toBeNull();
      expect(byTestId(desk.container, "bot-inspector-toggle")).toBeNull();
    } finally {
      await desk.unmount();
    }

    const mob = await mountShellWithSession(staff, { width: 390 });
    try {
      const aside = elements(mob.container).find((el) => el.nodeName === "ASIDE")!;
      expect(byTestId(aside, "shell-role-badge")?.textContent).toContain("พนักงาน");
      expect(byTestId(mob.container, "rail-link-acl")).toBeNull();
      expect(byTestId(mob.container, "hub-create-bot")).toBeNull();
    } finally {
      await mob.unmount();
    }
  });
});
