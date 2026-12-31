import { act, useState } from "react";
import { expect, it, vi } from "vitest";
import { LibraryInspectorDrawer, useDismissedLinks, type LibraryInspectorTarget } from "../components/ai/LibraryInspectorDrawer";
import type { LibraryItem } from "../lib/libraryApi";
import { fire, settle, type FakeElement } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

function item(n: number, title: string, kind: LibraryItem["kind"] = "knowledge_note"): LibraryItem {
  const id = `11111111-1111-4111-8111-11111111111${n}`;
  return { id, kind, node_id: `${kind}:${id}`, title, subtitle: "private-subtitle", category: "hidden-category",
    acl_badge: "internal", embedded: false, chunk_count: 0, updated_at: "" };
}
const source = item(1, "Starting note");
const next = item(2, "Other note");
const first = item(3, "คู่มือ [A+B] <Guide>");
const twin = item(4, first.title, "kb_article");
const items = [source, next, first, twin];
const nodeKey = ["library", "node", source.kind, source.id];
const edge = (target: LibraryItem, manual: boolean) => ({
  node_id: target.node_id, kind: target.kind, source_id: target.id, label: target.title,
  relation: "references", manual, link_id: manual ? "manual-link" : "note-link",
});
function detail(target: LibraryItem, editable: boolean, linked = false) {
  return {
    node: { ...target, id: target.node_id, source_id: target.id, can_edit_links: editable },
    chunks: [], vector_neighbors: [],
    outgoing: linked ? [edge(next, false)] : [], incoming: linked ? [edge(twin, true)] : [],
  };
}

async function open({ locale = "en", editable = true, linked = false, post = () => json({ link: { id: "new" } }) }:
  { locale?: string; editable?: boolean; linked?: boolean; post?: () => Response | Promise<Response> } = {}) {
  let replace!: (items: LibraryItem[]) => void;
  let inspect!: (target: LibraryInspectorTarget | null) => void;
  function Inspector() {
    const [target, select] = useState<LibraryInspectorTarget | null>(source);
    const dismissedLinks = useDismissedLinks(!!target);
    const [loaded, setLoaded] = useState(items);
    replace = setLoaded;
    inspect = select;
    return target && <LibraryInspectorDrawer key={`${target.kind}:${target.id}`} target={target} allItems={loaded}
      dismissedLinks={dismissedLinks} canReindex={false} onSelect={select} onClose={() => select(null)} />;
  }
  const ui = await mountAiPage(<Inspector />, (url, init) => {
    if (url === "/api/v2/library/links" && init?.method === "POST") return post();
    const target = items.find(it => url === `/api/v2/library/node?kind=${it.kind}&id=${it.id}`);
    if (!target) throw new Error("Unexpected request");
    return json(detail(target, editable, linked));
  }, client => {
    window.localStorage.setItem("obserp:locale", locale);
    client.setQueryData(["library", "graph"], { nodes: [{ id: source.node_id, degree: 10 }] });
  });
  await ui.click("inspector-tab-relations");
  const form = () => ui.get("inspector-connect-form");
  const select = (i: number) => elements(form()).filter(el => el.nodeName === "SELECT")[i];
  const change = (el: FakeElement, value: string) => fire(el, "onChange", { target: { value } });
  return {
    ...ui, form, select,
    visit: async (target: LibraryItem) => {
      await act(async () => inspect(target));
      await settle();
      await ui.click("inspector-tab-relations");
    },
    load: async (list: LibraryItem[]) => act(async () => replace(list)),
    filter: (value: string) => change(ui.get("inspector-target-search"), value),
    choose: (it: LibraryItem) => change(select(1), it.node_id),
    options: () => elements(select(1)).map(el => el.textContent).slice(1),
    disabled: () => ui.get("inspector-connect-btn").hasAttribute("disabled"),
    writes: () => ui.fetcher.mock.calls.filter(([, init]) => init?.method === "POST"),
    jump: async () => {
      await ui.click(elements(ui.get("inspector-relations")).find(el => el.nodeName === "BUTTON" && el.textContent.includes(next.title))!);
      await ui.click("inspector-tab-relations");
    },
  };
}

