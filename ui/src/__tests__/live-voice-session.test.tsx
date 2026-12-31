import { onlineManager, type QueryClient } from "@tanstack/react-query";
import { act } from "react";
import { afterEach, expect, it, vi } from "vitest";
import LiveVoiceOverlay from "../components/ai/LiveVoiceOverlay";
import { resetChatStreamStore, startChatRun } from "../components/ai/chatStreamStore";
import { DICTATION_SEGMENT_MS } from "../lib/voiceDictation";
import { settle } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

function pending<T>() {
  let resolve!: (result: T) => void;
  const promise = new Promise<T>(done => { resolve = done; });
  return { promise, resolve };
}

const tx = (th: string) => th;
const tick = async (ms: number) => act(async () => { await vi.advanceTimersByTimeAsync(ms); });

async function live(setup?: (mic: ReturnType<typeof vi.fn>) => void) {
  vi.useFakeTimers({ toFake: ["Date", "setTimeout", "clearTimeout"] });
  const stop = vi.fn();
  const getUserMedia = vi.fn(async () => ({ getTracks: () => [{ stop }] }));
  const clips: Recorder[] = [];
  class Recorder {
    static isTypeSupported() { return true; }
    state = "inactive";
    ondataavailable = (_: { data: Blob }) => {};
    onstop = () => {};
    delayed = false;
    start() {
      clips.push(this);
      this.state = "recording";
      this.ondataavailable({ data: new Blob([String(clips.length).repeat(2048)]) });
    }
    stop() {
      this.state = "inactive";
      if (!this.delayed) this.onstop();
    }
  }
  let queryClient!: QueryClient;
  const send = vi.fn((question: string, voice: boolean) => startChatRun({
    queryClient, question, voice, canErp: false, admin: false, locale: "th", tx,
    mode: "kb", baseMessages: [], kbConversationId: "c", erpConversationId: null,
    turnOrder: "", image: null, pdf: null, aiNeedsMac: false,
  }));
  const upload = vi.fn(async (init?: RequestInit) => {
    const n = (await (init?.body as Blob).text())[0];
    return json({ transcript: "คำที่ " + n });
  });
  const reply = vi.fn(async () => json({ answer: "คำตอบเดิม", conversation_id: "c", saved: true }));
  const ui = await mountAiPage(<LiveVoiceOverlay tx={tx} onClose={vi.fn()} onSend={send} />,
    (url, init) => url.endsWith("?mode=dictate") ? upload(init) : url.includes("/kb/ask") ? reply() : json({}),
    client => {
      queryClient = client;
      vi.stubGlobal("MediaRecorder", Recorder);
      setup?.(getUserMedia);
      Object.assign(navigator, { mediaDevices: { getUserMedia } });
    });
  await ui.click("live-speaker");
  const status = () => elements(ui.get("live-voice")).find(el => el.getAttribute("role") === "status")?.textContent;
  return { ...ui, status, getUserMedia, clips, stop, send, upload, reply, Recorder };
}

afterEach(async () => {
  await act(async () => {
    onlineManager.setOnline(true);
    resetChatStreamStore();
  });
  vi.useRealTimers();
});

it("can cancel immediately while opening the mic, retry, and stop a short tap without a request", async () => {
  const late = pending<{ getTracks: () => { stop: () => void }[] }>();
  const stopOld = vi.fn();
  const ui = await live(mic => mic.mockReturnValueOnce(late.promise));
  expect(ui.status()).toContain("กำลังเปิดไมโครโฟน");
  await ui.click("live-end");
  await ui.click("live-record");
  await act(async () => late.resolve({ getTracks: () => [{ stop: stopOld }] }));
  expect(stopOld).toHaveBeenCalledOnce();
  expect(ui.status()).toContain("กำลังฟัง");
  await ui.click("live-record");
  expect(ui.status()).toContain("สั้นเกินไป");
  expect(ui.upload).not.toHaveBeenCalled();
  expect(ui.stop).toHaveBeenCalledOnce();
  expect(ui.send).not.toHaveBeenCalled();
});

