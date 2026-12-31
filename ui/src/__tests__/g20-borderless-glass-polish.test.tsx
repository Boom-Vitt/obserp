import { readFileSync } from "node:fs";
import { afterEach, expect, it, vi } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import { AppShell, resolveRoleIdentity } from "../components/AppShell";
import { AuthContext, type SessionInfo } from "../components/AuthGate";
import { BotIcon } from "../components/ai/BotIcon";
import { BOT_AVATAR_KEYS, botsQueryKey, getActiveBotId, setActiveBotId } from "../lib/aiBotsApi";
import { elements, json, mountAiPage } from "./mountAiPage";
import { fire } from "./fakeDom";
import { SettingsPage } from "../routes/ops";
import { contrastRatio } from "../components/ai/dataFactoryGraphModel";

vi.mock("../lib/theme", () => ({ useTheme: () => ({ resolvedTheme: "light" }) }));
vi.mock("../components/three/webgl", () => ({ supportsWebGL2: () => false }));
vi.mock("../components/DisplayModeProvider", () => ({
  useDisplayMode: () => ({ preferred: "2d", status: "ready" }),
}));
const navigate = vi.fn(async () => {});
const route = vi.fn(() => "/ai");
afterEach(() => {
  route.mockReturnValue("/ai");
  navigate.mockClear();
  setActiveBotId(null);
});
vi.mock("@tanstack/react-router", async original => ({
  ...(await original<typeof import("@tanstack/react-router")>()),
  Link: ({ to, ...props }: React.ComponentProps<"a"> & { to: string }) => <a href={to} {...props} />,
  useRouterState: () => route(),
  useNavigate: () => navigate,
}));

function mountShell(session: Partial<SessionInfo>, width = 390, items = [{ id: "assigned", name: "Support" }]) {
  return mountAiPage(
    <AuthContext.Provider value={{
      status: "authenticated", ready: true, session: { authenticated: true, role: "member", ...session },
      signOut: async () => {}, landing: false, clearLanding: () => {},
    }}>
      <AppShell><div data-testid="conversation" /></AppShell>
    </AuthContext.Provider>,
    () => json({ items: [], permissions: [] }),
    client => {
      Object.assign(window, { innerWidth: width });
      client.setQueryData(botsQueryKey, { items, can_create: true });
    },
  );
}

it("shows a single localized role title and prefers the session's custom label", async () => {
  expect(resolveRoleIdentity({ role: "owner" }, "owner", false)?.label).toBe("Owner");
  expect(resolveRoleIdentity({ role: "technology_ops" }, undefined, false)?.label).toBe("IT Admin");
  expect(resolveRoleIdentity({ role: "owner", custom_role_label: " " }, undefined, true)?.label).toBe("เจ้าของบริษัท");
  const { get } = await mountShell({ role: "owner", custom_role_label: " Board Executive " });
  expect(get("shell-role-badge").textContent).toBe("Board Executive");
  expect(get("shell-role-badge").getAttribute("data-role-tier")).toBe("owner");
});

it("keeps every stored avatar key and renders distinct, monochrome corporate marks", () => {
  const titles = new Set<string>();
  for (const key of BOT_AVATAR_KEYS) {
    const svg = readFileSync(new URL(`../../public/mascots/${key}.svg`, import.meta.url), "utf8");
    expect(svg).not.toMatch(/\b(?:eyes?|ears?|owl|fox|cat|bear|bird|turtle|smile)\b|gradient/i);
    expect(svg).toContain('stroke="#171719"');
    titles.add(svg.match(/<title>([^<]+)<\/title>/)![1]);
    const html = renderToStaticMarkup(<BotIcon avatarKey={key} />);
    expect(html).toContain("cl-bot-emblem");
    expect(html).toContain(`/mascots/${key}.svg`);
  }
  expect(titles.size).toBe(8);
});

it.each([
  ["owner", ["assistant:access", "dashboard:access", "work:access"], ["/today", "/my-work", "/self-service", "/ai", "/menu"]],
  ["member", ["assistant:access", "dashboard:access"], ["/ai", "/erp"]],
  ["technology_ops", ["assistant:access"], ["/ai", "/erp", "/acl", "/settings"]],
] as const)("shows only permitted mobile destinations for %s", async (role, permissions, paths) => {
  const { get, find } = await mountShell({ role, permissions: [...permissions] });
  const tabs = elements(get("mobile-bottom-tabs")).filter(el => el.nodeName === "A");
  expect(tabs.map(tab => tab.getAttribute("href"))).toEqual(paths);
  expect(tabs.filter(tab => tab.getAttribute("aria-current") === "page"))
    .toEqual(tabs.filter(tab => tab.getAttribute("href") === "/ai"));
  expect(Boolean(find("drawer-settings"))).toBe(role !== "member");
});

