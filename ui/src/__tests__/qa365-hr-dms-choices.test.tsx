import { onlineManager } from "@tanstack/react-query";
import { act, useState } from "react";
import { describe, expect, it, vi } from "vitest";
import { AuthContext, type SessionInfo } from "../components/AuthGate";
import { HrDmsTab } from "../components/erp-suite/HrDmsTab";
import { getFixtureErpOverview } from "../components/erp-suite/fixtures";
import { calculatePayroll2026Local, postErpLeaveRequest, validateLpaLeaveLocal, type ErpLeaveInput, type ErpOverviewData } from "../lib/erpSuiteApi";
import { ErpSuitePage } from "../routes/erp-suite";
import { type FakeNode, FakeElement, fire, settle } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

vi.mock("@tanstack/react-router", () => ({ Link: "a", useSearch: () => ({ tab: "hr" }) }));

type Hr = ErpOverviewData["hr_dms"];
const date = "2026-12-17";
const a = { id: "TEST-A", name: "Alpha" };
const b = { id: "TEST-B", name: "Beta" };
const empty: Hr = { payroll_samples: [], leave_records: [], shifts: [], credentials: [], subscriptions: [], dms_sops: [] };
const full: Hr = {
  employees: [a, b],
  payroll_samples: [calculatePayroll2026Local(123456, "Test payslip")],
  saved_payroll: [{ period: "2026-11", gross_satang: 123456, sso_employee_satang: 1234 }],
  leave_records: [{ id: "L", employee_name: "Test leave", leave_type: "MATERNITY", days: 1, employer_paid_days: 1,
    sso_paid_days: 0, pay_rate_bps: 10000, status: "APPROVED", note: "Test" }],
  shifts: [{ shift_id: "S", staff_name: "Test shift", unit: "U", shift_window: "night", shift_date: date, role: "Test" }],
  credentials: [{ staff_name: "Test license", license_no: "C", profession: "Test", expires_at: date, days_left: 0, status: "VALID" }],
  subscriptions: [{ sub_no: "S", plan_name: "Test plan", unit_ref: "U", mrr_satang: 10000, arr_satang: 120000,
    next_billing_date: date, status: "ACTIVE" }],
  dms_sops: [{ doc_id: "D", title_en: "Test SOP", title_th: "ทดสอบ SOP", version: "v1", status: "ACTIVE", review_due_date: date, owner: "Test" }],
};
const permissions = ["payroll:access", "payroll:approve", "hr:access", "hr:create", "rosters:access",
  "credentialing:access", "dms:access", "subscriptions:access"];
const session: SessionInfo = { authenticated: true, permissions, org_id: "TEST", user_id: "U", session_id: "S", operating_site: "SITE" };
const lists = [
  ["erp-payroll-samples", "payroll rows", "รายการเงินเดือน", "Test payslip"],
  ["erp-leave-list", "leave records", "รายการลา", "Test leave"],
  ["erp-shifts-list", "shifts", "รายการกะ", "Test shift"],
  ["erp-sqe-list", "credential alerts", "รายการแจ้งเตือนใบประกอบวิชาชีพ", "Test license"],
  ["erp-subs-list", "subscriptions", "สัญญารายเดือน", "Test plan"],
  ["erp-dms-list", "controlled documents", "เอกสารควบคุม", "Test SOP"],
];

// The tiny DOM does not implement native form serialization or select synchronization.
function props(el: FakeElement) {
  const key = Object.keys(el).find(k => k.startsWith("__reactProps$"))!;
  return (el as unknown as Record<string, { value?: string; defaultValue?: string; name?: string;
    onSubmit: (event: unknown) => void; onChange?: unknown }>)[key];
}
const field = (form: FakeElement, name: string) => elements(form).find(el => props(el).name === name)!;
const tag = (form: FakeElement, name: string) => elements(form).find(el => el.tagName === name)!;
const value = (el: FakeElement) => (el as FakeElement & { value?: string }).value ?? props(el).value ?? props(el).defaultValue ?? "";
const change = async (el: FakeElement, next: string) => {
  Object.assign(el, { value: next });
  if (props(el).onChange) await fire(el, "onChange", { target: el, currentTarget: el });
};
async function submit(form: FakeElement, count = 1) {
  await act(async () => {
    for (let i = 0; i < count; i++) props(form).onSubmit({ preventDefault() {}, currentTarget: form });
  });
  await settle();
}

