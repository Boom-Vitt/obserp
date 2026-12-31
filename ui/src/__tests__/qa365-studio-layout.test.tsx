import { readFileSync } from "node:fs";
import { act } from "react";
import { expect, it, vi } from "vitest";
import StudioPage from "../routes/studio";
import { fire, settle, type FakeElement } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

const longName = "Reference".repeat(12);
const longValue = "REF0123456789".repeat(15);
const fields = [
  ["note", "text", longName, "หมายเหตุ"], ["choice", "selection", "Team", "ทีม"],
  ["day", "date", "Day", "วันที่"], ["qty", "integer", "Quantity", "จำนวน"],
  ["enabled", "boolean", "Enabled", "เปิดใช้"], ["code", "text", "Code", "รหัสเดิม"],
  ["cost", "satang", "Cost", "ราคา"], ["total", "computed", "Total", "รวม"],
].map(([field_key, field_type, label_en, label_th]) => ({
  field_key, field_type, label_en, label_th, required: field_key !== "cost", readonly: field_key === "code",
  options: field_key === "choice" ? ["Blue", "Green"] : undefined,
}));
const state = "pending".repeat(6);
const model = {
  model_key: "x_layout", label_en: "Sample", label_th: "ตัวอย่าง", fields, record_count: 1,
  states: [state, "draft", "approved"], transitions: { [state]: ["draft", "approved"] },
};
const row = { id: "R-1", revision: 4, state, data: {
  note: longValue, choice: "Blue", day: "2026-12-17", qty: 0, enabled: false, code: "A1",
} };
const populated = () => json({ items: [row], total: 1 });
const empty = () => json({ items: [], total: 0 });

async function mount(locale: string, search: () => Response | Promise<Response> = populated, models = [model]) {
  const writes: unknown[] = [];
  const domains: unknown[] = [];
  const ui = await mountAiPage(<StudioPage />, (url, init) => {
    if (url.endsWith("/models")) return json({ models, can_manage_schema: false });
    if (url.endsWith("/records/search")) {
      domains.push(JSON.parse(String(init?.body)).domain);
      return search();
    }
    if (url.endsWith("/records") && init?.method === "POST") {
      writes.push(JSON.parse(String(init.body)));
      return json({ ok: true });
    }
    throw new Error("Unexpected request " + url);
  }, () => localStorage.setItem("obserp:locale", locale));
  const nodes = () => elements(ui.container);
  const button = (text: string) => nodes().find(n => n.tagName === "BUTTON" && n.textContent === text)!;
  const status = () => nodes().find(n => n.getAttribute("role") === "status")?.textContent;
  const field = (text: string) => {
    const label = nodes().find(n => n.tagName === "LABEL" && n.textContent === text);
    expect(label, text).toBeDefined();
    return nodes().find(n => n.getAttribute("id") === label!.getAttribute("for"))!;
  };
  return { ...ui, nodes, button, status, field, domains, writes };
}

async function change(control: FakeElement, value: string) {
  Object.assign(control, { value, validity: { valid: true } });
  await fire(control, "onChange", { target: control, currentTarget: control });
}

// The project's DOM shim does not dispatch browser validity or keyboard events.
function handler(el: FakeElement, name: string) {
  const key = Object.keys(el).find(k => k.startsWith("__reactProps$"))!;
  return (el as unknown as Record<string, Record<string, (e: object) => void>>)[key][name];
}

