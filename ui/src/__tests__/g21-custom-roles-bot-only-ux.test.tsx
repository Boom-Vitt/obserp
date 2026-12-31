import { readFileSync } from "node:fs";
import { afterEach, expect, it } from "vitest";
import { mountBotUi } from "./botChatFixture";
import AiChat from "../components/ai/AiChat";
import { AuthContext, type SessionInfo } from "../components/AuthGate";
import { getActiveBotId, setActiveBotId } from "../lib/aiBotsApi";
import { AccessPage } from "../routes/access";
import { fire, settle } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";
import { railLinks, resolveRoleIdentity, ROUTE_ICONS } from "../components/AppShell";
import { buildAccess } from "../lib/access";

it("limits even privileged bot-only sessions to AI, bare root and the sign-out menu", () => {
  const access = buildAccess({ role: "owner", bot_only_mode: true, effective_tabs: ["erp"], default_home: "/erp" });
  expect(access.home).toBe("/ai");
  expect(access.canPath("/")).toBe(true);
  expect(["/ai", "/menu", "/ask", "/assistant", "/erp", "/finance", "/dashboard", "/data-factory", "/acl", "/reminders", "/settings"].filter(access.canPath)).toEqual(["/ai", "/menu"]);
  expect(buildAccess({ bot_only_mode: true }).legacy).toBe(false);
});

it("does not lock out owners when effective_tabs is empty without explicit bot_only_mode", () => {
  const ownerEmpty = buildAccess({ role: "owner", effective_tabs: [] });
  expect(ownerEmpty.customTabs).toBeUndefined();
  expect(ownerEmpty.canPath("/dashboard")).toBe(true);
  expect(ownerEmpty.canPath("/acl")).toBe(true);
  expect(ownerEmpty.canPath("/settings")).toBe(true);
  expect(buildAccess({ role: "owner" }).canPath("/dashboard")).toBe(true);

  const memberEmpty = buildAccess({ role: "member", permissions: ["assistant:access"], effective_tabs: [] });
  expect(memberEmpty.customTabs).toEqual([]);
  expect(memberEmpty.canPath("/ai")).toBe(true);
  expect(memberEmpty.canPath("/menu")).toBe(true);
  expect(memberEmpty.canPath("/dashboard")).toBe(false);
});

it("intersects effective_tabs with base RBAC, expands /erp sub-routes, allows / and /menu, and wires reminders icon", () => {
  const access = buildAccess({
    role: "member",
    permissions: ["assistant:access", "finance:access", "reports:access", "expenses:access", "clients:access"],
    effective_tabs: ["erp", "finance", "acl", "settings"],
  });
  expect(access.legacy).toBe(false);
  expect(access.canPath("/")).toBe(true);
  expect(access.canPath("/menu")).toBe(true);
  expect(access.canPath("/finance?month=1")).toBe(true);
  expect(access.canPath("/erp")).toBe(true);
  expect(access.canPath("/reports")).toBe(true);
  expect(access.canPath("/expenses")).toBe(true);
  expect(access.canPath("/erp-suite")).toBe(true);
  expect(access.canPath("/clients")).toBe(true);
  expect(access.canPath("/hospital")).toBe(false);
  expect(access.canPath("/deals")).toBe(false);
  expect(access.canPath("/acl")).toBe(false);
  expect(access.canPath("/settings")).toBe(false);
  for (const mobile of [true, false]) {
    expect(railLinks(access, mobile).map(link => link.to)).toEqual(["/ai", "/erp", "/finance"]);
  }

  const financeOnly = buildAccess({
    role: "member",
    permissions: ["assistant:access", "finance:access", "reports:access"],
    effective_tabs: ["finance"],
  });
  expect(financeOnly.canPath("/")).toBe(true);
  expect(financeOnly.canPath("/menu")).toBe(true);
  expect(financeOnly.canPath("/finance")).toBe(true);
  expect(financeOnly.canPath("/erp")).toBe(false);
  expect(financeOnly.canPath("/reports")).toBe(false);
  expect(financeOnly.canPath("/erp-suite")).toBe(false);

  expect(buildAccess({ role: "owner", effective_tabs: ["dashboard"] }).canPath("/3d")).toBe(false);
  expect(buildAccess({ role: "owner", effective_tabs: ["dashboard"], surface_mode: "harness" }).canPath("/dashboard")).toBe(false);
  expect(ROUTE_ICONS.reminders).toBeDefined();
});

