import { expect, it, vi } from "vitest";
import { AuthContext } from "../components/AuthGate";
import { RagSearchPanel } from "../components/ai/RagSearchPanel";
import { fire, settle, type FakeNode } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

vi.mock("@tanstack/react-router", async original => ({
  ...(await original<typeof import("@tanstack/react-router")>()),
  Link: ({ children, to, search, className }: {
    children: React.ReactNode; to: string; search?: { article?: string; scan?: string }; className: string;
  }) => <a href={to} data-article={search?.article} data-scan={search?.scan} className={className}>{children}</a>,
}));

const id = "22222222-2222-4222-8222-222222222201";
const hit = {
  source_kind: "kb_article", source_id: id, href: `/kb/articles/${id}`, title: "Leave policy",
  content: "วันลา\n" + "long".repeat(200), match_kind: "vector", score: 0.0247,
};
const query = "zxqvnonexistent492";
const tags = (parent: FakeNode, name: string) => elements(parent).filter(el => el.nodeName === name);

// The DOM shim includes the contents of closed details in textContent.
function primary(node: FakeNode): string {
  if (node.nodeName === "DETAILS") return tags(node, "SUMMARY")[0].textContent;
  return node.nodeType === 3 ? node.textContent : node.childNodes.map(primary).join("");
}

async function search(hits: unknown[], locale = "en", q = query, denied = false) {
  const panel = denied ? (
    <AuthContext.Provider value={{
      status: "authenticated", ready: true, session: { authenticated: true, role: "member", permissions: [] },
      signOut: async () => {}, landing: false, clearLanding: () => {},
    }}><RagSearchPanel /></AuthContext.Provider>
  ) : <RagSearchPanel />;
  const ui = await mountAiPage(panel, () => json({
    query: q, hits, vector_active: true, embedding_model: "internal_model", terms: ["token_fixture"],
  }), () => window.localStorage.setItem("obserp:locale", locale));
  const edit = (value: string) => fire(ui.get("rag-search-input"), "onChange", { target: { value } });
  await edit(q);
  await ui.click("rag-search-submit");
  return { ...ui, edit, cards: tags(ui.container, "ARTICLE") };
}

it("opens the exact scan ID from a personal OCR source and rejects mismatched targets", async () => {
  const scan = { ...hit, source_kind: "ocr", href: "/ocr?scan=" + id };
  const { cards } = await search([scan, { ...scan, source_id: "22222222-2222-4222-8222-222222222202" },
    { ...scan, href: scan.href + "&extra=1" }]);
  const [link] = tags(cards[0], "A");
  expect(link.getAttribute("href")).toBe("/ocr");
  expect(link.getAttribute("data-scan")).toBe(id);
  expect(cards.slice(1).flatMap(card => tags(card, "A"))).toHaveLength(0);
});

it.each(["th", "en"])("leads with readable sources and keeps rank details closed (%s)", async locale => {
  const th = locale === "th";
  const { container, cards, fetcher } = await search([hit], locale);
  expect(tags(container, "H2")[0].textContent).toBe(th ? "ค้นหาความรู้ในพื้นที่ทำงาน" : "Search workspace knowledge");
  expect(primary(container)).not.toMatch(/RAG|RRF|0\.0247|vector|FTS5|BM25|Postgres|internal_model|token_fixture|kb_article/i);
  const [card] = cards;
  expect(primary(card)).toContain(th ? "บทความ" : "Article");
  expect(primary(card)).toContain(hit.title);
  const excerpt = tags(card, "P").find(p => p.textContent === hit.content)!;
  expect(excerpt.getAttribute("class")).toContain("whitespace-pre-wrap");
  expect(excerpt.getAttribute("class")).toContain("text-base");
  expect(excerpt.getAttribute("class")).not.toMatch(/muted|text-xs|truncate|line-clamp/);
  expect(card.getAttribute("class")).toContain("[overflow-wrap:anywhere]");
  const [link] = tags(card, "A");
  expect(link.getAttribute("href")).toBe("/ai");
  expect(link.getAttribute("data-article")).toBe(id);
  expect(link.textContent).toContain(th ? "เปิดต้นทาง" : "Open source");
  for (const action of [link, tags(card, "BUTTON")[0]]) {
    expect(action.getAttribute("class")).toContain("cl-btn");
    expect(action.getAttribute("class")).not.toContain("text-xs");
    expect(action.parentNode).toBe(link.parentNode);
  }
  expect(tags(card, "DIV").find(el => el === link.parentNode)?.getAttribute("class")).toContain("flex-wrap");
  const [details] = tags(card, "DETAILS");
  expect(details.hasAttribute("open")).toBe(false);
  expect(tags(details, "SUMMARY")[0].textContent).toContain(th ? "การจัดอันดับ" : "Ranking");
  expect(details.textContent).toContain("RRF 0.0247");
  expect(details.textContent).toContain("vector");
  expect(details.textContent).toContain(th ? "ลำดับ" : "order");
  expect(details.textContent).toContain(th ? "ไม่ใช่ค่าความมั่นใจ" : "does not measure confidence");
  // Simulate the native state change. The shim does not implement browser default actions.
  details.setAttribute("open", "");
  await settle();
  expect(fetcher).toHaveBeenCalledTimes(1);
});

