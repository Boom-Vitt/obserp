import { QueryClient } from "@tanstack/react-query";
import { act, type ReactNode } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { AuthContext } from "../components/AuthGate";
import AiChat from "../components/ai/AiChat";
import { chatSnapshotKey, chatThreadCacheKey, historyListQuery } from "../components/ai/chatHistory";
import {
  abortAndRemoveRun, AI_OPEN_CHAT_EVENT, findActiveRunByConv, getChatRun, resetChatStreamStore, startChatRun, stopChatRun,
} from "../components/ai/chatStreamStore";
import { AI_ERP_CONVERSATION_KEY } from "../lib/aiChat";
import { clearAppCache, persistAppCache, setAppCacheScope } from "../lib/appCache";
import { FakeElement, fire, settle } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

const navigate = vi.fn();
vi.mock("@tanstack/react-router", async original => ({
  ...(await original<typeof import("@tanstack/react-router")>()),
  Link: ({ children }: { children: ReactNode }) => <a>{children}</a>,
  useNavigate: () => navigate,
  useSearch: () => ({}),
}));

afterEach(async () => {
  await act(async () => resetChatStreamStore());
  clearAppCache();
  navigate.mockClear();
});

const id = "12345678-1234-4123-8123-123456789012";
const article = { source_kind: "kb_article", source_id: id, href: "/kb/articles/" + id, title: "Policy.docx" };
const note = { ...article, source_kind: "note", href: "/notes/" + id, title: "บันทึก" };
const privateHit = { ...article, id: "chunk-secret", module: "assistant", match_kind: "text", score: 1,
  content: "secret passage", source_doc: "/private/source", citation: { path: "/private/other" }, contextual_header: "secret context" };
const meta = { type: "meta", rag_hits: [{ ...privateHit, title: "Preliminary" }] };
const token = { type: "token", delta: "Answer about Manual.docx" };
const done = { type: "done", saved: true, bot_id: "", conversation_id: "c", message_id: "c-1", reply_source: "model" };
const final = { ...done, rag_hits: [privateHit] };
const line = (frame: object) => "data: " + JSON.stringify(frame) + "\n\n";
const sse = (...frames: object[]) => new Response(frames.map(line).join(""), { headers: { "Content-Type": "text/event-stream" } });
const forbidden = /rag_hits|Policy\.docx|บันทึก|Preliminary|secret|\/private\/|12345678-1234/;

async function chat(frames: object[][], notes = false, scans = false) {
  const ui = await mountAiPage(
    <AuthContext.Provider value={{
      ready: true, status: "authenticated", session: { authenticated: true, permissions: ["assistant:access", ...(notes ? ["notes:access"] : []), ...(scans ? ["documents:access"] : [])] },
      signOut: async () => {}, clearLanding() {}, landing: false,
    }}>
      <AiChat seedMode="erp" seedPrompt="Question" />
    </AuthContext.Provider>,
    (url, init) => {
      if (url.endsWith("/ai/conversations") && init?.method === "POST") return json({ item: { id: "c" } });
      if (url.endsWith("/ai/chat")) return sse(meta, token, ...frames.shift()!);
      return json({ items: [] });
    },
    () => {
      Object.assign(FakeElement.prototype, { scrollTo() {} });
      if (notes) localStorage.setItem("obserp:locale", "en");
    },
  );
  const writes = vi.spyOn(localStorage, "setItem");
  await ui.click("kb-send");
  return { ...ui, writes };
}

