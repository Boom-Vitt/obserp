import { act, useState } from "react";
import { expect, it, vi } from "vitest";
import ObjectIdentifyPanel from "../components/ai/ObjectIdentifyPanel";
import * as attachments from "../components/ai/attachments";
import { KernelRefusal } from "../components/ai/streamClient";
import { type FakeElement, fire, settle } from "./fakeDom";
import { json, mountAiPage } from "./mountAiPage";

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (error: Error) => void;
  const promise = new Promise<T>((done, fail) => { resolve = done; reject = fail; });
  return { promise, resolve, reject };
}

const image = (name: string) => ({ kind: "image" as const, name, dataUrl: "fixture-" + name });
const result = {
  summary: "Two cartons", summary_th: "กล่องสองใบ", scene_type: "warehouse",
  objects: [{ label: "Carton", count: 2, confidence: 0.91, category: "packaging", notes: "Blue" }],
  elapsed_ms: 100, model: "fixture",
};
const invalid = () => json({ error: "vision_invalid_response", message: "raw-output" }, 502);

function Tabs() {
  const [open, setOpen] = useState(true);
  return <>
    <button data-testid="toggle" onClick={() => setOpen(!open)}>Toggle</button>
    {open && <ObjectIdentifyPanel />}
  </>;
}

async function mount(locale = "en", author = false) {
  const prepare = vi.spyOn(attachments, "prepareAttachment").mockImplementation(async file => image(file.name));
  const identify = vi.fn((_body: unknown): Response | Promise<Response> => json(result));
  const writes = vi.fn();
  const copy = vi.fn();
  const ui = await mountAiPage(<Tabs />, (url, init) => {
    if (url.endsWith("/status")) return json({ vision_models: ["fixture"] });
    if (url.endsWith("/context")) return json({ permissions: author ? ["kb:author"] : [] });
    if (url.endsWith("/vision/identify")) return identify(JSON.parse(String(init?.body)));
    if (init?.method === "POST") writes(url);
    return json({});
  }, () => {
    localStorage.setItem("obserp:locale", locale);
    Object.assign(navigator, { clipboard: { writeText: copy } });
  });
  const choose = (name: string) => fire(ui.get("vision-file-input"), "onChange", { target: { files: [new File([], name)] } });
  function noOutput() {
    for (const id of ["summary-text", "scene-badge", "count-badge", "empty-objects", "objects-table", "copy-btn", "save-note-btn", "save-kb-btn"]) {
      expect(Boolean(ui.find("vision-" + id)), id).toBe(false);
    }
    expect(writes).not.toHaveBeenCalled();
    expect(copy).not.toHaveBeenCalled();
  }
  return { ...ui, choose, prepare, identify, noOutput, writes, copy };
}

it.each([
  ["th", "เลือกภาพ", "ถ่ายภาพได้หากอุปกรณ์รองรับ"],
  ["en", "Choose image", "You can take a photo if your device supports it."],
])("opens the image picker and treats cancellation as a no-op in %s", async (locale, label, hint) => {
  const { get, container, click, fetcher, prepare, identify } = await mount(locale);
  const button = get("vision-camera-btn");
  expect(button.tagName).toBe("BUTTON");
  expect(button.textContent).toBe(label);
  expect(button.getAttribute("aria-label") ?? button.textContent).toBe(label);
  expect(container.textContent).toContain(hint);
  expect(container.textContent).toContain(locale === "th" ? "ภาพต้นฉบับไปยัง Mac ขององค์กร" : "original image to your organisation's Mac");
  expect(container.textContent).not.toMatch(/ประมวลผลในเครื่องนี้ทั้งหมด|completely on this device/);
  const input = button.nextSibling as FakeElement & { type: string };
  expect(input.tagName).toBe("INPUT");
  expect(input.type).toBe("file");
  expect(input.getAttribute("accept")).toBe("image/*");
  expect(input.getAttribute("capture")).toBe("environment");
  const open = vi.fn();
  Object.assign(input, { click: open });
  fetcher.mockClear();
  await click(button);
  expect(open).toHaveBeenCalledTimes(1);
  await fire(input, "onChange", { target: { files: [] } });
  expect(prepare).not.toHaveBeenCalled();
  expect(fetcher).not.toHaveBeenCalled();

  const pending = deferred<Response>();
  identify.mockReturnValueOnce(pending.promise);
  await fire(input, "onChange", { target: { files: [new File([], "fixture.jpg")] } });
  expect(button.hasAttribute("disabled")).toBe(true);
  await act(async () => pending.resolve(json(result)));
  await settle();
  expect(button.hasAttribute("disabled")).toBe(false);
});