type State = { data: Hr; session: SessionInfo; busy: boolean; callback: boolean; ready: boolean };
async function mount(data: Hr = full, locale = "en", route = false, wire?: unknown) {
  vi.stubGlobal("FormData", class {
    values = new Map<string, string>();
    constructor(form: FakeElement) {
      for (const el of elements(form)) if (props(el).name && !el.hasAttribute("disabled")) this.values.set(props(el).name!, value(el));
    }
    get(name: string) { return this.values.get(name) ?? null; }
  });
  const leave = vi.fn(async (input: ErpLeaveInput) => validateLpaLeaveLocal(input.leave_type, input.days));
  const calculate = vi.fn(async (amount: number, name?: string) => calculatePayroll2026Local(amount, name));
  const save = vi.fn(async () => json({ period: "2026-12" }));
  const overview = { ...getFixtureErpOverview(), as_of: date, hr_dms: data };
  const read = vi.fn(async () => json(wire ?? overview));
  const post = vi.fn(async () => json(receipt));
  let update: (patch: Partial<State>) => void;
  function Panel() {
    const [state, setState] = useState<State>({ data, session, busy: false, callback: true, ready: true });
    update = patch => setState(prev => ({ ...prev, ...patch }));
    return <AuthContext.Provider value={{ ready: state.ready, session: state.session, status: "authenticated",
      signOut: async () => {}, landing: false, clearLanding() {} }}>
      {route ? <ErpSuitePage /> : <HrDmsTab asOf={date} data={state.data} isBusy={state.busy} onCalculatePayroll={calculate}
        onSubmitLeave={state.callback ? leave : undefined} />}
    </AuthContext.Provider>;
  }
  const page = await mountAiPage(<Panel />, route ? (url, init) => {
    if (url === "/api/v2/erp/overview" && init?.method === "GET") return read();
    if (url === "/api/v2/erp/hr/leave" && init?.method === "POST") return post();
    throw new Error("Unexpected request");
  } : save, () => window.localStorage.setItem("obserp:locale", locale));
  const payroll = () => page.get("save-payroll");
  const payChoice = () => field(payroll(), "employee");
  const leaveChoice = () => page.get("leave-employee-select");
  const leaveForm = () => {
    let node = leaveChoice().parentNode;
    while (node && node.nodeName !== "FORM") node = node.parentNode;
    return node as FakeElement;
  };
  const description = (el: FakeElement) => elements(page.container).find(n => n.hasAttribute("id") &&
    n.getAttribute("id") === el.getAttribute("aria-describedby"))?.textContent;
  async function choose(id: string) {
    await change(payChoice(), id);
    await change(leaveChoice(), id);
  }
  async function draft() {
    await choose(b.id);
    await change(field(payroll(), "salary"), "1234.56");
    await change(page.get("leave-days-input"), "9");
    await change(page.get("leave-birth"), "2026-12-01");
  }
  const submitBoth = async (count = 1) => { await submit(payroll(), count); await submit(leaveForm(), count); };
  const noWrites = () => {
    expect.soft(page.fetcher).not.toHaveBeenCalled();
    expect.soft(leave).not.toHaveBeenCalled();
  };
  function reset() {
    expect(props(payChoice()).value).toBe("");
    expect(props(leaveChoice()).value).toBe("");
    expect(value(field(payroll(), "salary"))).toBe("");
    expect(props(page.get("leave-birth")).value).toBe("");
    expect(props(page.get("leave-days-input")).value).toBe("120");
    expect(page.find("leave-validation-result")).toBeNull();
    expect(page.container.textContent).not.toContain("Saved ");
  }
  return { ...page, payroll, payChoice, leaveChoice, leaveForm, description, choose, draft, submitBoth, noWrites, overview, read, post,
    reset, leave, calculate, save, update: (patch: Partial<State>) => act(async () => update(patch)) };
}

