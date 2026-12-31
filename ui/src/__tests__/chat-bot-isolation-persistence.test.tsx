import { QueryClient } from "@tanstack/react-query";
import { act } from "react";
import { afterEach, expect, it, vi } from "vitest";
import AiChat from "../components/ai/AiChat";
import { historyListQuery, chatSnapshotKey, chatThreadCacheKey } from "../components/ai/chatHistory";
import { createAIConversation, streamAIChat } from "../components/ai/streamClient";
import { getChatRun, resetChatStreamStore, startChatRun, stopChatRun } from "../components/ai/chatStreamStore";
import { setActiveBotId } from "../lib/aiBotsApi";
import { askKb, streamKbAsk } from "../lib/kbAssistant";
import { FakeElement, settle } from "./fakeDom";
import { json, mountAiPage } from "./mountAiPage";

vi.mock("@tanstack/react-router", async (original) => ({
  ...(await original<typeof import("@tanstack/react-router")>()),
  Link: ({ children }: { children: React.ReactNode }) => <a>{children}</a>,
  useNavigate: () => vi.fn(), useSearch: () => ({}),
}));
afterEach(() => { resetChatStreamStore(); setActiveBotId(null); });

it("isolates history, snapshots and thread caches and filters mismatching rows on both list routes", async () => {
  const urls: string[] = [];
  vi.stubGlobal("fetch", async (url: string) => {
    urls.push(url);
    return json({ items: ["alpha", "beta"].map(bot_id => ({ bot_id, id: bot_id, title: bot_id })) });
  });
  const a = historyListQuery(true, "alpha");
  expect(a.queryKey).not.toEqual(historyListQuery(true, "beta").queryKey);
  expect(chatSnapshotKey("alpha")).toEqual(["ai-chat", "snapshot", "alpha"]);
  expect(chatSnapshotKey(null)).toEqual(["ai-chat", "snapshot", "default"]);
  expect(chatThreadCacheKey("kb", "1", "alpha")).not.toEqual(chatThreadCacheKey("kb", "1", "beta"));
  expect((await a.queryFn()).map(e => e.key).sort()).toEqual(["erp:alpha", "kb:alpha"]);
  expect(urls).toHaveLength(2);
  for (const url of urls) expect(url).toContain("bot_id=alpha");
  expect(await historyListQuery(true).queryFn()).toEqual([]);
});

it("binds create, ERP, KB and legacy JSON posts and reads the server receipts", async () => {
  const bodies: Record<string, unknown>[] = [];
  const receipt = { type: "done", saved: true, conversation_id: "c", bot_id: "alpha" };
  vi.stubGlobal("fetch", async (url: string, init: RequestInit) => {
    bodies.push(JSON.parse(String(init.body)));
    return url.includes("stream=1") || url.endsWith("/chat")
      ? new Response("data: " + JSON.stringify(receipt) + "\n\n", { headers: { "Content-Type": "text/event-stream" } })
      : json(receipt);
  });
  await createAIConversation("title", "alpha");
  await askKb("question", null, undefined, "alpha");
  const kb = await streamKbAsk("question", null, {}, undefined, "alpha");
  expect(kb).toMatchObject({ saved: true, conversation_id: "c", bot_id: "alpha" });
  const onEvent = vi.fn();
  await streamAIChat({ message: "question", scope: "erp", bot_id: "alpha" }, { onEvent });
  expect(onEvent).toHaveBeenCalledWith(receipt);
  expect(bodies.map(b => b.bot_id)).toEqual(["alpha", "alpha", "alpha", "alpha"]);
});

it("switches bots without carrying over a restored thread or overwriting the first snapshot", async () => {
  const { container, fetcher } = await mountAiPage(<AiChat />, url => {
    if (url.includes("?id=e1")) return json({ item: { id: "e1", bot_id: "alpha", messages: [{ role: "user", content: "private alpha" }] } });
    return json([]);
  }, () => {
    Object.assign(FakeElement.prototype, { scrollTo() {} });
    setActiveBotId("alpha");
    localStorage.setItem("obserp.ai.erp_conversation_id:alpha", "e1");
  });
  expect(container.textContent).toContain("private alpha");
  await act(async () => { setActiveBotId("beta"); });
  await settle();
  expect(container.textContent).not.toContain("private alpha");
  expect(fetcher.mock.calls.some(([url]) => url.endsWith("limit=1&bot_id=beta"))).toBe(true);
  await act(async () => { setActiveBotId("alpha"); });
  expect(container.textContent).toContain("private alpha");
});

