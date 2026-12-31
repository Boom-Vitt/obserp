import { act } from "react";
import { describe, expect, it, vi } from "vitest";
import { AuthContext } from "../components/AuthGate";
import type { Today, TodaySite, TodayWorkflow } from "../lib/workflow";
import TodayPage from "../routes/workflow/Today";
import { settle } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

vi.mock("@tanstack/react-router", async original => ({
  ...await original<typeof import("@tanstack/react-router")>(),
  Link: ({ children, to, ...props }: { children: string; to: string }) => <a href={to} {...props}>{children}</a>,
}));

const step = { key: "bill", name_th: "สรุปค่าใช้จ่าย", name_en: "Close the bill", role_th: "การเงินผู้ป่วยใน", role_en: "Inpatient billing",
  role_key: "billing", open: 3, queued: 2, late: 2, late_minutes: 95, no_one: 1, problem: 1 };
const site = (patch: Partial<TodaySite> = {}): TodaySite =>
  ({ site_code: "00001", name: "Rama 9", in_use: true, cases_open: 0, cases_late: 0, late_minutes: null, steps: [], ...patch });
const flow = (patch: Partial<TodayWorkflow> = {}): TodayWorkflow => ({
  key: "discharge", name_th: "เตรียมผู้ป่วยกลับบ้าน", name_en: "Discharge", status: "live", cases_open: 5, cases_late: 2, late_minutes: 95,
  sites: [site({ cases_open: 5, cases_late: 2, late_minutes: 95, steps: [step] })], ...patch,
});
const open = async (answer: Today | Response, { locale = "en", roles = ["grp_exec"] } = {}) => {
  const session = { authenticated: true, email: "p@example.com", user_id: "u", role: "member", roles, permissions: ["work:access", "ai:access"] };
  const value = { status: "authenticated" as const, ready: true, session, signOut: async () => {}, landing: false, clearLanding: () => {} };
  const ui = await mountAiPage(<AuthContext.Provider value={value}><TodayPage /></AuthContext.Provider>,
    () => answer instanceof Response ? answer.clone() : json(answer), () => localStorage.setItem("obserp:locale", locale));
  return { ...ui, text: () => ui.container.textContent };
};

