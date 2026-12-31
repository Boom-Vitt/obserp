import { readFileSync } from "node:fs";
import { act, useState } from "react";
import { expect, it, vi } from "vitest";
import { BotThreadPanel } from "../components/SidebarChatHistory";
import { historyListQuery, type ChatHistoryEntry } from "../components/ai/chatHistory";
import { botsQueryKey } from "../lib/aiBotsApi";
import { fire, settle } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

const alpha = { id: "a", name: "Atlas", description: "Manuals", pinned: false, is_system_default: true,
  last_thread: { id: "new", preview: "Invoice preview" } };
const beta = { id: "b", name: "Birch", description: "Policies", pinned: true };
const thread = (id: string, title: string): ChatHistoryEntry => ({
  key: "kb:" + id, id, source: "kb", title, updated_at: id === "new" ? new Date().toISOString() : "2020-01-01",
});
const recent = [thread("new", "ล่าสุด"), thread("old", "รูปแบบใบเสนอราคา"), thread("older", "Shipping Guide")];
const historyKey = (id: string | null) => historyListQuery(false, id).queryKey;

async function panel({ active = "a", en = false, bots = [alpha, beta], entries = recent, pending = false }:
  { active?: string | null; en?: boolean; bots?: typeof beta[] | null; entries?: ChatHistoryEntry[]; pending?: boolean } = {}) {
  const select = vi.fn(), open = vi.fn(), start = vi.fn();
  function Desktop() {
    const [id, setId] = useState(active);
    return <BotThreadPanel enabled canErp={false} activeBotId={id} onNewChat={start} onSelectEntry={open}
      onSelectBot={bot => { select(bot.id); setId(bot.id); }} />;
  }
  const ui = await mountAiPage(<Desktop />, () => pending || !bots ? new Promise<Response>(() => {}) : json({ items: [] }), client => {
    if (en) localStorage.setItem("obserp:locale", "en");
    if (bots) client.setQueryData(botsQueryKey, { items: bots });
    client.setQueryData(historyKey("b"), [thread("old", "Private to Birch")]);
    if (!pending) client.setQueryData(historyKey(active), entries);
  });
  const all = (id: string) => elements(ui.container).filter(el => el.getAttribute("data-testid") === id);
  const titles = () => all("sidebar-chat-item").map(el => el.getAttribute("title"));
  const rows = () => all("bot-row").map(el => el.getAttribute("data-bot-id"));
  const search = (value: string) => fire(ui.get("bot-search"), "onChange", { target: { value } });
  return { ...ui, all, titles, rows, search, select, open, start };
}

it.each([[false, " รูปแบบ ", 1], [true, "  sHiPpING ", 2]] as const)(
  "66 · finds only matching older titles, independently of the bot and preview (en=%s)", async (en, term, index) => {
    const ui = await panel({ en });
    const input = ui.get("bot-search");
    input.focus();
    const before = new Map(ui.memory);
    await ui.search(term);
    expect(ui.titles()).toEqual([recent[index].title]);
    expect(ui.rows()).toEqual([]);
    expect(ui.get("sidebar-chat-history").textContent).toContain(en ? "Earlier" : "ก่อนหน้านี้");
    const description = elements(ui.container).find(el => el.getAttribute("id") === input.getAttribute("aria-describedby"));
    expect(description?.textContent).toContain(en ? "loaded" : "โหลดแล้ว");
    expect(ui.win.document.activeElement === input).toBe(true);
    expect(ui.memory).toEqual(before);
    expect(ui.fetcher).not.toHaveBeenCalled();
    expect(ui.select).not.toHaveBeenCalled();
    expect(ui.open).not.toHaveBeenCalled();
    expect(ui.start).not.toHaveBeenCalled();
    await ui.click("sidebar-chat-item");
    expect(ui.open).toHaveBeenCalledWith(recent[index]);
  },
);

it("searches the loaded default list before the recent cap and restores recency on clear", async () => {
  const entries = [...recent, ...Array.from({ length: 12 }, (_, i) => thread(String(i), "Older " + i)), thread("last", "Deep match")];
  const ui = await panel({ active: null, entries, en: true });
  expect(ui.titles()).toHaveLength(15);
  await ui.search("deep");
  expect(ui.titles()).toEqual(["Deep match"]);
  await ui.search("invoice");
  expect(ui.rows()).toEqual(["a"]);
  expect(ui.titles()).toEqual([]);
  expect(ui.container.textContent).toContain("No matching chat titles");
  await ui.search("   ");
  expect(ui.titles()).toEqual(entries.slice(0, 15).map(e => e.title));
  expect(ui.fetcher).not.toHaveBeenCalled();
});

