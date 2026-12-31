import { expect, it, vi } from "vitest";
import { AuthContext } from "../components/AuthGate";
import KnowledgePage from "../components/ai/KnowledgePage";
import type { KnowledgeStatus } from "../lib/aiKnowledge";
import { elements, json, mountAiPage } from "./mountAiPage";

vi.mock("../components/ai/DataFactoryGraphView", () => ({ DataFactoryGraphView: () => null }));
vi.mock("@tanstack/react-router", async (original) => ({
  ...(await original<typeof import("@tanstack/react-router")>()),
  Link: ({ children }: { children: React.ReactNode }) => <a>{children}</a>,
}));

function shelf(id: string, total: number | undefined, loaded: number) {
  return {
    id, title_en: id, title_th: id, total_sources: total, vector_coverage_pct: total === 149 ? 99 : total ? 100 : 0,
    items: Array.from({ length: loaded }, (_, i) => ({
      id: `${id}-${i}`, node_id: `kb_article:${id}-${i}`, kind: "kb_article", title: `Item ${id}-${i}`,
      acl_badge: "general", embedded: true, chunk_count: 1,
    })),
  };
}

const summary = { total_sources: 178, vector_coverage_pct: 99 };
const categories = [shelf("policy", 149, 80), shelf("guides", 6, 6), shelf("notes", 23, 23)];
const status: KnowledgeStatus = { state: "ready", articles: 149, documents: 0, files: [], done: 0, total: 0 };

function library(locale: string, data: unknown, knowledge = status) {
  return mountAiPage(<KnowledgePage />, url => url.endsWith("/categories") ? json(data) : json({ status: knowledge }),
    () => window.localStorage.setItem("obserp:locale", locale));
}

it.each(["th", "en"])("shows five filter rows and distinguishes loaded from accessible sources (%s)", async locale => {
  const th = locale === "th";
  const shelves = [
    { ...shelf("policy", 149, 80), description_th: "นโยบายองค์กร", description_en: "Company policies" },
    shelf("notes", 11, 11), shelf("ocr", 0, 0), shelf("erp", 29, 29), shelf("voice", 0, 0),
  ];
  const { get, find, click } = await library(locale, {
    categories: shelves.map(cat => ({ ...cat, acl_label_th: "เฉพาะทีม", acl_label_en: "Team only" })),
    summary: { total_sources: 189 },
  });
  expect(find("library-shelf-rail")).toBeNull();
  expect(get("page-title").textContent).toBe(th ? "คลังความรู้ของ AI" : "AI knowledge base");
  expect(get("library-upload-toggle").getAttribute("aria-expanded")).toBe("false");
  const list = get("library-shelf-list");
  expect(elements(list).filter(el => el.nodeName === "LI")).toHaveLength(5);
  expect(elements(list).filter(el => el.getAttribute("role") === "progressbar")).toHaveLength(5);
  for (const cat of shelves) {
    expect(get(`library-shelf-card-${cat.id}`).textContent).toContain(th ? "เฉพาะทีม" : "Team only");
    expect(get(`library-shelf-filter-${cat.id}`).textContent).toContain(cat.id);
    expect(get(`library-shelf-graph-${cat.id}`).getAttribute("aria-label")).toContain(cat.id);
  }
  expect(get("library-vector-summary").textContent).toContain(th ? "เข้าถึงได้ 189 แหล่งข้อมูล" : "189 accessible sources");
  expect(get("library-docs-list").textContent).toContain(th ? "โหลดแล้ว 120 จาก 189 แหล่งข้อมูล" : "Loaded 120 of 189 sources");
  const description = th ? "นโยบายองค์กร" : "Company policies";
  expect(list.textContent).not.toContain(description);
  await click("library-shelf-filter-policy");
  expect(get("library-shelf-filter-policy").getAttribute("aria-pressed")).toBe("true");
  expect(get("library-docs-list").textContent).toContain(description);
  expect(find("library-scope-graph-btn")).toBeNull();
  await click("library-shelf-filter-policy");
  expect(get("library-shelf-filter-policy").getAttribute("aria-pressed")).toBe("false");
  expect(get("library-docs-list").textContent).not.toContain(description);
});