describe.each(["en", "th"])("HR and documents in %s", locale => {
  const th = locale === "th";
  it("keeps omitted ERP figures and credential evidence unknown", async () => {
    const ui = await mount(empty, locale, true, { as_of: date, hr: {
      documents: [], credentials: [{ number: "QA-C", expiry: null, status: "other" }],
    } });
    const alerts = ui.get("erp-sqe-list").textContent;
    expect(alerts).toContain("QA-C");
    expect(alerts).not.toContain(date);
    expect(alerts).not.toContain("0d");
    expect(alerts).toContain(th ? "ไม่ทราบสถานะ" : "Unknown status");
    expect(ui.get("ex-tab-hr").textContent).not.toContain("0.00");
    expect(ui.find("erp-subs-mrr")).toBeNull();
  });

  it("preserves explicit zero and withholds summary outside the subscription grant", async () => {
    const ui = await mount(empty, locale, true, { as_of: date, hr: {
      credentials: [{ number: "QA-C", expiry: date, days_left: 0, status: "expiring" }],
      subscriptions: { subscriptions: [], mrr_satang: 0 },
    } });
    expect(ui.get("erp-sqe-list").textContent).toContain(date);
    expect(ui.get("erp-sqe-list").textContent).toContain("0d");
    expect(ui.get("ex-tab-hr").textContent).toContain("0.00");
    expect(ui.get("erp-subs-mrr").textContent).toContain("0.00");
    await ui.update({ session: { ...session, permissions: ["dms:access"] } });
    expect(ui.get("ex-tab-hr").textContent).not.toContain("0.00");
    expect(ui.find("erp-subs-mrr")).toBeNull();
  });

  it("uses the reported aggregate instead of adding rounded monthly amounts", async () => {
    const ui = await mount(empty, locale, true, { as_of: date, hr: {
      subscriptions: { mrr_satang: 12345, subscriptions: [{ id: "S", status: "active", mrr_satang: 12344 }] },
    } });
    expect(ui.get("ex-tab-hr").textContent).toContain("123.45");
    expect(ui.get("erp-subs-mrr").textContent).toContain("123.45");
    expect(ui.get("erp-subs-list").textContent).toContain("123.44");
  });

  it("explains missing, empty and unusable choices without assigning a cause or sending requests", async () => {
    const ui = await mount(empty, locale);
    for (const employees of [undefined, [], [{ id: " ", name: "X" }, { id: " X ", name: "Y" }, { id: "X", name: " " },
      { id: "T?A", name: "Invalid" }, { id: "A".repeat(41), name: "Long" }, a, { ...a, name: "Duplicate" }]]) {
      await ui.update({ data: { ...empty, employees } });
      if (!employees?.length) {
        expect(ui.find("save-payroll")).toBeNull();
        expect(ui.find("leave-submit-btn")).toBeNull();
        expect(ui.container.textContent).toContain(th ? "ทะเบียนพนักงาน" : "employee directory");
        ui.noWrites();
        continue;
      }
      const group = tag(ui.payroll(), "FIELDSET");
      expect(group.hasAttribute("disabled")).toBe(true);
      for (const control of [group, tag(ui.payroll(), "BUTTON"), ui.payChoice(), ui.leaveChoice(), ui.get("leave-submit-btn")]) {
        const hint = ui.description(control);
        expect(hint).toContain(th ? "รีเฟรช" : "refresh");
        expect(hint).toContain(employees?.length === 0 ? (th ? "ในมุมมองนี้" : "in this view") : (th ? "ยังไม่พร้อม" : "unavailable"));
      }
      for (const choice of [ui.payChoice(), ui.leaveChoice()]) {
        expect(choice.hasAttribute("disabled")).toBe(true);
        expect(choice.textContent.toLowerCase()).toContain(th ? "พนักงาน" : "employee");
        expect(elements(choice).filter(el => el.tagName === "OPTION")).toHaveLength(1);
      }
      expect(ui.get("leave-submit-btn").hasAttribute("disabled")).toBe(true);
      await ui.submitBoth();
      ui.noWrites();
    }
  });

  it("replaces header-only lists independently, keeping estimates and payroll records separate", async () => {
    const ui = await mount({ ...empty, employees: [a] }, locale);
    for (const [id, en, thai] of lists) {
      expect(ui.get(id).textContent).toContain(th ? thai : en);
      expect(ui.get(id).textContent).toContain(th ? "รีเฟรช" : "refresh");
      expect(tag(ui.get(id), "TABLE")).toBeUndefined();
    }
    const input = ui.get("payroll-gross-input");
    const form = input.parentNode!.parentNode as FakeElement;
    expect(value(input)).toBe("");
    expect(ui.find("payroll-net-pay")).toBeNull();
    expect(ui.find("payroll-preset-17500")).toBeNull();
    await change(input, "345.678");
    await submit(form);
    expect(ui.calculate).not.toHaveBeenCalled();
    await change(input, "45678.91");
    await submit(form);
    expect(ui.calculate).toHaveBeenCalledWith(4567891);
    expect(ui.get("payroll-net-pay")).toBeTruthy();
    await change(input, "45000");
    expect(ui.find("payroll-net-pay")).toBeNull();
    ui.calculate.mockRejectedValueOnce(new Error("internal detail"));
    await submit(form);
    expect(ui.find("payroll-net-pay")).toBeNull();
    expect(ui.container.textContent).not.toContain("internal detail");
    expect(ui.container.textContent).toContain(th ? "คำนวณไม่สำเร็จ" : "Calculation failed");
    await ui.update({ data: { ...full, employees: [] } });
    for (const [id, , , label] of lists) {
      const list = ui.get(id);
      expect(tag(list, "TBODY").textContent).toContain(th && id === "erp-dms-list" ? "ทดสอบ SOP" : label);
      expect(tag(list, "ARTICLE")).toBeTruthy();
      expect(list.textContent).not.toContain(th ? "รีเฟรช" : "refresh");
    }
    expect(ui.get("saved-payroll").textContent).toContain("2026-11");
    await ui.update({ data: { ...full, shifts: [] } });
    expect(ui.get("erp-shifts-list").textContent).toContain(th ? "รีเฟรช" : "refresh");
    expect(tag(ui.get("erp-sqe-list"), "TABLE")).toBeTruthy();
    ui.noWrites();
  });

  it("requires a fresh choice after withdrawal, including when the previous ID returns", async () => {
    const ui = await mount(full, locale);
    await ui.draft();
    await ui.update({ data: { ...full, employees: [a] } });
    for (const choice of [ui.leaveChoice(), ui.payChoice()]) {
      expect(props(choice).value).toBe("");
      expect(ui.description(choice)).toContain(th ? "เลือกพนักงานใหม่" : "Select an employee again");
    }
    ui.reset();
    await ui.submitBoth();
    await ui.update({ data: full });
    ui.reset();
    expect(tag(ui.payroll(), "BUTTON").hasAttribute("disabled")).toBe(true);
    expect(ui.get("leave-submit-btn").hasAttribute("disabled")).toBe(true);
    await ui.submitBoth();
    ui.noWrites();
    await ui.choose(a.id);
    expect(props(ui.leaveChoice()).value).toBe(a.id);
    expect(props(ui.payChoice()).value).toBe(a.id);
    expect(value(field(ui.payroll(), "salary"))).toBe("");
    expect(props(ui.get("leave-birth")).value).toBe("");
    await change(field(ui.payroll(), "salary"), "987.65");
    await change(ui.get("leave-type-select"), "PATERNITY");
    await change(ui.get("leave-birth"), date);
    await ui.submitBoth();
    expect(ui.fetcher).toHaveBeenCalledTimes(1);
    const [url, init] = ui.fetcher.mock.calls[0];
    expect([url, init?.method, JSON.parse(String(init?.body))]).toEqual(["/api/v2/erp/hr/payroll-2026/save", "POST",
      { period: "2026-12", lines: [{ employee_ref: a.id, monthly_salary_satang: 98765 }] }]);
    expect(ui.leave).toHaveBeenCalledExactlyOnceWith({ employee_id: a.id, employee_name: a.name, leave_type: "PATERNITY",
      days: 15, start_date: date, child_birth_date: date });
  });

  it("gives private retry guidance only for the current leave request", async () => {
    const ui = await mount(full, locale);
    ui.leave.mockRejectedValueOnce(new Error("TEST-PRIVATE"));
    await ui.draft();
    await submit(ui.leaveForm());
    expect(ui.container.textContent).toContain(th ? "ตรวจสอบรายการลา" : "check the leave records");
    expect(ui.container.textContent).not.toContain("TEST-PRIVATE");
    await change(ui.leaveChoice(), a.id);
    expect(ui.container.textContent).not.toContain(th ? "ตรวจสอบรายการลา" : "check the leave records");
    expect(value(field(ui.payroll(), "salary"))).toBe("1234.56");
    expect(ui.fetcher).not.toHaveBeenCalled();
  });
});