it("72 · hides unpinned history without changing the selection, live keys, pins or stale query", async () => {
  const ui = await panel({ en: true });
  await ui.click(ui.all("sidebar-chat-item")[1]);
  await act(async () => {
    ui.win.dispatchEvent(new CustomEvent("obserp:ai-streams-changed", { detail: { activeKeys: ["kb:old@a"] } }));
    await ui.client.invalidateQueries({ queryKey: historyKey("a"), refetchType: "none" });
  });
  await ui.click("bot-tab-pinned");
  expect(ui.rows()).toEqual(["b"]);
  expect(ui.titles()).toEqual([]);
  expect(ui.container.textContent).toContain("Current bot is not pinned");
  await ui.search("รูปแบบ");
  expect(ui.titles()).toEqual([]);
  expect(ui.container.textContent).toContain("No matching pinned bots");
  expect(ui.container.textContent).not.toContain("No pinned bots yet");
  await ui.click("bot-tab-all");
  expect(ui.get("sidebar-chat-item").getAttribute("aria-current")).toBe("true");
  expect(ui.find("sidebar-chat-live-dot")).toBeTruthy();
  await ui.search("manuals");
  expect(ui.rows()).toEqual(["a"]);
  await ui.search("");
  expect(ui.all("sidebar-chat-item")[1].getAttribute("aria-current")).toBe("true");
  expect(ui.all("bot-pin-toggle").map(el => el.getAttribute("aria-pressed"))).toEqual(["false", "true"]);
  expect(ui.find("bot-live-dot")).toBeTruthy();
  expect(ui.find("sidebar-chat-live-dot")).toBeTruthy();
  expect(ui.fetcher).not.toHaveBeenCalled();
  expect(ui.open).toHaveBeenCalledOnce();
  expect(ui.select).not.toHaveBeenCalled();
  expect(ui.start).not.toHaveBeenCalled();
});

it("changes scope only on explicit selection and keeps only the pinned bot's own results", async () => {
  const ui = await panel({ active: null });
  await ui.click(ui.all("sidebar-chat-item")[1]);
  await ui.click("bot-tab-pinned");
  expect(ui.titles()).toEqual([]);
  expect(ui.container.textContent).toContain("ไม่ได้ปักหมุด");
  expect(ui.select).not.toHaveBeenCalled();
  await act(async () => {
    ui.win.dispatchEvent(new CustomEvent("obserp:ai-streams-changed", { detail: { activeKeys: ["kb:old@b"] } }));
  });
  await ui.click(elements(ui.get("bot-row")).find(e => e.getAttribute("title") === "Birch")!);
  expect(ui.select).toHaveBeenCalledWith("b");
  expect(ui.get("sidebar-chat-item").hasAttribute("aria-current")).toBe(false);
  expect(ui.find("sidebar-chat-live-dot")).toBeTruthy();
  await ui.search("private");
  expect(ui.titles()).toEqual(["Private to Birch"]);
  await ui.search("รูปแบบ");
  expect(ui.titles()).toEqual([]);
  expect(ui.container.textContent).toContain("ไม่พบชื่อแชทที่ตรงกัน");
  await ui.search("");
  expect(ui.rows()).toEqual(["b"]);
  expect(ui.titles()).toEqual(["Private to Birch"]);
  expect(ui.fetcher).not.toHaveBeenCalled();
});

it("keeps default history separate from an explicitly selected system bot with the same thread key", async () => {
  const ui = await panel({ active: null });
  ui.client.setQueryData(historyKey("a"), [thread("old", "Atlas scoped")]);
  await ui.click(ui.all("sidebar-chat-item")[1]);
  await ui.click(elements(ui.get("bot-row")).find(e => e.getAttribute("title") === "Atlas")!);
  expect(ui.titles()).toEqual(["Atlas scoped"]);
  expect(ui.get("sidebar-chat-item").hasAttribute("aria-current")).toBe(false);
  expect(ui.fetcher).not.toHaveBeenCalled();
});