describe("89–90 · ERP search results on the completed reply", () => {
  it("reopens only the verified personal scan and drops OCR contents from the message", async () => {
    const scan = { ...privateHit, title: "Receipt", source_kind: "ocr", href: "/ocr?scan=" + id };
    const ui = await chat([[{ ...done, rag_hits: [scan, { ...scan, href: "/ocr" },
      { ...scan, source_id: "12345678-1234-8123-8123-123456789012", href: "/ocr?scan=12345678-1234-8123-8123-123456789012" },
      { ...scan, href: scan.href + "#bad" }] }]], false, true);
    expect(ui.get("erp-search-results").textContent).toContain("(1)");
    expect(ui.container.textContent).not.toMatch(/private|secret|12345678/);
    await ui.click("erp-open-scan");
    expect(navigate).toHaveBeenCalledWith({ to: "/ocr", search: { scan: id } });
  });

  it("keeps an authorized scan link without revealing a path-like vendor in a chat result", async () => {
    const scan = { ...privateHit, title: "A/B Supplies", source_kind: "ocr", href: "/ocr?scan=" + id };
    const ui = await chat([[{ ...done, rag_hits: [scan] }]], false, true);
    expect(ui.get("erp-open-scan").textContent).toContain("OCR");
    expect(ui.container.textContent).not.toMatch(/A\/B|private|secret|12345678/);
    await ui.click("erp-open-scan");
    expect(navigate).toHaveBeenCalledWith({ to: "/ocr", search: { scan: id } });
  });

  it("keeps scan links out of replies without the scan permission", async () => {
    const ui = await chat([[{ ...done, rag_hits: [{ ...article, source_kind: "ocr", href: "/ocr?scan=" + id }] }]]);
    expect(ui.find("erp-open-scan")).toBeNull();
    expect(ui.find("erp-search-results")).toBeNull();
  });
  it.each(["ระเบียบเบิกจ่าย 2567/68", "ซื้อ/ขาย", "Expense policy"])("keeps a safe article title %s on the final reply only", async title => {
    const ui = await chat([[{ ...done, rag_hits: [{ ...privateHit, title: " " + title + " " }] }]]);
    expect(ui.get("erp-open-article").textContent).toContain("เปิดบทความ · " + title);
    expect(getChatRun("erp:c")?.messages.at(-1)).toHaveProperty("rag_hits", [{ ...article, title }]);
    expect(JSON.stringify(ui.client.getQueriesData({ queryKey: ["ai-chat"] }))).not.toContain(title);
    await ui.click("erp-open-article");
    expect(navigate).toHaveBeenCalledWith(expect.objectContaining({ to: "/ai", search: { article: id } }));
  });

  it("opens only exact final targets on request and keeps their labels and metadata off disk and off the wire", async () => {
    await setAppCacheScope("viewer");
    const ui = await chat([[{ ...done, rag_hits: [privateHit, article, note, null, { href: article.href },
      { ...article, href: note.href }, { ...article, source_kind: "file" }, { ...article, href: "https://example.invalid" },
      { ...article, source_id: "x", href: "/kb/articles/x" }, { ...note, href: "/notes" }] }], [done]], true);
    const results = ui.get("erp-search-results");
    expect(results.textContent).toContain("Search results (2)");
    expect(results.textContent).toContain("Open article · Policy.docx");
    expect(results.textContent).toContain("Open note · บันทึก");
    expect(elements(results).some(e => e.tagName === "A")).toBe(false);
    expect(ui.container.textContent).not.toMatch(/Preliminary|secret|\/private\//);
    expect(navigate).not.toHaveBeenCalled();
    expect(getChatRun("erp:c")?.messages.at(-1)).toHaveProperty("rag_hits", [article, note]);
    expect(JSON.stringify(ui.client.getQueriesData({ queryKey: ["ai-chat"] }))).not.toMatch(forbidden);
    await ui.click("erp-open-article");
    await ui.click("erp-open-note");
    expect(navigate.mock.calls.map(([target]) => target)).toMatchObject([
      { to: "/ai", search: { article: id } }, { to: "/notes/$noteId", params: { noteId: id } },
    ]);

    const stop = persistAppCache(ui.client);
    await ui.click("csat-up");
    await fire(ui.get("kb-input"), "onChange", { target: { value: "Follow-up" } });
    await ui.click("kb-send");
    const posts = ui.fetcher.mock.calls.filter(([, init]) => init?.body);
    expect(posts.some(([url]) => url.endsWith("/ai/feedback"))).toBe(true);
    expect(JSON.stringify(posts.map(([, init]) => init!.body))).not.toMatch(forbidden);
    const prompts = posts.filter(([url]) => url.endsWith("/ai/chat"));
    expect(JSON.parse(String(prompts[1][1]?.body)).history).toEqual([
      { role: "user", content: "Question" }, { role: "assistant", content: token.delta },
    ]);
    const replies = elements(ui.container).filter(e => e.getAttribute("data-testid") === "erp-msg-answer");
    expect(replies).toHaveLength(2);
    expect(replies[0].textContent).toContain(article.title);
    expect(replies[1].textContent).not.toContain(article.title);
    expect(JSON.stringify(ui.writes.mock.calls)).not.toMatch(forbidden);
    await new Promise(resolve => setTimeout(resolve, 300));
    stop();
    const restored = new QueryClient();
    persistAppCache(restored)();
    for (const key of [chatSnapshotKey(), chatThreadCacheKey("erp", "c")]) {
      const persisted = JSON.stringify(restored.getQueryData(key));
      expect(persisted).toContain("Follow-up");
      expect(persisted).not.toMatch(forbidden);
    }
    restored.clear();
  });

  it("renders legacy final hits in Thai, hides restricted notes and drops results on regeneration", async () => {
    const ui = await chat([[{ type: "done", saved: true, rag_hits: [article, note] }], [{ ...done, rag_hits: [] }]]);
    expect(ui.get("erp-search-results").textContent).toContain("เปิดบทความ");
    expect(ui.find("erp-open-note")).toBeNull();
    await ui.click("chat-regenerate");
    expect(ui.fetcher.mock.calls.filter(([url]) => url.endsWith("/ai/chat"))).toHaveLength(2);
    expect(ui.get("erp-msg-answer").textContent).toContain("Manual.docx");
    expect(ui.find("erp-search-results")).toBeNull();
    expect(navigate).not.toHaveBeenCalled();
  });

  it("does not infer a target from metadata, graph nodes, paths, raw IDs or malformed results", async () => {
    const ui = await chat([[{ ...meta, graph_vector_hits: [{ id, kind: "file", label: article.title }] },
      { ...done, rag_hits: [null, { ...article, title: "/private/path" }, { ...article, title: "C:\\private\\file" },
        { ...article, title: "https://example.invalid" }, { ...article, title: id }, { ...article, title: 1 },
        { ...note, href: note.href + "?x" }, { ...article, href: article.href + "/.." }] }]]);
    expect(ui.get("erp-show-why")).toBeTruthy();
    expect(ui.find("erp-search-results")).toBeNull();
    expect(getChatRun("erp:c")?.messages.at(-1)).not.toHaveProperty("rag_hits");
  });

  it("rejects unsafe titles and list-only or mismatched links even with note access", async () => {
    const invalid = ["", "  ", "private/Policy.docx", "../file", "ลับ/เอกสาร.pdf", "ซื้อ/ขาย/ลับ",
      "file:///private/file", "https://example.invalid/ซื้อ/ขาย", "www.example.invalid", "mailto:user@example.invalid",
      "user@example.invalid", "ชื่อ\nไฟล์", "User ABCDEF00-1234-4123-8123-123456789012"];
    const ui = await chat([[{ ...done, rag_hits: [...invalid.map(title => ({ ...privateHit, title })),
      { ...note, href: "/notes" }, { ...article, title: "ซื้อ/ขาย", href: note.href },
      { ...article, source_id: id + "x", href: article.href + "x" },
      { ...article, title: "ซื้อ/ขาย", source_kind: "file" }, { ...article, href: article.href + "?x" }] }]], true);
    expect(ui.find("erp-search-results")?.textContent).toBeUndefined();
    expect(getChatRun("erp:c")?.messages.at(-1)).not.toHaveProperty("rag_hits");
    expect(navigate).not.toHaveBeenCalled();
  });
});

const start = (queryClient: QueryClient, scope = "one", botId: string | null = null, erpConversationId = "c") =>
  startChatRun({ queryClient, scope, botId, erpConversationId, question: "Q", canErp: true, admin: false,
    locale: "en", tx: (_, en) => en, mode: "erp", baseMessages: [], kbConversationId: null, turnOrder: "",
    image: null, pdf: null, aiNeedsMac: false });

it.each([
  ["missing", []], ["absent hits", [done]], ["empty", [{ ...done, rag_hits: [] }]],
  ["partial", [{ ...final, partial: true }]], ["truncated", [{ type: "truncated" }, final]],
  ["memory", [{ ...final, reply_source: "memory_forget" }]], ["error before done", [{ type: "error" }, final]],
  ["access refused", [{ ...final, reply_source: "no_access" }]], ["failed save", [{ ...final, saved: false }]],
  ["wrong bot", [{ ...final, bot_id: "other" }]], ["wrong thread", [{ ...final, conversation_id: "other" }]],
  ["rebound thread", [{ type: "conversation", conversation_id: "other" }, { ...final, conversation_id: "other" }]],
  ["error", [final, { type: "error", code: "failed" }]], ["superseded", [final, done]],
  ["malformed", [{ ...done, rag_hits: { ...article } }]],
] as const)("does not expose final search results for %s", async (_, tail) => {
  const ui = await mountAiPage(null, url => url.endsWith("/chat") ? sse(meta, token, ...tail) : json({ items: [] }));
  const key = start(ui.client);
  await settle();
  const run = getChatRun(key)!;
  expect(run.checkingSave).toBe(false);
  expect(run.messages.at(-1)).not.toHaveProperty("rag_hits");
  expect(JSON.stringify([...ui.memory])).not.toMatch(forbidden);
});

it("drops references on a history replacement even for a repeated prompt", async () => {
  const ui = await mountAiPage(null, url => url.endsWith("/chat") ? sse(token, { type: "done", rag_hits: [article] })
    : json({ item: { id: "c", messages: [{ role: "user", content: "Q", voice: false },
      { role: "assistant", content: "Saved replacement", rag_hits: [privateHit] }] } }));
  const key = start(ui.client);
  await settle();
  const reply = getChatRun(key)?.messages.at(-1);
  expect(reply?.content).toBe("Saved replacement");
  expect(reply).not.toHaveProperty("rag_hits");
  expect(JSON.stringify(ui.client.getQueriesData({ queryKey: ["ai-chat"] }))).not.toMatch(forbidden);
});

it.each(["restore", "open"])("discards injected search hits before ERP history %s renders or writes to cache", async mode => {
  const messages = [{ role: "user", content: "Q", rag_hits: [privateHit] },
    { role: "assistant", content: "Saved answer", reply_source: "model", rag_hits: [privateHit] }];
  const writes: string[] = [];
  const ui = await mountAiPage(<AiChat />, url => url.endsWith("/conversations?id=c")
    ? json({ item: { id: "c", messages } }) : json({ items: [] }), client => {
    Object.assign(FakeElement.prototype, { scrollTo() {} });
    if (mode === "restore") localStorage.setItem(AI_ERP_CONVERSATION_KEY, "c");
    client.getQueryCache().subscribe(({ query }) => {
      if (query.queryKey[0] === "ai-chat" && query.state.data) writes.push(JSON.stringify(query.state.data));
    });
  });
  if (mode === "open") {
    await act(async () => { ui.win.dispatchEvent(new CustomEvent(AI_OPEN_CHAT_EVENT, { detail: { source: "erp", id: "c" } })); });
    await settle();
  }
  expect(ui.get("erp-msg-answer").textContent).toContain("Saved answer");
  expect(ui.find("erp-search-results")?.textContent).toBeUndefined();
  const thread = ui.client.getQueryData(chatThreadCacheKey("erp", "c"));
  expect(thread).toMatchObject([{ content: "Q" }, { content: "Saved answer", reply_source: "model", saved: true }]);
  expect(ui.client.getQueryData(chatSnapshotKey())).toMatchObject({ messages: thread });
  expect(writes.join("")).toContain("Saved answer");
  expect(writes.join("")).not.toMatch(forbidden);
  expect(JSON.stringify([...ui.memory])).not.toMatch(forbidden);
});

it("ignores a superseded turn's late cold-start response while the new turn is still waiting", async () => {
  const statuses: ((response: Response) => void)[] = [];
  const replies: ((response: Response) => void)[] = [];
  const ui = await mountAiPage(null, url => {
    if (url.endsWith("/ai/status")) return new Promise(resolve => statuses.push(resolve));
    if (url.endsWith("/ai/chat")) return new Promise(resolve => replies.push(resolve));
    return json({ items: [] });
  });
  const key = start(ui.client);
  start(ui.client);
  await settle();
  const cold = () => json({ runtimes: { direct_mlx_only: true, managed_active: false } });
  statuses[0](cold());
  await settle();
  expect(getChatRun(key)?.modelLoading).toBe(false);
  statuses[1](cold());
  await settle();
  expect(getChatRun(key)?.modelLoading).toBe(true);
  replies[0](sse(token, final));
  replies[1](sse(token, done));
  await settle();
  expect(getChatRun(key)?.modelLoading).toBe(false);
  expect(getChatRun(key)?.messages.at(-1)).not.toHaveProperty("rag_hits");
});

it("does not invalidate history or recreate thread data when a removed turn settles", async () => {
  let finish!: (response: Response) => void;
  const ui = await mountAiPage(null, url => url.endsWith("/chat")
    ? new Promise(resolve => { finish = resolve; }) : json({ items: [] }));
  const key = start(ui.client);
  await settle();
  abortAndRemoveRun(key);
  const thread = chatThreadCacheKey("erp", "c");
  ui.client.removeQueries({ queryKey: thread });
  const invalidate = vi.spyOn(ui.client, "invalidateQueries");
  finish(sse(token, final));
  await settle();
  expect(getChatRun(key)).toBeNull();
  expect(ui.client.getQueryData(thread)).toBeUndefined();
  expect(invalidate).not.toHaveBeenCalledWith(expect.objectContaining({ queryKey: historyListQuery(true).queryKey }));
});

it("does not overwrite another conversation when a receipt names its thread", async () => {
  const ui = await mountAiPage(null, (url, init) => {
    if (!url.endsWith("/chat")) return json({ items: [] });
    return JSON.parse(String(init?.body)).conversation_id === "c" ? sse(token, final)
      : sse({ type: "token", delta: "Different answer" }, { ...final, rag_hits: [note] });
  });
  const first = start(ui.client);
  await settle();
  const second = start(ui.client, "one", null, "d");
  await settle();
  expect(getChatRun(first)?.messages.at(-1)).toHaveProperty("rag_hits", [article]);
  expect(getChatRun(second)?.messages.at(-1)).not.toHaveProperty("rag_hits");
  expect(getChatRun(second)?.messages.at(-1)).not.toHaveProperty("server_message_id");
});

it.each(["stop", "replace"] as const)("ignores late completion after %s and isolates bot, thread and viewer", async action => {
  let close!: () => void;
  const body = new ReadableStream<Uint8Array>({ start(c) {
    c.enqueue(new TextEncoder().encode(line(token) + line(final)));
    close = () => c.close();
  } });
  let first = true;
  const ui = await mountAiPage(null, (url, init) => {
    if (!url.endsWith("/chat")) return json({ items: [] });
    if (first) { first = false; return new Response(body); }
    const { bot_id, conversation_id } = JSON.parse(String(init?.body));
    return sse(token, { ...done, conversation_id, bot_id, rag_hits: bot_id ? [note] : [] });
  });
  const key = start(ui.client);
  await settle();
  expect(getChatRun(key)?.saveConfirmed).toBe(true);
  expect(getChatRun(key)?.messages.at(-1)).not.toHaveProperty("rag_hits");
  if (action === "stop") stopChatRun(key);
  else start(new QueryClient(), "two");
  const bot = start(ui.client, "one", "bot");
  const other = start(ui.client, "one", null, "d");
  await settle();
  close();
  await settle();
  expect(getChatRun(key)?.messages.at(-1)).not.toHaveProperty("rag_hits");
  expect(getChatRun(key)?.status).toBe(action === "stop" ? "aborted" : "done");
  expect(getChatRun(other)?.messages.at(-1)).not.toHaveProperty("rag_hits");
  expect(getChatRun(bot)?.messages.at(-1)).toHaveProperty("rag_hits", [note]);
  expect(findActiveRunByConv(null, "c", "bot", "two")).toBeNull();
});
