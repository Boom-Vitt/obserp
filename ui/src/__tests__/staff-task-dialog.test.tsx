import { readFileSync } from "node:fs";
import { act, useState } from "react";
import { expect, it, vi } from "vitest";
import { AuthContext, useAuthSession } from "../components/AuthGate";
import { StaffTaskDialog } from "../components/ai/StaffTaskDialog";
import type { StaffTask } from "../components/ai/staffTask";
import { watchMobileViewport } from "../lib/platform";
import { type FakeDocument, settle } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

const asOf = "2026-12-20T07:00:00Z";
const item = {
  id: "work1", case_id: "case1", reference: "DEMO-1", workflow_key: "demo", workflow_th: "ทดสอบ", workflow_en: "Demo",
  step_key: "check", step_th: "ตรวจ", step_en: "Check", role_key: "team", role_th: "ทีม", role_en: "Team",
  site_code: null, site_name: null, status: "taken", round: 1, attempt: 2, mine: true, assignee_name: "Test A",
  created_at: asOf, taken_at: asOf, due_at: null, late: false, triage: false, problem_reason: null, place: "obserp",
  recheck: false, outcomes: [{ key: "done", name_th: "เสร็จ", name_en: "Done" }], link: null,
  can_take: false, can_finish: true, can_pass: true,
};

async function open(task: StaffTask, reply: Parameters<typeof mountAiPage>[1], locale = "en") {
  const showModal = vi.fn();
  function Chat() {
    const [visible, setVisible] = useState(true);
    const auth = useAuthSession();
    const session = { ...auth.session, authenticated: true, org_id: "demo", user_id: "staff", session_id: "session" };
    return <AuthContext.Provider value={{ ...auth, session }}>
      {visible && <StaffTaskDialog task={task} onClose={() => setVisible(false)} />}
    </AuthContext.Provider>;
  }
  const ui = await mountAiPage(<Chat />, reply, () => {
    localStorage.setItem("obserp:locale", locale);
    const doc = document as unknown as FakeDocument;
    const create = doc.createElement.bind(doc);
    vi.spyOn(doc, "createElement").mockImplementation(tag => tag === "dialog" ? Object.assign(create(tag), { showModal }) : create(tag));
  });
  await act(() => vi.dynamicImportSettled());
  await settle();
  const dialog = ui.get("staff-task-dialog");
  expect(showModal).toHaveBeenCalledOnce();
  expect(dialog.tagName).toBe("DIALOG");
  expect(elements(dialog).some(e => e.getAttribute("id") === dialog.getAttribute("aria-labelledby") && !!e.textContent)).toBe(true);
  expect(ui.fetcher.mock.calls.some(([, init]) => init?.method === "POST")).toBe(false);
  return { ...ui, dialog, button: (label: string) => elements(dialog).find(e => e.tagName === "BUTTON" && e.textContent === label)! };
}

it("lets native Escape close just the task, without triggering the drawer's key handler", async () => {
  const ui = await open("today", () => json({ approvals_waiting: 0, workflows: [] }));
  // The fake DOM has no native key dispatch or automatic dialog close events.
  const key = Object.keys(ui.dialog).find(k => k.startsWith("__reactProps$"))!;
  const props = (ui.dialog as unknown as Record<string, Record<string, (e: object) => void>>)[key];
  const event = { key: "Escape", stopPropagation: vi.fn(), preventDefault: vi.fn() };
  props.onKeyDown(event);
  expect(event.stopPropagation).toHaveBeenCalledOnce();
  expect(event.preventDefault).not.toHaveBeenCalled();
  await act(async () => props.onClose({ currentTarget: { open: false } }));
  expect(ui.find("staff-task-dialog")).toBeNull();
});

