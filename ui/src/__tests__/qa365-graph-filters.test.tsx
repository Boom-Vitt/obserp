import { expect, it, vi } from "vitest";
import { DataFactoryGraphView } from "../components/ai/DataFactoryGraphView";
import { FakeElement, fire } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

vi.mock("../lib/theme", () => ({ useTheme: () => ({ resolvedTheme: "light" }) }));

const shelf = { id: "category:one", type: "category", label: "Shelf", degree: 87 };
const guide = { id: "document:two", type: "document", label: "Guide", degree: 42 };
const team = { id: "department:three", type: "department", label: "Team", degree: 28 };
const record = { id: "erp_record:four", type: "erp_record", label: "Order", degree: 1 };
const link = (src: string, dst: string) => ({ src, dst, relation: "references" });
const graph = {
  nodes: [shelf, guide, team], total: 900,
  edges: [link(shelf.id, guide.id), link(guide.id, team.id), link(team.id, shelf.id)],
};
const expanded = {
  nodes: [...graph.nodes, record], total: 700,
  edges: [graph.edges[2], link(shelf.id, record.id), link(guide.id, record.id), link(record.id, "missing")],
};

async function mountGraph(locale: string) {
  Object.assign(FakeElement.prototype, { getContext: () => null });
  const select = vi.fn();
  const clear = vi.fn();
  const ui = await mountAiPage(
    <DataFactoryGraphView source="library" defaultListOpen onSelectNode={select} onClearNode={clear} />,
    url => json(url.includes("ego_id=") ? expanded : graph),
    () => window.localStorage.setItem("obserp:locale", locale),
  );
  const buttons = (id: string) => elements(ui.get(id)).filter(el => el.nodeName === "BUTTON");
  const status = () => ui.get("df-graph-status").textContent;
  return { ...ui, select, clear, buttons, status };
}

it.each(["th", "en"])("counts both endpoints after expansion, even with a narrower label search (%s)", async locale => {
  const ui = await mountGraph(locale);
  const th = locale === "th";
  await ui.click(ui.buttons("df-graph-plain")[0]);
  expect(ui.get("df-graph").getAttribute("data-edges")).toBe("3");
  await ui.click("df-graph-expand");
  expect(ui.get("df-graph").getAttribute("data-edges")).toBe("5");
  await ui.click("df-graph-type-document");
  await fire(ui.get("df-graph-search"), "onChange", { target: { value: "Order" } });
  expect(ui.buttons("df-graph-plain")).toHaveLength(1);
  expect(ui.status()).toBe(th
    ? "กราฟที่โหลดแล้ว · แสดง 3 จาก 4 โหนด · 2 จาก 5 เส้นเชื่อม"
    : "Loaded graph · Nodes shown 3 of 4 · Links shown 2 of 5");
  await ui.click("df-graph-type-category");
  expect(ui.status()).toBe(th
    ? "กราฟที่โหลดแล้ว · แสดง 2 จาก 4 โหนด · 0 จาก 5 เส้นเชื่อม"
    : "Loaded graph · Nodes shown 2 of 4 · Links shown 0 of 5");
  await ui.click("df-graph-type-department");
  await ui.click("df-graph-type-erp_record");
  expect(ui.status()).toContain(th ? "ตัวกรองซ่อนทุกโหนด" : "filters hide all nodes");
  expect(ui.status()).toContain(th ? "แสดง 0 จาก 4 โหนด · 0 จาก 5 เส้นเชื่อม" : "Nodes shown 0 of 4 · Links shown 0 of 5");
  expect(ui.find("df-graph-search")).toBeNull();
  await ui.click("df-graph-reset");
  expect(ui.status()).toBe(th
    ? "กราฟที่โหลดแล้ว · แสดง 4 จาก 4 โหนด · 5 จาก 5 เส้นเชื่อม"
    : "Loaded graph · Nodes shown 4 of 4 · Links shown 5 of 5");
  expect(ui.fetcher.mock.calls.map(([url]) => url)).toEqual([
    "/api/v2/library/graph?hops=1&limit=180",
    "/api/v2/library/graph?ego_id=category%3Aone&hops=1&limit=180",
  ]);
});

it.each(["th", "en"])("keeps hidden focus and reveals only the selected neighbour's type (%s)", async locale => {
  const ui = await mountGraph(locale);
  const th = locale === "th";
  const panel = () => ui.get("df-graph-panel");
  const cue = th ? "ตัวกรองประเภทซ่อนโหนดที่เลือกอยู่" : "Type filters hide the selected node.";
  await ui.click(ui.buttons("df-graph-plain")[0]);
  await ui.click("df-graph-type-category");
  expect(panel().textContent).toContain(cue);
  expect(panel().textContent).toContain("Shelf");
  await ui.click("df-graph-type-category");
  expect(panel().textContent).not.toContain(cue);
  await ui.click("df-graph-type-document");
  await ui.click("df-graph-type-department");
  await ui.click(ui.buttons("df-graph-docs")[0]);
  const title = elements(panel()).find(el => el.nodeName === "STRONG")!;
  expect(title.textContent).toContain("Guide");
  expect(elements(panel()).find(el => el.getAttribute("role") === "status")?.textContent).toBe(cue);
  await fire(ui.get("df-graph-search"), "onChange", { target: { value: "Guide" } });
  await ui.click("df-graph-search-go");
  expect(ui.status()).toContain('"Guide"');
  expect(ui.buttons("df-graph-plain")).toHaveLength(0);
  const reveal = ui.buttons("df-graph-panel").find(el => el.textContent === (th ? "แสดงโหนดประเภทเอกสาร" : "Show Document nodes"))!;
  reveal.focus();
  await ui.click(reveal);
  expect(title.ownerDocument?.activeElement === title).toBe(true);
  expect(panel().textContent).not.toContain(cue);
  expect(ui.status()).not.toContain("Guide");
  expect(ui.buttons("df-graph-plain")[0].getAttribute("aria-current")).toBe("true");
  expect(ui.get("df-graph-type-document").getAttribute("aria-pressed")).toBe("true");
  expect(ui.get("df-graph-type-department").getAttribute("aria-pressed")).toBe("false");
  expect(ui.status()).toBe(th
    ? "กราฟที่โหลดแล้ว · แสดง 2 จาก 3 โหนด · 1 จาก 3 เส้นเชื่อม"
    : "Loaded graph · Nodes shown 2 of 3 · Links shown 1 of 3");
  expect(ui.select.mock.calls.map(([node]) => node.id)).toEqual([shelf.id, guide.id]);
  expect(ui.clear).not.toHaveBeenCalled();
  expect(ui.fetcher).toHaveBeenCalledOnce();
});

it("does not count a link with an unloaded endpoint as shown", async () => {
  Object.assign(FakeElement.prototype, { getContext: () => null });
  const ui = await mountAiPage(<DataFactoryGraphView source="library" />,
    () => json({ ...graph, edges: [...graph.edges, link(team.id, "unloaded")] }),
    () => window.localStorage.setItem("obserp:locale", "en"));
  expect(ui.get("df-graph-status").textContent).toBe("Loaded graph · Nodes shown 3 of 3 · Links shown 3 of 4");
});
