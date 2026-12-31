import { expect, it, vi } from "vitest";
import { LearnedList } from "../components/ai/KnowledgePage";
import { RagSearchPanel } from "../components/ai/RagSearchPanel";
import { fire } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

const hit = { source_kind: "note", source_id: "fixture", title: "คู่มือ", content: "วันลา", match_kind: "lexical", score: 0.03 };

async function search(query: string, hits: typeof hit[], locale = "th") {
  const ui = await mountAiPage(<RagSearchPanel />, () => json({ query, hits, terms: ["วันลา"], indexed_chunks: 0 }),
    () => window.localStorage.setItem("obserp:locale", locale));
  const edit = (value: string) => fire(ui.get("rag-search-input"), "onChange", { target: { value } });
  await edit(query);
  await ui.click("rag-search-submit");
  return { ...ui, edit };
}

it("distinguishes visible wording from possible near matches per card, even for fused results", async () => {
  const { container } = await search("วันลาพิเศษ", [
    { ...hit, title: "วันลาพิเศษปีนี้", match_kind: "vector" },
    { ...hit, content: "สิทธิวันลาพิเศษ", match_kind: "graph" },
    hit, { ...hit, match_kind: "lexical+vector+fts5" }, { ...hit, match_kind: "hospital_sop_bm25" },
    { ...hit, match_kind: "unknown", source_id: "วันลาพิเศษ", title: "" },
  ]);
  const cards = elements(container).filter(el => el.nodeName === "ARTICLE").map(el => el.textContent);
  expect(cards).toHaveLength(6);
  for (const card of cards.slice(0, 2)) {
    expect(card).toContain("พบคำค้นเต็มในชื่อหรือข้อความที่แสดง");
    expect(card).not.toMatch(/ไม่พบ|ใกล้เคียง/);
  }
  for (const card of cards.slice(2, 5)) expect(card).toContain("อาจเป็นผลใกล้เคียง");
  expect(cards[5]).toContain("ไม่พบคำค้นเต็มในชื่อหรือข้อความที่แสดง");
  expect(cards[5]).not.toContain("ใกล้เคียง");
});

it("identifies the last submitted search while editing or clearing without sending the draft", async () => {
  const { container, fetcher, edit, get } = await search("วันลาพิเศษ", [hit]);
  for (const draft of ["วันลา", ""]) {
    await edit(draft);
    expect(container.textContent).toContain("คำค้น “วันลาพิเศษ”");
    expect(container.textContent).toContain("ยังไม่ได้ค้นหาใหม่ ข้อมูลนี้อ้างอิงคำค้นที่ส่งล่าสุด");
    expect(get("rag-hit-card").textContent).toContain("อาจเป็นผลใกล้เคียง");
  }
  await edit(" วันลาพิเศษ ");
  expect(container.textContent).not.toContain("ยังไม่ได้ค้นหาใหม่");
  expect(fetcher).toHaveBeenCalledTimes(1);
});

it("limits empty feedback to this search and retains the submitted query in English", async () => {
  const { container, edit } = await search("missing phrase", [], "en");
  expect(container.textContent).toContain("This search returned no results");
  expect(container.textContent).not.toContain("No matching indexed chunks");
  await edit("draft");
  expect(container.textContent).toContain("Search for “missing phrase”");
  expect(container.textContent).toContain("Changes have not been submitted. This still refers to your last search.");
});

it("uses whole visible phrases, not tokens, record ids or score, in English", async () => {
  const { container } = await search("Leave policy", [
    { ...hit, title: "LEAVE POLICY" },
    { ...hit, title: "Leave", content: "policy", match_kind: "vector+graph", score: 1 },
  ], "en");
  const cards = elements(container).filter(el => el.nodeName === "ARTICLE");
  expect(cards[0].textContent).toContain("Search text appears in the title or excerpt");
  expect(cards[1].textContent).toContain("Possible near match");
});

async function fileList(locale = "th") {
  const file = { name: "แบบฟอร์มตัวอย่าง.pdf", id: "scan", source: "", updated_at: "", kind_label: "PDF · OCR ยังไม่ยืนยัน" };
  const files = [file, { ...file, id: "old", name: "old.pdf", kind_label: "PDF · OCR" }];
  return mountAiPage(<LearnedList status={{ state: "ready", documents: 2, done: 2, total: 2, files }} onChanged={vi.fn()} />,
    () => json({}, 500), () => window.localStorage.setItem("obserp:locale", locale));
}

it.each(["th", "en"])("emphasizes only explicit OCR uncertainty alongside readiness (%s)", async locale => {
  const { container, fetcher } = await fileList(locale);
  const rows = elements(container).filter(el => el.getAttribute("data-state") === "ready");
  const notes = elements(rows[0]).filter(el => el.getAttribute("role") === "note");
  expect(notes.map(el => el.textContent)).toEqual([locale === "th" ? "PDF · OCR ยังไม่ยืนยัน" : "PDF · Unverified OCR"]);
  expect(notes[0].getAttribute("class")).toContain("ak-reason");
  expect(rows[0].textContent).toContain(locale === "th" ? "พร้อมใช้" : "Ready");
  expect(rows[1].textContent).toContain("PDF · OCR");
  expect(rows[1].textContent).not.toMatch(/ยืนยัน|verified/i);
  expect(fetcher).not.toHaveBeenCalled();
});

it("keeps ลบ on one line with the full file name accessible and cancel harmless", async () => {
  const { container, click, get, find, fetcher } = await fileList();
  const remove = elements(container).find(el => el.getAttribute("aria-label") === "ลบ แบบฟอร์มตัวอย่าง.pdf")!;
  const label = elements(remove).find(el => el.textContent === "ลบ")!;
  expect(label.style).toMatchObject({ whiteSpace: "nowrap", flexShrink: "0" });
  await click(remove);
  expect(container.textContent).toContain('ให้ AI ลืม "แบบฟอร์มตัวอย่าง.pdf"?');
  expect(get("knowledge-forget-confirm").textContent).toBe("ลบ");
  await click(elements(container).find(el => el.textContent === "ยกเลิก")!);
  expect(find("knowledge-forget-confirm")).toBeNull();
  expect(fetcher).not.toHaveBeenCalled();
});