it("never submits a withdrawn draft to the remaining employee, even by direct submit", async () => {
  const ui = await mount();
  await ui.draft();
  await ui.update({ data: { ...full, employees: [a] } });
  Object.assign(ui.payChoice(), { value: a.id });
  await ui.submitBoth();
  ui.noWrites();
});

it("rejects initial, tampered and ambiguous choices, including an ID with a changed identity", async () => {
  const ui = await mount();
  await ui.submitBoth();
  ui.noWrites();
  await ui.draft();
  for (const choice of [ui.payChoice(), ui.leaveChoice()]) Object.assign(choice, { value: a.id });
  await ui.submitBoth();
  ui.noWrites();
  for (const employees of [[{ ...b, name: "Other" }], [b, b], []]) {
    await ui.update({ data: full });
    await ui.draft();
    await ui.update({ data: { ...full, employees } });
    if (employees.length) {
      ui.reset();
      await ui.submitBoth();
    } else {
      expect(ui.find("save-payroll")).toBeNull();
      expect(ui.find("leave-submit-btn")).toBeNull();
    }
    ui.noWrites();
  }
});

it("keeps the chosen identity across reorder, submits exact payloads once and clears both drafts on switch", async () => {
  const ui = await mount();
  const controls = () => [field(ui.payroll(), "salary"), field(ui.payroll(), "period"), ui.get("leave-type-select"),
    ui.get("leave-days-input"), ui.get("leave-start"), ui.get("leave-birth")];
  for (const el of controls()) expect(el.hasAttribute("disabled")).toBe(true);
  await ui.draft();
  for (const el of controls()) expect(el.hasAttribute("disabled")).toBe(false);
  await ui.update({ data: { ...full, employees: [{ ...b }, a] } });
  await ui.submitBoth(2);
  expect(ui.fetcher).toHaveBeenCalledTimes(1);
  const [url, init] = ui.fetcher.mock.calls[0];
  expect([url, init?.method, JSON.parse(String(init?.body))]).toEqual(["/api/v2/erp/hr/payroll-2026/save", "POST",
    { period: "2026-12", lines: [{ employee_ref: b.id, monthly_salary_satang: 123456 }] }]);
  expect(ui.leave).toHaveBeenCalledTimes(1);
  expect(ui.leave).toHaveBeenCalledWith({ employee_id: b.id, employee_name: b.name, leave_type: "MATERNITY",
    days: 9, start_date: date, child_birth_date: "2026-12-01" });
  expect(ui.get("leave-validation-result").textContent).toContain("9d OK");
  expect(ui.container.textContent).toContain("Saved 2026-12");
  await ui.choose(a.id);
  expect(value(field(ui.payroll(), "salary"))).toBe("");
  expect(props(ui.get("leave-birth")).value).toBe("");
  expect(ui.find("leave-validation-result")).toBeNull();
  expect(ui.container.textContent).not.toContain("Saved ");
  await change(ui.get("leave-days-input"), "121");
  await submit(ui.leaveForm());
  expect(ui.get("leave-validation-result").textContent).toContain("REJECTED");
  expect(ui.leave).toHaveBeenCalledTimes(1);
});

