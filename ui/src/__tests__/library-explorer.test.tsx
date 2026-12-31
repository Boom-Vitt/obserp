import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { readFileSync } from "node:fs";
import { act } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it, vi } from "vitest";
import { AuthContext, type SessionInfo } from "../components/AuthGate";
import KnowledgePage from "../components/ai/KnowledgePage";
import { LibraryInspectorDrawer } from "../components/ai/LibraryInspectorDrawer";
import { GRAPH_PALETTES, GRAPH_TYPES, contrastRatio } from "../components/ai/dataFactoryGraphModel";
import { I18nProvider } from "../lib/i18n";
import type { LibraryCategoriesResponse, LibraryNodeDetail, LibrarySourceKind } from "../lib/libraryApi";
import { setWorkspace } from "../lib/workspaceFetch";
import { FakeElement, fire, settle } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

vi.mock("../lib/theme", () => ({ useTheme: () => ({ resolvedTheme: "light" }) }));

vi.mock("@tanstack/react-router", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@tanstack/react-router")>()),
  Link: ({ children, to, search }: { children?: React.ReactNode; to: string; search?: { article: string } }) =>
    <a href={to} data-article={search?.article}>{children}</a>,
}));

const OWNER_SESSION: SessionInfo = {
  authenticated: true,
  email: "owner@example.com",
  role: "owner",
  permissions: ["platform:access", "kb:read", "kb:author", "kb:admin"],
};

const MEMBER_SESSION: SessionInfo = {
  authenticated: true,
  email: "staff@example.com",
  role: "member",
  permissions: ["kb:read", "kb:ask"],
};

const SAMPLE_CATEGORIES: LibraryCategoriesResponse = {
  categories: [
    {
      id: "sop_policies",
      title_th: "นโยบายและคู่มือปฏิบัติงาน",
      title_en: "SOP & Policies",
      description_th: "บทความ คู่มือ และระเบียบปฏิบัติขององค์กร",
      description_en: "Knowledge base articles and standard operating procedures",
      total_sources: 2,
      embedded_sources: 1,
      vector_coverage_pct: 50,
      last_synced_at: "2026-12-10T10:00:00Z",
      acl_badge: "role_department",
      acl_label_th: "กรองตามบทบาทและแผนก",
      acl_label_en: "Role & department RLS",
      locked: false,
      items: [
        {
          id: "22222222-2222-4222-8222-222222222201",
          node_id: "kb_article:22222222-2222-4222-8222-222222222201",
          kind: "kb_article",
          title: "Annual Leave SOP",
          category: "sop_policies",
          subcategory: "HR",
          acl_badge: "general",
          embedded: true,
          chunk_count: 2,
          updated_at: "2026-12-10T10:00:00Z",
          href: "/ai?article=22222222-2222-4222-8222-222222222201",
        },
      ],
    },
    {
      id: "erp_entities",
      title_th: "ข้อมูลเอนทิตีระบบ ERP",
      title_en: "ERP Knowledge Entities",
      description_th: "ใบแจ้งหนี้ ใบเสนอราคา ใบสั่งซื้อ และชุดนำเข้า",
      description_en: "Invoices, quotes, purchase orders, and data runs",
      total_sources: 1,
      embedded_sources: 1,
      vector_coverage_pct: 100,
      acl_badge: "module_scoped",
      acl_label_th: "ตามสิทธิ์โมดูล ERP",
      acl_label_en: "ERP module RLS",
      locked: false,
      locked_sources: [
        {
          id: "health_records",
          title_th: "เวชระเบียนและข้อมูลสุขภาพ",
          title_en: "Medical & Health Records",
          reason_th: "ล็อกไว้เสมอตามนโยบายคุ้มครองข้อมูลสุขภาพ",
          reason_en: "Always locked under clinical data protection",
        },
      ],
      items: [],
    },
  ],
  summary: {
    total_sources: 3,
    embedded_sources: 2,
    vector_coverage_pct: 66,
    can_edit_links: true,
    surface_mode: "full",
  },
};

