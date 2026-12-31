import { describe, expect, it } from "vitest";
import { LearnPage } from "../routes/workspace";
import { settle, type FakeNode } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

const course = { id: "a", title: "พื้นฐาน", track: "product", completion_pct: 25 };
const article = { id: "intro", kind: "article", title_th: "บทนำ", status: "not_started" };
const buttons = (root: FakeNode) => elements(root).filter(el => el.nodeName === "BUTTON");

describe("QA365 learning center", () => {
  it("selects a course separately from opening a localized read-only article", async () => {
    const { container, click, fetcher } = await mountAiPage(<LearnPage />, () => json({ items: [
      { ...course, lessons: [{ ...article, body_th: "**เนื้อหาไทย**", body_en: "English body" }] },
      { ...course, id: "b", title: "ขั้นต่อไป", lessons: [{ ...article, body_th: " ", body_en: "Fallback body" }] },
    ] }));
    const choices = buttons(container).filter(el => el.hasAttribute("aria-pressed"));
    const state = () => choices.map(el => el.getAttribute("aria-pressed"));
    const open = () => buttons(container).find(el => el.hasAttribute("aria-expanded"))!;
    expect(state()).toEqual(["true", "false"]);
    expect(choices[1].getAttribute("aria-label")).toContain("ขั้นต่อไป");
    expect(open().getAttribute("aria-label")).toContain("บทนำ");
    expect(open().getAttribute("aria-expanded")).toBe("false");
    expect(container.textContent).not.toContain("เนื้อหาไทย");
    await click(open());
    expect(open().getAttribute("aria-expanded")).toBe("true");
    expect(elements(container).some(el => el.nodeName === "STRONG" && el.textContent === "เนื้อหาไทย")).toBe(true);
    expect(container.textContent).not.toContain("English body");
    expect(container.textContent).toContain("ยังไม่เริ่ม");
    expect(container.textContent).toContain("25%");
    await click(choices[1]);
    expect(state()).toEqual(["false", "true"]);
    expect(container.textContent).not.toContain("เนื้อหาไทย");
    expect(open().getAttribute("aria-expanded")).toBe("false");
    await click(open());
    expect(container.textContent).toContain("Fallback body");
    await click(open());
    expect(container.textContent).not.toContain("Fallback body");
    expect(fetcher).toHaveBeenCalledTimes(1);
    expect(fetcher.mock.calls[0][0]).toBe("/api/v2/workspace/learn");
    expect(fetcher.mock.calls[0][1]?.method ?? "GET").toBe("GET");
  });

  it.each(["video", "interactive"])("reads the projected %s lesson text without claiming playback or progress", async kind => {
    const { container, click, fetcher } = await mountAiPage(<LearnPage />, () => json({ items: [
      { ...course, lessons: [{ ...article, kind, body_th: "ข้อความบทเรียน" }] },
    ] }));
    await click(buttons(container).find(el => el.hasAttribute("aria-expanded"))!);
    expect(container.textContent).toContain("ข้อความบทเรียน");
    expect(container.textContent).toContain("ไม่บันทึกความคืบหน้า");
    expect(elements(container).some(el => ["VIDEO", "A"].includes(el.nodeName))).toBe(false);
    expect(fetcher).toHaveBeenCalledTimes(1);
  });

  it("explains unavailable content and unsupported lesson types without fabricating links or status", async () => {
    const { container } = await mountAiPage(<LearnPage />, () => json({ items: [{ ...course, lessons: [
      { ...article, status: undefined, body_th: "  " },
      { ...article, id: "q", kind: "quiz", body_th: "quiz instructions" },
      { ...article, id: "p", kind: "practice", body_th: "practice check" },
      { ...article, id: "v", kind: "video" },
      { ...article, id: "bad", body_th: {} },
      { ...article, id: "", body_en: "unidentified body" },
    ] }] }));
    expect(container.textContent).toContain("ไม่มีเนื้อหาให้อ่าน");
    expect(container.textContent).toContain("ไม่รองรับบทเรียนประเภทนี้");
    expect(container.textContent).not.toMatch(/พร้อม|quiz instructions|practice check|unidentified body/);
    expect(buttons(container).some(el => el.hasAttribute("aria-expanded"))).toBe(false);
    expect(elements(container).some(el => el.nodeName === "A")).toBe(false);
  });

  it("distinguishes an empty syllabus from a missing list after a course switch", async () => {
    const { container, click } = await mountAiPage(<LearnPage />, () => json({ items: [
      { ...course, lessons: [] },
      { ...course, id: "b", title: "ถัดไป", lesson_count: 2 },
    ] }));
    expect(container.textContent).toContain("หลักสูตรนี้ยังไม่มีบทเรียน");
    await click(buttons(container).find(el => el.getAttribute("aria-pressed") === "false")!);
    expect(container.textContent).toContain("ไม่มีรายละเอียดบทเรียน");
    expect(container.textContent).not.toContain("หลักสูตรนี้ยังไม่มีบทเรียน");
    expect(buttons(container).some(el => el.hasAttribute("aria-expanded"))).toBe(false);
  });

  it("distinguishes loading, a read failure and an empty catalog after retry", async () => {
    let resolve!: (response: Response) => void;
    const pending = new Promise<Response>(done => { resolve = done; });
    let attempts = 0;
    const { container, find, click } = await mountAiPage(<LearnPage />, () => ++attempts === 1 ? pending : json({ items: [] }));
    expect(find("loading-state")).not.toBeNull();
    expect(container.textContent).not.toContain("ยังไม่มีหลักสูตร");
    resolve(json({}, 500));
    await settle();
    expect(find("loading-state")).toBeNull();
    expect(elements(container).find(el => el.getAttribute("role") === "alert")?.textContent).toContain("โหลดข้อมูลไม่สำเร็จ");
    expect(container.textContent).not.toContain("ยังไม่มีหลักสูตร");
    await click(buttons(container).find(el => el.textContent === "ลองใหม่")!);
    expect(container.textContent).toContain("ยังไม่มีหลักสูตร");
    expect(container.textContent).not.toContain("โหลดข้อมูลไม่สำเร็จ");
  });

  it("hides stale lesson text after a denied refresh and keeps the course selection on retry", async () => {
    const items = [course, { ...course, id: "b", title: "ถัดไป", lessons: [{ ...article, body_th: "ข้อความบทเรียน" }] }];
    let attempts = 0;
    const { container, click } = await mountAiPage(<LearnPage />, () => ++attempts === 2 ? json({}, 403) : json({ items }));
    await click(buttons(container).find(el => el.getAttribute("aria-pressed") === "false")!);
    await click(buttons(container).find(el => el.hasAttribute("aria-expanded"))!);
    expect(container.textContent).toContain("ข้อความบทเรียน");
    await click(buttons(container).find(el => el.textContent === "รีเฟรช")!);
    expect(container.textContent).toContain("ไม่มีสิทธิ์ดูข้อมูล");
    expect(container.textContent).not.toContain("ข้อความบทเรียน");
    await click(buttons(container).find(el => el.textContent === "ลองใหม่")!);
    expect(buttons(container).find(el => el.getAttribute("aria-pressed") === "true")?.getAttribute("aria-label")).toContain("ถัดไป");
    expect(buttons(container).find(el => el.hasAttribute("aria-expanded"))?.getAttribute("aria-expanded")).toBe("false");
  });
});
