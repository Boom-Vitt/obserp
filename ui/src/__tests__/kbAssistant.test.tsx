import { readFileSync } from "node:fs";
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ErpMessageBubble, KbMessageBubble, KbSuggestions } from "../components/ai/AiChat";
import {
  askKb,
  streamKbAsk,
  askResponseToMessage,
  askRoute,
  fetchKbArticle,
  helpdeskTicketSearch,
  KB_REFUSAL_TEXT,
  parseAiMention,
  parseKbHistory,
  readStoredConversation,
  sendKbFeedback,
  storeConversation,
  pickVoiceMime,
  voiceClipTooShort,
  VOICE_TOO_SHORT_TH,
  transcribeVoice,
  microphoneDenied,
  voiceErrorText,
  voiceFailureAction,
  VoiceError,
  VOICE_NEEDS_MAC_EN,
  VOICE_NEEDS_MAC_TH,
  KB_AI_NEEDS_MAC_TH,
  askNeedsMac,
  askAvailableNow,
  voiceAvailableNow,
  watchRecovery,
  restoreKbConversation,
  kbProcessedOnOrgMac,
  voiceRequested,
  withoutVoiceParam,
  VOICE_CANNOT_ARM_TH,
  KB_LOCAL_PROCESSING_TH,
  KB_MAC_PROCESSING_TH,
  type KbMessage,
} from "../lib/kbAssistant";
import { UNAUTHORIZED_EVENT } from "../lib/api";

const th = (a: string) => a;
const noop = () => undefined;

function stubFetch(status: number, body: unknown) {
  const fn = vi.fn(async () => new Response(body === undefined ? null : JSON.stringify(body), { status }));
  vi.stubGlobal("fetch", fn);
  return fn;
}

afterEach(() => vi.unstubAllGlobals());

describe("kbAssistant contract client", () => {
  it("auto mode goes to the action chat only when the model says so; any failure keeps the knowledge answer", async () => {
    const fn = stubFetch(200, { route: "erp" });
    await expect(askRoute("อีกครึ่งชั่วโมงบอกให้ไปห้องประชุมด้วย")).resolves.toBe("erp");
    expect((fn.mock.calls[0] as unknown as [string])[0]).toContain("/api/v2/ai/route");
    stubFetch(200, { route: "kb" });
    await expect(askRoute("ระบบแจ้งเตือนใช้ทำอะไร")).resolves.toBe("kb");
    stubFetch(503, { error: "local_ai_unavailable" });
    await expect(askRoute("remind me at 4pm")).resolves.toBe("kb");
  });

  it("posts the question with the running conversation id", async () => {
    const fn = stubFetch(200, {
      conversation_id: "c1",
      message_id: "m2",
      answer: "ลาพักร้อนได้ 6 วันต่อปี",
      refused: false,
      citations: [{ article_id: "kb-hr-leave", title: "นโยบายวันลา", url: "/kb/kb-hr-leave", snippet: "6 วัน" }],
      suggest_ticket: false,
    });
    const res = await askKb("ลาพักร้อนได้กี่วัน", "c1");
    expect(res.conversation_id).toBe("c1");
    const [url, init] = fn.mock.calls[0] as unknown as [string, RequestInit];
    expect(url).toBe("/api/v2/ai/kb/ask");
    expect(JSON.parse(String(init.body))).toEqual({ question: "ลาพักร้อนได้กี่วัน", conversation_id: "c1" });
  });

  it("omits conversation_id on the first question", async () => {
    const fn = stubFetch(200, { conversation_id: "c9", message_id: "m1", answer: "", refused: true, citations: [], suggest_ticket: true });
    await askKb("q", null);
    const init = (fn.mock.calls[0] as unknown as [string, RequestInit])[1];
    expect(JSON.parse(String(init.body))).toEqual({ question: "q" });
  });

  it("accepts a 204 feedback reply and throws on errors", async () => {
    stubFetch(204, undefined);
    await expect(sendKbFeedback("m2", true)).resolves.toBeUndefined();
    stubFetch(401, { error: "unauthorized" });
    await expect(sendKbFeedback("m2", false)).rejects.toThrow(/HTTP 401/);
  });

  it("normalizes an article wrapped in {article} with a content field", async () => {
    stubFetch(200, { article: { id: "kb-it-pw", title: "รีเซ็ตรหัสผ่าน", content: "กด **ลืมรหัสผ่าน**", category: "IT" } });
    await expect(fetchKbArticle("kb-it-pw")).resolves.toEqual({
      id: "kb-it-pw",
      title: "รีเซ็ตรหัสผ่าน",
      body: "กด **ลืมรหัสผ่าน**",
      category: "IT",
      updated_at: undefined,
    });
  });
});