it("shows the current listening and transcription status over the previous answer in hands-free mode", async () => {
  const ui = await live();
  expect(ui.status()).toContain("กำลังฟัง");
  await tick(800);
  await ui.click("live-record");
  expect(ui.reply).toHaveBeenCalledOnce();
  expect(ui.status()).toContain("กำลังฟัง");
  const wait = pending<Response>();
  ui.upload.mockReturnValueOnce(wait.promise);
  await tick(800);
  await ui.click("live-record");
  expect(ui.status()).toContain("กำลังถอดเสียง");
  expect(ui.get("live-record").hasAttribute("disabled")).toBe(true);
  await ui.click("live-end");
  await act(async () => wait.resolve(json({ transcript: "ส่งต่องาน" })));
  expect(ui.send).toHaveBeenCalledOnce();
  expect(ui.getUserMedia).toHaveBeenCalledTimes(2);
});

it.each(["pagehide", "offline", "cancel"])("drops delayed speech after %s without a second text composer", async action => {
  const ui = await live();
  const wait = pending<Response>();
  ui.upload.mockReturnValueOnce(wait.promise);
  await tick(800);
  await ui.click("live-record");
  if (action === "cancel") await ui.click("live-end");
  if (action === "pagehide") await act(async () => { ui.win.dispatchEvent(new Event("pagehide")); });
  if (action === "offline") await act(async () => { onlineManager.setOnline(false); onlineManager.setOnline(true); });
  const signal = ui.upload.mock.calls[0][0]?.signal;
  await act(async () => wait.resolve(json({ transcript: "ส่งต่องาน" })));
  expect(signal?.aborted).toBe(true);
  expect(ui.send).not.toHaveBeenCalled();
  expect(ui.find("live-transcript")).toBeFalsy();
  await ui.click("live-record");
  await tick(800);
  await ui.click("live-record");
  expect(ui.send.mock.calls).toEqual([["คำที่ 2", true]]);
});

it("does not resume hands-free recording when a previous page receives its reply", async () => {
  const ui = await live();
  const wait = pending<Response>();
  ui.reply.mockReturnValueOnce(wait.promise);
  expect(ui.status()).toContain("กำลังฟัง");
  await tick(800);
  await ui.click("live-record");
  await act(async () => { ui.win.dispatchEvent(new Event("pagehide")); });
  await act(async () => wait.resolve(json({ answer: "คำตอบช้า", conversation_id: "c", saved: true })));
  await settle();
  expect(ui.getUserMedia).toHaveBeenCalledOnce();
  expect(ui.send).toHaveBeenCalledOnce();
});

it("ends one hands-free turn only after sustained silence, including a delayed response", async () => {
  let frame: FrameRequestCallback | undefined;
  let volume = 0;
  const ui = await live(() => {
    vi.stubGlobal("requestAnimationFrame", (next: FrameRequestCallback) => { frame = next; return 1; });
    vi.stubGlobal("cancelAnimationFrame", () => { frame = undefined; });
    Object.assign(window, { AudioContext: class {
    async resume() {}
    async close() {}
    createAnalyser() {
      return { frequencyBinCount: 32, getByteFrequencyData: (samples: Uint8Array) => samples.fill(volume) };
    }
    createMediaStreamSource() { return { connect() {}, disconnect() {} }; }
    } });
  });
  const sample = async (elapsed: number, level: number) => {
    await tick(elapsed);
    volume = level;
    await act(async () => { frame?.(Date.now()); });
  };
  const wait = pending<Response>();
  ui.reply.mockReturnValueOnce(wait.promise);
  expect(ui.status()).toContain("กำลังฟัง");
  await sample(1400, 0);
  await sample(300, 100);
  await sample(360, 0);
  await sample(200, 110);
  expect(ui.upload).not.toHaveBeenCalled();
  await sample(560, 0);
  await settle();
  expect(ui.upload).toHaveBeenCalledOnce();
  expect(ui.status()).toContain("กำลังตอบ");
  await ui.click("live-end");
  await act(async () => wait.resolve(json({ answer: "คำตอบช้า", conversation_id: "c", saved: true })));
  await settle();
  expect(ui.getUserMedia).toHaveBeenCalledOnce();
  expect(ui.send.mock.calls).toEqual([["คำที่ 1", true]]);
});

