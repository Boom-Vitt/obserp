import { fetchAIConversation } from "../components/ai/streamClient";
import { recoverPending, savedReply } from "../components/ai/pendingChat";
import { onlineManager, QueryClient } from "@tanstack/react-query";
import { UNAUTHORIZED_EVENT } from "../lib/api";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { forkConversation, isInstantKbFastPath, streamKbAsk, type KbAskResponse } from "../lib/kbAssistant";
import {
  chatStreamStore,
  getChatRun,
  isRunActive,
  resetChatStreamStore,
  startChatRun,
  stopChatRun,
} from "../components/ai/chatStreamStore";
import { chatSnapshotKey, chatThreadCacheKey, historyListQuery, type ChatHistoryEntry } from "../components/ai/chatHistory";

function sseResponse(frames: Array<Record<string, unknown>>): Response {
  const encoder = new TextEncoder();
  const body = new ReadableStream<Uint8Array>({
    start(controller) {
      for (const frame of frames) {
        controller.enqueue(encoder.encode(`data: ${JSON.stringify(frame)}\n\n`));
      }
      controller.close();
    },
  });
  return new Response(body, {
    status: 200,
    headers: { "Content-Type": "text/event-stream; charset=utf-8" },
  });
}

function controlledStream(contentType: string) {
  const encoder = new TextEncoder();
  let ctrl!: ReadableStreamDefaultController<Uint8Array>;
  const stream = new ReadableStream<Uint8Array>({
    start(c) {
      ctrl = c;
    },
  });
  const response = new Response(stream, { status: 200, headers: { "Content-Type": contentType } });
  return {
    response,
    pushLine: (line: string) => ctrl.enqueue(encoder.encode(line)),
    close: () => ctrl.close(),
  };
}

