import { act, useState, type ComponentProps } from "react";
import { describe, expect, it, vi } from "vitest";
import { AuthContext } from "../components/AuthGate";
import { AccountingAssetsTab } from "../components/erp-suite/AccountingAssetsTab";
import { UNAUTHORIZED_EVENT } from "../lib/api";
import { ErpAuthError, type ErpOverviewData } from "../lib/erpSuiteApi";
import { ErpSuitePage } from "../routes/erp-suite";
import { fire, settle, type FakeElement } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

vi.mock("@tanstack/react-router", () => ({ useSearch: () => ({ tab: "accounting" }) }));

type Props = ComponentProps<typeof AccountingAssetsTab>;
const date = "2026-12-17";
const data: ErpOverviewData["accounting"] = {
  coa: [
    { code: "1110", name_en: "Test cash", name_th: "เงินสดทดสอบ", account_type: "ASSET", balance_satang: 0 },
    { code: "4110", name_en: "Test sales", name_th: "ยอดขายทดสอบ", account_type: "REVENUE", balance_satang: 0 },
  ],
  periods: [{ period: "2026-11", status: "CLOSED" }, { period: "2026-12", status: "OPEN" }],
  journal_entries: [], bank_lines: [], fixed_assets: [],
};

// The fake DOM has no native select synchronization or event dispatch.
function props(el: FakeElement) {
  const key = Object.keys(el).find(k => k.startsWith("__reactProps$"))!;
  type Handlers = { value: string; onClick: () => void; onSubmit: (event: { preventDefault(): void }) => void };
  return (el as unknown as Record<string, Handlers>)[key];
}
const change = (el: FakeElement, value: string) => fire(el, "onChange", { target: { value } });

const overviewUrl = "/api/v2/erp/overview";
const postUrl = "/api/v2/erp/accounting/journal-entries";
const overview = () => json({ as_of: date, accounting: { chart_of_accounts: data.coa } });

async function mount(locale = "en", target: "tab" | "route" = "tab") {
  const post = vi.fn<NonNullable<Props["onPostJe"]>>().mockResolvedValue(undefined);
  const permissions = target === "route" ? ["finance:access", "finance:create"] : undefined;
  type State = Props & { site: string };
  let update: (patch: Partial<State>) => void;
  function Panel() {
    const [{ site, ...tab }, set] = useState<State>({ site: "A", data, asOf: date, onPostJe: post });
    update = patch => set(old => ({ ...old, ...patch }));
    return <AuthContext.Provider value={{
      ready: true, status: "authenticated", session: { authenticated: true, operating_site: site, permissions },
      signOut: async () => {}, clearLanding() {}, landing: false,
    }}>{target === "route" ? <ErpSuitePage /> : <AccountingAssetsTab {...tab} />}</AuthContext.Provider>;
  }
  const page = await mountAiPage(<Panel />, (url, init) => {
    if (target === "route" && url === overviewUrl && init?.method === "GET") return overview();
    throw new Error("unexpected request");
  }, () => window.localStorage.setItem("obserp:locale", locale));
  const form = () => elements(page.container).find(el => el.tagName === "FORM")!;
  const fields = () => elements(form()).filter(el => el.tagName === "SELECT" ||
    (el.tagName === "INPUT" && !el.hasAttribute("data-testid")));
  const line = async (i: number, code: string, debit: string, credit: string) => {
    for (const [j, v] of [code, debit, credit].entries()) await change(fields()[i * 3 + j], v);
  };
  const pair = async (amount = "1") => {
    await line(0, "1110", amount, "0");
    await line(1, "4110", "0", amount);
  };
  const add = () => page.click(elements(form()).find(el => el.tagName === "BUTTON" && /Add Line|เพิ่มบรรทัด/.test(el.textContent))!);
  const submit = () => fire(form(), "onSubmit", { preventDefault() {} });
  const message = () => page.get("je-balance-check").textContent;
  const values = () => fields().map(el => props(el).value);
  return { ...page, post, pair, add, line, form, fields, values, message, submit,
    refresh: (patch: Partial<State>) => act(async () => update(patch)) };
}

