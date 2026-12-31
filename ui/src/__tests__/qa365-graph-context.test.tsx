import { act } from "react";
import { beforeEach, expect, it, vi } from "vitest";
import { AuthContext } from "../components/AuthGate";
import { DataFactoryGraphView } from "../components/ai/DataFactoryGraphView";
import KnowledgePage from "../components/ai/KnowledgePage";
import { LibraryInspectorDrawer } from "../components/ai/LibraryInspectorDrawer";
import { FakeElement, fire, settle } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

vi.mock("../lib/theme", () => ({ useTheme: () => ({ resolvedTheme: "light" }) }));
vi.mock("@tanstack/react-router", async (original) => ({
  ...(await original<typeof import("@tanstack/react-router")>()),
  Link: ({ children, to, search }: { children: React.ReactNode; to: string; search?: unknown }) =>
    <a href={to} data-search={JSON.stringify(search)}>{children}</a>,
}));

beforeEach(() => {
  Object.assign(FakeElement.prototype, { getContext: () => null });
});

function invoice(suffix: string) {
  const source_id = `22222222-2222-4222-8222-222222222${suffix}`;
  return { id: `erp_record:${source_id}`, kind: "erp_record", source_id, type: "erp_record", label: `INV-2026-${suffix}`, degree: 1 };
}
const center = invoice("011");
const related = invoice("001");
const empty = { nodes: [], edges: [], total: 97 };
const graph = { ...empty, nodes: [center, related, invoice("030")] };
const detail = (item: typeof center) => ({
  node: { ...item, title: item.label, href: "/finance", acl_badge: "module_scoped" },
  chunks: [], incoming: [], outgoing: [],
  vector_neighbors: [{ ...related, node_id: related.id, title: "Earlier label" }],
});

async function library(locale: string, neighbour: () => Response | Promise<Response>) {
  const ui = await mountAiPage(<KnowledgePage />, url => {
    if (url.includes("/categories")) return json({ categories: [{ id: "erp_entities", items: [], total_sources: 3 }] });
    if (url.includes("/library/graph?")) return json(graph);
    if (url.includes("/library/node?")) return url.endsWith(center.source_id) ? json(detail(center)) : neighbour();
    return json({ status: { state: "ready", files: [] } });
  }, () => window.localStorage.setItem("obserp:locale", locale));
  await ui.click("library-tab-graph");
  await ui.click("library-shelf-rail-erp_entities");
  await settle();
  return ui;
}

const buttons = (el: FakeElement) => elements(el).filter(child => child.nodeName === "BUTTON");

it.each(["th", "en"])("distinguishes ERP graph focus and inspected neighbour, including Ask and module destination (%s)", async locale => {
  const th = locale === "th";
  const ui = await library(locale, () => json(detail(related)));
  const search = ui.get("df-graph-search");
  await fire(search, "onChange", { target: { value: center.label } });
  await fire(search.parentNode as FakeElement, "onSubmit", { preventDefault() {} });
  const panel = ui.get("df-graph-panel");
  expect(panel.textContent).toContain(th ? "โหนดที่เลือกในกราฟ" : "Graph focus");
  expect(panel.textContent).toContain(center.label);
  await ui.click("inspector-tab-vectors");
  await ui.click(buttons(ui.get("inspector-vector-neighbors"))[0]);
  const inspector = ui.get("library-inspector");
  expect(inspector.textContent).toContain(th ? "กำลังดูรายละเอียด" : "Inspecting");
  expect(inspector.textContent).not.toContain(center.label);
  expect(ui.get("df-graph-panel").textContent).toContain(center.label);
  expect(ui.get("inspector-ask-ai").textContent).toContain(th ? `ถาม AI เกี่ยวกับ ${related.label}` : `Ask AI about ${related.label}`);
  const prompts: string[] = [];
  ui.win.addEventListener("obserp:ask-ai", e => prompts.push((e as CustomEvent).detail.prompt));
  await ui.click("inspector-ask-ai");
  expect(prompts).toEqual([expect.stringContaining(related.label)]);
  expect(prompts[0]).not.toContain(center.label);
  const link = elements(inspector).find(el => el.nodeName === "A")!;
  expect(link.getAttribute("href")).toBe("/finance");
  expect(link.hasAttribute("data-search")).toBe(false);
  expect(link.textContent).toContain(th ? "รายการ" : "list");
  expect(link.textContent).toContain(th ? "การเงินและบัญชี" : "Finance & Ledger");
  expect(link.textContent).toContain(related.label);
  const canvas = ui.get("df-graph-canvas");
  // @ts-expect-error The fake DOM can dispatch keyboard events but its handler union omits them.
  await fire(canvas, "onKeyDown", { key: "Escape", preventDefault() {} });
  expect(ui.find("df-graph-panel")).toBeNull();
  expect(ui.get("inspector-ask-ai").textContent).toContain(related.label);
  await ui.click("library-inspector-close");
  expect(ui.find("library-inspector")).toBeNull();
});