it.each(["th", "en"])("explains structural connections separately from the returned directions (%s)", async locale => {
  const ui = await open({ locale });
  const text = ui.get("inspector-relations").textContent;
  expect(text).toContain(locale === "th" ? "เชื่อมออก (0)" : "Outgoing (0)");
  expect(text).toContain(locale === "th" ? "เชื่อมเข้า (0)" : "Incoming (0)");
  expect(text).not.toContain("(10)");
  expect(text).toContain(locale === "th" ? "หมวดหมู่" : "categories");
  expect(text).toContain(locale === "th" ? "ลิงก์ระหว่างบันทึก" : "links between notes");
  const explanation = elements(ui.get("inspector-relations")).find(el => el.nodeName === "P");
  expect(explanation?.textContent).toEqual(locale === "th"
    ? "กราฟอาจนับการเชื่อมโยงกับหมวดหมู่ แผนก หรือรายการที่ใช้แท็กเดียวกันด้วย แท็บนี้แสดงเฉพาะลิงก์ขาออกและขาเข้าที่โหลดได้ ทั้งลิงก์ที่สร้างเองและลิงก์ระหว่างบันทึก จึงอาจมียอดต่างกัน"
    : "The graph can also count connections to categories, departments and items with shared tags. This tab shows only the incoming and outgoing manual links and links between notes returned for this item, so the counts can differ.");
});

it.each(["th", "en"])("filters only loaded titles, keeps duplicates literal and never submits on Enter or clear (%s)", async locale => {
  const ui = await open({ locale });
  const th = locale === "th";
  const search = ui.get("inspector-target-search");
  expect(search).toHaveProperty("type", "search");
  expect(ui.form().contains(search)).toBe(false);
  expect(search.getAttribute("aria-label")).toBe(th ? "ค้นหาปลายทางตามชื่อ" : "Search targets by title");
  const hint = elements(ui.container).find(el => el.getAttribute("id") === search.getAttribute("aria-describedby"));
  expect(hint?.textContent).toContain(th ? "โหลดแล้ว" : "already loaded");
  expect(ui.options()).toEqual([next.title, first.title, twin.title]);
  const memory = [...ui.memory];
  const keys = () => ui.client.getQueryCache().getAll().map(q => q.queryKey);
  const before = keys();
  for (const value of [source.title, first.id, first.subtitle!, first.category, "not loaded"]) {
    await ui.filter(value);
    expect(ui.options()).toEqual([]);
    expect(ui.disabled()).toBe(true);
    expect(ui.get("inspector-relations").textContent).toContain(th ? "ไม่พบชื่อ" : "No matching titles");
  }
  await ui.filter("  [a+b] <guIDE> ");
  expect(ui.options()).toEqual([first.title, twin.title]);
  await ui.choose(twin);
  await ui.filter("คู่มือ");
  expect(ui.disabled()).toBe(false);
  const preventDefault = vi.fn();
  // @ts-expect-error The shared fake DOM omits keyboard events from its handler union.
  await fire(search, "onKeyDown", { key: "Enter", preventDefault });
  expect(preventDefault).toHaveBeenCalled();
  await ui.filter("Other");
  expect(ui.options()).toEqual([next.title]);
  expect(ui.disabled()).toBe(true);
  await fire(ui.form(), "onSubmit", { preventDefault() {} });
  await ui.filter("no results");
  expect(ui.get("inspector-target-clear").getAttribute("aria-label")).toBe(th ? "ล้างคำค้นหาปลายทาง" : "Clear target search");
  await ui.click("inspector-target-clear");
  expect(ui.options()).toEqual([next.title, first.title, twin.title]);
  expect(ui.disabled()).toBe(true);
  expect(ui.get("inspector-relations").textContent).not.toContain(th ? "ไม่พบชื่อ" : "No matching titles");
  expect(ui.fetcher).toHaveBeenCalledTimes(1);
  expect([...ui.memory]).toEqual(memory);
  expect(keys()).toEqual(before);
});

