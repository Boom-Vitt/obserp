import { act } from "react";
import { expect, it, vi } from "vitest";
import BotAccessMatrix from "../components/access/BotAccessMatrix";
import CreateAccountModal from "../components/access/CreateAccountModal";
import CustomRolesPanel from "../components/access/CustomRolesPanel";
import * as accounts from "../lib/accountsApi";
import * as custom from "../lib/customRolesApi";
import { AccessPage } from "../routes/access";
import { FakeDocument, FakeElement, FakeNode, fire, settle } from "./fakeDom";
import { elements, mountAiPage } from "./mountAiPage";

const roles = [
  { key: "owner", base_role: "owner", en: "Owner", th: "เจ้าของ" },
  { key: "member", base_role: "member", en: "Member", th: "สมาชิก" },
  { key: "accountant", base_role: "member", en: "Accountant", th: "นักบัญชี" },
  { key: "sales", base_role: "member", en: "Sales", th: "ฝ่ายขาย" },
];
const branches = [{ code: "n", name: "North" }, { code: "s", name: "South" }];
const bots = [
  { id: "shared", name: "Helper", visibility: "org", access_count: 99 },
  { id: "private-id", name: "Hidden bot", visibility: "private", access_count: 1 },
];
const member = { id: "staff", name: "Test", active: true, base_role: "member", roles: ["accountant", "unknown-role"], branches: ["n", "unknown-branch"] };
const offline = () => { throw new Error("Unexpected transport"); };
const tags = (root: FakeNode, tag: string) => elements(root).filter(el => el.tagName === tag);
const button = (root: FakeNode, name: string) =>
  tags(root, "BUTTON").find(el => (el.getAttribute("aria-label") ?? el.textContent.trim()) === name)!;
const props = (el: FakeElement) =>
  (el as unknown as Record<string, Record<string, unknown>>)[Object.keys(el).find(key => key.startsWith("__reactProps$"))!];
const choice = (form: FakeNode, label: string) => tags(form, "INPUT").find(el => el.parentNode?.textContent === label)!;
const change = (input: FakeElement, value: string) => fire(input, "onChange", { target: { value } });
const summary = (form: FakeNode) => tags(form, "OUTPUT")[0]?.textContent;
const scopeNote = (th: boolean) => th
  ? "นับเฉพาะตัวเลือกในรายการก่อนค้นหา หากมีตัวเลือกอื่นที่เลือกไว้ ระบบจะเก็บไว้ตามเดิม"
  : "Counts cover listed choices before filtering. Any unlisted selections are retained.";

async function keyDown(input: FakeElement, key: string) {
  const event = { key, preventDefault: vi.fn(), stopPropagation: vi.fn() };
  await act(async () => (props(input).onKeyDown as (e: typeof event) => void)(event));
  expect(event.preventDefault).toHaveBeenCalled();
  if (key === "Escape") expect(event.stopPropagation).toHaveBeenCalled();
}

function searchField(form: FakeElement) {
  const input = tags(form, "INPUT").find(el => props(el).type === "search");
  expect(input, "labelled choice search").toBeDefined();
  expect(input!.getAttribute("aria-label")).toMatch(/Search|ค้นหา/);
  const scroll = elements(form).find(el => el.getAttribute("class")?.includes("overflow-y-auto") && el.contains(input!));
  const footer = tags(form, "FOOTER")[0];
  expect(scroll).toBeDefined();
  expect(scroll!.parentNode).toBe(form);
  expect(footer.parentNode).toBe(form);
  expect(footer.getAttribute("class")).toContain("shrink-0");
  expect(scroll!.contains(footer)).toBe(false);
  expect(tags(footer, "BUTTON").map(el => el.getAttribute("type"))).toEqual(["submit", "button"]);
  return input!;
}

async function directory(th: boolean) {
  vi.spyOn(accounts, "loadAccounts").mockResolvedValue({
    roles, branches, bots, is_owner: false, can_create_accounts: true,
    members: [member, { ...member, id: "other", name: "Second", active: false, roles: ["sales", "sales", "accountant"] }],
  });
  vi.spyOn(custom, "loadCustomRoles").mockResolvedValue(null);
  return mountAiPage(<AccessPage />, offline, () => localStorage.setItem("obserp:locale", th ? "th" : "en"));
}

