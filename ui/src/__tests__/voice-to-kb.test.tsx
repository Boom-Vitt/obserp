import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { VoiceToKbButton } from "../components/ai/VoiceToKbButton";
import {
  appendTranscriptSegment,
  createSegmentedDictation,
  suggestTitleFromTranscript,
  transcribeDictationClip,
} from "../lib/voiceDictation";
import KbManagePage from "../routes/kb-manage";
import { byTestId, FakeDocument, FakeElement, fire, settle } from "./fakeDom";

class MockMediaRecorder {
  static instances: MockMediaRecorder[] = [];
  static isTypeSupported = vi.fn((t: string) => t.startsWith("audio/webm"));

  state: "inactive" | "recording" = "inactive";
  mimeType: string;
  ondataavailable: ((e: { data: Blob }) => void) | null = null;
  onstop: (() => void) | null = null;
  onerror: ((e: Event) => void) | null = null;

  constructor(_stream: MediaStream, opts?: { mimeType?: string }) {
    this.mimeType = opts?.mimeType ?? "audio/webm";
    MockMediaRecorder.instances.push(this);
  }

  start() {
    this.state = "recording";
  }

  stop() {
    if (this.state === "inactive") return;
    this.state = "inactive";
    const payload = new Uint8Array(2048).fill(7);
    this.ondataavailable?.({ data: new Blob([payload], { type: this.mimeType }) });
    this.onstop?.();
  }
}

function installMockMedia() {
  MockMediaRecorder.instances = [];
  MockMediaRecorder.isTypeSupported = vi.fn((t: string) => t.startsWith("audio/webm"));
  const stopTrack = vi.fn();
  const mockStream = { getTracks: () => [{ stop: stopTrack }] } as unknown as MediaStream;
  Object.defineProperty(globalThis, "MediaRecorder", {
    configurable: true,
    writable: true,
    value: MockMediaRecorder,
  });
  Object.defineProperty(globalThis, "navigator", {
    configurable: true,
    writable: true,
    value: {
      userAgent: "Mozilla/5.0",
      mediaDevices: {
        getUserMedia: vi.fn().mockResolvedValue(mockStream),
      },
      permissions: {
        query: vi.fn().mockResolvedValue({ state: "granted" }),
      },
    },
  });
  return { stopTrack };
}

function setupFakeDom() {
  const doc = new FakeDocument();
  const win = {
    document: doc,
    HTMLIFrameElement: class {},
    location: { origin: "http://127.0.0.1:3000", href: "http://127.0.0.1:3000/kb/manage" },
    addEventListener: () => {},
    removeEventListener: () => {},
    setTimeout,
    clearTimeout,
    setInterval,
    clearInterval,
  };
  doc.defaultView = win;
  Object.defineProperty(globalThis, "IS_REACT_ACT_ENVIRONMENT", { configurable: true, writable: true, value: true });
  Object.defineProperty(globalThis, "window", { configurable: true, writable: true, value: win });
  Object.defineProperty(globalThis, "document", { configurable: true, writable: true, value: doc });
  return doc;
}

async function mount(node: React.ReactElement) {
  const doc = setupFakeDom();
  const container = doc.body.appendChild(doc.createElement("div")) as FakeElement;
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(container as unknown as Element);
  await act(async () => {
    root.render(node);
  });
  await settle();
  return {
    container,
    unmount: async () => {
      await act(async () => root.unmount());
    },
  };
}