it("offers recent chats, route search and a new conversation from the mobile drawer", async () => {
  const { click, get, find } = await mountShell({ role: "owner" });
  await click("mobile-menu-toggle");
  expect(get("sidebar-chat-history")).toBeTruthy();
  await click("drawer-new-chat");
  expect(find("mobile-bot-hub")).toBeNull();
  expect(get("conversation")).toBeTruthy();
  await click("hub-back");
  await click("mobile-menu-toggle");
  await click("drawer-search");
  expect(get("search-results")).toBeTruthy();
});

it("uses Home when Chat is unavailable and never offers a new chat without access", async () => {
  route.mockReturnValue("/dashboard");
  const { get, find } = await mountShell({ permissions: ["dashboard:access"] });
  expect(get("mobile-tab-dashboard").getAttribute("aria-current")).toBe("page");
  expect(find("mobile-tab-ai")).toBeNull();
  expect(find("drawer-new-chat")).toBeNull();
});

it("keeps workspace navigation off the bottom of a desktop", async () => {
  const { find } = await mountShell({ role: "owner" }, 1280);
  expect(find("mobile-bottom-tabs")).toBeNull();
  expect(find("app-rail")).toBeTruthy();
});

it.each([
  [390, { role: "owner", bot_only_mode: true }],
  [1280, { role: "member", permissions: ["assistant:access"] }],
  [390, { role: "member", permissions: ["assistant:access"] }],
] as const)("opens only the assigned conversation at %ipx", async (width, session) => {
  setActiveBotId("stale");
  const { get, find } = await mountShell({ ...session, permissions: [...("permissions" in session ? session.permissions : [])] }, width);
  expect(getActiveBotId()).toBe("assigned");
  expect(get("conversation")).toBeTruthy();
  for (const id of ["mobile-bottom-tabs", "mobile-menu-toggle", "app-rail", "workspace-nav", "mobile-bot-hub",
    "bot-create-trigger", "bot-inspector-toggle", "chat-more-menu", "hub-back"]) expect(find(id), id).toBeNull();
  expect(get("logout-button")).toBeTruthy();
});

it("does not mount a default chat when no bots are assigned", async () => {
  const { find, get } = await mountShell({ role: "owner", bot_only_mode: true }, 390, []);
  expect(get("bot-assignment-empty")).toBeTruthy();
  expect(find("conversation")).toBeNull();
});

it("switches between the bots returned for the user without showing a workspace picker", async () => {
  const { container, find } = await mountShell({ role: "owner", bot_only_mode: true }, 390, [
    { id: "one", name: "Service" }, { id: "two", name: "Inventory" },
  ]);
  const selector = elements(container).find(el => el.nodeName === "SELECT")!;
  expect(elements(selector).map(el => el.textContent)).toEqual(["Service", "Inventory"]);
  await fire(selector, "onChange", { target: { value: "two" } });
  expect(getActiveBotId()).toBe("two");
  expect(find("workspace-nav")).toBeNull();
});

it("redirects bot-only deep links before mounting the requested workspace", async () => {
  route.mockReturnValue("/settings");
  const { find } = await mountShell({ role: "owner", bot_only_mode: true });
  expect(navigate).toHaveBeenCalledWith({ to: "/ai", replace: true });
  expect(find("conversation")).toBeNull();
});

it("groups settings into disclosure rows and keeps sign-out outside the groups", async () => {
  const signOut = vi.fn(async () => {});
  const { get, click } = await mountAiPage(
    <AuthContext.Provider value={{
      status: "authenticated", ready: true, session: { authenticated: true, role: "owner" },
      signOut, landing: false, clearLanding: () => {},
    }}>
      <SettingsPage />
    </AuthContext.Provider>,
    () => json({ items: [] }),
    () => { Object.assign(window, { innerWidth: 390, obserpNativeAndroid: {} }); },
  );
  const group = get("settings-workspace");
  expect(elements(group).filter(el => el.nodeName === "SUMMARY").length).toBeGreaterThanOrEqual(3);
  expect(elements(group).includes(get("settings-connect"))).toBe(true);
  expect(elements(group).includes(get("settings-logout"))).toBe(false);
  await click("settings-logout");
  expect(signOut).toHaveBeenCalledTimes(1);
});

