import { readFileSync } from "node:fs";
import { expect, it, vi } from "vitest";
import BotCreateModal from "../components/ai/BotCreateModal";
import BotInspectorDrawer from "../components/ai/BotInspectorDrawer";
import type { BotRagScope } from "../lib/aiBotsApi";
import { mountBotUi } from "./botChatFixture";
import { fire, type FakeElement } from "./fakeDom";
import { elements, json } from "./mountAiPage";

const tools = [
  { name: "propose_erp_action", capability: "proposal_stage", description: "Payload fields: draft_journal_entry" },
  { name: "list_invoices", capability: "read_only", description: "Invoice data" },
  { name: "save_memory", capability: "memory_write", description: "Save a fact" },
  { name: "future_tool", capability: "future", description: "Catalog detail" },
  ...Array.from({ length: 40 }, (_, i) => ({ name: "long_identifier_".repeat(8) + i, capability: "read_only" })),
];
const scope: BotRagScope = {
  include_kb: true, include_erp: false, kb_categories: [], kb_department_ids: ["d1"],
  include_graph_hops: 2, p_source_kinds: ["kb_article"],
};
const bot = {
  id: "b", name: "Test", description: "", icon_key: "bot", soul_md: "", visibility: "private", revision: 7,
  can_manage: true, tools: ["save_memory", "list_invoices"], effective_tools: ["list_invoices"], rag_scope: scope,
};

async function mount(locale: string, mode: "create" | "inspect", item: typeof bot | null = bot) {
  const close = vi.fn();
  const writes: unknown[] = [];
  const ui = await mountBotUi(mode === "create" ? <BotCreateModal onClose={close} onCreated={vi.fn()} /> :
    <BotInspectorDrawer botId="b" onClose={close} />, (url, init) => {
    if (url.endsWith("/catalog")) return json({
      tools, models: [{ name: "chat" }], can_publish: false, kb_categories: ["SOP", "Help"],
      kb_departments: [{ id: "d1", name: "Team" }],
    });
    if (url.endsWith("/models")) return json({ installed: [] });
    if (init.method && init.method !== "GET") writes.push(JSON.parse(String(init.body)));
    return item ? json({ item }) : json({ error: "forbidden" }, 403);
  }, () => localStorage.setItem("obserp:locale", locale));
  const role = (name: string) => elements(ui.container).find(el => el.getAttribute("role") === name)!;
  const input = (text: string) => ui.tags("LABEL").find(el => el.textContent === text)!.firstChild as FakeElement;
  return { ...ui, close, writes, role, input };
}

it.each(["th", "en"])("keeps close, scroll region and actions keyboard reachable in %s", async locale => {
  const ui = await mount(locale, "create");
  const th = locale === "th";
  const body = ui.role("region");
  expect(body?.getAttribute("tabindex")).toBe("0");
  expect(body.getAttribute("aria-labelledby")).toBe("bot-create-title");
  const close = ui.tags("BUTTON").find(b => b.getAttribute("aria-label") === (th ? "ปิด" : "Close"))!;
  expect(ui.doc.activeElement).toBe(close);
  const cancel = ui.tags("BUTTON").find(b => b.textContent === (th ? "ยกเลิก" : "Cancel"))!;
  const submit = ui.get("bot-create-submit");
  expect(submit.hasAttribute("disabled")).toBe(true);
  await fire(ui.tags("INPUT")[0], "onChange", { target: { value: "Sample" } });
  expect(submit.hasAttribute("disabled")).toBe(false);
  for (const button of [close, cancel, submit]) {
    expect(body.contains(button)).toBe(false);
    expect(button.getAttribute("tabindex")).not.toBe("-1");
    button.focus();
    expect(ui.doc.activeElement).toBe(button);
  }
  expect(body.textContent).toContain(th ? "ไม่เพิ่มสิทธิ์" : "does not grant access");
  ui.win.dispatchEvent(Object.assign(new Event("keydown"), { key: "Escape" }));
  expect(ui.close).toHaveBeenCalledOnce();
  expect(ui.writes).toEqual([]);
});

