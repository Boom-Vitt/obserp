import { act, StrictMode } from "react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { createSegmentedDictation } from "../lib/voiceDictation";
import { requestNativeMediaPermissions } from "../lib/platform";
import KbManagePage from "../routes/kb-manage";
import { byTestId, FakeDocument, type FakeElement, fire, settle } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

vi.mock("../lib/platform", async original => ({
  ...await original<typeof import("../lib/platform")>(),
  requestNativeMediaPermissions: vi.fn(),
  isNativeMobileShell: () => false,
}));

const permission = vi.mocked(requestNativeMediaPermissions);
const button = "voice-to-kb-btn";
const cancel = "voice-to-kb-cancel";
const status = "voice-to-kb-status";
const error = "voice-to-kb-error";
const tick = (ms: number) => act(async () => { await vi.advanceTimersByTimeAsync(ms); });

function pending<T>() {
  let resolve!: (value: T) => void;
  let reject!: (reason: Error) => void;
  const promise = new Promise<T>((yes, no) => { resolve = yes; reject = no; });
  return { promise, resolve, reject };
}

class Recorder {
  static all: Recorder[] = [];
  static isTypeSupported = () => true;
  state = "inactive";
  delayStop = false;
  onstop?: () => void;
  ondataavailable?: (event: { data: Blob }) => void;
  start() {
    Recorder.all.push(this);
    this.state = "recording";
  }
  stop() {
    this.state = "inactive";
    if (!this.delayStop) this.finish();
  }
  finish() {
    this.ondataavailable?.({ data: new Blob([new Uint8Array(2048)]) });
    this.onstop?.();
  }
}

function props(el: FakeElement) {
  const key = Object.keys(el).find(k => k.startsWith("__reactProps$"))!;
  return (el as unknown as Record<string, {
    value: string;
    onClick: () => void;
    onSubmit: (e: { preventDefault(): void }) => void;
  }>)[key];
}

beforeEach(() => {
  vi.useFakeTimers();
  permission.mockReset().mockResolvedValue(null);
  Recorder.all = [];
  vi.stubGlobal("MediaRecorder", Recorder);
});
afterEach(() => { vi.useRealTimers(); });

async function mount(en = false, author = true) {
  const stop = vi.fn();
  const getMedia = vi.fn(async () => ({ getTracks: () => [{ stop }] }));
  const upload = vi.fn(async (_init: RequestInit) => json({ transcript: "first" }));
  const save = vi.fn(async () => json({ id: "saved" }));
  const create = FakeDocument.prototype.createElement;
  vi.spyOn(FakeDocument.prototype, "createElement").mockImplementation(function (this: FakeDocument, tag) {
    const el = create.call(this, tag);
    // The fake form needs the same query and click that the editor uses for quick record.
    if (tag === "form") Object.assign(el, {
      querySelector: (selector: string) => {
        const target = selector.includes(button) && byTestId(el, button);
        return target && Object.assign(target, { click: props(target).onClick, disabled: target.hasAttribute("disabled") });
      },
    });
    return el;
  });
  const ui = await mountAiPage(<StrictMode><KbManagePage /></StrictMode>, (url, init) => {
    if (url.endsWith("/context")) return json({ permissions: [author ? "kb:author" : "kb:publish"] });
    if (url.endsWith("/articles")) return init?.method === "POST" ? save() : json({ articles: [] });
    if (url === "/api/v2/ai/voice/transcribe?mode=transcribe" && init?.method === "POST") return upload(init);
    throw new Error("Unexpected request " + url);
  }, () => {
    if (en) localStorage.setItem("obserp:locale", "en");
    Object.assign(navigator, {
      mediaDevices: { getUserMedia: getMedia },
      permissions: { query: vi.fn(async () => ({ state: "granted" })) },
    });
  });
  const type = (id: string, value: string) => fire(ui.get(id), "onChange", { target: { value } });
  const value = (id: string) => props(ui.get(id)).value;
  return { ...ui, getMedia, stop, upload, save, type, value };
}