describe("streamKbAsk, forkConversation, and fast-path routing", () => {
  beforeEach(() => {
    resetChatStreamStore();
  });

  afterEach(() => {
    resetChatStreamStore();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  it("parses SSE conversation, status, token, and done frames incrementally", async () => {
    let seenUrl = "";
    let seenAccept = "";
    vi.stubGlobal(
      "fetch",
      vi.fn(async (url: string | URL, init?: RequestInit) => {
        seenUrl = String(url);
        seenAccept = new Headers(init?.headers).get("accept") ?? "";
        return sseResponse([
          { type: "conversation", conversation_id: "kb-stream-1", title: "นโยบายวันลา" },
          { type: "status", stage: "searching", label: "กำลังค้นหาข้อมูล…" },
          { type: "token", delta: "พนักงานมีสิทธิ" },
          { type: "token", delta: "ลาพักร้อน 10 วัน" },
          {
            type: "done",
            conversation_id: "kb-stream-1",
            message_id: "kb-m-1",
            answer: "พนักงานมีสิทธิลาพักร้อน 10 วัน",
            refused: false,
            citations: [{ article_id: "art-1", title: "นโยบายการลา" }],
            suggest_ticket: false,
            related: [],
          },
        ]);
      }),
    );

    const events: string[] = [];
    let finalRes: KbAskResponse | null = null;
    const result = await streamKbAsk("ลาพักร้อนกี่วัน", null, {
      onConversation: (id) => events.push(`conv:${id}`),
      onStatus: (stage) => events.push(`status:${stage}`),
      onToken: (delta) => events.push(`token:${delta}`),
      onDone: (res) => {
        finalRes = res;
        events.push(`done:${res.message_id}`);
      },
    });

    expect(seenUrl).toBe("/api/v2/ai/kb/ask?stream=1");
    expect(seenAccept).toContain("text/event-stream");
    expect(events).toEqual([
      "conv:kb-stream-1",
      "status:searching",
      "token:พนักงานมีสิทธิ",
      "token:ลาพักร้อน 10 วัน",
      "done:kb-m-1",
    ]);
    expect(finalRes).not.toBeNull();
    expect(result.conversation_id).toBe("kb-stream-1");
    expect(result.answer).toBe("พนักงานมีสิทธิลาพักร้อน 10 วัน");
    expect(result.citations).toHaveLength(1);
  });

  it("gracefully falls back when /api/v2/ai/kb/ask?stream=1 returns plain application/json", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () =>
        new Response(
          JSON.stringify({
            conversation_id: "kb-json-1",
            message_id: "kb-m-json",
            answer: "คำตอบแบบ JSON",
            refused: false,
            citations: [],
            suggest_ticket: false,
          }),
          { status: 200, headers: { "Content-Type": "application/json" } },
        ),
      ),
    );

    const onConv = vi.fn();
    const onDone = vi.fn();
    const res = await streamKbAsk("คำถาม", null, { onConversation: onConv, onDone });

    expect(res.conversation_id).toBe("kb-json-1");
    expect(res.answer).toBe("คำตอบแบบ JSON");
    expect(onConv).toHaveBeenCalledWith("kb-json-1");
    expect(onDone).toHaveBeenCalledWith(expect.objectContaining({ conversation_id: "kb-json-1", answer: "คำตอบแบบ JSON" }));
  });

  it("forkConversation calls POST /api/v2/ai/conversations/fork with source, conversation_id, and through_index", async () => {
    let sentUrl = "";
    let sentBody = "";
    vi.stubGlobal(
      "fetch",
      vi.fn(async (url: string | URL, init?: RequestInit) => {
        sentUrl = String(url);
        sentBody = String(init?.body ?? "");
        return new Response(
          JSON.stringify({
            id: "erp-fork-99",
            source: "erp",
            title: "ยอดขาย (แยกแชท)",
            updated_at: "2026-12-14T11:00:00Z",
            messages: [
              { role: "user", content: "ถามรอบ 1", created_at: "2026-12-14T11:00:00Z" },
              { role: "assistant", content: "ตอบรอบ 1" },
            ],
          }),
          { status: 200, headers: { "Content-Type": "application/json" } },
        );
      }),
    );

    const forked = await forkConversation("erp", "erp-orig-1", 1, "ยอดขาย (แยกแชท)");
    expect(sentUrl).toBe("/api/v2/ai/conversations/fork");
    expect(JSON.parse(sentBody)).toEqual({
      source: "erp",
      conversation_id: "erp-orig-1",
      through_index: 1,
      title: "ยอดขาย (แยกแชท)",
    });
    expect(forked.id).toBe("erp-fork-99");
    expect(forked.source).toBe("erp");
    expect(forked.erpMessages).toHaveLength(2);
    expect(forked.erpMessages?.[0]).not.toHaveProperty("attachments");
    expect(forked.erpMessages?.[0]).toMatchObject({created_at: "2026-12-14T11:00:00Z"});
  });

  it("identifies obvious greetings for instant KB fast-path while keeping ambiguous prompts on /api/v2/ai/route", () => {
    expect(isInstantKbFastPath("สวัสดี")).toBe(true);
    expect(isInstantKbFastPath("hello")).toBe(true);
    expect(isInstantKbFastPath("ขอบคุณครับ")).toBe(true);
    expect(isInstantKbFastPath("เตือนฉันอีก 5 นาที")).toBe(false);
    expect(isInstantKbFastPath("QA1")).toBe(false);
    expect(isInstantKbFastPath("คำถามด่วนมาก")).toBe(false);
  });
});