it("preserves read-only visibility while enforcing action rights, callback and busy guards", async () => {
  const ui = await mount();
  await ui.draft();
  await ui.update({ busy: true });
  await submit(ui.leaveForm());
  await ui.update({ busy: false, callback: false });
  expect(ui.find("leave-submit-btn")).toBeNull();
  await submit(ui.leaveForm());
  await ui.update({ callback: true, session: { ...session, permissions: ["hr:access", "payroll:access"] } });
  expect(ui.find("save-payroll")).toBeNull();
  expect(!!ui.find("leave-submit-btn")).toBe(false);
  expect(ui.get("saved-payroll").textContent).toContain("2026-11");
  expect(ui.get("erp-leave-list").textContent).toContain("Test leave");
  await change(ui.leaveChoice(), b.id);
  await submit(ui.leaveForm());
  await ui.update({ session: { ...session, permissions: ["dms:access"] } });
  expect(ui.find("leave-employee-select")).toBeNull();
  expect(ui.find("saved-payroll")).toBeNull();
  expect(ui.find("payroll-sample-note")).toBeNull();
  expect(ui.get("erp-dms-list").textContent).toContain("Test SOP");
  await ui.update({ session });
  ui.reset();
  await ui.update({ session: { ...session, permissions: ["payroll:access", "payroll:approve"] } });
  expect(ui.payChoice().textContent).toContain(a.id);
  expect(ui.find("leave-employee-select")).toBeNull();
  await ui.update({ session: { ...session, permissions: ["hr:access", "hr:create"] } });
  expect(ui.get("leave-submit-btn")).toBeTruthy();
  expect(ui.find("save-payroll")).toBeNull();
  expect(ui.find("saved-payroll")).toBeNull();
  await ui.update({ session });
  await ui.update({ ready: false });
  expect(ui.find("save-payroll")).toBeNull();
  expect(ui.find("leave-submit-btn")).toBeNull();
  ui.noWrites();
});

it("discards drafts for a new user, session, organization, site or department scope", async () => {
  const ui = await mount();
  for (const patch of [{ user_id: "U2" }, { session_id: "S2" }, { org_id: "ORG2" }, { operating_site: "SITE2" },
    { allowed_departments: ["TEST2"] }]) {
    await ui.update({ session });
    await ui.draft();
    await ui.update({ session: { ...session, ...patch } });
    ui.reset();
    await ui.submitBoth();
    ui.noWrites();
  }
});

it.each(["withdrawal", "workspace", "role"])("ignores late success and error after %s", async reason => {
  const ui = await mount();
  let finishPay!: (response: Response) => void;
  let finishLeave!: (error: Error) => void;
  ui.save.mockImplementationOnce(() => new Promise(resolve => { finishPay = resolve; }));
  ui.leave.mockImplementationOnce(() => new Promise((_, reject) => { finishLeave = reject; }));
  await ui.draft();
  await ui.submitBoth();
  expect(ui.fetcher).toHaveBeenCalledTimes(1);
  expect(ui.leave).toHaveBeenCalledTimes(1);
  await ui.update(reason === "withdrawal" ? { data: { ...full, employees: [a] } }
    : { session: reason === "role" ? { ...session, permissions: ["hr:access"] } : { ...session, operating_site: "SITE2" } });
  await ui.update({ data: full, session });
  await act(async () => { finishPay(json({ period: "OLD" })); finishLeave(new Error("OLD")); });
  await settle();
  expect(ui.container.textContent).not.toContain("OLD");
  expect(elements(ui.container).some(el => el.getAttribute("role") === "alert")).toBe(false);
  ui.reset();
});

it("does not attach late replies to a new selection even if the ID is reused", async () => {
  const ui = await mount();
  let finishPay!: (response: Response) => void;
  let finishLeave!: () => void;
  ui.save.mockImplementationOnce(() => new Promise(resolve => { finishPay = resolve; }));
  ui.leave.mockImplementationOnce(() => new Promise(resolve => { finishLeave = () => resolve(validateLpaLeaveLocal("MATERNITY", 9)); }));
  await ui.draft();
  await ui.submitBoth();
  expect(tag(ui.payroll(), "FIELDSET").hasAttribute("disabled")).toBe(true);
  expect(ui.get("leave-submit-btn").hasAttribute("disabled")).toBe(true);
  await ui.update({ data: { ...full, employees: [{ ...b, name: "Replacement" }] } });
  ui.reset();
  await ui.choose(b.id);
  await ui.submitBoth();
  await act(async () => { finishPay(json({ period: "OLD" })); finishLeave(); });
  await settle();
  expect(ui.container.textContent).not.toContain("Saved OLD");
  expect(ui.find("leave-validation-result")).toBeNull();
  expect(ui.fetcher).toHaveBeenCalledTimes(1);
  expect(ui.leave).toHaveBeenCalledTimes(1);
});