it("filters creation choices without changing other selections, submitting on Enter or closing on Escape", async () => {
  const create = vi.spyOn(accounts, "createAccount").mockRejectedValue(new Error("Create unavailable"));
  const close = vi.fn();
  const ui = await mountAiPage(<CreateAccountModal roles={roles} branches={branches} bots={bots} isOwner th={false} onClose={close}
    customRoles={[{ ...presets[0], id: "custom" }]} />, offline);
  const form = ui.get("create-account-form");
  const input = searchField(form);
  expect(form.textContent).toContain("Finance & sales");
  expect(form.textContent).not.toContain("Hidden bot");
  for (const [name, value] of [["name", " Test "], ["email", "test@example.invalid"], ["custom_role", "custom"]]) {
    await change(elements(form).find(el => props(el).name === name)!, value);
  }
  for (const name of ["Accountant", "South", "Helper"]) await fire(choice(form, name), "onChange");
  const selected = summary(form);
  expect(selected).toMatch(/Base role Member.*Custom role Bot only.*Job roles 1.*Branches 1.*Bots 1/);
  await change(input, "  sOUth ");
  expect(choice(form, "South")).toBeDefined();
  expect(choice(form, "Accountant")).toBeUndefined();
  await keyDown(input, "Enter");
  await change(input, "Hidden bot");
  expect(form.textContent).toContain("No matching choices");
  expect(summary(form)).toBe(selected);
  await keyDown(input, "Escape");
  expect(close).not.toHaveBeenCalled();
  expect(props(input).value).toBe("");
  for (const name of ["Accountant", "South", "Helper"]) expect(props(choice(form, name)).checked).toBe(true);
  await change(input, "Sales");
  expect(create).not.toHaveBeenCalled();
  await fire(form, "onSubmit", { preventDefault() {} });
  expect(create).toHaveBeenCalledOnce();
  expect(create.mock.calls[0][0]).toStrictEqual({
    name: "Test", email: "test@example.invalid", base_role: "member", roles: ["accountant"], branches: ["s"],
    bot_ids: ["shared"], custom_role_ids: ["custom"], credential_mode: "temp_password", mfa_mode: "enroll_first_login",
  });
  expect(form.textContent).toContain("Create unavailable");
  expect(summary(form)).toBe(selected);
  expect(ui.fetcher).not.toHaveBeenCalled();
});

it("routes Escape through React's delegated key listener before the modal window listener", async () => {
  // A native input has a value accessor so React can distinguish keystrokes from changes.
  class Input extends FakeElement {
    accessor value = "";
    selectionStart = 0;
    selectionEnd = 0;
    attachEvent() {}
    detachEvent() {}
  }
  vi.spyOn(FakeDocument.prototype, "createElement").mockImplementation(function (this: FakeDocument, tag) {
    return tag === "input" ? new Input(tag, this) : new FakeElement(tag, this);
  });
  // FakeNode has no dispatch. Replay the root's capture and bubble listeners, then propagate to the window.
  const events = vi.spyOn(FakeNode.prototype, "addEventListener");
  const close = vi.fn();
  const ui = await mountAiPage(<CreateAccountModal roles={roles} branches={[]} bots={[]} isOwner={false} th={false} onClose={close} />, offline);
  const form = ui.get("create-account-form");
  const input = searchField(form);
  const calls = events.mock.calls as unknown as [string, EventListener, boolean][];
  const listeners = calls.filter((_, i) => events.mock.contexts[i] === ui.container);
  const dispatch = async (type: string) => {
    const event = new Event(type, { bubbles: true, cancelable: type === "keydown" });
    if (type === "keydown") Object.assign(event, { key: "Escape" });
    Object.defineProperty(event, "target", { value: input });
    await act(async () => {
      for (const capture of [true, false]) {
        const listener = listeners.find(([name, , phase]) => name === type && phase === capture)![1];
        listener(event);
        if (event.cancelBubble) return;
      }
      ui.win.dispatchEvent(event);
    });
    return event;
  };
  await fire(choice(form, "Sales"), "onChange");
  input.focus();
  await dispatch("focusin");
  await change(input, "Accountant");
  expect((await dispatch("keydown")).defaultPrevented).toBe(true);
  expect(close).not.toHaveBeenCalled();
  expect(props(input).value).toBe("");
  expect(props(choice(form, "Sales")).checked).toBe(true);
  expect((await dispatch("keydown")).defaultPrevented).toBe(false);
  expect(close).toHaveBeenCalledOnce();
  await dispatch("focusout");
  expect(ui.fetcher).not.toHaveBeenCalled();
});

