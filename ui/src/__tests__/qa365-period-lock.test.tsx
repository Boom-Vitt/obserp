import { onlineManager } from "@tanstack/react-query";
import { act, useState } from "react";
import { describe, expect, it, vi } from "vitest";
import { AuthContext, type SessionInfo } from "../components/AuthGate";
import { getFixtureErpOverview } from "../components/erp-suite/fixtures";
import { closeErpFiscalPeriod, type ErpFiscalPeriod } from "../lib/erpSuiteApi";
import * as calendar from "../lib/invoiceStatus";
import { ErpSuitePage } from "../routes/erp-suite";
import { fire, settle, type FakeElement } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

vi.mock("@tanstack/react-router", () => ({ useSearch: () => ({ tab: "accounting" }) }));

const getUrl = "/api/v2/erp/overview";
const postUrl = "/api/v2/erp/accounting/periods/close";
const queryKey = ["erp-suite", "overview"];
const period = "2026-11";
const toggle = "period-toggle-" + period;
const receipt = { period, lock_date: "2026-11-30", already_closed: false };
const raw = { as_of: "2026-12-17", accounting: { lock_date: "2026-10-31" } };
const locked = { ...raw, accounting: { lock_date: receipt.lock_date } };
const bangkokToday = calendar.bangkokToday;
function snapshot(periods?: ErpFiscalPeriod[]) {
  const data = getFixtureErpOverview();
  data.as_of = raw.as_of;
  if (periods) data.accounting.periods = periods;
  return data;
}

// The fake DOM has no native dispatch. Keep the original handler to simulate replay.
function handler(el: FakeElement) {
  const key = Object.keys(el).find(k => k.startsWith("__reactProps$"))!;
  return (el as unknown as Record<string, { onClick: (e: { currentTarget: FakeElement }) => void }>)[key].onClick;
}
type Scope = SessionInfo & { away?: boolean; ready: boolean };
async function mount({ initial = snapshot(), locale = "en", date = raw.as_of }: {
  initial?: unknown; locale?: string; date?: string;
} = {}) {
  const today = vi.spyOn(calendar, "bangkokToday").mockReturnValue(date);
  let update!: (patch: Partial<Scope>) => void;
  function Panel() {
    const [{ away, ready, ...session }, set] = useState<Scope>({
      ready: true, authenticated: true, role: "member", permissions: ["finance:access", "finance:approve"],
      org_id: "test", operating_site: "A", user_id: "qa", session_id: "one",
    });
    update = patch => set(old => ({ ...old, ...patch }));
    return <AuthContext.Provider value={{
      session, ready, status: "authenticated", signOut: async () => {}, landing: false, clearLanding() {},
    }}>{!away && <ErpSuitePage />}</AuthContext.Provider>;
  }
  const reply = vi.fn(async () => json(receipt));
  const read = vi.fn(async () => json(locked)).mockResolvedValueOnce(json(initial));
  const page = await mountAiPage(<Panel />, (url, init) => {
    if (url === getUrl && init?.method === "GET") return read();
    if (url === postUrl && init?.method === "POST") return reply();
    throw new Error("Unexpected request");
  }, () => window.localStorage.setItem("obserp:locale", locale));
  const invalidate = vi.spyOn(page.client, "invalidateQueries");
  const text = () => page.get("period-feedback").textContent;
  const tab = (name: string) => page.click(elements(page.container).find(el => el.getAttribute("id") === "ex-tab-" + name)!);
  const change = async (patch: Partial<Scope>) => { await act(async () => update(patch)); await settle(); };
  const replace = async (data: unknown) => {
    await act(async () => { page.client.setQueryData(queryKey, { source: "live", data }); });
    await settle();
  };
  const refresh = async (data: unknown) => {
    read.mockResolvedValueOnce(json(data));
    await act(async () => page.client.invalidateQueries({ queryKey }));
    await settle();
  };
  const confirm = async () => {
    await page.click(toggle);
    await page.click("period-confirm");
    await settle();
  };
  const defer = () => {
    let finish!: (r: Response | Error) => void;
    reply.mockImplementationOnce(() => new Promise((resolve, reject) => {
      finish = r => r instanceof Error ? reject(r) : resolve(r);
    }));
    return async (response: Response | Error) => { await act(async () => finish(response)); await settle(); };
  };
  return { ...page, today, reply, read, invalidate, text, tab, change, replace, refresh, confirm, defer, update };
}

