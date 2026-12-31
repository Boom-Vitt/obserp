import { act } from "react";
import { expect, it, vi } from "vitest";
import StudioPage from "../routes/studio";
import { FakeDocument, type FakeElement, fire, settle } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

const model = {
  model_key: "x_test", label_th: "ตารางทดสอบ", label_en: "Sample", record_count: 1,
  states: ["draft", "approved"], transitions: { draft: ["approved"] },
  fields: [{ field_key: "note", field_type: "text", label_th: "หมายเหตุ", label_en: "Note" }],
};
const row = { id: "R-1", model_key: model.model_key, revision: 7, state: "draft", data: {} };
const actions = ["record_archive", "field_archive", "record_create", "record_update", "model_upsert",
  "field_upsert", "template_install", "constructor", "<bad>"];

async function mountStudio(write = async () => json({ ok: true }), canManage = true, locale = "th") {
  const create = FakeDocument.prototype.createElement;
  vi.spyOn(FakeDocument.prototype, "createElement").mockImplementation(function (this: FakeDocument, tag) {
    const el = create.call(this, tag);
    if (tag === "dialog") Object.assign(el, {
      showModal() { el.setAttribute("open", ""); },
      close() { el.removeAttribute("open"); },
    });
    return el;
  });
  const writes: unknown[] = [];
  const ui = await mountAiPage(<StudioPage />, (url, init) => {
    if (url.endsWith("/models")) return json({ models: [model], can_manage_schema: canManage });
    if (url.endsWith("/records/search")) return json({ items: [row] });
    if (url.endsWith("/records/group")) return json({ result: { groups: [] } });
    if (url.includes("/audit?")) return json({ items: actions.map((action, seq) => ({ action, seq, record_id: row.id })) });
    writes.push([init?.method, url, init?.body && JSON.parse(String(init.body))]);
    return write();
  }, () => localStorage.setItem("obserp:locale", locale));
  const nodes = () => elements(ui.container);
  const button = (text: string) => {
    const found = nodes().find((n) => n.tagName === "BUTTON" && (n.textContent === text || n.getAttribute("aria-label") === text));
    if (!found) throw new Error("Missing button " + text);
    return found;
  };
  const dialog = () => nodes().find((n) => n.tagName === "DIALOG" && n.hasAttribute("open"));
  const open = async (kind: "record" | "field") => {
    if (kind === "field") await ui.click(button("โครงสร้างฟิลด์"));
    const trigger = nodes().find((n) => n.tagName === "BUTTON" && n.getAttribute("aria-label")?.endsWith(kind === "record" ? " R-1" : " note"))!;
    trigger.focus();
    await fire(trigger, "onClick", { currentTarget: trigger });
    expect(writes).toEqual([]);
    expect(trigger.getAttribute("aria-label")).toBe(kind === "record" ? "เก็บถาวรรายการ R-1" : "เก็บถาวรฟิลด์ note");
    expect(dialog()?.textContent).toContain(kind === "record" ? "R-1" : "note");
    expect(ui.container.ownerDocument?.activeElement).toBe(button("ยกเลิก"));
    return trigger;
  };
  return { ...ui, button, dialog, open, writes };
}

// The shared fake DOM does not dispatch native dialog cancel events or same-tick clicks.
function handlers(el: FakeElement) {
  const key = Object.keys(el).find((k) => k.startsWith("__reactProps$"))!;
  return (el as unknown as Record<string, Record<string, (e: object) => void>>)[key];
}

it.each(["record", "field"] as const)("returns focus after cancel or native Escape for a %s without writes", async (kind) => {
  const ui = await mountStudio();
  for (const escape of [false, true]) {
    const trigger = await ui.open(kind);
    if (escape) {
      const dialog = ui.dialog()!;
      await act(async () => handlers(dialog).onCancel({ currentTarget: dialog, preventDefault() {} }));
    } else await ui.click(ui.button("ยกเลิก"));
    expect(ui.dialog()).toBeUndefined();
    expect(ui.container.ownerDocument?.activeElement).toBe(trigger);
    expect(ui.writes).toEqual([]);
  }
});

