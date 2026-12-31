import { act, useEffect } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { readFileSync } from "node:fs";
import { expect, it, vi } from "vitest";
import { AppShell } from "../components/AppShell";
import { ShellPortal } from "../components/Portal";
import { contrastRatio } from "../components/ai/dataFactoryGraphModel";
import { elements, json, mountAiPage } from "./mountAiPage";
import { byTestId, FakeDocument, type FakeElement } from "./fakeDom";
import { botsQueryKey, setActiveBotId, useActiveBotId } from "../lib/aiBotsApi";

vi.mock("../lib/theme", () => ({ useTheme: () => ({ resolvedTheme: "light" }) }));
vi.mock("../components/three/webgl", () => ({ supportsWebGL2: () => false }));
vi.mock("../components/DisplayModeProvider", () => ({
  useDisplayMode: () => ({ preferred: "2d", status: "ready" }),
}));
const navigate = vi.fn(async () => {});
const route = vi.fn(() => "/ai");
vi.mock("@tanstack/react-router", async original => ({
  ...(await original<typeof import("@tanstack/react-router")>()),
  Link: ({ children }: { children: React.ReactNode }) => <a>{children}</a>,
  useRouterState: () => route(),
  useNavigate: () => navigate,
}));

it("keeps overlays inline during SSR and without a host", async () => {
  expect(renderToStaticMarkup(<ShellPortal>inline</ShellPortal>)).toBe("inline");
  const { container } = await mountAiPage(<ShellPortal>inline</ShellPortal>, () => json({}));
  expect(container.textContent).toContain("inline");
});

it("renders overlays in the shell host when present", async () => {
  let host: FakeElement;
  const { container } = await mountAiPage(<ShellPortal><div data-testid="overlay" /></ShellPortal>, () => json({}), () => {
    host = (document as unknown as FakeDocument).createElement("div");
    Object.assign(document, { getElementById: (id: string) => id === "cl-portal-root" ? host : null });
  });
  expect(byTestId(host!, "overlay")).toBeTruthy();
  expect(byTestId(container, "overlay")).toBeNull();
});

it("native back dismisses search before the drawer and leaves the hub alone", async () => {
  const { click, find, container, win } = await mountAiPage(<AppShell>chat</AppShell>, () => json({ items: [], permissions: [] }), () => {
    Object.assign(window, { innerWidth: 320 });
  });
  const sidebar = elements(container).find(el => el.nodeName === "ASIDE")!;
  expect((sidebar.parentNode!.lastChild as FakeElement).getAttribute("id")).toBe("cl-portal-root");
  const back = async () => {
    const event = new Event("obserp:native-back", { cancelable: true });
    await act(async () => { win.dispatchEvent(event); });
    return event.defaultPrevented;
  };
  expect(sidebar.hasAttribute("inert")).toBe(true);
  await click("mobile-menu-toggle");
  expect(sidebar.hasAttribute("inert")).toBe(false);
  await act(async () => { win.dispatchEvent(Object.assign(new Event("keydown"), { key: "k", ctrlKey: true })); });
  expect(find("search-results")).toBeTruthy();
  expect(await back()).toBe(true);
  expect(find("search-results")).toBeNull();
  expect(sidebar.hasAttribute("inert")).toBe(false);
  expect(await back()).toBe(true);
  expect(sidebar.hasAttribute("inert")).toBe(true);
  expect(await back()).toBe(false);
});

it("keeps desktop navigation interactive when the mobile drawer is closed", async () => {
  const { container } = await mountAiPage(<AppShell>chat</AppShell>, () => json({ items: [], permissions: [] }), () => {
    Object.assign(window, { innerWidth: 1440 });
  });
  const sidebar = elements(container).find(el => el.nodeName === "ASIDE")!;
  expect(sidebar.hasAttribute("inert")).toBe(false);
});

it("routes a mobile request from another page to chat with its draft", async () => {
  route.mockReturnValue("/dashboard");
  try {
    const { win, find } = await mountAiPage(<AppShell>home</AppShell>, () => json({ items: [], permissions: [] }), () => {
      Object.assign(window, { innerWidth: 375 });
    });
    const prefill = vi.fn();
    win.addEventListener("obserp:ai-prefill", prefill);
    const detail = { prompt: "draft", mode: "auto", send: true };
    await act(async () => { win.dispatchEvent(new CustomEvent("obserp:ask-ai", { detail })); });
    expect(navigate).toHaveBeenCalledWith({ to: "/ai" });
    expect(prefill).toHaveBeenCalledWith(expect.objectContaining({ detail }));
    expect(find("ai-panel")).toBeNull();
  } finally {
    route.mockReturnValue("/ai");
  }
});

it("opens history from either mobile menu and prefills the page without a dock", async () => {
  const { win, click, find } = await mountAiPage(<AppShell>chat</AppShell>, () => json({ items: [], permissions: [] }), () => {
    Object.assign(window, { innerWidth: 320 });
  });
  const history = vi.fn();
  const prefill = vi.fn();
  win.addEventListener("obserp:toggle-history", history);
  win.addEventListener("obserp:ai-prefill", prefill);
  await click("hub-more-menu");
  expect(find("more-ai-settings")).toBeTruthy();
  await click("more-history");
  expect(history).toHaveBeenCalledTimes(1);
  expect(find("mobile-bot-hub")).toBeNull();
  await click("chat-more-menu");
  expect(find("more-ai-settings")).toBeTruthy();
  await click("more-history");
  expect(history).toHaveBeenCalledTimes(2);
  await click("hub-back");
  await act(async () => {
    win.dispatchEvent(new CustomEvent("obserp:ask-ai", { detail: { prompt: "draft" } }));
  });
  expect(prefill).toHaveBeenCalledWith(expect.objectContaining({ detail: { prompt: "draft" } }));
  expect(find("mobile-bot-hub")).toBeNull();
  expect(find("ai-panel")).toBeNull();
});