it("drops a withdrawn selection permanently and checks membership on submit", async () => {
  const ui = await open();
  await ui.choose(twin);
  await ui.load([source, first]);
  expect(ui.disabled()).toBe(true);
  await fire(ui.form(), "onSubmit", { preventDefault() {} });
  await ui.load(items);
  expect(ui.disabled()).toBe(true);
  await ui.choose(source);
  await fire(ui.form(), "onSubmit", { preventDefault() {} });
  await ui.load([source]);
  expect(ui.get("inspector-relations").textContent).toContain("No targets in the loaded items");
  expect(ui.writes()).toEqual([]);
});

it("forgets a destination on permission loss and on source navigation", async () => {
  const ui = await open({ linked: true });
  await ui.choose(first);
  for (const allowed of [false, true]) {
    await act(async () => { ui.client.setQueryData(nodeKey, detail(source, allowed, true)); });
    await settle();
    expect(Boolean(ui.find("inspector-connect-form"))).toBe(allowed);
  }
  expect(ui.disabled()).toBe(true);
  await ui.choose(first);
  await ui.jump();
  expect(ui.get("library-inspector").textContent).toContain(next.title);
  expect(ui.disabled()).toBe(true);
  expect(ui.writes()).toEqual([]);
});

it("allows read-only browsing of returned note and manual links without edit or reindex controls", async () => {
  const ui = await open({ editable: false, linked: true });
  const panel = ui.get("inspector-relations");
  expect(panel.textContent).toContain("Outgoing (1)");
  expect(panel.textContent).toContain("Incoming (1)");
  expect(elements(panel).filter(el => el.nodeName === "BUTTON")).toHaveLength(2);
  expect(ui.find("inspector-connect-form")).toBeNull();
  expect(ui.find("inspector-target-search")).toBeNull();
  await ui.jump();
  expect(ui.fetcher.mock.calls.at(-1)?.[0]).toContain(next.id);
  await ui.click("inspector-tab-vectors");
  expect(ui.find("inspector-reindex")).toBeNull();
  expect(ui.writes()).toEqual([]);
});

it("submits precisely the chosen duplicate once and rejects concurrent submits even after reopening Links", async () => {
  let finish!: (res: Response) => void;
  const ui = await open({ linked: true, post: () => new Promise(resolve => { finish = resolve; }) });
  expect(elements(ui.get("inspector-relations")).filter(el => el.getAttribute("aria-label")?.startsWith("Unlink ")).map(el => el.getAttribute("aria-label")))
    .toEqual([`Unlink ${twin.title}`]);
  expect(elements(ui.select(0)).map(el => el.getAttribute("value"))).toEqual(["related", "references", "supersedes", "derived_from", "applies_to"]);
  await fire(ui.select(0), "onChange", { target: { value: "derived_from" } });
  await ui.choose(first);
  await ui.choose(twin);
  expect(ui.writes()).toEqual([]);
  const form = ui.form();
  const key = Object.keys(form).find(k => k.startsWith("__reactProps$"))!;
  const { onSubmit } = (form as unknown as Record<string, { onSubmit: (e: { preventDefault(): void }) => void }>)[key];
  await act(async () => { onSubmit({ preventDefault() {} }); onSubmit({ preventDefault() {} }); });
  await settle();
  expect(ui.writes()).toHaveLength(1);
  expect(ui.disabled()).toBe(true);
  await fire(ui.form(), "onSubmit", { preventDefault() {} });
  await ui.click("inspector-tab-overview");
  await ui.click("inspector-tab-relations");
  expect(ui.select(1).hasAttribute("disabled")).toBe(true);
  await fire(ui.form(), "onSubmit", { preventDefault() {} });
  expect(ui.writes()).toHaveLength(1);
  const [[url, init]] = ui.writes();
  expect(url).toBe("/api/v2/library/links");
  expect(JSON.parse(String(init?.body))).toEqual({
    src_kind: source.kind, src_id: source.id, dst_kind: twin.kind, dst_id: twin.id, relation: "derived_from",
  });
  await act(async () => finish(json({ link: { id: "created" } })));
  await settle();
  expect(ui.disabled()).toBe(true);
});