it("uses the narrow container stack, preserves full labels and values and exposes keyboard actions", async () => {
  const ui = await mount("en");
  const table = ui.nodes().find(n => n.tagName === "TABLE")!;
  const frame = table.parentNode as FakeElement;
  expect(frame.getAttribute("class")).toContain("overflow-x-auto cl-fit-frame");
  expect(frame.getAttribute("role")).toBe("region");
  expect(frame.getAttribute("aria-label")).toBe("Records");
  expect(frame.getAttribute("tabindex")).toBe("0");
  expect(table.getAttribute("class")).toContain("cl-table-stack");
  const css = readFileSync(new URL("../styles/cream-ledger.css", import.meta.url), "utf8");
  expect(css).toMatch(/@container \(max-width: 960px\)\s*\{\s*\.cl-fit-frame \.cl-table-stack thead\s*\{\s*display: none/);
  expect(css).toMatch(/\.cl-fit-frame \.cl-table-stack td\[data-label\]::before\s*\{\s*content: attr\(data-label\)/);
  const header = elements(table).find(n => n.tagName === "TH" && n.textContent === longName)!;
  expect(header.getAttribute("class")).toContain("wrap min-w-32 [overflow-wrap:anywhere]");
  const cell = (name: string) => elements(table).find(n => n.getAttribute("data-label") === name)!;
  expect(cell(longName).textContent).toBe(longValue);
  expect(cell(longName).getAttribute("class")).toContain("whitespace-normal! [overflow-wrap:anywhere]");
  expect(cell("Quantity").textContent).toBe("0");
  expect(cell("Enabled").textContent).toBe("false");
  const badge = elements(cell("State"))[0];
  expect(badge.textContent.toLowerCase()).toBe(state);
  expect(badge.getAttribute("class")).toContain("whitespace-normal!");
  expect(badge.getAttribute("class")).toContain("overflow-visible!");
  expect(elements(table).find(n => n.tagName === "TH" && n.textContent === "Actions")?.getAttribute("class")).toContain("min-w-72");
  const actions = cell("Actions");
  expect(actions.getAttribute("class")).toContain("flex-col");
  const group = elements(actions)[0];
  expect(group.getAttribute("class")).toContain("cl-row");
  expect(group.getAttribute("class")).toContain("[&>button]:flex-none");
  expect(group.getAttribute("class")).toContain("[&>button]:max-w-full");
  const buttons = elements(group).filter(n => n.tagName === "BUTTON");
  expect(buttons.map(n => n.textContent)).toEqual(["Edit", "→ Draft", "→ Approved", "Archive record"]);
  for (const button of buttons) {
    expect(button.hasAttribute("disabled")).toBe(false);
    expect(button.getAttribute("tabindex")).not.toBe("-1");
    button.focus();
    expect(ui.container.ownerDocument?.activeElement).toBe(button);
  }
  const tr = actions.parentNode as FakeElement;
  expect(tr.getAttribute("tabindex")).toBe("0");
  const enter = (target: FakeElement) => act(async () => handler(tr, "onKeyDown")({ currentTarget: tr, target, key: "Enter", preventDefault() {} }));
  await enter(buttons[0]);
  expect(ui.find("record-view")).toBeNull();
  await enter(tr);
  expect(ui.get("record-view").textContent).toContain(longValue);
  expect(ui.writes).toEqual([]);
});

it.each(["th", "en"])("distinguishes an empty model list in %s without searching or offering privileged actions", async locale => {
  const ui = await mount(locale, empty, []);
  expect(ui.status()).toBe(locale === "th" ? "ไม่มีตารางข้อมูลที่ใช้ได้" : "No tables available.");
  expect(ui.domains).toEqual([]);
  expect(ui.find("orm-active-model-card")).toBeNull();
  expect(ui.button(locale === "th" ? "สร้างตารางใหม่" : "New table")).toBeUndefined();
});

it.each(["th", "en"])("separates pending, failed and empty records in %s and retries without disclosing diagnostics", async locale => {
  const th = locale === "th";
  let resolve!: (response: Response) => void;
  const pending = new Promise<Response>(done => { resolve = done; });
  const ui = await mount(locale, vi.fn().mockReturnValueOnce(pending).mockImplementation(empty), [{ ...model, record_count: 0 }]);
  expect(ui.status()).toBe(th ? "กำลังโหลดรายการ…" : "Loading records…");
  await act(async () => resolve(json({ message: "private diagnostics" }, 500)));
  await settle();
  expect(ui.status()).toBeUndefined();
  expect(ui.nodes().find(n => n.getAttribute("role") === "alert")?.textContent).toContain(th ? "โหลดรายการไม่สำเร็จ" : "Could not load records.");
  expect(ui.container.textContent).not.toContain("private diagnostics");
  await ui.click(ui.button(th ? "ลองใหม่" : "Retry"));
  expect(ui.status()).toBe(th ? "ยังไม่มีรายการในตารางนี้" : "No records in this table yet.");
  expect(ui.domains).toEqual([[], []]);
  expect(ui.nodes().some(n => n.tagName === "TABLE")).toBe(false);
});

it.each(["th", "en"])("uses server results and the applied filter in %s until Clear restores records", async locale => {
  const th = locale === "th";
  const ui = await mount(locale, vi.fn().mockImplementationOnce(populated).mockImplementationOnce(empty)
    .mockImplementationOnce(() => json({ items: [row], total: 107, has_more: true })).mockImplementation(populated),
    [{ ...model, record_count: 123 }]);
  const input = ui.nodes().find(n => n.getAttribute("aria-label") === (th ? "ค่าที่ค้นหา" : "Filter value"))!;
  const apply = () => ui.click(ui.button(th ? "กรอง" : "Filter"));
  await change(input, "draft");
  expect(ui.status()).toBeUndefined();
  await apply();
  const noMatch = th ? "ไม่พบรายการที่ตรงกับตัวกรอง" : "No records match this filter.";
  expect(ui.status()).toContain(noMatch);
  expect(ui.status()).toContain(th ? "ล้าง" : "Clear");
  expect(ui.status()).toContain(th ? "ตรงกับตัวกรอง 0 รายการ" : "Matches: 0");
  expect(ui.status()).toContain(th ? "ทั้งหมด 123 รายการ" : "Table total: 123");
  expect(ui.get("orm-model-select").textContent).toContain("123");
  expect(ui.nodes().some(n => n.tagName === "TABLE")).toBe(false);
  await change(input, state);
  expect(ui.status()).toContain(noMatch);
  await apply();
  expect(ui.status()).toContain(th ? "ตรงกับตัวกรอง 107 รายการ" : "Matches: 107");
  expect(ui.status()).toContain(th ? "ทั้งหมด 123 รายการ" : "Table total: 123");
  await ui.click(ui.button(th ? "ล้าง" : "Clear"));
  expect(ui.status()).toBeUndefined();
  expect(ui.container.textContent).toContain(longValue);
  expect(ui.domains).toEqual([[], [{ field: "state", op: "=", value: "draft" }], [{ field: "state", op: "=", value: state }], []]);
});

it.each(["th", "en"])("labels required fields in %s, focuses the first invalid control and clears each corrected error", async locale => {
  const ui = await mount(locale);
  const th = locale === "th";
  const controls = (th ? ["หมายเหตุ *", "ทีม *", "วันที่ *"] : [longName + " *", "Team *", "Day *"]).map(ui.field);
  expect(controls.map(n => n.tagName)).toEqual(["INPUT", "SELECT", "INPUT"]);
  expect(controls[2]).toHaveProperty("type", "date");
  const optional = ui.field(th ? "ราคา (บาท)" : "Cost (baht)");
  expect(optional.hasAttribute("required")).toBe(false);
  expect(optional.hasAttribute("pattern")).toBe(false);
  const pattern = new RegExp(controls[0].getAttribute("pattern")!);
  expect(pattern.test("   ")).toBe(false);
  expect(pattern.test(" 0 ")).toBe(true);
  expect(ui.field(th ? "รหัสเดิม *" : "Code *").hasAttribute("required")).toBe(true);
  for (const control of controls) {
    expect(control.hasAttribute("required")).toBe(true);
    const preventDefault = vi.fn();
    Object.assign(control, { form: { querySelector: (s: string) => s === ":invalid" ? controls[0] : null } });
    await act(async () => handler(control, "onInvalid")({ currentTarget: control, preventDefault }));
    expect(preventDefault).toHaveBeenCalled();
    expect(control.getAttribute("aria-invalid")).toBe("true");
    const message = ui.nodes().find(n => n.getAttribute("id") === control.getAttribute("aria-describedby"));
    expect(message?.getAttribute("role")).toBe("alert");
    expect(message?.textContent).toContain(th ? "กรุณา" : "Please");
  }
  expect(ui.container.ownerDocument?.activeElement).toBe(controls[0]);
  for (const [i, value] of ["Note", "Blue", "2026-12-17"].entries()) {
    await change(controls[i], value);
    expect(controls[i].hasAttribute("aria-invalid")).toBe(false);
    expect(controls[i].hasAttribute("aria-describedby")).toBe(false);
  }
  expect(ui.nodes().some(n => n.getAttribute("role") === "alert")).toBe(false);
  expect(ui.writes).toEqual([]);
});

it("keeps read-only edits disabled and preserves zero, false and omitted optional fields in the mock payload", async () => {
  const ui = await mount("en");
  await ui.click(ui.button("Edit"));
  const code = ui.field("Code");
  expect(code.hasAttribute("disabled")).toBe(true);
  expect(code.hasAttribute("required")).toBe(false);
  expect(ui.field("Quantity *").hasAttribute("required")).toBe(true);
  await ui.click(ui.button("Update"));
  expect(ui.writes).toEqual([{ model_key: "x_layout", id: row.id, expected_revision: 4,
    data: { note: longValue, choice: "Blue", day: "2026-12-17", qty: 0, enabled: false } }]);
});