describe("Today", () => {
  it("says how many cases are open, how many are late and by how long, and where they wait", async () => {
    const ui = await open({ approvals_waiting: 0, workflows: [flow()] });
    expect(ui.fetcher.mock.calls[0][0]).toBe("/api/v2/workflow/today");
    expect(ui.get("today-discharge").textContent).toContain("5 open");
    for (const words of ["2 late", "the longest by 1 h 35 min", "Rama 9", "Close the bill", "Waiting for Inpatient billing", "2 unassigned", "1 taken", "No one can take 1", "1 with a problem"]) expect(ui.text()).toContain(words);
  });

  it("reads in Thai", async () => {
    const ui = await open({ approvals_waiting: 2, workflows: [flow()] }, { locale: "th" });
    for (const words of ["วันนี้", "ใบเบิก 2 ใบรอคุณตัดสิน", "เปิดอยู่ 5 เคส", "ช้า 2 เคส", "ช้าที่สุด 1 ชม. 35 นาที", "รอการเงินผู้ป่วยใน", "ยังไม่มีคนรับ 2 งาน", "รับแล้ว 1 งาน"]) expect(ui.text()).toContain(words);
    expect(ui.text()).not.toMatch(/open|late|Waiting|Discharge/);
  });

  it("separates escalations from routine work at the same step, even before any case is late", async () => {
    const head = { ...step, role_key: "acct_manager", role_th: "หัวหน้าการเงิน", open: 1, queued: 1, late: 0, late_minutes: null, no_one: 0 };
    const branch = site({ cases_open: 2, steps: [{ ...head, role_key: "billing", role_th: step.role_th, queued: 0, problem: 0 }, head,
      { ...head, key: "summary", name_th: "สรุปการรักษา", role_key: "practitioner", role_th: "แพทย์", problem: 0 }] });
    const other = site({ site_code: "00002", name: "Phuket", cases_open: 1, steps: [{ ...head, problem: 0 }] });
    const ui = await open({ approvals_waiting: 0, workflows: [flow({ cases_open: 3, cases_late: 0, late_minutes: null, sites: [branch, other] })] }, { locale: "th" });
    for (const words of ["เปิดอยู่ 3 เคส", "หนึ่งเคสอาจรอหลายทีม", "รอหัวหน้าการเงิน", "รอการเงินผู้ป่วยใน", "ยังไม่มีคนรับ 1 งาน", "ติดปัญหา 1 เคส"]) expect(ui.text()).toContain(words);
    expect(elements(ui.container).find(e => e.tagName === "DETAILS")!.getAttribute("open")).not.toBeNull();
  });

  it("never reports negative taken counts or more items in triage than unassigned", async () => {
    for (const queued of [4, 0]) {
      const ui = await open({ approvals_waiting: 0, workflows: [flow({ sites: [site({ cases_open: 3, steps: [{ ...step, queued }] })] })] });
      expect(ui.text()).toContain("Could not load today's figures.");
    }
  });

  it("leads to the claims that wait for their own decision", async () => {
    const ui = await open({ approvals_waiting: 1, workflows: [] });
    const link = elements(ui.container).find(e => e.tagName === "A")!;
    expect([link.getAttribute("href"), link.textContent]).toEqual(["/my-work", "1 expense claim waits for your decision"]);
  });

  it("never shows a workflow that is not in use as zero", async () => {
    const ui = await open({ approvals_waiting: 0, workflows: [flow({ status: "not_in_use", cases_open: null, cases_late: null, late_minutes: null, sites: [] })] });
    expect(ui.text()).toContain("Not in use yet");
    expect(ui.get("today-discharge").textContent).not.toMatch(/\d/);
  });

  it("tells a quiet branch from one that never started, and from a login without a branch", async () => {
    const quiet = await open({ approvals_waiting: 0, workflows: [flow({ cases_open: 0, cases_late: 0, late_minutes: null, sites: [site(), site({ site_code: "00002", name: "Phuket", in_use: false })] })] });
    expect(quiet.text()).toContain("No open cases: Rama 9");
    expect(quiet.text()).toContain("Not used here yet: Phuket");
  });

  it("says when nobody has started a case, and when the login has no branch", async () => {
    const unused = await open({ approvals_waiting: 0, workflows: [flow({ cases_open: 0, cases_late: 0, late_minutes: null, sites: [site({ in_use: false })] })] });
    expect(unused.get("today-discharge").textContent).not.toMatch(/0 open/);
    expect(unused.text()).toContain("Not used here yet: Rama 9");
  });

  it("says so when the login has no branch", async () => {
    const ui = await open({ approvals_waiting: 0, workflows: [flow({ cases_open: 0, cases_late: 0, late_minutes: null, sites: [] })] });
    expect(ui.text()).toContain("No branch is set for you");
    expect(ui.text()).not.toContain("0 open");
  });

  it("says that a paused workflow alerts nobody", async () => {
    const ui = await open({ approvals_waiting: 0, workflows: [flow({ status: "paused" })] });
    expect(ui.text()).toContain("Paused");
    expect(ui.text()).toContain("nobody is alerted");
  });

  it("refuses a half answer, offers to try again, and marks a list it could not renew as old", async () => {
    const bad = await open(json({ approvals_waiting: 0, workflows: [{ key: "discharge" }] }));
    expect(bad.text()).toContain("Could not load today's figures.");
    const ui = bad;
    ui.fetcher.mockImplementation(async () => json({ approvals_waiting: 0, workflows: [flow()] }));
    await ui.click(elements(ui.container).find(e => e.tagName === "BUTTON")!);
    expect(ui.text()).toContain("5 open");
    ui.fetcher.mockImplementation(async () => { throw new TypeError("Failed to fetch"); });
    await act(async () => { await ui.client.refetchQueries({ queryKey: ["workflow", "today"] }); });
    await settle();
    expect(ui.text()).toContain("may be out of date");
    expect(ui.text()).toContain("5 open");
    ui.fetcher.mockImplementation(async () => json({ error: "work_forbidden" }, 403));
    await act(async () => { await ui.client.refetchQueries({ queryKey: ["workflow", "today"] }); });
    await settle();
    expect(ui.text()).not.toContain("5 open");
    ui.fetcher.mockImplementation(async () => { throw new TypeError("Failed to fetch"); });
    await act(async () => { await ui.client.refetchQueries({ queryKey: ["workflow", "today"] }); });
    await settle();
    expect(ui.text()).not.toContain("5 open");
    ui.fetcher.mockImplementation(async () => json({ approvals_waiting: 0, workflows: [flow()] }));
    await act(async () => { await ui.client.refetchQueries({ queryKey: ["workflow", "today"] }); });
    await settle();
    expect(ui.text()).toContain("5 open");
  });

  it("asks for nothing without a leading role", async () => {
    const ui = await open({ approvals_waiting: 0, workflows: [flow()] }, { roles: ["ward_nurse"] });
    expect(ui.fetcher).not.toHaveBeenCalled();
    expect(ui.text()).toBe("");
  });
});