it("shows a safe error, retries only by click and clears the successful selection", async () => {
  const post = vi.fn().mockReturnValueOnce(json({ error: "private-error" }, 409)).mockReturnValueOnce(json({ link: { id: "ok" } }));
  const ui = await open({ post });
  await ui.choose(next);
  await ui.click("inspector-connect-btn");
  expect(ui.get("inspector-notice").textContent).toContain("Could not create link");
  expect(ui.container.textContent).not.toContain("private-error");
  expect(ui.disabled()).toBe(false);
  expect(post).toHaveBeenCalledTimes(1);
  await ui.click("inspector-connect-btn");
  expect(post).toHaveBeenCalledTimes(2);
  expect(ui.get("inspector-notice").textContent).toContain("Relationship linked");
  expect(ui.disabled()).toBe(true);
});

it("discards pending edit feedback after losing permission", async () => {
  let finish!: (res: Response) => void;
  const ui = await open({ post: () => new Promise(resolve => { finish = resolve; }) });
  await ui.choose(next);
  await ui.click("inspector-connect-btn");
  await act(async () => { ui.client.setQueryData(nodeKey, detail(source, false)); });
  await settle();
  expect(ui.find("inspector-connect-form")).toBeNull();
  await act(async () => finish(json({ error: "forbidden" }, 403)));
  await settle();
  expect(ui.find("inspector-notice")?.textContent).toBeUndefined();
  expect(ui.writes()).toHaveLength(1);
});

it.each([200, 409])("isolates late %i from the next source while refreshing the original success", async status => {
  let finish!: (res: Response) => void;
  const ui = await open({ linked: true, post: () => new Promise(resolve => { finish = resolve; }) });
  const invalidate = vi.spyOn(ui.client, "invalidateQueries");
  await ui.choose(twin);
  await ui.click("inspector-connect-btn");
  await ui.jump();
  await ui.choose(first);
  await act(async () => finish(json(status === 200 ? { link: { id: "ok" } } : { error: "duplicate_link" }, status)));
  await settle();
  expect(ui.find("inspector-notice")?.textContent).toBeUndefined();
  expect(ui.disabled()).toBe(false);
  expect(ui.writes()).toHaveLength(1);
  expect(invalidate.mock.calls.map(([filter]) => filter?.queryKey)).toEqual(status === 200
    ? [nodeKey, ["library", "graph"], ["library", "categories"]] : []);
  await ui.visit(source);
  expect(ui.find("inspector-notice")?.textContent).toBeUndefined();
});

async function pendingLink(locale = "en") {
  let finish!: (res: Response) => void;
  const post = vi.fn().mockImplementationOnce(() => new Promise(resolve => { finish = resolve; }))
    .mockImplementation(() => json({ link: { id: "retry" } }));
  const ui = await open({ locale, linked: true, post });
  await ui.choose(twin);
  await ui.click("inspector-connect-btn");
  return {
    ...ui,
    complete: async (status: number) => {
      await act(async () => finish(json(status === 200 ? { link: { id: "created" } } : { error: "private-error" }, status)));
      await settle();
      expect(ui.container.textContent).not.toContain("private-error");
      expect(ui.writes()).toHaveLength(1);
    },
  };
}

