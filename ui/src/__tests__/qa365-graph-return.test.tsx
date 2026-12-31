import { act, useState } from "react";
import { expect, it, vi } from "vitest";
import { DataFactoryGraphView } from "../components/ai/DataFactoryGraphView";
import { GRAPH_WHY_KEY } from "../components/ai/dataFactoryGraphModel";
import { FakeElement, fire, settle } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

vi.mock("../lib/theme", () => ({ useTheme: () => ({ resolvedTheme: "light" }) }));

const category = (label: string) => ({ id: `category:${label}`, kind: "category", type: "category", label, degree: 23 });
const sales = category("Sales");
const archive = category("Archive");
const records = ["Invoice", "PO", "Quote"].flatMap((kind, i) =>
  Array.from({ length: [12, 6, 5][i] }, (_, j) => ({
    id: `erp_record:${kind}-${j + 1}`, kind: "erp_record", type: "erp_record", label: `${kind} ${j + 1}`, degree: 2,
  })),
);
const graph = {
  nodes: [sales, archive, ...records],
  edges: [sales, archive].flatMap(hub => records.map(record => ({ src: hub.id, dst: record.id, relation: "includes" }))),
};
const buttons = (el: FakeElement) => elements(el).filter(child => child.nodeName === "BUTTON");

async function mountGraph(locale = "en", passageHeight = 0) {
  Object.assign(FakeElement.prototype, { getContext: () => null });
  const select = vi.fn();
  const clear = vi.fn();
  function Harness() {
    const [category, setCategory] = useState("erp_entities");
    return <>
      <button data-testid="switch" onClick={() => setCategory("other")}>Switch</button>
      <DataFactoryGraphView source="library" category={category} defaultListOpen onSelectNode={select} onClearNode={clear} />
    </>;
  }
  const ui = await mountAiPage(<Harness />, () => json(graph), () => {
    window.localStorage.setItem("obserp:locale", locale);
    if (passageHeight) window.sessionStorage.setItem(GRAPH_WHY_KEY, JSON.stringify({ hits: [sales] }));
  });
  const plain = () => elements(ui.get("df-graph-plain")).find(el => el.nodeName === "UL")!;
  const neighbours = () => buttons(ui.get("df-graph-neighbours"));
  const side = () => ui.get("df-graph-panel").parentNode as FakeElement & { scrollTop: number };
  await ui.click(buttons(plain())[0]);
  expect(side().getAttribute("class")).toContain("df-graph-side");
  expect(neighbours()).toHaveLength(23);
  // Model layout clamping on a short record, including any restore attempted before the long list commits.
  let top = 0;
  const clamp = (value: number) => Math.min(value, Math.max(0, neighbours().length * 40 + passageHeight - 240));
  Object.defineProperty(side(), "scrollTop", {
    get() { return top = clamp(top); },
    set(value: number) { top = clamp(value); },
  });
  return { ...ui, side, neighbours, plain, select, clear };
}

it.each(["th", "en"])("returns through the category link to the last quote and then a different row (%s)", async locale => {
  const ui = await mountGraph(locale);
  const plain = Object.assign(ui.plain(), { scrollTop: 88 });
  const write = vi.spyOn(ui.win.sessionStorage, "setItem");
  const remove = vi.spyOn(ui.win.sessionStorage, "removeItem");
  const panel = ui.side();
  for (const [index, top] of [[22, 676], [14, 405]]) {
    panel.scrollTop = top;
    const row = ui.neighbours()[index];
    expect(row.textContent).toContain(records[index].label);
    // The shim has no native Enter dispatch. Activate the focused button's click handler.
    row.focus();
    await ui.click(row);
    expect(ui.get("df-graph-panel").textContent).toContain(records[index].label);
    expect(ui.neighbours()).toHaveLength(2);
    expect(ui.side().scrollTop).toBe(0);
    const focusedDetails = ui.get("df-graph-panel").contains(ui.side().ownerDocument!.activeElement);
    const back = ui.neighbours()[0];
    expect(back.textContent).toContain(sales.label);
    back.focus();
    await ui.click(back);
    expect(ui.side().scrollTop).toBe(top);
    expect(focusedDetails).toBe(true);
    expect(ui.neighbours()[index].ownerDocument?.activeElement === ui.neighbours()[index]).toBe(true);
    expect(plain.scrollTop).toBe(88);
    panel.scrollTop = top - 40;
    await fire(ui.get("df-graph-search"), "onChange", { target: { value: records[index].label } });
    expect(panel.scrollTop).toBe(top - 40);
  }
  expect(ui.select.mock.calls.map(([n]) => n.id)).toEqual([sales.id, records[22].id, sales.id, records[14].id, sales.id]);
  expect(ui.fetcher).toHaveBeenCalledOnce();
  expect(write).not.toHaveBeenCalled();
  expect(remove).not.toHaveBeenCalled();
});

