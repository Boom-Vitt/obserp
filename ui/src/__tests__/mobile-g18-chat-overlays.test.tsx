import { QueryClient } from "@tanstack/react-query";
import { act, StrictMode } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { expect, it, vi } from "vitest";
import { microphone, mountBotUi } from "./botChatFixture";
import AiChat, { KbMessageBubble } from "../components/ai/AiChat";
import BotCreateModal from "../components/ai/BotCreateModal";
import BotInspectorDrawer from "../components/ai/BotInspectorDrawer";
import { LibraryInspectorDrawer } from "../components/ai/LibraryInspectorDrawer";
import LiveVoiceOverlay from "../components/ai/LiveVoiceOverlay";
import { MarkdownView } from "../components/ai/MarkdownView";
import { MobileBotHub } from "../components/ai/MobileBotHub";
import { getChatRun, startChatRun, stopChatRun } from "../components/ai/chatStreamStore";
import { byTestId, type FakeDocument, type FakeElement, type FakeNode, fire, settle } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

function portal(width = 375) {
  const host = (document as unknown as FakeDocument).createElement("div");
  Object.assign(window, { innerWidth: width });
  Object.assign(document, { getElementById: (id: string) => id === "cl-portal-root" ? host : null });
  return host;
}
const noop = () => {};
const button = (root: FakeNode, text: string) =>
  elements(root).find(e => e.tagName === "BUTTON" && e.textContent === text)!;

it("opens only one portaled message sheet and dismisses by Escape, backdrop and cancel", async () => {
  let host!: FakeElement;
  const ui = await mountBotUi(<>{["one", "two"].map(id =>
    <KbMessageBubble key={id} msg={{ id, role: "assistant", content: id }} isMobile
      tx={th => th} onOpenArticle={noop} onFeedback={noop} />
  )}</>, undefined, () => { host = portal(); });
  const triggers = elements(ui.container).filter(el => el.getAttribute("data-testid") === "msg-actions-trigger");
  const menus = () => elements(host).filter(el => el.getAttribute("role") === "menu");
  expect(menus()).toHaveLength(0);
  await ui.click(triggers[0]);
  expect(menus()).toHaveLength(1);
  await ui.click(triggers[1]);
  expect(menus()).toHaveLength(1);
  expect(triggers.map(el => el.getAttribute("aria-expanded"))).toEqual(["false", "true"]);
  await act(async () => { ui.win.dispatchEvent(Object.assign(new Event("keydown"), { key: "Escape" })); });
  expect(menus()).toHaveLength(0);
  await ui.click(triggers[0]);
  await ui.click(elements(host).find(el => el.getAttribute("class") === "cl-msg-sheet-backdrop")!);
  expect(menus()).toHaveLength(0);
  await ui.click(triggers[0]);
  await ui.click(button(host, "ยกเลิก"));
  expect(menus()).toHaveLength(0);
});

it("flips desktop actions above the trigger and clamps the right edge", async () => {
  let host!: FakeElement;
  const ui = await mountBotUi(<KbMessageBubble msg={{ id: "1", role: "assistant", content: "Hello" }}
    tx={th => th} onOpenArticle={noop} onFeedback={noop} />, undefined, () => { host = portal(1200); });
  const trigger = ui.get("msg-actions-trigger");
  Object.assign(trigger, { getBoundingClientRect: () => ({ top: 590, bottom: 620, left: 1180 }) });
  const create = ui.doc.createElement.bind(ui.doc);
  vi.spyOn(ui.doc, "createElement").mockImplementation(tag =>
    Object.assign(create(tag), { getBoundingClientRect: () => ({ width: 200, height: 180 }) }));
  await ui.click(trigger);
  const menu = elements(host).find(el => el.getAttribute("role") === "menu")!;
  expect(parseFloat(String(menu.style.top)) + 180).toBeLessThan(590);
  expect(parseFloat(String(menu.style.left)) + 200).toBeLessThan(1200);
});

