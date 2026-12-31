import { readFileSync } from "node:fs";
import { describe, expect, it, vi } from "vitest";

vi.mock("../components/three/webgl", () => ({ supportsWebGL2: () => false }));

import { MOBILE_SHELL_MAX_WIDTH, railLinks } from "../components/AppShell";
import { botIsStreaming } from "../components/SidebarChatHistory";
import { hubQuery } from "../components/ai/MobileBotHub";
import type { Access } from "../lib/access";
import type { AiBot } from "../lib/aiBotsApi";

const access = (paths: string[]) => ({ canPath: (p: string) => paths.includes(p) }) as unknown as Access;
const bot = (id: string, threadId?: string) =>
  ({ id, last_thread: threadId ? { id: threadId, title: "", updated_at: "", preview: "" } : undefined }) as AiBot;

describe("OpenBot shell helpers", () => {
  it("rail shows only the RBAC destinations the user may open, in fixed order", () => {
    const all = ["/ai", "/erp", "/data-factory", "/reminders", "/settings"];
    expect(railLinks(access(all), false).map((l) => l.to)).toEqual(all);
    expect(railLinks(access(["/settings", "/erp"]), false).map((l) => l.to)).toEqual(["/erp", "/settings"]);
    expect(railLinks(access([]), false)).toEqual([]);
  });

  it("mobile workspace drawer keeps the four core destinations and drops reminders", () => {
    const all = ["/ai", "/erp", "/data-factory", "/reminders", "/settings"];
    expect(railLinks(access(all), true).map((l) => l.to)).toEqual(["/ai", "/erp", "/data-factory", "/settings"]);
  });

  it("hub search strips the @ mention prefix and whitespace", () => {
    expect(hubQuery("  @@ภาษี ")).toBe("ภาษี");
    expect(hubQuery("sales")).toBe("sales");
    expect(hubQuery("   ")).toBe("");
  });

  it("a bot is live when its last thread streams, or it is active while any stream runs", () => {
    const keys = new Set(["erp:t1"]);
    expect(botIsStreaming(bot("a", "t1"), null, keys)).toBe(true);
    expect(botIsStreaming(bot("b", "t2"), null, keys)).toBe(false);
    expect(botIsStreaming(bot("b", "t2"), "b", keys)).toBe(true);
    expect(botIsStreaming(bot("b"), "b", new Set())).toBe(false);
  });

  it("aligns mobile/desktop shell breakpoints at 768px/769px so 769px-839px never mixes rail and mobile styles", () => {
    expect(MOBILE_SHELL_MAX_WIDTH).toBe(768);
    const mobileCss = readFileSync(new URL("../styles/mobile-openbot.css", import.meta.url), "utf8");
    const chat2dCss = readFileSync(new URL("../styles/chat-first-2d.css", import.meta.url), "utf8");

    expect(mobileCss).not.toMatch(/@media\s*\(\s*max-width:\s*840px\s*\)/);
    expect(mobileCss).toMatch(/@media\s*\(\s*max-width:\s*768px\s*\)/);
    expect(chat2dCss).toMatch(/@media\s*\(\s*min-width:\s*769px\s*\)/);
    expect(chat2dCss).toMatch(/@media\s*\(\s*max-width:\s*768px\s*\)/);
    expect(chat2dCss).toMatch(/@media\s*\(\s*min-width:\s*769px\s*\)\s*and\s*\(\s*max-width:\s*839px\s*\)/);
  });
});
