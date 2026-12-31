import { readFileSync } from "node:fs";
import { expect, it, vi } from "vitest";
import { DataFactoryGraphView } from "../components/ai/DataFactoryGraphView";
import { GRAPH_WHY_KEY, type LabelBox } from "../components/ai/dataFactoryGraphModel";
import { FakeDocument, FakeElement, fire } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

vi.mock("../lib/theme", () => ({ useTheme: () => ({ resolvedTheme: "light" }) }));

const nodes = Array.from({ length: 41 }, (_, i) => ({
  id: String(i), type: i ? "document" : "category", label: i ? `Doc ${i}` : "คลัง", degree: i ? 1 : 40,
}));
const graph = { nodes, edges: nodes.slice(1).map(n => ({ src: "0", dst: n.id, relation: "contains" })) };
const buttons = (root: FakeElement) => elements(root).filter(e => e.nodeName === "BUTTON");

function stubCanvas(ctx: unknown) {
  const create = FakeDocument.prototype.createElement;
  vi.spyOn(FakeDocument.prototype, "createElement").mockImplementation(function (this: FakeDocument, tag) {
    const el = create.call(this, tag);
    if (tag === "canvas") Object.assign(el, {
      dataset: {}, getContext: () => ctx, getBoundingClientRect: () => ({ left: 0, top: 0 }),
    });
    return el;
  });
}

async function mountList(locale: string) {
  stubCanvas(null);
  return mountAiPage(<DataFactoryGraphView source="library" defaultListOpen />, () => json(graph),
    () => window.localStorage.setItem("obserp:locale", locale));
}

it.each(["th", "en"])("shows each available type's state while retaining native pressed buttons and counts (%s)", async locale => {
  const ui = await mountList(locale);
  const th = locale === "th";
  const doc = ui.get("df-graph-type-document");
  const absent = ui.get("df-graph-type-person");
  expect(absent.hasAttribute("disabled")).toBe(true);
  expect(absent.textContent).toBe(th ? "บุคคล 0" : "Person 0");
  expect(doc.nodeName).toBe("BUTTON");
  expect(doc.hasAttribute("disabled")).toBe(false);
  expect(doc.hasAttribute("tabindex")).toBe(false);
  expect(doc.getAttribute("aria-pressed")).toBe("true");
  expect(doc.textContent).toContain(th ? "เอกสาร 40" : "Document 40");
  const shown = th ? "แสดงอยู่" : "Shown";
  expect(doc.textContent).toContain(shown);
  expect(elements(doc).find(e => e.textContent.includes(shown))?.getAttribute("aria-hidden")).toBe("true");
  doc.focus();
  await ui.click(doc); // The shim activates the focused button via click, without native key dispatch.
  expect(doc.ownerDocument?.activeElement === doc).toBe(true);
  expect(doc.getAttribute("aria-pressed")).toBe("false");
  expect(doc.textContent).toContain(th ? "ซ่อนอยู่" : "Hidden");
  expect(doc.textContent).not.toContain(shown);
  expect(Number(doc.style.opacity || 1)).toBe(1);
  expect(buttons(ui.get("df-graph-plain"))).toHaveLength(1);
  await ui.click("df-graph-type-category");
  await ui.click("df-graph-reset");
  expect(doc.textContent).toContain(shown);
  expect(doc.getAttribute("aria-pressed")).toBe("true");
  expect(buttons(ui.get("df-graph-plain"))).toHaveLength(nodes.length);
  expect(ui.fetcher).toHaveBeenCalledOnce();
});

it.each(["th", "en"])("clears a miss on empty input without submitting again (%s)", async locale => {
  const ui = await mountList(locale);
  const input = ui.get("df-graph-search");
  const status = ui.get("df-graph-status");
  const original = status.textContent;
  await fire(input, "onChange", { target: { value: "missing" } });
  await ui.click("df-graph-search-go");
  expect(status.textContent).toContain('"missing"');
  await fire(input, "onChange", { target: { value: "" } });
  expect(status.textContent).toBe(original);
  expect(ui.get("df-graph-search-go").hasAttribute("disabled")).toBe(true);
  expect(buttons(ui.get("df-graph-plain"))).toHaveLength(nodes.length);
  expect(ui.fetcher).toHaveBeenCalledOnce();
});