it.each(["th", "en"])("distinguishes waiting, formatting failure, retry and zero detections in %s", async locale => {
  const th = locale === "th";
  const { get, find, choose, identify, noOutput, click, container } = await mount(locale);
  const pending = deferred<Response>();
  identify.mockReturnValueOnce(pending.promise).mockReturnValueOnce(json({ ...result, objects: [], summary: "", summary_th: "" }));
  await choose("one.png");
  expect(get("vision-result-view").textContent).toContain(th ? "กำลังประมวลผลภาพ" : "Processing image");
  noOutput();
  await act(async () => pending.resolve(invalid()));
  await settle();
  expect(get("vision-error").textContent).toContain(th ? "ไม่สามารถจัดรูปแบบ" : "Could not structure");
  expect(container.textContent).not.toMatch(/ผลลัพธ์จะแสดง|will appear here|Processing image|กำลังประมวลผลภาพ|Identifying objects|กำลังวิเคราะห์วัตถุ|raw-output/);
  expect(get("vision-result-view").textContent).toContain(th ? "เลือกภาพอื่น" : "choose another image");
  noOutput();
  await fire(get("vision-focus-input"), "onChange", { target: { value: "  boxes  " } });
  await click("vision-reanalyze-btn");
  expect(identify).toHaveBeenLastCalledWith({ filename: "one.png", image_base64: "fixture-one.png", prompt: "boxes", model: "fixture" });
  expect(find("vision-error")?.textContent).toBeUndefined();
  expect(get("vision-count-badge").textContent).toContain(th ? "รวม 0 ชิ้น" : "0 total");
  expect(get("vision-empty-objects").textContent).toContain(th ? "ไม่พบวัตถุ" : "No distinct objects");
  expect(find("vision-objects-table")).toBeNull();
  expect(find("vision-summary-text")).toBeNull();
});

it.each(["th", "en"])("explains temporary output and action scope beside a populated result in %s", async locale => {
  const th = locale === "th";
  const { choose, find, get, click, copy, writes, identify } = await mount(locale, th);
  await choose("two.jpg");
  expect(get("vision-summary-text").textContent).toBe(th ? "กล่องสองใบ" : "Two cartons");
  expect(get("vision-count-badge").textContent).toContain(th ? "รวม 2 ชิ้น" : "2 total");
  expect(get("vision-objects-table").textContent).toContain("Cartonpackaging291%Blue");
  expect(find("vision-empty-objects")).toBeNull();
  expect(Boolean(find("vision-save-kb-btn"))).toBe(th);
  const actions = get("vision-save-note-btn").parentNode!.textContent;
  expect(actions).toContain(th ? "ออกจากหน้านี้" : "leave this panel");
  expect(actions).toContain(th ? "คัดลอกสรุปพร้อมประเภทภาพและรายละเอียด" : "Copy includes the scene, summary and object details");
  expect(actions).toContain(th ? "ชื่อไฟล์และจำนวนรวม" : "filename and total");
  expect(actions).toContain(th ? "แท็ก" : "tags");
  expect(actions).toContain(th ? "ชื่อและจำนวน" : "names and counts");
  for (const id of ["vision-copy-btn", "vision-save-note-btn"]) {
    expect(get(id).getAttribute("aria-describedby")).toBe("vision-output-help");
  }
  await click("toggle");
  await click("toggle");
  expect(find("vision-result-view")).toBeNull();
  expect(identify).toHaveBeenCalledTimes(1);
  expect(writes).not.toHaveBeenCalled();
  expect(copy).not.toHaveBeenCalled();
});