it("does not play a delayed audio fallback after leaving the page", async () => {
  const decoding = pending<void>();
  const decode = vi.fn(async () => {
    await decoding.promise;
    throw new Error("unsupported format");
  });
  const ui = await live(() => Object.assign(window, { AudioContext: class {
    async resume() {}
    async close() {}
    decodeAudioData = decode;
  } }));
  const play = vi.fn();
  vi.stubGlobal("Audio", class { play = play; pause() {} });
  await ui.click("live-speaker");
  await tick(800);
  await ui.click("live-record");
  expect(decode).toHaveBeenCalledOnce();
  await act(async () => { ui.win.dispatchEvent(new Event("pagehide")); });
  await act(async () => decoding.resolve(undefined));
  expect(play).not.toHaveBeenCalled();
});

it("stays quiet after End while the last hands-free reply is pending", async () => {
  const ui = await live();
  const wait = pending<Response>();
  ui.reply.mockReturnValueOnce(wait.promise);
  await ui.click("live-speaker");
  expect(ui.status()).toContain("กำลังฟัง");
  await tick(800);
  await ui.click("live-record");
  await ui.click("live-end");
  await act(async () => wait.resolve(json({ answer: "คำตอบช้า", conversation_id: "c", saved: true })));
  expect(ui.getUserMedia).toHaveBeenCalledOnce();
  expect(ui.fetcher.mock.calls.some(([url]) => url.endsWith("/voice/speak"))).toBe(false);
});

it("joins delayed recorder stop events in spoken order and sends once", async () => {
  const ui = await live();
  ui.clips[0].delayed = true;
  await tick(DICTATION_SEGMENT_MS + 800);
  await ui.click("live-record");
  expect(ui.send).not.toHaveBeenCalled();
  await act(async () => ui.clips[0].onstop());
  await settle();
  expect(ui.send.mock.calls).toEqual([["คำที่ 1\n\nคำที่ 2", true]]);
  expect(ui.reply).toHaveBeenCalledOnce();
});

it.each(["empty", "short", "interrupted"])("never sends the first half of a command if the next segment is %s", async kind => {
  const ui = await live();
  await tick(DICTATION_SEGMENT_MS);
  expect(ui.upload).toHaveBeenCalledOnce();
  if (kind === "interrupted") ui.upload.mockRejectedValueOnce(new DOMException("lost connection", "AbortError"));
  else ui.upload.mockResolvedValueOnce(json({ transcript: " " }));
  await tick(kind === "short" ? 50 : 800);
  await ui.click("live-record");
  expect(ui.send).not.toHaveBeenCalled();
  expect(ui.status()).toMatch(/ไม่ได้ยิน|สั้นเกินไป|ถอดเสียงไม่สำเร็จ/);
});

it("stops hands-free if the device disconnects without a user stop", async () => {
  const ui = await live();
  expect(ui.status()).toContain("กำลังฟัง");
  await tick(800);
  await act(async () => ui.clips[0].stop());
  expect(ui.stop).toHaveBeenCalledOnce();
  expect(ui.status()).toContain("เปิดไมโครโฟนไม่ได้");
  expect(ui.send).not.toHaveBeenCalled();
  expect(ui.upload).not.toHaveBeenCalled();
});

it("releases the microphone when the next recorder fails to start and allows retry", async () => {
  const ui = await live();
  vi.spyOn(ui.Recorder.prototype, "start").mockImplementationOnce(() => { throw new Error("device unavailable"); });
  await tick(DICTATION_SEGMENT_MS);
  expect(ui.stop).toHaveBeenCalledOnce();
  expect(ui.status()).toContain("เปิดไมโครโฟนไม่ได้");
  expect(ui.send).not.toHaveBeenCalled();
  await ui.click("live-record");
  expect(ui.status()).toContain("กำลังฟัง");
  await ui.click("live-end");
});
