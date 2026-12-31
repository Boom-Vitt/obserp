import { act, useState } from "react";
import { expect, it, vi } from "vitest";
import BotInspectorDrawer from "../components/ai/BotInspectorDrawer";
import { botsQueryKey } from "../lib/aiBotsApi";
import { fire, settle, type FakeElement } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

const catalog = [
  { name: "propose_erp_action", capability: "proposal_stage" },
  { name: "list_invoices", capability: "read_only" },
  { name: "future_tool", capability: "future" },
  { name: "save_memory", capability: "memory_write" },
  { name: "other_tool", capability: "other" },
  ...Array.from({ length: 36 }, (_, i) => ({ name: "long_identifier_".repeat(8) + i, capability: "read_only" })),
];
const bot = {
  id: "b", name: "Sample", description: "", icon_key: "bot", soul_md: "", visibility: "private", revision: 7,
  can_manage: true, tools: ["unlisted", "save_memory", "list_invoices"], effective_tools: ["list_invoices"],
  rag_scope: { include_kb: true, include_erp: false, kb_categories: [], kb_department_ids: [] },
};
const key = ["ai-bots", "item", bot.id];
const second = { ...bot, id: "c", name: "Second" };
const secondKey = ["ai-bots", "item", second.id];
const saved = { ...bot, tools: [...bot.tools, "propose_erp_action"], revision: 8 };
const tag = (el: FakeElement, name: string) => elements(el).filter(e => e.tagName === name);

async function mount(locale = "en", canManage = true, tools = catalog) {
  let item = { ...bot, can_manage: canManage };
  let respond!: (response: Response) => void;
  const writes: unknown[] = [];
  function Inspector() {
    const [id, setId] = useState("b");
    return <>
      <button data-testid="switch" onClick={() => setId(id === "b" ? "c" : "b")}>Switch</button>
      <BotInspectorDrawer botId={id} onClose={vi.fn()} />
    </>;
  }
  const ui = await mountAiPage(<Inspector />, (url, init) => {
    if (init?.method && init.method !== "GET") {
      writes.push([init.method, url, JSON.parse(String(init.body))]);
      return new Promise<Response>(resolve => { respond = resolve; });
    }
    if (url.endsWith("/catalog")) return json({ tools, models: [] });
    if (url.endsWith("/models")) return json({ installed: [] });
    return json({ item: url.endsWith("/c") ? second : item });
  }, () => localStorage.setItem("obserp:locale", locale));
  await ui.click("bot-tab-tools");
  const panel = () => ui.get("bot-inspector");
  const rows = () => tag(panel(), "LABEL").filter(l => tag(l, "CODE").length);
  const row = (name: string) => rows().find(l => tag(l, "CODE")[0].textContent === name)!;
  const checkbox = (name: string) => tag(row(name), "INPUT")[0];
  const filter = () => tag(panel(), "SELECT").find(s => tag(s, "OPTION").some(o => o.getAttribute("value") === "all"))!;
  const choose = (value: string) => fire(filter(), "onChange", { target: { value } });
  const status = () => elements(panel()).find(e => e.getAttribute("role") === "status" &&
    !tag(panel(), "DIV").some(d => d.hasAttribute("hidden") && d.contains(e)))?.textContent;
  const finish = async (next: typeof bot, response = json({ item: next })) => {
    item = next;
    await act(async () => respond(response));
    await settle();
  };
  return { ...ui, writes, panel, rows, row, checkbox, filter, choose, status, finish };
}

it.each(["th", "en"])("filters a long mixed catalog locally and keeps its order in %s", async locale => {
  const ui = await mount(locale);
  const th = locale === "th";
  const count = ui.fetcher.mock.calls.length;
  const names = () => ui.rows().map(l => tag(l, "CODE")[0].textContent);
  expect(names()).toEqual(catalog.map(t => t.name));
  expect(ui.filter()).toBeDefined();
  const label = tag(ui.panel(), "LABEL").find(l => l.contains(ui.filter()));
  expect(label?.textContent).toContain(th ? "ประเภทเครื่องมือ" : "Tool type");
  expect(tag(ui.filter(), "OPTION").map(o => o.textContent)).toEqual(th
    ? ["ทั้งหมด", "อ่านข้อมูลเท่านั้น", "แก้ไขความจำ", "เตรียมรายการให้ตรวจสอบ", "ไม่ระบุประเภท"]
    : ["All tools", "Read only", "Change memory", "Prepare proposals", "Unknown capability"]);
  for (const type of ["read_only", "memory_write", "proposal_stage", "unknown", "all"]) {
    await ui.choose(type);
    const expected = catalog.filter(t => type === "all" || (type === "unknown"
      ? ["future", "other"].includes(t.capability) : t.capability === type));
    expect(names()).toEqual(expected.map(t => t.name));
  }
  await ui.click("bot-tab-rag");
  expect(ui.status()).toContain(th ? "เฉพาะคลังความรู้" : "Knowledge base only");
  expect(ui.status()).toContain(th ? "ไม่กรองตามหมวด" : "No category filter");
  expect(ui.status()).toContain(th ? "ไม่กรองตามแผนก" : "No department filter");
  expect(ui.panel().textContent).toContain(th ? "ไม่เพิ่มสิทธิ์" : "does not grant access");
  await ui.click("bot-tab-tools");
  expect(ui.fetcher.mock.calls).toHaveLength(count);
  expect(ui.writes).toEqual([]);
});