it("prefers localized custom_roles[0] name over custom_role_label for English and Thai role badges", () => {
  const session = {
    role: "member",
    custom_role_label: "บัญชีและการเงิน",
    custom_roles: [{ id: "fin", name_th: "บัญชีและการเงิน", name_en: "Accountant / Finance" }],
  };
  expect(resolveRoleIdentity(session, undefined, false)?.label).toBe("Accountant / Finance");
  expect(resolveRoleIdentity(session, undefined, true)?.label).toBe("บัญชีและการเงิน");
});

it("does not clip desktop AccountMenu with overflow-y: auto on custom-tabs rail", () => {
  const css = readFileSync(new URL("../styles/oled-executive.css", import.meta.url), "utf8");
  expect(css).not.toMatch(/\.cl-rail\[data-custom-tabs\]\s*\{[^}]*overflow/s);
});

const accounts = "/api/v2/workspace/accounts";
const catalog = "/api/v2/workspace/custom-roles";
const presets = [
  ["normal_user_bot_only", "bot_only", "พนักงานทั่วไป (เฉพาะบอท)", "Normal User · Bot-Only", [] as string[]],
  ["accountant_erp", "finance", "บัญชีและการเงิน", "Accountant / Finance", ["erp", "finance"]],
  ["executive_board", "executive", "ผู้บริหาร / คณะกรรมการ", "CEO / Board Executive", ["erp", "dashboard"]],
  ["it_ai_admin", "it", "ฝ่ายปฏิบัติการ IT", "IT Operations", ["data-factory", "acl", "settings"]],
].map(([slug, category, name_th, name_en, allowed_tabs]) => ({
  slug, name_th, name_en, category, allowed_tabs,
  allowed_tools: [] as string[], assigned_bot_ids: [] as string[], erp_read_only: true,
}));
const role = { ...presets[0], id: "staff", base_preset: "normal_user_bot_only", name_th: "ฝ่ายขาย" };

it("explains who can create roles when the read-only catalog is empty", async () => {
  const { default: CustomRolesPanel } = await import("../components/access/CustomRolesPanel");
  const ui = await mountAiPage(<CustomRolesPanel th bots={[]} catalog={{
    items: [], presets: [], available_tabs: [], available_tools: [],
    is_owner: false, can_manage_all: false, can_manage_bot_only: false,
  }} />, () => json({}, 404));
  const empty = ui.get("custom-roles-empty");
  expect(empty.textContent).toContain("ยังไม่มีบทบาทกำหนดเอง");
  expect(empty.textContent).toContain("เฉพาะเจ้าของเวิร์กสเปซเท่านั้นที่สามารถสร้างและกำหนดบทบาทกำหนดเองได้");
});

async function acl(owner = true, missing = false) {
  await import("../components/access/CustomRolesPanel");
  const writes: { url: string; method: string; body?: unknown }[] = [];
  const ui = await mountAiPage(<AccessPage />, (url, init) => {
    if (init?.method && init.method !== "GET") {
      writes.push({ url, method: init.method, body: init.body && JSON.parse(String(init.body)) });
      return json(url === accounts ? { member: { id: "new" }, temp_password: "one-time" } : { role, ok: true });
    }
    if (url === accounts) return json({
      is_owner: owner, is_it_admin: !owner, can_create_accounts: true,
      roles: [{ key: "member", th: "สมาชิก", en: "Member" }],
      members: [{ id: "user", name: "Test", base_role: "member", roles: [], active: true, custom_role_ids: ["staff"] }],
      bots: [
        { id: "sales", name: "Sales", visibility: "roles", access_count: 2 },
        { id: "priv", name: "Private Draft", visibility: "private", access_count: 1 },
      ],
    });
    if (url === catalog && !missing) return json({
      items: [role, { ...presets[1], id: "fin", base_preset: "accountant_erp" }], presets,
      is_owner: owner, can_manage_all: owner, can_manage_bot_only: owner,
      available_tabs: [
        { key: "erp", label_th: "งาน ERP", label_en: "ERP" },
        { key: "finance", label_th: "การเงิน", label_en: "Finance" },
      ],
      available_tools: [
        { key: "search_knowledge_rag", label_th: "ค้นหาความรู้", label_en: "Search KB", group: "Knowledge" },
        { key: "list_invoices", label_th: "ดูใบแจ้งหนี้", label_en: "List Invoices", group: "Finance" },
      ],
    });
    return json({}, 404);
  });
  await settle();
  const button = (label: string) => elements(ui.container).find(e => e.tagName === "BUTTON" && e.textContent.trim() === label)!;
  return { ...ui, writes, button };
}