it("starts at the new details below an answer path without moving the passage on return", async () => {
  const ui = await mountGraph("en", 400);
  const passage = buttons(ui.get("df-graph-passages"))[0];
  const title = elements(ui.get("df-graph-panel")).find(el => el.nodeName === "STRONG")!;
  const side = ui.side();
  Object.assign(side, { getBoundingClientRect: () => ({ top: 70 }) });
  Object.assign(title, { getBoundingClientRect: () => ({ top: 470 - side.scrollTop }) });
  side.scrollTop = 1040;
  await ui.click(ui.neighbours()[22]);
  expect(side.scrollTop).toBe(240); // The short record clamps even the 400px title offset.
  expect(title.ownerDocument?.activeElement === title).toBe(true);
  await ui.click(ui.neighbours()[0]);
  expect(side.scrollTop).toBe(1040);
  expect(buttons(ui.get("df-graph-passages"))[0] === passage).toBe(true);
  expect(ui.fetcher).toHaveBeenCalledTimes(2); // Overview and the existing answer-path expansion.
});

it("restores a direct return by list link but keeps a fresh search at its own input", async () => {
  const ui = await mountGraph();
  ui.side().scrollTop = 640;
  await ui.click(ui.neighbours()[21]);
  expect(ui.side().scrollTop).toBe(0);
  await ui.click(buttons(ui.plain())[0]);
  expect(ui.side().scrollTop).toBe(640);
  expect(ui.side().ownerDocument?.activeElement === ui.neighbours()[21]).toBe(true);
  await ui.click(ui.neighbours()[21]);
  const search = ui.get("df-graph-search");
  search.focus();
  await fire(search, "onChange", { target: { value: sales.label } });
  await ui.click("df-graph-search-go");
  expect(ui.side().scrollTop).toBe(0);
  expect(search.ownerDocument?.activeElement === search).toBe(true);
  expect(ui.fetcher).toHaveBeenCalledOnce();
});

it("starts another category at its own details, keeps its own return and drops the earlier one", async () => {
  const ui = await mountGraph();
  ui.side().scrollTop = 670;
  await ui.click(ui.neighbours()[22]);
  expect(ui.side().scrollTop).toBe(0);
  await ui.click(ui.neighbours()[1]);
  expect(ui.get("df-graph-panel").textContent).toContain(archive.label);
  expect(ui.side().scrollTop).toBe(0);
  ui.side().scrollTop = 240;
  await ui.click(ui.neighbours()[10]);
  expect(ui.side().scrollTop).toBe(0);
  await ui.click(ui.neighbours()[1]);
  expect(ui.side().scrollTop).toBe(240);
  expect(ui.side().ownerDocument?.activeElement === ui.neighbours()[10]).toBe(true);
  await ui.click(buttons(ui.plain())[0]);
  expect(ui.side().scrollTop).toBe(0);
  expect(ui.fetcher).toHaveBeenCalledOnce();
});

it.each(["close", "Escape"])("clears a pending return on %s and leaves focus on the canvas", async action => {
  const ui = await mountGraph();
  ui.side().scrollTop = 670;
  await ui.click(ui.neighbours()[22]);
  if (action === "close") await ui.click(buttons(ui.get("df-graph-panel"))[0]);
  else {
    ui.neighbours()[0].focus();
    // @ts-expect-error The fake DOM handler union omits delegated keyboard events.
    await fire(ui.side(), "onKeyDown", { key: "Escape", preventDefault() {} });
  }
  expect(ui.find("df-graph-panel")).toBeNull();
  expect(ui.clear).toHaveBeenCalledWith(records[22].id);
  const canvas = ui.get("df-graph-canvas");
  expect(canvas.ownerDocument?.activeElement === canvas).toBe(true);
  await ui.click(buttons(ui.plain())[0]);
  expect(ui.side().scrollTop ?? 0).toBe(0);
  expect(ui.fetcher).toHaveBeenCalledOnce();
});

it.each(["scope", "changed", "removed"])("discards a pending return after a %s graph update", async change => {
  const ui = await mountGraph();
  ui.side().scrollTop = 670;
  await ui.click(ui.neighbours()[22]);
  expect(ui.side().scrollTop).toBe(0);
  if (change === "scope") {
    await ui.click("switch");
  } else {
    const nodes = change === "removed" ? graph.nodes.slice(0, -1) : graph.nodes.map(n =>
      n.id === records[22].id ? { ...n, label: "Revised" } : n);
    await act(async () => {
      ui.client.setQueryData(["library", "graph", "erp_entities", ""], { ...graph, nodes });
    });
    await settle();
  }
  if (change === "removed") expect(ui.find("df-graph-panel")).toBeNull();
  if (change === "changed") expect(ui.get("df-graph-panel").textContent).toContain("Revised");
  await ui.click(buttons(ui.plain())[0]);
  expect(ui.side().scrollTop ?? 0).toBe(0);
  expect(ui.fetcher).toHaveBeenCalledTimes(change === "scope" ? 2 : 1);
});