it("omits unavailable categories and private bots from the restricted creator's search and summary", async () => {
  const ui = await mountAiPage(<CreateAccountModal roles={roles} branches={[]} bots={[bots[1]]}
    isOwner={false} th={false} onClose={() => {}} />, offline);
  const form = ui.get("create-account-form");
  const input = searchField(form);
  expect(input.getAttribute("aria-label")).not.toMatch(/branch|bot/i);
  expect(summary(form)).toBe("Selected · Base role Member · Job roles 0");
  await change(input, "นักบัญชี");
  expect(choice(form, "Accountant")).toBeDefined();
  expect(choice(form, "Sales")).toBeUndefined();
  await change(input, "เจ้าของ");
  expect(form.textContent).toContain("No matching choices");
  await change(input, "owner");
  expect(form.textContent).toContain("No matching choices");
  expect(form.textContent).not.toMatch(/Owner|Hidden bot|Branches|Bots|MFA/);
  expect(ui.fetcher).not.toHaveBeenCalled();
});

it("counts only listed edit choices while retaining unlisted values in the inert save payload", async () => {
  const save = vi.spyOn(accounts, "updateAccountRoles").mockRejectedValue(new Error("Edit unavailable"));
  const ui = await directory(true);
  await ui.click(button(ui.container, "แก้สิทธิ์/ตำแหน่ง Test"));
  const form = tags(ui.container, "FORM")[0];
  const input = searchField(form);
  expect(summary(form)).toMatch(/สมาชิก.*ตำแหน่งงาน 1.*สาขา 1/);
  expect(form.textContent).not.toMatch(/เจ้าของ|unknown-/);
  await change(input, "  aCCounTant ");
  expect(choice(form, "นักบัญชี")).toBeDefined();
  expect(props(choice(form, "นักบัญชี")).checked).toBe(true);
  expect(choice(form, "ฝ่ายขาย")).toBeUndefined();
  expect(form.textContent).toContain(scopeNote(true));
  await change(input, "เจ้าของ");
  expect(form.textContent).toContain("ไม่พบตัวเลือก");
  await keyDown(input, "Enter");
  const clear = button(form, "ล้างคำค้น");
  expect(clear.getAttribute("type")).toBe("button");
  await ui.click(clear);
  expect(input.ownerDocument?.activeElement).toBe(input);
  expect(props(choice(form, "นักบัญชี")).checked).toBe(true);
  await change(input, "ขาย");
  await fire(choice(form, "ฝ่ายขาย"), "onChange");
  expect(summary(form)).toMatch(/ตำแหน่งงาน 2.*สาขา 1/);
  expect(save).not.toHaveBeenCalled();
  await fire(form, "onSubmit", { preventDefault() {} });
  expect(save.mock.calls).toEqual([["staff", { base_role: "member", roles: [...member.roles, "sales"], branches: member.branches }]]);
  expect(form.textContent).toContain("Edit unavailable");
  expect(ui.fetcher).not.toHaveBeenCalled();
});

const preset = (slug: string, name_en: string, category: string, base_preset: string, allowed_tabs: string[], allowed_tools: string[]) => ({
  slug, name_th: "ต้นแบบ " + name_en, name_en, category, base_preset, allowed_tabs, allowed_tools,
  assigned_bot_ids: [] as string[], erp_read_only: slug !== "accountant_erp",
});
const kb = "search_knowledge_rag";
const presets = [
  preset("normal_user_bot_only", "Bot only", "bot_only", "member", [], [kb]),
  preset("accountant_erp", "Finance", "erp_specialist", "accountant", ["erp", "finance", "settings"],
    [kb, "list_invoices", "list_expenses", "get_finance_overview"]),
  preset("executive_board", "Executive", "executive", "grp_exec", ["dashboard", "erp", "settings"],
    [kb, "list_invoices", "observe_sales_team", "get_finance_overview", "get_erp_suite_overview"]),
  preset("it_ai_admin", "IT", "it_admin", "technology_ops", ["data-factory", "acl", "dashboard", "settings"], [kb]),
];
const option = (key: string) => ({ key, label_th: "ตัวเลือก " + key, label_en: "Option " + key });
const catalog = {
  presets, items: [], can_manage_all: true, can_manage_bot_only: true, is_owner: true,
  available_tabs: [...new Set(presets.flatMap(p => p.allowed_tabs))].map(option),
  available_tools: [...new Set(presets.flatMap(p => p.allowed_tools))].map(key => ({ ...option(key), group: "Tools" })),
};