it.each(["th", "en"])("distinguishes optimistic checks, confirmation and conflict rollback in %s", async locale => {
  const ui = await mount(locale);
  const th = locale === "th";
  const name = "propose_erp_action";
  const count = ui.fetcher.mock.calls.length;
  expect(ui.panel().textContent).toContain(th ? "บันทึกทันที" : "saved immediately");
  await ui.choose("proposal_stage");
  await fire(ui.checkbox(name), "onChange");
  expect(ui.writes).toEqual([["PATCH", "/api/v2/ai/bots/b", { tools: saved.tools, revision: 7 }]]);
  expect(ui.checkbox(name)).toHaveProperty("checked", true);
  expect(ui.row(name).textContent).toContain(th ? "ต้องยืนยันก่อนทำรายการ" : "Needs confirmation");
  expect(ui.row(name).textContent).not.toContain(th ? "ใช้งานจริง" : "Active");
  expect(ui.status()).toBe(th ? "กำลังบันทึกเครื่องมือ…" : "Saving tools…");
  expect(tag(ui.panel(), "FIELDSET").some(f => f.contains(ui.checkbox(name)) && f.hasAttribute("disabled"))).toBe(true);
  await fire(ui.checkbox(name), "onChange");
  await ui.click("bot-tab-soul");
  expect(ui.status()).toBeUndefined();
  await ui.finish(saved);
  await ui.click("bot-tab-tools");
  expect(ui.status()).toBe(th ? "บันทึกเครื่องมือแล้ว" : "Tools saved.");
  expect(ui.row(name).textContent).toContain(th ? "ยังไม่พร้อมใช้" : "Currently unavailable");
  expect(ui.row("list_invoices").textContent).toContain(th ? "ใช้งานจริง" : "Active");
  expect(ui.fetcher.mock.calls).toHaveLength(count + 2);
  await ui.choose("proposal_stage");
  await fire(ui.checkbox(name), "onChange");
  expect(ui.status()).toBe(th ? "กำลังบันทึกเครื่องมือ…" : "Saving tools…");
  expect(ui.checkbox(name)).toHaveProperty("checked", false);
  await ui.finish(saved, json({ error: "revision_conflict" }, 409));
  expect(ui.checkbox(name)).toHaveProperty("checked", true);
  expect(ui.status() ?? "").not.toMatch(/บันทึกเครื่องมือแล้ว|Tools saved/);
  expect(elements(ui.panel()).find(e => e.getAttribute("role") === "alert")?.textContent)
    .toContain(th ? "มีผู้อื่นแก้ไข" : "Someone else changed");
  expect(ui.writes).toHaveLength(2);
  expect(ui.writes[1]).toEqual(["PATCH", "/api/v2/ai/bots/b", { tools: bot.tools, revision: 8 }]);
  expect(ui.fetcher.mock.calls).toHaveLength(count + 4);
});

it("keeps filtering available for read-only viewers without offering writes or missing groups", async () => {
  const ui = await mount("en", false, catalog.slice(0, 2));
  expect(ui.filter()).toBeDefined();
  expect(tag(ui.filter(), "OPTION").map(o => o.textContent)).toEqual(["All tools", "Read only", "Prepare proposals"]);
  expect(tag(ui.panel(), "FIELDSET").some(f => f.contains(ui.filter()) && f.hasAttribute("disabled"))).toBe(false);
  await ui.choose("read_only");
  const input = ui.checkbox("list_invoices");
  expect(tag(ui.panel(), "FIELDSET").some(f => f.contains(input) && f.hasAttribute("disabled"))).toBe(true);
  await fire(input, "onChange");
  expect(ui.panel().textContent).not.toContain("saved immediately");
  expect(ui.writes).toEqual([]);
});