it("prefills and focuses chat, swaps voice for send, and opens tools and history in one tap", async () => {
  let host!: FakeElement;
  const ui = await mountBotUi(<AiChat variant="page" />, undefined, () => { host = portal(); });
  expect(ui.find("composer-mic")).toBeTruthy();
  expect(ui.find("composer-live-voice")).toBeTruthy();
  expect(ui.find("kb-send")).toBeNull();
  await act(async () => { ui.win.dispatchEvent(new CustomEvent("obserp:ai-prefill", { detail: { prompt: "draft" } })); });
  expect(ui.doc.activeElement === ui.get("kb-input")).toBe(true);
  expect((ui.get("kb-input") as unknown as HTMLTextAreaElement).value).toBe("draft");
  expect(ui.find("composer-mic")).toBeTruthy();
  expect(ui.find("kb-send")).toBeTruthy();
  expect(ui.find("composer-live-voice")).toBeNull();
  const blur = vi.fn();
  Object.assign(ui.get("kb-input"), { blur });
  const messages = ui.get("kb-messages");
  const touch = (event: "onTouchStart" | "onTouchMove", clientY: number) =>
    fire(messages, event as Parameters<typeof fire>[1], { touches: [{ clientY }] });
  await touch("onTouchStart", 100);
  await touch("onTouchMove", 76);
  expect(blur).not.toHaveBeenCalled();
  await touch("onTouchMove", 75);
  expect(blur).toHaveBeenCalledOnce();
  blur.mockClear();
  await ui.click("composer-plus");
  expect(blur).toHaveBeenCalledOnce();
  expect(byTestId(host, "composer-plus-menu")).toBeTruthy();
  await act(async () => { ui.win.dispatchEvent(new Event("obserp:toggle-history")); });
  expect(elements(ui.container).some(el => el.getAttribute("class")?.includes("history-open"))).toBe(true);
});

it("shows the file and limit while scanning and restores voice when the upload is removed", async () => {
  const ui = await mountAiPage(<AiChat />, url => url.endsWith("/storage/files") ?
    new Promise<Response>(() => {}) : json({ items: [] }));
  await fire(ui.get("ai-image-input"), "onChange", { target: { files: [new File(["abc"], "report.txt")] } });
  expect(ui.container.textContent).toContain("report.txt");
  expect(ui.container.textContent).toContain("1/10");
  expect(ui.get("kb-send").hasAttribute("disabled")).toBe(true);
  expect(ui.find("composer-live-voice")).toBeNull();
  await ui.click("remove-0");
  expect(ui.find("composer-live-voice")).toBeTruthy();
});

it("stops playback without muting the next reply and closes live voice only from its backdrop", async () => {
  const pause = vi.fn();
  const close = vi.fn();
  const client = new QueryClient();
  const send = (question: string) => startChatRun({ queryClient: client, canErp: true, admin: false, locale: "en",
    tx: (_, en) => en, mode: "kb", forceSource: "kb", question, baseMessages: [], botId: null,
    erpConversationId: null, kbConversationId: "c", turnOrder: "", image: null, pdf: null, aiNeedsMac: false });
  const ui = await mountBotUi(<StrictMode><LiveVoiceOverlay tx={th => th} onClose={close} onSend={send} /></StrictMode>,
    url => url.endsWith("?mode=dictate") ? json({ transcript: "question" }) : url.includes("/kb/ask") ? json({ answer: "Reply", message_id: "r", conversation_id: "c", saved: true }) :
      url.endsWith("/voice/speak") ? new Response("wav") : undefined,
    () => { microphone(); vi.stubGlobal("Audio", class { pause = pause; async play() {} }); });
  const clock = vi.spyOn(Date, "now").mockReturnValue(Date.now() + 1000);
  await ui.click("live-record");
  await ui.click("live-stop-tts");
  expect(pause).toHaveBeenCalledOnce();
  expect(ui.get("live-speaker").getAttribute("aria-pressed")).toBe("true");
  clock.mockReturnValue(Date.now() + 1000);
  await ui.click("live-record");
  expect(ui.find("live-stop-tts")).toBeTruthy();
  const dialog = ui.get("live-voice");
  await fire(dialog, "onClick", { target: dialog.firstChild, currentTarget: dialog });
  expect(close).not.toHaveBeenCalled();
  await fire(dialog, "onClick", { target: dialog, currentTarget: dialog });
  expect(close).toHaveBeenCalledOnce();
  client.clear();
});