it("distinguishes empty history and no pins from nonmatching results", async () => {
  const ui = await panel({ entries: [], bots: [alpha], en: true });
  await ui.search("absent");
  expect(ui.container.textContent).toContain("No matching bots");
  expect(ui.container.textContent).toContain("No recent chats yet");
  await ui.click("bot-tab-pinned");
  expect(ui.container.textContent).toContain("No pinned bots yet");
  expect(ui.find("sidebar-chat-history")).toBeNull();
});

it("never uses an unlisted active bot's history or another cached scope as a fallback", async () => {
  const ui = await panel({ active: "unlisted" });
  await ui.search("รูปแบบ");
  expect(ui.titles()).toEqual([]);
  await ui.search("");
  expect(ui.titles()).toEqual([]);
  expect(ui.fetcher).not.toHaveBeenCalled();
});

it("does not infer a pin state or load another list while bots are pending or failed", async () => {
  const ui = await panel({ bots: null, en: true });
  await ui.click("bot-tab-pinned");
  await ui.search("manual");
  expect(ui.container.textContent).toContain("Loading bots");
  expect(ui.container.textContent).not.toContain("not pinned");
  ui.client.getQueryCache().find({ queryKey: botsQueryKey })!.setState({
    status: "error", error: new Error("private error"), fetchStatus: "idle",
  });
  await settle();
  expect(ui.container.textContent).toContain("Could not load bots");
  expect(ui.container.textContent).not.toMatch(/private error|No matching|No pinned|not pinned/);
  expect(ui.titles()).toEqual([]);
  expect(ui.fetcher).toHaveBeenCalledOnce();
});

it("distinguishes pending and failed history with no extra reads while typing", async () => {
  const ui = await panel({ pending: true, en: true });
  await ui.search("missing");
  expect(ui.get("sidebar-chat-history").textContent).toContain("Loading chats");
  expect(ui.fetcher).toHaveBeenCalledOnce();
  expect(ui.fetcher.mock.calls[0][0]).toContain("bot_id=a");
  // Simulate an observable query failure. The shared loader itself swallows transport errors.
  ui.client.getQueryCache().find({ queryKey: historyKey("a") })!.setState({
    status: "error", error: new Error("sensitive detail"), fetchStatus: "idle",
  });
  await settle();
  expect(ui.get("sidebar-chat-history").textContent).toContain("Could not load chats");
  expect(ui.container.textContent).not.toMatch(/sensitive detail|No recent chats|No matching chat titles/);
  expect(ui.fetcher).toHaveBeenCalledOnce();
});

it("71 · keeps native controls in DOM order with search and button focus styles", async () => {
  const ui = await panel();
  const controls = elements(ui.container).filter(e => ["INPUT", "BUTTON"].includes(e.tagName));
  expect(controls.map(e => e.getAttribute("data-testid") ?? e.getAttribute("title"))).toEqual([
    "bot-search", "sidebar-new-chat", "bot-tab-all", "bot-tab-pinned", "Atlas", "bot-pin-toggle",
    "sidebar-chat-item", "chat-actions", "sidebar-chat-item", "chat-actions", "sidebar-chat-item", "chat-actions", "Birch", "bot-pin-toggle",
  ]);
  expect(controls.every(e => !e.hasAttribute("tabindex") && !e.hasAttribute("disabled"))).toBe(true);
  expect(controls.slice(1).every(e => e.getAttribute("type") === "button")).toBe(true);
  const css = readFileSync(new URL("../styles/chat-first-2d.css", import.meta.url), "utf8");
  expect(css).toMatch(/\.cl-bot-search:focus-within\s*\{\s*outline: 2px solid var\(--chat-action\)/);
  expect(css).toMatch(/\.cl-bot-panel,[^{}]*\)\s+button:focus-visible\s*\{\s*outline: 2px solid var\(--chat-action\)/);
});

it("asks before deleting and leaves the thread untouched on cancel", async () => {
  const ui = await panel();
  await ui.click("chat-actions");
  await ui.click("ai-history-delete");
  expect(ui.get("chat-confirm-delete").textContent).toContain("ลบ");
  expect(ui.get("chat-action-dialog").textContent).toContain("ล่าสุด");
  await ui.click("chat-action-cancel");
  expect(ui.titles()).toContain("ล่าสุด");
  expect(ui.fetcher.mock.calls.some(([,init]) => init?.method === "DELETE")).toBe(false);
});
