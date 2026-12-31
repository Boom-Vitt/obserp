import { onlineManager } from "@tanstack/react-query";
import { act, useState } from "react";
import { expect, it, vi } from "vitest";
import { AuthContext, useAuthSession, type SessionInfo } from "../components/AuthGate";
import StudioPage from "../routes/studio";
import { FakeDocument, type FakeElement, fire, settle } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

const existing = {
  id: "sample_tools", model_key: "x_tools", label_en: "Tools", label_th: "เครื่องมือ",
  summary_en: "Track tools", summary_th: "ติดตามเครื่องมือ", module: "ops", field_count: 12,
};
const other = {
  id: "sample_parts", model_key: "x_parts", label_en: "Parts", label_th: "ชิ้นส่วน",
  summary_en: "List parts", summary_th: "รายการชิ้นส่วน", module: "supply", field_count: 7,
};
const model = { ...existing, states: [], fields: [], record_count: 0 };
const catalog = { models: [model], templates: [existing, other], can_manage_schema: true };
const install = (id: string) => ["POST", "/api/v2/orm/templates/install", { template_id: id }];
const uncertain = "Could not verify installation. Check the table before retrying.";

function delayedResponse() {
  let resolve!: (response: Response) => void;
  const pending = new Promise<Response>(done => { resolve = done; });
  const finish = async (response: Response) => {
    await act(async () => resolve(response));
    await settle();
  };
  return { pending, finish };
}

async function mount(locale = "en", respond = async () => json({ ok: true, model }), canManage = true) {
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
  const data = { ...catalog, can_manage_schema: canManage };
  const readCatalog = vi.fn((): Response | Promise<Response> => json(data));
  const searches: string[] = [];
  let setSession!: (changes: Partial<SessionInfo>) => void;
  function SessionFixture() {
    const auth = useAuthSession();
    const [changes, update] = useState<Partial<SessionInfo>>({});
    setSession = update;
    const session = { ...auth.session!, ...changes };
    return <AuthContext.Provider value={{ ...auth, session, ready: session.authenticated }}><StudioPage /></AuthContext.Provider>;
  }
  const ui = await mountAiPage(<SessionFixture />, (url, init) => {
    if (url.endsWith("/models") && (!init?.method || init.method === "GET")) {
      return readCatalog();
    }
    if (url.endsWith("/records/search")) {
      searches.push(JSON.parse(String(init?.body)).model_key);
      return json({ items: [] });
    }
    writes.push([init?.method, url, init?.body && JSON.parse(String(init.body))]);
    return respond();
  }, () => localStorage.setItem("obserp:locale", locale));
  const nodes = () => elements(ui.container);
  const button = (label: string) => {
    const found = nodes().find(n => n.tagName === "BUTTON" && n.textContent.includes(label));
    if (!found) throw new Error("Missing button " + label);
    return found;
  };
  const dialog = () => nodes().find(n => n.tagName === "DIALOG" && n.hasAttribute("open"));
  const focus = () => ui.container.ownerDocument?.activeElement;
  const update = async (changes: Partial<typeof catalog>) => {
    Object.assign(data, changes);
    await act(async () => { ui.client.setQueryData(["orm", "models"], { ...data }); });
    await settle();
  };
  const open = async (tpl = existing) => {
    const trigger = button(locale === "th" ? tpl.label_th : tpl.label_en);
    trigger.focus();
    await fire(trigger, "onClick", { currentTarget: trigger });
    return trigger;
  };
  if (canManage) await ui.click(button(locale === "th" ? "สร้างตารางใหม่" : "New table"));
  const changeSession = (changes: Partial<SessionInfo>) => act(async () => setSession(changes));
  return { ...ui, button, dialog, open, writes, focus, update, data, searches, readCatalog, changeSession };
}

// The fake DOM has no native dialog events, keyboard navigation or same-tick clicks.
function handlers(el: FakeElement) {
  const key = Object.keys(el).find(k => k.startsWith("__reactProps$"))!;
  return (el as unknown as Record<string, Record<string, (e: object) => void>>)[key];
}

async function escape(el: FakeElement) {
  const preventDefault = vi.fn();
  await act(async () => handlers(el).onCancel({ preventDefault }));
  expect(preventDefault).toHaveBeenCalled();
}

async function nativeClose(dialog: FakeElement) {
  dialog.removeAttribute("open");
  await act(async () => handlers(dialog).onClose?.({ currentTarget: dialog }));
  await settle();
}

