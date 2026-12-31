import { act } from "react";
import { expect, it, vi } from "vitest";
import * as accounts from "../lib/accountsApi";
import * as custom from "../lib/customRolesApi";
import { AccessPage } from "../routes/access";
import AccessDiagram from "../routes/ops/AccessDiagram";
import { FakeDocument, FakeElement, fire, settle, type FakeNode } from "./fakeDom";
import { elements, mountAiPage } from "./mountAiPage";

const roles = [
  { key: "owner", en: "Owner", th: "เจ้าของ" },
  { key: "member", en: "Member", th: "สมาชิก" },
  { key: "sales", en: "Sales", th: "ฝ่ายขาย" },
];
const owner = { id: "a", name: "Alpha", email: "alpha@team.invalid", active: true, base_role: "owner", roles: [] };
const staff = { id: "b", name: "Beta", email: "beta@team.invalid", active: true, base_role: "member", roles: ["sales"] };
const other = { ...owner, id: "c", name: "Gamma", email: "gamma@example.invalid", active: false };
const offline = () => { throw new Error("Unexpected transport"); };
const tags = (root: FakeNode, tag: string) => elements(root).filter(el => el.tagName === tag);
const button = (root: FakeNode, name: string) =>
  tags(root, "BUTTON").find(el => (el.getAttribute("aria-label") ?? el.textContent) === name)!;
const change = (input: FakeElement, value: string) => fire(input, "onChange", { target: { value } });

async function directory(th: boolean, secondOwner = false) {
  vi.spyOn(accounts, "loadAccounts").mockResolvedValue({
    roles, members: [owner, staff, { ...other, active: secondOwner }], is_owner: true,
    branches: Array.from({ length: 40 }, (_, i) => ({ code: String(i), name: "Site " + i })),
  });
  vi.spyOn(custom, "loadCustomRoles").mockResolvedValue(null);
  const ui = await mountAiPage(<AccessPage />, offline, () => localStorage.setItem("obserp:locale", th ? "th" : "en"));
  const search = tags(ui.container, "INPUT").find(el => el.getAttribute("aria-label") === (th ? "ค้นหาสมาชิก" : "Search members"))!;
  return { ...ui, search };
}

it.each([true, false])("counts visible matches and restores the directory heading (Thai %s)", async th => {
  const { container, search, fetcher } = await directory(th);
  const heading = tags(container, "H2").find(el => el.textContent.includes(th ? "สมาชิกบริษัท" : "Workspace members"))!;
  const title = th ? "สมาชิกบริษัท 3 คน" : "Workspace members (3)";
  expect(heading.textContent).toBe(title);
  for (const [term, count] of [["  BETA@TEAM.invalid ", 1], ["@team", 2], ["absent", 0], ["ฝ่ายขาย", 1]] as const) {
    await change(search, term);
    expect(tags(container, "LI")).toHaveLength(count);
    expect(heading.textContent).toBe(th ? `พบสมาชิก ${count} จากทั้งหมด 3 คน` : `Workspace members (${count} of 3)`);
    if (!count) expect(container.textContent).toContain(th ? "ไม่พบสมาชิกที่ตรงกับคำค้น" : "No member matches");
  }
  await change(search, "   ");
  expect(heading.textContent).toBe(title);
  await change(search, "alpha@");
  await change(search, "");
  expect(heading.textContent).toBe(title);
  expect(fetcher).not.toHaveBeenCalled();
});

it.each([true, false])("keeps the full roster for last-owner protection (second active owner %s)", async second => {
  const { container, search, fetcher } = await directory(false, second);
  await change(search, "alpha@");
  expect(button(container, "Suspend Alpha").hasAttribute("disabled")).toBe(!second);
  expect(fetcher).not.toHaveBeenCalled();
});