const wire = { employee_id: b.id, leave_type: "maternity", start_date: date, days: 9, child_birth_date: "2026-12-01" };
const receipt = { ...wire, id: "LV-00012", employer_paid_days: 4, pay_bps: 10000, employer_pay_satang: 400000,
  used_days: 65, remaining_days: 55, recorded_on: date };
const input: ErpLeaveInput = { ...wire, employee_name: b.name, leave_type: "MATERNITY" };
const typed = validateLpaLeaveLocal("MATERNITY", 9);
function defer(request: ReturnType<typeof vi.fn<() => Promise<Response>>>) {
  let finish!: (r: Response) => void;
  request.mockImplementationOnce(() => new Promise(resolve => { finish = resolve; }));
  return async (response: Response) => { await act(async () => finish(response)); await settle(); };
}
async function routeDraft(locale = "en") {
  const ui = await mount(full, locale, true);
  await ui.draft();
  return ui;
}
const toasts = (root: FakeNode) => elements(root).filter(el => el.getAttribute("class")?.includes("cl-toast-stack")).map(el => el.textContent);

it("reveals the selected HR tab when opening a deep link on a narrow screen", async () => {
  const scroll = vi.fn();
  Object.defineProperty(FakeElement.prototype, "scrollIntoView", { value: scroll, configurable: true });
  try {
    const ui = await mount(full, "en", true);
    expect(scroll.mock.contexts.includes(ui.get("ex-tab-hr"))).toBe(true);
    expect(scroll).toHaveBeenCalledWith({ block: "nearest", inline: "nearest" });
  } finally {
    Reflect.deleteProperty(FakeElement.prototype, "scrollIntoView");
  }
});