describe("voiceDictation helpers", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("appends multiple transcript segments cleanly without duplicate blank lines", () => {
    expect(appendTranscriptSegment("", "ช่วงที่หนึ่ง")).toBe("ช่วงที่หนึ่ง");
    expect(appendTranscriptSegment("ช่วงที่หนึ่ง", "  ช่วงที่สอง  ")).toBe("ช่วงที่หนึ่ง\n\nช่วงที่สอง");
    expect(appendTranscriptSegment("ช่วงที่หนึ่ง\n\n", "ช่วงที่สอง")).toBe("ช่วงที่หนึ่ง\n\nช่วงที่สอง");
    expect(appendTranscriptSegment("ช่วงที่หนึ่ง", "   ")).toBe("ช่วงที่หนึ่ง");
  });

  it("suggests a title from the first transcript only when title is empty", () => {
    expect(suggestTitleFromTranscript("คู่มือเดิม", "ข้อความใหม่")).toBe("คู่มือเดิม");
    expect(suggestTitleFromTranscript("", "ขั้นตอนการเบิกค่าเดินทาง\nรายละเอียดเพิ่มเติม")).toBe(
      "ขั้นตอนการเบิกค่าเดินทาง",
    );
  });

  it("posts raw clip to mode=transcribe and returns transcript metadata", async () => {
    const fetchMock = vi.fn().mockResolvedValue(
      new Response(JSON.stringify({ transcript: "สรุปการประชุม", language: "th", duration_ms: 4200 }), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      }),
    );
    vi.stubGlobal("fetch", fetchMock);

    const res = await transcribeDictationClip(new Blob([new Uint8Array(2048)], { type: "audio/webm;codecs=opus" }));
    expect(res).toEqual({ transcript: "สรุปการประชุม", language: "th", duration_ms: 4200 });
    expect(fetchMock).toHaveBeenCalledTimes(1);
    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(url).toBe("/api/v2/ai/voice/transcribe?mode=transcribe");
    expect((init.headers as Record<string, string>)["Content-Type"]).toBe("audio/webm");
  });
});

describe("createSegmentedDictation multi-segment rollover", () => {
  beforeEach(() => {
    vi.useFakeTimers();
    installMockMedia();
  });

  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  it("rolls over segments automatically before the 60s cap and delivers transcripts in order", async () => {
    const segments: string[] = [];
    const states: string[] = [];
    let call = 0;
    vi.stubGlobal(
      "fetch",
      vi.fn().mockImplementation(() => {
        call += 1;
        const text = call === 1 ? "ช่วงแรกของการบันทึก" : "ช่วงที่สองต่อเนื่อง";
        return Promise.resolve(
          new Response(JSON.stringify({ transcript: text, language: "th", duration_ms: 55000 }), {
            status: 200,
            headers: { "Content-Type": "application/json" },
          }),
        );
      }),
    );

    const ctrl = createSegmentedDictation({
      segmentMs: 55_000,
      onSegment: (r) => segments.push(r.transcript),
      onStateChange: (s) => states.push(s),
    });

    await ctrl.start();
    expect(MockMediaRecorder.instances).toHaveLength(1);

    // Advance past segment rollover (55s) so recorder 1 stops and recorder 2 starts seamlessly.
    await vi.advanceTimersByTimeAsync(55_000);
    expect(MockMediaRecorder.instances).toHaveLength(2);

    // Advance 1s in segment 2 and stop manually.
    await vi.advanceTimersByTimeAsync(1_000);
    await ctrl.stop();

    expect(segments).toEqual(["ช่วงแรกของการบันทึก", "ช่วงที่สองต่อเนื่อง"]);
    expect(states[states.length - 1]).toBe("idle");
  });
});

