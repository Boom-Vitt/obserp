import { expect, it, vi } from "vitest";
import KnowledgePage from "../components/ai/KnowledgePage";
import { DataFactoryPage } from "../routes/workspace/DataFactoryPage";
import { DataFactoryGraphView } from "../components/ai/DataFactoryGraphView";
import DataFactoryPanel from "../components/ai/DataFactoryPanel";
import { elements, json, mountAiPage } from "./mountAiPage";
import { FakeElement, fire } from "./fakeDom";

vi.mock("../lib/theme", () => ({ useTheme: () => ({ resolvedTheme: "light" }) }));
vi.mock("@tanstack/react-router", async (original) => ({
  ...(await original<typeof import("@tanstack/react-router")>()),
  Link: ({ children }: { children: React.ReactNode }) => <a>{children}</a>,
  useNavigate: () => vi.fn(),
}));

Object.assign(FakeElement.prototype, { getContext: () => null });

const status = { files: [], state: "ready", documents: 0, done: 0, total: 0 };

it("upload retries a failed knowledge load, opens the picker and releases it after failure", async () => {
  let attempts = 0;
  const { get, click, find } = await mountAiPage(<KnowledgePage />, (url, init) => {
    if (url.includes("/knowledge")) return init?.method === "POST" || !attempts++ ? json({}, 503) : json({ status });
    return json({ categories: [] });
  });
  expect(find("knowledge-problem")).toBeTruthy();
  await click("library-upload-toggle");
  expect(get("library-upload-toggle").getAttribute("aria-expanded")).toBe("true");
  const pick = vi.fn();
  Object.assign(get("knowledge-file-input"), { click: pick });
  await click("knowledge-pick");
  expect(pick).toHaveBeenCalledOnce();
  await fire(get("knowledge-file-input"), "onChange", { currentTarget: { files: [new File(["note"], "note.txt")] } });
  expect(get("knowledge-pick").hasAttribute("disabled")).toBe(false);
  await click("library-upload-toggle");
  expect(get("library-upload-toggle").getAttribute("aria-expanded")).toBe("false");
  await click("library-tab-graph");
  expect(find("library-graph-pane")).toBeTruthy();
  await click("library-tab-bookshelf");
  expect(find("library-bookshelf")).toBeTruthy();
});

const change = (el: FakeElement, value: string) => fire(el, "onChange", { target: { value } });

it("retries the graph, filters, flies to, expands, fits and closes a node", async () => {
  let loads = 0;
  const graph = { nodes: [{ id: "n", type: "document", label: "Handbook", kind: "file", degree: 1 }], edges: [], total_nodes: 1 };
  const { get, click, find, container } = await mountAiPage(<DataFactoryGraphView />, () => loads++ ? json(graph) : json({}, 503));
  await click("df-graph-retry");
  await click("df-graph-type-document");
  expect(get("df-graph-type-document").getAttribute("aria-pressed")).toBe("false");
  await click("df-graph-type-document");
  await change(get("df-graph-search"), "hand");
  await click("df-graph-search-go");
  expect(get("df-graph-panel").textContent).toContain("Handbook");
  await click("df-graph-expand");
  expect(loads).toBe(3);
  await click(elements(container).find(el => el.nodeName === "BUTTON" && /Fit all|ดูทั้งกราฟ/.test(el.textContent))!);
  await click(elements(get("df-graph-panel")).find(el => el.nodeName === "BUTTON" && el.hasAttribute("aria-label"))!);
  expect(find("df-graph-panel")).toBeNull();
});