describe("manual journal review", () => {
  it.each(["en", "th"])("keeps a fresh draft neutral and edited validation out of live regions in %s", async locale => {
    const ui = await mount(locale);
    const check = ui.get("je-balance-check");
    const neutral = () => {
      expect(check.getAttribute("class")).not.toMatch(/ex-banner-(crit|ok)/);
      expect(check.hasAttribute("role")).toBe(false);
      expect(ui.message()).toContain(locale === "th" ? "อย่างน้อย 2" : "at least two");
      expect(ui.get("post-je-btn").hasAttribute("disabled")).toBe(true);
    };
    neutral();
    await ui.submit();
    expect(ui.find("je-review")).toBeNull();
    await change(ui.fields()[0], "1110");
    expect(ui.message()).toContain(locale === "th" ? "บรรทัดที่ 1" : "Line 1");
    expect(check.getAttribute("class")).toContain("ex-banner-crit");
    expect(check.hasAttribute("role")).toBe(false);
    expect(check.hasAttribute("aria-live")).toBe(false);
    await ui.pair();
    expect(check.hasAttribute("role")).toBe(false);
    await ui.submit();
    ui.get("je-confirm").focus();
    await ui.click("je-confirm");
    neutral();
    expect(ui.post).toHaveBeenCalledTimes(1);
    await ui.refresh({ data: { ...data, periods: [{ period: "2026-12", status: "CLOSED" }] } });
    expect(ui.message()).toContain(locale === "th" ? "ปิดแล้ว" : "locked");
  });

  it.each(["en", "th"])("returns keyboard focus to the new draft after confirmation in %s", async locale => {
    const ui = await mount(locale);
    await ui.pair();
    await ui.submit();
    ui.get("je-confirm").focus();
    await ui.click("je-confirm");
    expect(ui.win.document.activeElement === ui.get("je-date-input")).toBe(true);
  });

  it.each([true, false])("respects focus moved elsewhere during a delayed post (success %s)", async success => {
    const ui = await mount();
    let finish!: () => void;
    ui.post.mockImplementationOnce(() => new Promise<void>((resolve, reject) => {
      finish = () => success ? resolve() : reject(new TypeError("offline"));
    }));
    await ui.pair();
    await ui.submit();
    ui.get("je-confirm").focus();
    await ui.click("je-confirm");
    expect(ui.win.document.activeElement === ui.get("je-balance-check")).toBe(true);
    expect(ui.get("je-balance-check").getAttribute("tabindex")).toBe("-1");
    expect(ui.message()).toContain("Posting");
    const elsewhere = ui.win.document.createElement("button");
    ui.win.document.body.appendChild(elsewhere);
    elsewhere.focus();
    await act(async () => finish());
    expect(ui.win.document.activeElement === elsewhere).toBe(true);
    expect(ui.post).toHaveBeenCalledTimes(1);
  });

  it("starts empty, requires confirmation for one baht and clears the submitted pair", async () => {
    const ui = await mount();
    const empty = ["", "", "", "", "", ""];
    expect(ui.values()).toEqual(empty);
    expect(ui.get("post-je-btn").hasAttribute("disabled")).toBe(true);
    await ui.pair();
    await change(ui.get("je-memo-input"), "  One baht  ");
    const oldSubmit = props(ui.form()).onSubmit;
    await ui.click("post-je-btn");
    await ui.submit();
    expect(ui.post).not.toHaveBeenCalled();
    expect(ui.get("je-review").textContent).toContain("One baht");
    await ui.click("je-confirm");
    expect(ui.post).toHaveBeenCalledExactlyOnceWith({
      posting_date: date, memo: "One baht", lines: [
        { account_code: "1110", debit_satang: 100, credit_satang: 0 },
        { account_code: "4110", debit_satang: 0, credit_satang: 100 },
      ],
    });
    expect(ui.values()).toEqual(empty);
    expect(props(ui.get("je-memo-input")).value).toBe("");
    await ui.submit();
    expect(ui.find("je-confirm")).toBeNull();
    await ui.pair("2");
    await act(async () => oldSubmit({ preventDefault() {} }));
    expect(ui.find("je-review")?.textContent).toBeUndefined();
    expect(ui.post).toHaveBeenCalledTimes(1);
    expect(ui.fetcher).not.toHaveBeenCalled();
  });

  it("explains an empty chart, shows available names and reviews each split line in order", async () => {
    const ui = await mount();
    await ui.refresh({ data: { ...data, coa: [] } });
    expect(ui.message()).toContain("No accounts");
    await ui.submit();
    expect(ui.find("je-confirm")).toBeNull();
    await ui.refresh({ data: { ...data, coa: [{ ...data.coa[0], name_en: "1110" }, data.coa[1]] } });
    await ui.pair("0.30");
    await ui.add();
    expect(ui.values().slice(6)).toEqual(["", "", ""]);
    await ui.line(1, "4110", "", "0.10");
    await ui.line(2, "4110", "", "0.20");
    await ui.submit();
    const reviewed = elements(ui.get("je-review")).filter(el => el.tagName === "LI");
    expect(reviewed.map(el => elements(el).map(child => child.textContent))).toEqual([
      ["1. 1110 · เงินสดทดสอบ", "Debit ฿0.30 · Credit ฿0.00"],
      ["2. 4110 · Test sales", "Debit ฿0.00 · Credit ฿0.10"],
      ["3. 4110 · Test sales", "Debit ฿0.00 · Credit ฿0.20"],
    ]);
    await ui.click("je-confirm");
    expect(ui.post.mock.calls[0][0].lines).toEqual([
      { account_code: "1110", debit_satang: 30, credit_satang: 0 },
      { account_code: "4110", debit_satang: 0, credit_satang: 10 },
      { account_code: "4110", debit_satang: 0, credit_satang: 20 },
    ]);
    expect(ui.values()).toHaveLength(6);
  });

  it.each(["en", "th"])("separates incomplete rows, imbalance, locks and invalid dates in %s", async locale => {
    const ui = await mount(locale);
    const th = locale === "th";
    await ui.pair("15000");
    await ui.add();
    await ui.line(2, "1110", "0", "0");
    expect(ui.message()).toContain(th ? "บรรทัดที่ 3" : "Line 3");
    expect(ui.message()).not.toMatch(/≠|ต่าง|diff|ไม่สมดุล|UNBALANCED/);
    await ui.submit();
    expect(ui.find("je-confirm")).toBeNull();
    await ui.line(2, "1110", "0", "0.01");
    expect(ui.message()).toContain(th ? "ต่าง" : "difference");
    expect(ui.message()).toContain("฿0.01");
    await ui.submit();
    await ui.line(0, "1110", "15,000.01", "");
    for (const day of ["2026-11-30", "2025-11-01", "", "2026-02-29", "1999-12-31", "2100-01-01", "2026-2-01"]) {
      await change(ui.get("je-date-input"), day);
      expect(ui.message()).toContain(["2026-11-30", "2025-11-01"].includes(day)
        ? (th ? "ปิดแล้ว" : "locked") : (th ? "วันที่" : "date"));
      await ui.submit();
      expect(ui.find("je-confirm")).toBeNull();
    }
    expect(ui.post).not.toHaveBeenCalled();
  });

  it.each(["en", "th"])("reviews the exact localized payload and can cancel in %s", async locale => {
    const ui = await mount(locale);
    const th = locale === "th";
    const memo = th ? "บันทึกบัญชีรายวัน" : "Manual balanced journal entry";
    await ui.pair("1,200.01");
    await change(ui.get("je-date-input"), "2028-02-29");
    await change(ui.get("je-memo-input"), "  ");
    await ui.submit();
    const review = ui.get("je-review");
    expect(review.getAttribute("aria-labelledby")).toBeTruthy();
    expect(review.ownerDocument?.activeElement).toBe(review);
    for (const text of ["2028-02-29", memo, "1110", "4110", th ? "เงินสดทดสอบ" : "Test cash",
      th ? "ยอดขายทดสอบ" : "Test sales", th ? "เดบิต" : "Debit", th ? "เครดิต" : "Credit"]) {
      expect(review.textContent).toContain(text);
    }
    expect(review.textContent.match(/฿1,200\.01/g)).toHaveLength(4);
    const stale = props(ui.get("je-confirm")).onClick;
    await ui.click("je-cancel");
    expect(ui.find("je-confirm")).toBeNull();
    expect(ui.get("post-je-btn").ownerDocument?.activeElement).toBe(ui.get("post-je-btn"));
    await ui.submit();
    await act(async () => stale());
    expect(ui.post).not.toHaveBeenCalled();
    await ui.click("je-confirm");
    expect(ui.post).toHaveBeenCalledExactlyOnceWith({
      posting_date: "2028-02-29", memo, lines: [
        { account_code: "1110", debit_satang: 120001, credit_satang: 0 },
        { account_code: "4110", debit_satang: 0, credit_satang: 120001 },
      ],
    });
  });

  it("refuses malformed amounts, two positive sides, missing accounts, invalid memos and unsafe sums", async () => {
    const ui = await mount();
    await ui.pair("100");
    for (const amount of ["1,00", "1 00", "1e2", "100.000", "-100", "90,071,992,547,409.92"]) {
      await change(ui.fields()[1], amount);
      await ui.submit();
      expect(ui.message()).toContain("Line 1");
      expect(ui.find("je-confirm")).toBeNull();
    }
    await ui.line(0, "1110", "101", "1");
    await ui.submit();
    expect(ui.message()).toContain("Line 1");
    await ui.line(0, "missing", "100", "0");
    await ui.submit();
    expect(ui.message()).toContain("account");
    await ui.pair("90,071,992,547,409.91");
    for (const memo of ["a".repeat(201), "a\u0001b"]) {
      await change(ui.get("je-memo-input"), memo);
      await ui.submit();
      expect(ui.message()).toContain("memo");
      expect(ui.find("je-confirm")).toBeNull();
    }
    await change(ui.get("je-memo-input"), "ก".repeat(200));
    await ui.submit();
    expect(ui.get("je-review").textContent).toContain("฿90,071,992,547,409.91");
    await ui.add();
    await ui.add();
    await ui.line(2, "1110", "0.01", "");
    await ui.line(3, "4110", "", "0.01");
    await ui.submit();
    expect(ui.message()).toContain("limit");
    expect(ui.find("je-confirm")).toBeNull();
    expect(ui.post).not.toHaveBeenCalled();
  });

  it("invalidates old confirmations on edits, busy state, chart, period, scope and permission changes", async () => {
    const ui = await mount();
    await ui.pair();
    const staleAfter = async (action: () => Promise<unknown>) => {
      await ui.submit();
      const stale = props(ui.get("je-confirm")).onClick;
      await action();
      expect(ui.find("je-confirm")).toBeNull();
      await act(async () => stale());
      expect(ui.post).not.toHaveBeenCalled();
    };
    await staleAfter(() => change(ui.get("je-memo-input"), "revised"));
    await staleAfter(() => change(ui.get("je-date-input"), "2026-12-18"));
    await staleAfter(() => change(ui.fields()[1], "1.00"));
    await staleAfter(() => change(ui.fields()[0], "4110"));
    await change(ui.fields()[0], "1110");
    await staleAfter(ui.add);
    await ui.click(elements(ui.container).find(el => el.getAttribute("aria-label") === "Remove line 3")!);
    await staleAfter(() => ui.refresh({ isBusy: true }));
    await ui.submit();
    expect(ui.find("je-confirm")).toBeNull();
    await ui.refresh({ isBusy: false });
    await staleAfter(() => ui.refresh({ data: { ...data, coa: [{ ...data.coa[0], name_en: "New" }, data.coa[1]] } }));
    await staleAfter(() => ui.refresh({ data: { ...data, coa: [data.coa[1]] } }));
    expect(ui.values()[0]).not.toBe("4110");
    expect(ui.message()).toContain("account");
    await ui.submit();
    expect(ui.find("je-confirm")).toBeNull();
    await ui.refresh({ data });
    await ui.pair();
    await staleAfter(() => ui.refresh({ data: { ...data, periods: [{ period: "2026-12", status: "CLOSED" }] } }));
    await ui.refresh({ data });
    expect(ui.find("je-confirm")).toBeNull();
    await staleAfter(() => ui.refresh({ asOf: "2026-12-19" }));
    await ui.pair();
    await staleAfter(() => ui.refresh({ site: "B" }));
    expect(ui.values().every(v => v === "")).toBe(true);
    await ui.pair();
    await staleAfter(() => ui.refresh({ onPostJe: undefined }));
    expect(ui.find("post-je-btn")).toBeNull();
    await ui.refresh({ onPostJe: ui.post });
    expect(ui.find("je-confirm")).toBeNull();
    expect(ui.values().every(v => v === "")).toBe(true);
  });

  it("guards synchronous double confirmation, pending submits and late success in another scope", async () => {
    const ui = await mount();
    let finish!: () => void;
    ui.post.mockImplementationOnce(() => new Promise<void>(resolve => { finish = resolve; }));
    await ui.pair();
    await ui.submit();
    const confirm = props(ui.get("je-confirm")).onClick;
    await act(async () => { confirm(); confirm(); });
    expect(ui.get("post-je-btn").hasAttribute("disabled")).toBe(true);
    expect(ui.fields().every(el => el.hasAttribute("disabled"))).toBe(true);
    await ui.submit();
    expect(ui.find("je-confirm")).toBeNull();
    await ui.refresh({ site: "B" });
    await ui.pair("2");
    await change(ui.get("je-memo-input"), "new draft");
    await act(async () => finish());
    await settle();
    expect(ui.values()).toEqual(["1110", "2", "0", "4110", "0", "2"]);
    expect(props(ui.get("je-memo-input")).value).toBe("new draft");
    expect(ui.post).toHaveBeenCalledTimes(1);
  });

  it("does not erase a newer edit delivered while the previous reply is pending", async () => {
    const ui = await mount();
    let finish!: () => void;
    ui.post.mockImplementationOnce(() => new Promise<void>(resolve => { finish = resolve; }));
    await ui.pair();
    await ui.submit();
    await ui.click("je-confirm");
    // Simulate queued events even though the controls are now disabled.
    await ui.pair("2.20");
    await act(async () => finish());
    expect(ui.values()).toEqual(["1110", "2.20", "0", "4110", "0", "2.20"]);
    expect(ui.find("je-confirm")).toBeNull();
    expect(ui.post).toHaveBeenCalledTimes(1);
  });

  it.each(["en", "th"])("keeps the draft and requires fresh review after refusal or uncertain failure in %s", async locale => {
    const ui = await mount(locale);
    const th = locale === "th";
    await ui.pair();
    await change(ui.get("je-memo-input"), "retain me");
    for (const [error, text] of [
      [new ErpAuthError("secret"), th ? "สิทธิ์" : "permission"],
      [new Error("secret (HTTP 422)"), th ? "ปฏิเสธ" : "rejected"],
      [new Error("secret (HTTP 507)"), th ? "ปฏิเสธ" : "rejected"],
      [new Error("secret (HTTP 500)"), th ? "ตรวจสอบประวัติ" : "Check the journal"],
      [new TypeError("secret"), th ? "ตรวจสอบประวัติ" : "Check the journal"],
    ] as const) {
      ui.post.mockRejectedValueOnce(error);
      await ui.submit();
      await ui.click("je-confirm");
      const alert = elements(ui.container).find(el => el.getAttribute("role") === "alert")!;
      expect(alert.textContent).toContain(text);
      expect(ui.container.textContent).not.toContain("secret");
      expect(ui.find("je-confirm")).toBeNull();
      expect(props(ui.get("je-memo-input")).value).toBe("retain me");
      expect(ui.values()).toEqual(["1110", "1", "0", "4110", "0", "1"]);
    }
    expect(ui.post).toHaveBeenCalledTimes(5);
    await ui.submit();
    expect(ui.post).toHaveBeenCalledTimes(5);
    await ui.click("je-confirm");
    expect(ui.post).toHaveBeenCalledTimes(6);
    expect(ui.values().every(v => v === "")).toBe(true);
  });
});