it.each(["th", "en"])("keeps both vector hits near and tied to the last submission (%s)", async locale => {
  const th = locale === "th";
  const { container, cards, edit, fetcher } = await search([hit, { ...hit, title: "Policy B", score: 0.0235 }], locale);
  expect(cards).toHaveLength(2);
  for (const card of cards) expect(primary(card)).toContain(th ? "อาจเป็นผลใกล้เคียง" : "Possible near match");
  await edit("changed");
  expect(primary(container)).toContain(`“${query}”`);
  expect(primary(container)).toContain(th ? "ยังไม่ได้ค้นหาใหม่" : "Changes have not been submitted");
  expect(fetcher).toHaveBeenCalledTimes(1);
});

it("retains zero and low scores and omits invalid or absent diagnostics", async () => {
  const { cards } = await search([0, 0.0001, undefined, null, "0.5"].map(score => ({ ...hit, score })));
  expect(cards).toHaveLength(5);
  expect(tags(cards[0], "DETAILS")[0].textContent).toContain("RRF 0.0000");
  expect(tags(cards[1], "DETAILS")[0].textContent).toContain("RRF 0.0001");
  for (const card of cards.slice(2)) {
    expect(primary(card)).toContain(hit.title);
    expect(tags(card, "DETAILS")).toHaveLength(0);
    expect(card.textContent).not.toMatch(/RRF|NaN|undefined|null/);
  }
});

it.each(["th", "en"])("replaces technical names and matches only the visible source text (%s)", async locale => {
  const th = locale === "th";
  const header = `[kb_article:${id} | internal_module]`;
  const titles = [undefined, "  ", id, `kb_article · ${id}`, "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee", "/notes", "internal_kind"];
  const { cards } = await search([
    ...titles.map(title => ({ ...hit, title, source_kind: "internal_kind", match_kind: "internal_method" })),
    { ...hit, title: "", contextual_header: header, content: `${header}\nActual excerpt` },
    { ...hit, title: "INV-2026-001", content: "[Author | text]\nOriginal" },
  ], locale, id);
  for (const card of cards.slice(0, -1)) {
    expect(primary(card)).toContain(th ? "ไม่มีชื่อ" : "Untitled");
    expect(card.textContent).not.toMatch(/internal_|kb_article|22222222|aaaaaaaa|\/notes/);
    expect(primary(card)).toContain(th ? "ไม่พบคำค้นเต็ม" : "Search text does not appear");
  }
  expect(primary(cards[0])).toContain(th ? "แหล่งข้อมูล" : "Source");
  expect(primary(cards[titles.length])).toContain("Actual excerpt");
  expect(primary(cards[titles.length])).toContain(th ? "อาจเป็นผลใกล้เคียง" : "Possible near match");
  expect(primary(cards.at(-1)!)).toContain("INV-2026-001");
  expect(primary(cards.at(-1)!)).toContain("[Author | text]\nOriginal");
});

it("does not count a placeholder as source text or strip an unrelated first line", async () => {
  const { cards } = await search([
    { ...hit, title: "note:opaque", source_kind: "note", source_id: "opaque" },
    { ...hit, title: "", contextual_header: "[other | section]", content: "[Untitled | excerpt]\nText" },
  ], "en", "Untitled");
  expect(primary(cards[0])).not.toContain("opaque");
  expect(primary(cards[0])).toContain("Possible near match");
  expect(primary(cards[1])).toContain("[Untitled | excerpt]\nText");
  expect(primary(cards[1])).toContain("Search text appears");
  expect(tags(cards[1], "A")[0].getAttribute("data-article")).toBe(id);
});

it.each([true, false])("keeps disallowed or malformed destinations unlinked (denied %s)", async denied => {
  const { cards } = await search([denied ? hit : { ...hit, href: `${hit.href}/other` }], "en", query, denied);
  expect(tags(cards[0], "A")).toHaveLength(0);
  expect(primary(cards[0])).toContain("The source cannot be opened in this workspace.");
  expect(primary(cards[0])).not.toContain(hit.href);
});

it.each(["th", "en"])("opens just one bounded draft for the chosen hit without sending (%s)", async locale => {
  const th = locale === "th";
  const { cards, win, click, fetcher } = await search([{ ...hit, title: "Other", content: "Other text" }, hit], locale);
  const drafts: unknown[] = [];
  win.addEventListener("obserp:ask-ai", event => drafts.push((event as CustomEvent).detail));
  const [ask] = tags(cards[1], "BUTTON");
  expect(ask.textContent).toContain(th ? "ถาม AI" : "Ask AI");
  expect(ask.textContent).toContain(th ? "แหล่งนี้" : "this source");
  expect(ask.textContent).toContain(th ? "ฉบับร่าง" : "draft");
  await click(ask);
  const prefix = th ? "ช่วยสรุปและตรวจสอบข้อมูลจากแหล่ง" : "Summarize and verify insights from";
  expect(drafts).toEqual([{ prompt: `${prefix} [kb_article: Leave policy]:\n${hit.content.slice(0, 400)}` }]);
  expect(fetcher).toHaveBeenCalledTimes(1);
});
