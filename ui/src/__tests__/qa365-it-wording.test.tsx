import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { renderToStaticMarkup } from "react-dom/server";
import { expect, it, vi } from "vitest";
import CreateAccountModal from "../components/access/CreateAccountModal";
import { withItLabel } from "../lib/access-roles";
import * as accounts from "../lib/accountsApi";
import * as customRoles from "../lib/customRolesApi";
import { AccessPage } from "../routes/access";
import { settle, type FakeNode } from "./fakeDom";
import { elements, mountAiPage } from "./mountAiPage";

const roles = [
  { key: "owner", th: "เจ้าของ", en: "Owner", base_role: "owner" },
  { key: "admin", th: "ผู้ดูแลระบบ", en: "Admin", base_role: "admin" },
  { key: "member", th: "สมาชิก", en: "Member", base_role: "member" },
  { key: "technology_ops", th: "ฝ่ายเทคโนโลยี", en: "Technology", base_role: "member" },
];
const branches = [{ code: "A", name: "สาขากลาง" }];
const member = { id: "staff", name: "Test", base_role: "member", roles: ["technology_ops"], branches: ["A"], active: true };
const tags = (root: FakeNode, tag: string) => elements(root).filter(el => el.tagName === tag);

async function page(directory: Partial<accounts.AccountsDirectory>, locale = "th", policy?: accounts.ItPolicy) {
  await import("../components/access/ItGovernancePanel");
  vi.spyOn(accounts, "loadAccounts").mockResolvedValue({ is_owner: true, roles: roles.map(withItLabel), branches, members: [member], ...directory });
  vi.spyOn(customRoles, "loadCustomRoles").mockResolvedValue(null);
  vi.spyOn(accounts, "fetchItAudit").mockResolvedValue({ items: [] });
  const read = vi.spyOn(accounts, "fetchItPolicy");
  if (policy) read.mockResolvedValue(policy);
  else read.mockRejectedValue(new Error("Unavailable"));
  const ui = await mountAiPage(<AccessPage />, () => { throw new Error("Unexpected transport"); },
    () => localStorage.setItem("obserp:locale", locale));
  const button = (name: string) => tags(ui.container, "BUTTON").find(el => (el.getAttribute("aria-label") ?? el.textContent.trim()) === name);
  return { ...ui, button };
}

const switches = [
  ["it_can_create_bots", "IT สร้างบอทได้"],
  ["it_can_train_bots", "IT ฝึกสอนบอทได้"],
  ["it_can_publish_bots_without_owner", "IT เผยแพร่บอทได้โดยไม่รอเจ้าของ"],
  ["it_can_manage_external_apis", "IT จัดการ API ภายนอกได้"],
  ["it_can_create_staff_accounts", "IT สร้างบัญชีพนักงานได้"],
  ["it_can_view_staff_chats_redacted", "IT ดูแชตพนักงานแบบปิดข้อมูลส่วนตัวได้"],
] as const;

const policyWith = (enabled: keyof accounts.ItPolicy) =>
  Object.fromEntries(accounts.IT_POLICY_KEYS.map(key => [key, key === enabled])) as accounts.ItPolicy;

