import { act, useState } from "react";
import { describe, expect, it, vi } from "vitest";
import { AuthContext } from "../components/AuthGate";
import { FixedAssetForms } from "../components/erp-suite/ErpWriteForms";
import type { ErpOverviewData } from "../lib/erpSuiteApi";
import * as calendar from "../lib/invoiceStatus";
import { ErpSuitePage } from "../routes/erp-suite";
import { byTestId, fire, settle, type FakeElement } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

vi.mock("@tanstack/react-router", () => ({ useSearch: () => ({ tab: "accounting" }) }));

const register = "register-fixed-asset";
const depreciate = "post-asset-depreciation";
const base = "/api/v2/erp/accounting/";
const fields = { code: "QA/17-A", name: "เครื่องทดสอบ", account: "1210", date: "2026-12-17", cost: "60", salvage: "0", life: "12" };
const acquisition = {
  code: fields.code, name: fields.name, account: fields.account, acquired_on: fields.date,
  cost_satang: 6000, salvage_satang: 0, useful_life_months: 12,
};
const posting = { asset_code: "OLD.1", period: "2026-11" };
const receipt = { ...posting, entry_ref: "JE-TEST", amount_satang: 321 };
const asset = {
  asset_code: posting.asset_code, name_en: "Synthetic asset", name_th: "เครื่องเดิม", department: "1210",
  cost_satang: 12000, salvage_satang: 0, useful_life_months: 12, monthly_depreciation_satang: 1000,
  accumulated_depreciation_satang: 2000, nbv_satang: 10000,
};
const data: ErpOverviewData["accounting"] = {
  coa: ["1210", "1220", "1230", "1211"].map(code => ({
    code, account_type: "ASSET", name_en: "Test equipment", name_th: "อุปกรณ์ทดสอบ", balance_satang: 0,
  })),
  fixed_assets: [asset, { ...asset, asset_code: "OLD.2" }],
  periods: [{ status: "CLOSED", period: "2026-09" }], bank_lines: [], journal_entries: [],
};
const permissions = ["finance:access", "finance:create"];
type State = {
  data: typeof data; site: string; user: string; permissions: string[]; asOf: string;
  busy?: boolean; away?: boolean; session?: string; org?: string; secondEditor?: boolean;
};

// The fake DOM does not dispatch native events or synchronize selected options.
function props(el: FakeElement) {
  const key = Object.keys(el).find(k => k.startsWith("__reactProps$"))!;
  type Props = { name?: string; value?: string; onChange?: () => void; onClick: () => void };
  return (el as unknown as Record<string, Props>)[key];
}
const bangkokToday = calendar.bangkokToday;

async function mount(locale = "en", initial: Partial<State> = {}, route = false) {
  const today = vi.spyOn(calendar, "bangkokToday").mockReturnValue(bangkokToday(new Date("2026-12-31T16:59:59Z")));
  let update: (patch: Partial<State>) => void;
  function Panel() {
    const [s, set] = useState<State>({ data, site: "A", user: "test", permissions, asOf: "2026-12-02", ...initial });
    update = patch => set(old => ({ ...old, ...patch }));
    const forms = <FixedAssetForms data={s.data} asOf={s.asOf} isBusy={s.busy} />;
    return <AuthContext.Provider value={{
      ready: true, status: "authenticated", signOut: async () => {}, clearLanding() {}, landing: false,
      session: { authenticated: true, permissions: s.permissions, user_id: s.user, operating_site: s.site, session_id: s.session, org_id: s.org },
    }}>
      {!s.away && (route ? <ErpSuitePage /> : forms)}
      {s.secondEditor && <div data-testid="second-editor">{forms}</div>}
    </AuthContext.Provider>;
  }
  vi.stubGlobal("FormData", class {
    constructor(private form: FakeElement) {}
    get(name: string) { return (elements(this.form).find(el => props(el).name === name) as unknown as HTMLInputElement)?.value; }
  });
  const respond = vi.fn(async (url: string) => {
    if (route && url === "/api/v2/erp/overview") {
      return json({ accounting: {
        chart_of_accounts: [{ code: "1210", type: "asset" }], lock_date: "2026-09-30",
        fixed_assets: [{ ...acquisition, code: posting.asset_code }],
      } });
    }
    return json(url === base + "fixed-assets" ? acquisition : receipt);
  });
  const page = await mountAiPage(<Panel />, respond, () => window.localStorage.setItem("obserp:locale", locale));
  const invalidate = vi.spyOn(page.client, "invalidateQueries");
  const field = (name: string, root = page.container) => elements(root).find(el => props(el).name === name)!;
  const fill = async (patch: Record<string, string>, root = page.container) => {
    for (const [name, value] of Object.entries(patch)) {
      const el = field(name, root);
      Object.assign(el, { value });
      if (props(el).onChange) await fire(el, "onChange", { target: el });
    }
  };
  const submit = (id = register) => fire(page.get(id), "onSubmit", { preventDefault() {}, currentTarget: page.get(id) });
  const prepare = async (id = register) => {
    await fill(id === register ? fields : { asset: posting.asset_code, period: posting.period });
    await submit(id);
  };
  const value = (name: string) => props(field(name)).value;
  const button = (id = register) => elements(page.get(id)).find(el => el.getAttribute("type") === "submit")!;
  const deferReply = () => {
    let finish!: (response: Response) => void;
    respond.mockImplementationOnce(() => new Promise(resolve => { finish = resolve; }));
    return async (response: Response) => {
      await act(async () => finish(response));
      await settle();
    };
  };
  return { ...page, today, respond, invalidate, field, fill, submit, prepare, value, button, deferReply,
    refresh: (patch: Partial<State>) => act(async () => update(patch)) };
}

