import { readFileSync } from "node:fs";
import { describe, expect, it, vi } from "vitest";
import { microphone, mountBotUi } from "./botChatFixture";
import { QueryClient } from "@tanstack/react-query";
import { AuthGate } from "../components/AuthGate";
import { startChatRun } from "../components/ai/chatStreamStore";
import LiveVoiceOverlay from "../components/ai/LiveVoiceOverlay";
import AiChat from "../components/ai/AiChat";
import * as attachments from "../components/ai/attachments";
import { fire } from "./fakeDom";
import { buildAccess, ROUTE_ALIASES } from "../lib/access";
import { menuEntries } from "../lib/menu";

vi.mock("../lib/theme", () => ({ useTheme: () => ({ resolvedTheme: "light", toggleTheme: () => {} }) }));

describe("desktop workspace permissions", () => {
  it.each([["/team", "/acl"], ["/ai-knowledge", "/data-factory"]])("maps %s to %s with the same access rules", (alias, target) => {
    expect(ROUTE_ALIASES[alias]).toBe(target);
    for (const role of ["owner", "member"]) {
      const access = buildAccess({ role, permissions: [] });
      expect(access.canPath(alias)).toBe(access.canPath(target));
    }
  });

  it.each(["owner", "admin", "technology_ops"])("opens Data Factory for %s", (role) => {
    const access = buildAccess({ role, permissions: [] });
    expect(access.canPath("/data-factory")).toBe(true);
    expect(menuEntries(role, access).map(entry => entry.to)).toContain("/data-factory");
  });

  it("excludes unauthorized routes even when a pin or brand role is stale", () => {
    const access = buildAccess({ role: "member", permissions: ["assistant:access"] });
    expect(access.canPath("/data-factory")).toBe(false);
    const paths = menuEntries("owner", access).map(entry => entry.to);
    expect(paths).toContain("/ai");
    expect(paths.every(access.canPath)).toBe(true);
    for (const path of ["/data-factory", "/access", "/ops", "/acl"]) expect(paths).not.toContain(path);
  });
});

it("prepares only the server-sanitized image for vision and receipt review", async () => {
  const prepare = vi.spyOn(attachments, "prepareAttachment").mockResolvedValue({ kind: "image", name: "scan.png", dataUrl: "data:image/png;base64,QQ==" });
  const ui = await mountBotUi(<AiChat />, url => {
    if (url.endsWith("/storage/files")) return Response.json({
      id: "f", filename: "scan.png", sha256: "a".repeat(64), content_type: "image/png", size_bytes: 4, scan_status: "sanitized",
    });
    if (url.endsWith("/files/f/preview")) return new Response("safe");
  });
  await fire(ui.get("ai-image-input"), "onChange", { target: { files: [new File(["original"], "scan.png")] } });
  expect(prepare).toHaveBeenCalledOnce();
  expect(await prepare.mock.calls[0][0].text()).toBe("safe");
  prepare.mockRestore();
});

it("keeps the desktop scrollport fluid, the rail scrollable and native chat neutral", () => {
  const css = (name: string) => readFileSync(new URL("../styles/" + name + ".css", import.meta.url), "utf8");
  const desktop = css("chat-first-2d");
  const oled = css("oled-executive");
  expect(desktop).toMatch(/\.cl-rail-nav\s*\{[^}]*overflow-y:\s*auto/);
  expect(desktop).not.toMatch(/\.cl-ai-messages\s*\{[^}]*max-width:\s*760px/);
  expect(desktop).toContain("--chat-column: 1280px");
  expect(desktop).toMatch(/\.cl-ai-messages\s*\{[^}]*padding-inline: max\(clamp\(16px, 2\.5vw, 36px\), calc\(\(100% - var\(--chat-column\)\) \/ 2\)\)/);
  expect(desktop).toMatch(/:is\(\.cl-ai-composer, \.cl-chat-note\)\s*\{[^}]*width: min\(calc\(100% - clamp\(32px, 5vw, 72px\)\), var\(--chat-column\)\)/);
  expect(desktop).toMatch(/\.cl-ai-msg\.is-assistant\s*\{[^}]*\bwidth: 100%;\s*max-width: 100%/);
  expect(desktop).toMatch(/\.cl-md :is\(p, li\)\s*\{\s*max-width: 82ch/);
  expect(oled).toContain("--primary: #171719");
  expect(oled).toContain("--primary: #f5f5f7");
  expect(css("cream-ledger")).not.toContain("rgb(242 138 60 / 0.2)");
});

it.each([false, true])("only checks the server version inside the native shell (native %s)", async native => {
  const ui = await mountBotUi(<AuthGate><span>Ready</span></AuthGate>, url => {
    if (url === "/api/auth/session") return Response.json({ authenticated: true, role: "member", permissions: [] });
    if (url === "/api/mobile/version") return new Response(null, { status: 404 });
  }, () => {
    if (native) Object.assign(window, { webkit: { messageHandlers: { obserpNative: {} } } });
  });
  expect(ui.fetcher.mock.calls.filter(([url]) => url === "/api/mobile/version")).toHaveLength(native ? 1 : 0);
  expect(ui.container.textContent).toContain("Ready");
});

it("limits speech to 1200 Unicode characters and releases audio on stop", async () => {
  const client = new QueryClient();
  const send = (question: string) => startChatRun({
    queryClient: client, canErp: true, admin: false, locale: "en", tx: (_, en) => en,
    mode: "kb", forceSource: "kb", question, baseMessages: [], botId: null,
    erpConversationId: null, kbConversationId: "c", turnOrder: "", image: null, pdf: null, aiNeedsMac: false,
  });
  const limit = "ก".repeat(1199) + "𐐀";
  const pause = vi.fn();
  const ui = await mountBotUi(<LiveVoiceOverlay tx={th => th} onClose={() => {}} onSend={send} />, url => {
    if (url.endsWith("?mode=dictate")) return Response.json({ transcript: "คำถาม" });
    if (url.includes("/kb/ask")) return Response.json({ answer: limit + "ต่อ", message_id: "r", conversation_id: "c", saved: true });
    if (url.endsWith("/voice/speak")) return new Response("wav");
  }, () => { microphone(); vi.stubGlobal("Audio", class { pause = pause; async play() {} }); });
  vi.spyOn(Date, "now").mockReturnValue(Date.now() + 1000);
  await ui.click("live-record");
  const request = ui.fetcher.mock.calls.find(([url]) => url.endsWith("/voice/speak"));
  expect(JSON.parse(String(request?.[1]?.body)).text).toBe(limit);
  await ui.click("live-stop-tts");
  expect(pause).toHaveBeenCalledOnce();
  client.clear();
});
