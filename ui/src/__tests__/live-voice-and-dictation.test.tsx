import { expect, it, vi } from "vitest";
import { json } from "./mountAiPage";
import { microphone, mountBotUi } from "./botChatFixture";
import AiChat from "../components/ai/AiChat";
import { AuthContext } from "../components/AuthGate";
import { fire, settle } from "./fakeDom";

vi.mock("../components/ai/attachments", async original => ({
  ...(await original<typeof import("../components/ai/attachments")>()),
  prepareAttachment: async (file: File) => ({ kind: "image", name: file.name, dataUrl: "data:image/png;base64,YQ==" }),
}));

it("sends speech once to the usual chat route, preserving typed edits and pending files", async () => {
  const requests: { question: string; attachment_ids?: string[] }[] = [];
  const ui = await mountBotUi(
    <AiChat />,
    (url, init) => {
      if (url.endsWith("/storage/files")) return json({
        id: "a", filename: "keep.txt", content_type: "text/plain", size_bytes: 1, sha256: "a".repeat(64), scan_status: "clean",
      });
      if (url.includes("voice/transcribe")) return json({ transcript: "hello", route: "erp_command" });
      if (url.endsWith("/route")) return json({ route: "kb" });
      if (url.includes("kb/ask")) {
        requests.push(JSON.parse(String(init.body)));
        return json({ answer: "reply", message_id: "answer", conversation_id: "thread", saved: true, citations: [] });
      }
    },
    microphone,
  );
  await ui.change("kb-input", "draft");
  await fire(ui.get("ai-image-input"), "onChange", { target: { files: [new File(["x"], "keep.txt")] } });
  let now = 100;
  vi.spyOn(performance, "now").mockImplementation(() => now);
  expect(ui.get("composer-mic").getAttribute("aria-label")).toContain("ส่ง");
  await ui.click("composer-mic");
  expect(ui.get("kb-input").hasAttribute("disabled")).toBe(false);
  await ui.change("kb-input", "keep these edits");
  now += 900;
  await ui.click("composer-mic");
  expect(ui.fetcher).toHaveBeenCalledWith("/api/v2/ai/voice/transcribe?mode=dictate", expect.objectContaining({ method: "POST" }));
  expect(requests.map(r => r.question)).toEqual(["hello"]);
  expect(requests[0]?.attachment_ids).toBeUndefined();
  expect(ui.get("kb-messages").textContent).toContain("reply");
  expect(ui.find("transcript-card-save")).toBeNull();
  expect((ui.get("kb-input") as unknown as HTMLTextAreaElement).value).toBe("keep these edits");
  expect([...ui.memory].filter(([k]) => k.startsWith("obserp:chat-draft:")).map(([, v]) => v)).toEqual(["keep these edits"]);
  await ui.click("kb-send");
  expect(requests[1]).toMatchObject({ question: "keep these edits", attachment_ids: ["a"] });
});

it("applies typed and spoken corrections to the same receipt, never submitting it or calling the model", async () => {
  let phrase = "แก้ยอดเป็น 135 บาท";
  const ui = await mountBotUi(
    <AuthContext.Provider value={{ status: "authenticated", ready: true, signOut: async () => {}, landing: false, clearLanding: () => {},
      session: { authenticated: true, user_id: "worker", org_id: "demo", session_id: "session",
        permissions: ["kb:ask", "assistant:access", "ocr:access", "leave:access", "expenses:access", "expenses:create"] },
    }}><AiChat /></AuthContext.Provider>,
    url => {
      if (url.endsWith("/storage/files")) return json({
        id: "a", filename: "bill.png", content_type: "image/png", size_bytes: 1, sha256: "a".repeat(64), scan_status: "clean",
      });
      if (url.endsWith("/ocr/scan")) return json({
        id: "scan", mode: "accounting", raw_text: "Synthetic receipt", fields: { vendor: "Shop", date: "2026-01-01", totalSatang: 13000 },
      });
      if (url.endsWith("?mode=dictate")) return json({ transcript: phrase });
    },
    microphone,
  );
  await ui.click("composer-plus");
  await ui.click("composer-action-ocr");
  await fire(ui.get("composer-flow-input"), "onChange", { target: { files: [new File(["x"], "bill.png")] } });
  expect(ui.find("chat-receipt-total")).toBeTruthy();
  const mark = ui.fetcher.mock.calls.length;
  await ui.change("kb-input", "แก้ยอดเป็น 120 บาท");
  await ui.click("kb-send");
  const amount = () => (ui.get("chat-receipt-total") as unknown as HTMLInputElement).defaultValue;
  expect(amount()).toContain("120");
  await ui.change("kb-input", "keep draft");
  let now = 100;
  vi.spyOn(performance, "now").mockImplementation(() => now);
  const speak = async () => {
    await ui.click("composer-mic");
    now += 900;
    await ui.click("composer-mic");
  };
  await speak();
  expect(amount()).toContain("135");
  phrase = "ยืนยันส่ง";
  await speak();
  expect(ui.get("chat-receipt").textContent).toContain("ยังไม่ได้ส่ง");
  expect((ui.get("kb-input") as unknown as HTMLTextAreaElement).value).toBe("keep draft");
  await ui.click("composer-mic");
  await ui.click("composer-plus");
  await ui.click("composer-action-ocr");
  now += 900;
  await ui.click("composer-mic");
  expect(ui.get("kb-voice-note").textContent).toContain("ยังไม่ได้ส่ง");
  expect(ui.fetcher.mock.calls.slice(mark).filter(([url, init]) => init?.method === "POST" && !url.includes("voice/transcribe"))).toEqual([]);
});