describe("fixed asset posting", () => {
  it.each(["cost", "salvage"])("rejects leading zero groups in %s before review", async name => {
    const ui = await mount();
    await ui.fill({ ...fields, cost: "2,000" });
    for (const bad of ["0,060", "00,060", "000,060.01", "01,000.00"]) {
      await ui.fill({ [name]: bad });
      await ui.submit();
      expect.soft(ui.field(name).getAttribute("aria-invalid"), bad).toBe("true");
      expect.soft(!!ui.find(register + "-review"), bad).toBe(false);
    }
    expect(ui.fetcher).not.toHaveBeenCalled();
  });

  it.each(["en", "th"])("shows the entire cost on both sides with nonzero salvage and sends only the reviewed fields in %s", async locale => {
    const ui = await mount(locale);
    const expected = { ...acquisition, cost_satang: 123456, salvage_satang: 5 };
    ui.respond.mockResolvedValueOnce(json(expected));
    await ui.fill({ ...fields, cost: "1,234.56", salvage: "00.05" });
    await ui.submit();
    const lines = elements(ui.get(register + "-review")).filter(el => el.nodeName === "P").map(el => el.textContent);
    expect(lines).toContainEqual(expect.stringMatching(/^(Debit|เดบิต) 1210 .*฿1,234\.56$/));
    expect(lines).toContainEqual(expect.stringMatching(/^(Credit|เครดิต) 2110 .*฿1,234\.56$/));
    expect(lines).toContainEqual(expect.stringMatching(/^(Salvage|มูลค่าซาก) ฿0\.05 /));
    expect(ui.fetcher).not.toHaveBeenCalled();
    await ui.click(register + "-confirm");
    expect(ui.fetcher).toHaveBeenCalledTimes(1);
    expect(ui.fetcher).toHaveBeenCalledWith(base + "fixed-assets", expect.objectContaining({ method: "POST" }));
    expect(JSON.parse(String(ui.fetcher.mock.calls[0][1]?.body))).toEqual(expected);
    expect(ui.value("code")).toBe("");
  });

  it.each([register, depreciate])("updates an already mounted pending status for %s", async id => {
    const ui = await mount();
    const finish = ui.deferReply();
    await ui.prepare(id);
    const status = () => elements(ui.get(id)).find(el => el.getAttribute("role") === "status");
    const before = status();
    expect(before?.textContent).toBe("");
    await ui.click(id + "-confirm");
    expect(status() === before).toBe(true);
    expect(before?.textContent).toContain("Posting");
    await finish(json(id === register ? acquisition : receipt));
    expect(before?.textContent).toBe("");
  });

  it("consumes one same-tick confirmation across editors without erasing the other draft", async () => {
    const ui = await mount("en", { secondEditor: true });
    const second = ui.get("second-editor");
    const finish = ui.deferReply();
    await ui.prepare();
    await ui.fill({ ...fields, code: "LATER" }, second);
    await fire(byTestId(second, register)!, "onSubmit", { preventDefault() {} });
    const firstConfirm = props(ui.get(register + "-confirm")).onClick;
    const secondConfirm = props(byTestId(second, register + "-confirm")!).onClick;
    await act(async () => { firstConfirm(); secondConfirm(); });
    await settle();
    expect(ui.fetcher).toHaveBeenCalledTimes(1);
    expect(JSON.parse(String(ui.fetcher.mock.calls[0][1]?.body))).toEqual(acquisition);
    await finish(json(acquisition));
    expect(ui.value("code")).toBe("");
    expect(props(ui.field("code", second)).value).toBe("LATER");
    expect(byTestId(second, register + "-review")).toBeNull();
    expect(ui.fetcher).toHaveBeenCalledTimes(1);
  });

  it.each([register, depreciate])("blocks duplicate %s across ERP page unmount and shows the matching result on return", async id => {
    const ui = await mount("en", {}, true);
    const finish = ui.deferReply();
    await ui.prepare(id);
    const first = ui.get(id);
    const confirm = props(ui.get(id + "-confirm")).onClick;
    await act(async () => { confirm(); confirm(); });
    await ui.refresh({ away: true });
    expect(ui.find(id)).toBeNull();
    await ui.refresh({ away: false });
    expect(ui.get(id) !== first).toBe(true);
    expect(ui.value(id === register ? "code" : "asset")).toBe("");
    expect.soft(ui.get(id).textContent).toContain("Posting");
    await ui.prepare(id);
    if (ui.find(id + "-confirm")) await ui.click(id + "-confirm");
    await act(async () => confirm());
    const posts = () => ui.fetcher.mock.calls.filter(([, init]) => init?.method === "POST");
    expect.soft(posts()).toHaveLength(1);
    expect.soft(ui.find(id + "-review") === null).toBe(true);
    await finish(json(id === register ? acquisition : receipt));
    expect(ui.get(id).textContent).toContain(id === register ? "Saved " + fields.code : "Saved " + receipt.entry_ref);
    expect(ui.get(id).textContent).not.toContain("Posting");
    expect(ui.invalidate).toHaveBeenCalledTimes(1);
    expect(ui.invalidate).toHaveBeenCalledWith({ queryKey: ["erp-suite", "overview"] });
    expect(posts()).toHaveLength(1);
    expect(JSON.parse(String(posts()[0][1]?.body))).toEqual(id === register ? acquisition : posting);
  });

  it.each([register, depreciate])("retains localized refusal and uncertain guidance across %s remounts without retry or draft storage", async id => {
    const ui = await mount("th");
    const original = [...ui.memory];
    for (const uncertain of [false, true]) {
      const finish = ui.deferReply();
      await ui.prepare(id);
      await ui.click(id + "-confirm");
      await ui.refresh({ away: true });
      if (!uncertain) await ui.refresh({ away: false });
      await finish(uncertain ? json({ error: "private" }) : json({ error: "invalid", message: "private" }, 400));
      if (uncertain) await ui.refresh({ away: false });
      expect(ui.get(id).textContent).toContain(uncertain ? "ตรวจสอบทะเบียนสินทรัพย์และสมุดรายวัน" : "ปฏิเสธ");
      expect(ui.container.textContent).not.toMatch(/private|HTTP|invalid/);
      expect(ui.value(id === register ? "code" : "asset")).toBe("");
      expect(ui.fetcher).toHaveBeenCalledTimes(uncertain ? 2 : 1);
      expect(ui.invalidate).not.toHaveBeenCalled();
      expect([...ui.memory]).toEqual(original);
      const states = ui.client.getMutationCache().getAll().map(m => m.state);
      expect(JSON.stringify(states)).not.toMatch(/private|เครื่องทดสอบ|cost_satang|asset_code/);
    }
  });

  it.each([{ session: "new" }, { org: "new" }, { user: "new" }, { site: "new" }])(
    "isolates pending and settled depreciation from a new authority %o", async change => {
      const ui = await mount();
      const finish = ui.deferReply();
      await ui.prepare(depreciate);
      await ui.click(depreciate + "-confirm");
      await ui.refresh({ permissions: ["finance:access"] });
      expect(ui.find(depreciate)).toBeNull();
      await ui.refresh({ ...change, permissions });
      expect(ui.get(depreciate).textContent).not.toContain("Posting");
      await ui.fill({ asset: "OLD.2", period: "2026-10" });
      await finish(json(receipt));
      expect(ui.value("asset")).toBe("OLD.2");
      expect(ui.value("period")).toBe("2026-10");
      expect(ui.get(depreciate).textContent).not.toContain(receipt.entry_ref);
      expect(ui.fetcher).toHaveBeenCalledTimes(1);
    });

  it("refreshes the route overview after a confirmed acquisition when as_of is absent", async () => {
    const ui = await mount("en", {}, true);
    expect(ui.field("date").getAttribute("max")).toBe("2026-12-31");
    expect(ui.value("date")).toBe("");
    await ui.prepare();
    expect(ui.fetcher).toHaveBeenCalledTimes(1);
    await ui.click(register + "-confirm");
    expect(ui.fetcher.mock.calls.map(([url, init]) => [url, init?.method])).toEqual([
      ["/api/v2/erp/overview", "GET"], [base + "fixed-assets", "POST"], ["/api/v2/erp/overview", "GET"],
    ]);
    expect(ui.value("code")).toBe("");
  });

  it.each([["missing reference", { ...receipt, entry_ref: "" }], ["unsafe result", { ...receipt, amount_satang: 0 }],
    ["conflicting error", { ...receipt, error: "private" }]] as const)("requires a reliable receipt for depreciation (%s)", async (_, body) => {
    const ui = await mount();
    ui.respond.mockResolvedValueOnce(json(body));
    await ui.prepare(depreciate);
    await ui.click(depreciate + "-confirm");
    expect(ui.get(depreciate).textContent).toContain("unknown");
    expect(ui.value("period")).toBe(posting.period);
    expect(ui.invalidate).not.toHaveBeenCalled();
  });

  it("keeps the raw server error out of the form when the business calendar disagrees", async () => {
    const ui = await mount();
    ui.respond.mockResolvedValueOnce(json({ error: "depreciation_period_open" }, 422));
    await ui.prepare(depreciate);
    expect(ui.fetcher).not.toHaveBeenCalled();
    ui.get(depreciate + "-confirm").focus();
    await ui.click(depreciate + "-confirm");
    expect(ui.fetcher).toHaveBeenCalledTimes(1);
    expect(ui.container.textContent).not.toMatch(/depreciation_period_open|HTTP 422/);
    expect(ui.get(depreciate).textContent).toMatch(/month.*ended/i);
    expect(ui.win.document.activeElement?.getAttribute("role")).toBe("alert");
  });

  it.each(["en", "th"])("reviews full debit and payables, cancels and confirms exactly once in %s", async locale => {
    const ui = await mount(locale);
    await ui.fill({ asset: posting.asset_code, period: posting.period });
    await ui.prepare();
    expect(ui.fetcher).not.toHaveBeenCalled();
    const panel = ui.get(register + "-review");
    expect(ui.win.document.activeElement === panel).toBe(true);
    for (const part of [fields.code, fields.name, fields.date, "1210", "2110", "฿0.00", "12",
      ...(locale === "th" ? ["เดบิต", "เครดิต", "เจ้าหนี้"] : ["Debit", "Credit", "payables"])]) expect(panel.textContent).toContain(part);
    expect(panel.textContent.match(/฿60\.00/g)?.length).toBeGreaterThanOrEqual(2);
    const stale = props(ui.get(register + "-confirm")).onClick;
    await ui.click(register + "-cancel");
    expect(ui.win.document.activeElement === ui.button()).toBe(true);
    expect(ui.value("code")).toBe(fields.code);
    await ui.submit();
    await act(async () => { stale(); });
    expect(ui.fetcher).not.toHaveBeenCalled();
    await ui.fill({ cost: "60.01" });
    expect(ui.find(register + "-review")).toBeNull();
    await ui.fill({ cost: "60" });
    await ui.submit();
    await ui.submit();
    expect(ui.fetcher).not.toHaveBeenCalled();
    ui.get(register + "-confirm").focus();
    const confirm = props(ui.get(register + "-confirm")).onClick;
    await act(async () => { confirm(); confirm(); });
    await settle();
    expect(ui.fetcher).toHaveBeenCalledTimes(1);
    expect(ui.fetcher).toHaveBeenCalledWith(base + "fixed-assets", expect.objectContaining({ method: "POST" }));
    expect(JSON.parse(String(ui.fetcher.mock.calls[0][1]?.body))).toEqual(acquisition);
    expect(ui.invalidate).toHaveBeenCalledWith({ queryKey: ["erp-suite", "overview"] });
    expect(ui.win.document.activeElement === ui.field("code")).toBe(true);
    for (const name of ["code", "name", "account", "cost"]) expect(ui.value(name)).toBe("");
    expect(ui.value("asset")).toBe(posting.asset_code);
    expect(ui.value("period")).toBe(posting.period);
    await ui.submit();
    expect(ui.fetcher).toHaveBeenCalledTimes(1);
  });

  it.each(["en", "th"])("reviews asset and period without guessing the charge, then resets only depreciation in %s", async locale => {
    const ui = await mount(locale);
    await ui.fill(fields);
    await ui.prepare(depreciate);
    expect(ui.fetcher).not.toHaveBeenCalled();
    const text = ui.get(depreciate + "-review").textContent;
    expect(text).toContain(locale === "th" ? asset.name_th : asset.name_en);
    expect(text).toContain(posting.asset_code);
    expect(text).toContain(posting.period);
    expect(text).not.toContain("฿");
    await ui.click(depreciate + "-cancel");
    await ui.submit(depreciate);
    expect(ui.fetcher).not.toHaveBeenCalled();
    await ui.click(depreciate + "-confirm");
    expect(ui.fetcher).toHaveBeenCalledTimes(1);
    expect(ui.fetcher).toHaveBeenCalledWith(base + "depreciation", expect.objectContaining({ method: "POST" }));
    expect(JSON.parse(String(ui.fetcher.mock.calls[0][1]?.body))).toEqual(posting);
    expect(ui.container.textContent).toContain("JE-TEST");
    expect(ui.value("asset")).toBe("");
    expect(ui.value("period")).toBe("");
    expect(ui.value("name")).toBe(fields.name);
    expect(ui.invalidate).toHaveBeenCalledTimes(1);
  });

  it("requires labelled valid fields and rejects malformed, unsafe and locked inputs", async () => {
    const ui = await mount();
    expect(ui.button().hasAttribute("disabled")).toBe(true);
    await ui.submit();
    await ui.fill(fields);
    for (const [name, bad] of Object.entries({
      code: ["", ".X", "A B", "ก", "A".repeat(41)], name: [" ", "a\u0001b", "ก".repeat(121)],
      date: ["", "1999-12-31", "2026-02-29", "2026-09-30", "2026-08-01", "2027-01-01"],
      account: ["", "1211", "1110"], cost: ["", "0", "-1", "1.001", "1,2", "1 2", "1e2", "90,071,992,547,409.92"],
      salvage: ["", "-1", "60", "61", "0.001", "0,1"], life: ["", "0", "601", "1.2", "1e2"],
    })) {
      expect(ui.field(name).parentNode?.nodeName).toBe("LABEL");
      for (const value of bad) {
        await ui.fill({ [name]: value });
        await ui.submit();
        expect(ui.button().hasAttribute("disabled"), name + value).toBe(true);
        expect(ui.find(register + "-review")).toBeNull();
        const problem = elements(ui.get(register)).find(el => el.getAttribute("id") === register + "-check")!;
        expect(problem.textContent).toMatch(new RegExp(name === "date" ? "date|locked" : name, "i"));
        expect(ui.field(name).getAttribute("aria-describedby")).toBe(register + "-check");
        expect(ui.field(name).getAttribute("aria-invalid")).toBe("true");
      }
      await ui.fill({ [name]: fields[name as keyof typeof fields] });
    }
    expect(ui.fetcher).not.toHaveBeenCalled();
  });

  it.each([["0.01", "0", "1", 1], ["90,071,992,547,409.91", "90,071,992,547,409.90", "600", Number.MAX_SAFE_INTEGER]] as const)(
    "keeps exact amounts at %s", async (cost, salvage, life, amount) => {
      const ui = await mount();
      const code = "A".repeat(40);
      const name = "ก".repeat(120);
      ui.respond.mockResolvedValueOnce(json({ ...acquisition, code, name, cost_satang: amount, salvage_satang: amount - 1, useful_life_months: Number(life) }));
      await ui.fill({ ...fields, code, name, cost, salvage, life });
      await ui.submit();
      expect(ui.get(register + "-review").textContent).toContain("฿" + cost);
      await ui.click(register + "-confirm");
      expect(JSON.parse(String(ui.fetcher.mock.calls[0][1]?.body))).toMatchObject({ cost_satang: amount, salvage_satang: amount - 1 });
      expect(ui.value("code")).toBe("");
    });

  it("distinguishes month end in Bangkok from locks, stale dates and the adapter fallback", async () => {
    const ui = await mount("en", { asOf: "2027-03-01" });
    await ui.fill({ asset: posting.asset_code });
    for (const period of ["", "2026-13", "2026-9", "1999-12", "2026-09", "2026-08", "2027-01", "2026-12"]) {
      await ui.fill({ period });
      await ui.submit(depreciate);
      expect(ui.button(depreciate).hasAttribute("disabled"), period).toBe(true);
      if (period === "2026-08") expect(ui.get(depreciate).textContent).toContain("locked");
    }
    expect(ui.get(depreciate).textContent).toMatch(/month.*ended/i);
    ui.today.mockReturnValue(bangkokToday(new Date("2026-12-31T17:00:00Z")));
    await ui.refresh({ asOf: "2026-12-02" });
    await ui.submit(depreciate);
    expect(ui.get(depreciate + "-review").textContent).toContain("2026-12");
    expect(ui.fetcher).not.toHaveBeenCalled();
  });

  it.each(["en", "th"])("explains unavailable lists and never substitutes a selection in %s", async locale => {
    const empty = { ...data, coa: data.coa.slice(3), fixed_assets: [{ ...asset, asset_code: " " }] };
    const ui = await mount(locale, { data: empty });
    expect(ui.get(register).textContent).toContain(locale === "th" ? "ไม่มีบัญชี" : "No asset accounts");
    expect(ui.get(depreciate).textContent).toContain(locale === "th" ? "ไม่มีสินทรัพย์" : "No assets");
    await ui.refresh({ data });
    for (const name of ["account", "asset"]) expect(ui.value(name)).toBe("");
    await ui.prepare();
    await ui.prepare(depreciate);
    const stale = [register, depreciate].map(id => props(ui.get(id + "-confirm")).onClick);
    await ui.refresh({ data: { ...data, coa: data.coa.slice(1), fixed_assets: data.fixed_assets.slice(1) } });
    await ui.refresh({ data });
    for (const name of ["account", "asset"]) expect(ui.value(name)).toBe("");
    for (const id of [register, depreciate]) {
      expect(ui.find(id + "-review")).toBeNull();
      await ui.submit(id);
    }
    await act(async () => stale.forEach(fn => fn()));
    expect(ui.value("cost")).toBe("60");
    expect(ui.fetcher).not.toHaveBeenCalled();
  });

  it.each(["en", "th"])("protects drafts and gives safe recovery for refusals and uncertain outcomes in %s", async locale => {
    const ui = await mount(locale);
    for (const [id, status, error, en, th] of [
      [register, 409, "duplicate_asset", "already", "ซ้ำ"], [register, 422, "period_closed", "locked", "ล็อก"],
      [depreciate, 422, "depreciation_period_open", "month", "สิ้นเดือน"],
      [depreciate, 422, "nothing_to_depreciate", "no unposted", "ไม่มีค่าเสื่อม"],
      [register, 403, "forbidden", "permission", "สิทธิ์"], [register, 400, "invalid_asset", "rejected", "ปฏิเสธ"],
      [depreciate, 500, "internal_error", "unknown", "ยืนยันผลไม่ได้"],
      [depreciate, 200, "wrong_receipt", "unknown", "ยืนยันผลไม่ได้"],
      [register, 200, "wrong_asset", "unknown", "ยืนยันผลไม่ได้"],
    ] as const) {
      const body = status !== 200 ? { error, message: "private detail" }
        : id === register ? { ...acquisition, cost_satang: 1 } : { ...receipt, period: "2026-10" };
      ui.respond.mockResolvedValueOnce(json(body, status));
      await ui.prepare(id);
      await ui.click(id + "-confirm");
      const alert = elements(ui.get(id)).find(el => el.getAttribute("role") === "alert")!;
      expect(alert.textContent.toLowerCase()).toContain(locale === "th" ? th : en);
      expect(ui.container.textContent).not.toMatch(/HTTP|private detail|close the period|ปิดงวด/);
      expect(ui.container.textContent).not.toContain(error);
      expect(ui.value(id === register ? "code" : "asset")).toBe(id === register ? fields.code : posting.asset_code);
    }
    ui.respond.mockRejectedValueOnce(new Error("private detail"));
    await ui.submit();
    await ui.click(register + "-confirm");
    await ui.submit();
    expect(ui.container.textContent).toContain(locale === "th" ? "ยืนยันผลไม่ได้" : "unknown");
    expect(ui.fetcher).toHaveBeenCalledTimes(10);
    await ui.click(register + "-confirm");
    expect(ui.fetcher).toHaveBeenCalledTimes(11);
    expect(ui.value("code")).toBe("");
    expect(ui.invalidate).toHaveBeenCalledTimes(1);
  });

  it("drops reviews and drafts on access or user change, including stale callbacks", async () => {
    const ui = await mount();
    await ui.prepare();
    const stale = props(ui.get(register + "-confirm")).onClick;
    await ui.refresh({ permissions: ["finance:edit", "finance:access"] });
    expect(ui.find(register)).toBeNull();
    expect(ui.find(depreciate)).toBeNull();
    await ui.refresh({ permissions });
    expect(ui.value("name")).toBe("");
    await ui.prepare(depreciate);
    await ui.refresh({ user: "another" });
    expect(ui.value("asset")).toBe("");
    await act(async () => { stale(); });
    expect(ui.fetcher).not.toHaveBeenCalled();
  });

  it("blocks pending repeats and isolates late responses from a new site and focus", async () => {
    const ui = await mount();
    const finish = ui.deferReply();
    await ui.prepare();
    ui.get(register + "-confirm").focus();
    await ui.click(register + "-confirm");
    await ui.submit();
    expect(ui.button().hasAttribute("disabled")).toBe(true);
    expect(ui.find(register + "-review")).toBeNull();
    await ui.refresh({ site: "B" });
    await ui.fill({ code: "OTHER" });
    ui.field("name").focus();
    await finish(json(acquisition));
    expect(ui.win.document.activeElement === ui.field("name")).toBe(true);
    expect(ui.value("code")).toBe("OTHER");
    expect(ui.container.textContent).not.toContain(fields.code);
    expect(ui.fetcher).toHaveBeenCalledTimes(1);
  });

  it("withdraws reviews during another posting and on refresh without losing entered data", async () => {
    const ui = await mount();
    await ui.prepare();
    await ui.prepare(depreciate);
    const stale = props(ui.get(depreciate + "-confirm")).onClick;
    await ui.refresh({ busy: true });
    for (const id of [register, depreciate]) {
      expect(ui.find(id + "-review")).toBeNull();
      expect(ui.button(id).hasAttribute("disabled")).toBe(true);
      expect(ui.get(id).textContent).not.toContain("Ready for review");
    }
    await ui.refresh({ busy: false });
    await act(async () => { stale(); });
    await ui.submit();
    await ui.submit(depreciate);
    await ui.refresh({ data: { ...data, periods: [{ status: "CLOSED", period: "2026-12" }] } });
    for (const id of [register, depreciate]) {
      expect(ui.find(id + "-review")).toBeNull();
      expect(ui.get(id).textContent).toContain("locked");
    }
    expect(ui.value("account")).toBe("1210");
    expect(ui.value("period")).toBe(posting.period);
    expect(ui.fetcher).not.toHaveBeenCalled();
  });

  it("holds the pending draft and leaves focus in the other form when the receipt arrives", async () => {
    const ui = await mount();
    const finish = ui.deferReply();
    await ui.prepare(depreciate);
    ui.get(depreciate + "-confirm").focus();
    await ui.click(depreciate + "-confirm");
    expect(ui.win.document.activeElement?.textContent).toContain("Posting");
    await ui.fill({ period: "2026-10", name: "New draft" });
    expect(ui.value("period")).toBe(posting.period);
    ui.field("name").focus();
    await finish(json(receipt));
    expect(ui.win.document.activeElement === ui.field("name")).toBe(true);
    expect(ui.value("name")).toBe("New draft");
    expect(ui.value("period")).toBe("");
    expect(ui.fetcher).toHaveBeenCalledTimes(1);
  });
});