it.each(["th", "en"])("separates the server summary, loaded shelves and ready uploads (%s)", async locale => {
  const th = locale === "th";
  const { get, click, fetcher } = await library(locale, { categories, summary });
  const list = get("library-docs-list");
  const rows = () => elements(list).filter(el => el.nodeName === "LI").length;
  const all = th ? "โหลดแล้ว 109 จาก 178 แหล่งข้อมูล" : "Loaded 109 of 178 sources";
  const policy = th ? "โหลดแล้ว 80 จาก 149 แหล่งข้อมูล" : "Loaded 80 of 149 sources";
  const limit = th ? "สูงสุด 80 รายการต่อหมวด" : "up to 80 items per shelf";
  expect(rows()).toBe(109);
  expect.soft(get("library-vector-summary").textContent).toContain(th
    ? "เข้าถึงได้ 178 แหล่งข้อมูล · เวกเตอร์ 99%"
    : "178 accessible sources · 99% vector coverage");
  expect.soft(get("knowledge-status").textContent).toContain(th
    ? "149 บทความ · 0 เอกสารที่อัปโหลด" : "149 articles · 0 uploaded documents");
  expect.soft(get("knowledge-drop").textContent).toContain(th ? "อัปโหลดเอกสารให้ AI เรียนรู้" : "Upload documents for the AI to learn from");
  expect.soft(get("knowledge-drop").textContent).not.toMatch(/ยังไม่มีเอกสาร|No documents yet/i);
  expect.soft(get("library-shelf-card-policy").textContent).toContain(th ? "149 แหล่งข้อมูล" : "149 sources");
  expect.soft(get("library-shelf-card-policy").textContent).toContain(th ? "โหลดแล้ว 80" : "80 loaded");
  expect.soft(get("library-shelf-card-guides").textContent).toContain(th ? "6 แหล่งข้อมูล" : "6 sources");
  expect.soft(list.textContent).toContain(all);
  expect.soft(list.textContent).toContain(limit);

  fetcher.mockClear();
  await click("library-shelf-filter-policy");
  expect(rows()).toBe(80);
  expect(list.textContent).toContain(policy);
  expect(list.textContent).toContain(limit);
  await click("library-shelf-filter-guides");
  expect(rows()).toBe(6);
  expect(list.textContent).toContain(th ? "โหลดแล้ว 6 จาก 6 แหล่งข้อมูล" : "Loaded 6 of 6 sources");
  expect(list.textContent).not.toContain(limit);
  expect(get("library-shelf-filter-guides").textContent).toContain(th ? "แสดงทุกหมวด" : "Show all");
  await click("library-shelf-filter-guides");
  expect(list.textContent).toContain(all);
  expect(fetcher).not.toHaveBeenCalled();

  await click("library-tab-graph");
  expect(get("library-shelf-all").textContent).toContain(all);
  expect(get("library-shelf-rail-policy").textContent).toContain(policy);
});

it("keeps the independent server summary but only counts displayed shelves for a harness member", async () => {
  const { get, find, click, container, fetcher } = await mountAiPage(
    <AuthContext.Provider value={{
      status: "authenticated", ready: true, landing: false, signOut: async () => {}, clearLanding: () => {},
      session: { authenticated: true, role: "member", permissions: ["kb:ask"], surface_mode: "harness" },
    }}>
      <KnowledgePage />
    </AuthContext.Provider>,
    () => json({ categories: [...categories.slice(0, 2), shelf("erp_entities", 23, 23)], summary }),
    () => window.localStorage.setItem("obserp:locale", "en"));
  expect(get("library-vector-summary").textContent).toContain("178 accessible sources");
  expect(get("library-docs-list").textContent).toContain("Loaded 86 of 155 sources");
  expect(container.textContent).not.toMatch(/erp_entities|23 sources|permission denied/i);
  expect(find("library-shelf-card-erp_entities")).toBeNull();
  await click("library-tab-graph");
  expect(get("library-shelf-all").textContent).toContain("Loaded 86 of 155 sources");
  expect(find("library-shelf-rail-erp_entities")).toBeNull();
  expect(find("knowledge-status")).toBeNull();
  expect(find("knowledge-drop")).toBeNull();
  expect(fetcher.mock.calls.map(([url]) => url)).toEqual(["/api/v2/library/categories"]);
});