describe.each(["en", "th"])("leave route in %s", locale => {
  const th = locale === "th";
  it("distinguishes missing lists from observed empty lists and omits unknown totals", async () => {
    const ui = await mount({} as Hr, locale, true);
    for (const [id] of lists) {
      expect(ui.get(id).textContent).toContain(th ? "ยังไม่พร้อม" : "unavailable");
      expect(ui.get(id).textContent).toContain(th ? "รีเฟรช" : "refresh");
    }
    expect(ui.find("erp-subs-mrr")).toBeNull();
    expect(ui.get("ex-tab-hr").textContent).not.toContain("0.00");
    expect(ui.get("erp-shifts-list").parentNode!.textContent).not.toMatch(/\b0\b/);
    expect(ui.find("leave-employee-select")).toBeNull();
    expect(ui.post).not.toHaveBeenCalled();
  });

  it("explains cumulative cap rejection after the local preview passes, with the exact wire once", async () => {
    const ui = await routeDraft(locale);
    expect(typed.allowed).toBe(true);
    ui.post.mockResolvedValueOnce(json({ error: "leave_cap_exceeded", detail: "PRIVATE 99" }, 422));
    await submit(ui.leaveForm(), 2);
    const notice = elements(ui.container).find(el => el.getAttribute("role") === "alert")!.textContent;
    expect(notice).toMatch(th ? /รวม.*ประเภท.*การเกิด/ : /total.*leave type.*birth/i);
    expect(notice).not.toMatch(/PRIVATE|\d|could not be confirmed|ยังยืนยัน/);
    expect(ui.post).toHaveBeenCalledTimes(1);
    expect(JSON.parse(String(ui.fetcher.mock.calls[1][1]?.body))).toEqual(wire);
    expect(ui.read).toHaveBeenCalledTimes(1);
    expect(ui.find("leave-validation-result")).toBeNull();
    await change(ui.get("leave-days-input"), "8");
    expect(ui.container.textContent).not.toContain(notice);
  });

  it("keeps definite refusals, uncertain failures and validation-only replies distinct", async () => {
    const ui = await routeDraft(locale);
    for (const [status, error, refused] of [[400, "invalid_date", true], [404, "unknown_employee", true],
      [403, "forbidden", true], [507, "book_full", true], [409, "operating_site_changed", true],
      [409, "identity_changed", true], [500, "leave_cap_exceeded", false],
      [422, "other", false], [404, "not_found", false], [200, "", false]] as const) {
      ui.post.mockResolvedValueOnce(json(error ? { error, detail: "PRIVATE leave_cap_exceeded", message: "PRIVATE" } : {}, status));
      await submit(ui.leaveForm());
      const text = ui.container.textContent;
      expect(text).toContain(refused ? (th ? "ปฏิเสธ" : "rejected") : (th ? "ยังยืนยัน" : "could not be confirmed"));
      expect(text).not.toMatch(/PRIVATE|leave_cap_exceeded|9d OK/);
      expect(toasts(ui.container)).toHaveLength(0);
    }
    ui.post.mockResolvedValueOnce(json({ ...typed, allowed: false, rule_note: "PRIVATE" }));
    await submit(ui.leaveForm());
    expect(ui.container.textContent).toContain(th ? "ปฏิเสธ" : "rejected");
    expect(ui.container.textContent).not.toMatch(/PRIVATE|exceeds|เกินสิทธิ/);
    ui.post.mockResolvedValueOnce(json(typed));
    await submit(ui.leaveForm());
    expect(ui.container.textContent).not.toMatch(/9d OK|leave recorded|บันทึกคำขอวันลา/);
    expect(ui.read).toHaveBeenCalledTimes(1);
    expect(toasts(ui.container)).toHaveLength(0);
  });

  it("keeps one scoped receipt when the refresh removes the selection", async () => {
    const ui = await routeDraft(locale);
    const finishRead = defer(ui.read);
    await submit(ui.leaveForm(), 2);
    expect(ui.read).toHaveBeenCalledTimes(2);
    expect(ui.get("leave-validation-result").textContent).toMatch(th ? /บันทึก.*แล้ว/ : /recorded/i);
    expect(toasts(ui.container)).toHaveLength(0);
    await submit(ui.leaveForm());
    expect(ui.post).toHaveBeenCalledTimes(1);
    await finishRead(json({ ...ui.overview, hr_dms: { ...full, employees: [a] } }));
    expect(ui.find("leave-validation-result")).toBeNull();
    const prior = ui.get("leave-prior-request");
    expect(prior.getAttribute("role")).toBe("status");
    expect(prior.textContent).toMatch(th ? /ก่อนหน้า.*บันทึก.*แล้ว/ : /previous.*recorded/i);
    expect(prior.textContent).toContain(th ? "ตรวจสอบรายการลา" : "check the leave records");
    expect(prior.textContent).not.toMatch(/TEST-|Beta|MATERNITY|\d|could not|ยังยืนยัน/);
    expect(toasts(ui.container)).toHaveLength(0);
    await ui.update({ session: { ...session, operating_site: "OTHER" } });
    await ui.update({ session });
    expect(ui.find("leave-prior-request")).toBeNull();
  });

  it("keeps a late receipt separate from a reselected ID even if the refresh fails", async () => {
    const ui = await routeDraft(locale);
    const finish = defer(ui.post);
    ui.read.mockRejectedValueOnce(new TypeError("PRIVATE"));
    await submit(ui.leaveForm());
    await change(ui.leaveChoice(), a.id);
    await change(ui.leaveChoice(), b.id);
    await finish(json(receipt));
    const notice = ui.get("leave-prior-request").textContent;
    expect(notice).toMatch(th ? /ก่อนหน้า.*บันทึก.*แล้ว/ : /previous.*recorded/i);
    expect(notice).not.toMatch(/PRIVATE|TEST-|Beta|MATERNITY|\d|could not|ยังยืนยัน/);
    expect(ui.find("leave-validation-result")).toBeNull();
    expect(props(ui.get("leave-birth")).value).toBe("");
    expect(toasts(ui.container)).toHaveLength(0);
    expect(ui.post).toHaveBeenCalledTimes(1);
  });
});

it("does not revive a settled confirmation when a later roster change removes the employee", async () => {
  const ui = await routeDraft();
  await submit(ui.leaveForm());
  expect(ui.get("leave-validation-result").textContent).toContain("9d OK");
  expect(ui.get("leave-submit-btn").hasAttribute("disabled")).toBe(false);
  ui.read.mockResolvedValueOnce(json({ ...ui.overview, hr_dms: { ...full, employees: [a] } }));
  await act(async () => ui.client.invalidateQueries({ queryKey: ["erp-suite", "overview"] }));
  await settle();
  expect(props(ui.leaveChoice()).value).toBe("");
  expect(ui.find("leave-validation-result")).toBeNull();
  expect(ui.find("leave-prior-request")?.textContent).toBeUndefined();
  expect(toasts(ui.container)).toHaveLength(0);
});

it("keeps confirmation if the immediate post-write refresh already returns a changed identity", async () => {
  const ui = await routeDraft();
  ui.read.mockResolvedValueOnce(json({ ...ui.overview, hr_dms: { ...full, employees: [{ ...b, name: "New" }] } }));
  await submit(ui.leaveForm());
  expect(props(ui.leaveChoice()).value).toBe("");
  expect(ui.get("leave-prior-request").textContent).toMatch(/previous.*recorded/i);
  expect(ui.find("leave-validation-result")).toBeNull();
});

