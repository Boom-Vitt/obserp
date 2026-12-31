import { createMemoryHistory, createRootRoute, createRouter, RouterContextProvider } from "@tanstack/react-router";
import { describe, expect, it } from "vitest";
import { AuthContext, type SessionInfo } from "../components/AuthGate";
import ClosePage from "../routes/close";
import { fire } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

const keys = ["documents", "adjustments", "trial_balance", "statements", "review", "close"];
const open = {
  period: "2026-11", period_end: "2026-11-30", lock_date: "2026-10-31", ended: true,
  status: "open", review: { cycle: 1 }, can_submit: true, can_approve: false,
  steps: keys.map((key, i) => ({ key, done: i < 4 })),
};
const finance = { authenticated: true, role: "member", permissions: ["finance:access", "finance:create"] };
const approver = { ...finance, permissions: ["finance:access", "finance:approve"] };
const inReview = { ...open, status: "in_review", can_submit: false, can_approve: true, lock_date: "2026-09-30" };

async function mount(data: object = open, locale = "th", session: SessionInfo = finance, { status = 200, ready = true } = {}) {
  const router = createRouter({
    routeTree: createRootRoute(),
    history: createMemoryHistory({ initialEntries: ["/close"] }),
  });
  await router.load();
  const page = await mountAiPage(
    <AuthContext.Provider value={{ status: ready ? "authenticated" : "checking", ready, session, signOut: async () => {}, landing: false, clearLanding: () => {} }}>
      <RouterContextProvider router={router}><ClosePage /></RouterContextProvider>
    </AuthContext.Provider>,
    () => json(data, status),
    () => localStorage.setItem("obserp:locale", locale),
  );
  const links = elements(page.container).filter(el => el.tagName === "A");
  const checkReadOnly = () => {
    expect(page.fetcher.mock.calls.map(([url, init]) => [url, init?.method ?? "GET"])).toEqual([["/api/v2/erp/accounting/close", "GET"]]);
    expect(page.client.getMutationCache().getAll()).toHaveLength(0);
  };
  const step = (key: string) => page.get("close-step-" + key);
  async function explore(key: string) {
    const buttons = elements(step(key)).filter(el => el.tagName === "BUTTON");
    expect(buttons).toHaveLength(1);
    const [button] = buttons;
    expect(button.getAttribute("type")).toBe("button");
    expect(button.getAttribute("aria-expanded")).toBe("false");
    const id = button.getAttribute("aria-controls");
    expect(id).toBeTruthy();
    const panel = elements(step(key)).find(el => el.getAttribute("id") === id)!;
    expect(panel.hasAttribute("hidden")).toBe(true);
    await page.click(button);
    expect(button.getAttribute("aria-expanded")).toBe("true");
    expect(panel.hasAttribute("hidden")).toBe(false);
    const text = panel.textContent;
    await page.click(button);
    expect(panel.hasAttribute("hidden")).toBe(true);
    checkReadOnly();
    return text;
  }
  return { ...page, links, step, explore, checkReadOnly };
}