it("refreshes failed ERP data, filters live sources, and releases record, export and undo on failure", async () => {
  const commands: string[] = [];
  let datasets = 0;
  const runs = [{ id: "a", dataset: "vendor", counts: { cleaned: 1 } }];
  const { container, click, find } = await mountAiPage(<DataFactoryPage embedded />, (url, init) => {
    if (url.endsWith("/runs")) return json({ runs, can_manage: true });
    if (url.includes("/dataset")) return datasets++ ? json({ runs, fields: {}, rows: [{ run: "a", dataset: "vendor", data: {}, modeled: {} }] }) : json({}, 503);
    if (url.endsWith("/command")) { commands.push(JSON.parse(String(init?.body)).command); return json({}, 503); }
    return json({ items: [] });
  });
  const button = (re: RegExp) => elements(container).find(el => el.nodeName === "BUTTON" && re.test(el.textContent))!;
  expect(find("df-lineage-error")).toBeTruthy();
  await click(button(/Refresh data|อ่านข้อมูลใหม่/));
  expect(find("df-lineage-error")).toBeNull();
  expect(datasets).toBe(2);
  await click(button(/Attention only|เฉพาะต้องตรวจ/));
  expect(elements(container).filter(el => el.nodeName === "A")).toHaveLength(0);
  await change(elements(container).find(el => el.nodeName === "TEXTAREA")!, "2026-11-25 09:00 Author: message");
  for (const re of [/Record Run|บันทึกชุดนำเข้า/, /JSONL/, /Undo|Revert|ยกเลิก|ย้อน/]) {
    await click(button(re));
    expect(button(re).hasAttribute("disabled")).toBe(false);
  }
  expect(commands).toEqual(["record", "export", "undo"]);
});

it("switches factory tabs, releases collect/export and lets an identical failed search retry", async () => {
  const overview = {
    platform: "darwin", agents: [], recent: [], pairs: 0, messages: 0, sessions: 0, media_count: 0,
    profile: { ocr_pairs: 0, ocr_test: 0 }, train_pairs: 0, brief_pairs: 0, recommendations: [],
    excluded: ["private"], mcp_clients: [{ key: "test-client", name: "Test client", installed: true }],
  };
  let searches = 0;
  const { get, click, container, fetcher } = await mountAiPage(<DataFactoryPanel />, url => {
    if (url.includes("/search?")) return searches++ ? json({ hits: [] }) : json({}, 503);
    if (url.endsWith("/collect")) return json({ overview, collect: { sources: [] } });
    return json({}, 503);
  }, client => {
    client.setQueryData(["ai", "status"], { data_factory_enabled: true });
    client.setQueryData(["ai", "data-factory", "overview"], overview);
  });
  for (const tab of ["graph", "pipeline", "roles", "advisor", "overview", "assistant"]) {
    await click("df-tab-" + tab);
    expect(get("df-tab-" + tab).getAttribute("aria-selected")).toBe("true");
  }
  for (const name of ["collect", "export"]) {
    await click("df-" + name + "-btn");
    expect(fetcher.mock.calls.some(([url]) => url.endsWith("/" + name))).toBe(true);
    expect(get("df-" + name + "-btn").hasAttribute("disabled")).toBe(false);
  }
  expect(container.textContent).not.toMatch(/Scanning sessions|กำลังค้นหา JSONL/);
  await change(elements(get("df-search-submit").parentNode!).find(el => el.nodeName === "INPUT")!, "vendor");
  await click("df-search-submit");
  await click("df-search-submit");
  expect(searches).toBe(2);

  const controls = elements(container);
  const file = controls.find(el => el.nodeName === "INPUT" && el.getAttribute("accept")?.includes(".zip"))!;
  await fire(file, "onChange", { target: { files: [new File(["[]"], "chat.json")] } });
  expect(file.hasAttribute("disabled")).toBe(false);
  expect(fetcher.mock.calls.some(([url]) => url.endsWith("/import"))).toBe(true);
  for (const el of controls) {
    if (el.nodeName === "TEXTAREA") await change(el, "sample text");
    if (el.getAttribute("placeholder")?.startsWith("~/")) await change(el, "~/sample");
  }
  for (const [label, endpoint] of [
    [/Finder/, "reveal"], [/Index Folder|ทำดัชนี OCR/, "ocr"], [/Save to Store|บันทึกเข้า Data Factory/, "log"],
    [/Exclude$|ยกเว้นโฟลเดอร์/, "exclude"], [/^Remove$|^นำออก$/, "exclude"],
    [/Connect All Detected|เชื่อมต่อทั้งหมดที่ตรวจพบ/, "mcp"], [/^Connect$|^เชื่อมต่อ$/, "mcp"],
  ] as const) {
    const button = elements(container).find(el => el.nodeName === "BUTTON" && label.test(el.textContent.trim()));
    expect(button, endpoint).toBeTruthy();
    const before = fetcher.mock.calls.length;
    await click(button!);
    expect(fetcher.mock.calls.slice(before).some(([url]) => url.endsWith("/" + endpoint))).toBe(true);
    expect(button!.hasAttribute("disabled")).toBe(false);
  }
});

