import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it, vi } from "vitest";
import { ErpMessageBubble } from "../components/ai/AiChat";
import { DataFactoryGraphView } from "../components/ai/DataFactoryGraphView";
import { FakeElement, fire } from "./fakeDom";
import { json, mountAiPage } from "./mountAiPage";
import type { GraphViewEdge, GraphViewNode, PipelineRun } from "../components/ai/dataFactoryClient";
import {
  GRAPH_LABEL_PX,
  GRAPH_PALETTES,
  GRAPH_TYPES,
  contrastRatio,
  edgeKey,
  fitView,
  graphType,
  litSets,
  mergeGraph,
  nodeRadius,
  labelBudget,
  placeLabels,
  readAnswerPath,
  recentIngestEdges,
  typeCounts,
} from "../components/ai/dataFactoryGraphModel";

vi.mock("../lib/theme", () => ({ useTheme: () => ({ resolvedTheme: "light" }) }));

const node = (id: string, type: string, degree = 1): GraphViewNode => ({ id, kind: "entity", type, label: id, degree, updated_at: "2026-12-09T01:00:00Z" });
const edge = (src: string, dst: string, at = "2026-12-09T01:00:00Z"): GraphViewEdge => ({ src, dst, relation: "REL", weight: 1, updated_at: at });

describe("graph label search", () => {
  it.each(["th", "en"])("limits matches and misses to visible node labels in a partial graph (%s)", async locale => {
    Object.assign(FakeElement.prototype, { getContext: () => null });
    const nodes = [
      { ...node("file", "document"), label: "คู่มือ.PDF" },
      { ...node("image", "department"), label: "Finance", path: "report.csv", summary: "image" },
    ];
    const ui = await mountAiPage(<DataFactoryGraphView source="library" />, () => json({ nodes, edges: [], total: 180 }),
      () => window.localStorage.setItem("obserp:locale", locale));
    const search = async (value: string) => {
      await fire(ui.get("df-graph-search"), "onChange", { target: { value } });
      await ui.click("df-graph-search-go");
    };
    const status = () => ui.get("df-graph-status").textContent;
    expect(ui.get("df-graph-search").getAttribute("aria-label")).toBe(locale === "th"
      ? "ค้นหาชื่อโหนดที่แสดงอยู่ในกราฟ" : "Search visible node labels in this graph");
    await ui.click("df-graph-type-document");
    for (const term of ["image", "CSV", "PDF"]) {
      await search(term);
      expect(status()).toBe(locale === "th"
        ? `ไม่พบ "${term}" ในชื่อโหนดที่แสดงอยู่ในกราฟขณะนี้`
        : `No visible node labels in this graph match "${term}"`);
      expect(ui.find("df-graph-panel")).toBeNull();
    }
    await ui.click("df-graph-type-document");
    expect(status()).not.toContain("PDF");
    await search("  pdf  ");
    expect(ui.get("df-graph-panel").textContent).toContain("คู่มือ.PDF");
    expect(ui.fetcher).toHaveBeenCalledOnce();
  });
});