describe("VoiceToKbButton & KbManagePage integration", () => {
  beforeEach(() => {
    installMockMedia();
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("shows Thai error when backend blocks PHI in transcribe mode", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue(
        new Response(JSON.stringify({ error: "patient_data_blocked" }), {
          status: 422,
          headers: { "Content-Type": "application/json" },
        }),
      ),
    );
    const onTranscript = vi.fn();
    const { container, unmount } = await mount(<VoiceToKbButton onTranscript={onTranscript} minClipMs={0} />);

    const btn = byTestId(container, "voice-to-kb-btn")!;
    await fire(btn, "onClick");
    expect(MockMediaRecorder.instances).toHaveLength(1);

    await fire(byTestId(container, "voice-to-kb-btn")!, "onClick");
    const errEl = byTestId(container, "voice-to-kb-error");
    expect(errEl?.textContent).toContain("ไม่ได้ประมวลผล");
    expect(onTranscript).not.toHaveBeenCalled();

    await unmount();
  });

  it("appends multi-segment voice dictation into KB draft and saves to /api/v2/kb/manage/articles", async () => {
    const savedPayloads: Record<string, unknown>[] = [];
    let voiceCount = 0;

    vi.stubGlobal(
      "fetch",
      vi.fn().mockImplementation((input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        if (url === "/api/v2/kb/manage/context") {
          return Promise.resolve(
            new Response(
              JSON.stringify({
                permissions: ["kb:author"],
                departments: [{ id: "dept-ops", name: "ปฏิบัติการ" }],
                audience: { departments: [], branches: [], roles: ["member"], reviewers: [] },
              }),
              { status: 200, headers: { "Content-Type": "application/json" } },
            ),
          );
        }
        if (url === "/api/v2/kb/manage/articles" && (!init?.method || init.method === "GET")) {
          return Promise.resolve(
            new Response(JSON.stringify({ articles: [] }), {
              status: 200,
              headers: { "Content-Type": "application/json" },
            }),
          );
        }
        if (url === "/api/v2/ai/voice/transcribe?mode=transcribe" && init?.method === "POST") {
          voiceCount += 1;
          const transcript =
            voiceCount === 1
              ? "นโยบายการเบิกค่าเดินทาง"
              : "แนบใบเสร็จรับเงินภายใน 7 วันทำการ";
          return Promise.resolve(
            new Response(JSON.stringify({ transcript, language: "th", duration_ms: 3000 }), {
              status: 200,
              headers: { "Content-Type": "application/json" },
            }),
          );
        }
        if (url === "/api/v2/kb/manage/articles" && init?.method === "POST") {
          const payload = JSON.parse(String(init.body ?? "{}")) as Record<string, unknown>;
          savedPayloads.push(payload);
          return Promise.resolve(
            new Response(JSON.stringify({ id: "art-1", ...payload }), {
              status: 200,
              headers: { "Content-Type": "application/json" },
            }),
          );
        }
        return Promise.resolve(new Response("{}", { status: 404 }));
      }),
    );

    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const { container, unmount } = await mount(
      <QueryClientProvider client={qc}>
        <KbManagePage />
      </QueryClientProvider>,
    );

    const quickBtn = byTestId(container, "kb-new-voice")!;
    expect(quickBtn).not.toBeNull();
    expect(quickBtn.textContent).toContain("อัดเสียงเป็นข้อความ (Voice to KB)");
    await fire(quickBtn, "onClick");

    const origNow = Date.now;
    let fakeNow = 10_000;
    vi.spyOn(Date, "now").mockImplementation(() => fakeNow);
    try {
      // Record segment 1
      await fire(byTestId(container, "voice-to-kb-btn")!, "onClick");
      expect(MockMediaRecorder.instances).toHaveLength(1);
      fakeNow += 2_000;
      await fire(byTestId(container, "voice-to-kb-btn")!, "onClick");

      const titleEl = byTestId(container, "kb-title") as FakeElement & { value?: string };
      const bodyEl = byTestId(container, "kb-body") as FakeElement & { value?: string };
      expect(titleEl.value).toBe("นโยบายการเบิกค่าเดินทาง");
      expect(bodyEl.value).toBe("นโยบายการเบิกค่าเดินทาง");

      // Record segment 2 — should append cleanly as a second paragraph and preserve title
      await fire(byTestId(container, "voice-to-kb-btn")!, "onClick");
      expect(MockMediaRecorder.instances).toHaveLength(2);
      fakeNow += 2_000;
      await fire(byTestId(container, "voice-to-kb-btn")!, "onClick");

      expect((byTestId(container, "kb-body") as FakeElement & { value?: string }).value).toBe(
        "นโยบายการเบิกค่าเดินทาง\n\nแนบใบเสร็จรับเงินภายใน 7 วันทำการ",
      );
      expect((byTestId(container, "kb-title") as FakeElement & { value?: string }).value).toBe(
        "นโยบายการเบิกค่าเดินทาง",
      );
    } finally {
      Date.now = origNow;
    }

    // Save draft into organizational KB
    const form = byTestId(container, "kb-editor")!;
    await fire(form, "onSubmit", { preventDefault: () => {} });
    expect(savedPayloads).toHaveLength(1);
    expect(savedPayloads[0]?.title).toBe("นโยบายการเบิกค่าเดินทาง");
    expect(savedPayloads[0]?.body).toBe("นโยบายการเบิกค่าเดินทาง\n\nแนบใบเสร็จรับเงินภายใน 7 วันทำการ");

    await unmount();
  });

  it("requests native iOS microphone permission before getUserMedia and stays usable when permissions.query says denied", async () => {
    const order: string[] = [];
    let nativeMicStatus: "denied" | "authorized" = "denied";
    const stopTrack = vi.fn();
    const mockStream = { getTracks: () => [{ stop: stopTrack }] } as unknown as MediaStream;
    Object.defineProperty(globalThis, "navigator", {
      configurable: true,
      writable: true,
      value: {
        userAgent: "Mozilla/5.0",
        mediaDevices: {
          getUserMedia: vi.fn(async () => {
            order.push("getUserMedia");
            return mockStream;
          }),
        },
        permissions: {
          query: vi.fn().mockResolvedValue({ state: "denied" }),
        },
      },
    });

    const onTranscript = vi.fn();
    const doc = setupFakeDom();
    const win = doc.defaultView as Record<string, unknown>;
    win.webkit = {
      messageHandlers: {
        obserpNative: {
          postMessage: vi.fn((msg: Record<string, unknown>) => {
            order.push(`native:${String(msg.action)}:${JSON.stringify(msg.types)}:${String(msg.openSettingsIfDenied)}`);
            const reply = win.__obserpNativeReply as ((id: string, payload: unknown) => void) | undefined;
            queueMicrotask(() => reply?.(String(msg.id), { ok: true, microphone: nativeMicStatus, camera: "not_determined" }));
          }),
        },
      },
    };

    const container = doc.body.appendChild(doc.createElement("div")) as FakeElement;
    const { createRoot } = await import("react-dom/client");
    const root = createRoot(container as unknown as Element);
    await act(async () => {
      root.render(<VoiceToKbButton onTranscript={onTranscript} minClipMs={0} />);
    });
    await settle();

    const btn = byTestId(container, "voice-to-kb-btn")!;
    expect(btn).not.toBeNull();
    // Must not be disabled on native mobile when permissions.query returns denied.
    expect(btn.getAttribute("disabled")).toBeNull();

    // First tap: native bridge returns denied -> no getUserMedia, error shown, button still usable.
    await fire(btn, "onClick");
    expect(order).toEqual(['native:requestMediaPermissions:["microphone"]:true']);
    expect(byTestId(container, "voice-to-kb-error")?.textContent).toContain("เปิดไมโครโฟนไม่ได้");
    expect(MockMediaRecorder.instances).toHaveLength(0);

    // Second tap: native bridge returns authorized -> getUserMedia runs and starts recording.
    nativeMicStatus = "authorized";
    await fire(byTestId(container, "voice-to-kb-btn")!, "onClick");
    expect(order).toEqual([
      'native:requestMediaPermissions:["microphone"]:true',
      'native:requestMediaPermissions:["microphone"]:true',
      "getUserMedia",
    ]);
    expect(MockMediaRecorder.instances).toHaveLength(1);

    await act(async () => root.unmount());
  });
});