it("stacks the details by Library pane width even on a desktop viewport", () => {
  const css = readFileSync(new URL("../styles/ai-knowledge.css", import.meta.url), "utf8");
  expect(css).toMatch(/\.ak-graph-pane\s*\{[^}]*container:\s*library-graph \/ inline-size/);
  const rule = css.match(/@container library-graph \(max-width: (\d+)px\)\s*\{\s*\.ak-graph-pane \.df-graph-body:has\(\.df-graph-side\)\s*\{\s*grid-template-columns: minmax\(0, 1fr\)/);
  expect(rule).not.toBeNull();
  // Model both .ak-workspace templates at the .ak-page desktop cap.
  const threshold = Number(rule![1]);
  expect(1280 - 220 - 360 - 2 * 16).toBeLessThanOrEqual(threshold);
  expect(1280 - 240 - 16).toBeGreaterThan(threshold);
});

// Drive the existing draw loop and label hooks without a browser or a real canvas.
async function drawGraph(source: "library" | "factory", width: number, answer = false) {
  let frame: FrameRequestCallback;
  let resize: () => void;
  const noop = () => {};
  const stamps: number[] = [];
  const halos: number[] = [];
  const ctx = {
    globalAlpha: 1, setTransform: noop, fillRect: noop, beginPath: noop, closePath: noop,
    arc: noop, fill: noop, stroke: noop, moveTo: noop, quadraticCurveTo: noop, strokeText: noop, fillText: noop,
    createRadialGradient: () => ({
      addColorStop(offset: number, color: string) {
        if (offset === 0 && color.length === 9) halos.push(parseInt(color.slice(-2), 16));
      },
    }),
    measureText: (text: string) => ({ width: text.length * 9 }),
    drawImage() { stamps.push(this.globalAlpha); },
  };
  stubCanvas(ctx);
  vi.stubGlobal("ResizeObserver", class {
    constructor(callback: () => void) { resize = callback; }
    observe(el: FakeElement) { Object.assign(el, { clientWidth: width, clientHeight: 560 }); }
    disconnect() {}
  });
  const ui = await mountAiPage(<DataFactoryGraphView source={source} defaultListOpen />, () => json(graph), () => {
    window.localStorage.setItem("obserp:locale", "en");
    if (answer) window.sessionStorage.setItem(GRAPH_WHY_KEY, JSON.stringify({ hits: [nodes[0]] }));
    Object.assign(window, { matchMedia: () => ({ matches: true }) });
    vi.stubGlobal("requestAnimationFrame", (callback: FrameRequestCallback) => { frame = callback; return 1; });
    vi.stubGlobal("cancelAnimationFrame", noop);
  });
  const canvas = ui.get("df-graph-canvas") as FakeElement & {
    dfLabels: LabelBox[]; dfPoint(id: string): number[]; width: number;
  };
  function draw(newWidth?: number) {
    stamps.length = 0;
    if (newWidth) {
      Object.assign(canvas.parentNode!, { clientWidth: newWidth });
      resize();
    } else frame(0);
    return canvas.dfLabels;
  }
  return { ...ui, canvas, draw, stamps, halos };
}

it("reduces decorative hub stamps and incidental labels only while the Library field is constrained", async () => {
  const ui = await drawGraph("library", 990);
  expect(ui.draw().length).toBeGreaterThan(6);
  expect(ui.stamps).toContain(0.45);
  const wideAlpha = ui.halos.at(-1)!;
  expect(wideAlpha).toBe(0x80);
  const boxes = ui.draw(560);
  expect(ui.canvas.width).toBe(560);
  expect(ui.stamps).toHaveLength(nodes.length);
  expect(ui.halos.at(-1)).toBeLessThan(wideAlpha);
  expect(boxes.length).toBeGreaterThan(0);
  expect(boxes.length).toBeLessThanOrEqual(6);
  for (const [i, a] of boxes.entries()) {
    expect(a.x >= 0 && a.y >= 0 && a.x + a.w <= 560 && a.y + a.h <= 560).toBe(true);
    for (const b of boxes.slice(i + 1)) {
      expect(a.x < b.x + b.w && b.x < a.x + a.w && a.y < b.y + b.h && b.y < a.y + a.h).toBe(false);
    }
  }
  expect(ui.draw(990).length).toBeGreaterThan(6);
  expect(ui.halos.at(-1)).toBe(wideAlpha);
  expect(ui.stamps).toContain(0.45);
  expect(ui.fetcher).toHaveBeenCalledOnce();
});

it("prioritizes the picked hub and hovered neighbour over a dense fan of labels, keeping list navigation", async () => {
  const ui = await drawGraph("library", 560);
  ui.draw();
  const choices = buttons(ui.get("df-graph-plain"));
  choices[0].focus();
  await ui.click(choices[0]);
  const boxes = ui.draw();
  expect(boxes[0].id).toBe("0");
  expect(boxes.length).toBeLessThanOrEqual(7);
  expect(buttons(ui.get("df-graph-docs"))).toHaveLength(40);
  const target = nodes.find(n => {
    const [x, y] = ui.canvas.dfPoint(n.id);
    return !boxes.some(b => b.id === n.id) && x > 50 && x < 510 && y > 50 && y < 190;
  })!;
  const [clientX, clientY] = ui.canvas.dfPoint(target.id);
  // @ts-expect-error The fake DOM dispatcher omits pointer events from its handler union.
  await fire(ui.canvas, "onPointerMove", { currentTarget: ui.canvas, clientX, clientY });
  expect(ui.draw().slice(0, 2).map(b => b.id)).toEqual(["0", target.id]);
  // @ts-expect-error The fake DOM dispatcher omits keyboard events from its handler union.
  await fire(ui.canvas, "onKeyDown", { key: "Escape", preventDefault() {} });
  expect(ui.find("df-graph-panel")).toBeNull();
  expect(ui.canvas.ownerDocument?.activeElement === ui.canvas).toBe(true);
  expect(ui.fetcher).toHaveBeenCalledOnce();
});

it("keeps the answer-path label and passages on a narrow field", async () => {
  const ui = await drawGraph("library", 560, true);
  expect(ui.draw().map(b => b.id)).toEqual(["0"]);
  expect(ui.get("df-graph-passages").textContent).toContain(nodes[0].label);
  expect(ui.fetcher).toHaveBeenCalledTimes(2); // Overview plus the existing answer expansion.
});

it("keeps the original factory controls, hub glow and label budget at the same width", async () => {
  const ui = await drawGraph("factory", 560);
  expect(ui.draw().length).toBeGreaterThan(6);
  expect(ui.stamps).toContain(0.45);
  const doc = ui.get("df-graph-type-document");
  expect(doc.textContent).toBe("Document 40");
  await ui.click(doc);
  expect(doc.getAttribute("aria-pressed")).toBe("false");
  expect(Number(doc.style.opacity)).toBe(0.5);
  expect(ui.fetcher).toHaveBeenCalledOnce();
});
