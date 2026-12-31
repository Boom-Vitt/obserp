import { act } from "react";
import { afterAll, beforeAll, describe, expect, it, vi } from "vitest";
import { ScanWaitLine } from "../components/ai/OcrWorkbenchPanel";
import { FakeDocument } from "./fakeDom";

// The first scan after an idle release reloads the models (22-34 s): after 10 s the owner gets a Thai line, not silence.
let doc: FakeDocument;
let createRoot: typeof import("react-dom/client").createRoot;
let queue = { place: 0, seated: true, full: false }; // what GET /api/v2/ai/queue reports
let asked: string[] = [];

beforeAll(async () => {
  doc = new FakeDocument();
  const win = Object.assign(new EventTarget() as EventTarget & Record<string, unknown>, { document: doc, HTMLIFrameElement: class {} });
  doc.defaultView = win;
  vi.stubGlobal("window", win);
  vi.stubGlobal("document", doc);
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string) => {
      asked.push(url);
      return new Response(JSON.stringify(queue), { status: 200, headers: { "Content-Type": "application/json" } });
    }),
  );
  ({ createRoot } = await import("react-dom/client"));
});

afterAll(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe("scan wait line", () => {
  it("appears after 10 s of a running scan and clears when the scan ends", async () => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    const container = doc.createElement("div");
    const root = createRoot(container as unknown as Element);
    const show = (scan: number | null) => act(async () => root.render(<ScanWaitLine scan={scan} th />));

    await show(1);
    await act(async () => vi.advanceTimersByTime(9_999));
    expect(container.textContent).toBe("");
    await act(async () => vi.advanceTimersByTime(1));
    expect(container.textContent).toBe("กำลังเตรียมโมเดล อาจใช้เวลาสักครู่");

    await show(null); // result or error arrived
    expect(container.textContent).toBe("");

    await show(2); // the next scan starts its own 10 s again
    await act(async () => vi.advanceTimersByTime(5_000));
    expect(container.textContent).toBe("");
    await act(async () => root.unmount());
  });

  // Codex review: scan B started 6 s into scan A must not show the line at A's 10 s mark.
  it("a scan started while another runs gets its own 10 s", async () => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    const container = doc.createElement("div");
    const root = createRoot(container as unknown as Element);
    const show = (scan: number | null) => act(async () => root.render(<ScanWaitLine scan={scan} th />));
    await show(1);
    await act(async () => vi.advanceTimersByTime(6_000));
    await show(2);
    await act(async () => vi.advanceTimersByTime(5_000));
    expect(container.textContent).toBe("");
    await act(async () => vi.advanceTimersByTime(5_000));
    expect(container.textContent).toBe("กำลังเตรียมโมเดล อาจใช้เวลาสักครู่");
    await act(async () => root.unmount());
  });

  // Review 1 B1: OCR stays plain JSON; while a scan waits for its AI seat, the line reads GET /api/v2/ai/queue at once
  // and about every second: the place, the busy line, nothing once seated, and no poll after the scan.
  it("shows the server's queue place at once, then the busy line, and stops polling when the scan ends", async () => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "setInterval", "clearInterval"] });
    queue = { place: 3, seated: false, full: false };
    asked = [];
    const container = doc.createElement("div");
    const root = createRoot(container as unknown as Element);
    const show = (scan: number | null) => act(async () => root.render(<ScanWaitLine scan={scan} th />));
    await show(1);
    expect(container.textContent).toBe("คิวที่ 3 — กำลังตอบผู้ใช้ก่อนหน้า");
    queue = { place: 0, seated: true, full: false };
    await act(async () => vi.advanceTimersByTime(1_000));
    expect(container.textContent).toBe("");
    queue = { place: 0, seated: false, full: true };
    await act(async () => vi.advanceTimersByTime(1_000));
    expect(container.textContent).toBe("AI กำลังทำงานอื่นอยู่");
    await show(null);
    const polls = asked.length;
    await act(async () => vi.advanceTimersByTime(3_000));
    expect(asked.length).toBe(polls);
    expect(new Set(asked)).toEqual(new Set(["/api/v2/ai/queue"]));
    await act(async () => root.unmount());
  });
});