describe("ChatStreamStore multi-thread background execution", () => {
  beforeEach(() => {
    resetChatStreamStore();
    vi.stubGlobal("requestAnimationFrame", (cb: FrameRequestCallback) => setTimeout(() => cb(0), 0) as unknown as number);
    vi.stubGlobal("cancelAnimationFrame", (id: number) => clearTimeout(id));
  });

  afterEach(() => {
    resetChatStreamStore();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  it.each([
    [null, "obserp-general", true], ["obserp-general", null, true],
    [null, "private", false], ["private", "obserp-general", false], ["private", "other", false],
  ] as const)("binds conversation bot %s to requested bot %s", async (bot_id, requested, matches) => {
    vi.stubGlobal("fetch", async () => Response.json({ item: { id: "c", bot_id, messages: [] } }));
    expect(Boolean(await fetchAIConversation("c", requested))).toBe(matches);
  });

  const start = (mode: "erp" | "kb") => startChatRun({
    queryClient: new QueryClient(), canErp: mode === "erp", admin: false, locale: "th", tx: th => th,
    mode, question: "ถาม", baseMessages: [], kbConversationId: null, erpConversationId: mode === "erp" ? "c" : null,
    turnOrder: "", image: null, pdf: null, aiNeedsMac: false,
  });

  it("relinks an early KB status id before the first token, ignoring SSE heartbeats", async () => {
    const stream = controlledStream("text/event-stream");
    vi.stubGlobal("fetch", async () => stream.response);
    const key = start("kb");
    stream.pushLine(': ping\n\ndata: {"type":"status","stage":"searching","conversation_id":"server"}\n\n');
    await vi.waitFor(() => expect(getChatRun(key)?.conversationId).toBe("server"));
    stream.pushLine('data: {"type":"done","answer":"ตอบ","saved":true}\n\n');
    stream.close();
    await vi.waitFor(() => expect(getChatRun(key)?.checkingSave).toBe(false));
    expect(getChatRun(key)?.messages.at(-1)?.content).toBe("ตอบ");
  });

  it("ignores trailing KB frames and EOF from an earlier voice turn after the same room starts another turn", async () => {
    const first = controlledStream("text/event-stream");
    const second = controlledStream("text/event-stream");
    vi.stubGlobal("fetch", vi.fn().mockResolvedValueOnce(first.response).mockResolvedValueOnce(second.response));
    const queryClient = new QueryClient();
    const ask = (voice: boolean) => startChatRun({
      queryClient, canErp: false, admin: false, locale: "th", tx: th => th,
      mode: "kb", question: voice ? "เสียงเดิม" : "พิมพ์ใหม่", voice,
      baseMessages: [], kbConversationId: "c", erpConversationId: null,
      turnOrder: "", image: null, pdf: null, aiNeedsMac: false,
    });
    const key = ask(true);
    first.pushLine('data: {"type":"done","answer":"ตอบเดิม","saved":true}\n\n');
    await vi.waitFor(() => expect(getChatRun(key)?.status).toBe("done"));
    expect(ask(false)).toBe(key);
    first.pushLine('data: {"type":"token","delta":"late"}\n\n');
    first.close();
    await new Promise(resolve => setTimeout(resolve, 0));
    expect(getChatRun(key)).toMatchObject({
      status: "searching", messages: [{ content: "พิมพ์ใหม่", voice: false }, { content: "" }],
    });
    second.pushLine('data: {"type":"done","answer":"ตอบใหม่","saved":true}\n\n');
    second.close();
    await vi.waitFor(() => expect(getChatRun(key)?.checkingSave).toBe(false));
    expect(getChatRun(key)?.messages.at(-1)?.content).toBe("ตอบใหม่");
  });

  it("does not restore a signed-out user's cache or storage after AuthGate clears them during streaming", async () => {
    const events = new EventTarget();
    const queryClient = new QueryClient();
    const data = new Map<string, string>();
    vi.stubGlobal("window", events);
    vi.stubGlobal("localStorage", { getItem: (k: string) => data.get(k), setItem: (k: string, v: string) => data.set(k, v), removeItem: (k: string) => data.delete(k) });
    events.addEventListener(UNAUTHORIZED_EVENT, () => { queryClient.clear(); data.clear(); });
    const stream = controlledStream("text/event-stream");
    vi.stubGlobal("fetch", async () => stream.response);
    const key = startChatRun({
      queryClient, canErp: false, admin: false, locale: "th", tx: th => th,
      mode: "kb", question: "คำถามของผู้ใช้เก่า", scope: "previous", voice: true,
      baseMessages: [], kbConversationId: "c", erpConversationId: null,
      turnOrder: "", image: null, pdf: null, aiNeedsMac: false,
    });
    const signal = getChatRun(key)?.abortController.signal;
    expect(queryClient.getQueryData(chatSnapshotKey())).toBeDefined();
    expect(data.get("obserp:pending-chat:default:c")).toContain("คำถามของผู้ใช้เก่า");
    events.dispatchEvent(new Event(UNAUTHORIZED_EVENT));
    stream.pushLine('data: {"type":"done","answer":"late","saved":true}\n\n');
    stream.close();
    await new Promise(resolve => setTimeout(resolve, 0));
    expect(signal?.aborted).toBe(true);
    expect(getChatRun(key)).toBeNull();
    expect([...data.keys()]).toEqual([]);
    expect(queryClient.getQueryData(chatSnapshotKey())).toBeUndefined();
  });

  it("does not send an old pending forget cancellation after the account resets", async () => {
    const stream = controlledStream("application/x-ndjson");
    const requests: string[] = [];
    vi.stubGlobal("fetch", async (url: string) => {
      requests.push(url);
      return url.endsWith("/chat") ? stream.response : Response.json({});
    });
    const key = start("erp");
    stream.pushLine('{"type":"memory_event","action":"forget_pending","confirm_token":"sample","candidates":[{"content":"ชา"}]}\n');
    stream.pushLine('{"type":"token","delta":"ตรวจรายการ"}\n');
    await vi.waitFor(() => expect(getChatRun(key)?.messages.at(-1)?.content).toBe("ตรวจรายการ"));
    resetChatStreamStore();
    stream.close();
    await new Promise(resolve => setTimeout(resolve, 0));
    expect(requests).not.toContain("/api/v2/ai/memories/forget");
  });

  it("rejects a KB receipt for a room already owned by a different turn", async () => {
    const first = controlledStream("text/event-stream");
    const second = controlledStream("text/event-stream");
    vi.stubGlobal("fetch", vi.fn().mockResolvedValueOnce(first.response).mockResolvedValueOnce(second.response));
    const one = start("kb");
    first.pushLine('data: {"type":"conversation","conversation_id":"shared"}\n\n');
    await vi.waitFor(() => expect(getChatRun(one)?.conversationId).toBe("shared"));
    const owner = getChatRun(one)?.abortController;
    const two = start("kb");
    second.pushLine('data: {"type":"done","conversation_id":"shared","answer":"other","saved":true}\n\n');
    second.close();
    await vi.waitFor(() => expect(getChatRun(two)?.checkingSave).toBe(false));
    expect(getChatRun(one)?.abortController).toBe(owner);
    expect(getChatRun(two)?.status).toBe("error");
    first.pushLine('data: {"type":"done","answer":"ok","saved":true}\n\n');
    first.close();
    await vi.waitFor(() => expect(getChatRun(one)?.checkingSave).toBe(false));
    expect(getChatRun(one)?.messages.at(-1)?.content).toBe("ok");
  });

  it.each([true, false])("marks an ERP replay read-only without changing voice=%s", async voice => {
    const bodies: Record<string, unknown>[] = [];
    vi.stubGlobal("fetch", async (url: string, init?: RequestInit) => {
      if (url.endsWith("/chat")) bodies.push(JSON.parse(String(init?.body)));
      return Response.json({ type: "done", saved: true });
    });
    for (const replay of [true, false]) {
      const key = startChatRun({
        queryClient: new QueryClient(), canErp: true, admin: false, locale: "th", tx: th => th,
        mode: "erp", question: "จำว่าฉันชอบชา", voice, replay, baseMessages: [], kbConversationId: null,
        erpConversationId: "c", turnOrder: "", image: null, pdf: null, aiNeedsMac: false,
      });
      await vi.waitFor(() => expect(getChatRun(key)?.checkingSave).toBe(false));
    }
    expect(bodies[0]).toMatchObject({ replay: true, use_memory: false, use_tools: true });
    expect(bodies[1]).toMatchObject({ use_memory: true, use_tools: true });
    expect(bodies[1].replay).toBeUndefined();
    expect(bodies.map(b => b.voice_input)).toEqual([voice || undefined, voice || undefined]);
  });

  it.each(["erp", "kb"] as const)("does not combine %s speech with an identical typed confirmation during recovery", source => {
    const question = "จำว่าฉันชอบชา";
    const spoken = { id: "s", role: "user" as const, source, content: question, voice: true };
    const typed = { ...spoken, id: "t", voice: false };
    const answer = { id: "a", role: "assistant" as const, source, content: "บันทึกแล้ว" };
    const pending = { scope: "", source, turn: "pending", question, answer: "", previous: 0, voice: true };
    vi.stubGlobal("localStorage", { getItem: () => JSON.stringify(pending), removeItem: vi.fn() });
    expect(savedReply([spoken, typed, answer], pending)).toBeUndefined();
    expect(savedReply([typed, answer], pending)).toBeUndefined();
    expect(savedReply([{ ...typed, voice: undefined }, answer], { ...pending, voice: false })).toBeUndefined();
    expect(savedReply([spoken, spoken, answer], pending)).toBe(answer);
    expect(recoverPending([typed], null, "c", "", source).map(m => m.voice)).toEqual([false, true]);
  });

  it("does not restore a replay over an unsent draft on Stop", async () => {
    const stream = controlledStream("text/event-stream");
    vi.stubGlobal("fetch", async () => stream.response);
    const key = startChatRun({
      queryClient: new QueryClient(), canErp: true, admin: false, locale: "th", tx: th => th,
      mode: "auto", question: "ถาม", replay: true, baseMessages: [], kbConversationId: null, erpConversationId: null,
      turnOrder: "", image: null, pdf: null, aiNeedsMac: false,
    });
    expect(getChatRun(key)?.status).toBe("routing");
    const result = stopChatRun(key);
    stream.close();
    expect(result.restoreDraft).toBeNull();
  });

  it.each(["auto", "erp"] as const)("drops a spoken question if disconnected while awaiting %s dispatch", async mode => {
    let resume!: (response: Response) => void;
    const wait = new Promise<Response>(resolve => { resume = resolve; });
    const sent: string[] = [];
    vi.stubGlobal("fetch", async (url: string) => {
      if (url.endsWith("/route") || url.endsWith("/conversations")) return wait;
      if (url.includes("/kb/ask") || url.endsWith("/chat")) sent.push(url);
      return Response.json({});
    });
    const key = startChatRun({
      queryClient: new QueryClient(), canErp: true, admin: false, locale: "th", tx: th => th,
      mode, question: "ถาม", voice: true, baseMessages: [], kbConversationId: null, erpConversationId: null,
      turnOrder: "", image: null, pdf: null, aiNeedsMac: false,
    });
    onlineManager.setOnline(false);
    onlineManager.setOnline(true);
    resume(Response.json(mode === "auto" ? { route: "kb" } : { item: { id: "c" } }));
    await vi.waitFor(() => expect(getChatRun(key)?.checkingSave).toBe(false));
    expect(sent).toEqual([]);
    expect(getChatRun(key)?.status).toBe("aborted");
  });

  it("keeps failures out of in-flight recovery and accepts a saved reply after duplicate prompts", async () => {
    const data = new Map<string, string>();
    vi.stubGlobal("localStorage", { getItem: (k: string) => data.get(k), setItem: (k: string, v: string) => data.set(k, v), removeItem: (k: string) => data.delete(k) });
    const stream = controlledStream("application/x-ndjson");
    const user = { role: "user", content: "ถาม", voice: false };
    vi.stubGlobal("fetch", async (url: string) => url.endsWith("/chat") ? stream.response :
      Response.json({ item: { id: "c", messages: [user, user, { role: "assistant", content: "ตอบ" }] } }));
    const key = start("erp");
    expect(recoverPending([], null, "c", "", "erp").some(m => m.unsaved)).toBe(false);
    stream.close();
    await vi.waitFor(() => expect(getChatRun(key)?.checkingSave).toBe(false));
    expect(getChatRun(key)?.messages.map(m => m.content)).toEqual(["ถาม", "ตอบ"]);
    expect(getChatRun(key)?.messages.some(m => m.unsaved)).toBe(false);
  });

  it("removes the empty assistant when ERP fails and retains the failed prompt", async () => {
    vi.stubGlobal("fetch", async (url: string) => url.endsWith("/chat") ? new Response("") : Response.json({ item: { id: "c", messages: [] } }));
    const key = start("erp");
    await vi.waitFor(() => expect(getChatRun(key)?.checkingSave).toBe(false));
    expect(getChatRun(key)?.messages).toMatchObject([{ role: "user", unsaved: true }]);
  });

  it("runs two concurrent streams independently, relinks pending keys, updates React Query caches, and scopes Stop to one run", async () => {
    const streamA = controlledStream("text/event-stream");
    const streamB = controlledStream("text/event-stream");
    const signals = new Map<string, AbortSignal | undefined>();

    vi.stubGlobal(
      "fetch",
      vi.fn(async (url: string | URL, init?: RequestInit) => {
        const u = String(url);
        if (u.startsWith("/api/v2/ai/kb/ask")) {
          const { question } = JSON.parse(String(init?.body ?? "{}")) as { question: string };
          signals.set(question, init?.signal ?? undefined);
          return question === "คำถาม A" ? streamA.response : streamB.response;
        }
        return new Response(JSON.stringify({ error: "not_found" }), { status: 404 });
      }),
    );

    const queryClient = new QueryClient();
    const tx = (th: string) => th;

    const runKeyA = startChatRun({
      queryClient,
      canErp: false,
      admin: false,
      locale: "th",
      tx,
      mode: "kb",
      question: "คำถาม A",
      baseMessages: [],
      kbConversationId: null,
      erpConversationId: null,
      turnOrder: "",
      image: null,
      pdf: null,
      aiNeedsMac: false,
    });

    const runKeyB = startChatRun({
      queryClient,
      canErp: false,
      admin: false,
      locale: "th",
      tx,
      mode: "kb",
      question: "คำถาม B",
      baseMessages: [],
      kbConversationId: null,
      erpConversationId: null,
      turnOrder: "",
      image: null,
      pdf: null,
      aiNeedsMac: false,
    });

    const initialA = getChatRun(runKeyA)!;
    const initialB = getChatRun(runKeyB)!;
    expect(isRunActive(initialA)).toBe(true);
    expect(isRunActive(initialB)).toBe(true);
    expect(initialA.messages).toHaveLength(2);
    expect(initialB.messages).toHaveLength(2);
    expect(chatStreamStore.getSnapshot().activeKeys.size).toBe(2);

    streamA.pushLine(`data: ${JSON.stringify({ type: "conversation", conversation_id: "kb-A", title: "คำถาม A" })}\n\n`);
    streamA.pushLine(`data: ${JSON.stringify({ type: "token", delta: "ส่วนที่ 1 " })}\n\n`);
    await new Promise((r) => setTimeout(r, 25));

    expect(getChatRun(runKeyA)?.runKey).toBe("kb:kb-A");
    expect(getChatRun("kb:kb-A")?.messages[1]?.content).toBe("ส่วนที่ 1 ");

    stopChatRun(runKeyB);
    expect(signals.get("คำถาม B")?.aborted).toBe(true);
    expect(signals.get("คำถาม A")?.aborted).toBe(false);
    expect(getChatRun(runKeyB)?.status).toBe("aborted");

    streamA.pushLine(`data: ${JSON.stringify({ type: "token", delta: "ส่วนที่ 2" })}\n\n`);
    streamA.pushLine(
      `data: ${JSON.stringify({
        type: "done",
        conversation_id: "kb-A",
        message_id: "m-a1",
        answer: "ส่วนที่ 1 ส่วนที่ 2",
        refused: false,
        citations: [],
        suggest_ticket: false,
      })}\n\n`,
    );
    streamA.close();
    await new Promise((r) => setTimeout(r, 25));

    expect(getChatRun("kb:kb-A")?.status).toBe("done");
    expect(getChatRun("kb:kb-A")?.messages[1]?.content).toBe("ส่วนที่ 1 ส่วนที่ 2");

    const cachedThread = queryClient.getQueryData<Array<{ content: string }>>(chatThreadCacheKey("kb", "kb-A"));
    expect(cachedThread?.map((m) => m.content)).toEqual(["คำถาม A", "ส่วนที่ 1 ส่วนที่ 2"]);
    const history = queryClient.getQueryData<ChatHistoryEntry[]>(historyListQuery(false).queryKey);
    expect(history?.some((e) => e.key === "kb:kb-A")).toBe(true);
  });
  it("routes a chat with a chosen bot to the ERP chat and sends its bot_id", async () => {
    const bodies: Array<Record<string, unknown>> = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (url: string | URL, init?: RequestInit) => {
        if (String(url).startsWith("/api/v2/ai/chat")) bodies.push(JSON.parse(String(init?.body ?? "{}")));
        return new Response(JSON.stringify({ error: "not_found" }), { status: 404 });
      }),
    );
    startChatRun({
      queryClient: new QueryClient(),
      canErp: true,
      admin: false,
      locale: "th",
      tx: (th: string) => th,
      mode: "auto",
      question: "สวัสดี",
      baseMessages: [],
      kbConversationId: null,
      erpConversationId: null,
      turnOrder: "",
      image: null,
      pdf: null,
      aiNeedsMac: false,
      botId: "bot-tax",
    });
    await new Promise((r) => setTimeout(r, 25));
    expect(bodies[0]?.bot_id).toBe("bot-tax");
  });
});