const turn = (source: "erp" | "kb") => ({
  queryClient: new QueryClient(), canErp: true, admin: false, locale: "en", tx: (_th: string, en: string) => en,
  mode: source, forceSource: source, question: "question", baseMessages: [], botId: "alpha",
  erpConversationId: source === "erp" ? "c" : null, kbConversationId: source === "kb" ? "c" : null,
  turnOrder: "", image: null, pdf: null, aiNeedsMac: false,
});
const key = "obserp:pending-chat:alpha:c";
function storage() {
  const data = new Map<string, string>();
  vi.stubGlobal("localStorage", {
    setItem: (k: string, v: string) => data.set(k, v), getItem: (k: string) => data.get(k) ?? null, removeItem: (k: string) => data.delete(k),
  });
  vi.stubGlobal("requestAnimationFrame", (fn: () => void) => setTimeout(fn, 0));
  vi.stubGlobal("cancelAnimationFrame", clearTimeout);
  return data;
}

it.each(["kb", "erp"] as const)("keeps a dropped %s reply visible on reload and removes recovery only when history catches up", async source => {
  const data = storage();
  const detail = source === "kb" ? "/kb/conversations/c" : "/conversations?id=c";
  const calls: string[] = [];
  vi.stubGlobal("fetch", async (url: string) => {
    calls.push(url);
    if (url.includes("/ask?") || url.endsWith("/chat")) return new Response('data: {"type":"token","delta":"partial"}\n\n', { headers: { "Content-Type": "text/event-stream" } });
    return json({ item: { id: "c", messages: [] }, messages: [] });
  });
  const run = startChatRun(turn(source));
  expect(data.get(key)).toContain("question");
  await settle();
  expect(calls.some(url => url.endsWith(detail))).toBe(true);
  expect(getChatRun(run)?.messages.map(m => m.content)).toEqual(["question", "partial"]);
  expect(data.get(key)).toContain("partial");
  const record = data.get(key)!;
  resetChatStreamStore();
  let saved = false;
  const { container, get, find, win, memory } = await mountAiPage(<AiChat />, url => {
    if (!url.endsWith(detail)) return json([]);
    const messages = saved ? [{ role: "user", content: "question", voice: false }, { role: "assistant", content: "partial completed" }] : [];
    return json({ item: { id: "c", messages }, messages });
  }, () => {
    Object.assign(FakeElement.prototype, { scrollTo() {} });
    setActiveBotId("alpha");
    localStorage.setItem(source === "kb" ? "obserp.kb.conversation_id:alpha" : "obserp.ai.erp_conversation_id:alpha", "c");
    localStorage.setItem(key, record);
  });
  expect(container.textContent).toContain("partial");
  expect(get("chat-save-status")).toBeTruthy();
  saved = true;
  await act(async () => { win.dispatchEvent(new CustomEvent("obserp:ai-open-chat", { detail: { source, id: "c" } })); });
  await settle();
  expect(container.textContent).toContain("partial completed");
  expect(get("kb-messages").textContent.match(/question/g)).toHaveLength(1);
  expect(find("chat-save-status")).toBeNull();
  expect(memory.has(key)).toBe(false);
});

it.each(["kb", "erp"] as const)("clears %s pending storage on confirmed save without a second request", async source => {
  const data = storage();
  const calls: string[] = [];
  vi.stubGlobal("fetch", async (url: string, init?: RequestInit) => {
    if (!url.includes("/ask?") && !url.endsWith("/chat")) { calls.push(url); return json({}); }
    expect(JSON.parse(String(init?.body)).bot_id).toBe("alpha");
    return new Response('data: {"type":"token","delta":"answer"}\n\ndata: {"type":"done","bot_id":"alpha","conversation_id":"c","saved":true}\n\n', { headers: { "Content-Type": "text/event-stream" } });
  });
  const run = startChatRun(turn(source));
  expect(data.has(key)).toBe(true);
  await settle();
  expect(getChatRun(run)?.messages.at(-1)?.content).toBe("answer");
  expect(data.has(key)).toBe(false);
  expect(calls.some(url => url.includes("/conversations"))).toBe(false);
});

it("reconciles an aborted ERP stream with a server answer saved after cancellation", async () => {
  const data = storage();
  vi.stubGlobal("fetch", async (url: string, init?: RequestInit) => {
    if (url.endsWith("/chat")) return new Response(new ReadableStream({
      start(c) {
        c.enqueue(new TextEncoder().encode('{"type":"token","delta":"partial"}\n'));
        init?.signal?.addEventListener("abort", () => c.error(new DOMException("stopped", "AbortError")));
      },
    }));
    return json({ item: { id: "c", messages: [{ role: "user", content: "question", voice: false }, { role: "assistant", content: "partial completed" }] } });
  });
  const run = startChatRun(turn("erp"));
  await settle();
  stopChatRun(run);
  expect(getChatRun(run)?.messages.at(-1)?.content).toBe("partial");
  await settle();
  expect(getChatRun(run)?.messages.at(-1)?.content).toBe("partial completed");
  expect(data.has(key)).toBe(false);
});

