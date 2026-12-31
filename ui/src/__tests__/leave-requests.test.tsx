import { expect, it, vi } from "vitest";
import { AuthContext } from "../components/AuthGate";
import SelfServicePage from "../routes/self-service";
import { fire, type FakeElement } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

vi.mock("@tanstack/react-router", async original => ({
  ...await original<typeof import("@tanstack/react-router")>(),
  Link: ({ children, to, hash }: { children: string; to: string; hash: string }) => <a href={`${to}#${hash}`}>{children}</a>,
}));

const year = new Date(Date.now() + 7 * 3600000).getUTCFullYear();
const sick = { id: "00000000-0000-4000-8000-000000000001", name: "ลาป่วย", own_days: true };
const statement = {
  payslips: [], requests: [], decisions: [], approver: { assigned: true, name: "สุภาพร" }, leave_types: [sick],
  leave_balances: [
    { year, leave_type: "annual", remaining_days: 7.5, entitled_days: 10, annual: true },
    { year, leave_type: "ลาป่วย", remaining_days: 30, entitled_days: 30, annual: false },
  ],
};

async function mount(over: object = {}, locale: "th" | "en" = "th", permissions = ["leave:access", "leave:create", "leave:approve"], reply = () => json({ id: "new", status: "PENDING" })) {
  const posts: [string, unknown][] = [];
  const ui = await mountAiPage(
    <AuthContext.Provider value={{ status: "authenticated", ready: true, landing: false, clearLanding() {}, signOut: async () => {},
      session: { authenticated: true, email: "staff@example.invalid", role: "member", permissions } }}><SelfServicePage /></AuthContext.Provider>,
    (url, init) => {
      if (!init?.method) return json({ ...statement, ...over });
      posts.push([url, JSON.parse(String(init.body))]);
      return reply();
    }, () => localStorage.setItem("obserp:locale", locale));
  const all = () => elements(ui.container) as (FakeElement & { name: string })[];
  const button = (text: string) => all().find((e) => e.tagName === "BUTTON" && e.textContent.startsWith(text)) as FakeElement;
  const set = (name: string, target: object) => fire(all().find((e) => (e.name ?? e.getAttribute("name")) === name)!, "onChange", { target });
  return { ...ui, posts, all, button, set, text: () => ui.container.textContent,
    submit: () => { const form = all().find((e) => e.tagName === "FORM")!; return fire(form, "onSubmit", { currentTarget: form, preventDefault() {} }); } };
}

it("shows the days used and left before asking, and sends sick leave and half a day", async () => {
  const ui = await mount();
  expect(ui.text()).toContain(`ปี ${year + 543} · ลาพักร้อน · 7.5 วัน (ใช้ไป 2.5 จาก 10)`);
  // The days come before the form on the page.
  expect(ui.text().indexOf("ใช้ไป 2.5")).toBeLessThan(ui.text().indexOf("ประเภทคำขอ"));
  expect(ui.text()).toContain(`ลาพักร้อนปี ${year + 543} เหลือ 7.5 วัน · สุภาพร เป็นผู้อนุมัติ`);
  await ui.set("date", { value: `${year}-12-30` });
  await ui.set("leave_type", { value: sick.id });
  await ui.set("quantity", { value: "2" });
  expect(ui.text()).toContain(`31 ธ.ค. ${year + 543} · ลาป่วยปี ${year + 543} เหลือ 30 วัน`);
  await ui.submit();
  await ui.set("leave_type", { value: "" });
  await ui.set("half_day", { checked: true });
  await ui.submit();
  expect(ui.posts).toEqual([
    ["/api/v2/erp/ess/requests", { kind: "leave", date: `${year}-12-30`, days: 2, leave_type_id: sick.id }],
    ["/api/v2/erp/ess/requests", { kind: "leave", date: `${year}-12-30`, days: 1, half_day: true }],
  ]);
});