it("keeps a real zero separate from unavailable coverage and a missing category array", async () => {
  const { get, container } = await library("en", { summary: { total_sources: 0 } });
  expect(get("library-vector-summary").textContent).toContain("0 accessible sources");
  expect(get("library-vector-summary").textContent).not.toContain("%");
  expect(get("library-docs-list").textContent).not.toMatch(/0|No items loaded/);
  expect(container.textContent).not.toContain("undefined");
});

it("preserves exact zero counts and keeps an empty view distinct from missing data", async () => {
  const { get } = await library("en", {
    summary: { total_sources: 0, vector_coverage_pct: 0 }, categories: [shelf("empty", 0, 0)],
  }, { ...status, articles: 0 });
  expect(get("library-vector-summary").textContent).toContain("0 accessible sources · 0% vector coverage");
  expect(get("library-shelf-card-empty").textContent).toContain("0 sources");
  expect(get("library-docs-list").textContent).toContain("Loaded 0 of 0 sources");
  expect(get("library-docs-list").textContent).toContain("No items loaded");
  expect(get("knowledge-status").textContent).toContain("0 articles · 0 uploaded documents");
});

it("keeps the ready counts independent of the length of the files and shelf lists", async () => {
  const { get } = await library("en", { categories: [] }, { ...status, articles: 1, documents: 4 });
  expect(get("knowledge-status").textContent).toContain("1 article · 4 uploaded documents");
  expect(get("library-docs-list").textContent).toContain("No items loaded");
  expect(get("knowledge-drop").textContent).not.toMatch(/no documents|the first/i);
});

it("does not count files awaiting review as ready or invent a missing article count", async () => {
  const { get } = await library("en", { categories: [] }, {
    ...status, articles: undefined, flagged: 1,
    files: [{ id: "pending", name: "Review", state: "flagged", source: "", updated_at: "2026-01-01" }],
  });
  expect(get("knowledge-status").textContent).toContain("Needs check");
  expect(get("knowledge-status").textContent).toContain("0 uploaded documents ready · 1 flagged for review");
  expect(get("knowledge-status").textContent).not.toContain("articles");
});

it("keeps real loaded counts when totals are missing and avoids calling a partial list empty", async () => {
  const { get, find, click, container } = await library("en", {
    categories: [shelf("partial", undefined, 2), shelf("missing", 12, 0)],
  });
  expect(find("library-vector-summary")).toBeNull();
  expect(get("library-docs-list").textContent).toContain("Loaded 2");
  expect(get("library-docs-list").textContent).not.toMatch(/of \d+ sources/);
  await click("library-shelf-filter-missing");
  expect(get("library-docs-list").textContent).toContain("Loaded 0 of 12 sources");
  expect(container.textContent).not.toMatch(/undefined|NaN|No readable items|Permission denied/);
});

it.each(["pending", "failed"])("avoids false empty states when both queries are %s", async state => {
  const { get, find, container } = await mountAiPage(<KnowledgePage />,
    () => state === "pending" ? new Promise<Response>(() => {}) : json({}, 503),
    () => window.localStorage.setItem("obserp:locale", "en"));
  expect(container.textContent).toContain(state === "pending" ? "Loading database shelves" : "Could not load shelves");
  expect(get("library-docs-list").textContent).not.toMatch(/0|No readable items|No items loaded/);
  expect(find("library-vector-summary")).toBeNull();
  expect(find("knowledge-status")).toBeNull();
  expect(find("knowledge-drop")).toBeNull();
});