it.each(["en", "th"])("describes matching schema defaults and possible restoration for both reviews in %s", async locale => {
  const ui = await mount(locale);
  for (const tpl of [existing, other]) {
    await ui.open(tpl);
    const dialog = ui.dialog()!;
    const impact = elements(dialog).find(n => n.getAttribute("id") === "orm-template-impact")!.textContent;
    for (const phrase of locale === "th"
      ? ["ชื่อ", "สถานะ", "สิทธิ์การอ่านและเขียน", "ค่าเริ่มต้นของแม่แบบ", "กู้คืนตารางที่เก็บถาวร", "คำนวณค่า"]
      : ["names", "states", "read and write permissions", "template defaults", "restore archived tables", "recalculate values"]) {
      expect(impact).toContain(phrase);
    }
    if (tpl === other) expect(impact).toContain(locale === "th" ? "หากมีตาราง" : "If this model key");
    await escape(dialog);
  }
  expect(ui.writes).toEqual([]);
});

it.each(["en", "th"])("reviews an existing model key without submitting the install request in %s", async locale => {
  const ui = await mount(locale);
  const th = locale === "th";
  expect(ui.writes).toEqual([]);
  const trigger = await ui.open();
  expect(ui.writes).toEqual([]);
  expect(trigger.getAttribute("aria-haspopup")).toBe("dialog");
  expect(trigger.textContent).toContain(th ? "มีตารางแล้ว" : "existing table");
  const dialog = ui.dialog()!;
  const byId = (id: string) => elements(dialog).find(n => n.getAttribute("id") === id)!;
  expect(byId(dialog.getAttribute("aria-labelledby")!).textContent).toContain(th ? "ตรวจสอบแม่แบบ เครื่องมือ" : "Review template Tools");
  const description = dialog.getAttribute("aria-describedby")!.split(" ").map(id => byId(id).textContent).join(" ");
  for (const phrase of th
    ? ["ติดตามเครื่องมือ", "มีตารางที่ใช้รหัสนี้แล้ว", "อาจเปลี่ยน", "บันทึกโครงสร้าง", "เพิ่มรายการในประวัติ", "ไม่สามารถย้อนการติดตั้งจากหน้าประวัติ"]
    : ["Track tools", "already in use", "may update", "saves the table and field definitions", "adds a change log entry", "cannot undo"]) {
    expect(description).toContain(phrase);
  }
  expect(elements(dialog).filter(n => n.tagName === "DD").map(n => n.textContent)).toEqual(["ops", "x_tools", "12"]);
  const cancel = ui.button(th ? "ยกเลิก" : "Cancel");
  const confirm = ui.button(th ? "ยืนยันติดตั้งซ้ำ" : "Confirm reinstall");
  expect(ui.focus()).toBe(cancel);
  expect(confirm.getAttribute("type")).toBe("button");
  expect(ui.fetcher.mock.calls.filter(([url]) => url.endsWith("/records/search"))).toHaveLength(1);
  // Dispatch Tab to any handlers and simulate the browser's next button in DOM order.
  const tab = { key: "Tab", preventDefault: vi.fn() };
  await act(async () => {
    handlers(cancel).onKeyDown?.(tab);
    handlers(dialog).onKeyDown?.(tab);
  });
  const buttons = elements(dialog).filter(n => n.tagName === "BUTTON" && !n.hasAttribute("disabled"));
  if (!tab.preventDefault.mock.calls.length) buttons[buttons.indexOf(cancel) + 1]?.focus();
  expect(ui.focus()).toBe(confirm);
  expect(ui.writes).toEqual([]);
  await escape(dialog);
  expect(ui.dialog()).toBeUndefined();
  expect(ui.focus()).toBe(trigger);
  const next = await ui.open(other);
  expect(ui.dialog()?.textContent).toContain(th ? other.summary_th : other.summary_en);
  expect(ui.dialog()?.textContent).not.toContain(th ? "ติดตั้งซ้ำ" : "reinstall");
  await ui.click(ui.button(th ? "ยกเลิก" : "Cancel"));
  expect(ui.focus()).toBe(next);
  expect(ui.dialog()).toBeUndefined();
  expect(ui.writes).toEqual([]);
});