const bot = { id: "b", name: "Ada", description: "", visibility: "private", can_manage: true, tools: [], soul_md: "", revision: 1 };
it("confirms deletion inline, permits cancel and only deletes after confirmation", async () => {
  const confirm = vi.fn();
  const ui = await mountBotUi(<BotInspectorDrawer botId="b" onClose={noop} />,
    url => json(url.endsWith("/catalog") ? { tools: [], models: [] } : { item: bot }),
    () => { Object.assign(window, { confirm }); });
  const deletes = () => ui.fetcher.mock.calls.filter(([, init]) => init?.method === "DELETE");
  await ui.click("bot-tab-access");
  await ui.click(button(ui.container, "ลบบอท"));
  expect(confirm).not.toHaveBeenCalled();
  await ui.click(button(ui.container, "ยกเลิก"));
  expect(deletes()).toHaveLength(0);
  await ui.click(button(ui.container, "ลบบอท"));
  await ui.click(button(ui.container, "ยืนยันการลบ"));
  expect(deletes()).toHaveLength(1);
});

it.each(["create", "inspect"])("dismisses the portaled %s bot backdrop on click only outside its content", async kind => {
  let host!: FakeElement;
  const close = vi.fn();
  await mountBotUi(kind === "create" ? <BotCreateModal onClose={close} onCreated={noop} /> :
    <BotInspectorDrawer botId="b" onClose={close} />, () => json({ item: bot, tools: [], models: [] }),
    () => { host = portal(); });
  const backdrop = host.firstChild as FakeElement;
  expect(backdrop).toBeTruthy();
  await fire(backdrop, "onClick", { target: backdrop.firstChild, currentTarget: backdrop });
  expect(close).not.toHaveBeenCalled();
  await fire(backdrop, "onClick", { target: backdrop, currentTarget: backdrop });
  expect(close).toHaveBeenCalledOnce();
});

it.each([900, 901])("shows cached node metadata, retry and close at %ipx", async width => {
  let host!: FakeElement;
  let fail!: (value: Response) => void;
  const close = vi.fn();
  const item = { id: "22222222-2222-4222-8222-222222222201", kind: "kb_article" as const, title: "Leave policy",
    node_id: "article", subcategory: "HR", category: "sop_policies", acl_badge: "general", embedded: true,
    chunk_count: 1, updated_at: "", href: "/ai" };
  const ui = await mountAiPage(<LibraryInspectorDrawer target={item} allItems={[item]} canReindex={false}
    onSelect={noop} onClose={close} />, () => new Promise<Response>(resolve => { fail = resolve; }), () => { host = portal(width); });
  const root = width <= 900 ? host : ui.container;
  expect(root.textContent).toContain(item.title);
  expect(root.textContent).toContain("HR");
  expect(!!byTestId(host, "library-inspector")).toBe(width <= 900);
  await act(async () => { fail(json({}, 404)); });
  await settle();
  await ui.click(button(root, "ลองใหม่"));
  expect(ui.fetcher).toHaveBeenCalledTimes(2);
  await act(async () => { fail(json({}, 404)); });
  await settle();
  await ui.click(button(root, "ปิด"));
  expect(close).toHaveBeenCalledOnce();
});