it.each(presets)("explains the $slug starting choices without assigning a bot", async p => {
  const ui = await mountAiPage(<CustomRolesPanel catalog={catalog} bots={bots} th={false} />, offline);
  await ui.click("preset-" + p.slug);
  const form = tags(ui.container, "FORM")[0];
  expect(form.textContent).toContain("Preset · " + p.name_en);
  expect(form.textContent).toContain("starting choices");
  expect(form.textContent).toContain("Selecting tools does not assign a bot");
  expect(form.textContent).toContain("Bot ∩ Role ∩ ERP");
  expect(summary(form)).toBe(`Tabs ${p.allowed_tabs.length} · Bots 0 · Tools ${p.allowed_tools.length}`);
  for (const tab of catalog.available_tabs) expect(ui.get("tab-" + tab.key).getAttribute("aria-checked")).toBe(String(p.allowed_tabs.includes(tab.key)));
  for (const tool of catalog.available_tools) expect(ui.get("tool-" + tool.key).getAttribute("aria-checked")).toBe(String(p.allowed_tools.includes(tool.key)));
  expect(ui.get("bot-shared").getAttribute("aria-checked")).toBe("false");
  expect(ui.fetcher).not.toHaveBeenCalled();
});

it("preserves restricted template switches and excludes private and unknown choices from search and totals", async () => {
  const save = vi.spyOn(custom, "saveCustomRole").mockRejectedValue(new Error("Role unavailable"));
  const source = { ...presets[0], assigned_bot_ids: ["private-id"], allowed_tools: [kb, "unknown-tool"] };
  const ui = await mountAiPage(<CustomRolesPanel th bots={bots} catalog={{
    ...catalog, is_owner: false, can_manage_all: false, presets: [source, ...presets.slice(1)],
  }} />, offline);
  for (const p of presets.slice(1)) expect(ui.get("preset-" + p.slug).hasAttribute("disabled")).toBe(true);
  await ui.click("preset-" + source.slug);
  const form = tags(ui.container, "FORM")[0];
  const input = searchField(form);
  expect(form.textContent).toContain("แม่แบบ · " + source.name_th);
  expect(form.textContent).not.toMatch(/Hidden bot|private-id|unknown-tool/);
  expect(summary(form)).toBe("แท็บ 0 · บอท 0 · เครื่องมือ 1");
  expect(ui.get("tab-erp").hasAttribute("disabled")).toBe(true);
  await change(input, option(kb).label_en);
  expect(ui.get("tool-" + kb).getAttribute("aria-checked")).toBe("true");
  await change(input, option("finance").label_en);
  expect(ui.get("tab-finance").hasAttribute("disabled")).toBe(true);
  await change(input, "Helper");
  expect(ui.find("tool-" + kb)).toBeNull();
  await ui.click("bot-shared");
  await change(input, "private-id");
  expect(form.textContent).toContain("ไม่พบตัวเลือก");
  expect(summary(form)).toBe("แท็บ 0 · บอท 1 · เครื่องมือ 1");
  await keyDown(input, "Enter");
  expect(save).not.toHaveBeenCalled();
  await ui.click("save-custom-role");
  expect(save.mock.calls[0][0]).toMatchObject({ assigned_bot_ids: ["private-id", "shared"], allowed_tools: [kb, "unknown-tool"], allowed_tabs: [] });
  expect(form.textContent).toContain("Role unavailable");
  expect(ui.fetcher).not.toHaveBeenCalled();
});