describe("Data Factory graph data mapping", () => {
  const nodes = [node("a", "person", 9), node("b", "department", 4), node("c", "document"), node("d", "spaceship")];
  const edges = [edge("a", "b"), edge("b", "c"), edge("c", "d")];

  it("frames the shown nodes to fill the canvas with a margin, and waits while the canvas has no room", () => {
    const nodes = [{ x: -300, y: 10, r: 4 }, { x: 500, y: -40, r: 22 }, { x: 20, y: 90, r: 8 }];
    const v = fitView(nodes, 900, 560, 40)!;
    const screen = nodes.map((n) => [n.x * v.k + v.x, n.y * v.k + v.y, n.r * v.k]);
    for (const [x, y, r] of screen) {
      expect(x - r).toBeGreaterThanOrEqual(40 - 1e-9);
      expect(x + r).toBeLessThanOrEqual(860 + 1e-9);
      expect(y - r).toBeGreaterThanOrEqual(40 - 1e-9);
      expect(y + r).toBeLessThanOrEqual(520 + 1e-9);
    }
    // Wide spread: the width is the tight side and is used edge to edge.
    expect(Math.min(...screen.map(([x, , r]) => x - r))).toBeCloseTo(40);
    expect(Math.max(...screen.map(([x, , r]) => x + r))).toBeCloseTo(860);
    expect(fitView(nodes, 0, 0)).toBeNull();
    expect(fitView([], 900, 560)).toBeNull();
  });

  it("maps types, counts and sizes", () => {
    expect(graphType(nodes[3])).toBe("other");
    expect(typeCounts(nodes)).toMatchObject({ person: 1, department: 1, document: 1, other: 1, vendor: 0 });
    expect(nodeRadius(100)).toBeGreaterThan(nodeRadius(4));
    expect(nodeRadius(1e6)).toBe(22);
  });

  it("merges an expanded hop without duplicates and drops links to nodes it was not given", () => {
    const merged = mergeGraph({ nodes, edges }, { nodes: [node("a", "person"), node("e", "vendor")], edges: [edge("a", "e"), edge("a", "b"), edge("e", "hidden")] });
    expect(merged.nodes.map((n) => n.id)).toEqual(["a", "b", "c", "d", "e"]);
    expect(merged.edges.map((e) => `${e.src}>${e.dst}`)).toEqual(["a>b", "b>c", "c>d", "a>e"]);
  });

  it("lights only the answer's nodes and the links between them", () => {
    const why = readAnswerPath(JSON.stringify({ hits: [{ id: "a", label: "A" }, { id: "b", label: "B" }, { id: "gone", label: "hidden from this role" }], edges: [{ src_id: "c", dst_id: "b", relation: "REL" }] }));
    const lit = litSets({ nodes, edges }, why);
    expect([...lit.nodes]).toEqual(["a", "b"]);
    expect([...lit.edges]).toEqual([edgeKey(edges[0]), edgeKey(edges[1])]);
    expect(litSets({ nodes, edges }, null).nodes.size).toBe(0);
    expect(readAnswerPath("not json")).toBeNull();
    expect(readAnswerPath(JSON.stringify({ hits: [] }))).toBeNull();
  });

  it("pulses only links the latest run wrote, and stops five minutes after it ends", () => {
    const run = { status: "completed", started_at: "2026-12-09T00:59:00Z", updated_at: "2026-12-09T01:01:00Z" } as PipelineRun;
    const all = [edge("a", "b"), edge("b", "c", "2026-12-08T00:00:00Z")];
    const end = Date.parse("2026-12-09T01:01:00Z");
    expect([...recentIngestEdges(all, run, end + 60_000)]).toEqual([edgeKey(all[0])]);
    expect(recentIngestEdges(all, run, end + 6 * 60_000).size).toBe(0);
    expect(recentIngestEdges(all, { ...run, status: "running" }, end + 3_600_000).size).toBe(1);
    expect(recentIngestEdges(all, null, end).size).toBe(0);
  });

  it("places long Thai labels without overlap or cut-off, keeps the picked node's and spends the budget on the most linked", () => {
    const names = [
      "แบบฟอร์มข้อมูลผู้ป่วยใหม่และหนังสือแสดงความยินยอมรับการรักษา",
      "ระเบียบการจัดซื้อจัดจ้างและการบริหารพัสดุของโรงพยาบาล พ.ศ. 2569",
      "คณะกรรมการป้องกันและควบคุมการติดเชื้อในโรงพยาบาล",
      "แนวทางปฏิบัติการบริหารยาที่มีความเสี่ยงสูงสำหรับหอผู้ป่วยวิกฤต",
    ];
    for (const n of names) expect(n.length).toBeGreaterThanOrEqual(40);
    const W = 900, H = 600;
    // 60 nodes on a grid tighter than a label, strongest first; widths as a 16 px Thai font measures them.
    const candidates = Array.from({ length: 60 }, (_, i) => {
      const text = `${names[i % 4]} ${i}`;
      return { id: `n${i}`, text, cx: 20 + (i % 10) * 96, cy: 20 + Math.floor(i / 10) * 110, r: 8, w: text.length * 7.5, keep: i === 59 };
    });
    const boxes = placeLabels(candidates, W, H, 5);
    for (const [i, a] of boxes.entries()) {
      expect(a.x >= 0 && a.y >= 0 && a.x + a.w <= W && a.y + a.h <= H, `${a.id} inside`).toBe(true);
      for (const b of boxes.slice(i + 1)) expect(a.x < b.x + b.w && b.x < a.x + a.w && a.y < b.y + b.h && b.y < a.y + a.h, `${a.id}/${b.id}`).toBe(false);
    }
    const ids = boxes.map((b) => b.id);
    expect(ids).toContain("n0"); // at the left edge: slid inside, not cut
    expect(ids).toContain("n59"); // the picked node does not wait for budget
    expect(ids.filter((id) => id !== "n59").length).toBe(5);
    expect(boxes[0].h).toBeGreaterThan(GRAPH_LABEL_PX);
    // A label wider than the canvas cannot be shown whole, so it is not shown.
    expect(placeLabels([{ ...candidates[0], w: W }], W, H)).toEqual([]);
    expect(labelBudget(0.3)).toBeLessThan(labelBudget(1.5));
    expect(labelBudget(1.5)).toBeLessThan(labelBudget(4));
  });

  it("keeps labels at 16 px with AA contrast and every type colour readable on both fields", () => {
    expect(GRAPH_LABEL_PX).toBe(16);
    for (const pal of Object.values(GRAPH_PALETTES)) {
      expect(contrastRatio(pal.ink, pal.field)).toBeGreaterThanOrEqual(7);
      expect(contrastRatio(pal.pulse, pal.field)).toBeGreaterThanOrEqual(3);
      for (const t of GRAPH_TYPES) expect(contrastRatio(pal.types[t], pal.field), t).toBeGreaterThanOrEqual(3);
    }
  });
});

describe("Show me why on an AI answer", () => {
  const render = (hits: { id: string; kind: string; label: string }[], live = false) =>
    renderToStaticMarkup(
      <ErpMessageBubble msg={{ id: "a1", role: "assistant", content: "คำตอบ", graph_vector_hits: hits }} tx={(thai) => thai} th live={live} onShowWhy={() => {}} />,
    );

  it("offers one button only when the answer used graph nodes and has finished", () => {
    expect(render([{ id: "file:1", kind: "file", label: "ระเบียบจัดซื้อ" }]).match(/data-testid="erp-show-why"/g)).toHaveLength(1);
    expect(render([])).not.toContain("erp-show-why");
    expect(render([{ id: "file:1", kind: "file", label: "x" }], true)).not.toContain("erp-show-why");
  });
});