it.each(["resolve", "reject"])("ignores an older preparation that finishes last via %s", async outcome => {
  const { prepare, choose, get, find, identify, click } = await mount();
  const first = deferred<attachments.PreparedAttachment>();
  prepare.mockReturnValueOnce(first.promise);
  await choose("old.png");
  await choose("current.jpg");
  expect(prepare.mock.calls[0][1]?.aborted).toBe(true);
  await act(async () => outcome === "resolve" ? first.resolve(image("old.png")) : first.reject(new Error("private")));
  await settle();
  expect(identify).toHaveBeenCalledTimes(1);
  expect(find("vision-error")?.textContent).toBeUndefined();
  expect(get("vision-preview-img").getAttribute("alt")).toBe("current.jpg");
  expect(get("vision-preview-img").getAttribute("src")).toBe("fixture-current.jpg");
  await click("vision-reanalyze-btn");
  expect(identify).toHaveBeenLastCalledWith({ filename: "current.jpg", image_base64: "fixture-current.jpg", model: "fixture" });
});

it("never sends an obsolete file after a newer selection was refused", async () => {
  const { prepare, choose, identify, get, find } = await mount();
  const first = deferred<attachments.PreparedAttachment>();
  prepare.mockReturnValueOnce(first.promise).mockRejectedValueOnce(new Error("private"));
  await choose("old.png");
  await choose("refused.jpg");
  await act(async () => first.resolve(image("old.png")));
  await settle();
  expect(identify).not.toHaveBeenCalled();
  expect(get("vision-error").textContent).toContain("Could not open");
  expect(find("vision-result-view")).toBeNull();
});

it.each(["pdf", "refusal"])("clears an old result immediately and stays clear on replacement %s", async kind => {
  const { prepare, choose, find, identify, noOutput, get, container } = await mount("en", true);
  await choose("old.jpg");
  expect(find("vision-save-kb-btn")).not.toBeNull();
  const next = deferred<attachments.PreparedAttachment>();
  prepare.mockReturnValueOnce(next.promise);
  await choose("private.png");
  expect(container.textContent).toContain("Preparing image");
  noOutput();
  expect(find("vision-reanalyze-btn")).toBeNull();
  expect(find("vision-preview-img")).toBeNull();
  await act(async () => {
    if (kind === "pdf") next.resolve({ kind: "pdf", name: "private.pdf", pages: [] });
    else next.reject(new KernelRefusal("private-detail", "patient_data_blocked"));
  });
  await settle();
  expect(get("vision-error").textContent).toContain(kind === "pdf" ? "images only" : "not approved for storage or sharing");
  expect(container.textContent).not.toMatch(/private|old.jpg|Carton|patient_data_blocked|Preparing image/);
  expect(find("vision-result-view")).toBeNull();
  expect(identify).toHaveBeenCalledTimes(1);
  noOutput();
});

it("does not revive pending analysis when a replacement is refused", async () => {
  const { prepare, choose, find, identify, noOutput, get, container } = await mount();
  const pending = deferred<Response>();
  identify.mockReturnValueOnce(pending.promise);
  await choose("old.png");
  prepare.mockRejectedValueOnce(new Error("private-detail"));
  await choose("private.jpg");
  expect(container.textContent).not.toMatch(/private|old.png|Identifying objects|Processing image/);
  await act(async () => pending.resolve(json(result)));
  await settle();
  expect(get("vision-error").textContent).toContain("Could not open");
  expect(find("vision-result-view")).toBeNull();
  noOutput();
});

