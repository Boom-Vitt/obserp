import { act, useState, type ReactNode } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it, vi } from "vitest";
import AiChat, { ErpMessageBubble, KbMessageBubble } from "../components/ai/AiChat";
import type { ErpMessage } from "../components/ai/chatStreamStore";
import type { KbMessage } from "../lib/kbAssistant";
import { FakeElement, settle } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

type Search = { article?: string; approvals?: number };
let changeSearch: (search: Search) => void;
const navigate = vi.fn(({ search }: { search: Search }) => changeSearch(search));
vi.mock("@tanstack/react-router", async original => ({
  ...(await original<typeof import("@tanstack/react-router")>()),
  Link: ({ children }: { children: ReactNode }) => <a>{children}</a>,
  useNavigate: () => navigate,
  useSearch: () => {
    const [search, setSearch] = useState<Search>({ article: "first", approvals: 1 });
    changeSearch = setSearch;
    return search;
  },
}));

const th = (text: string) => text;
const kb = (msg: Partial<KbMessage>, live = false, onOpenArticle = vi.fn()) =>
  <KbMessageBubble msg={{ id: "k", role: "assistant", content: "คำตอบ", ...msg }}
    tx={th} live={live} onOpenArticle={onOpenArticle} onFeedback={vi.fn()} />;
const erp = (content: string, msg: Partial<ErpMessage> = {}) =>
  renderToStaticMarkup(<ErpMessageBubble msg={{ id: "e", role: "assistant", content, ...msg }}
    tx={th} th live={false} />);

describe("98, 110, 179 • answer context and evidence", () => {
  it.each(["kb", "search", "graph", "rag"])("keeps policy amounts as text for %s answers", source => {
    const content = "นโยบายการเบิก\nใบแจ้งหนี้: 2 รายการ\nวงเงิน: 5,000 บาท";
    const html = source === "kb"
      ? renderToStaticMarkup(kb({ content, citations: [{ article_id: "policy", title: "ระเบียบ" }] }))
      : erp(content, {
          tool_events: source === "search" ? [{ name: "search_knowledge_rag", status: "done" }] : [],
          graph_vector_hits: source === "graph" ? [{ id: "policy", kind: "file", label: "คู่มือ" }] : [],
          rag_hits: source === "rag" ? [{ id: "r", source_kind: "kb_article", source_id: "policy", title: "คู่มือ",
            module: "kb", href: "", content, match_kind: "text", score: 1 }] : [],
        });
    expect(html).toContain("5,000 บาท");
    expect(html).toContain("2 รายการ");
    expect(html).not.toContain("ai-answer-metrics");
  });

  it("keeps the full calculation but never leads with a unit price", () => {
    const html = erp("ราคาต่อชิ้น: 125 บาท\nยอดสุทธิ: 450 บาท");
    expect(html).toContain("ราคาต่อชิ้น: 125 บาท");
    expect(html.match(/125 บาท/g)).toHaveLength(1);
    expect(html.match(/450 บาท/g)).toHaveLength(2);
  });

  it("does not promote a partial or truncated calculation", () => {
    for (const state of [{ partial: true }, { truncated: true }]) {
      expect(erp("ยอดรวม: 500 บาท", state)).not.toContain("ai-answer-metrics");
    }
  });

  it("opens only supplied citation IDs, retaining the original marks and separate related topics", async () => {
    const open = vi.fn();
    const ref = { article_id: "policy", title: "คู่มือ" };
    const ui = await mountAiPage(kb({
      citations: [{ article_id: " ", title: "invalid" }, ref, ref],
      related: [{ article_id: "related", title: "เพิ่มเติม" }],
    }, false, open), () => json({}));
    expect(ui.get("kb-sources").textContent).toContain("ดูแหล่งอ้างอิง 1");
    expect(ui.get("kb-citation").textContent).toBe("[2,3] คู่มือ");
    expect(ui.find("kb-no-sources")).toBeNull();
    await ui.click("kb-citation");
    await ui.click("kb-related");
    expect(open.mock.calls).toEqual([["policy"], ["related"]]);
  });

  it("distinguishes missing or empty sources from related topics, live answers, users and refusals", () => {
    for (const msg of [{}, { citations: [] }, { related: [{ article_id: "other", title: "อื่น" }] }]) {
      const html = renderToStaticMarkup(kb(msg));
      expect(html).toContain("ไม่มีแหล่งอ้างอิงแนบมากับคำตอบนี้");
      expect(html).not.toContain("kb-citation");
    }
    for (const turn of [kb({}, true), kb({ role: "user" }), kb({ refused: true })]) {
      expect(renderToStaticMarkup(turn)).not.toContain("kb-no-sources");
    }
  });
});