it.each([true, false])("returns Cancel to its own trigger, preserving the filter and discarding edits (Thai %s)", async th => {
  const save = vi.spyOn(accounts, "updateAccountRoles").mockRejectedValue(new Error("Unexpected save"));
  const { container, search, click, fetcher } = await directory(th);
  await change(search, "@team");
  const trigger = button(container, th ? "แก้สิทธิ์/ตำแหน่ง Beta" : "Edit roles Beta");
  await click(trigger);
  const form = tags(container, "FORM")[0];
  const initial = tags(form, "OUTPUT")[0].textContent;
  await fire(tags(form, "INPUT").find(el => el.parentNode?.textContent === "Site 39")!, "onChange");
  expect(tags(form, "OUTPUT")[0].textContent).not.toBe(initial);
  const cancel = button(form, th ? "ยกเลิก" : "Cancel");
  cancel.focus();
  await click(cancel);
  expect(save).not.toHaveBeenCalled();
  expect(trigger.getAttribute("aria-expanded")).toBe("false");
  expect(tags(container, "FORM")).toHaveLength(0);
  expect(trigger.ownerDocument?.activeElement === trigger).toBe(true);
  expect(tags(container, "LI")).toHaveLength(2);
  await click(trigger);
  expect(tags(container, "OUTPUT")[0].textContent).toBe(initial);
  expect(fetcher).not.toHaveBeenCalled();
});

function pendingSave() {
  let finish!: () => void;
  const result = new Promise<{ member: typeof staff }>(resolve => { finish = () => resolve({ member: staff }); });
  const save = vi.spyOn(accounts, "updateAccountRoles").mockReturnValue(result);
  return { save, finish };
}

it("does not move focus from another member when a pending mock save finishes", async () => {
  const { save, finish } = pendingSave();
  const { container, click, fetcher } = await directory(false);
  const trigger = button(container, "Edit roles Beta");
  await click(trigger);
  await click(button(container, "Save access"));
  expect(save).toHaveBeenCalledOnce();
  const next = button(container, "Edit roles Alpha");
  next.focus();
  await click(next);
  expect(button(tags(container, "FORM")[0], "Save access").hasAttribute("disabled")).toBe(false);
  await act(async () => finish());
  await settle();
  expect(trigger.getAttribute("aria-expanded")).toBe("false");
  expect(next.getAttribute("aria-expanded")).toBe("true");
  expect(next.ownerDocument?.activeElement === next).toBe(true);
  expect(fetcher).not.toHaveBeenCalled();
});

it.each([true, false])("announces a pending save and blocks Cancel and repeated submissions (Thai %s)", async th => {
  const { save, finish } = pendingSave();
  const { container, click, fetcher } = await directory(th);
  const trigger = button(container, th ? "แก้สิทธิ์/ตำแหน่ง Beta" : "Edit roles Beta");
  await click(trigger);
  const form = tags(container, "FORM")[0];
  const cancel = button(form, th ? "ยกเลิก" : "Cancel");
  const submit = button(form, th ? "บันทึกสิทธิ์" : "Save access");
  // Invoke the same handler twice before React can render the disabled button.
  const key = Object.keys(form).find(k => k.startsWith("__reactProps$"))!;
  const { onSubmit } = (form as unknown as Record<string, { onSubmit: (event: unknown) => void }>)[key];
  const event = { preventDefault: vi.fn() };
  await act(async () => { onSubmit(event); onSubmit(event); });
  await settle();
  expect(event.preventDefault).toHaveBeenCalledTimes(2);
  expect.soft(save).toHaveBeenCalledOnce();
  expect(submit.hasAttribute("disabled")).toBe(true);
  expect.soft(cancel.hasAttribute("disabled")).toBe(true);
  expect.soft(elements(form).find(el => el.getAttribute("role") === "status")?.textContent).toBe(th ? "กำลังบันทึกสิทธิ์…" : "Saving access…");
  await fire(cancel, "onClick");
  expect.soft(trigger.getAttribute("aria-expanded")).toBe("true");
  await act(async () => finish());
  await settle();
  expect(trigger.getAttribute("aria-expanded")).toBe("false");
  expect(fetcher).not.toHaveBeenCalled();
});