const SAMPLE_NODE: LibraryNodeDetail = {
  node: {
    id: "kb_article:22222222-2222-4222-8222-222222222201",
    source_id: "22222222-2222-4222-8222-222222222201",
    kind: "kb_article",
    type: "document",
    title: "Annual Leave SOP",
    category: "sop_policies",
    subcategory: "HR",
    summary: "Employees receive 10 annual leave days.",
    acl_badge: "general",
    acl_detail_th: "ทุกคนในเวิร์กสเปซที่ได้รับสิทธิ์ (RLS)",
    acl_detail_en: "Workspace members permitted by RLS",
    href: "/ai?article=22222222-2222-4222-8222-222222222201",
    updated_at: "2026-12-10T10:00:00Z",
    can_edit_links: true,
  },
  chunks: [
    {
      id: "chunk-1",
      ordinal: 0,
      span_start: 0,
      span_end: 39,
      preview: "Employees receive 10 annual leave days.",
      embedding_model: "nomic-embed-text",
      status: "embedded",
    },
  ],
  incoming: [],
  outgoing: [
    {
      link_id: "link-1",
      node_id: "kb_article:22222222-2222-4222-8222-222222222202",
      kind: "kb_article",
      source_id: "22222222-2222-4222-8222-222222222202",
      label: "Leave Approval Workflow",
      relation: "references",
      manual: true,
    },
  ],
  vector_neighbors: [
    {
      node_id: "kb_article:22222222-2222-4222-8222-222222222202",
      kind: "kb_article",
      source_id: "22222222-2222-4222-8222-222222222202",
      title: "Leave Approval Workflow",
      score: 0.91,
      excerpt: "Managers approve annual leave requests.",
    },
  ],
};

function renderPage(session: SessionInfo, node: React.ReactNode, seed?: { categories?: LibraryCategoriesResponse; nodeDetail?: LibraryNodeDetail }) {
  const qc = new QueryClient();
  if (seed?.categories) qc.setQueryData(["library", "categories"], seed.categories);
  if (seed?.nodeDetail) {
    qc.setQueryData(["library", "node", seed.nodeDetail.node.kind, seed.nodeDetail.node.source_id], seed.nodeDetail);
  }
  return renderToStaticMarkup(
    <QueryClientProvider client={qc}>
      <AuthContext.Provider value={{ status: "authenticated", ready: true, session, signOut: async () => {}, landing: false, clearLanding: () => {} }}>
        <I18nProvider>{node}</I18nProvider>
      </AuthContext.Provider>
    </QueryClientProvider>,
  );
}

const source = SAMPLE_NODE.node.source_id;
const other = SAMPLE_NODE.outgoing[0].source_id;
const graphNode = (kind: string, id: string, label: string) => ({
  id: `${kind}:${id}`, kind, source_id: id, label, type: "document", degree: 1, summary: `Summary ${label}`,
});
const detail = (kind: LibrarySourceKind, id: string, title: string) => ({
  ...SAMPLE_NODE,
  node: { ...SAMPLE_NODE.node, id: `${kind}:${id}`, kind, source_id: id, title, summary: `Detail ${title}`, href: kind === "kb_article" ? `/ai?article=${id}` : undefined },
});

async function graphPage(nodes: unknown[], load: (url: string) => Response | Promise<Response>, expand?: () => Promise<Response>) {
  await import("../components/ai/DataFactoryGraphView");
  Object.assign(FakeElement.prototype, { getContext: () => null });
  const ui = await mountAiPage(<KnowledgePage />, url => {
    if (url.includes("/library/node?")) return load(url);
    if (expand && url.includes("ego_id=")) return expand();
    if (url.includes("/library/graph?")) return json({ nodes, edges: [], total: nodes.length });
    if (url.includes("/categories")) return json(SAMPLE_CATEGORIES);
    return json({ status: { state: "ready", files: [] } });
  });
  await ui.click("library-tab-graph");
  await settle();
  const select = async (value: string) => {
    await fire(ui.get("df-graph-search"), "onChange", { target: { value } });
    await ui.click("df-graph-search-go");
  };
  const closePanel = () => ui.click(elements(ui.get("df-graph-panel")).find(el => el.getAttribute("aria-label") === "ปิด")!);
  return { ...ui, select, closePanel };
}