it("warns before Thai quick record, then shows elapsed time and distinguishes stop from discard", async () => {
  const ui = await mount();
  expect(ui.get("kb-new-voice").textContent).toContain("เริ่มอัดทันที");
  expect(permission).not.toHaveBeenCalled();
  await ui.click("kb-new-voice");
  expect(ui.getMedia).toHaveBeenCalledTimes(1);
  await tick(2000);
  expect(ui.get(button).textContent).toContain("หยุดและถอดเสียง");
  expect(ui.get(button).getAttribute("aria-pressed")).toBe("true");
  expect(ui.get(status).getAttribute("role")).toBe("status");
  expect(ui.get(status).textContent).toContain("กำลังอัดเสียง");
  expect(ui.get("voice-to-kb-panel").textContent).toContain("2 วินาที");
  expect(ui.get("voice-to-kb-panel").textContent).toContain("55 วินาที");
  expect(ui.get(cancel).getAttribute("type")).toBe("button");
  expect(ui.get(cancel).textContent).toContain("ยกเลิก");
  await ui.click(cancel);
  expect(ui.stop).toHaveBeenCalledOnce();
  expect(ui.upload).not.toHaveBeenCalled();
  expect(ui.save).not.toHaveBeenCalled();
  expect(ui.get(status).textContent).toContain("ยกเลิกแล้ว");
  expect(document.activeElement).toBe(ui.get(button));
});

it("warns in English and keeps ordinary draft open silent", async () => {
  const ui = await mount(true);
  expect(ui.get("kb-new-voice").textContent).toMatch(/record.*now/i);
  await ui.click("kb-new");
  expect(permission).not.toHaveBeenCalled();
  expect(ui.getMedia).not.toHaveBeenCalled();
  expect(ui.get("voice-to-kb-panel").textContent).toContain("55 seconds");
  await ui.click(button);
  expect(ui.get(button).textContent).toContain("Stop and transcribe");
  expect(ui.get(cancel).textContent).toContain("Cancel");
  expect(ui.get("voice-to-kb-panel").textContent).toContain("editable");
});

it("does not expose voice creation to a publisher without author permission", async () => {
  const ui = await mount(false, false);
  expect(ui.find("kb-new-voice")).toBeNull();
  expect(ui.find(button)).toBeNull();
  expect(permission).not.toHaveBeenCalled();
});

it("locks immediately on repeated start and ignores permission granted after cancel and retry", async () => {
  const ui = await mount(true);
  const wait = pending<null>();
  permission.mockReturnValueOnce(wait.promise);
  await ui.click("kb-new");
  const start = props(ui.get(button)).onClick;
  await act(async () => { start(); start(); });
  expect(permission).toHaveBeenCalledTimes(1);
  expect(permission).toHaveBeenCalledWith(["microphone"], { openSettingsIfDenied: true });
  expect(ui.get(button).hasAttribute("disabled")).toBe(true);
  expect(ui.get(status).textContent).toMatch(/microphone/i);
  await ui.click(cancel);
  await ui.click(button);
  await act(async () => wait.resolve(null));
  expect(ui.getMedia).toHaveBeenCalledOnce();
  expect(Recorder.all).toHaveLength(1);
  expect(ui.get(button).getAttribute("aria-pressed")).toBe("true");
});

it("releases a late stream after closing the editor without recording", async () => {
  const ui = await mount();
  const wait = pending<Awaited<ReturnType<typeof ui.getMedia>>>();
  ui.getMedia.mockReturnValueOnce(wait.promise);
  await ui.click("kb-new-voice");
  await ui.click(elements(ui.get("kb-editor")).find(el => el.textContent === "ยกเลิก")!);
  await act(async () => wait.resolve({ getTracks: () => [{ stop: ui.stop }] }));
  expect(ui.stop).toHaveBeenCalledOnce();
  expect(Recorder.all).toHaveLength(0);
  expect(ui.upload).not.toHaveBeenCalled();
});

it("stops only the old stream if it opens after cancel and retry", async () => {
  const ui = await mount();
  const wait = pending<Awaited<ReturnType<typeof ui.getMedia>>>();
  const stopOld = vi.fn();
  ui.getMedia.mockReturnValueOnce(wait.promise);
  await ui.click("kb-new-voice");
  await ui.click(cancel);
  await ui.click(button);
  await act(async () => wait.resolve({ getTracks: () => [{ stop: stopOld }] }));
  expect(stopOld).toHaveBeenCalledOnce();
  expect(ui.stop).not.toHaveBeenCalled();
  expect(Recorder.all).toHaveLength(1);
  expect(ui.get(button).getAttribute("aria-pressed")).toBe("true");
});