it("archives precisely the confirmed revision once, even with rapid and pending clicks", async () => {
  let resolve!: (value: Response) => void;
  const response = new Promise<Response>((done) => { resolve = done; });
  const ui = await mountStudio(() => response);
  await ui.open("record");
  expect(ui.dialog()?.textContent).toContain("ไม่ใช่การเปลี่ยนสถานะ");
  const confirm = ui.button("ยืนยันเก็บถาวรรายการ");
  const click = handlers(confirm).onClick;
  await act(async () => { click({}); click({}); });
  await settle();
  expect(confirm.hasAttribute("disabled")).toBe(true);
  await fire(confirm, "onClick");
  expect(ui.writes).toEqual([["DELETE", "/api/v2/orm/records?model=x_test&id=R-1&expected_revision=7", undefined]]);
  await act(async () => resolve(json({ ok: true })));
  await settle();
  expect(ui.dialog()).toBeUndefined();
  expect(ui.container.textContent).toContain("เก็บถาวรรายการแล้ว");
  expect(ui.container.ownerDocument?.activeElement).toBe(ui.button("รายการข้อมูล"));
});

it("archives a field separately and only after field confirmation", async () => {
  const ui = await mountStudio();
  await ui.open("field");
  expect(ui.dialog()?.textContent).toContain("หมายเหตุ");
  await ui.click(ui.button("ยืนยันเก็บถาวรฟิลด์"));
  expect(ui.writes).toEqual([["POST", "/api/v2/orm/models/fields", { model_key: "x_test", field_key: "note", action: "archive" }]]);
  expect(ui.dialog()).toBeUndefined();
  expect(ui.container.ownerDocument?.activeElement).toBe(ui.button("โครงสร้างฟิลด์"));
});

it("blocks confirmation if schema management disappears while the dialog is open", async () => {
  const ui = await mountStudio();
  await ui.open("field");
  await act(async () => {
    ui.client.setQueryData(["orm", "models"], { models: [model], can_manage_schema: false });
  });
  await settle();
  const confirm = ui.button("ยืนยันเก็บถาวรฟิลด์");
  expect(confirm.hasAttribute("disabled")).toBe(true);
  await fire(confirm, "onClick");
  await ui.click(ui.button("ยกเลิก"));
  expect(ui.writes).toEqual([]);
  expect(ui.container.ownerDocument?.activeElement?.textContent).toBe("โครงสร้างฟิลด์");
});

it.each(["record", "field"] as const)("keeps failed %s confirmation recoverable without automatic retries", async (kind) => {
  const ui = await mountStudio(async () => kind === "record" ? json({ message: "internal detail" }, 409) : json({ ok: false }));
  const trigger = await ui.open(kind);
  const label = kind === "record" ? "ยืนยันเก็บถาวรรายการ" : "ยืนยันเก็บถาวรฟิลด์";
  await ui.click(ui.button(label));
  expect(ui.writes).toHaveLength(1);
  const alert = elements(ui.dialog()!).find((el) => el.getAttribute("role") === "alert");
  expect(alert?.textContent).toContain("เก็บถาวรไม่สำเร็จ");
  expect(ui.container.textContent).not.toContain("internal detail");
  expect(ui.button(label).hasAttribute("disabled")).toBe(false);
  await ui.click(ui.button("ยกเลิก"));
  expect(ui.container.ownerDocument?.activeElement).toBe(trigger);
  expect(ui.writes).toHaveLength(1);
});

it("keeps status transitions separate and honors schema visibility", async () => {
  const ui = await mountStudio(undefined, false);
  await ui.click(ui.button("เปลี่ยนสถานะรายการ R-1 เป็น อนุมัติแล้ว"));
  expect(ui.dialog()).toBeUndefined();
  expect(ui.writes).toEqual([["POST", "/api/v2/orm/records", {
    model_key: "x_test", id: "R-1", state: "approved", data: {}, expected_revision: 7,
  }]]);
  await ui.click(ui.button("โครงสร้างฟิลด์"));
  expect(elements(ui.container).some((n) => n.getAttribute("aria-label") === "เก็บถาวรฟิลด์ note")).toBe(false);
});

it.each(["th", "en"])("localizes history in %s with a safe unknown-action label", async (locale) => {
  const ui = await mountStudio(undefined, true, locale);
  const th = locale === "th";
  await ui.click(ui.button(th ? "สรุปและประวัติแก้ไข" : "Summary and change log"));
  const cells = elements(ui.container).filter((n) => n.getAttribute("data-label") === (th ? "การทำงาน" : "Action"));
  expect(cells.map((cell) => cell.textContent)).toEqual(th
    ? ["เก็บถาวรรายการ", "เก็บถาวรฟิลด์", "สร้างรายการ", "แก้ไขรายการ", "บันทึกตาราง", "บันทึกฟิลด์", "ติดตั้งแม่แบบ", "การทำงานอื่น", "การทำงานอื่น"]
    : ["Archive record", "Archive field", "Create record", "Update record", "Save table", "Save field", "Install template", "Other action", "Other action"]);
  expect(ui.writes).toEqual([]);
});