it("does not transfer an in-flight tool save or its result to another bot", async () => {
  const ui = await mount();
  await fire(ui.checkbox("propose_erp_action"), "onChange");
  await ui.click("switch");
  expect(ui.status() ?? "").not.toMatch(/Saving tools|Tools saved/);
  await ui.finish(saved);
  expect(ui.status() ?? "").not.toMatch(/Tools saved/);
  expect(ui.client.getQueryData(["ai-bots", "item", "c"])).toMatchObject({ id: "c", revision: 7, tools: bot.tools });
  expect(ui.client.getQueryData(key)).toMatchObject(saved);
  expect(ui.writes).toHaveLength(1);
});

it("hides a previous confirmation if refreshing the bot is denied", async () => {
  const ui = await mount();
  await fire(ui.checkbox("propose_erp_action"), "onChange");
  await ui.finish(saved);
  expect(ui.status()).toBe("Tools saved.");
  ui.fetcher.mockResolvedValueOnce(json({ error: "forbidden" }, 403));
  await act(async () => { await ui.client.refetchQueries({ queryKey: key }); });
  await settle();
  expect(ui.panel().textContent).not.toContain("Tools saved.");
});

it("keeps edits locked when returning to a bot before its response arrives", async () => {
  const ui = await mount();
  await fire(ui.checkbox("propose_erp_action"), "onChange");
  await ui.click("switch");
  await ui.click("switch");
  expect(ui.status()).toBe("Saving tools…");
  await fire(ui.checkbox("list_invoices"), "onChange");
  expect(ui.writes).toHaveLength(1);
  await ui.finish(saved);
  expect(ui.status()).toBe("Tools saved.");
});

it("reports a delayed tool error only on the original bot", async () => {
  const ui = await mount();
  await fire(ui.checkbox("save_memory"), "onChange");
  await ui.click("switch");
  await ui.finish(bot, json({ error: "forbidden" }, 403));
  expect(ui.panel().textContent).not.toContain("You do not have permission.");
  expect(ui.client.getQueryData(key)).toMatchObject(bot);
  await ui.click("switch");
  expect(ui.panel().textContent).toContain("You do not have permission.");
  expect(ui.writes).toHaveLength(1);
});

it.each([{ ...bot, can_manage: false }, { ...bot, revision: 9 }])("keeps newer bot data over a late tool response %#", async current => {
  const ui = await mount();
  await fire(ui.checkbox("propose_erp_action"), "onChange");
  await act(async () => { ui.client.setQueryData(key, current); });
  await settle();
  let refresh!: (response: Response) => void;
  ui.fetcher.mockReturnValueOnce(new Promise<Response>(resolve => { refresh = resolve; }));
  await ui.finish(current, json({ item: saved }));
  expect(ui.client.getQueryData(key)).toMatchObject(current);
  expect(ui.panel().textContent).not.toContain("Tools saved.");
  await act(async () => refresh(json({ item: current })));
  await settle();
});

it("clears tool confirmation for a newer revision, withdrawn access or another operation", async () => {
  const ui = await mount();
  await fire(ui.checkbox("propose_erp_action"), "onChange");
  await ui.finish(saved);
  expect(ui.status()).toBe("Tools saved.");
  await act(async () => { ui.client.setQueryData(key, { ...saved, can_manage: false }); });
  await settle();
  expect(ui.status() ?? "").not.toMatch(/Tools saved/);
  await act(async () => { ui.client.setQueryData(key, { ...saved, revision: 9 }); });
  await settle();
  expect(ui.status() ?? "").not.toMatch(/Tools saved/);
  await ui.click("bot-tab-soul");
  await ui.click("bot-soul-save");
  await ui.click("bot-tab-tools");
  expect(ui.status() ?? "").not.toMatch(/Saving tools|Tools saved/);
  await ui.finish({ ...saved, revision: 10 });
  expect(ui.status() ?? "").not.toMatch(/Tools saved/);
  expect(ui.writes).toHaveLength(2);
});

it("rolls back a denied change to an unknown tool without disclosing the server message", async () => {
  const ui = await mount();
  const count = ui.fetcher.mock.calls.length;
  await fire(ui.checkbox("future_tool"), "onChange");
  expect(ui.checkbox("future_tool")).toHaveProperty("checked", true);
  await ui.finish(bot, json({ error: "forbidden", detail: "synthetic diagnostic" }, 403));
  expect(ui.checkbox("future_tool")).toHaveProperty("checked", false);
  expect(ui.panel().textContent).toContain("You do not have permission.");
  expect(ui.panel().textContent).not.toMatch(/synthetic diagnostic|Tools saved/);
  expect(ui.fetcher.mock.calls).toHaveLength(count + 1);
});