it("shows full ERP labels as buttons, narrows the list while typing and discards late details across shelves", async () => {
  let resolve!: (res: Response) => void;
  const ui = await library("en", () => new Promise(done => { resolve = done; }));
  const list = ui.get("df-graph-plain");
  expect(buttons(list)).toHaveLength(3);
  await fire(ui.get("df-graph-search"), "onChange", { target: { value: " inv-2026-0" } });
  expect(buttons(list)).toHaveLength(3);
  await fire(ui.get("df-graph-search"), "onChange", { target: { value: "001" } });
  expect(buttons(list)).toHaveLength(1);
  const choice = buttons(list)[0];
  expect(choice.textContent).toContain(related.label);
  expect(choice.style.overflowWrap).toBe("anywhere");
  choice.focus();
  await ui.click(choice);
  expect(choice.getAttribute("aria-current")).toBe("true");
  expect(ui.get("df-graph-panel").textContent).toContain(related.label);
  expect(ui.find("inspector-ask-ai")).toBeNull();
  // @ts-expect-error The fake DOM dispatches the list's delegated keyboard handler directly.
  await fire(list, "onKeyDown", { key: "Escape", preventDefault() {} });
  expect(ui.find("df-graph-panel")).toBeNull();
  expect(ui.find("library-inspector")).toBeNull();
  expect(choice.ownerDocument?.activeElement === ui.get("df-graph-canvas")).toBe(true);
  await ui.click(choice);
  await ui.click("library-shelf-all");
  await act(async () => resolve(json(detail(related))));
  await settle();
  expect(ui.find("library-inspector")).toBeNull();
  expect(ui.find("df-graph-panel")).toBeNull();
  expect(ui.fetcher.mock.calls.filter(([url]) => url.includes("/library/node?")).map(([url]) => url))
    .toEqual([`/api/v2/library/node?kind=erp_record&id=${related.source_id}`]);
});

it("keeps the inspected reference but hides a module destination outside this member's routes", async () => {
  const ui = await mountAiPage(
    <AuthContext.Provider value={{
      status: "authenticated", ready: true, session: { authenticated: true, role: "member", permissions: ["kb:ask"] },
      signOut: async () => {}, landing: false, clearLanding: () => {},
    }}>
      <LibraryInspectorDrawer target={{ kind: "erp_record", id: center.source_id }} allItems={[]} canReindex={false}
        onSelect={vi.fn()} onClose={vi.fn()} />
    </AuthContext.Provider>, () => json(detail(center)));
  expect(ui.get("inspector-ask-ai").textContent).toContain(center.label);
  expect(ui.get("inspector-overview").textContent).toContain("เปิดต้นทางไม่ได้");
  expect(elements(ui.container).some(el => el.nodeName === "A")).toBe(false);
});