describe("graph selection and detail identity", () => {
  it.each(["Close", "Escape"])("clears the matching inspector on graph %s even when detail arrives later", async action => {
    let finish!: (res: Response) => void;
    const ui = await graphPage([graphNode("kb_article", source, "First"), graphNode("kb_article", other, "Second")],
      url => url.endsWith(source) ? new Promise<Response>(resolve => { finish = resolve; }) : json(detail("kb_article", other, "Second")));
    await ui.select("First");
    expect(ui.get("library-inspector").textContent).toContain("กำลังโหลด");
    const canvas = ui.get("df-graph-canvas");
    if (action === "Close") {
      await ui.closePanel();
    } else {
      canvas.focus();
      const preventDefault = vi.fn();
      // @ts-expect-error The shared fake DOM dispatches any handler but only types pointer and form events.
      await fire(canvas, "onKeyDown", { key: "Escape", preventDefault });
      expect(preventDefault).toHaveBeenCalledOnce();
    }
    expect(ui.find("df-graph-panel")).toBeNull();
    expect(ui.find("library-inspector")?.textContent).toBeUndefined();
    expect(canvas.ownerDocument?.activeElement === canvas).toBe(true);
    await act(async () => finish(json(detail("kb_article", source, "First"))));
    await settle();
    expect(ui.find("library-inspector")).toBeNull();
    await ui.select("Second");
    expect(ui.get("inspector-overview").textContent).toContain("Detail Second");
    await ui.closePanel();
    expect(ui.find("library-inspector")).toBeNull();
  });

  it("clears a graph-only notice on close without requesting detail", async () => {
    const load = vi.fn(() => json({}));
    const ui = await graphPage([graphNode("category", "sop_policies", "Hub")], load);
    await ui.select("Hub");
    expect(ui.get("library-node-unavailable").textContent).toContain("ไม่มีรายละเอียด");
    await ui.closePanel();
    expect(ui.find("library-node-unavailable")?.textContent).toBeUndefined();
    expect(load).not.toHaveBeenCalled();
  });

  it("keeps independently chosen inspector neighbours and graph controls separate", async () => {
    const ui = await graphPage([graphNode("kb_article", source, "First")],
      url => url.endsWith(source) ? json(SAMPLE_NODE) : json(detail("kb_article", other, "Neighbour")));
    await ui.select("First");
    await ui.click("library-inspector-close");
    expect(ui.get("df-graph-panel").textContent).toContain("First");
    await ui.select("First");
    await ui.click("inspector-tab-vectors");
    await ui.click(elements(ui.get("inspector-vector-neighbors")).find(el => el.nodeName === "BUTTON")!);
    await ui.closePanel();
    expect(ui.get("inspector-overview").textContent).toContain("Detail Neighbour");
  });

  it("keeps a late expansion from selecting an old node or leaking across categories", async () => {
    let finish!: (res: Response) => void;
    const ui = await graphPage([graphNode("kb_article", source, "First"), graphNode("kb_article", other, "Second")],
      url => url.endsWith(source) ? json(SAMPLE_NODE) : json(detail("kb_article", other, "Second")),
      () => new Promise(resolve => { finish = resolve; }));
    await ui.select("First");
    await ui.click("df-graph-expand");
    await ui.select("Second");
    await act(async () => finish(json({ nodes: [graphNode("department", "one", "First hop")], edges: [] })));
    expect(ui.get("df-graph").getAttribute("data-nodes")).toBe("3");
    expect(ui.get("df-graph-panel").textContent).toContain("Summary Second");
    expect(ui.get("inspector-overview").textContent).toContain("Detail Second");
    await ui.click("df-graph-expand");
    await ui.click("library-shelf-rail-sop_policies");
    await act(async () => finish(json({ nodes: [graphNode("department", "two", "Old hop")], edges: [] })));
    await settle();
    expect(ui.get("df-graph").getAttribute("data-nodes")).toBe("2");
    expect(ui.find("df-graph-panel")).toBeNull();
    expect(ui.find("library-inspector")).toBeNull();
  });

  it("keeps the same branch and raw source ID for all four document kinds, including composite fallback", async () => {
    const kinds: LibrarySourceKind[] = ["kb_article", "knowledge_note", "ocr_document", "erp_record"];
    const nodes = kinds.map(kind => ({ ...graphNode(kind, source, kind), source_id: kind === "knowledge_note" ? undefined : source }));
    setWorkspace({ orgId: "org-a", site: "branch-a" });
    try {
      const ui = await graphPage(nodes, url => {
        const kind = new URL(url, "https://example.invalid").searchParams.get("kind") as LibrarySourceKind;
        return json(detail(kind, source, kind));
      });
      for (const kind of kinds) {
        await ui.select(kind);
        expect(ui.get("inspector-overview").textContent).toContain(`Detail ${kind}`);
        if (kind === "kb_article") {
          const link = elements(ui.get("inspector-overview")).find(el => el.nodeName === "A");
          expect(link?.getAttribute("href")).toBe("/ai");
          expect(link?.getAttribute("data-article")).toBe(source);
        }
      }
      const requests = ui.fetcher.mock.calls.filter(([url]) => url.includes("/library/"));
      expect(requests.filter(([url]) => url.includes("/node?")).map(([url]) => url))
        .toEqual(kinds.map(kind => `/api/v2/library/node?kind=${kind}&id=${source}`));
      for (const [, init] of requests) {
        expect(new Headers(init?.headers).get("X-Obserp-Operating-Site")).toBe("branch-a");
        expect(new Headers(init?.headers).get("X-Obserp-Operating-Org")).toBe("org-a");
      }
    } finally {
      setWorkspace();
    }
  });

  it("ignores late detail and clears the previous inspector for hubs and inconsistent IDs", async () => {
    let finish!: (res: Response) => void;
    const ui = await graphPage([
      graphNode("kb_article", source, "First"), graphNode("kb_article", other, "Second"),
      graphNode("category", "sop_policies", "Hub"), graphNode("department", source, "Department"),
      { ...graphNode("kb_article", source, "Mismatch"), id: `kb_article:${source}:extra` },
      { ...graphNode("knowledge_note", other, "Conflict"), source_id: source },
      graphNode("ocr_document", "bad", "Malformed"),
    ], url => url.endsWith(source) ? new Promise<Response>(resolve => { finish = resolve; }) : json(detail("kb_article", other, "Second")));
    await ui.select("First");
    expect(ui.get("library-inspector").textContent).toContain("กำลังโหลด");
    await ui.select("Second");
    await act(async () => finish(json(detail("kb_article", source, "First"))));
    await settle();
    expect(ui.get("inspector-overview").textContent).toContain("Detail Second");
    expect(ui.get("library-inspector").textContent).not.toContain("Detail First");
    for (const label of ["Hub", "Department", "Mismatch", "Conflict", "Malformed"]) {
      await ui.select(label);
      expect(ui.find("library-inspector")?.textContent).toBeUndefined();
      expect(ui.get("library-node-unavailable").textContent).toContain("ไม่มีรายละเอียด");
    }
    expect(ui.fetcher.mock.calls.filter(([url]) => url.includes("/node?"))).toHaveLength(2);
    await ui.select("Second");
    expect(ui.find("library-node-unavailable")).toBeNull();
    await ui.click("library-shelf-rail-sop_policies");
    expect(ui.find("library-inspector")).toBeNull();
  });

  it("does not show a wrong source, stale cached detail after denial, or raw failure text", async () => {
    const answers = [
      json(detail("kb_article", other, "Wrong source")), json(detail("knowledge_note", source, "Wrong kind")),
      json({ ...SAMPLE_NODE, node: { ...SAMPLE_NODE.node, id: "wrong", title: "Wrong composite" } }),
      json({ error: "raw error" }, 503), json(SAMPLE_NODE), json({ error: "private" }, 403), json({}, 404),
    ];
    const ui = await graphPage([graphNode("kb_article", source, "Handbook")], () => answers.shift()!);
    const inspector = () => ui.get("library-inspector");
    const retry = () => ui.click(elements(inspector()).find(el => el.nodeName === "BUTTON" && el.textContent === "ลองใหม่")!);
    await ui.select("Handbook");
    for (let i = 0; i < 3; i++) {
      expect(inspector().textContent).not.toContain("Wrong");
      expect(ui.find("inspector-overview")).toBeNull();
      await retry();
    }
    expect(inspector().textContent).toContain("โหลดรายละเอียดไม่สำเร็จ");
    expect(inspector().textContent).not.toContain("raw error");
    await retry();
    expect(ui.get("inspector-overview").textContent).toContain(SAMPLE_NODE.node.summary);
    await act(async () => { await ui.client.invalidateQueries({ queryKey: ["library", "node"] }); });
    await settle();
    const refused = inspector().textContent;
    expect(refused).toContain("ไม่พบเอกสารนี้หรือบัญชีของคุณไม่มีสิทธิ์เข้าถึง");
    expect(refused).not.toMatch(/Annual Leave|Employees|private|403/);
    await retry();
    expect(inspector().textContent).toBe(refused);
  });

  it("keeps readable details but explains a missing or unrelated article destination", () => {
    for (const href of [undefined, "/finance", `/ai?article=${other}`]) {
      const html = renderPage(OWNER_SESSION, <LibraryInspectorDrawer
        target={{ kind: "kb_article", id: source }} allItems={[]} canReindex={false} onSelect={() => {}} onClose={() => {}}
      />, { nodeDetail: { ...SAMPLE_NODE, node: { ...SAMPLE_NODE.node, href } } });
      expect(html).toContain("Annual Leave SOP");
      expect(html).not.toContain("<a ");
      expect(html).toContain("เปิดต้นทางไม่ได้");
    }
  });
});