it("releases the stream after recorder startup fails, then permits retry", async () => {
  const ui = await mount();
  vi.spyOn(Recorder.prototype, "start").mockImplementationOnce(() => { throw new Error("failed"); });
  await ui.click("kb-new-voice");
  expect(ui.stop).toHaveBeenCalledOnce();
  expect(ui.get(error).textContent).toContain("เปิดไมโครโฟนไม่ได้");
  await ui.click(button);
  expect(ui.find(error)).toBeNull();
  expect(Recorder.all).toHaveLength(1);
});

it("a canceled controller ignores a late microphone rejection", async () => {
  const wait = pending<never>();
  const onError = vi.fn();
  const getUserMedia = vi.fn(() => wait.promise);
  vi.stubGlobal("navigator", { mediaDevices: { getUserMedia } });
  const ctrl = createSegmentedDictation({ onSegment: vi.fn(), onError });
  const started = ctrl.start();
  await Promise.resolve();
  expect(getUserMedia).toHaveBeenCalledOnce();
  ctrl.cancel();
  wait.reject(new Error("denied"));
  expect(await started).toBe(false);
  expect(onError).not.toHaveBeenCalled();
});

it("keeps typed and completed paragraphs editable while canceling a rolling upload and its queue", async () => {
  const ui = await mount();
  const wait = pending<Response>();
  ui.upload.mockResolvedValueOnce(json({ transcript: "เพิ่มแล้ว" })).mockReturnValueOnce(wait.promise);
  await ui.click("kb-new-voice");
  await ui.type("kb-title", "หัวข้อ");
  await ui.type("kb-body", "พิมพ์ไว้");
  await tick(165000);
  expect(Recorder.all).toHaveLength(4);
  expect(ui.upload).toHaveBeenCalledTimes(2);
  expect(ui.value("kb-body")).toBe("พิมพ์ไว้\n\nเพิ่มแล้ว");
  await ui.click(cancel);
  expect(ui.stop).toHaveBeenCalledOnce();
  expect(ui.upload.mock.calls[1][0].signal?.aborted).toBe(true);
  expect(ui.get(status).textContent).toContain("แก้ไขได้");
  await ui.type("kb-body", ui.value("kb-body") + " แก้ไข");
  await ui.click(button);
  await act(async () => wait.resolve(json({ transcript: "late" })));
  expect(ui.upload).toHaveBeenCalledTimes(2);
  expect(ui.value("kb-body")).toBe("พิมพ์ไว้\n\nเพิ่มแล้ว แก้ไข");
  expect(ui.value("kb-title")).toBe("หัวข้อ");
  expect(ui.get(button).getAttribute("aria-pressed")).toBe("true");
});

it("allows cancel during final transcription, ignores late errors, and retries", async () => {
  const ui = await mount(true);
  const wait = pending<Response>();
  ui.upload.mockReturnValueOnce(wait.promise);
  await ui.click("kb-new-voice");
  await tick(1000);
  await ui.click(button);
  expect(ui.stop).toHaveBeenCalledOnce();
  expect(ui.get(status).textContent).toMatch(/transcribing/i);
  await ui.click(cancel);
  expect(ui.upload.mock.calls[0][0].signal?.aborted).toBe(true);
  await ui.click(button);
  await act(async () => wait.resolve(json({ error: "asr_unavailable" }, 503)));
  await tick(1000);
  expect(ui.find(error)).toBeNull();
  await ui.click(button);
  expect(ui.value("kb-body")).toBe("first");
});

it("aborts a pending result on editor unmount and leaves the next draft untouched", async () => {
  const ui = await mount();
  const wait = pending<Response>();
  ui.upload.mockReturnValueOnce(wait.promise);
  await ui.click("kb-new-voice");
  await tick(1000);
  await ui.click(button);
  await ui.click(elements(ui.get("kb-editor")).find(el => el.textContent === "ยกเลิก")!);
  expect(ui.upload.mock.calls[0][0].signal?.aborted).toBe(true);
  await ui.click("kb-new");
  await act(async () => wait.resolve(json({ transcript: "late" })));
  expect(ui.value("kb-body")).toBe("");
  expect(ui.value("kb-title")).toBe("");
  expect(permission).toHaveBeenCalledOnce();
});