it.each([
  [{ leave_balances: [statement.leave_balances[1]] }, /annual leave days are not set.*Ask HR.*You can still ask for sick leave/],
  [{ leave_balances: [], leave_types: [], approver: { assigned: false, name: null } }, /Your approver and \d+ annual leave days are not set.*Ask HR/],
  [{ approver: { assigned: false, name: null } }, /Your approver is not set.*Ask HR/],
])("says plainly what is missing and who can fix it (%#)", async (over, words) => {
  const ui = await mount(over, "en");
  expect(ui.text()).toMatch(words);
  expect(ui.all().some((e) => e.tagName === "A")).toBe(false);
  const hr = await mount(over, "en", ["leave:access", "leave:create", "hr:access", "hr:edit"]);
  expect(hr.all().find((e) => e.tagName === "A")?.getAttribute("href")).toMatch(/^\/hr#(leave-quotas|approvers)$/);
});

it("warns before sending when only next year has no days", async () => {
  const ui = await mount();
  await ui.set("date", { value: `${year + 1}-01-05` });
  expect(ui.text()).toContain(`ยังไม่ได้ตั้งวันลาพักร้อนปี ${year + 544} แจ้งฝ่ายบุคคลก่อนส่ง`);
});

it("lets the approver approve, and refuse only with a reason", async () => {
  const waiting = { id: "r1", kind: "leave", name: "กานดา", date: `${year}-12-01`, end_date: `${year}-12-02`, days: 2 };
  const ui = await mount({ decisions: [waiting, { id: "r2", kind: "ot", name: "ธาดา", date: `${year}-12-03`, minutes: 60 }] });
  expect(ui.text()).toContain("รอคุณอนุมัติ 2");
  await ui.click(ui.button("อนุมัติ"));
  expect(ui.text()).toContain("อนุมัติคำขอของ กานดา แล้ว");
  await ui.click(ui.all().filter((e) => e.tagName === "BUTTON" && e.textContent === "ไม่อนุมัติ")[1]);
  expect(ui.button("ส่งผลว่าไม่อนุมัติ").hasAttribute("disabled")).toBe(true);
  await fire(ui.all().find((e) => e.tagName === "TEXTAREA")!, "onChange", { target: { value: " คนไม่พอ " } });
  await ui.click(ui.button("ส่งผลว่าไม่อนุมัติ"));
  expect(ui.posts).toEqual([
    ["/api/v2/erp/ess/decisions", { kind: "leave", id: "r1", status: "approved" }],
    ["/api/v2/erp/ess/decisions", { kind: "ot", id: "r2", status: "rejected", note: "คนไม่พอ" }],
  ]);
});

it("cancels a waiting request after a second tap, and shows why one was refused", async () => {
  const requests = [
    { id: "a", kind: "leave", date: `${year}-11-02`, status: "PENDING", days: 1, leave_type: "ลาป่วย" },
    { id: "b", kind: "leave", date: `${year}-10-02`, status: "REJECTED", days: 1, note: "คนไม่พอ" },
    { id: "c", kind: "leave", date: `${year}-09-02`, status: "APPROVED", days: 1 },
  ];
  const ui = await mount({ requests }, "th", undefined, () => json({ error: "request_changed" }, 409));
  expect(ui.text()).toContain("เหตุผล: คนไม่พอ");
  expect(ui.all().filter((e) => e.tagName === "BUTTON" && e.textContent === "ยกเลิกคำขอ")).toHaveLength(1);
  await ui.click(ui.button("ยกเลิกคำขอ"));
  expect(ui.posts).toEqual([]);
  await ui.click(ui.button("ยืนยันยกเลิก"));
  expect(ui.posts).toEqual([["/api/v2/erp/ess/decisions", { kind: "leave", id: "a", status: "cancelled" }]]);
  expect(ui.text()).toContain("คำขอนี้เปลี่ยนไปแล้ว");
});