it("keeps nonempty preset choices through bilingual filtering and saves only the requested changes", async () => {
  const save = vi.spyOn(custom, "saveCustomRole").mockRejectedValue(new Error("Role unavailable"));
  const source = { ...presets[1], assigned_bot_ids: ["shared", "private-id"] };
  const { slug, ...draft } = source;
  const ui = await mountAiPage(<CustomRolesPanel catalog={{ ...catalog, presets: [source] }} bots={bots} th={false} />, offline);
  await ui.click("preset-" + slug);
  const form = tags(ui.container, "FORM")[0];
  const input = searchField(form);
  expect(summary(form)).toBe("Tabs 3 · Bots 1 · Tools 4");
  await change(input, option("finance").label_th);
  expect(ui.get("tab-finance").getAttribute("aria-checked")).toBe("true");
  await ui.click("tab-finance");
  await change(input, option(kb).label_th);
  expect(ui.get("tool-" + kb).getAttribute("aria-checked")).toBe("true");
  await ui.click("tool-" + kb);
  await change(input, "Helper");
  expect(ui.get("bot-shared").getAttribute("aria-checked")).toBe("true");
  await ui.click("bot-shared");
  expect(summary(form)).toBe("Tabs 2 · Bots 0 · Tools 3");
  expect(form.textContent).toContain(scopeNote(false));
  await ui.click("save-custom-role");
  expect(save.mock.calls).toStrictEqual([[{
    ...draft, allowed_tabs: ["erp", "settings"], assigned_bot_ids: ["private-id"],
    allowed_tools: ["list_invoices", "list_expenses", "get_finance_overview"],
  }, undefined]]);
  expect(ui.fetcher).not.toHaveBeenCalled();
});

it.each([true, false])("renders hidden-only and empty roles identically and preserves both payloads (Thai %s)", async th => {
  const save = vi.spyOn(custom, "saveCustomRole").mockRejectedValue(new Error("Role unavailable"));
  const { name_th, name_en, category, base_preset, erp_read_only } = presets[1];
  const empty = { name_th, name_en, category, base_preset, erp_read_only, allowed_tabs: [], allowed_tools: [], assigned_bot_ids: [] };
  const hidden = { ...empty, allowed_tabs: ["unlisted-tab"], allowed_tools: ["unlisted-tool"], assigned_bot_ids: ["private-id", "unlisted-bot"] };
  const items = structuredClone([{ ...empty, id: "first" }, { ...hidden, id: "second" }]);
  const ui = await mountAiPage(<CustomRolesPanel catalog={{ ...catalog, items }} bots={bots} th={th} />, offline);
  const [first, second] = tags(ui.container, "ARTICLE");
  expect(first.textContent).toEqual(second.textContent);
  expect(first.textContent).toContain(th ? "แท็บ 0 · บอท 0 · เครื่องมือ 0" : "Tabs 0 · Bots 0 · Tools 0");
  expect(ui.container.textContent).toContain(scopeNote(th));
  let previous: string | undefined;
  for (const role of items) {
    await ui.click("edit-role-" + role.id);
    const form = tags(ui.container, "FORM")[0];
    expect(form.textContent).toContain(scopeNote(th));
    expect(form.textContent).not.toMatch(/โหมดเฉพาะบอท|Bot-only mode|unlisted-|private-id|Hidden bot/);
    expect(elements(form).flatMap(el => [...el.attrs.values()]).join(" ")).not.toMatch(/unlisted-|private-id|Hidden bot/);
    const switches = tags(form, "BUTTON").filter(el => el.getAttribute("role") === "switch");
    expect(switches.length).toBeGreaterThan(0);
    expect(switches.every(el => el.getAttribute("aria-checked") === "false")).toBe(true);
    if (previous) expect(form.textContent).toEqual(previous);
    previous = form.textContent;
    await change(searchField(form), "unlisted-");
    expect(form.textContent).toContain(th ? "ไม่พบตัวเลือก" : "No matching choices");
    await ui.click("save-custom-role");
    await ui.click(button(form, th ? "ยกเลิก" : "Cancel"));
  }
  expect(save.mock.calls).toStrictEqual([[empty, "first"], [hidden, "second"]]);
  expect(ui.fetcher).not.toHaveBeenCalled();
});