describe("189/190 • renderer boundary for status tables", () => {
  it.each([
    {
      input: [["A", "done", 3], ["B", "pending", 2], ["C", "pending", 5]],
      answer: "| B | 2 |\n| C | 5 |\n| รวม | 7 |",
      all: 10,
    },
    {
      input: [["Z", "pending", 8], ["Y", "cancelled", 6], ["X", "pending", 4], ["W", "done", 1]],
      answer: "| Z | 8 |\n| X | 4 |\n| รวม | 12 |",
      all: 19,
    },
  ] as const)("preserves the supplied pending-only rows and total, excluding closed rows (all $all)", ({ input, answer, all }) => {
    const pending = input.filter(([, status]) => status === "pending");
    const total = pending.reduce((sum, [, , count]) => sum + count, 0);
    expect(input.reduce((sum, [, , count]) => sum + count, 0)).toBe(all);
    expect(total).not.toBe(all);
    const html = erp("| งาน | จำนวน |\n|---|---|\n" + answer);
    expect([...html.matchAll(/<td[^>]*>([^<]*)<\/td>/g)].map(m => m[1])).toEqual([
      ...pending.flatMap(([id, , count]) => [id, String(count)]), "รวม", String(total),
    ]);
    expect(html).not.toContain("ai-answer-metrics");
  });

  it("does not silently correct a supplied wrong total or delete a supplied zero row", () => {
    const html = erp("| งาน | จำนวน |\n|---|---|\n| A | 0 |\n| B | 2 |\n| C | 5 |\n| รวม | 10 |");
    expect(html).toContain("<td>A</td><td>0</td>");
    expect(html).toContain("<td>รวม</td><td>10</td>");
    expect(html).not.toContain("ai-answer-metrics");
  });
});

const reader = (respond: (id: string) => Response | Promise<Response>) => mountAiPage(
  <AiChat />,
  url => url.includes("/kb/articles/") ? respond(url.split("/").at(-1)!) : json({ items: [] }),
  () => { Object.assign(FakeElement.prototype, { scrollTo: vi.fn() }); },
);
async function visit(search: Search) {
  await act(async () => changeSearch(search));
  await settle();
}