describe("voice questions", () => {
  it("picks webm/opus on Chrome and mp4 on Safari WebViews", () => {
    expect(pickVoiceMime((t) => t.startsWith("audio/webm"))).toBe("audio/webm;codecs=opus");
    expect(pickVoiceMime((t) => t === "audio/mp4")).toBe("audio/mp4");
    expect(pickVoiceMime(() => false)).toBeNull();
  });

  it("keeps a tap-and-release on the device instead of uploading it", () => {
    expect(voiceClipTooShort(120, 5)).toBe(true); // WebKit's empty WebM stub
    expect(voiceClipTooShort(250, 5_777)).toBe(true);
    expect(voiceClipTooShort(2_000, 300)).toBe(true); // container header only
    expect(voiceClipTooShort(1_000, 26_261)).toBe(false);
    expect(VOICE_TOO_SHORT_TH).toMatch(/สั้นเกินไป/);
  });

  it("posts the raw clip with its base media type and the conversation id", async () => {
    const fn = stubFetch(200, { text: "ลาพักร้อนได้กี่วัน", route: "kb_ask", kb_status: 200, kb: { conversation_id: "c1" } });
    const res = await transcribeVoice(new Blob(["x"], { type: "audio/webm;codecs=opus" }), "c 1", "erp");
    expect(res.kb?.conversation_id).toBe("c1");
    const [url, init] = fn.mock.calls[0] as unknown as [string, RequestInit];
    expect(url).toBe("/api/v2/ai/voice/transcribe?mode=erp&conversation_id=c+1");
    expect((init.headers as Record<string, string>)["Content-Type"]).toBe("audio/webm");
    expect(init.body).toBeInstanceOf(Blob);
  });

  // Codex review: a 401 from the voice endpoint left the user on a dead session instead of sign-in.
  it("a 401 sends the user to sign in", async () => {
    const win = new EventTarget();
    const heard = vi.fn();
    win.addEventListener(UNAUTHORIZED_EVENT, heard);
    vi.stubGlobal("window", win);
    stubFetch(401, { error: "unauthorized" });
    await transcribeVoice(new Blob(["x"], { type: "audio/mp4" })).catch(() => undefined);
    expect(heard).toHaveBeenCalledOnce();
  });

  it("turns server error codes into Thai messages", async () => {
    stubFetch(422, { error: "no_speech" });
    const err = await transcribeVoice(new Blob(["x"], { type: "audio/mp4" })).catch((e: unknown) => e);
    expect(err).toBeInstanceOf(VoiceError);
    expect((err as VoiceError).status).toBe(422);
    expect(voiceErrorText(err)).toContain("ไม่ได้ยินเสียงพูด");
    expect(voiceErrorText(new VoiceError(503, "ai_busy"))).toBe("AI กำลังทำงานอื่นอยู่ ลองใหม่อีกสักครู่");
    expect(voiceErrorText(new VoiceError(500, "boom"))).toBe("ถอดเสียงไม่สำเร็จ ลองพูดใหม่อีกครั้ง หรือพิมพ์คำถามแทน");
  });

  // AU3 voice audit: a raw code (model_loaded_elsewhere, HTTP 500, "Load failed") reached the screen.
  it("never shows a raw code: every failure is a Thai sentence with a next step", () => {
    const errs = [new VoiceError(500, "boom"), new VoiceError(500, "HTTP 500"), new VoiceError(503, "model_loaded_elsewhere"),
      new VoiceError(403, "forbidden"), new VoiceError(401, "unauthorized"), new TypeError("Load failed"), "x"];
    for (const e of errs) {
      const text = voiceErrorText(e);
      expect(text).not.toMatch(/[A-Za-z_]{3,}|\d{3}/);
      expect(text).toMatch(/[ก-๙]/);
    }
    expect(voiceErrorText(new VoiceError(401, "unauthorized"))).toContain("เข้าสู่ระบบ");
    expect(voiceErrorText(new VoiceError(403, "forbidden"))).toContain("ผู้ดูแล");
  });
});