it.each(["inspect", "reopen", "filter"])("invalidates after editor unmount without closing or focusing a later panel (%s)", async action => {
  const { save, finish } = pendingSave();
  const { container, click, search, client, fetcher } = await directory(false);
  const invalidate = vi.spyOn(client, "invalidateQueries");
  const edit = () => button(container, "Edit roles Beta");
  await click(edit());
  await click(button(container, "Save access"));
  if (action === "filter") {
    await change(search, "Alpha");
    expect(edit()).toBeUndefined();
    await change(search, "");
  } else {
    await click(button(container, "Inspect Beta"));
  }
  const inspecting = action === "inspect";
  if (!inspecting) await click(edit());
  const panel = tags(container, inspecting ? "DL" : "FORM")[0];
  const focus = inspecting ? button(container, "Inspect Beta") : tags(panel, "SELECT")[0];
  focus.focus();
  if (!inspecting) {
    expect.soft(button(panel, "Cancel").hasAttribute("disabled")).toBe(true);
    await fire(panel, "onSubmit", { preventDefault() {} });
  }
  await act(async () => finish());
  await settle();
  expect(invalidate).toHaveBeenCalledWith({ queryKey: accounts.accountsQueryRoot });
  expect(container.contains(panel)).toBe(true);
  expect(focus.ownerDocument?.activeElement === focus).toBe(true);
  expect(save).toHaveBeenCalledOnce();
  if (!inspecting) expect(button(panel, "Cancel").hasAttribute("disabled")).toBe(false);
  expect(fetcher).not.toHaveBeenCalled();
});

it("keeps a failed editor available for Cancel or retry", async () => {
  const save = vi.spyOn(accounts, "updateAccountRoles").mockRejectedValueOnce(new Error("Retry later")).mockResolvedValue({ member: staff });
  const { container, click, fetcher } = await directory(false);
  const trigger = button(container, "Edit roles Beta");
  await click(trigger);
  await click(button(container, "Save access"));
  expect(container.textContent).toContain("Retry later");
  expect(button(container, "Cancel").hasAttribute("disabled")).toBe(false);
  await click(button(container, "Save access"));
  expect(save).toHaveBeenCalledTimes(2);
  expect(trigger.getAttribute("aria-expanded")).toBe("false");
  expect(fetcher).not.toHaveBeenCalled();
});

it.each([true, false])("uses the same zero-link description before selection for empty and unlisted roles (Thai %s)", async th => {
  const members = [owner, { ...owner, id: "hidden", name: "Hidden", roles: ["unlisted-key"] }];
  const { container } = await mountAiPage(<AccessDiagram roles={roles} members={members} self={-1} th={th} />, offline);
  const description = (name: string) => tags(button(container, name), "SMALL")[0].textContent;
  expect(description("Alpha")).toBe(description("Hidden"));
  expect(description("Alpha")).toContain(th ? "ไม่มีเส้นเชื่อมที่แสดง" : "No listed links");
  expect(container.textContent).not.toMatch(/unlisted-key|ยังไม่ได้รับบทบาท|No assigned role/);
});