it.each(switches)("groups the owner's switches and toggles only %s in either direction", async (enabled, label) => {
  const policy = policyWith(enabled);
  let finish!: () => void;
  const save = vi.spyOn(accounts, "patchItPolicy")
    .mockImplementationOnce(patch => new Promise(resolve => { finish = () => resolve({ ...policy, ...patch }); }))
    .mockResolvedValue(policy);
  const ui = await page({}, "th", policy);
  await ui.click(ui.button("ควบคุมสิทธิ์ IT")!);
  const groups = tags(ui.container, "FIELDSET");
  expect(groups.map(group => tags(group, "LEGEND")[0].textContent)).toEqual(["งานบอท", "API ภายนอก", "บัญชีและแชตพนักงาน"]);
  const controls = groups.map(group => elements(group).filter(el => el.getAttribute("role") === "switch"));
  expect(controls.map(group => group.length)).toEqual([3, 1, 2]);
  expect(elements(ui.container).filter(el => el.getAttribute("role") === "switch")).toHaveLength(switches.length);
  expect(controls.flat().map(el => [el.getAttribute("aria-label"), el.getAttribute("aria-checked")]))
    .toEqual(switches.map(([key, label]) => [label, String(key === enabled)]));
  expect(controls.flat().every(el => !el.hasAttribute("disabled"))).toBe(true);
  await ui.click(ui.button(label)!);
  expect(save).toHaveBeenCalledTimes(1);
  expect(save.mock.calls[0][0]).toStrictEqual({ [enabled]: false });
  expect(ui.button(label)!.getAttribute("aria-checked")).toBe("false");
  expect(controls.flat().every(el => el.hasAttribute("disabled"))).toBe(true);
  finish();
  await settle();
  expect(controls.flat().every(el => !el.hasAttribute("disabled"))).toBe(true);
  await ui.click(ui.button(label)!);
  expect(save).toHaveBeenCalledTimes(2);
  expect(save.mock.calls[1][0]).toStrictEqual({ [enabled]: true });
  expect(ui.button(label)!.getAttribute("aria-checked")).toBe("true");
  expect(ui.fetcher).not.toHaveBeenCalled();
});

it("shows the English policy and group headings to an owner", async () => {
  const ui = await page({}, "en", policyWith("it_can_create_bots"));
  await ui.click(ui.button("IT controls")!);
  expect(tags(ui.container, "H3").map(el => el.textContent.trim())).toEqual(["What IT may do", "IT activity log"]);
  expect(tags(ui.container, "LEGEND").map(el => el.textContent)).toEqual(["Bot tasks", "External APIs", "Staff accounts and chats"]);
  expect(ui.fetcher).not.toHaveBeenCalled();
});

it("shows no groups or switches when the owner cannot load the policy", async () => {
  const ui = await page({});
  await ui.click(ui.button("ควบคุมสิทธิ์ IT")!);
  expect(ui.container.textContent).toContain("โหลดนโยบาย IT ไม่ได้");
  expect(tags(ui.container, "FIELDSET")).toHaveLength(0);
  expect(elements(ui.container).some(el => el.getAttribute("role") === "switch")).toBe(false);
  expect(ui.fetcher).not.toHaveBeenCalled();
});