describe("manual journal through the ERP route and posting adapter", () => {
  it.each(["en", "th"])("shows safe, focused HTTP and offline feedback without retrying in %s", async locale => {
    const ui = await mount(locale, "route");
    const unauthorized = vi.fn();
    ui.win.addEventListener(UNAUTHORIZED_EVENT, unauthorized);
    const th = locale === "th";
    const rejected = th ? "ปฏิเสธ" : "rejected";
    const auth = th ? "สิทธิ์" : "permission";
    const unknown = th ? "ตรวจสอบประวัติสมุดรายวันก่อนส่งอีกครั้ง" : "Check the journal before retrying";
    await ui.pair("1.01");
    await change(ui.get("je-memo-input"), "  Keep this  ");
    const cases = [
      [400, rejected], [404, rejected], [409, rejected], [422, rejected], [507, rejected],
      ["receivable_write_off", th ? "คนที่สองอนุมัติ" : "second person must approve"],
      [401, auth], [403, auth], [500, unknown], ["offline", unknown],
    ] as const;
    for (const [i, [status, message]] of cases.entries()) {
      if (status === "offline") ui.fetcher.mockRejectedValueOnce(new TypeError("private detail"));
      else if (typeof status === "string") ui.fetcher.mockResolvedValueOnce(json({ error: status, detail: "private detail" }, 422));
      else ui.fetcher.mockResolvedValueOnce(json({ detail: "private detail" }, status));
      await ui.submit();
      expect(ui.fetcher).toHaveBeenCalledTimes(i + 1); // Initial overview and only earlier confirmations.
      ui.get("je-confirm").focus();
      await ui.click("je-confirm");
      const alert = elements(ui.form()).find(el => el.getAttribute("role") === "alert")!;
      expect(alert.textContent).toContain(message);
      expect(alert.getAttribute("tabindex")).toBe("-1");
      expect(ui.container.textContent).not.toContain("private detail");
      expect(ui.find("je-confirm")).toBeNull();
      expect(ui.values()).toEqual(["1110", "1.01", "0", "4110", "0", "1.01"]);
      expect(props(ui.get("je-memo-input")).value).toBe("  Keep this  ");
      expect(ui.fetcher).toHaveBeenCalledTimes(i + 2);
      expect(ui.fetcher).toHaveBeenLastCalledWith(postUrl, expect.objectContaining({ method: "POST" }));
      expect.soft(ui.win.document.activeElement === alert, String(status)).toBe(true);
    }
    expect(unauthorized).toHaveBeenCalledTimes(1);
    await change(ui.get("je-memo-input"), "edited");
    await ui.submit();
    expect(ui.get("je-review").getAttribute("aria-describedby")).toBe("je-failure");
    expect(ui.form().textContent).toContain(unknown);
    expect(ui.fetcher).toHaveBeenCalledTimes(cases.length + 1);
  });

  it("blocks a new site's review until the old post and invalidated overview settle", async () => {
    const ui = await mount("en", "route");
    let posted!: (response: Response) => void;
    let refreshed!: (response: Response) => void;
    ui.fetcher.mockImplementationOnce(() => new Promise(resolve => { posted = resolve; }))
      .mockImplementationOnce(() => new Promise(resolve => { refreshed = resolve; }));
    const invalidate = vi.spyOn(ui.client, "invalidateQueries");
    await ui.pair("1,200.01");
    await change(ui.get("je-memo-input"), "  Site A  ");
    await ui.submit();
    expect(ui.fetcher).toHaveBeenCalledTimes(1);
    const confirm = props(ui.get("je-confirm")).onClick;
    await act(async () => { confirm(); confirm(); });
    await settle();
    expect(ui.fetcher).toHaveBeenCalledTimes(2);
    expect(ui.fetcher).toHaveBeenLastCalledWith(postUrl, expect.objectContaining({ method: "POST" }));
    expect(JSON.parse(String(ui.fetcher.mock.calls[1][1]?.body))).toEqual({
      date, memo: "Site A", lines: [
        { account: "1110", debit_satang: 120001, credit_satang: 0 },
        { account: "4110", debit_satang: 0, credit_satang: 120001 },
      ],
    });
    expect(invalidate).not.toHaveBeenCalled();
    await ui.refresh({ site: "B" });
    expect(ui.values().every(v => v === "")).toBe(true);
    expect(props(ui.get("je-memo-input")).value).toBe("");
    await ui.pair("2");
    await change(ui.get("je-memo-input"), "Site B");
    ui.get("je-memo-input").focus();
    expect(ui.get("post-je-btn").hasAttribute("disabled")).toBe(true);
    await ui.submit();
    expect(ui.find("je-review")).toBeNull();
    await act(async () => posted(json({ id: "TEST-JE-A" })));
    await settle();
    expect(ui.container.textContent.match(/Posted TEST-JE-A/g)).toHaveLength(1);
    expect(invalidate).toHaveBeenCalledExactlyOnceWith({ queryKey: ["erp-suite", "overview"] });
    expect(ui.fetcher).toHaveBeenLastCalledWith(overviewUrl, expect.objectContaining({ method: "GET" }));
    expect(ui.get("post-je-btn").hasAttribute("disabled")).toBe(true);
    await ui.submit();
    expect(ui.find("je-review")).toBeNull();
    await act(async () => refreshed(overview()));
    await settle();
    expect(ui.win.document.activeElement === ui.get("je-memo-input")).toBe(true);
    expect(ui.values()).toEqual(["1110", "2", "0", "4110", "0", "2"]);
    expect(ui.get("post-je-btn").hasAttribute("disabled")).toBe(false);
    await ui.submit();
    expect(ui.get("je-review").textContent).toContain("Site B");
    expect(ui.fetcher).toHaveBeenCalledTimes(3);
  });
});