it("does not replay a leave submission on reconnect", async () => {
  const ui = await routeDraft();
  try {
    onlineManager.setOnline(false);
    await submit(ui.leaveForm());
  } finally {
    await act(async () => onlineManager.setOnline(true));
    await settle();
  }
  expect(ui.post).not.toHaveBeenCalled();
  expect(ui.get("leave-submit-btn").hasAttribute("disabled")).toBe(false);
  expect(ui.container.textContent).toMatch(/offline/i);
});

it("rejects incomplete, contradictory and mismatched receipts and preserves typed validations", async () => {
  const ui = await routeDraft();
  for (const invalid of [{}, { allowed: true }, { ...typed, requested_days: 7 }, { ...receipt, error: "failed" },
    { ...receipt, allowed: false }, { ...receipt, status: "pending" }, { ...receipt, employee_id: a.id },
    { ...receipt, leave_type: "paternity" }, { ...receipt, start_date: "2026-12-18" }, { ...receipt, child_birth_date: date },
    { ...receipt, days: 8 }, { ...receipt, id: "" }, { ...receipt, recorded_on: "2026-02-30" },
    { ...receipt, used_days: 8 }, { ...receipt, remaining_days: 56 }, { ...receipt, employer_paid_days: 10 },
    { ...receipt, pay_bps: 5000 }, { ...receipt, employer_pay_satang: -1 }, { ...receipt, employer_pay_satang: undefined },
    { ...receipt, recorded: false }, { ...receipt, ok: false }, { ...receipt, requested_days: 2 },
    { ...receipt, id: "LV-00000" }, { ...receipt, used_days: 120, remaining_days: 0, employer_paid_days: 0 }]) {
    ui.post.mockResolvedValueOnce(json(invalid));
    await expect.soft(postErpLeaveRequest(input)).rejects.toThrow();
  }
  for (const allowed of [true, false]) {
    const validation = { ...typed, allowed };
    ui.post.mockResolvedValueOnce(json(validation));
    expect((await postErpLeaveRequest(input)).data).toEqual(validation);
  }
  expect((await postErpLeaveRequest(input)).data).toMatchObject({ allowed: true, requested_days: 9, statutory_cap_days: 120,
    employer_paid_days: 4, sso_paid_days: 5, pay_rate_bps: 10000 });
  for (const leave_type of ["PATERNITY", "NEWBORN_CARE"] as const) {
    const pay_bps = leave_type === "PATERNITY" ? 10000 : 5000;
    ui.post.mockResolvedValueOnce(json({ ...receipt, leave_type: leave_type.toLowerCase(), used_days: 15,
      remaining_days: 0, employer_paid_days: 9, pay_bps }));
    expect((await postErpLeaveRequest({ ...input, leave_type })).data).toMatchObject({ allowed: true,
      leave_type, employer_paid_days: 9, sso_paid_days: 0, pay_rate_bps: pay_bps, statutory_cap_days: 15 });
  }
});

it.each(["remove", "rename", "reselect"])("separates pending and unknown previous requests after %s", async reason => {
  const ui = await routeDraft();
  const finish = defer(ui.post);
  await submit(ui.leaveForm(), 2);
  if (reason === "reselect") await change(ui.leaveChoice(), a.id);
  else {
    const employees = reason === "remove" ? [a] : [a, { ...b, name: "Replacement" }];
    await act(async () => { ui.client.setQueryData(["erp-suite", "overview"],
      { source: "live", data: { ...ui.overview, hr_dms: { ...full, employees } } }); });
    await settle();
  }
  await change(ui.leaveChoice(), reason === "remove" ? a.id : b.id);
  expect(ui.get("leave-prior-request").textContent).toMatch(/previous.*pending/i);
  await change(ui.get("leave-days-input"), "2");
  await submit(ui.leaveForm());
  await finish(json({ detail: "PRIVATE" }, 500));
  const notice = ui.get("leave-prior-request").textContent;
  expect(notice).toMatch(/previous.*could not be confirmed.*check the leave records/i);
  expect(notice).not.toMatch(/PRIVATE|TEST-|Alpha|Beta|MATERNITY|\d/);
  expect(ui.find("leave-validation-result")).toBeNull();
  expect(props(ui.get("leave-days-input")).value).toBe("2");
  expect(ui.post).toHaveBeenCalledTimes(1);
});

it.each([{ permissions: ["hr:access"] }, { operating_site: "OTHER" }, { session_id: "OTHER" }])(
  "never shows a late confirmation across scope loss and return %j", async patch => {
    const ui = await routeDraft();
    const finish = defer(ui.post);
    await submit(ui.leaveForm());
    await ui.update({ session: { ...session, ...patch } });
    await ui.update({ session });
    await ui.draft();
    await finish(json(receipt));
    expect(ui.find("leave-prior-request")).toBeNull();
    expect(ui.find("leave-validation-result")).toBeNull();
    expect(toasts(ui.container)).toHaveLength(0);
    expect(ui.post).toHaveBeenCalledTimes(1);
  });