it("submits only the reviewed ID once, blocks pending actions, then refreshes and selects the result", async () => {
  let resolve!: (response: Response) => void;
  const pending = new Promise<Response>(done => { resolve = done; });
  const ui = await mount("en", () => pending);
  const trigger = await ui.open(other);
  expect(ui.writes).toEqual([]);
  const confirm = ui.button("Confirm install");
  const click = handlers(confirm).onClick;
  await act(async () => { click({}); click({}); });
  await settle();
  expect(confirm.hasAttribute("disabled")).toBe(true);
  expect(elements(ui.dialog()!).find(n => n.getAttribute("role") === "status")?.textContent).toContain("Installing");
  expect(ui.button("Cancel").hasAttribute("disabled")).toBe(true);
  await escape(ui.dialog()!);
  await fire(confirm, "onClick");
  await fire(ui.button("Review Tools"), "onClick");
  expect(ui.dialog()?.textContent).toContain(other.summary_en);
  expect(ui.writes).toEqual([install(other.id)]);
  const installed = { ...model, ...other };
  ui.data.models = [model, installed];
  await act(async () => resolve(json({ ok: true, model: installed })));
  await settle();
  expect(ui.dialog()).toBeUndefined();
  expect(ui.container.textContent).toContain("Installed template Parts");
  expect(ui.searches.at(-1)).toBe(other.model_key);
  expect(ui.focus()).toBe(trigger);
  expect(ui.writes).toEqual([install(other.id)]);
});

it.each([409, 200])("keeps a failed reinstall private and retries only on explicit confirmation (%s)", async status => {
  const respond = vi.fn(async () => json({ ok: true, model }))
    .mockResolvedValueOnce(json({ ok: false, message: "internal detail", model }, status));
  const ui = await mount("th", respond);
  await ui.open();
  ui.button("ยืนยันติดตั้งซ้ำ").focus();
  await ui.click(ui.button("ยืนยันติดตั้งซ้ำ"));
  expect(ui.writes).toEqual([install(existing.id)]);
  expect(ui.focus()).toBe(ui.button("ยกเลิก"));
  expect(elements(ui.dialog()!).find(n => n.getAttribute("role") === "alert")?.textContent).toContain("ลองอีกครั้ง");
  expect(ui.container.textContent).not.toContain("internal detail");
  await ui.click(ui.button("ยืนยันติดตั้งซ้ำ"));
  expect(ui.writes).toEqual([install(existing.id), install(existing.id)]);
  expect(ui.dialog()).toBeUndefined();
  expect(ui.container.textContent).toContain("ติดตั้งแม่แบบ เครื่องมือ แล้ว");
});

it("does not queue an offline confirmation for a future connection", async () => {
  const ui = await mount("en", async () => { throw new TypeError("offline"); });
  await ui.open();
  try {
    await act(async () => onlineManager.setOnline(false));
    await ui.click(ui.button("Confirm reinstall"));
    expect(ui.dialog()?.textContent).toContain("Could not verify installation");
    await ui.click(ui.button("Cancel"));
    await ui.open(other);
    expect(ui.dialog()?.textContent).not.toContain("Could not verify installation");
  } finally {
    await act(async () => onlineManager.setOnline(true));
    await settle();
  }
  expect(ui.writes).toEqual([install(existing.id)]);
});

it("rejects a successful response for a different model key", async () => {
  const ui = await mount();
  await ui.open(other);
  await ui.click(ui.button("Confirm install"));
  expect(ui.dialog()?.textContent).toContain("Could not verify installation");
  expect(ui.container.textContent).not.toContain("Installed template");
  expect(ui.writes).toEqual([install(other.id)]);
});

it("does not expose the picker without schema management", async () => {
  const ui = await mount("en", undefined, false);
  expect(ui.container.textContent).not.toContain("New table");
  expect(ui.container.textContent).not.toContain("Review Tools");
  expect(ui.writes).toEqual([]);
});

it.each([
  { can_manage_schema: false }, { templates: [other] }, { models: [] },
  { templates: [{ ...existing, field_count: 19 }, other] },
])("discards stale review on catalog change %# even before the next render", async changes => {
  const ui = await mount();
  await ui.open();
  const click = handlers(ui.button("Confirm reinstall")).onClick;
  await act(async () => {
    ui.client.setQueryData(["orm", "models"], { ...catalog, ...changes });
    click({});
  });
  await settle();
  expect(ui.dialog()).toBeUndefined();
  if ("can_manage_schema" in changes) {
    expect(ui.container.textContent).not.toContain("Review Tools");
    expect(ui.focus()?.textContent).toBe("Records");
  }
  await ui.update(catalog);
  expect(ui.dialog()).toBeUndefined();
  expect(ui.writes).toEqual([]);
});

