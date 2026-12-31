import { readFileSync } from "node:fs";
import { act } from "react";
import { afterEach, expect, it, vi } from "vitest";
import AiChat from "../components/ai/AiChat";
import { resetChatStreamStore } from "../components/ai/chatStreamStore";
import { contrastRatio } from "../components/ai/dataFactoryGraphModel";
import { setActiveBotId } from "../lib/aiBotsApi";
import { watchMobileViewport } from "../lib/platform";
import { FakeElement, fire, settle } from "./fakeDom";
import { json, mountAiPage } from "./mountAiPage";

vi.mock("@tanstack/react-router", async (original) => ({
  ...(await original<typeof import("@tanstack/react-router")>()),
  Link: ({ children }: { children: React.ReactNode }) => <a>{children}</a>,
  useSearch: () => ({}), useNavigate: () => vi.fn(),
}));
afterEach(() => { resetChatStreamStore(); setActiveBotId(null); });
const reply = (url: string) => {
  if (url.includes("voice/transcribe")) return json({ text: "draft from voice", route: "erp_command" });
  if (url.endsWith("/conversations")) return json({ item: { id: "e" } });
  if (url.endsWith("/chat")) return json({ type: "done", saved: true });
  return json([]);
};

it.each([true, false])("uses one keyboard resize and clamps displaced focus (native guide %s)", async native => {
  const vv = Object.assign(new EventTarget(), { height: 350, offsetTop: 0 });
  const set = vi.fn();
  const remove = vi.fn();
  const { win, get } = await mountAiPage(<AiChat />, reply, () => {
    Object.assign(window, { visualViewport: vv, innerWidth: native ? 874 : 390 });
    const root = document.documentElement;
    if (native) {
      root.dataset.iosKbGuide = "1";
      root.setAttribute("data-kb-open", "1");
    }
    Object.assign(root.style, { setProperty: set, removeProperty: remove });
    watchMobileViewport(768);
  });
  if (native) {
    expect(remove).toHaveBeenCalledWith("--vvh");
    expect(document.documentElement.getAttribute("data-kb-open")).toBe("1");
  } else {
    expect(set).toHaveBeenCalledWith("--vvh", "350px");
    expect(set).toHaveBeenCalledWith("--kb-open", "1");
  }
  const thread = Object.assign(get("kb-messages"), { scrollTop: 0, scrollHeight: 953 });
  get("kb-input").focus();
  win.scrollTo.mockClear();
  win.dispatchEvent(new Event("focusin"));
  await settle();
  expect(thread.scrollTop).toBe(953);
  if (native) expect(win.scrollTo).toHaveBeenCalledWith(0, 0);
  else expect(win.scrollTo).not.toHaveBeenCalled();
  win.scrollTo.mockClear();
  vv.offsetTop = 29;
  vv.dispatchEvent(new Event("scroll"));
  expect(win.scrollTo).toHaveBeenCalledWith(0, 0);
  vv.height = win.innerHeight;
  vv.dispatchEvent(new Event("resize"));
  if (native) {
    expect(set).not.toHaveBeenCalledWith("--vvh", expect.anything());
    expect(set).not.toHaveBeenCalledWith("--kb-open", expect.anything());
    expect(remove).not.toHaveBeenCalledWith("--kb-open");
    expect(document.documentElement.getAttribute("data-kb-open")).toBe("1");
  } else {
    expect(set).toHaveBeenCalledWith("--vvh", "630px");
    expect(set).toHaveBeenCalledWith("--kb-open", "0");
    expect(document.documentElement.hasAttribute("data-kb-open")).toBe(false);
  }
});

it("tracks mobile browser height without chat and releases it at the desktop boundary", async () => {
  const vv = Object.assign(new EventTarget(), { height: 350, offsetTop: 29 });
  const set = vi.fn();
  const remove = vi.fn();
  const { win } = await mountAiPage(<main />, reply, () => {
    Object.assign(window, { visualViewport: vv, innerWidth: 769 });
    Object.assign(document.documentElement.style, { setProperty: set, removeProperty: remove });
    watchMobileViewport(768);
  });
  expect(set).not.toHaveBeenCalled();
  expect(win.scrollTo).not.toHaveBeenCalled();
  Object.assign(win, { innerWidth: 768 });
  win.dispatchEvent(new Event("resize"));
  expect(set).toHaveBeenCalledWith("--vvh", "350px");
  expect(document.documentElement.getAttribute("data-kb-open")).toBe("1");
  Object.assign(win, { innerWidth: 769 });
  win.dispatchEvent(new Event("resize"));
  expect(remove).toHaveBeenCalledWith("--vvh");
  expect(remove).toHaveBeenCalledWith("--kb-open");
  expect(document.documentElement.hasAttribute("data-kb-open")).toBe(false);
});