describe("101/135 • /ai article reader", () => {
  it.each(["page", "panel"] as const)("opens a saved citation from the %s through the article route", async variant => {
    const onClose = vi.fn();
    const ui = await mountAiPage(<AiChat variant={variant} onClose={onClose} />, url => {
      if (url.endsWith("/kb/conversations/thread")) return json({ messages: [
        { id: "q", role: "user", content: "วิธีเบิก" },
        { id: "a", role: "assistant", content: "ยื่นแบบฟอร์ม", citations: [{ article_id: "guide", title: "คู่มือ" }] },
      ] });
      if (url.includes("/kb/conversations?")) return json([{ conversation_id: "thread" }]);
      if (url.endsWith("/kb/articles/guide")) return json({ id: "guide", body: "guide-body" });
      return json({ items: [] });
    }, () => { Object.assign(FakeElement.prototype, { scrollTo: vi.fn() }); });
    navigate.mockClear();
    await ui.click("kb-citation");
    expect(navigate).toHaveBeenCalledWith(expect.objectContaining({
      to: "/ai", search: variant === "page" ? { article: "guide", approvals: 1 } : { article: "guide" },
    }));
    expect(onClose).toHaveBeenCalledTimes(variant === "panel" ? 1 : 0);
    if (variant === "page") expect(ui.get("kb-article").textContent).toContain("guide-body");
    else expect(ui.find("kb-article")?.textContent).toBeUndefined();
  });

  it("does not reuse a prior in-flight request when the same article is reopened", async () => {
    let finish!: (response: Response) => void;
    const delayed = new Promise<Response>(resolve => { finish = resolve; });
    const respond = vi.fn().mockReturnValueOnce(delayed).mockReturnValueOnce(json({ body: "fresh" }));
    const ui = await reader(respond);
    await visit({});
    await visit({ article: "first" });
    finish(json({ body: "obsolete" }));
    await settle();
    expect(ui.get("kb-article").textContent).toContain("fresh");
    expect(ui.get("kb-article").textContent).not.toContain("obsolete");
  });

  it("retries a transient error in place without leaking server details", async () => {
    const respond = vi.fn().mockReturnValueOnce(json({ error: "internal-detail" }, 503))
      .mockReturnValueOnce(json({ article: { id: "first", title: "คู่มือ", body: "อ่านได้" } }));
    const ui = await reader(respond);
    expect(ui.get("kb-article").textContent).not.toContain("internal-detail");
    await ui.click("kb-article-retry");
    expect(respond.mock.calls).toEqual([["first"], ["first"]]);
    expect(ui.get("kb-article").textContent).toContain("อ่านได้");
    expect(ui.find("kb-article-retry")).toBeNull();
  });

  it.each([403, 404])("hides old data on a %i and offers no retry or private details", async status => {
    const respond = vi.fn().mockReturnValueOnce(json({ title: "old-title", body: "old-body" }))
      .mockReturnValueOnce(json({ message: "internal-detail" }, status));
    const ui = await reader(respond);
    expect(ui.get("kb-article").textContent).toContain("old-body");
    await act(async () => { await ui.client.invalidateQueries({ queryKey: ["kb", "article"] }); });
    await settle();
    expect(ui.get("kb-article").textContent).not.toMatch(/old-title|old-body|internal-detail/);
    expect(ui.find("kb-article-retry")).toBeNull();
    expect(elements(ui.get("kb-article")).some(el => el.getAttribute("role") === "alert")).toBe(true);
  });

  it("changes articles without remounting, ignores late results and closes without losing other URL fields", async () => {
    let finish!: (response: Response) => void;
    const delayed = new Promise<Response>(resolve => { finish = resolve; });
    const ui = await reader(id => id === "first" ? delayed : json({ id, title: id, body: "new-body" }));
    await visit({ article: "second", approvals: 1 });
    expect(ui.get("kb-article").textContent).toContain("new-body");
    finish(json({ id: "first", body: "late-body" }));
    await settle();
    expect(ui.get("kb-article").textContent).not.toContain("late-body");
    await ui.click(elements(ui.get("kb-article")).find(el => el.tagName === "BUTTON")!);
    expect(navigate).toHaveBeenCalledWith({ to: "/ai", search: { approvals: 1 }, replace: true });
    expect(ui.find("kb-article")?.textContent).toBeUndefined();
  });

  it("does not resurrect a closed article on late completion or show a mismatched or empty response", async () => {
    let finish!: (response: Response) => void;
    const delayed = new Promise<Response>(resolve => { finish = resolve; });
    const ui = await reader(id => id === "first" ? delayed : json(id === "empty" ? {} : { id: "other", body: "wrong-body" }));
    await visit({});
    finish(json({ id: "first", body: "late-body" }));
    await settle();
    expect(ui.find("kb-article")?.textContent).toBeUndefined();
    for (const article of ["second", "empty"]) {
      await visit({ article });
      expect(ui.get("kb-article").textContent).not.toContain("wrong-body");
      expect(ui.find("kb-article-retry")).not.toBeNull();
    }
  });
});