it.each([true, false])("exposes one local, focusable list of permitted names per selection (Thai %s)", async th => {
  const longName = "Long".repeat(45);
  const members = [
    { ...staff, roles: ["sales", "sales", "unlisted-key"] },
    { ...other, name: longName, roles: ["sales"] },
    { ...owner, name: "private@example.invalid", roles: ["sales"] },
    { ...owner, id: "idle", name: "Idle", roles: ["unlisted-key"] },
    { ...owner, id: "empty", name: "Empty" },
    ...Array.from({ length: 40 }, (_, i) => ({ ...staff, id: "x" + i, name: "Sample " + i })),
  ];
  const { container, click, fetcher } = await mountAiPage(<AccessDiagram roles={roles} members={members} self={-1} th={th} />, offline);
  const sales = th ? "ฝ่ายขาย" : "Sales";
  const role = button(container, sales);
  const person = button(container, "Beta");
  const local = (el: FakeElement) => elements(el.parentNode!).find(node => node.getAttribute("class") === "access-connections");
  expect(local(role)).toBeUndefined();
  role.focus();
  await fire(role, "onClick", { detail: 0 });
  const list = local(role)!;
  expect(list).toBeDefined();
  expect(list.getAttribute("tabindex")).toBe("0");
  expect(list.getAttribute("aria-label")).toContain(sales);
  const move = button(container, (th ? "ย้าย " : "Move ") + sales);
  expect(role.nextSibling === move && move.nextSibling === list).toBe(true);
  list.focus();
  expect(list.ownerDocument?.activeElement === list).toBe(true);
  expect(list.textContent).toContain(longName + (th ? " (ระงับสิทธิ์)" : " (Deactivated)"));
  expect(list.textContent).toContain(th ? "ผู้ใช้ไม่มีชื่อแสดง" : "User without a display name");
  expect(list.textContent).toContain("Sample 39");
  expect(role.parentNode!.textContent.match(/Beta/g)).toHaveLength(1);
  await click(person);
  expect(local(person)!.textContent).toContain(sales);
  expect(local(role)).toBe(list);
  expect(elements(container).find(el => el.getAttribute("role") === "status")!.textContent).toContain(th ? "เชื่อมกัน" : "Linked");
  for (const name of ["Idle", "Empty"]) {
    const unlinked = button(container, name);
    await click(unlinked);
    expect(local(role)).toBeUndefined();
    expect(Boolean(local(person))).toBe(name === "Idle");
    expect(unlinked.textContent).toContain(th ? "ไม่มีเส้นเชื่อมที่แสดง" : "No listed links");
    expect(local(unlinked)).toBeUndefined();
  }
  expect(container.textContent + elements(container).flatMap(el => [...el.attrs.values()]).join(" ")).not.toMatch(/unlisted-key|private@|example\.invalid/);
  const inactive = button(container, longName);
  await click(inactive);
  expect(local(inactive)!.textContent).toContain(sales);
  await click(button(container, th ? "คืนค่าเริ่มต้น" : "Reset view"));
  expect(local(inactive)).toBeUndefined();
  expect(inactive.textContent).toContain(th ? "เชื่อมกับ" : "Linked to");
  expect(fetcher).not.toHaveBeenCalled();
});

it("remeasures the observed card when its selected links expand and collapse", async () => {
  // No layout in the DOM shim. Supply synthetic card sizes and deliver the resize callback.
  class Box extends FakeElement {
    querySelectorAll(selector: string) {
      return elements(this).filter(el => el.hasAttribute(selector.slice(1, -1)));
    }
    getBoundingClientRect() {
      if (this.getAttribute("class") === "access-links") return { top: 0, height: 240 };
      const expanded = elements(this).some(el => el.getAttribute("class") === "access-connections");
      return { top: 0, height: expanded ? 120 : 40 };
    }
  }
  vi.spyOn(FakeDocument.prototype, "createElement").mockImplementation(function (this: FakeDocument, tag) {
    return new Box(tag, this);
  });
  let resize!: () => void;
  const observed = new Set<FakeNode>();
  vi.stubGlobal("ResizeObserver", class {
    constructor(callback: () => void) { resize = callback; }
    observe(node: FakeNode) { observed.add(node); }
    disconnect() { observed.clear(); }
  });
  const { container, click, fetcher } = await mountAiPage(
    <AccessDiagram roles={roles} members={[staff]} self={-1} th={false} />, offline);
  const role = button(container, "Sales");
  const path = () => tags(container, "PATH")[0].getAttribute("d");
  expect(observed.has(role.parentNode!)).toBe(true);
  expect(path()).toMatch(/^M0 20 .*100 20$/);
  await click(role);
  await act(async () => resize());
  expect(path()).toMatch(/^M0 60 .*100 20$/);
  await click(role);
  await act(async () => resize());
  expect(path()).toMatch(/^M0 20 .*100 20$/);
  expect(fetcher).not.toHaveBeenCalled();
});