describe("Data Library & Graph Explorer (Item #334 Slice 2)", () => {
  it("extends GRAPH_TYPES with category, bot, erp_record at >= 3:1 contrast in dark and light themes", () => {
    expect(GRAPH_TYPES).toEqual(expect.arrayContaining(["category", "bot", "erp_record"]));
    for (const theme of ["dark", "light"] as const) {
      const pal = GRAPH_PALETTES[theme];
      for (const t of ["category", "bot", "erp_record"] as const) {
        expect(contrastRatio(pal.types[t], pal.field), `${theme}:${t}`).toBeGreaterThanOrEqual(3);
      }
    }
  });

  it("renders formal Bookshelf shelves, vector coverage, locked medical records notice, and brandmark without 4 launcher cards", () => {
    const html = renderPage(OWNER_SESSION, <KnowledgePage />, { categories: SAMPLE_CATEGORIES });
    expect(html).toContain('data-testid="obserp-brandmark"');
    expect(html).not.toContain('data-testid="factory-pipelines"');
    expect(html).toContain('data-testid="library-tab-bookshelf"');
    expect(html).toContain('data-testid="library-tab-graph"');
    expect(html).toContain('data-testid="library-shelf-card-sop_policies"');
    expect(html).toContain('data-testid="library-locked-health"');
    expect(html).toContain("50%");
    expect(html).toContain("Annual Leave SOP");
  });

  it("renders Inspector Drawer with ACL badge, Ask AI action, and hides admin-only controls from ordinary members", () => {
    const html = renderPage(
      MEMBER_SESSION,
      <LibraryInspectorDrawer
        target={{ kind: "kb_article", id: SAMPLE_NODE.node.source_id }}
        allItems={SAMPLE_CATEGORIES.categories[0].items}
        canReindex={false}
        onSelect={() => {}}
        onClose={() => {}}
      />,
      { nodeDetail: { ...SAMPLE_NODE, node: { ...SAMPLE_NODE.node, can_edit_links: false } } },
    );
    expect(html).toContain('data-testid="library-inspector"');
    expect(html).toContain('data-testid="inspector-tab-overview"');
    expect(html).toContain('data-testid="inspector-tab-vectors"');
    expect(html).toContain('data-testid="inspector-tab-relations"');
    expect(html).toContain('data-testid="inspector-ask-ai"');
    expect(html).toContain("Annual Leave SOP");
    expect(html).not.toContain('data-testid="inspector-connect-form"');
  });

  it("uses monochrome Lucide icons with zero lock emojis in Data Factory AI components", () => {
    for (const rel of [
      "../components/ai/DataFactoryPipelinePicture.tsx",
      "../components/ai/KnowledgePage.tsx",
      "../components/ai/LibraryInspectorDrawer.tsx",
      "../routes/workspace/DataFactoryPage.tsx",
    ]) {
      const text = readFileSync(new URL(rel, import.meta.url), "utf8");
      expect(text, rel).not.toContain("🔒");
    }
  });
});