it.each([200, 204, 503])("sends live speech directly, keeps typing separate and reads the reply aloud (TTS %s)", async (status) => {
  const speak = vi.fn(),
    play = vi.fn(async () => {});
  const ui = await mountBotUi(
    <AiChat />,
    (url) => {
      if (url.endsWith("?mode=dictate")) return json({ transcript: "first" });
      if (url.endsWith("/route")) return json({ route: "kb" });
      if (url.includes("kb/ask"))
        return json({ answer: "reply", message_id: "answer", conversation_id: "thread", saved: true, citations: [] });
      if (url.endsWith("/voice/speak"))
        return status === 204 ? new Response(null, { status }) : status === 503
          ? json({ error: "tts_model_unavailable" }, 503)
          : new Response("wav", { headers: { "Content-Type": "audio/wav" } });
    },
    () => {
      microphone();
      vi.stubGlobal(
        "Audio",
        class {
          play = play;
          pause() {}
        },
      );
      vi.stubGlobal(
        "SpeechSynthesisUtterance",
        class {
          constructor(public text: string) {}
        },
      );
      Object.assign(window, { speechSynthesis: { speak, cancel: vi.fn(), getVoices: () => [{ lang: 'th-TH', localService: true }] } });
    },
  );
  await ui.click("composer-live-voice");
  await vi.waitFor(() => expect(ui.find("live-record")).toBeTruthy());
  expect(ui.find("live-mode")).toBeNull();
  expect(ui.find("live-transcript")).toBeNull();
  expect(ui.get("live-record").getAttribute("aria-pressed")).toBe("true");
  let now = Date.now();
  vi.spyOn(Date, "now").mockImplementation(() => now);
  now += 900;
  await ui.click("live-record");
  await settle();
  expect(ui.find("live-transcript")).toBeNull();
  expect(ui.fetcher.mock.calls.filter(([url]) => url.includes("kb/ask")).map(([, init]) => JSON.parse(String(init?.body)).question)).toEqual(["first"]);
  expect(ui.get("live-stop-tts")).toBeTruthy();
  expect(ui.get("kb-messages").textContent).toContain("reply");
  expect(ui.fetcher).toHaveBeenCalledWith(
    "/api/v2/ai/voice/speak",
    expect.objectContaining({ method: "POST", body: JSON.stringify({ text: "reply", lang: "th", device_voice: true }) }),
  );
  if (status !== 200) expect(speak).toHaveBeenCalledWith(expect.objectContaining({ lang: "th-TH", text: "reply" }));
  else expect(play).toHaveBeenCalledOnce();
});

it("ends hands-free capture when a voice proposal requires review in chat", async () => {
  const ui = await mountBotUi(<AiChat />, url => {
    if (url.endsWith("?mode=dictate")) return json({ transcript: "เตือนประชุมพรุ่งนี้" });
    if (url.endsWith("/route")) return json({ route: "erp" });
    if (url.endsWith("/conversations")) return json({ item: { id: "e1" } });
    if (url.endsWith("/chat")) return new Response([
      { type: "approval_event", action: "staged", approval: { action_type: "create_reminder" } },
      { type: "token", delta: "review me" },
      { type: "done", saved: true },
    ].map(event => JSON.stringify(event) + "\n").join(""));
  }, microphone);
  await ui.click("composer-live-voice");
  await vi.waitFor(() => expect(ui.get("live-record").getAttribute("aria-pressed")).toBe("true"));
  let now = Date.now();
  vi.spyOn(Date, "now").mockImplementation(() => now);
  now += 1000;
  await ui.click("live-record");
  await settle();
  expect(ui.get("kb-messages").textContent).toContain("review me");
  expect(!!ui.find("live-voice")).toBe(false);
  expect(ui.fetcher.mock.calls.some(([url, init]) => init?.method === "POST" && url.includes("approvals"))).toBe(false);
});

it.each([true, false])("pauses capture during audible replies and resumes when quiet (speaker %s)", async (speaker) => {
  const pause = vi.fn();
  const ui = await mountBotUi(
    <AiChat />,
    (url) => {
      if (url.endsWith("?mode=dictate")) return json({ transcript: "spoken" });
      if (url.endsWith("/route")) return json({ route: "kb" });
      if (url.includes("kb/ask"))
        return json({ answer: "noted", message_id: "one", conversation_id: "thread", saved: true, citations: [] });
      if (url.endsWith("/voice/speak")) return new Response("wav", { headers: { "Content-Type": "audio/wav" } });
    },
    () => {
      microphone();
      vi.stubGlobal("Audio", class {
        async play() {}
        pause = pause;
      });
    },
  );
  await ui.click("composer-live-voice");
  await vi.waitFor(() => expect(ui.get("live-record").getAttribute("aria-pressed")).toBe("true"));
  if (!speaker) await ui.click("live-speaker");
  let now = Date.now();
  vi.spyOn(Date, "now").mockImplementation(() => now);
  now += 1000;
  await ui.click("live-record");
  await settle();
  expect(ui.get("kb-messages").textContent).toContain("noted");
  expect(ui.fetcher.mock.calls.some(([url]) => url.includes("voice/speak"))).toBe(speaker);
  expect(ui.get("live-record").getAttribute("aria-pressed")).toBe(String(!speaker));
  await ui.click("live-end");
  if (speaker) expect(pause).toHaveBeenCalledOnce();
  expect(ui.get("live-record").getAttribute("aria-pressed")).toBe("false");
});