it.each(["th", "en"])("distinguishes loading, failed, empty and filtered Ops graphs and recovers in place (%s)", async locale => {
  const th = locale === "th";
  let fail!: (r: Response) => void;
  const responses = [new Promise<Response>(resolve => { fail = resolve; }), json(empty), json(graph)];
  const ui = await mountAiPage(<DataFactoryGraphView />, () => responses.shift()!,
    () => window.localStorage.setItem("obserp:locale", locale));
  const status = () => ui.get("df-graph-status").textContent;
  expect(status()).toContain(th ? "กำลังโหลด" : "Loading");
  await act(async () => fail(json({ error: "private" }, 503)));
  await settle();
  expect(status()).toContain(th ? "โหลดกราฟไม่สำเร็จ" : "Could not load");
  expect(status()).not.toContain("private");
  await ui.click("df-graph-retry");
  expect(status()).toContain(th ? "ไม่มีโหนดในกราฟ Ops" : "No nodes in this Ops graph");
  expect(status()).not.toContain("97");
  expect(ui.find("df-graph-retry")).toBeNull();
  expect(ui.find("df-graph-search")).toBeNull();
  expect(ui.find("df-graph-plain")).toBeNull();
  expect(ui.find("df-graph-legend")).toBeNull();
  expect(ui.container.textContent).not.toContain(th ? "ดูทั้งกราฟ" : "Fit all");
  const canvas = ui.get("df-graph-canvas");
  const field = canvas.parentNode as FakeElement;
  expect(field.hasAttribute("hidden")).toBe(true);
  await ui.click("df-graph-reload");
  expect(ui.get("df-graph-canvas") === canvas).toBe(true);
  expect(field.hasAttribute("hidden")).toBe(false);
  await ui.click("df-graph-type-erp_record");
  expect(status()).toContain(th ? "ตัวกรอง" : "filters");
  expect(ui.find("df-graph-reload")).toBeNull();
  expect(field.hasAttribute("hidden")).toBe(true);
  await ui.click("df-graph-reset");
  expect(field.hasAttribute("hidden")).toBe(false);
  expect(ui.get("df-graph-type-erp_record").getAttribute("aria-pressed")).toBe("true");
  await fire(ui.get("df-graph-search"), "onChange", { target: { value: "011" } });
  expect(buttons(ui.get("df-graph-plain"))[0].textContent).toContain(center.label);
  expect(ui.fetcher.mock.calls.map(([url]) => url)).toEqual(Array(3).fill("/api/v2/ai/data-factory/graph/view"));
});

it("draws recovered nodes on the observed canvas and disconnects when leaving the graph", async () => {
  const disconnect = vi.fn();
  let resize!: () => void;
  vi.stubGlobal("ResizeObserver", class {
    constructor(callback: () => void) { resize = callback; }
    observe() {}
    disconnect = disconnect;
  });
  const noop = () => {};
  const ctx = {
    createRadialGradient: () => ({ addColorStop: noop }), measureText: () => ({ width: 90 }),
    setTransform: noop, fillRect: noop, beginPath: noop, fill: noop, stroke: noop, drawImage: noop, strokeText: noop, fillText: vi.fn(),
  };
  Object.assign(FakeElement.prototype, {
    getContext(this: FakeElement) {
      if (!this.hasAttribute("data-testid")) return null;
      Object.assign(this, { dataset: {} });
      return ctx;
    },
  });
  const responses = [empty, graph];
  const ui = await mountAiPage(<KnowledgePage />, url => {
    if (url.includes("/library/graph?")) return json(responses.shift());
    return url.includes("/categories") ? json({ categories: [] }) : json({ status: { state: "ready", files: [] } });
  }, () => vi.stubGlobal("requestAnimationFrame", () => 1));
  await ui.click("library-tab-graph");
  await settle();
  const canvas = ui.get("df-graph-canvas");
  await ui.click("df-graph-reload");
  Object.assign(canvas.parentNode!, { clientWidth: 600, clientHeight: 480 });
  resize();
  expect(ctx.fillText.mock.calls.some(([label]) => label === center.label)).toBe(true);
  expect(disconnect).not.toHaveBeenCalled();
  await ui.click("library-tab-bookshelf");
  expect(disconnect).toHaveBeenCalledOnce();
});

it("keeps empty library guidance and reload scoped to the current shelf", async () => {
  const ui = await mountAiPage(<DataFactoryGraphView source="library" category="erp_entities" />, () => json(empty),
    () => window.localStorage.setItem("obserp:locale", "en"));
  expect(ui.get("df-graph-status").textContent).toContain("No nodes in this library graph");
  expect(ui.container.textContent).not.toContain("Ops");
  await ui.click("df-graph-reload");
  expect(ui.fetcher).toHaveBeenCalledTimes(2);
  for (const [url] of ui.fetcher.mock.calls) {
    expect(url).toContain("/library/graph?");
    expect(url).toContain("category=erp_entities");
  }
});