it.each([{ ...bot, revision: 8 }, { ...saved, revision: 7 }, { ...saved, id: "c" }])("does not confirm a mismatched tool response %#", async item => {
  const ui = await mount();
  await fire(ui.checkbox("propose_erp_action"), "onChange");
  // Even a matching subsequent GET cannot turn an unrelated PATCH result into confirmation.
  await ui.finish(saved, json({ item }));
  expect(ui.status() ?? "").not.toMatch(/Tools saved/);
  expect(ui.writes).toHaveLength(1);
});

it.each([500, 403])("drops an unsaved check without clearing the item's %i read error", async status => {
  const ui = await mount();
  const name = "propose_erp_action";
  await fire(ui.checkbox(name), "onChange");
  expect(ui.checkbox(name)).toHaveProperty("checked", true);
  ui.fetcher.mockResolvedValueOnce(json({ error: status === 403 ? "forbidden" : "internal" }, status));
  await act(async () => { await ui.client.refetchQueries({ queryKey: key }); });
  await settle();
  expect(ui.client.getQueryState(key)?.status).toBe("error");
  await ui.finish(bot, json({ error: "internal" }, 500));
  expect(Reflect.get(ui.checkbox(name), "checked")).toBe(false);
  expect(ui.client.getQueryData(key)).toEqual(bot);
  expect(ui.client.getQueryState(key)?.status).toBe("error");
  expect(ui.panel().textContent).toContain("Could not refresh bot settings");
  expect(ui.panel().textContent).not.toMatch(/Saving tools|Tools saved|saved immediately/);
  expect(ui.panel().textContent).toContain("Save failed");
  await fire(ui.checkbox(name), "onChange");
  await ui.click("bot-tab-soul");
  expect(ui.find("bot-soul-save")).toBeFalsy();
  expect(ui.writes).toHaveLength(1);
  await act(async () => { await ui.client.refetchQueries({ queryKey: key }); });
  await settle();
  await ui.click("bot-tab-tools");
  await fire(ui.checkbox(name), "onChange");
  expect(ui.writes[1]).toEqual(["PATCH", "/api/v2/ai/bots/b", { tools: saved.tools, revision: 7 }]);
  await ui.finish(saved);
  expect(ui.status()).toBe("Tools saved.");
});

async function startSave(ui: Awaited<ReturnType<typeof mount>>, tab: string) {
  await ui.click("bot-tab-" + tab);
  if (tab === "soul") {
    await ui.click("bot-soul-save");
    return { name: bot.name, description: "", icon_key: "bot", soul_md: "", model_id: "" };
  }
  if (tab === "rag") {
    const erp = tag(ui.panel(), "LABEL").find(l => l.textContent === "Use ERP data")!;
    await fire(tag(erp, "INPUT")[0], "onChange", { target: { checked: true } });
    await ui.click(tag(ui.panel(), "BUTTON").find(b => b.textContent === "Save" && !b.hasAttribute("data-testid"))!);
    return { rag_scope: { ...bot.rag_scope, include_erp: true, include_graph_hops: 0 } };
  }
  await act(async () => { ui.client.setQueryData(["ai-bots", "catalog"], { tools: catalog, models: [], can_publish: true }); });
  await settle();
  const select = tag(ui.panel(), "SELECT").find(s => tag(s, "OPTION").some(o => o.getAttribute("value") === "roles"))!;
  await fire(select, "onChange", { target: { value: "roles" } });
  await ui.click(tag(ui.panel(), "BUTTON").find(b => b.textContent === "Save visibility")!);
  return { visibility: "roles" };
}

it.each(["soul", "rag", "access"])("keeps a late %s failure and its feedback on the initiating bot", async tab => {
  const ui = await mount();
  const fields = await startSave(ui, tab);
  expect(ui.writes).toEqual([["PATCH", "/api/v2/ai/bots/b", { ...fields, revision: 7 }]]);
  await ui.click("switch");
  await ui.finish(bot, json({ error: "forbidden", detail: "synthetic diagnostic" }, 403));
  expect(ui.client.getQueryData(secondKey)).toEqual(second);
  expect(ui.client.getQueryData(key)).toEqual(bot);
  expect(ui.panel().textContent).not.toMatch(/Sample|permission|synthetic diagnostic|Tools saved/);
  await ui.click("switch");
  expect(ui.panel().textContent).toContain("You do not have permission.");
  expect(ui.writes).toHaveLength(1);
});