it("keeps the task scrollable below its close button when a tablet keyboard opens", async () => {
  const ui = await open("overtime", () => json({ requests: [] }));
  const viewport = Object.assign(new EventTarget(), { height: 630, offsetTop: 0 });
  Object.assign(window, { innerWidth: 768, visualViewport: viewport });
  const set = vi.spyOn(document.documentElement.style, "setProperty");
  watchMobileViewport(768);
  const input = elements(ui.dialog).find(e => e.tagName === "INPUT")!;
  input.focus();
  viewport.height = 320;
  viewport.dispatchEvent(new Event("resize"));
  expect(set).toHaveBeenCalledWith("--vvh", "320px");
  expect(input.ownerDocument!.activeElement).toBe(input);
  const body = elements(ui.dialog).find(e => e.getAttribute("role") === "region")!;
  expect(body.contains(input)).toBe(true);
  expect(body.contains(ui.get("staff-task-close"))).toBe(false);
  const css = readFileSync(new URL("../components/ai/staffTaskDialog.css", import.meta.url), "utf8");
  expect(css).toMatch(/max-height:[^;]*var\(--vvh[^;]*safe-area-inset-top[^;]*safe-area-inset-bottom/);
  expect(css).toMatch(/\.cl-staff-task-body\s*\{[^}]*overflow: auto/);
});

it("opens My work in Thai and keeps its permission refusal visible", async () => {
  const ui = await open("work", () => json({ error: "work_forbidden" }, 403), "th");
  expect(ui.dialog.textContent).toContain("คุณไม่มีสิทธิ์ดูรายการงาน");
  expect(ui.get("staff-task-close").getAttribute("aria-label")).toContain("ปิด");
  await ui.click("staff-task-close");
  expect(ui.find("staff-task-dialog")).toBeNull();
});

it("hands over only after the employee chooses a task and a server-listed recipient", async () => {
  const posts: unknown[] = [];
  const ui = await open("handoff", (url, init) => {
    if (init?.method === "POST") {
      posts.push([url, JSON.parse(String(init.body))]);
      return json({ ...item, mine: false, assignee_name: "Test B" });
    }
    if (url.endsWith("/start-options")) return json({ workflows: [], sites: [], paused: [], leads: false, many_cases: false });
    if (url.endsWith("/work/people?id=work1")) return json({ holder: "one", holder_name: "Test A", people: [{ id: "two", name: "Test B" }] });
    return json({ as_of: asOf, items: posts.length ? [] : [item] });
  });
  expect(ui.dialog.textContent).toContain("DEMO-1");
  await ui.click(ui.button("Hand over"));
  expect(posts).toEqual([]);
  await ui.click(ui.button("Test B"));
  expect(posts).toEqual([["/api/v2/workflow/work/pass", { id: "work1", attempt: 2, holder: "one", to: "two" }]]);
  expect(ui.dialog.textContent).toContain("handed to Test B");
});

it("keeps Today's pause warning alongside the current figures", async () => {
  const counts = { cases_open: 2, cases_late: 1, late_minutes: 20 };
  const ui = await open("today", () => json({ approvals_waiting: 0, workflows: [{
    ...counts, key: "demo", name_th: "ทดสอบ", name_en: "Demo", status: "paused",
    sites: [{ ...counts, site_code: null, name: null, in_use: true, steps: [] }],
  }] }));
  expect(ui.dialog.textContent).toContain("nobody is alerted about late work");
  expect(ui.dialog.textContent).toContain("1 late");
});

it("closes on native back and ignores a late Today response", async () => {
  let finish!: (res: Response) => void;
  const response = new Promise<Response>(resolve => { finish = resolve; });
  const ui = await open("today", () => response);
  expect(ui.fetcher.mock.calls[0][0]).toBe("/api/v2/workflow/today");
  const back = new Event("obserp:native-back", { cancelable: true });
  await act(async () => { ui.win.dispatchEvent(back); });
  expect(back.defaultPrevented).toBe(true);
  expect(ui.win.dispatchEvent(new Event("obserp:native-back", { cancelable: true }))).toBe(true);
  expect(ui.fetcher.mock.calls[0][1]?.signal?.aborted).toBe(true);
  await act(async () => finish(json({ approvals_waiting: 3, workflows: [] })));
  await settle();
  expect(ui.container.textContent).toBe("");
});

it.each([
  ["leave", "Half a day"], ["overtime", "Minutes"], ["expense", "OCR receipt ID"], ["requests", "Refresh requests"],
] as const)("opens %s without showing payroll or sending a request", async (task, text) => {
  const ui = await open(task, url => url.endsWith("/approver") ? json({ assigned: false, name: null }) : json({
    leave_balances: [], requests: [{ id: "r", date: "2026-12-20", kind: "ot", minutes: 15, status: "APPROVED" }],
    payslips: [{ period: "2026-12-01", gross_satang: 123400, net_pay_satang: 123300, deductions: [{ code: "PAY_ONLY", amount_satang: 100 }] }],
  }));
  expect(ui.dialog.textContent).toContain(text);
  expect(ui.dialog.textContent).not.toMatch(/payslips|Gross|Net pay|PAY_ONLY|1,234/i);
  expect(JSON.stringify(ui.client.getQueriesData({ queryKey: ["ess", "me"] }))).not.toMatch(/payslips|PAY_ONLY/);
  if (task === "expense") expect(ui.dialog.textContent).toContain("No approver is set");
  if (task === "requests") expect(elements(ui.dialog).some(e => e.tagName === "FORM")).toBe(false);
});