describe("a new chat stops every request that carries the old conversation id", () => {
  // A server that answers with the old conversation after a tick unless the request is aborted first.
  const slowServer = () =>
    vi.stubGlobal(
      "fetch",
      vi.fn(
        (_url: string, init?: RequestInit) =>
          new Promise<Response>((resolve, reject) => {
            init?.signal?.addEventListener("abort", () => reject(new DOMException("aborted", "AbortError")));
            const body = { conversation_id: "old", message_id: "m", answer: "a", citations: [], text: "t", route: "kb_ask", kb: { conversation_id: "old" } };
            setTimeout(() => resolve(new Response(JSON.stringify(body), { status: 200 })), 0);
          }),
      ),
    );
  // One row per request that carries a conversation id: how it is sent and the ref new chat aborts.
  const rows: Array<[string, (signal: AbortSignal) => Promise<unknown>, string]> = [
    ["typed question", (signal) => askKb("แล้วปีถัดไปล่ะ", "old", signal), "kbAbortRef"],
    ["voice question", (signal) => transcribeVoice(new Blob(["x"], { type: "audio/webm" }), "old", "kb", signal), "voiceAbortRef"],
  ];
  const chat = readFileSync(new URL("../components/ai/AiChat.tsx", import.meta.url), "utf8");
  const newChat = chat.match(/const newChat = \(\) => \{([\s\S]*?)\n  \};/)?.[1] ?? "";

  it.each(rows)("%s: new chat aborts it, so its answer never lands in the new chat", async (_name, send, ref) => {
    slowServer();
    const controller = new AbortController();
    const pending = send(controller.signal);
    controller.abort();
    await expect(pending).rejects.toMatchObject({ name: "AbortError" });
    expect(chat).toContain(`${ref}.current = controller;`);
    if (ref === "voiceAbortRef") {
      expect(newChat).toContain("cancelVoice();");
      expect(chat).toMatch(/const cancelVoice = useStable\(\(\) => \{\s*voiceAbortRef\.current\?\.abort\(\);/);
    } else {
      expect(newChat).toContain(`${ref}.current?.abort();`);
    }
  });
});

describe("voice failures and microphone permission", () => {
  it("stops the clip and explains how to retry when the speech host is unavailable", () => {
    const err = new VoiceError(503, "asr_unavailable");
    expect(voiceFailureAction(err)).toBe("stop");
    expect(voiceErrorText(err)).toBe(VOICE_NEEDS_MAC_TH);
    expect(VOICE_NEEDS_MAC_TH).toContain("ลองใหม่");
    expect(VOICE_NEEDS_MAC_TH).toMatch(/Mac.*ถอดเสียง.*พิมพ์/);
    expect(VOICE_NEEDS_MAC_EN).toMatch(/Mac.*speech.*type/i);
  });

  it("says a recording with patient data was not processed, not that transcription failed", () => {
    const err = new VoiceError(422, "patient_data_blocked");
    expect(voiceErrorText(err)).toBe("เสียงที่อัดดูเหมือนมีเลขประจำตัวผู้ป่วย จึงไม่ได้ประมวลผล ถ้าเป็นเลขซีเรียลหรือเลขเอกสาร พิมพ์แทนได้");
    expect(voiceFailureAction(err)).toBe("keep");
  });

  it("stops the current recording on 404 and keeps the mic for retryable errors", () => {
    expect(voiceFailureAction(new VoiceError(404, "not_found"))).toBe("stop");
    expect(voiceFailureAction(new VoiceError(429, "asr_busy"))).toBe("keep");
    expect(voiceFailureAction(new VoiceError(503, "other"))).toBe("keep");
    expect(voiceFailureAction(new Error("network"))).toBe("keep");
  });

  it("treats a throwing permissions.query (Android WebView) as unknown, not denied", async () => {
    const sync = { query: () => { throw new TypeError("microphone is not a valid PermissionName"); } } as unknown as Permissions;
    const rejected = { query: () => Promise.reject(new TypeError("unsupported")) } as unknown as Permissions;
    await expect(microphoneDenied(sync)).resolves.toBe(false);
    await expect(microphoneDenied(rejected)).resolves.toBe(false);
    await expect(microphoneDenied(undefined)).resolves.toBe(false);
  });

  it("reports a denied microphone only when the browser says so", async () => {
    const state = (s: PermissionState) => ({ query: async () => ({ state: s }) }) as unknown as Permissions;
    await expect(microphoneDenied(state("denied"))).resolves.toBe(true);
    await expect(microphoneDenied(state("prompt"))).resolves.toBe(false);
    await expect(microphoneDenied(state("granted"))).resolves.toBe(false);
  });
});

describe("recovery after the phone links to the Mac", () => {
  function stubPage() {
    const doc = Object.assign(new EventTarget(), { visibilityState: "visible" as DocumentVisibilityState });
    const win = new EventTarget();
    vi.stubGlobal("document", doc);
    vi.stubGlobal("window", win);
    const setVisible = (visible: boolean) => {
      doc.visibilityState = visible ? "visible" : "hidden";
      doc.dispatchEvent(new Event("visibilitychange"));
    };
    return { win, setVisible };
  }

  afterEach(() => vi.useRealTimers());

  it("backs off 15s, 30s, 60s, then every 2 min, and reports once the probe answers", async () => {
    vi.useFakeTimers();
    stubPage();
    let linked = false;
    const probe = vi.fn(async () => linked);
    const onBack = vi.fn();
    watchRecovery(probe, onBack);
    expect(probe).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(14_999);
    expect(probe).toHaveBeenCalledTimes(0);
    await vi.advanceTimersByTimeAsync(1);
    expect(probe).toHaveBeenCalledTimes(1);
    await vi.advanceTimersByTimeAsync(30_000);
    expect(probe).toHaveBeenCalledTimes(2);
    await vi.advanceTimersByTimeAsync(60_000);
    expect(probe).toHaveBeenCalledTimes(3);
    await vi.advanceTimersByTimeAsync(119_999);
    expect(probe).toHaveBeenCalledTimes(3);
    await vi.advanceTimersByTimeAsync(1);
    expect(probe).toHaveBeenCalledTimes(4);
    await vi.advanceTimersByTimeAsync(120_000);
    expect(probe).toHaveBeenCalledTimes(5);
    linked = true;
    await vi.advanceTimersByTimeAsync(120_000);
    expect(onBack).toHaveBeenCalledTimes(1);
    await vi.advanceTimersByTimeAsync(600_000);
    expect(probe).toHaveBeenCalledTimes(6);
  });

  it("stops while hidden, probes on return and on 'online', and stop() ends it", async () => {
    vi.useFakeTimers();
    const { win, setVisible } = stubPage();
    const probe = vi.fn(async () => false);
    const stop = watchRecovery(probe, vi.fn());
    setVisible(false);
    await vi.advanceTimersByTimeAsync(600_000);
    expect(probe).not.toHaveBeenCalled();
    setVisible(true);
    await vi.advanceTimersByTimeAsync(0);
    expect(probe).toHaveBeenCalledTimes(1);
    win.dispatchEvent(new Event("online"));
    await vi.advanceTimersByTimeAsync(0);
    expect(probe).toHaveBeenCalledTimes(2);
    // Waking resets the backoff to 15 s.
    await vi.advanceTimersByTimeAsync(15_000);
    expect(probe).toHaveBeenCalledTimes(3);
    stop();
    win.dispatchEvent(new Event("online"));
    setVisible(true);
    await vi.advanceTimersByTimeAsync(600_000);
    expect(probe).toHaveBeenCalledTimes(3);
  });

  it("does not stack probes while one is in flight", async () => {
    vi.useFakeTimers();
    const { win } = stubPage();
    let release: (v: boolean) => void = () => undefined;
    const probe = vi.fn(() => new Promise<boolean>((ok) => (release = ok)));
    const onBack = vi.fn();
    watchRecovery(probe, onBack);
    win.dispatchEvent(new Event("online"));
    win.dispatchEvent(new Event("online"));
    await vi.advanceTimersByTimeAsync(20_000);
    expect(probe).toHaveBeenCalledTimes(1);
    release(true);
    await vi.advanceTimersByTimeAsync(0);
    expect(onBack).toHaveBeenCalledTimes(1);
  });

  it("probes voice with an empty clip: 503 means not linked, any early rejection means a speech host answers", async () => {
    const fn = stubFetch(503, { error: "asr_unavailable" });
    await expect(voiceAvailableNow()).resolves.toBe(false);
    const [url, init] = fn.mock.calls[0] as unknown as [string, RequestInit];
    expect(url).toBe("/api/v2/ai/voice/transcribe");
    expect(init.method).toBe("POST");
    expect(init.body).toBe("");
    stubFetch(422, { error: "invalid_audio" });
    await expect(voiceAvailableNow()).resolves.toBe(true);
    stubFetch(429, { error: "asr_busy" });
    await expect(voiceAvailableNow()).resolves.toBe(true);
    vi.stubGlobal("fetch", vi.fn(async () => Promise.reject(new TypeError("offline"))));
    await expect(voiceAvailableNow()).resolves.toBe(false);
  });

  it("probes ask with an empty question that is rejected before retrieval", async () => {
    const fn = stubFetch(400, { error: "invalid_payload" });
    await expect(askAvailableNow()).resolves.toBe(true);
    const [url, init] = fn.mock.calls[0] as unknown as [string, RequestInit];
    expect(url).toBe("/api/v2/ai/kb/ask");
    expect(JSON.parse(String(init.body))).toEqual({ question: "" });
    stubFetch(503, { error: "local_ai_unavailable" });
    await expect(askAvailableNow()).resolves.toBe(false);
  });

  it("recognises an ask that failed because the AI host is not linked", async () => {
    stubFetch(503, { error: "tailscale_ai_unavailable" });
    const err = await askKb("q").catch((e: unknown) => e);
    expect(askNeedsMac(err)).toBe(true);
    stubFetch(503, { error: "ai_busy" });
    expect(askNeedsMac(await askKb("q").catch((e: unknown) => e))).toBe(false);
    stubFetch(500, { error: "boom" });
    expect(askNeedsMac(await askKb("q").catch((e: unknown) => e))).toBe(false);
    expect(askNeedsMac(new Error("Failed to fetch"))).toBe(false);
    expect(KB_AI_NEEDS_MAC_TH).toBe("ถาม AI ได้เมื่อเชื่อมต่อกับเครื่อง Mac ขององค์กร");
  });
});

describe("parseKbHistory", () => {
  it("reads role/content rows and keeps citations and feedback", () => {
    const msgs = parseKbHistory({
      conversation_id: "c1",
      messages: [
        { id: "m1", role: "user", content: "OT คิดยังไง" },
        { message_id: "m2", role: "assistant", content: "1.5 เท่า", citations: [{ article_id: "kb-ot", title: "OT" }], helpful: true },
      ],
    });
    expect(msgs.map((m) => [m.id, m.role, m.content])).toEqual([
      ["m1", "user", "OT คิดยังไง"],
      ["m2", "assistant", "1.5 เท่า"],
    ]);
    expect(msgs[1].citations?.[0].article_id).toBe("kb-ot");
    expect(msgs[1].helpful).toBe(true);
  });

  it("expands question/answer pairs into two bubbles", () => {
    const msgs = parseKbHistory([{ message_id: "m5", question: "ที่จอดรถ", answer: KB_REFUSAL_TEXT, refused: true, suggest_ticket: true }]);
    expect(msgs).toHaveLength(2);
    expect(msgs[0]).toMatchObject({ role: "user", content: "ที่จอดรถ" });
    expect(msgs[1]).toMatchObject({ id: "m5", role: "assistant", refused: true, suggest_ticket: true });
  });

  it("returns nothing for junk", () => {
    expect(parseKbHistory(null)).toEqual([]);
    expect(parseKbHistory({ messages: "x" })).toEqual([]);
  });
});

describe("helpers", () => {
  it("detects @AI mentions in team chat", () => {
    expect(parseAiMention("@AI วันลาพักร้อนมีกี่วัน")).toBe("วันลาพักร้อนมีกี่วัน");
    expect(parseAiMention("  @ai: reset password")).toBe("reset password");
    expect(parseAiMention("@AI")).toBeNull();
    expect(parseAiMention("@AIDEN hello")).toBeNull();
    expect(parseAiMention("hello @AI")).toBeNull();
  });

  it("falls back to the refusal text when a refused answer is empty", () => {
    const msg = askResponseToMessage({ conversation_id: "c", message_id: "m", answer: "", refused: true, citations: [], suggest_ticket: true });
    expect(msg.content).toBe(KB_REFUSAL_TEXT);
  });

  it("links the ticket form on the ops tab with the question", () => {
    expect(helpdeskTicketSearch("เครื่องพิมพ์เสีย")).toEqual({ tab: "ops", ticket: "เครื่องพิมพ์เสีย" });
  });

  it("survives storage that throws", () => {
    vi.stubGlobal("window", {
      localStorage: {
        getItem: () => {
          throw new Error("blocked");
        },
        setItem: () => {
          throw new Error("blocked");
        },
      },
    });
    expect(readStoredConversation()).toBeNull();
    expect(() => storeConversation("c1")).not.toThrow();
  });
});

describe("AiChat knowledge bubbles", () => {
  const render = (msg: KbMessage) =>
    renderToStaticMarkup(<KbMessageBubble msg={msg} tx={th} onOpenArticle={noop} onFeedback={noop} onOpenTicket={noop} />);

  it("drops the ticket button without a ticket callback and names the AI assistant on the harness server", () => {
    const refused: KbMessage = { id: "m9", role: "assistant", content: "ไม่พบ", refused: true, suggest_ticket: true };
    const full = renderToStaticMarkup(<KbMessageBubble msg={refused} tx={th} onOpenArticle={noop} onFeedback={noop} onOpenTicket={noop} onTryErp={noop} />);
    expect(full).toContain("kb-open-ticket");
    expect(full).toContain("ค้นใน ERP");
    expect(full).toContain("แจ้งฝ่ายช่วยเหลือ");
    const harness = renderToStaticMarkup(<KbMessageBubble msg={refused} tx={th} onOpenArticle={noop} onFeedback={noop} onTryErp={noop} harness />);
    expect(harness).not.toContain("kb-open-ticket");
    expect(harness).toContain("ถามผู้ช่วย AI แทน");
    expect(harness).not.toContain("ERP");
    const answer = renderToStaticMarkup(<ErpMessageBubble msg={{ id: "a1", role: "assistant", content: "ตอบ" }} tx={th} th live={false} harness />);
    expect(answer).toContain("จากผู้ช่วย AI");
    expect(answer).not.toContain("จากข้อมูล ERP");
  });

  it("renders citation chips and open feedback buttons on an answer", () => {
    const html = render({
      id: "m2",
      role: "assistant",
      content: "ลาพักร้อนได้ 6 วัน",
      citations: [{ article_id: "kb-hr-leave", title: "นโยบายวันลา" }],
      helpful: null,
    });
    expect(html).toContain('data-testid="kb-msg-answer"');
    expect(html).toContain("[1] นโยบายวันลา");
    expect(html).not.toContain("kb-open-ticket");
    expect(html).toMatch(/data-testid="kb-feedback-up"/);
    expect(html).not.toContain("disabled");
  });

  it("folds repeated citations into one collapsed row under the answer, with the answer text first", () => {
    const html = render({
      id: "m5",
      role: "assistant",
      content: "ลาพักร้อนได้ 6 วัน [1] และสะสมได้ [2]",
      citations: [
        { article_id: "kb-hr-leave", title: "นโยบายวันลา" },
        { article_id: "kb-hr-leave", title: "นโยบายวันลา" },
        { article_id: "kb-hr-carry", title: "วันลาสะสม" },
      ],
    });
    expect(html).toContain("แหล่งอ้างอิง (2)");
    expect(html.match(/data-testid="kb-citation"/g)).toHaveLength(2);
    expect(html).toContain("[1,2] นโยบายวันลา");
    expect(html).not.toMatch(/<details[^>]* open/);
    expect(html.indexOf("ลาพักร้อนได้ 6 วัน")).toBeLessThan(html.indexOf("kb-sources"));
  });

  it("shows turn controls only where the thread allows them, each with a Thai label", () => {
    const user: KbMessage = { id: "u", role: "user", content: "ลาได้กี่วัน" };
    const none = renderToStaticMarkup(<KbMessageBubble msg={user} tx={th} onOpenArticle={noop} onFeedback={noop} onOpenTicket={noop} />);
    expect(none).not.toContain("cl-turn-actions");
    const html = renderToStaticMarkup(
      <KbMessageBubble msg={user} idx={2} tx={th} onOpenArticle={noop} onFeedback={noop} onOpenTicket={noop} canEdit canRewind onEdit={noop} onRewind={noop} />,
    );
    expect(html).toContain('aria-label="แก้ไขคำถามล่าสุด"');
    expect(html).toContain('aria-label="ย้อนกลับมาที่ข้อความนี้"');
    expect(html).not.toContain("chat-regenerate");
  });

  it("shows the helpdesk button on a refusal", () => {
    const html = render({ id: "m3", role: "assistant", content: KB_REFUSAL_TEXT, refused: true, suggest_ticket: true, citations: [] });
    expect(html).toContain('data-testid="kb-msg-refused"');
    expect(html).toContain("แจ้งฝ่ายช่วยเหลือ");
  });

  it("renders degraded_notice as a muted chip on answers only and omits it on refusals", () => {
    const notice = "ตอบจากการค้นหาด้วยคำสำคัญและบทความที่เชื่อมโยง เนื่องจากพักตัวค้นหาความหมายชั่วคราวเพื่อประหยัดหน่วยความจำ";
    const answered = render({ id: "m-deg-1", role: "assistant", content: "คำตอบ", degraded_notice: notice });
    expect(answered).toContain('data-testid="kb-degraded-notice"');
    expect(answered).toContain(notice);
    const refused = render({ id: "m-deg-2", role: "assistant", content: KB_REFUSAL_TEXT, refused: true, degraded_notice: notice });
    expect(refused).not.toContain('data-testid="kb-degraded-notice"');
  });

  it("folds sources and related topics into one collapsed disclosure and hides inline buttons on mobile", () => {
    const html = renderToStaticMarkup(
      <KbMessageBubble
        msg={{
          id: "m-mob",
          role: "assistant",
          content: "คำตอบ",
          citations: [{ article_id: "kb-1", title: "บทความหลัก" }],
          related: [{ article_id: "kb-2", title: "บทความเชื่อมโยง" }],
        }}
        tx={th}
        isMobile
        canFork
        canRegenerate
        onFork={noop}
        onRegenerate={noop}
        onOpenArticle={noop}
        onFeedback={noop}
        onOpenTicket={noop}
      />,
    );
    expect(html).toContain("แหล่งอ้างอิง 1 · เกี่ยวข้อง 1");
    expect(html).not.toMatch(/<details[^>]* open/);
    // On mobile, all action buttons live inside the collapsed <details class="cl-msg-overflow"> sheet.
    const beforeOverflow = html.slice(0, html.indexOf('class="cl-msg-overflow"'));
    expect(beforeOverflow).not.toContain('data-testid="chat-copy"');
    expect(beforeOverflow).not.toContain('data-testid="chat-regenerate"');
    expect(html).toContain('data-testid="msg-actions-trigger"');
    expect(html).toContain('data-testid="ai-fork-turn"');
  });

  it("locks feedback after a vote", () => {
    const html = render({ id: "m4", role: "assistant", content: "x", helpful: false });
    expect(html).toMatch(/aria-pressed="true"[^>]*data-testid="kb-feedback-down"/);
    expect(html).toContain("ขอบคุณสำหรับความคิดเห็น");
  });

  it("lists suggested questions on the empty state", () => {
    const html = renderToStaticMarkup(
      <KbSuggestions items={[{ question: "ลาป่วยต้องใช้ใบรับรองแพทย์ไหม" }]} tx={th} onPick={noop} />,
    );
    expect(html).toContain('data-testid="kb-suggestion"');
    expect(html).toContain("ลาป่วยต้องใช้ใบรับรองแพทย์ไหม");
  });
});

describe("restore after the app relaunches on a new origin", () => {
  // Routes GET /api/v2/ai/kb/* to canned replies; anything unlisted is a 404 route.
  function stubRoutes(routes: Record<string, [number, unknown]>) {
    const fn = vi.fn(async (url: string) => {
      const [status, body] = routes[url] ?? [404, { error: "not_found" }];
      return new Response(JSON.stringify(body), { status });
    });
    vi.stubGlobal("fetch", fn);
    return fn;
  }
  const msgs = { messages: [{ id: "m1", role: "user", content: "ลาพักร้อนกี่วัน" }] };

  it("uses the stored id first and does not list conversations", async () => {
    const fn = stubRoutes({ "/api/v2/ai/kb/conversations/c-old": [200, msgs] });
    await expect(restoreKbConversation("c-old")).resolves.toMatchObject({ id: "c-old", messages: [{ content: "ลาพักร้อนกี่วัน" }] });
    expect(fn).toHaveBeenCalledTimes(1);
  });

  it("restores the newest server conversation when nothing is stored or the stored id is gone", async () => {
    const fn = stubRoutes({
      "/api/v2/ai/kb/conversations?limit=1": [200, [{ conversation_id: "c-new", title: "ลา", updated_at: "2026-12-05T01:00:00Z" }]],
      "/api/v2/ai/kb/conversations/c-new": [200, msgs],
    });
    await expect(restoreKbConversation(null)).resolves.toMatchObject({ id: "c-new", messages: [{ role: "user" }] });
    await expect(restoreKbConversation("c-wiped")).resolves.toMatchObject({ id: "c-new" });
    expect(fn.mock.calls.map((c) => c[0])).toContain("/api/v2/ai/kb/conversations/c-wiped");
  });

  it("starts empty when the list route is missing or the caller has no conversations", async () => {
    stubRoutes({});
    await expect(restoreKbConversation(null)).resolves.toBeNull();
    stubRoutes({ "/api/v2/ai/kb/conversations?limit=1": [200, { conversations: [] }] });
    await expect(restoreKbConversation(null)).resolves.toBeNull();
  });

  it("surfaces other failures instead of silently dropping history", async () => {
    stubRoutes({ "/api/v2/ai/kb/conversations/c1": [500, { error: "boom" }] });
    await expect(restoreKbConversation("c1")).rejects.toThrow(/500/);
  });
});

describe("where answers are processed", () => {
  it("says this machine on the desktop app and the org Mac on a phone or a remote browser", () => {
    expect(kbProcessedOnOrgMac("127.0.0.1", false)).toBe(false);
    expect(kbProcessedOnOrgMac("localhost", false)).toBe(false);
    expect(kbProcessedOnOrgMac("127.0.0.1", true)).toBe(true);
    expect(kbProcessedOnOrgMac("mac-studio.tail1234.ts.net", false)).toBe(true);
    expect(KB_LOCAL_PROCESSING_TH).toBe("ประมวลผลบนเครื่องนี้");
    expect(KB_MAC_PROCESSING_TH).toBe("ประมวลผลบนเครื่อง Mac ขององค์กร · ข้อมูลไม่ออกนอกองค์กร");
  });
});

describe("graph-related articles under an answer", () => {
  const related = [{ article_id: "kb-hr-sick", title: "นโยบายลาป่วย", relation: "same_category" }];

  it("keeps related articles from ask and from history, and drops rows without an id", () => {
    const msg = askResponseToMessage({
      conversation_id: "c", message_id: "m", answer: "x", refused: false, citations: [], suggest_ticket: false,
      related: [...related, { title: "no id" }],
    } as never);
    expect(msg.related).toEqual(related);
    expect(parseKbHistory([{ id: "m", role: "assistant", content: "x", related }])[0].related).toEqual(related);
  });

  it("shows tappable chips under the answer and hides the row when there are none", () => {
    const opened: string[] = [];
    const bubble = (r?: typeof related) => (
      <KbMessageBubble msg={{ id: "m", role: "assistant", content: "x", related: r }} tx={th} onOpenArticle={(id) => opened.push(id)} onFeedback={noop} onOpenTicket={noop} />
    );
    const html = renderToStaticMarkup(bubble(related));
    expect(html).toContain("เรื่องที่เกี่ยวข้อง");
    expect(html).toContain('data-testid="kb-related"');
    expect(html).toContain("นโยบายลาป่วย");
    expect(renderToStaticMarkup(bubble([]))).not.toContain("เรื่องที่เกี่ยวข้อง");
    expect(renderToStaticMarkup(bubble(undefined))).not.toContain("เรื่องที่เกี่ยวข้อง");
  });
});

describe("/ask?voice=1 from the AI Home voice action", () => {
  it("arms only for voice=1, whether the router parsed it as a number or a string", () => {
    expect(voiceRequested({ voice: 1 })).toBe(true);
    expect(voiceRequested({ voice: "1" })).toBe(true);
    expect(voiceRequested({ voice: 0 })).toBe(false);
    expect(voiceRequested({ voice: "yes" })).toBe(false);
    expect(voiceRequested({})).toBe(false);
  });

  it("drops only the voice parameter so a reload or Back does not re-arm the mic", () => {
    expect(withoutVoiceParam({ voice: 1, article: "kb-hr-leave" })).toEqual({ article: "kb-hr-leave" });
    expect(withoutVoiceParam({ voice: "1" })).toEqual({});
  });

  it("has a Thai note for when the microphone cannot be armed", () => {
    expect(VOICE_CANNOT_ARM_TH).toMatch(/ไมโครโฟน/);
  });
});

it("keeps file review failures out of server recovery and hides details in a KB stream", async () => {
  const response = { type: "error", status: 503, error: "attachment_review_unavailable", message: "private-detail" };
  const fetch = vi.fn(async () => new Response("data: " + JSON.stringify(response) + "\n\n", { headers: { "Content-Type": "text/event-stream" } }));
  vi.stubGlobal("fetch", fetch);
  const error = await streamKbAsk("read", null, {}).catch((err: Error) => err);
  expect(error).toMatchObject({ code: response.error });
  expect(String(error)).not.toContain("private-detail");
  expect(askNeedsMac(error)).toBe(false);
  expect(fetch).toHaveBeenCalledOnce();
});

it("rejects EOF after a KB conversation id and ignores SSE comments", async () => {
  const onDone = vi.fn();
  const onConversation = vi.fn();
  vi.stubGlobal("fetch", async () => new Response(': ping\n\ndata: {"type":"conversation","conversation_id":"new"}\n\n', {
    headers: { "Content-Type": "text/event-stream" },
  }));
  await expect(streamKbAsk("คำถาม", null, { onConversation, onDone })).rejects.toThrow("without done");
  expect(onConversation).toHaveBeenCalledWith("new", undefined);
  expect(onDone).not.toHaveBeenCalled();
});