it("keeps simultaneous runs with the same server id isolated by bot", async () => {
  storage();
  vi.stubGlobal("fetch", async (url: string, init?: RequestInit) => {
    if (!url.endsWith("/chat")) return json({});
    const bot = JSON.parse(String(init?.body)).bot_id;
    return new Response(JSON.stringify({ type: "token", delta: bot }) + "\n" + JSON.stringify({ type: "done", bot_id: bot, saved: true }));
  });
  const first = startChatRun(turn("erp"));
  const second = startChatRun({ ...turn("erp"), botId: "beta" });
  await settle();
  expect(getChatRun(first)?.messages.at(-1)?.content).toBe("alpha");
  expect(getChatRun(second)?.messages.at(-1)?.content).toBe("beta");
});

it("still reconciles an explicit failed save when the browser blocks storage", async () => {
  storage();
  vi.stubGlobal("localStorage", { getItem: () => null, setItem: () => { throw new Error("blocked"); } });
  vi.stubGlobal("fetch", async (url: string) => url.endsWith("/chat")
    ? json({ type: "done", saved: false })
    : json({ item: { id: "c", messages: [{ role: "user", content: "question", voice: false }, { role: "assistant", content: "saved later" }] } }));
  const run = startChatRun(turn("erp"));
  await settle();
  expect(getChatRun(run)?.messages.at(-1)?.content).toBe("saved later");
});

it("moves the provisional turn to its new id and accepts a receipt before the transport closes", async () => {
  const data = storage();
  let controller!: ReadableStreamDefaultController<Uint8Array>;
  const body = new ReadableStream<Uint8Array>({ start(c) { controller = c; } });
  vi.stubGlobal("fetch", async (url: string, init?: RequestInit) => {
    if (url.endsWith("/conversations")) {
      expect(JSON.parse(String(init?.body))).toMatchObject({ bot_id: "alpha" });
      return json({ item: { id: "c" } });
    }
    return url.endsWith("/chat") ? new Response(body) : json({});
  });
  startChatRun({ ...turn("erp"), erpConversationId: null });
  expect(data.get("obserp:pending-chat:alpha:new")).toContain("question");
  await settle();
  expect(data.has("obserp:pending-chat:alpha:new")).toBe(false);
  expect(data.has(key)).toBe(true);
  controller.enqueue(new TextEncoder().encode('{"type":"done","saved":true,"bot_id":"alpha","conversation_id":"c"}\n'));
  await settle();
  expect(data.has(key)).toBe(false);
  controller.close();
  await settle();
});

it("rejects a KB detail that explicitly belongs to another bot", async () => {
  const { container } = await mountAiPage(<AiChat />, url => url.endsWith("/conversations/c")
    ? json({ bot_id: "other", messages: [{ role: "user", content: "other bot prompt" }] }) : json([]), () => {
    setActiveBotId("alpha");
    localStorage.setItem("obserp.kb.conversation_id:alpha", "c");
  });
  expect(container.textContent).not.toContain("other bot prompt");
});

it.each(["erp", "kb"] as const)("ignores a buffered %s receipt arriving after stop", async source => {
  const data = storage();
  let controller!: ReadableStreamDefaultController<Uint8Array>;
  const body = new ReadableStream<Uint8Array>({ start(c) { controller = c; } });
  vi.stubGlobal("fetch", async (url: string) => url.endsWith("/chat") || url.includes("/ask?")
    ? new Response(body, { headers: { "Content-Type": "text/event-stream" } })
    : json({ item: { id: "c", messages: [] }, messages: [] }));
  const run = startChatRun(turn(source));
  controller.enqueue(new TextEncoder().encode('data: {"type":"token","delta":"partial"}\n'));
  await settle();
  stopChatRun(run);
  controller.enqueue(new TextEncoder().encode('data: {"type":"done","saved":true,"conversation_id":"wrong"}\n'));
  controller.close();
  await settle();
  expect(getChatRun(run)?.conversationId).toBe("c");
  expect(getChatRun(run)?.messages.at(-1)?.content).toBe("partial");
  expect(data.has(key)).toBe(true);
});