it("renders preset.slug keys, filters private bots, hides unimplemented erp_read_only, and saves selected items", async () => {
  const ui = await acl();
  await ui.click(ui.button("บทบาทกำหนดเอง"));
  await settle();
  for (const p of presets) {
    expect(ui.get(`preset-${p.slug}`).textContent).toContain(p.name_th);
  }
  expect(ui.find("preset-undefined")).toBeNull();
  await ui.click("preset-accountant_erp");
  expect(ui.get("tab-finance").getAttribute("aria-checked")).toBe("true");
  expect(ui.find("bot-priv")).toBeNull();
  expect(ui.find("erp-read-only")).toBeNull();
  await fire(ui.get("role-name-en"), "onChange", { target: { value: "Senior Accountant" } });
  await ui.click("bot-sales");
  await ui.click("tool-search_knowledge_rag");
  await ui.click("save-custom-role");
  expect(ui.writes).toEqual([{ url: catalog, method: "POST", body: {
    name_en: "Senior Accountant", name_th: "บัญชีและการเงิน", category: "finance", base_preset: "accountant_erp",
    allowed_tabs: ["erp", "finance"], assigned_bot_ids: ["sales"], allowed_tools: ["search_knowledge_rag"], erp_read_only: true,
  } }]);
});

it("keeps staff-account IT operators read only for custom roles", async () => {
  const ui = await acl(false);
  await ui.click(ui.button("บทบาทกำหนดเอง"));
  expect(ui.find("preset-normal_user_bot_only")).toBeNull();
  expect(ui.find("edit-role-fin")).toBeNull();
});

it("keeps the account directory usable when roles are unavailable", async () => {
  const ui = await acl(true, true);
  expect(ui.button("บทบาทกำหนดเอง")).toBeUndefined();
  expect(ui.container.textContent).toContain("Test");
});

it("edits a role and requires confirmation before deletion", async () => {
  const ui = await acl();
  await ui.click(ui.button("บทบาทกำหนดเอง"));
  await ui.click("edit-role-staff");
  await ui.click("bot-sales");
  await ui.click("save-custom-role");
  expect(ui.writes[0]).toMatchObject({ method: "PATCH", url: catalog + "/staff", body: { assigned_bot_ids: ["sales"] } });
  await ui.click("delete-role-staff");
  expect(ui.writes).toHaveLength(1);
  await ui.click("confirm-delete-role");
  expect(ui.writes[1]).toMatchObject({ method: "DELETE", url: catalog + "/staff" });
});

it("shows role pills and preserves existing assignments when adding another role", async () => {
  const ui = await acl();
  expect(ui.container.textContent).toContain("ฝ่ายขาย");
  await ui.click("assign-roles-user");
  await ui.click("assign-fin");
  await ui.click("save-assignments");
  expect(ui.writes).toEqual([{ method: "PUT", url: accounts + "/user/custom-roles", body: { custom_role_ids: ["staff", "fin"] } }]);
});

it("passes custom_role_ids atomically in POST /accounts and hides private bots", async () => {
  await import("../components/access/CreateAccountModal");
  const ui = await acl(true, false);
  await ui.click(ui.button("สร้างบัญชีใหม่"));
  const form = ui.get("create-account-form");
  expect(form.textContent).toContain("Sales");
  expect(form.textContent).not.toContain("Private Draft");
  const fields = elements(form);
  for (const [name, value] of [["name", "User"], ["email", "user@example.invalid"], ["custom_role", "fin"]]) {
    const field = fields.find(e => e.getAttribute("name") === name || (e as unknown as HTMLInputElement).name === name);
    expect(field, name).toBeDefined();
    await fire(field!, "onChange", { target: { value } });
  }
  await fire(form, "onSubmit", { preventDefault() {} });
  expect(ui.writes).toHaveLength(1);
  expect(ui.writes[0]).toMatchObject({
    method: "POST",
    url: accounts,
    body: { name: "User", email: "user@example.invalid", custom_role_ids: ["fin"] },
  });
  expect(ui.container.textContent).toContain("one-time");
});

afterEach(() => setActiveBotId(null));

function chat(session: Partial<SessionInfo>, items = [
  { id: "a", name: "Assistant", effective_tools: ["search_knowledge_rag"] },
  { id: "b", name: "Support", effective_tools: [] },
]) {
  return mountBotUi(
    <AuthContext.Provider value={{
      ready: true, status: "authenticated", session: { authenticated: true, permissions: ["assistant:access", "assistant:create"], ...session },
      signOut: async () => {}, clearLanding() {}, landing: false,
    }}><AiChat /></AuthContext.Provider>,
    url => url.endsWith("/ai/bots") ? json({ items }) : undefined,
  );
}