for (const locale of ["th", "en"] as const) {
  const th = locale === "th";
  const itRole = th ? "ฝ่ายปฏิบัติการ IT" : "IT Operations";
  const hint = th
    ? "นโยบาย IT แยกสิทธิ์งานบอท API ภายนอก บัญชีและแชตพนักงาน ใช้เฉพาะเมื่อบทบาทฝ่ายปฏิบัติการ IT มีผลอยู่ ยกเว้นบัญชีที่มีระดับหลักเป็นเจ้าของหรือผู้ดูแลระบบ"
    : "IT policy sets separate permissions for bot tasks, external APIs, staff accounts and chats only when the IT Operations role is active. It does not apply to accounts with the Owner or Admin base role.";

  it.each([
    ["owner", true], ["admin", true], ["member", true], ["member", false],
  ] as const)(`${locale} owner sees policy scope in both forms for base %s, assigned IT %s`, async (base, withIt) => {
    const subject = { ...member, base_role: base, roles: withIt ? ["technology_ops"] : [], branches: withIt ? ["A"] : [] };
    const ui = await page({ members: [subject] }, locale);
    await ui.click(ui.button(th ? "ดูสิทธิ์ของ Test" : "Inspect Test")!);
    const inspector = ui.get("access-inspector");
    const headings = tags(inspector, "DT").map(el => el.textContent);
    const values = tags(inspector, "DD").map(el => el.textContent);
    expect(values).toEqual([
      roles.find(role => role.key === base)![locale], withIt ? itRole : "-",
      withIt ? "สาขากลาง" : th ? "ไม่ได้ระบุสาขา" : "No branches listed",
    ]);
    await ui.click(ui.button(th ? "แก้สิทธิ์/ตำแหน่ง Test" : "Edit roles Test")!);
    const edit = tags(ui.container, "FORM")[0];
    const checked = tags(edit, "INPUT").filter(el => (el as unknown as HTMLInputElement).checked);
    expect(checked.map(el => el.parentNode?.textContent)).toEqual(withIt ? [itRole, "สาขากลาง"] : []);
    await ui.click(ui.button(th ? "สร้างบัญชีใหม่" : "Create account")!);
    for (const form of [edit, ui.get("create-account-form")]) {
      expect(tags(form, "SELECT")[0].parentNode?.firstChild?.textContent).toBe(th ? "ระดับบัญชีหลัก (เลือกหนึ่งระดับ)" : "Base role (choose one)");
      expect(tags(form, "LEGEND").map(el => el.textContent).slice(0, 2)).toEqual(th
        ? ["ตำแหน่งงาน (เลือกได้หลายข้อ)", "สาขาที่มอบหมาย (เลือกได้หลายสาขา)"]
        : ["Job roles (select any)", "Assigned branches (select any)"]);
      expect(form.textContent).toContain(hint);
    }
    expect(headings).toEqual(th
      ? ["ระดับบัญชีหลัก", "ตำแหน่งที่มอบหมาย", "สาขาที่มอบหมาย"]
      : ["Base role", "Assigned job roles", "Assigned branches"]);
    expect(ui.fetcher).not.toHaveBeenCalled();
  });

  it(`${locale} restricted viewer sees neutral missing branch data and no controls`, async () => {
    const ui = await page({ is_owner: false, is_it_admin: true, can_create_accounts: false, members: [{ ...member, branches: undefined }] }, locale);
    await ui.click(ui.button(th ? "ดูสิทธิ์ของ Test" : "Inspect Test")!);
    expect(tags(ui.get("access-inspector"), "DD").at(-1)?.textContent).toBe(th ? "ไม่ได้ระบุสาขา" : "No branches listed");
    expect(ui.button(th ? "ควบคุมสิทธิ์ IT" : "IT controls")).toBeUndefined();
    expect(ui.button(th ? "สร้างบัญชีใหม่" : "Create account")).toBeUndefined();
    expect(ui.button(th ? "แก้สิทธิ์/ตำแหน่ง Test" : "Edit roles Test")).toBeUndefined();
    expect(elements(ui.container).some(el => el.getAttribute("role") === "switch")).toBe(false);
    expect(ui.fetcher).not.toHaveBeenCalled();
  });
}

it("hides the IT hint and branch choices in both forms without assignable IT or branches", async () => {
  const ui = await page({ is_owner: false, can_create_accounts: true, branches: [], members: [{ ...member, roles: [], branches: [] }] }, "en");
  await ui.click(ui.button("Edit roles Test")!);
  const edit = tags(ui.container, "FORM")[0];
  await ui.click(ui.button("Create account")!);
  for (const form of [edit, ui.get("create-account-form")]) {
    expect(form.textContent).toContain("Job roles (select any)");
    expect(form.textContent).not.toMatch(/IT policy|IT \/ AI Admin|Assigned branches/);
  }
  expect(ui.fetcher).not.toHaveBeenCalled();
});

it("keeps IT and account actions hidden for a legacy owner directory", async () => {
  const ui = await page({ legacy: true }, "en");
  expect(ui.button("Inspect Test")).toBeDefined();
  expect(ui.button("IT controls")).toBeUndefined();
  expect(ui.button("Edit roles Test")).toBeUndefined();
  expect(ui.button("Create account")).toBeUndefined();
  expect(ui.fetcher).not.toHaveBeenCalled();
});

it("keeps the English non-owner form limited to staff assignments and the original defaults", () => {
  const html = renderToStaticMarkup(
    <QueryClientProvider client={new QueryClient()}>
      <CreateAccountModal roles={roles.map(withItLabel)} branches={branches} bots={[]} isOwner={false} th={false} onClose={() => {}} />
    </QueryClientProvider>,
  );
  expect(html).toContain("Base role (choose one)");
  expect(html).toContain("Job roles (select any)");
  expect(html).toContain("Assigned branches (select any)");
  expect(html).toMatch(/<option [^>]*selected=""[^>]*>Member<\/option>/);
  expect(html).toContain('name="job_role" value="member"');
  expect(html).toContain('name="branch" value="A"');
  expect(html).not.toMatch(/technology_ops|IT \/ AI|value="owner"|name="mfa_mode"|type="checkbox"[^>]*checked=/);
});