it.each([true, false])("keeps the reader's position on keyboard resize and refocus (native guide %s)", async native => {
  const vv = Object.assign(new EventTarget(), { height: 350, offsetTop: 0 });
  const { win, get } = await mountAiPage(<AiChat />, reply, () => {
    Object.assign(window, { visualViewport: vv, innerWidth: 390 });
    if (native) document.documentElement.dataset.iosKbGuide = "1";
    watchMobileViewport(768);
  });
  const thread = Object.assign(get("kb-messages"), { scrollTop: 600, scrollHeight: 953, clientHeight: 320 });
  get("kb-input").focus();
  await fire(thread, "onScroll");
  vv.dispatchEvent(new Event("resize"));
  expect(thread.scrollTop).toBe(600);
  win.dispatchEvent(new Event("focusin"));
  expect(thread.scrollTop).toBe(953);

  thread.scrollTop = 105;
  await fire(thread, "onScroll");
  for (const [target, type] of [[vv, "resize"], [win, "resize"], [win, "focusin"]] as const) {
    target.dispatchEvent(new Event(type));
    expect(thread.scrollTop).toBe(105);
  }
});

it.each(["dismiss", "clear", "send", "new", "bot", "thread"])("removes a separate KB voice note on %s", async action => {
  const { get, click, find, win } = await mountAiPage(<AiChat />, reply, () => {
    Object.assign(FakeElement.prototype, { scrollTo: vi.fn() });
    Object.assign(navigator, { mediaDevices: { getUserMedia: async () => ({ getTracks: () => [] }) } });
    vi.stubGlobal("MediaRecorder", class {
      static isTypeSupported() { return true; }
      state = "recording";
      onstop = () => {};
      ondataavailable = (_e: { data: Blob }) => {};
      start() { this.ondataavailable({ data: new Blob(["a".repeat(1500)]) }); }
      stop() { this.state = "inactive"; this.onstop(); }
    });
  });
  let now = 1000;
  vi.spyOn(performance, "now").mockImplementation(() => now);
  await fire(get("kb-input"), "onChange", { target: { value: "typed" } });
  await click("composer-plus");
  await click("composer-action-voice");
  now += 600;
  await click("composer-mic");
  expect((get("kb-input") as unknown as HTMLTextAreaElement).value).toBe("typed");
  expect(get("kb-messages").textContent).not.toContain("draft from voice");
  expect(get("composer-note-preview").textContent).toContain("draft from voice");
  expect(get("kb-voice-note").textContent).toMatch(/บันทึกเสียงนี้เข้าคลังความรู้|Save this transcript/);
  if (action === "clear") await fire(get("kb-input"), "onChange", { target: { value: " " } });
  if (action === "send") await click("kb-send");
  if (action === "dismiss") await click("kb-voice-dismiss");
  if (action === "new") await act(async () => { win.dispatchEvent(new Event("obserp:ai-new-chat")); });
  if (action === "thread") await act(async () => { win.dispatchEvent(new CustomEvent("obserp:ai-open-chat", { detail: { source: "erp", id: "e2" } })); });
  if (action === "bot") await act(async () => { setActiveBotId("next"); });
  expect(find("kb-voice-note")).toBeNull();
});

const styles = (name: string) => readFileSync(new URL("../styles/" + name + ".css", import.meta.url), "utf8");
const mobile = styles("mobile-openbot");
const shell = ".cl-shell:is(.is-openbot-mobile, .is-mobile-exec)";
const ios = 'html[data-ios-kb-guide="1"]';