it("delivers the last thread once to the selected bot, including a repeat selection", async () => {
  const received: string[] = [];
  function Listener() {
    const bot = useActiveBotId();
    useEffect(() => {
      const opened = (event: Event) => { received.push(bot + ":" + (event as CustomEvent).detail.id); };
      window.addEventListener("obserp:ai-open-chat", opened);
      return () => window.removeEventListener("obserp:ai-open-chat", opened);
    }, [bot]);
    return null;
  }
  const { click } = await mountAiPage(<AppShell><Listener /></AppShell>, () => json({ items: [], permissions: [] }), client => {
    Object.assign(window, { innerWidth: 320 });
    client.setQueryData(botsQueryKey, { items: [{
      id: "b", name: "Bot", pinned: true, last_thread: { id: "t", title: "Thread" },
    }] });
  });
  try {
    await click("hub-pinned-tile");
    await click("hub-back");
    await click("hub-pinned-tile");
    expect(received).toEqual(["b:t", "b:t"]);
  } finally {
    await act(async () => setActiveBotId(null));
  }
});

const styles = (file: string) => readFileSync(new URL("../styles/" + file + ".css", import.meta.url), "utf8");
const cream = styles("cream-ledger");
const mobile = styles("mobile-openbot");
const knowledge = styles("ai-knowledge");

function rule(css: string, selector: string) {
  return css.split(selector + " {")[1]?.split("}")[0] ?? "";
}

function hex(css: string, property: string) {
  const value = css.match(new RegExp(property + ": (#[0-9a-f]{6});"))?.[1];
  if (!value) throw new Error("Missing color for " + property);
  return value;
}

it("keeps navigation, accents, danger, learning and every dark chip above 4.5:1", () => {
  const light = rule(cream, ":root");
  const dark = rule(cream, '[data-theme="dark"]');
  const active = rule(cream, ".cl-shell.is-mobile-exec .cl-nav-link.is-active");
  expect(active).toContain("background: var(--primary)");
  expect(active).toContain("color: var(--primary-ink)");
  expect(rule(knowledge, ".ak-badge.is-learning")).toContain("color: var(--warn)");
  for (const theme of [light, dark, rule(cream, ':root:not([data-theme="light"])')]) {
    expect(contrastRatio(hex(theme, "--primary"), hex(theme, "--primary-ink"))).toBeGreaterThanOrEqual(4.5);
    for (const token of ["--ring", "--warn", "--danger"]) {
      for (const surface of ["--stage", "--card"]) {
        expect(contrastRatio(hex(theme, token), hex(theme, surface)), token).toBeGreaterThanOrEqual(4.5);
      }
    }
  }
  const chip = hex(rule(cream, '[data-theme="dark"] .df-chip'), "color");
  const factory = cream.slice(cream.indexOf("--df-floor: #141e33"));
  for (const fill of [hex(dark, "--ok"), hex(dark, "--muted-ink"), hex(factory, "--df-bad"), hex(factory, "--df-hazard")]) {
    expect(contrastRatio(fill, chip)).toBeGreaterThanOrEqual(4.5);
  }
  expect([cream, mobile, styles("openbot-composer")].join("\n")).not.toMatch(/(?:^|\s)color:\s*var\(--primary\)/m);
});

it("only enables hover styling on hover-capable devices, including mixed focus and press rules", () => {
  for (const css of [cream, mobile, styles("openbot-composer"), styles("chat-first-2d")]) {
    const stack: string[] = [];
    for (const [, selector, brace] of css.replace(/\/\*[\s\S]*?\*\//g, "").matchAll(/([^{}]*)([{}])/g)) {
      if (brace === "}") stack.pop();
      else {
        if (selector.includes(":hover")) expect(stack.some(parent => parent.includes("(hover: hover)")), selector).toBe(true);
        stack.push(selector);
      }
    }
  }
});

it("keeps one-tap feedback, text selection, icon size, drawer and message gutters on small phones", () => {
  const main = readFileSync(new URL("../main.tsx", import.meta.url), "utf8");
  expect(main).toMatch(/document\.addEventListener\("touchstart", \(\) => \{\}, \{ passive: true \}\)/);
  expect(cream).toContain("touch-action: manipulation");
  expect(rule(cream, ":where(input, textarea, select, [contenteditable])")).toContain("user-select: text");
  expect(rule(cream, ":is(button, a, summary, .cl-btn, .cl-nav-link) > svg")).toContain("flex-shrink: 0");
  expect(rule(cream, ".cl-exec-drawer-footer")).toContain("grid-template-columns: auto auto minmax(0, 1fr)");
  expect(mobile).toContain("padding-inline: calc(12px + env(safe-area-inset-left, 0px)) calc(16px + env(safe-area-inset-right, 0px))");
});