it("recovers a failed shelf request and opens filtered documents, search, graph, and advanced tools", async () => {
  let attempts = 0;
  const { click, get, find, fetcher } = await mountAiPage(<KnowledgePage />, url => {
    if (url.includes("/categories")) return attempts++ ? json({ categories: [{ id: "docs", title_th: "Docs", title_en: "Docs", items: [] }] }) : json({}, 503);
    if (url.includes("/search?")) return json({ hits: [] });
    if (url.includes("/graph")) return json({ nodes: [], edges: [] });
    if (url.endsWith("/status")) return json({ data_factory_enabled: false });
    if (url.includes("/dataset")) return json({ rows: [], fields: {}, runs: [] });
    return json({ status });
  });
  await click("library-retry");
  await click("library-shelf-filter-docs");
  expect(get("library-docs-list").textContent).toContain("Docs");
  await click("library-shelf-filter-docs");
  expect(get("library-shelf-filter-docs").getAttribute("aria-pressed")).toBe("false");
  await click("library-shelf-filter-docs");
  await click("library-tab-graph");
  expect(get("library-graph-pane")).toBeTruthy();
  expect(find("library-shelf-list")).toBeNull();
  expect(get("library-shelf-rail-docs").getAttribute("class")).toContain("is-active");
  await click("library-shelf-all");
  await click("library-tab-bookshelf");
  expect(find("library-shelf-rail")).toBeNull();
  expect(get("library-shelf-filter-docs").getAttribute("aria-pressed")).toBe("false");
  await click("library-shelf-graph-docs");
  expect(get("library-graph-pane")).toBeTruthy();
  expect(get("library-shelf-rail-docs").getAttribute("class")).toContain("is-active");
  await change(get("knowledge-search-input"), "leave");
  await click("knowledge-search-btn");
  expect(fetcher.mock.calls.some(([url]) => url.includes("/knowledge/search?q=leave"))).toBe(true);
  const advanced = get("knowledge-advanced");
  await fire(advanced, "onToggle", { currentTarget: { open: true } });
  const tabs = elements(advanced).filter(el => el.getAttribute("role") === "tab");
  expect(tabs).toHaveLength(3);
  for (const tab of tabs) {
    await click(tab);
    expect(tab.getAttribute("aria-selected")).toBe("true");
  }
});

it("rechecks a missing factory status without enabling an unbound workspace", async () => {
  let calls = 0;
  const { click, find } = await mountAiPage(<DataFactoryPanel />, () => calls++ ? json({ data_factory_enabled: false }) : json({}));
  await click("df-status-retry");
  expect(calls).toBe(2);
  expect(find("df-status-retry")).toBeNull();
  expect(find("df-tabs")).not.toBeNull();
  for (const tab of ["inbox", "connectors", "benchmarks"]) expect(find("df-tab-" + tab)).not.toBeNull();
  expect(find("df-collect-btn")?.hasAttribute("disabled")).toBe(true);
  expect(find("df-tab-pipeline")).toBeNull();
});