it.each(["soul", "rag", "access"])("applies and invalidates a late %s success only for the original bot", async tab => {
  const ui = await mount();
  const fields = await startSave(ui, tab);
  await ui.click("switch");
  const count = ui.fetcher.mock.calls.length;
  const result = { ...bot, ...fields, revision: 8 };
  await ui.finish(result);
  expect(ui.client.getQueryData(key)).toEqual(result);
  expect(ui.client.getQueryState(key)?.isInvalidated).toBe(true);
  expect(ui.client.getQueryData(secondKey)).toEqual(second);
  expect(ui.fetcher.mock.calls).toHaveLength(count);
  expect(ui.writes).toHaveLength(1);
});

it.each(["th", "en"])("explains the shared lock without identifying another bot in %s", async locale => {
  const ui = await mount(locale);
  await ui.click("bot-tab-soul");
  await ui.click("bot-soul-save");
  await ui.click("bot-tab-tools");
  const waiting = locale === "th" ? "รอให้การบันทึกเสร็จก่อนแก้ไข" : "Wait for the current save to finish before editing.";
  expect(ui.status()).toBe(waiting);
  await ui.click("switch");
  expect(ui.status()).toBe(waiting);
  expect(ui.panel().textContent).not.toContain(bot.name);
  await fire(ui.checkbox("future_tool"), "onChange");
  await ui.click("bot-tab-soul");
  expect(ui.get("bot-soul-save").hasAttribute("disabled")).toBe(true);
  expect(ui.get("bot-soul-save").textContent).toBe(locale === "th" ? "รอการบันทึกก่อนหน้า…" : "Waiting for the previous save…");
  await ui.click("bot-tab-tools");
  await ui.finish(bot, json({ error: "revision_conflict" }, 409));
  expect(ui.client.getQueryState(key)?.isInvalidated).toBe(true);
  expect(ui.client.getQueryData(secondKey)).toEqual(second);
  expect(ui.panel().textContent).not.toMatch(/Someone else changed|มีผู้อื่นแก้ไข/);
  expect(ui.status()).not.toBe(waiting);
  expect(ui.writes).toHaveLength(1);
});

it.each([true, false])("preserves a refreshed list and its unrelated rows when a tool PATCH fails (removed=%s)", async removed => {
  const ui = await mount();
  const list = { items: [bot, second], org_id: "org", can_publish: true };
  ui.client.setQueryData(botsQueryKey, list);
  await fire(ui.checkbox("future_tool"), "onChange");
  expect(ui.client.getQueryData(key)).toEqual(bot);
  expect(ui.client.getQueryData(botsQueryKey)).toEqual(list);
  const refreshed = {
    ...list, can_publish: false,
    items: [...(removed ? [] : [{ ...bot, can_manage: false }]), { ...second, revision: 9, name: "Updated" }],
  };
  ui.client.setQueryData(botsQueryKey, refreshed);
  await ui.finish(bot, json({ error: "internal" }, 500));
  expect(ui.client.getQueryData(botsQueryKey)).toEqual(refreshed);
  expect(ui.client.getQueryData(key)).toEqual(bot);
});

it.each([{ ...bot, can_manage: false }, { ...bot, revision: 9 }])("keeps refreshed rights and revisions after a late SOUL failure %#", async current => {
  const ui = await mount();
  await startSave(ui, "soul");
  await act(async () => { ui.client.setQueryData(key, current); });
  await settle();
  await ui.finish(current, json({ error: "forbidden" }, 403));
  expect(ui.client.getQueryData(key)).toEqual(current);
  expect(ui.panel().textContent).not.toContain("You do not have permission.");
  expect(!!ui.find("bot-soul-save")).toBe(current.can_manage);
});

it.each([{ ...bot, can_manage: false }, { ...bot, revision: 9 }])("does not replace refreshed rights or revisions with a late RAG success %#", async current => {
  const ui = await mount();
  const fields = await startSave(ui, "rag");
  await act(async () => { ui.client.setQueryData(key, current); });
  await settle();
  let refresh!: (response: Response) => void;
  ui.fetcher.mockReturnValueOnce(new Promise<Response>(resolve => { refresh = resolve; }));
  await ui.finish(current, json({ item: { ...bot, ...fields, revision: 8 } }));
  expect(ui.client.getQueryData(key)).toEqual(current);
  await act(async () => refresh(json({ item: current })));
  await settle();
});