it("keeps a stale response from selecting a model or leaking feedback into the next review", async () => {
  let resolve!: (response: Response) => void;
  const pending = new Promise<Response>(done => { resolve = done; });
  const ui = await mount("en", () => pending);
  await ui.open(other);
  await ui.click(ui.button("Confirm install"));
  await ui.update({ templates: [existing], models: [model, { ...model, ...other }] });
  expect(ui.dialog()).toBeUndefined();
  expect(ui.button("Review Tools").getAttribute("aria-disabled")).toBe("true");
  await ui.open();
  expect(ui.dialog()).toBeUndefined();
  await act(async () => resolve(json({ ok: true, model: other })));
  await settle();
  expect(ui.searches.at(-1)).toBe(existing.model_key);
  expect(ui.container.textContent).not.toContain("Installed template");
  await ui.open();
  expect(ui.dialog()?.textContent).toContain(existing.summary_en);
  expect(ui.writes).toEqual([install(other.id)]);
});

it.each(["en", "th"])("keeps a neutral late failure after the pending catalog changes in %s", async locale => {
  const request = delayedResponse();
  const ui = await mount(locale, () => request.pending);
  const th = locale === "th";
  await ui.open(other);
  await ui.click(ui.button(th ? "ยืนยันติดตั้ง" : "Confirm install"));
  await ui.update({ models: [model, { ...model, model_key: "x_other" }] });
  expect(ui.dialog()).toBeUndefined();
  await request.finish(json({ ok: false, message: "internal detail" }, 500));
  const alert = elements(ui.container).find(n => n.getAttribute("role") === "alert");
  expect(alert?.textContent).toBe(th ? "ยืนยันผลการติดตั้งไม่ได้ กรุณาตรวจสอบตารางก่อนลองอีกครั้ง" : uncertain);
  expect(ui.container.textContent).not.toContain("internal detail");
  expect(ui.readCatalog).toHaveBeenCalledTimes(2);
  await ui.open();
  expect(ui.dialog()?.textContent).toContain(th ? existing.summary_th : existing.summary_en);
  expect(elements(ui.container).some(n => n.getAttribute("role") === "alert")).toBe(false);
  expect(ui.writes).toEqual([install(other.id)]);
});

it("blocks retry during revalidation and requires a fresh review if the installation may have succeeded", async () => {
  const refresh = delayedResponse();
  const ui = await mount("en", async () => { throw new TypeError("interrupted"); });
  ui.readCatalog.mockReturnValueOnce(refresh.pending);
  await ui.open(other);
  const confirm = ui.button("Confirm install");
  await ui.click(confirm);
  expect(ui.dialog()?.textContent).toContain(uncertain);
  expect(ui.readCatalog).toHaveBeenCalledTimes(2);
  expect(confirm.hasAttribute("disabled")).toBe(true);
  await fire(confirm, "onClick");
  await refresh.finish(json({ ...catalog, models: [model, { ...model, ...other }] }));
  expect(ui.dialog()).toBeUndefined();
  expect(ui.container.textContent).toContain(uncertain);
  await ui.open(other);
  expect(ui.button("Confirm reinstall").hasAttribute("disabled")).toBe(false);
  expect(ui.dialog()?.textContent).not.toContain(uncertain);
  expect(ui.writes).toEqual([install(other.id)]);
});

it("keeps the uncertain outcome through a failed catalog refresh and recovers via a read-only retry", async () => {
  const ui = await mount("en", async () => json({ ok: false }, 500));
  ui.readCatalog.mockReturnValueOnce(json({}, 503));
  await ui.open();
  await ui.click(ui.button("Confirm reinstall"));
  expect(ui.dialog()).toBeUndefined();
  expect(ui.container.textContent).toContain(uncertain);
  expect(ui.container.textContent).not.toContain("Review Tools");
  expect(ui.focus()?.textContent).toBe(uncertain);
  await ui.click(ui.button("Retry"));
  expect(ui.readCatalog).toHaveBeenCalledTimes(3);
  await ui.open();
  expect(ui.focus()).toBe(ui.button("Cancel"));
  expect(ui.dialog()?.textContent).not.toContain(uncertain);
  expect(ui.writes).toEqual([install(existing.id)]);
});