describe("month-end checklist", () => {
  it("points to accounting without a date filter and explains every November check, including the four completed ones", async () => {
    const { container, get, find, links, step, explore } = await mount();
    expect(container.textContent).toContain("พฤศจิกายน 2569");
    expect(get("close-status").textContent).toBe("เปิดอยู่");
    expect(get("close-progress").textContent).toContain("ผ่าน 4 จาก 6 ขั้น");
    const progress = elements(container).find(el => el.getAttribute("role") === "progressbar")!;
    expect(progress.getAttribute("aria-valuenow")).toBe("4");
    expect(progress.getAttribute("aria-valuemax")).toBe("6");
    expect(container.textContent).toContain("งบร่าง ไม่ใช่งบตามกฎหมายจนกว่านักบัญชีรับรอง");
    expect(container.textContent).not.toContain("เดสก์ท็อป");
    expect(links.map(link => link.getAttribute("href"))).toEqual(["/erp-suite?tab=accounting"]);
    expect(links[0].textContent).toContain("บัญชีและสินทรัพย์");
    expect(get("close-submit")).toBeTruthy();
    expect(find("close-approve")).toBeNull();
    for (const [i, key] of keys.entries()) {
      expect(step(key).getAttribute("data-done")).toBe(String(i < 4));
      expect(await explore(key)).toMatch([/ร่างเงินเดือน/, /สินทรัพย์.*ค่าเสื่อมราคา/, /เดบิต.*เครดิต.*สิ้นงวด/, /งบร่าง.*สามขั้น/, /ผู้ส่ง.*ผู้อนุมัติ/, /วันล็อก.*สิ้นงวด/][i]);
    }
    expect(step("review").textContent).toMatch(/สี่ขั้นแรก.*ล็อก.*งวดก่อนหน้า/);
    expect(container.textContent).not.toMatch(/฿|ค้าง 0/);
  });

  it("uses the reported counts and readiness, keeps the current month read-only and localizes the checks", async () => {
    const { container, links, get, find, step, explore } = await mount({
      ...open, ended: false, steps: keys.map((key, i) => ({ key, done: i === 2, count: [1, 4][i] })),
    }, "en");
    expect(container.textContent).toContain("November 2026");
    expect(links[0].textContent).toContain("Accounting");
    expect(get("close-progress").textContent).toContain("1 of 6");
    expect(find("close-submit")).toBeNull();
    expect(step("documents").textContent).toContain("1 pending");
    expect(step("adjustments").textContent).toContain("4 pending");
    expect(step("trial_balance").textContent).toContain("Done");
    expect(step("statements").textContent).not.toMatch(/\d+ pending/);
    for (const [i, key] of keys.entries()) {
      expect(await explore(key)).toMatch([/payroll drafts/i, /assets.*depreciation/i, /debits.*credits.*month-end/i, /draft statements.*first three/i, /after.*month ends/i, /lock date.*month-end/i][i]);
    }
    expect(step("review").textContent).toMatch(/first four checks.*previous period.*locked/i);
  });

  it.each([
    { ...finance, effective_tabs: ["close"] },
    { ...finance, permissions: ["inventory:access"] },
  ])("hides the destination if either the path or accounting tab is unavailable (%j)", async session => {
    const { container, links, explore, find } = await mount({ ...open, can_submit: false }, "en", session);
    expect(links).toHaveLength(0);
    expect(container.textContent).not.toMatch(/ERP|\/erp-suite|desktop/i);
    expect(find("close-submit")).toBeNull();
    expect(await explore("adjustments")).toMatch(/depreciation/i);
  });

  it("hides the accounting destination until access is ready even with finance grants", async () => {
    const { container, links, checkReadOnly } = await mount(open, "en", finance, { ready: false });
    expect(links).toHaveLength(0);
    expect(container.textContent).not.toMatch(/ERP|journal entries/i);
    checkReadOnly();
  });

  it.each(["th", "en"])("explains both approval requirements within the six checks in %s", async locale => {
    const { container, explore, get } = await mount(inReview, locale, approver);
    expect(elements(container).filter(el => el.tagName === "LI")).toHaveLength(6);
    expect(get("close-progress").textContent).toMatch(/4.*6/);
    expect(await explore("review")).toMatch(locale === "th" ? /สี่ขั้นแรก.*ล็อก.*งวดก่อนหน้า/ : /first four checks.*previous period.*locked/i);
  });

  it.each([
    ["th", "close_blocked", /สี่ขั้นแรก.*ล็อก.*งวดก่อนหน้า/],
    ["en", "close_blocked", /first four checks.*previous period.*locked/i],
    ["th", "period_not_ended", /งวดนี้ยังไม่สิ้นสุด/],
    ["en", "period_not_ended", /period has not ended/i],
    ["th", "unknown_fixture", /ตรวจสอบสถานะงวด/],
    ["en", undefined, /check the period status/i],
  ] as const)("localizes a refused action in %s (%s) without leaking technical details", async (locale, code, expected) => {
    const submit = code === "period_not_ended";
    const { click, get, fetcher, container } = await mount(submit ? open : inReview, locale, submit ? finance : approver);
    const action = submit ? "submit" : "approve";
    fetcher.mockResolvedValueOnce(json({ error: code, detail: "private-detail", message: "private-message" }, 422));
    await click("close-" + action);
    expect(fetcher.mock.calls.map(([url, init]) => [url, init?.method ?? "GET"])).toEqual([
      ["/api/v2/erp/accounting/close", "GET"], ["/api/v2/erp/accounting/close/" + action, "POST"],
    ]);
    const alert = get("close-error");
    expect(alert.getAttribute("role")).toBe("alert");
    expect(alert.textContent).toMatch(expected);
    if (code !== "close_blocked") expect(alert.textContent).not.toMatch(/สี่ขั้นแรก|งวดก่อนหน้า|first four|previous period/i);
    expect(container.textContent).not.toMatch(/private-|close_blocked|period_not_ended|unknown_fixture|HTTP 422/);
  });

  it("distinguishes awaiting review from a lock and leaves the return reason and controls intact", async () => {
    const { get, find, explore } = await mount({ ...open, status: "in_review", can_approve: true }, "en");
    expect(find("close-submit")).toBeNull();
    expect(get("close-approve")).toBeTruthy();
    expect(get("close-return").hasAttribute("disabled")).toBe(true);
    const reason = get("close-reason");
    expect(reason.getAttribute("maxLength")).toBe("200");
    await fire(reason, "onChange", { target: { value: "  " } });
    expect(get("close-return").hasAttribute("disabled")).toBe(true);
    await fire(reason, "onChange", { target: { value: "Check again" } });
    expect(await explore("review")).toMatch(/awaiting.*review/i);
    expect(await explore("close")).toMatch(/lock date/i);
    expect((reason as unknown as HTMLTextAreaElement).value).toBe("Check again");
    expect(get("close-return").hasAttribute("disabled")).toBe(false);
  });

  it("does not infer an approval from closed status or fabricate an omitted count", async () => {
    const { get, find, step, explore } = await mount({
      ...open, status: "closed", can_approve: true, lock_date: open.period_end,
      steps: keys.map(key => ({ key, done: true, count: key === "documents" ? 0 : undefined })),
    }, "en");
    expect(get("close-progress").textContent).toContain("6 of 6");
    expect(await explore("documents")).not.toMatch(/\d+ pending/);
    expect(step("documents").textContent).toContain("Done");
    expect(step("documents").textContent).not.toContain("0 pending");
    expect(step("adjustments").textContent).not.toContain("0 pending");
    for (const action of ["submit", "approve", "return", "reason"]) expect(find("close-" + action)).toBeNull();
    expect(await explore("review")).toMatch(/closed/i);
    expect(step("review").textContent).not.toMatch(/approved|approver|previous period/i);
    expect(await explore("close")).toMatch(/lock date.*month-end/i);
    expect(step("review").textContent).not.toMatch(/approved by/i);
  });

  it("explains a closed Thai period without attributing approval or repeating a zero count", async () => {
    const { step, explore } = await mount({
      ...open, status: "closed", lock_date: open.period_end, review: { cycle: 1, approved_by: "private-fixture" },
      steps: keys.map(key => ({ key, done: true, count: key === "documents" ? 0 : undefined })),
    });
    expect(await explore("review")).toBe("ขั้นตรวจถือว่าเสร็จเมื่อสถานะงวดเป็นปิดงวดแล้ว");
    expect(step("documents").textContent).not.toContain("ค้าง 0");
  });

  it("keeps an explicit zero distinct from an omitted count on incomplete rows", async () => {
    const { step, checkReadOnly } = await mount({
      ...open, steps: keys.map(key => ({ key, done: false, count: key === "documents" ? 0 : undefined })),
    }, "en");
    expect(step("documents").textContent).toContain("0 pending");
    expect(step("adjustments").textContent).toContain("Pending");
    expect(step("adjustments").textContent).not.toMatch(/\d+ pending/);
    checkReadOnly();
  });

  it("shows pending Thai counts without offering approval or exposing unrelated response fields", async () => {
    const { get, find, container, step, explore } = await mount({
      ...open, status: "in_review", debit_satang: 987654321, review: { cycle: 1, submitted_by: "private-fixture" },
      steps: keys.map((key, i) => ({ key, done: false, count: [1, 3][i] })),
    });
    expect(get("close-status").textContent).toBe("รอตรวจอนุมัติ");
    expect(step("documents").textContent).toContain("ค้าง 1 รายการ");
    expect(step("adjustments").textContent).toContain("ค้าง 3 รายการ");
    expect(step("trial_balance").textContent).toContain("ยังไม่เสร็จ");
    expect(await explore("review")).toContain("ส่งกลับแก้");
    expect(await explore("trial_balance")).toContain("สิ้นงวด");
    expect(container.textContent).not.toMatch(/private-fixture|987654321|฿/);
    for (const action of ["submit", "approve", "return", "reason"]) expect(find("close-" + action)).toBeNull();
  });

  it("preserves returned notes and the review cycle", async () => {
    const { container, get, explore } = await mount({ ...open, review: { cycle: 2, note: "ตรวจอีกครั้ง" } });
    expect(container.textContent).toContain("รอบที่ 2");
    await explore("review");
    expect(get("close-returned").textContent).toContain("ตรวจอีกครั้ง");
  });

  it.each([403, 500])("keeps a failed read (%i) free of details, actions and links", async status => {
    const { container, links, checkReadOnly } = await mount({ error: "internal fixture" }, "th", finance, { status });
    expect(elements(container).find(el => el.getAttribute("role") === "alert")?.textContent).toContain(status === 403 ? "ไม่มีสิทธิ์" : "โหลดข้อมูลไม่สำเร็จ");
    expect(container.textContent).not.toContain("internal fixture");
    expect(links).toHaveLength(0);
    expect(elements(container).some(el => el.tagName === "BUTTON")).toBe(false);
    checkReadOnly();
  });
});