describe("accounting period locks", () => {
  it.each(["en", "th"])("explains December 17 without inventing an ended row in %s", async locale => {
    const ui = await mount({ initial: raw, locale });
    const button = ui.get("period-toggle-2026-12");
    expect(button.hasAttribute("disabled")).toBe(true);
    expect(button.getAttribute("aria-describedby")).toBeTruthy();
    const section = ui.get("erp-periods-list").parentNode!.textContent;
    expect(section).toMatch(locale === "th" ? /พ้นวันสิ้นเดือน/ : /day after month end/i);
    expect(section).toMatch(locale === "th" ? /งวดก่อนหน้า/ : /earlier periods/i);
    expect(section).toMatch(locale === "th" ? /ยังไม่สิ้นสุด/ : /has not ended/i);
    expect(ui.find(toggle)).toBeNull();
    expect(ui.find("period-toggle-2026-10")).toBeNull();
    expect(ui.get("period-reopen-unavailable-2026-10").textContent).toMatch(/เปิดงวด|reopen/i);
    expect(section).toMatch(locale === "th" ? /ในรายการนี้มีเพียงเดือนปัจจุบัน.*ยังไม่มีงวดที่สิ้นสุดแล้วให้ปิด/ :
      /only the current month is shown as open.*no open month in this list has ended/i);
    expect(ui.get("period-reopen-unavailable-2026-10").getAttribute("class")).toBe("ex-sub");
    expect(button.parentNode!.parentNode).toMatchObject({ nodeName: "TD" });
    expect((button.parentNode!.parentNode as FakeElement).getAttribute("class")).toBe("ex-num");
    expect(ui.reply).not.toHaveBeenCalled();
  });

  it.each(["en", "th"])("explains a current-only Go overview without a prior lock in %s", async locale => {
    const ui = await mount({ initial: { as_of: raw.as_of, accounting: { lock_date: "" } }, locale });
    const list = ui.get("erp-periods-list");
    expect(list.parentNode!.textContent).toMatch(locale === "th" ? /ยังไม่มีงวดที่สิ้นสุดแล้วให้ปิด/ :
      /no open month in this list has ended/i);
    expect(list.textContent).not.toContain(period);
    expect(ui.get("period-toggle-2026-12").hasAttribute("disabled")).toBe(true);
    expect(ui.find("period-review")).toBeNull();
    expect(ui.reply).not.toHaveBeenCalled();
  });

  it.each([undefined, "", "2026-02-30", "2026-12-bad"])("never derives a closable row from invalid as_of %s", async as_of => {
    const ui = await mount({ initial: { ...raw, as_of }, date: "2027-01-01" });
    expect(ui.find("period-toggle-2026-12")).toBeNull();
    expect(ui.find("period-toggle-2026-02")).toBeNull();
    expect(ui.get("erp-periods-list").parentNode!.textContent).toMatch(/refresh/i);
  });

  it("blocks the final Bangkok second, future, invalid and implicitly locked months", async () => {
    const ui = await mount({ date: bangkokToday(new Date("2026-11-30T16:59:59Z")), initial: snapshot([
      { period: "2026-10", status: "CLOSED" },
      ...["2026-09", period, "2026-12", "2026-00", "1999-12", "2026-9"].map(p => ({ period: p, status: "OPEN" as const })),
    ]) });
    for (const p of ["2026-09", period, "2026-12", "2026-00", "1999-12", "2026-9"]) {
      expect(ui.get("period-toggle-" + p).hasAttribute("disabled"), p).toBe(true);
    }
    expect(ui.get("erp-periods-list").textContent).toMatch(/already locked/i);
    expect(ui.get("erp-periods-list").textContent).toMatch(/invalid/i);
    expect(ui.reply).not.toHaveBeenCalled();
  });

  it.each(["en", "th"])("reviews from midnight Bangkok, cancels and consumes just one exact POST in %s", async locale => {
    const ui = await mount({ locale, date: bangkokToday(new Date("2026-11-30T17:00:00Z")) });
    const open = ui.get(toggle);
    open.focus();
    await fire(open, "onClick", { currentTarget: open });
    const review = ui.get("period-review");
    expect(document.activeElement === (review as unknown)).toBe(true);
    expect(review.textContent).toContain(period);
    expect(review.textContent).toMatch(locale === "th" ? /งวดก่อนหน้า/ : /earlier periods/i);
    expect(review.textContent).toMatch(locale === "th" ? /เปิดงวด.*ไม่ได้/ : /cannot reopen/i);
    const stale = handler(ui.get("period-confirm"));
    await ui.click("period-cancel");
    expect(document.activeElement === (open as unknown)).toBe(true);
    await ui.click(open);
    const button = ui.get("period-confirm");
    const confirm = handler(button);
    await act(async () => stale({ currentTarget: button }));
    expect(ui.reply).not.toHaveBeenCalled();
    const status = ui.get("period-feedback");
    const finish = ui.defer();
    await act(async () => { confirm({ currentTarget: button }); confirm({ currentTarget: button }); });
    await settle();
    expect(ui.get("period-feedback") === status).toBe(true);
    expect(status.getAttribute("role")).toBe("status");
    expect(ui.text()).toMatch(locale === "th" ? /กำลัง/ : /closing/i);
    expect(ui.get(toggle).hasAttribute("disabled")).toBe(true);
    await finish(json(receipt));
    expect(ui.fetcher.mock.calls.filter(([url]) => url === postUrl)).toEqual([
      [postUrl, expect.objectContaining({ method: "POST", body: JSON.stringify({ period }) })],
    ]);
    expect(ui.invalidate).toHaveBeenCalledExactlyOnceWith({ queryKey });
    expect(ui.text()).toContain(receipt.lock_date);
    expect(ui.text()).toMatch(locale === "th" ? /ปิดงวดแล้ว/ : /period closed/i);
    expect(ui.text()).toMatch(locale === "th" ? /ผลยืนยันระบุว่าล็อกถึง/ : /receipt confirms a lock through/i);
    expect(ui.text()).not.toMatch(/ข้อมูลอาจยังไม่เป็นปัจจุบัน|out of date/i);
    expect(ui.find(toggle)).toBeNull();
    expect(elements(ui.container).filter(el => el.getAttribute("data-testid") === "period-feedback")).toHaveLength(1);
  });

  it("distinguishes an existing later lock and warns when refresh fails", async () => {
    const ui = await mount({ date: "2027-01-01" });
    ui.reply.mockResolvedValueOnce(json({ ...receipt, already_closed: true, lock_date: "2026-12-31" }));
    ui.read.mockRejectedValueOnce(new Error("PRIVATE"));
    await ui.confirm();
    expect(ui.text()).toMatch(/already locked/i);
    expect(ui.text()).toContain("2026-12-31");
    expect(ui.text()).toMatch(/refresh/i);
    expect(ui.container.textContent).not.toContain("PRIVATE");
    expect(ui.get(toggle).hasAttribute("disabled")).toBe(true);
    expect(ui.reply).toHaveBeenCalledTimes(1);
  });

  it.each([
    [422, "period_not_ended", /has not ended/i], [422, "bad_period", /rejected/i],
    [507, "full", /rejected/i],
    [403, "forbidden", /permission/i], [401, "authentication_required", /sign.in/i],
    [500, "unexpected", /unknown/i], [0, "offline", /unknown/i], [200, "invalid", /unknown/i],
  ] as const)("contains HTTP %s %s without leaking detail or retrying", async (status, error, expected) => {
    const ui = await mount();
    if (status) ui.reply.mockResolvedValueOnce(json({ error, detail: "PRIVATE" }, status));
    else ui.reply.mockRejectedValueOnce(new TypeError("PRIVATE"));
    await ui.confirm();
    expect(ui.text()).toContain(period);
    expect(ui.text()).toMatch(expected);
    expect(ui.container.textContent).not.toContain("PRIVATE");
    expect(ui.reply).toHaveBeenCalledTimes(1);
    expect(ui.invalidate).not.toHaveBeenCalled();
    expect(ui.find("period-confirm")).toBeNull();
  });

  it.each([
    {}, { status: "CLOSED", period }, { lock_date: receipt.lock_date, already_closed: false },
    { period, lock_date: receipt.lock_date }, { ...receipt, period: "2026-10" }, { ...receipt, already_closed: "false" },
    { ...receipt, lock_date: "2026-11-29" }, { ...receipt, lock_date: "2026-12-31" },
    { ...receipt, already_closed: true, lock_date: "2026-10-31" },
    { ...receipt, already_closed: true, lock_date: "2026-11-31" },
    { ...receipt, already_closed: true, lock_date: "2026-12-31" },
    { ...receipt, error: "PRIVATE" }, { ...receipt, status: "OPEN" },
  ])("rejects an unproven receipt %#", async body => {
    vi.spyOn(calendar, "bangkokToday").mockReturnValue(raw.as_of);
    vi.stubGlobal("fetch", vi.fn(async () => json(body)));
    await expect(closeErpFiscalPeriod(period)).rejects.toThrow();
  });

  it("hides the action without approval and retires each old confirmation", async () => {
    const ui = await mount();
    const original = ["finance:access", "finance:approve"];
    for (const [patch, restore] of [
      [{ permissions: ["finance:access"] }, { permissions: original }],
      [{ ready: false }, { ready: true }], [{ authenticated: false }, { authenticated: true }],
      [{ role: "finance" }, { role: "member" }], [{ user_id: "other" }, { user_id: "qa" }],
      [{ org_id: "other" }, { org_id: "test" }], [{ operating_site: "B" }, { operating_site: "A" }],
      [{ session_id: "two" }, { session_id: "one" }], [{ away: true }, { away: false }],
    ] satisfies [Partial<Scope>, Partial<Scope>][]) {
      await ui.click(toggle);
      const button = ui.get("period-confirm");
      const stale = handler(button);
      await ui.change(patch);
      if ("permissions" in patch) expect(ui.find(toggle)).toBeNull();
      await ui.change(restore);
      expect(ui.find("period-confirm")).toBeNull();
      await act(async () => stale({ currentTarget: button }));
    }
    expect(ui.reply).not.toHaveBeenCalled();
  });

  it("retires review on panel, data, refresh busy and business month changes", async () => {
    const ui = await mount();
    for (const change of [
      async () => { await ui.tab("supply"); await ui.tab("accounting"); },
      async () => { await ui.replace({ ...snapshot(), as_of: "2026-12-18" }); },
      async () => { await ui.replace(snapshot([{ period, status: "OPEN" }])); },
      async () => {
        let resolve!: (r: Response) => void;
        ui.read.mockImplementationOnce(() => new Promise(done => { resolve = done; }));
        const refreshing = ui.client.refetchQueries({ queryKey });
        await settle();
        expect(ui.get(toggle).hasAttribute("disabled")).toBe(true);
        resolve(json(snapshot()));
        await act(async () => refreshing);
        await settle();
      },
      async () => { ui.today.mockReturnValue("2027-01-01"); await ui.change({}); },
    ]) {
      await ui.click(toggle);
      const button = ui.get("period-confirm");
      const stale = handler(button);
      await change();
      expect(ui.find("period-confirm")).toBeNull();
      await act(async () => stale({ currentTarget: button }));
    }
    expect(ui.reply).not.toHaveBeenCalled();
  });

  it("does not queue an offline confirmation on reconnect", async () => {
    const ui = await mount();
    await ui.click(toggle);
    try {
      onlineManager.setOnline(false);
      await ui.click("period-confirm");
      expect(ui.text()).toMatch(/offline/i);
    } finally {
      onlineManager.setOnline(true);
      await settle();
    }
    expect(ui.reply).not.toHaveBeenCalled();
    expect(ui.find("period-confirm")).toBeNull();
  });

  it.each(["offline", "unmount", "switch"])("checks %s at the boundary between confirm and the mutation", async boundary => {
    const ui = await mount();
    await ui.click(toggle);
    const button = ui.get("period-confirm");
    try {
      if (boundary === "offline") {
        await act(async () => {
          onlineManager.setOnline(false);
          handler(button)({ currentTarget: button });
          onlineManager.setOnline(true);
        });
      } else {
        act(() => {
          handler(button)({ currentTarget: button });
          ui.update(boundary === "unmount" ? { away: true } : { operating_site: "B" });
        });
      }
      await settle();
      expect(ui.reply).not.toHaveBeenCalled();
    } finally {
      onlineManager.setOnline(true);
    }
  });

  it("requires a fresh review if midnight passes without a render", async () => {
    const ui = await mount();
    await ui.click(toggle);
    ui.today.mockReturnValue("2027-01-01");
    await ui.click("period-confirm");
    expect(ui.reply).not.toHaveBeenCalled();
    expect(ui.find("period-confirm")).toBeNull();
  });

  it.each([period, "2026-12"])("rejects a new snapshot before dispatch even with open month %s", async month => {
    const ui = await mount();
    await ui.click(toggle);
    const button = ui.get("period-confirm");
    await act(async () => {
      handler(button)({ currentTarget: button });
      ui.client.setQueryData(queryKey, { source: "live", data: snapshot([{ period: month, status: "OPEN" }]) });
    });
    await settle();
    expect(ui.reply).not.toHaveBeenCalled();
    expect(ui.find("period-confirm")).toBeNull();
    expect(ui.text()).not.toMatch(/closing|period closed/i);
  });

  it("clears a settled refusal on refresh but reports a later refusal for its requested month", async () => {
    const ui = await mount();
    ui.reply.mockResolvedValueOnce(json({ error: "bad_period" }, 422));
    await ui.confirm();
    expect(ui.text()).toMatch(/rejected/i);
    await ui.replace(snapshot([{ period, status: "OPEN" }]));
    expect(ui.text()).toBe("");
    const finish = ui.defer();
    await ui.confirm();
    await ui.replace(snapshot([{ period: "2026-12", status: "OPEN" }]));
    await finish(json({ error: "bad_period" }, 422));
    expect(ui.text()).toMatch(/2026-11.*rejected/i);
    expect(ui.reply).toHaveBeenCalledTimes(2);
  });

  it.each([
    ["new lock", 200, receipt, /period closed.*2026-11-30/i, true],
    ["existing lock", 200, { ...receipt, already_closed: true, lock_date: "2026-12-31" }, /already locked.*2026-12-31/i, true],
    ["wrong month", 200, { ...receipt, period: "2026-12", lock_date: "2026-12-31" }, /unknown/i, false],
    ["unfinished", 422, { error: "period_not_ended" }, /has not ended/i, false],
    ["forbidden", 403, { detail: "PRIVATE" }, /permission/i, false],
    ["server error", 500, { detail: "PRIVATE" }, /unknown/i, false],
    ["lost response", 0, {}, /unknown/i, false],
  ] as const)("keeps the requested month across concurrent invalidations for %s", async (_, status, body, expected, confirmed) => {
    const ui = await mount({ date: "2027-01-02" });
    const finish = ui.defer();
    await ui.confirm();
    expect(ui.reply).toHaveBeenCalledTimes(1);
    const feedback = ui.get("period-feedback");
    await ui.refresh(snapshot([{ period, status: "OPEN" }]));
    expect(ui.text()).toMatch(/2026-11.*closing/i);
    expect(ui.get(toggle).hasAttribute("disabled")).toBe(true);
    const replacement = { ...raw, as_of: "2027-01-02" };
    await ui.refresh(replacement);
    expect(ui.find(toggle)).toBeNull();
    expect(ui.text()).toMatch(/2026-11.*closing/i);
    ui.read.mockResolvedValueOnce(json(replacement));
    await finish(status ? json(body, status) : new TypeError("PRIVATE"));
    expect(ui.get("period-feedback") === feedback).toBe(true);
    expect(ui.text()).toContain(period);
    expect(ui.text()).toMatch(expected);
    expect(ui.text()).not.toContain("2027-01");
    expect(ui.container.textContent).not.toContain("PRIVATE");
    expect(ui.get("period-toggle-2027-01").hasAttribute("disabled")).toBe(true);
    expect(ui.find("period-reopen-unavailable-2027-01")).toBeNull();
    if (confirmed) {
      expect(ui.text()).toMatch(/out of date/i);
      expect(ui.read).toHaveBeenCalledTimes(4);
    } else {
      expect(ui.text()).not.toMatch(/period closed|already locked|receipt confirms/i);
      expect(ui.read).toHaveBeenCalledTimes(3);
    }
    expect(ui.fetcher.mock.calls.filter(([url]) => url === postUrl)).toEqual([
      [postUrl, expect.objectContaining({ method: "POST", body: JSON.stringify({ period }) })],
    ]);
  });

  it.each([
    [{ permissions: ["finance:access"] }, { permissions: ["finance:access", "finance:approve"] }],
    [{ user_id: "other" }, { user_id: "qa" }],
    [{ session_id: "two" }, { session_id: "one" }],
    [{ org_id: "other" }, { org_id: "test" }],
    [{ operating_site: "B" }, { operating_site: "A" }],
    [{ allowed_sites: ["B"] }, { allowed_sites: undefined }],
    [{ allowed_departments: ["other"] }, { allowed_departments: undefined }],
    [{ effective_tabs: ["/erp-suite"] }, { effective_tabs: undefined }],
    [{ away: true }, { away: false }],
  ] satisfies [Partial<Scope>, Partial<Scope>][])("retires a refreshed pending close on scope change %j", async (patch, restore) => {
    const ui = await mount();
    const finish = ui.defer();
    await ui.confirm();
    await ui.refresh(snapshot([{ period, status: "OPEN" }]));
    expect(ui.text()).toMatch(/2026-11.*closing/i);
    await ui.change(patch);
    if ("permissions" in patch) expect(ui.find("period-feedback")).toBeNull();
    await ui.change(restore);
    expect(ui.text()).toBe("");
    expect(ui.get(toggle).hasAttribute("disabled")).toBe(true);
    await finish(json(receipt));
    expect(ui.text()).toBe("");
    expect(ui.reply).toHaveBeenCalledTimes(1);
  });

  it("does not restore a late refusal after leaving and returning to accounting", async () => {
    const ui = await mount();
    const finish = ui.defer();
    await ui.confirm();
    await ui.tab("supply");
    await ui.tab("accounting");
    await finish(json({ error: "bad_period" }, 422));
    expect(ui.text()).toBe("");
    expect(ui.reply).toHaveBeenCalledTimes(1);
  });

  it("shows a refusal delivered in the same turn as a replacement, then clears it on the next refresh", async () => {
    const ui = await mount();
    const finish = ui.defer();
    await ui.confirm();
    await act(async () => {
      ui.client.setQueryData(queryKey, { source: "live", data: snapshot([{ period: "2026-12", status: "OPEN" }]) });
      await finish(json({ error: "bad_period" }, 422));
    });
    await settle();
    expect(ui.text()).toMatch(/2026-11.*rejected/i);
    await ui.refresh(raw);
    expect(ui.text()).toBe("");
    expect(ui.reply).toHaveBeenCalledTimes(1);
  });

  it.each(["2026-11-10", "2026-12-31"])("keeps the receipt distinct from overview lock %s", async lock_date => {
    const ui = await mount({ date: "2027-01-02" });
    const finish = ui.defer();
    await ui.confirm();
    ui.read.mockResolvedValueOnce(json({ as_of: "2027-01-02", accounting: { lock_date } }));
    await finish(json(receipt));
    expect(ui.text()).toMatch(/2026-11.*period closed.*2026-11-30/i);
    expect(ui.text()).not.toContain(lock_date);
    expect(/out of date/i.test(ui.text())).toBe(lock_date < receipt.lock_date);
    expect(ui.reply).toHaveBeenCalledTimes(1);
  });

  it("warns about a stale overview even when the refresh answers 200", async () => {
    const ui = await mount();
    ui.read.mockResolvedValueOnce(json(snapshot()));
    await ui.confirm();
    expect(ui.text()).toMatch(/period closed/i);
    expect(ui.text()).toMatch(/refresh/i);
    expect(ui.get(toggle).hasAttribute("disabled")).toBe(true);
    expect(ui.reply).toHaveBeenCalledTimes(1);
  });

  it("keeps the validated receipt when invalidation itself rejects and prevents another write", async () => {
    const ui = await mount();
    ui.invalidate.mockRejectedValueOnce(new Error("PRIVATE"));
    ui.reply.mockResolvedValueOnce(json({ ...receipt, already_closed: true }));
    await ui.confirm();
    expect(ui.text()).toMatch(/already locked/i);
    expect(ui.text()).toMatch(/refresh/i);
    expect(ui.get(toggle).hasAttribute("disabled")).toBe(true);
    expect(ui.reply).toHaveBeenCalledTimes(1);
    expect(ui.container.textContent).not.toContain("PRIVATE");
  });

  it.each([true, false])("ignores late outcomes after remount and site change (success %s)", async success => {
    const ui = await mount();
    const finish = ui.defer();
    await ui.confirm();
    await ui.change({ away: true });
    await ui.change({ away: false });
    expect(ui.get(toggle).hasAttribute("disabled")).toBe(true);
    await ui.change({ operating_site: "B" });
    await finish(success ? json(receipt) : json({ detail: "PRIVATE" }, 403));
    expect(ui.text()).toBe("");
    expect(ui.reply).toHaveBeenCalledTimes(1);
    expect(ui.invalidate).toHaveBeenCalledTimes(success ? 1 : 0);
  });
});