it.each([true, false])("drops a natively closed pending preview and recovers after settlement (ok=%s)", async ok => {
  const request = delayedResponse();
  const ui = await mount("en", () => request.pending);
  const trigger = await ui.open(other);
  await ui.click(ui.button("Confirm install"));
  await nativeClose(ui.dialog()!);
  expect(elements(ui.container).some(n => n.tagName === "DIALOG")).toBe(false);
  expect(ui.focus()).toBe(trigger);
  await ui.open();
  expect(ui.dialog()).toBeUndefined();
  await request.finish(json({ ok, model: other }));
  expect(ui.container.textContent.includes(uncertain)).toBe(!ok);
  expect(ui.container.textContent).not.toContain("Installed template");
  expect(ui.readCatalog).toHaveBeenCalledTimes(2);
  await ui.open();
  expect(ui.focus()).toBe(ui.button("Cancel"));
  expect(ui.dialog()?.textContent).not.toContain(uncertain);
  expect(ui.writes).toEqual([install(other.id)]);
});

it.each([{ org_id: "next" }, { user_id: "next" }, { session_id: "next" }, { authenticated: false },
  { permissions: [] }, { role: "staff" }])("discards an attempt across an authorization change %# even if restored", async changes => {
  const request = delayedResponse();
  const ui = await mount("en", () => request.pending);
  await ui.open();
  await ui.click(ui.button("Confirm reinstall"));
  await ui.changeSession(changes);
  expect(ui.dialog()).toBeUndefined();
  await ui.changeSession({});
  // Restoring readiness can itself refresh the query.
  const readsBeforeFailure = ui.readCatalog.mock.calls.length;
  await request.finish(json({ ok: false, message: "internal detail" }, 500));
  expect(ui.container.textContent).not.toContain(uncertain);
  expect(ui.container.textContent).not.toContain("internal detail");
  expect(ui.readCatalog).toHaveBeenCalledTimes(readsBeforeFailure);
  await ui.open(other);
  expect(ui.dialog()?.textContent).toContain(other.summary_en);
  expect(ui.writes).toEqual([install(existing.id)]);
});

it("forgets outstanding feedback when catalog management rights are revoked", async () => {
  const request = delayedResponse();
  const ui = await mount("en", () => request.pending);
  await ui.open();
  await ui.click(ui.button("Confirm reinstall"));
  await ui.update({ can_manage_schema: false });
  await request.finish(json({ ok: false }, 500));
  expect(ui.container.textContent).not.toContain(uncertain);
  expect(ui.container.textContent).not.toContain("Review Tools");
  await ui.update(catalog);
  expect(ui.container.textContent).not.toContain(uncertain);
  expect(ui.readCatalog).toHaveBeenCalledTimes(1);
  expect(ui.writes).toEqual([install(existing.id)]);
});

it("forgets a visible failure on session change and ignores a late native close event for an open dialog", async () => {
  const ui = await mount("en", async () => json({}, 500));
  await ui.open();
  const dialog = ui.dialog()!;
  await act(async () => handlers(dialog).onClose?.({ currentTarget: dialog }));
  expect(ui.dialog()).toBe(dialog);
  await ui.click(ui.button("Confirm reinstall"));
  expect(ui.dialog()?.textContent).toContain(uncertain);
  await ui.changeSession({ org_id: "next" });
  expect(ui.dialog()).toBeUndefined();
  expect(ui.container.textContent).not.toContain(uncertain);
  await ui.changeSession({});
  expect(ui.container.textContent).not.toContain(uncertain);
  expect(ui.writes).toEqual([install(existing.id)]);
});

it("ignores stale close and confirm callbacks while a different review is open", async () => {
  const ui = await mount();
  const trigger = await ui.open();
  const dialog = ui.dialog()!;
  const staleClose = handlers(dialog).onClose;
  const staleConfirm = handlers(ui.button("Confirm reinstall")).onClick;
  await nativeClose(dialog);
  expect(ui.focus()).toBe(trigger);
  await ui.open(other);
  await act(async () => {
    staleConfirm({});
    staleClose({ currentTarget: dialog });
  });
  await settle();
  expect(ui.writes).toEqual([]);
  expect(ui.dialog()?.textContent).toContain(other.summary_en);
});