it("bounds the modal by its padded backdrop and keeps one vertical scroll area even at short heights", () => {
  const css = readFileSync(new URL("../styles/bot-builder.css", import.meta.url), "utf8");
  expect(css).toMatch(/\.bb-modal\s*\{[^}]*max-block-size: 100%/);
  expect(css).toMatch(/\.bb-body\s*\{[^}]*min-height: 0;[^}]*overflow-y: auto/);
  expect(css).toMatch(/\.bb-body > \*\s*\{[^}]*flex-shrink: 0/);
  expect(css).toMatch(/@media \(max-height:[^{]+\{[^@]*\.bb-modal > \.bb-body\s*\{[^}]*overflow: visible/);
  expect(css).toMatch(/\.bb-foot \.cl-btn\s*\{[^}]*max-inline-size: 100%;[^}]*white-space: normal/);
  expect(css).toMatch(/\.bb-check > span\s*\{[^}]*min-width: 0/);
  expect(css).toMatch(/\.bb-muted\s*\{[^}]*font-size: var\(--fs-body\);[^}]*line-height: 1\.5/);
});

for (const mode of ["create", "inspect"] as const) {
  it.each(["th", "en"])(`labels a long ${mode} catalog in %s without guessing unknown behavior or reordering IDs`, async locale => {
    const ui = await mount(locale, mode);
    const th = locale === "th";
    if (mode === "inspect") await ui.click("bot-tab-tools");
    const rows = ui.tags("LABEL").filter(label => label.getAttribute("class") === "bb-check" &&
      tools.some(tool => label.textContent.includes(tool.name)));
    expect(rows.map(row => elements(row).find(el => el.tagName === "CODE")?.textContent)).toEqual(tools.map(t => t.name));
    const [proposal, read, memory, unknown] = rows.map(row => row.textContent);
    expect(proposal).toContain(th ? "เสนอรายการ" : "Propose ERP Action");
    expect(proposal).toContain(th ? "ต้องยืนยันก่อนทำรายการ" : "Needs confirmation");
    expect(read).toContain(th ? "ตรวจรายการใบแจ้งหนี้" : "Invoices Check");
    expect(read).toContain(th ? "อ่านข้อมูลเท่านั้น" : "Read only");
    expect(memory).toContain(th ? "เมื่อผู้ใช้ขอ" : "on request");
    expect(unknown).toContain(th ? "ไม่ระบุประเภท" : "Unknown capability");
    expect(unknown).toContain("Catalog detail");
    expect(unknown + memory + read).not.toMatch(/Needs confirmation|ต้องยืนยันก่อนทำรายการ/);
    if (mode === "inspect") {
      expect(read).toContain(th ? "ใช้งานจริง" : "Active");
      expect(memory).toContain(th ? "ยังไม่พร้อมใช้" : "Currently unavailable");
      await fire(rows[0].firstChild as FakeElement, "onChange");
      expect(ui.writes).toEqual([{ tools: [...bot.tools, "propose_erp_action"], revision: 7 }]);
    } else {
      await fire(rows[2].firstChild as FakeElement, "onChange");
      await fire(rows[0].firstChild as FakeElement, "onChange");
      expect(ui.writes).toEqual([]);
      await fire(ui.tags("INPUT")[0], "onChange", { target: { value: "Test" } });
      await ui.click("bot-create-submit");
      expect(ui.writes).toEqual([expect.objectContaining({
        tools: ["save_memory", "propose_erp_action"], visibility: "private", rag_scope: { include_kb: true, include_erp: false },
      })]);
    }
  });
}

it("resets only the panel on a tab change and retains focus and unsaved selections", async () => {
  const ui = await mount("en", "inspect");
  const panel = Object.assign(ui.role("tabpanel"), { scrollTop: 430 });
  const tabs = Object.assign(ui.role("tablist"), { scrollLeft: 36 });
  const model = ui.get("bot-model");
  await ui.change("bot-model", "chat");
  const rag = ui.get("bot-tab-rag");
  rag.focus();
  await ui.click(rag);
  expect(ui.role("tabpanel")).toBe(panel);
  expect(panel.getAttribute("aria-labelledby")).toBe(rag.getAttribute("id"));
  expect(rag.getAttribute("aria-controls")).toBe(panel.getAttribute("id"));
  expect(panel.scrollTop).toBe(0);
  expect(tabs.scrollLeft).toBe(36);
  expect(ui.doc.activeElement).toBe(rag);
  expect(ui.win.scrollTo).not.toHaveBeenCalled();
  expect(ui.tags("DIV").some(d => d.hasAttribute("hidden") && d.contains(model))).toBe(true);
  const category = ui.input("SOP");
  panel.scrollTop = 180;
  await fire(category, "onChange");
  await ui.click(rag);
  expect(panel.scrollTop).toBe(180);
  await ui.click("bot-tab-tools");
  expect(panel.scrollTop).toBe(0);
  await ui.click("bot-tab-soul");
  expect(ui.get("bot-model")).toBe(model);
  expect(ui.tags("DIV").some(d => d.hasAttribute("hidden") && d.contains(model))).toBe(false);
  expect(ui.tags("DIV").some(d => d.hasAttribute("hidden") && d.contains(category))).toBe(true);
  await ui.click(rag);
  expect(ui.input("SOP")).toBe(category);
  expect(category).toHaveProperty("checked", true);
  expect(ui.writes).toEqual([]);
});