// Check declarations on their actual selectors, including grouped rules.
function declarations(css: string, selector: string) {
  return Array.from(css.replace(/\/\*[\s\S]*?\*\//g, "").matchAll(/([^{}]+)\{([^{}]+)\}/g))
    .filter(([, selectors]) => (", " + selectors.trim().replace(/\s+/g, " ") + ",").includes(", " + selector + ","))
    .map(([, , body]) => body).join("\n");
}

it("frames the office composer once and shows keyboard focus on the tray", () => {
  const css = styles("openbot-composer");
  const tray = ".cl-world-panel .cl-ai-composer";
  const files = declarations(css, ".cl-world-panel .cl-composer-files:not(:empty)");
  expect(files).toContain("overflow-y: auto");
  expect(files).toContain("min-height: 0");
  expect(declarations(css, tray)).toContain("border-radius: 27px");
  expect(declarations(css, tray + ":focus-within")).toContain("var(--ring)");
  const text = declarations(css, tray + " .cl-composer-text");
  expect(text).toContain("background: transparent");
  expect(text).toContain("border: 0");
});

it("limits the 3D composer to its chat panel after a landscape rotation and keeps long drafts scrollable", () => {
  const css = styles("openbot-composer");
  const panel = ".cl-world-panel .cl-kb-panel";
  expect(declarations(css, panel)).toContain("container-type: size");
  expect(declarations(css, panel + " .cl-composer-text")).toContain("max-height: min(160px, 55cqh)");
  expect(declarations(css, ".cl-composer-text")).toContain("overflow-y: auto");
});

it("locks one mobile frame without fixing the document or forcing desktop chat into a mobile shell", () => {
  for (const [, selectors, body] of mobile.matchAll(/([^{}]+)\{([^{}]+)\}/g)) {
    if (/position:\s*fixed/.test(body)) expect(selectors).not.toMatch(/(?:^|,)\s*(?:html|body|#root|\.cl-shell\.openbot-shell)\b/);
  }
  const phone = mobile.split("@media (max-width: 768px) {")[1];
  for (const rule of ["html", "body", "#root"].map(s => declarations(phone, s))
    .concat(declarations(mobile, ios), declarations(mobile, ios + " :is(body, #root)"))) {
    for (const value of ["height: 100%", "width: 100%", "margin: 0", "overflow: hidden", "overscroll-behavior: none"])
      expect(rule).toContain(value);
  }
  const frame = declarations(mobile, shell);
  for (const value of ["display: flex", "flex-direction: column", "min-height: 0", "overflow: hidden", "overscroll-behavior: none", "border-radius: 0"])
    expect(frame).toContain(value);
  for (const property of ["height", "max-height"]) {
    expect(declarations(mobile, ios + " " + shell)).toContain(property + ": 100%");
    expect(declarations(mobile, 'html:not([data-ios-kb-guide="1"]) ' + shell)).toContain(property + ": var(--vvh, 100dvh)");
  }
  const top = declarations(mobile, ".cl-shell.is-openbot-mobile .cl-ob-topbar");
  for (const value of ["flex: 0 0 auto", "position: relative", "z-index: 30", "background: var(--card)", "padding-top: env(safe-area-inset-top, 0px)"])
    expect(top).toContain(value);
});

it("gives every route a bounded main wrap and lets only the chat stream shrink and scroll", () => {
  const wrap = shell + " > .cl-main-wrap";
  expect(declarations(mobile, wrap)).toContain("height: 100%");
  const chat = shell + ".openbot-shell";
  for (const selector of [wrap, chat + ":not(.is-hub-open) .cl-main", chat + " .cl-ai-page", chat + " .cl-kb-layout", chat + " .cl-ai-body", chat + " .cl-kb-panel"]) {
    for (const value of ["display: flex", "flex-direction: column", "min-height: 0", "flex: 1 1 0%", "overflow: hidden"])
      expect(declarations(mobile, selector), selector).toContain(value);
  }
  expect(declarations(mobile, ".cl-shell.is-hub-open .cl-main")).toContain("display: none");
  expect(declarations(mobile, shell + " .cl-ai-composer")).toContain("flex: 0 0 auto");
});

function expectScroll(css: string, selector: string) {
  const rule = declarations(css, selector);
  for (const value of ["overflow-y: auto", "overscroll-behavior-y: contain", "-webkit-overflow-scrolling: touch"])
    expect(rule, selector).toContain(value);
  return rule;
}

it("contains workspace, chat and hub scrolling, with horizontal tables and tiles and keyboard-aware insets", () => {
  const workspace = shell + ":not(.openbot-shell) .cl-main";
  for (const selector of [workspace, ".cl-bot-hub", shell + " .cl-kb-panel .cl-ai-messages"]) {
    const rule = expectScroll(mobile, selector);
    expect(rule).toContain("flex: 1 1 0%");
    expect(rule).toContain("min-height: 0");
  }
  const inset = "(1 - var(--kb-open, 0)) * env(safe-area-inset-bottom, 0px)";
  expect(declarations(mobile, workspace)).toContain("padding-bottom: calc(28px + " + inset);
  expect(declarations(mobile, ".cl-bot-hub-pill")).toContain("bottom: calc(14px + " + inset);
  for (const selector of [shell + " .cl-table-wrap", ".cl-bot-hub-tiles"]) {
    expect(declarations(mobile, selector)).toContain("overflow-x: auto");
    expect(declarations(mobile, selector)).toContain("-webkit-overflow-scrolling: touch");
  }
  expect(declarations(mobile, ".cl-bot-hub-tiles")).toContain("touch-action: pan-x pan-y");
});

it("keeps the mobile drawer fixed and scrollable across rotation and the later 2D stylesheet", () => {
  const cream = styles("cream-ledger");
  const sidebar = expectScroll(cream, shell + " .cl-sidebar");
  expect(sidebar).toContain("position: fixed");
  expect(sidebar).toContain("padding-top: max(12px, env(safe-area-inset-top, 0px))");
  expect(sidebar).toContain("padding-bottom: calc(20px + env(safe-area-inset-bottom, 0px))");
  expect(declarations(cream, shell + " .cl-sidebar.is-mobile-open")).toContain("transform: translateX(0)");
  expect(declarations(cream, shell + " .cl-mobile-backdrop")).toContain("position: fixed");
  const later = styles("chat-first-2d");
  expect(declarations(later, ".cl-shell.is-2d-chat-first .cl-sidebar")).not.toMatch(/padding(?:-block|-top|-bottom)?:|overflow(?:-y)?:\s*hidden/);
  expect(declarations(later, ".cl-shell.is-2d-chat-first .cl-main")).not.toMatch(/overflow(?:-y)?:\s*hidden/);
});

it("keeps auth and inspector controls within the safe area on narrow browsers and native landscape", () => {
  const cream = styles("cream-ledger");
  for (const prefix of ["", ios + " "]) {
    const css = prefix ? cream : cream.split("@media (max-width: 768px) {")[1];
    const backdrop = expectScroll(css, prefix + ".cl-auth-backdrop");
    expect(backdrop).toContain("safe-area-inset-top");
    expect(backdrop).toContain("safe-area-inset-bottom");
    expect(expectScroll(css, prefix + ".cl-auth-card")).toContain("max-height: 100%");
  }
  const inspector = expectScroll(styles("ai-knowledge"), shell + " .ak-inspector");
  for (const side of ["top", "bottom"])
    expect(inspector).toContain("padding-" + side + ": max(16px, calc(12px + env(safe-area-inset-" + side + ", 0px)))");
});

it("contains touch scrolling in builder, sheet, history and composer controls", () => {
  for (const selector of [".bb-body", "dialog.ob-sheet", ".cl-kb-history", ".cl-kb-history-list", ".cl-ai-composer textarea"])
    expectScroll(mobile, shell + " " + selector);
});

it("keeps both palettes legible", () => {
  const colors = readFileSync(new URL("../styles/cream-ledger.css", import.meta.url), "utf8");
  for (const [fill, icon, surface] of [["#18181b", "#ffffff", "#faf7f2"], ["#f8fafc", "#09090b", "#141a26"]]) {
    expect(colors).toContain("--chat-action: " + fill);
    expect(colors).toContain("--chat-on-action: " + icon);
    expect(contrastRatio(fill, icon)).toBeGreaterThanOrEqual(4.5);
    expect(contrastRatio(fill, surface)).toBeGreaterThanOrEqual(7);
  }
});

it("keeps builder controls and dialog sheets inside the mobile safe area", () => {
  const builder = readFileSync(new URL("../styles/bot-builder.css", import.meta.url), "utf8");
  const mobile = builder.split("@media (max-width: 768px) {")[1];
  for (const selector of [".bb-modal", ".bb-drawer"]) {
    const rule = mobile.split("}").find((block) => block.split("{")[0].includes(selector));
    expect(rule).toMatch(/padding-top:[^;]*env\(safe-area-inset-top/);
    expect(rule).toMatch(/padding-bottom:[^;]*env\(safe-area-inset-bottom/);
  }
  expect(builder).toMatch(/\.bb-foot\s*\{[^}]*border-top: 1px solid var\(--border\)/);

  const composer = readFileSync(new URL("../styles/openbot-composer.css", import.meta.url), "utf8");
  expect(composer).toMatch(/\.ob-sheet\s*\{[^}]*max-height:[^;]*env\(safe-area-inset-top[^;]*env\(safe-area-inset-bottom/);
});

it.each([390, 1440])("clears the previous scroll position on new chat at %spx", async innerWidth => {
  const { win, get } = await mountAiPage(<AiChat />, reply, () => {
    Object.assign(window, { innerWidth });
    Object.assign(FakeElement.prototype, { scrollTo: vi.fn() });
  });
  const thread = Object.assign(get("kb-messages"), { scrollTop: 570, scrollHeight: 3240, clientHeight: 450 });
  const hasJump = () => thread.parentNode!.childNodes.some(el =>
    el instanceof FakeElement && el.getAttribute("class") === "cl-kb-scroll-pill");
  await fire(thread, "onScroll");
  expect(hasJump()).toBe(true);
  await act(async () => { win.dispatchEvent(new Event("obserp:ai-new-chat")); });
  expect(hasJump()).toBe(false);
  expect(thread.scrollTop).toBe(0);
});

it("keeps feedback close to the answer and exposes a touch-sized jump button", () => {
  const css = styles("cream-ledger");
  expect(declarations(css, ".cl-ai-messages > .cl-csat")).toContain("margin-block: -6px 0");
  for (const dimension of ["width", "height"])
    expect(declarations(css, ".cl-kb-scroll-pill")).toContain(dimension + ": 44px");
});