it.each([true, false])("ignores a stale analysis response after a newer success (old success %s)", async success => {
  const { choose, get, find, identify } = await mount();
  const first = deferred<Response>();
  identify.mockReturnValueOnce(first.promise);
  await choose("old.png");
  await choose("current.jpg");
  await act(async () => first.resolve(success ? json({ ...result, summary: "Obsolete", objects: [] }) : invalid()));
  await settle();
  expect(find("vision-error")).toBeNull();
  expect(get("vision-summary-text").textContent).toBe("Two cartons");
  expect(get("vision-objects-table").textContent).toContain("Carton");
  expect(get("vision-preview-img").getAttribute("alt")).toBe("current.jpg");
});

it("removes old actions during reanalysis and redacts a privacy refusal", async () => {
  const { choose, get, noOutput, identify, click, container } = await mount("en", true);
  await choose("two.jpg");
  const retry = deferred<Response>();
  identify.mockReturnValueOnce(retry.promise);
  await click("vision-reanalyze-btn");
  noOutput();
  await act(async () => retry.resolve(json({ error: "patient_data_blocked", message: "private-detail" }, 422)));
  await settle();
  expect(get("vision-error").textContent).toContain("not approved for storage or sharing");
  expect(container.textContent).not.toMatch(/private-detail|patient_data_blocked|Carton|will appear here|Processing image/);
  expect(identify).toHaveBeenCalledTimes(2);
  noOutput();
});

it.each([null, { ...result, objects: null }, { ...result, objects: [null] }, { ...result, summary: {} }])(
  "never presents a malformed success as a valid result %#", async body => {
    const { choose, identify, noOutput, get } = await mount();
    identify.mockReturnValueOnce(json(body));
    await choose("one.png");
    expect(get("vision-error").textContent).toContain("Could not structure");
    noOutput();
  },
);

it("does not start a request if preparation finishes after leaving the panel", async () => {
  const { prepare, choose, identify, click } = await mount();
  const pending = deferred<attachments.PreparedAttachment>();
  prepare.mockReturnValueOnce(pending.promise);
  await choose("one.png");
  await click("toggle");
  expect(prepare.mock.calls[0][1]?.aborted).toBe(true);
  await act(async () => pending.resolve(image("one.png")));
  await settle();
  expect(identify).not.toHaveBeenCalled();
});

it("does not mark a replacement as copied when an earlier mock copy finishes", async () => {
  const { choose, get, copy, click, writes } = await mount();
  const pending = deferred<void>();
  copy.mockReturnValueOnce(pending.promise);
  await choose("one.png");
  await click("vision-copy-btn");
  expect(copy).toHaveBeenCalledWith(expect.stringContaining("Carton (packaging) ×2 [91%] — Blue"));
  await choose("two.jpg");
  await act(async () => pending.resolve());
  expect(get("vision-copy-btn").textContent).toBe("Copy summary");
  expect(writes).not.toHaveBeenCalled();
});

it("removes the slow model message after a terminal failure", async () => {
  vi.useFakeTimers();
  try {
    const { choose, identify, container } = await mount();
    const pending = deferred<Response>();
    identify.mockReturnValueOnce(pending.promise);
    await choose("slow.jpg");
    await act(async () => { await vi.advanceTimersByTimeAsync(10_000); });
    expect(container.textContent).toContain("Preparing the vision model");
    await act(async () => pending.resolve(invalid()));
    await settle();
    expect(container.textContent).not.toContain("Preparing the vision model");
    expect(container.textContent).toContain("Analysis failed");
  } finally {
    vi.useRealTimers();
  }
});

it("previews and identifies the decoded photo before OCR page adjustments", async () => {
  const { choose, prepare, get, identify } = await mount();
  prepare.mockResolvedValueOnce({ ...image("box.jpg"), original: "exif-oriented-canvas" });
  await choose("box.jpg");
  await settle();
  expect(get("vision-preview-img").getAttribute("src")).toBe("exif-oriented-canvas");
  expect(identify).toHaveBeenCalledWith(expect.objectContaining({ image_base64: "exif-oriented-canvas" }));
});