it("renders web links safely without linking scripts or code", () => {
  const html = renderToStaticMarkup(<MarkdownView content={"[Site](https://example.org) http://example.org/one. [bad](javascript:alert(1)) `https://code.org`"} />);
  expect(html.match(/<a /g)).toHaveLength(2);
  expect(html).toContain('href="https://example.org"');
  expect(html).toContain('href="http://example.org/one"');
  expect(html.match(/rel="noopener noreferrer"/g)).toHaveLength(2);
  expect(html.match(/target="_blank"/g)).toHaveLength(2);
  expect(html).not.toContain('href="javascript:');
});

it("never opens a stale bot on an empty search and restores the rows on clear", async () => {
  const open = vi.fn();
  const ui = await mountBotUi(<MobileBotHub enabled activeBotId="b" onOpenBot={open} onNewChat={open} />, () => json({ items: [bot] }));
  await ui.change("hub-search", "missing");
  await fire(ui.tags("FORM")[0], "onSubmit", { preventDefault() {} });
  expect(open).not.toHaveBeenCalled();
  expect(ui.container.textContent).toContain("ไม่พบบอทที่ตรงกัน");
  await ui.click("hub-search-clear");
  expect(ui.container.textContent).toContain("Ada");
  expect(ui.container.textContent).not.toContain("ไม่พบบอทที่ตรงกัน");
});

it.each(["EOF", "abort", "error"])("renders each frame, saves at 500ms intervals and flushes on hide and %s", async exit => {
  let stream!: ReadableStreamDefaultController<Uint8Array>;
  const body = new ReadableStream<Uint8Array>({ start(c) { stream = c; } });
  const doc = new EventTarget();
  vi.stubGlobal("document", doc);
  const data = new Map<string, string>();
  vi.stubGlobal("localStorage", { setItem: (k: string, v: string) => data.set(k, v), getItem: (k: string) => data.get(k), removeItem: (k: string) => data.delete(k) });
  vi.stubGlobal("requestAnimationFrame", (cb: () => void) => setTimeout(cb, 0));
  vi.stubGlobal("cancelAnimationFrame", clearTimeout);
  vi.stubGlobal("fetch", async (url: string) => url.endsWith("/chat") ?
    new Response(body, { headers: { "Content-Type": "text/event-stream" } }) : json({ item: { id: "c", messages: [] } }));
  const now = vi.spyOn(Date, "now").mockReturnValue(10000);
  const key = startChatRun({ queryClient: new QueryClient(), canErp: true, admin: false, locale: "en", tx: (_, en) => en,
    mode: "erp", forceSource: "erp", question: "Q", baseMessages: [], botId: "alpha", erpConversationId: "c",
    kbConversationId: null, turnOrder: "", image: null, pdf: null, aiNeedsMac: false });
  const saved = () => JSON.parse(data.get("obserp:pending-chat:alpha:c")!).answer;
  const token = async (delta: string) => {
    stream.enqueue(new TextEncoder().encode("data: " + JSON.stringify({ type: "token", delta }) + "\n\n"));
    await settle();
  };
  await token("A");
  const initial = saved();
  now.mockReturnValue(10499);
  await token("B");
  expect(getChatRun(key)?.messages.at(-1)?.content).toBe("AB");
  expect(saved()).toBe(initial);
  now.mockReturnValue(10500);
  await token("C");
  expect(saved()).toBe("ABC");
  await token("D");
  doc.dispatchEvent(new Event("visibilitychange"));
  expect(saved()).toBe("ABCD");
  await token("E");
  expect(saved()).toBe("ABCD");
  if (exit === "abort") {
    stopChatRun(key);
    expect(saved()).toBe("ABCDE");
  }
  if (exit === "error") {
    vi.spyOn(console, "warn").mockImplementation(noop);
    stream.error(new Error("offline"));
  } else stream.close();
  await settle();
  expect(saved()).toBe("ABCDE");
});