it("never mounts a default composer for an unassigned bot-only user", async () => {
  const ui = await chat({ bot_only_mode: true, permissions: [] }, []);
  expect(ui.container.textContent).toContain("ยังไม่มีผู้ช่วย AI ที่ได้รับมอบหมาย — กรุณาติดต่อทีม AI หรือเจ้าขององค์กร");
  expect(ui.find("kb-input")).toBeNull();
});

it("keeps agent tools out of @ choices and preserves the draft when choosing OCR", async () => {
  const ui = await chat({
    effective_tools: ["search_knowledge_rag", "list_invoices"],
  });
  await ui.change("kb-input", "user@example.com");
  expect(ui.find("composer-plus-menu")).toBeNull();
  await ui.change("kb-input", "ลอง @");
  expect(ui.get("composer-plus-menu").textContent).not.toContain("ค้นหาฐานความรู้บริษัท");
  expect(ui.find("composer-tool-search_knowledge_rag")).toBeNull();
  expect(ui.find("composer-tool-list_invoices")).toBeNull();
  expect(ui.get("composer-action-image")).toBeTruthy();
  expect(ui.get("composer-action-ocr")).toBeTruthy();
  expect(ui.get("composer-action-voice")).toBeTruthy();
  await ui.click("composer-action-ocr");
  expect(ui.find("composer-plus-menu")).toBeNull();
  expect((ui.get("kb-input") as unknown as HTMLTextAreaElement).value).toBe("ลอง ");
});

it("keeps image/ocr/voice visible without offering session tools when no bot is active", async () => {
  const ui = await chat({ role: "owner", effective_tools: ["list_invoices", "get_finance_overview"] }, []);
  await ui.click("composer-plus");
  expect(ui.get("composer-action-image")).toBeTruthy();
  expect(ui.get("composer-action-ocr")).toBeTruthy();
  expect(ui.get("composer-action-voice")).toBeTruthy();
  expect(ui.find("composer-tool-list_invoices")).toBeNull();
  expect(ui.find("composer-tool-get_finance_overview")).toBeNull();
});

it("selects an assigned bot and does not treat an empty bot effective_tools allowlist as missing", async () => {
  setActiveBotId("b");
  const ui = await chat({ effective_tools: ["list_invoices", "search_knowledge_rag"] });
  await ui.click("composer-plus");
  expect(ui.find("composer-tool-list_invoices")).toBeNull();
  expect(ui.find("composer-tool-search_knowledge_rag")).toBeNull();
  expect(ui.get("composer-action-image")).toBeTruthy();
  expect(ui.get("composer-action-voice")).toBeTruthy();
  expect(ui.get("composer-bot-b").textContent).toContain("Bot");
  await ui.click("composer-bot-a");
  expect(getActiveBotId()).toBe("a");
});

it("hides OCR action for bot-only users while keeping image and voice actions", async () => {
  const ui = await chat({ bot_only_mode: true, effective_tools: ["search_knowledge_rag"] });
  await ui.click("composer-plus");
  expect(ui.get("composer-action-image")).toBeTruthy();
  expect(ui.get("composer-action-voice")).toBeTruthy();
  expect(ui.find("composer-action-ocr")).toBeNull();
});

it("sizes the tools menu as a centered scrollable dialog only on desktop", async () => {
  const ui = await chat({ role: "owner" });
  await ui.click("composer-plus");
  const css = elements(ui.get("composer-plus-menu")).find(e => e.tagName === "STYLE")?.textContent;
  expect(css).toContain("@media (min-width: 1024px)");
  expect(css).toContain("inline-size: min(100vw - 32px, 640px)");
  expect(css).toContain("max-block-size: calc(100dvh - 32px)");
  expect(css).toContain("translate(-50%, -50%)");
  expect(css).toContain("overflow-y: auto");
});

it("keeps the role list beside the editor on desktop and hides it while editing on mobile", async () => {
  const ui = await acl();
  await ui.click(ui.button("บทบาทกำหนดเอง"));
  await ui.click("edit-role-staff");
  const layout = elements(ui.container).find(e => e.getAttribute("class")?.includes("lg:grid-cols-2"));
  const list = elements(ui.container).find(e => e.getAttribute("class")?.includes("hidden lg:block"));
  expect(layout?.contains(ui.get("role-name-en"))).toBe(true);
  expect(layout?.contains(list!)).toBe(true);
  expect(list?.contains(ui.get("edit-role-staff"))).toBe(true);
});