it("stays cancelable if a previous upload completes before the final recorder stop event", async () => {
  const ui = await mount();
  const wait = pending<Response>();
  ui.upload.mockReturnValueOnce(wait.promise);
  await ui.click("kb-new-voice");
  await tick(56000);
  Recorder.all[1].delayStop = true;
  await ui.click(button);
  await act(async () => wait.resolve(json({ transcript: "early" })));
  expect(ui.value("kb-body")).toBe("early");
  expect(ui.get(button).hasAttribute("disabled")).toBe(true);
  await ui.click(cancel);
  await ui.click(button);
  await act(async () => Recorder.all[1].finish());
  expect(ui.upload).toHaveBeenCalledTimes(1);
  expect(ui.value("kb-body")).toBe("early");
});

it("releases the microphone if a rolling upload makes the voice action unavailable", async () => {
  const ui = await mount();
  ui.upload.mockResolvedValueOnce(json({}, 404));
  await ui.click("kb-new-voice");
  await tick(55000);
  expect(ui.get(button).hasAttribute("disabled")).toBe(false);
  expect(ui.get(error).textContent).toBeTruthy();
  expect(ui.stop).toHaveBeenCalledOnce();
  expect(Recorder.all[1].state).toBe("inactive");
});

it.each([true, false])("preserves the draft and allows retry when the mobile relay is offline (English %s)", async english => {
  const ui = await mount(english);
  ui.upload.mockResolvedValueOnce(json({ error: "ai_server_unreachable" }, 503));
  await ui.click("kb-new-voice");
  await ui.type("kb-body", "draft");
  await tick(1000);
  await ui.click(button);
  expect(ui.get(error).textContent).toContain(english ? "retry" : "ลองใหม่");
  expect(ui.value("kb-body")).toBe("draft");
  expect(ui.get(button).hasAttribute("disabled")).toBe(false);
  await ui.click(button);
  await tick(1000);
  await ui.click(button);
  expect(ui.value("kb-body")).toMatch(/draft.*first/s);
});

it("keeps cancellation accessible during a save and blocks idle starts until it settles", async () => {
  const ui = await mount();
  const wait = pending<Response>();
  ui.save.mockReturnValueOnce(wait.promise);
  await ui.click("kb-new-voice");
  await ui.type("kb-title", "typed");
  await ui.type("kb-body", "original");
  await act(async () => { props(ui.get("kb-editor")).onSubmit({ preventDefault() {} }); });
  expect(ui.save).toHaveBeenCalledOnce();
  expect(ui.get(button).hasAttribute("disabled")).toBe(true);
  await ui.click(cancel);
  expect(ui.stop).toHaveBeenCalledOnce();
  expect(ui.get(button).hasAttribute("disabled")).toBe(true);
  expect(ui.upload).not.toHaveBeenCalled();
  await act(async () => wait.resolve(json({}, 500)));
  await settle();
  expect(ui.get(button).hasAttribute("disabled")).toBe(false);
  expect(ui.value("kb-body")).toBe("original");
});

it("keeps short clips local, reports blank results without writing, and lets the author retry", async () => {
  const ui = await mount();
  ui.upload.mockResolvedValueOnce(json({ transcript: "  " }));
  await ui.click("kb-new-voice");
  await tick(299);
  await ui.click(button);
  expect(ui.upload).not.toHaveBeenCalled();
  expect(ui.get(error).textContent).toContain("สั้นเกินไป");
  await ui.click(button);
  await tick(300);
  await ui.click(button);
  expect(ui.value("kb-body")).toBe("");
  expect(ui.get(status).textContent).toContain("ไม่มีข้อความ");
  await ui.click(button);
  await tick(1000);
  await ui.click(button);
  expect(ui.value("kb-body")).toBe("first");
});

it("reports silent input in English without appending text or exposing service details", async () => {
  const ui = await mount(true);
  ui.upload.mockResolvedValueOnce(json({ error: "no_speech" }, 422));
  await ui.click("kb-new-voice");
  await tick(1000);
  await ui.click(button);
  expect(ui.get(error).textContent).toMatch(/no speech/i);
  expect(ui.value("kb-body")).toBe("");
  expect(ui.get(button).hasAttribute("disabled")).toBe(false);
});