it.each(["th", "en"])("summarizes source selections and independent article filters in %s without changing the patch", async locale => {
  const ui = await mount(locale, "inspect");
  const th = locale === "th";
  await ui.click("bot-tab-rag");
  const summary = () => ui.role("status")?.textContent;
  expect(summary()).toContain(th ? "เฉพาะคลังความรู้" : "Knowledge base only");
  expect(summary()).toContain(th ? "ไม่กรองตามหมวด" : "No category filter");
  expect(summary()).toContain(th ? "1 แผนก" : "Departments selected: 1");
  expect(ui.role("tabpanel").textContent).toContain(th ? "ไม่เพิ่มสิทธิ์" : "does not grant access");
  await fire(ui.input("Help"), "onChange");
  await fire(ui.input(th ? "ใช้ข้อมูล ERP" : "Use ERP data"), "onChange", { target: { checked: true } });
  expect(summary()).toContain(th ? "คลังความรู้และ ERP" : "Knowledge base and ERP");
  expect(summary()).toContain(th ? "1 หมวด" : "Categories selected: 1");
  expect(summary()).not.toMatch(/ไม่กรองตามหมวด|No category filter/);
  await fire(ui.input(th ? "ใช้คลังความรู้ (KB)" : "Use knowledge base"), "onChange", { target: { checked: false } });
  expect(summary()).toContain(th ? "เฉพาะ ERP" : "ERP only");
  expect(summary()).not.toMatch(/หมวด|Categories/);
  expect(ui.writes).toEqual([]);
  await ui.click(ui.tags("BUTTON").find(b => b.textContent === (th ? "บันทึก" : "Save") && !b.hasAttribute("data-testid"))!);
  expect(ui.writes).toEqual([{ revision: 7, rag_scope: { ...scope, include_erp: true, include_kb: false, kb_categories: ["Help"] } }]);
});

it("describes omitted flags as form selections without promising an effective scope", async () => {
  const ui = await mount("en", "inspect", { ...bot, rag_scope: {} });
  await ui.click("bot-tab-rag");
  expect(ui.role("status").textContent).toBe("No sources selected");
  await fire(ui.input("Use knowledge base"), "onChange", { target: { checked: true } });
  expect(ui.role("status").textContent).toContain("No department filter");
  expect(ui.role("status").textContent).toContain("No category filter when none are selected");
  expect(ui.writes).toEqual([]);
});

it("counts saved categories outside the catalog without granting edit access", async () => {
  const ui = await mount("en", "inspect", { ...bot, can_manage: false, rag_scope: { ...scope, kb_categories: ["SOP", "removed"] } });
  await ui.click("bot-tab-rag");
  const status = ui.role("status");
  expect(status?.textContent).toContain("Categories selected: 2");
  expect(ui.tags("FIELDSET").some(f => f.contains(status) && f.hasAttribute("disabled"))).toBe(true);
  expect(ui.tags("BUTTON").some(b => b.textContent === "Save")).toBe(false);
  await ui.click("bot-tab-tools");
  expect(ui.tags("FIELDSET").some(f => f.textContent.includes("list_invoices") && f.hasAttribute("disabled"))).toBe(true);
  expect(ui.writes).toEqual([]);
});

it("keeps missing bot details and tools out of an inaccessible panel", async () => {
  const ui = await mount("en", "inspect", null);
  for (const tab of ["rag", "tools"]) {
    await ui.click("bot-tab-" + tab);
    expect(ui.role("alert").textContent).toContain("outside your access");
    expect(ui.tags("INPUT")).toHaveLength(0);
    expect(ui.role("status")).toBeUndefined();
  }
  expect(ui.writes).toEqual([]);
});