it.each([true, false])("counts role and direct grant entries without inferring people (Thai %s)", async th => {
  const members = Array.from({ length: 20 }, (_, i) => ({ ...member, id: "m" + i, roles: ["accountant"] }));
  const role = { subject_type: "role", subject_id: "accountant" };
  const direct = members.map(m => ({ subject_type: "user", subject_id: m.id }));
  const grants = [[], [role], [role, direct[0]], direct.slice(0, 10), [role, ...direct.slice(0, 10)]];
  const restricted = grants.map((entries, i) => ({ id: "b" + i, name: "Bot " + i, visibility: "roles", access_count: entries.length }));
  const ui = await mountAiPage(<BotAccessMatrix bots={[...restricted, ...bots]} roles={roles} members={members} canEdit={false} th={th} />, offline);
  const cards = tags(ui.container, "LI");
  expect(cards).toHaveLength(6);
  const counts = cards.map(card => tags(card, "P").find(p => p.hasAttribute("data-tone"))!);
  expect(counts.map(p => p.getAttribute("data-tone"))).toEqual(["ok", "ok", "ok", "ok", "warn", "danger"]);
  expect(counts.map(p => p.textContent)).toEqual(th
    ? ["สิทธิ์ที่ตั้งไว้ 0 รายการ", "สิทธิ์ที่ตั้งไว้ 1 รายการ", "สิทธิ์ที่ตั้งไว้ 2 รายการ", "สิทธิ์ที่ตั้งไว้ 10 รายการ", "สิทธิ์ที่ตั้งไว้ 11 รายการ", "สมาชิกที่ใช้งานอยู่ 20 คน"]
    : ["0 grant entries", "1 grant entry", "2 grant entries", "10 grant entries", "11 grant entries", "Active members 20"]);
  const warning = th ? "จำนวนรายการเกินครึ่งหนึ่งของจำนวนสมาชิกที่ใช้งานอยู่" : "entry count exceeds half the active member count";
  expect(cards.map(card => card.textContent.includes(warning))).toEqual([false, false, false, false, true, false]);
  expect(cards[5].textContent).toContain(th ? "ทุกคนในบริษัท" : "Whole workspace");
  expect(ui.container.textContent).not.toMatch(/\d\s*\/\s*\d|people can use|เข้าถึงได้|Hidden bot/);
  expect(ui.fetcher).not.toHaveBeenCalled();
});

it.each([true, false])("distinguishes configured bot scope from diagram links, including inactive members (Thai %s)", async th => {
  await import("../routes/ops/AccessDiagram");
  const ui = await directory(th);
  await ui.click(button(ui.container, th ? "สิทธิ์เข้าถึงบอท" : "Bot access"));
  await settle();
  expect(ui.container.textContent).toContain(th ? "สีแดงหมายถึงบอทที่ตั้งค่าให้ใช้ได้ทั้งบริษัท" : "Red marks workspace-wide bots");
  expect(ui.container.textContent).toContain(th ? "สมาชิกที่ใช้งานอยู่ 1 คน" : "Active members 1");
  expect(ui.container.textContent).toContain(th ? "หนึ่งบทบาทนับเป็นหนึ่งรายการ" : "One role counts as one entry");
  expect(ui.container.textContent).toContain(th ? "สรุปจำนวนผู้ที่ใช้งานได้จริงจากยอดนี้ไม่ได้" : "do not show how many people can actually use a bot");
  await ui.click(button(ui.container, th ? "แผนภาพสิทธิ์ (Diagram)" : "Access diagram"));
  const graph = ui.get("access-diagram");
  expect(graph.textContent).toContain(th ? "4 บทบาท · 2 สมาชิก · 3 เส้นเชื่อม" : "4 roles · 2 members · 3 links");
  expect(graph.textContent).toContain(th ? "เส้นประ" : "Dashed lines");
  expect(graph.textContent).toContain(th ? "ป้ายระดับบัญชีหลัก" : "Base role badges");
  await ui.click(button(graph, "Test"));
  await ui.click(button(graph, "Second"));
  expect(graph.textContent).toContain(th ? "ร่วมกัน 1 รายการ" : "1 in common");
  await ui.click(button(graph, th ? "นักบัญชี" : "Accountant"));
  expect(graph.textContent).toContain(th ? "เชื่อมกัน" : "Linked");
  await ui.click(button(graph, th ? "คืนค่าเริ่มต้น" : "Reset view"));
  expect(graph.textContent).toContain(th ? "เลือกซ้ำเพื่อยกเลิก" : "Select again to deselect");
  expect(graph.textContent).not.toContain("unknown-role");
  expect(ui.fetcher).not.toHaveBeenCalled();
});