const styles = (name: string) =>
  readFileSync(new URL(`../styles/${name}.css`, import.meta.url), "utf8").replace(/\/\*[\s\S]*?\*\//g, "");
const chat = styles("chat-first-2d");
const mobile = styles("mobile-openbot");
const cream = styles("cream-ledger");

it("finishes the cascade with solid OLED groups and neutral light cards, without specular highlights", () => {
  const entry = readFileSync(new URL("../main.tsx", import.meta.url), "utf8");
  expect(entry.match(/styles\/[^"]+\.css/g)?.at(-1)).toBe("styles/oled-executive.css");
  const oled = styles("oled-executive");
  const light = rule(oled, ":root");
  expect(light).toContain("--stage: #f6f6f7");
  expect(light).toContain("--card: #ffffff");
  for (const selector of [':root[data-theme="dark"]', ':root:not([data-theme="light"])']) {
    const dark = rule(oled, selector);
    expect(dark).toContain("--stage: #000000");
    expect(dark).toContain("--card: #171719");
    expect(dark).toContain("--card-alt: #1c1c1e");
  }
  expect(rule(oled, ".cl-shell")).toContain("background: var(--stage)");
  expect(rule(oled, ".cl-settings-group")).toContain("border-radius: 26px");
  expect(rule(oled, ".cl-settings-row")).toContain("min-height: 52px");
  expect(oled).not.toMatch(/(?:box-shadow|--glass-highlight):[^;]*inset/);
  expect(oled).toContain("--glass-highlight: none");
  expect(oled).toContain('html[data-kb-open="1"] .cl-mobile-tabs');
  expect(oled).toContain("var(--kb-open, 0)");
  for (const [, selectors, body] of oled.matchAll(/([^{}]+)\{([^{}]+)\}/g)) {
    if (/backdrop-filter:\s*blur/.test(body)) {
      for (const selector of selectors.split(",")) expect(selector).toMatch(/\.cl-(?:ob-)?topbar\b/);
    }
  }
});

function rule(css: string, selector: string) {
  return Array.from(css.matchAll(/([^{}]+)\{([^{}]+)\}/g))
    .filter(([, selectors]) => selectors.split(",").some((s) => s.trim() === selector))
    .map(([, , declarations]) => declarations)
    .join("\n");
}

it("keeps both bot row controls borderless on selection and press while preserving keyboard focus", () => {
  expect(chat).not.toMatch(/button:not\([^{}]*\{[^}]*border:\s*1px solid var\(--chat-line\)/);
  expect(chat).not.toContain("inset 0 0 0 1px var(--chat-action)");
  expect(chat).toMatch(/button:focus-visible\s*\{[^}]*outline: 2px solid var\(--chat-action\)/);
  expect(rule(chat, ".cl-bot-row")).toContain("border: 0");
  expect(rule(chat, ".cl-bot-row.is-active")).toContain("color-mix(in srgb, var(--primary) 11%, transparent)");
  expect(rule(chat, ".cl-bot-row.is-active")).not.toContain("border");
  expect(rule(chat, ".cl-bot-icon")).toContain("border: 0");
  for (const [selector, radius] of [[".cl-bot-row-main", "16px"], [".cl-bot-pin", "999px"]]) {
    const control = rule(chat, selector);
    expect(control).toContain("border: 0 !important");
    expect(control).toContain(`border-radius: ${radius}`);
    expect(control).toContain("background: transparent");
    expect(rule(chat, selector + ":active")).toContain("scale(0.985)");
  }
  const pin = rule(mobile, ".cl-shell.is-openbot-mobile .cl-bot-pin");
  expect(pin).toContain("width: 44px");
  expect(pin).toContain("height: 44px");
});

it("uses lighter glass on ambient canvases with readable labels in explicit and system themes", () => {
  const shell = rule(cream, ".cl-shell");
  expect(shell).toContain("--glass-bg: var(--shell-glass-bg)");
  expect(shell).toContain("radial-gradient(");
  for (const selector of [":root", '[data-theme="dark"]', ':root:not([data-theme="light"])']) {
    const theme = rule(cream, selector);
    const light = selector === ":root";
    expect(theme).toContain(light ? "--shell-glass-bg: rgba(255, 255, 255, 0.72)" : "--shell-glass-bg: rgba(22, 28, 45, 0.70)");
    expect(theme).toContain(light ? "--glass-bg-strong: rgba(255, 255, 255, 0.84)" : "--glass-bg-strong: rgba(22, 28, 45, 0.84)");
    const color = (token: string) => theme.match(new RegExp(`--${token}: (#[0-9a-f]{6});`))![1];
    for (const foreground of ["ink", "ink-strong", "muted-ink", "chat-action"]) {
      for (const background of ["stage", "ambient-glow", "card"]) {
        expect(contrastRatio(color(foreground), color(background)), foreground).toBeGreaterThanOrEqual(4.5);
      }
    }
  }
  const reduced = cream.split("@media (prefers-reduced-transparency: reduce)")[1];
  expect(rule(reduced, ".cl-shell")).toContain("--glass-bg: var(--card)");
  expect(rule(reduced, ".cl-shell")).toContain("--glass-bg-strong: var(--card)");
});

it("shares rounded translucent edges across desktop panels, cards and dialogs", () => {
  for (const selector of [".cl-card", ".cl-bot-panel", ".cl-metric-card", ".cl-modal", "dialog.ob-sheet"]) {
    const surface = rule(cream + chat, selector);
    expect(surface, selector).toContain("border-radius: var(--radius-sheet)");
    expect(surface, selector).toContain("background: var(--glass-bg)");
    expect(surface, selector).toContain("border: 1px solid var(--glass-border)");
    expect(surface, selector).toContain("box-shadow: var(--glass-highlight), var(--glass-shadow)");
  }
  expect(rule(cream, ".cl-btn")).toContain("border-radius: 14px");
  expect(rule(chat, ".cl-shell.is-2d-chat-first .cl-ai-page .cl-ai-composer")).toContain("background: var(--glass-bg-strong)");
  expect(rule(mobile, ".cl-ai-composer")).toContain("background: var(--glass-bg-strong)");
});

it("matches the drawer and overflow circles to the branch pill without sizing menu items", () => {
  for (const control of [".cl-exec-icon-btn", ".cl-ob-more > .cl-btn", ".cl-branch-chip", ".cl-ob-status-pill"]) {
    const button = rule(mobile, ".cl-ob-topbar " + control);
    expect(button, control).toContain("border-radius: 999px");
    expect(button).toContain("background: var(--glass-bg)");
    expect(button).toContain("border: 1px solid var(--glass-border)");
    if (control === ".cl-exec-icon-btn" || control === ".cl-ob-more > .cl-btn") {
      expect(button).toContain("width: 44px");
      expect(button).toContain("height: 44px");
    }
  }
});

it("frosts hub surfaces without adding a second frame to the create badge or blurring scrolling rows", () => {
  const [normal, reduced] = mobile.split("@media (prefers-reduced-transparency: reduce)");
  for (const [selector, radius, filter, token] of [
    [".cl-bot-hub-tile", "22px", "blur(16px) saturate(145%)", "--glass-bg"],
    [".cl-bot-hub-folder", "24px", "blur(18px) saturate(145%)", "--glass-bg"],
    [".cl-bot-hub-pill", "999px", "blur(20px) saturate(150%)", "--glass-bg-strong"],
  ]) {
    const surface = rule(normal, selector);
    expect(surface, selector).toContain(`border-radius: ${radius}`);
    expect(surface).toContain(`background: var(${token})`);
    expect(surface).toContain("border: 1px solid var(--glass-border)");
    for (const property of ["backdrop-filter", "-webkit-backdrop-filter"]) {
      expect(surface).toContain(`${property}: ${filter}`);
      expect(rule(reduced, selector)).toContain(`${property}: none`);
    }
  }
  const badge = rule(mobile, ".cl-bot-hub-tile.is-create .cl-bot-icon");
  expect(badge).toContain("border: 0");
  expect(badge).toContain("border-radius: 14px");
  for (const [, selectors, body] of (cream + mobile + chat).matchAll(/([^{}]+)\{([^{}]+)\}/g)) {
    if (/backdrop-filter:\s*blur/.test(body)) {
      expect(selectors).not.toMatch(/\.cl-(?:ai-msg|ai-messages|exec-msg|bot-row|table)\b|\btr\b/);
    }
  }
});