it.each([
  ["tab", "en", 409], ["tab", "th", 200],
  ["source", "th", 409], ["source", "en", 200],
] as const)("reports only the current link after a %s round trip (%s, %i)", async (route, locale, status) => {
  const ui = await pendingLink(locale);
  if (route === "tab") {
    await ui.click("inspector-tab-overview");
    await ui.click("inspector-tab-relations");
  } else {
    await ui.jump();
    expect(ui.select(1).hasAttribute("disabled")).toBe(false);
    await ui.visit(source);
  }
  expect(ui.select(1).hasAttribute("disabled")).toBe(true);
  // Invoke handlers directly despite the disabled controls to check the submit guard and draft ownership.
  await ui.choose(first);
  await fire(ui.form(), "onSubmit", { preventDefault() {} });
  await ui.complete(status);
  expect(ui.disabled()).toBe(false);
  const success = locale === "th" ? "เชื่อมความสัมพันธ์แล้ว" : "Relationship linked.";
  const error = locale === "th" ? "เชื่อมความสัมพันธ์ไม่สำเร็จ ตรวจสอบสิทธิ์หรือรายการซ้ำ" : "Could not create link. Check permissions or duplicates.";
  expect(ui.get("inspector-notice").getAttribute("role")).toBe("status");
  expect(ui.get("inspector-notice").textContent).toBe(status === 200 ? success : error);
  if (status === 409) {
    await ui.choose(twin);
    await ui.click("inspector-connect-btn");
    expect(ui.writes()).toHaveLength(2);
    expect(ui.get("inspector-notice").textContent).toBe(success);
  }
  await ui.jump();
  await ui.visit(source);
  expect(ui.find("inspector-notice")?.textContent).toBeUndefined();
});

it("announces a link result on Overview without waiting for the editor to remount", async () => {
  const ui = await pendingLink();
  await ui.click("inspector-tab-overview");
  await ui.complete(409);
  expect(ui.get("inspector-notice").textContent).toContain("Could not create link");
  expect(ui.fetcher).toHaveBeenCalledTimes(2);
});

it.each([200, 409])("drops a late %i after access loss even when details recover", async status => {
  const ui = await pendingLink();
  await act(async () => { ui.client.setQueryData(nodeKey, detail(source, false)); });
  await settle();
  expect(ui.find("inspector-connect-form")).toBeNull();
  await ui.complete(status);
  await act(async () => { ui.client.setQueryData(nodeKey, detail(source, true)); });
  await settle();
  expect(ui.find("inspector-notice")?.textContent).toBeUndefined();
});

it("removes a link notice on access loss and never replays it on recovery", async () => {
  const ui = await pendingLink();
  await ui.complete(409);
  expect(ui.get("inspector-notice").textContent).toContain("Could not create link");
  for (const allowed of [false, true]) {
    await act(async () => { ui.client.setQueryData(nodeKey, detail(source, allowed)); });
    await settle();
    expect(ui.find("inspector-notice")?.textContent).toBeUndefined();
  }
});

it("does not replay a result that arrived while the inspector was closed", async () => {
  const ui = await pendingLink();
  await ui.click("library-inspector-close");
  await ui.complete(409);
  await ui.visit(source);
  expect(ui.find("inspector-notice")?.textContent).toBeUndefined();
});

it.each(["access", "scope"])("discards a pending result if %s is lost and restored before settlement", async boundary => {
  const ui = await pendingLink();
  if (boundary === "access") {
    for (const allowed of [false, true]) {
      await act(async () => { ui.client.setQueryData(nodeKey, detail(source, allowed)); });
      await settle();
    }
  } else {
    await ui.click("library-inspector-close");
    await ui.visit(source);
  }
  expect(ui.select(1).hasAttribute("disabled")).toBe(true);
  await ui.complete(409);
  expect(ui.find("inspector-notice")?.textContent).toBeUndefined();
  expect(ui.select(1).hasAttribute("disabled")).toBe(false);
});

it.each([200, 409])("isolates a late %i from a new draft after the workspace cache is cleared", async status => {
  const ui = await pendingLink();
  await ui.jump();
  ui.client.clear();
  await ui.visit(source);
  await ui.choose(first);
  await ui.complete(status);
  expect(ui.find("inspector-notice")?.textContent).toBeUndefined();
  expect(ui.disabled()).toBe(false);
});
