import { useState } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { AuthContext, useAuthSession } from "../components/AuthGate";
import WithholdingPage from "../routes/withholding";
import { fire, settle, type FakeElement, type FakeNode } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

const endpoint = "/api/v2/erp/tax/withholding?period=";
const nov = "2026-11";
const dec = "2026-12";
const first = {
  period: nov, reference: "WHT-00000-2026-001", payee_ref: "Test-A", income_type: "40(6)",
  gross_satang: 123456, wht_satang: 0, form: "PND3",
};
const other = { ...first, reference: "50T-SAMPLE", payee_ref: "ทดสอบ-B", gross_satang: 0, wht_satang: 1 };
const november = { period: nov, certificates: [first, other, { ...first, income_type: "40(8)", gross_satang: 1, wht_satang: 5 }] };
const december = { period: dec, certificates: [{ ...other, period: dec, payee_ref: "December-only" }] };
const tags = (root: FakeNode, tag: string) => elements(root).filter(el => el.nodeName === tag);
const change = (input: FakeElement, value: string, badInput = false) => {
  const target = { value, validity: { badInput } };
  return fire(input, "onChange", { target, currentTarget: target });
};
function pending() {
  let resolve!: (response: Response) => void;
  const response = new Promise<Response>(done => { resolve = done; });
  return { response, resolve };
}

afterEach(() => { vi.useRealTimers(); });

async function mount(locale: string, respond: (url: string) => Response | Promise<Response> = () => json(november), page = <WithholdingPage />) {
  vi.setSystemTime(new Date(2026, 10, 15));
  const print = vi.fn<() => void>();
  const ui = await mountAiPage(page, respond, () => {
    localStorage.setItem("obserp:locale", locale);
    window.print = print;
  });
  const all = (tag: string) => tags(ui.container, tag);
  const role = (name: string) => elements(ui.container).filter(el => el.getAttribute("role") === name).map(el => el.textContent).join(" ");
  const button = (pattern: RegExp) => all("BUTTON").find(el => pattern.test(el.textContent))!;
  const printButton = () => button(/Print|พิมพ์/i);
  const noReport = () => {
    expect(all("ARTICLE").length).toBe(0);
    expect(printButton()?.textContent).toBeUndefined();
  };
  return { ...ui, print, all, role, button, printButton, noReport,
    month: (value: string, badInput = false) => change(all("INPUT")[0], value, badInput),
    filter: (value: string) => change(all("INPUT")[1], value),
  };
}

describe.each(["th", "en"])("withholding certificates (%s)", locale => {
  const th = locale === "th";
  const invalidData = th ? /ข้อมูล.*ไม่ถูกต้องหรือไม่ครบ/ : /invalid or incomplete/i;
  const desktopHelp = th ? /หาก.*เดสก์ท็อป.*ผู้ดูแลระบบ/ : /if no dialog appears.*desktop app.*administrator/i;
  const browserHelp = th ? /เฉพาะในเบราว์เซอร์ที่รองรับการพิมพ์.*เมนู.*Ctrl\+P.*Command\+P/
    : /in a browser that supports printing.*Print menu.*Ctrl\+P.*Command\+P/i;
  it("checks the full tax month locally, including native bad input and text fallback", async () => {
    const ui = await mount(locale, url => json({ period: url.slice(-7), certificates: [] }));
    const input = ui.all("INPUT")[0];
    expect(input.parentNode?.textContent).toContain(th ? "เดือนภาษี" : "Tax period");
    for (const value of ["2026-13", "2026-00", "1999-12", "2100-01", "2026-1", "2026-11-01", " 2026-11", "", dec]) {
      await ui.month(value, value === dec);
      expect(ui.fetcher).toHaveBeenCalledTimes(1);
      ui.noReport();
      expect(input.getAttribute("aria-invalid")).toBe("true");
      const hint = elements(ui.container).find(el => el.getAttribute("id") === input.getAttribute("aria-describedby"));
      expect(hint?.getAttribute("role")).toBe("alert");
      expect(hint?.textContent).toMatch(th ? /เดือน.*YYYY-MM.*2000-01.*2099-12/ : /month.*YYYY-MM.*2000-01.*2099-12/i);
    }
    expect(input.getAttribute("min")).toBe("2000-01");
    expect(input.getAttribute("max")).toBe("2099-12");
    for (const value of ["2000-01", "2099-12", "2020-01"]) {
      await ui.month(value);
      expect(ui.role("alert")).toBe("");
      expect(ui.role("status")).toContain(value);
      expect(ui.role("status")).toMatch(th ? /ไม่พบหนังสือรับรอง/ : /No certificates/);
      ui.noReport();
    }
    expect(ui.fetcher.mock.calls.map(([url]) => url)).toEqual([nov, "2000-01", "2099-12", "2020-01"].map(p => endpoint + p));
    expect(ui.fetcher.mock.calls.every(([, init]) => (init?.method ?? "GET") === "GET")).toBe(true);
    expect(ui.print).not.toHaveBeenCalled();
  });

  it("filters only the displayed payee locally and prints complete matching groups with prior feedback", async () => {
    const ui = await mount(locale);
    const scope = () => ui.role("status");
    expect(scope()).toContain(nov);
    expect(scope()).toContain(th ? "ทั้งหมด 2 ฉบับ" : "All certificates (2)");
    expect(ui.printButton().textContent).toMatch(th ? /พิมพ์ทั้งหมด/ : /Print all/);
    expect(ui.all("INPUT")[1].parentNode?.textContent).toContain(th ? "ผู้ถูกหักภาษี" : "Payee");
    expect(ui.all("ARTICLE")).toHaveLength(2);
    expect(tags(ui.all("ARTICLE")[1], "TD").slice(-2).map(el => el.textContent)).toEqual(["฿0.00", "฿0.01"]);
    await ui.filter("  tEsT-a ");
    expect(ui.all("ARTICLE")).toHaveLength(1);
    expect(ui.all("H2")[0].textContent).toBe("หนังสือรับรองการหักภาษี ณ ที่จ่าย (50 ทวิ)");
    expect(ui.all("TD").map(el => el.textContent)).toEqual([
      expect.stringContaining("40(6)"), "PND3", "฿1,234.56", "฿0.00",
      expect.stringContaining("40(8)"), "PND3", "฿0.01", "฿0.05",
    ]);
    expect(ui.container.textContent).not.toContain(other.payee_ref);
    expect(scope()).toContain(nov);
    expect(scope()).toContain(th ? "ตรงกับการค้นหา 1 จาก 2 ฉบับ" : "Matching certificates (1 of 2)");
    expect(ui.printButton().textContent).toMatch(th ? /พิมพ์เฉพาะ/ : /Print matching/);
    const linked = ui.printButton().getAttribute("aria-describedby");
    expect(elements(ui.container).find(el => el.getAttribute("id") === linked)?.textContent).toBe(scope());
    expect(ui.print).not.toHaveBeenCalled();
    let before = "";
    ui.print.mockImplementation(() => { before = scope(); });
    await ui.click(ui.printButton());
    expect(ui.print).toHaveBeenCalledTimes(1);
    expect(before).toMatch(th ? /หน้าต่างพิมพ์/ : /print dialog/i);
    expect(before).toMatch(/Ctrl.*(?:⌘|Command)/);
    expect(before).toMatch(desktopHelp);
    expect(before).toMatch(browserHelp);
    expect(scope()).toBe(before);
    expect(ui.role("alert")).toBe("");
    expect(ui.container.textContent).not.toMatch(/printed|success|พิมพ์แล้ว|สำเร็จ/i);
    await ui.filter("50T-SAMPLE");
    ui.noReport();
    expect(scope()).toMatch(th ? /ไม่พบผู้ถูกหักภาษี/ : /No matching payee/);
    expect(scope()).not.toMatch(/Ctrl/);
    await ui.filter("ทดสอบ");
    expect(ui.all("ARTICLE")).toHaveLength(1);
    expect(ui.container.textContent).toContain(other.payee_ref);
    await ui.click(ui.button(/Clear|ล้าง/));
    expect(ui.all("ARTICLE")).toHaveLength(2);
    expect(scope()).toContain(th ? "ทั้งหมด 2 ฉบับ" : "All certificates (2)");
    expect(ui.print).toHaveBeenCalledTimes(1);
    expect(ui.fetcher).toHaveBeenCalledTimes(1);
    await ui.click(ui.printButton());
    expect(ui.print).toHaveBeenCalledTimes(2);
    expect(before).toContain(th ? "ทั้งหมด 2 ฉบับ" : "All certificates (2)");
    const controls = elements(ui.container).filter(el => el.getAttribute("class")?.includes("print-controls"));
    for (const el of [...ui.all("INPUT"), ...ui.all("BUTTON"), ...elements(ui.container).filter(el => el.getAttribute("role") === "status")]) {
      expect(controls.some(control => control.contains(el))).toBe(true);
    }
  });

  it("matches literal Thai and ASCII payee digits without losing zeros or splitting a reference", async () => {
    const certificates = [
      { ...first, payee_ref: "Dr.007" },
      { ...other, payee_ref: "Dr.๐๐๙" },
      { ...first, payee_ref: "Dr.007", income_type: "40(8)", form: "PND.53" },
      { ...first, reference: "50T-SHORT", payee_ref: "Dr.7" },
      { ...first, reference: "50T-LITERAL", payee_ref: "DrX007" },
    ];
    const ui = await mount(locale, () => json({ period: nov, certificates }));
    for (const [query, payee, rows] of [[" dr.๐๐๗ ", "Dr.007", 2], ["DR.009", "Dr.๐๐๙", 1]] as const) {
      await ui.filter(query);
      expect(ui.all("ARTICLE").length).toBe(1);
      expect(ui.all("ARTICLE")[0].textContent).toContain(payee);
      expect(ui.all("TD").length).toBe(4 * rows);
      expect(ui.role("status")).toContain(th ? "ตรงกับการค้นหา 1 จาก 4 ฉบับ" : "Matching certificates (1 of 4)");
      expect(ui.printButton().textContent).toMatch(th ? /พิมพ์เฉพาะ/ : /Print matching/);
      await ui.click(ui.printButton());
    }
    await ui.filter("Dr.๐๐๐๗");
    ui.noReport();
    expect(ui.print).toHaveBeenCalledTimes(2);
    expect(ui.fetcher).toHaveBeenCalledTimes(1);
  });

  it("hides the filtered group during refresh and retains the filter through a malformed report and retry", async () => {
    const held = pending();
    let attempt = 0;
    const ui = await mount(locale, () => ++attempt === 2 ? held.response : json(november));
    await ui.filter("Test-A");
    await ui.click(ui.printButton());
    const refresh = ui.client.invalidateQueries({ queryKey: ["withholding"] });
    await settle();
    ui.noReport();
    expect(ui.role("status")).toMatch(th ? /กำลังโหลด/ : /Loading/);
    expect(ui.container.textContent).not.toMatch(/Test-A|Ctrl/);
    held.resolve(json({ period: nov, certificates: [first, { ...other, gross_satang: null }] }));
    await refresh;
    await settle();
    ui.noReport();
    expect(ui.role("alert")).toMatch(invalidData);
    expect(ui.role("alert")).toContain(nov);
    expect(ui.container.textContent).not.toMatch(/Test-A|ทดสอบ-B|Ctrl/);
    await ui.click(ui.button(/Retry|ลองอีกครั้ง/));
    expect(ui.role("alert")).toBe("");
    expect(ui.all("ARTICLE").length).toBe(1);
    expect(ui.all("ARTICLE")[0].textContent).toContain(first.payee_ref);
    expect(ui.all("TD").length).toBe(8);
    expect(ui.printButton().textContent).toMatch(th ? /พิมพ์เฉพาะ/ : /Print matching/);
    expect(ui.role("status")).not.toContain("Ctrl");
    expect(ui.fetcher).toHaveBeenCalledTimes(3);
    expect(ui.print).toHaveBeenCalledTimes(1);
  });

  it.each([
    () => new Response("{private-error"),
    () => json({ ...november, period: dec }),
    () => json({ period: nov, certificates: [first, { ...other, payee_ref: " " }] }),
    () => json({ period: nov, certificates: [first, { ...other, income_type: "" }] }),
    () => json({ period: nov, certificates: [first, { ...other, form: "" }] }),
    () => json({ period: nov, certificates: [first, { ...other, wht_satang: -1 }] }),
    () => json({ period: nov, certificates: [first, { ...other, reference: first.reference }] }),
  ])("distinguishes invalid certificate data from a failed request %#", async respond => {
    const ui = await mount(locale, respond);
    ui.noReport();
    expect(ui.role("alert")).toMatch(invalidData);
    expect(ui.container.textContent).not.toMatch(/Test-A|ทดสอบ-B|private-error|SyntaxError|HTTP|\/api/);
    expect(ui.button(/Retry|ลองอีกครั้ง/).textContent).toBeTruthy();
    expect(ui.print).not.toHaveBeenCalled();
  });

  it("keeps retry local and hides server details, including a failed refresh of cached results", async () => {
    const held = pending();
    let attempt = 0;
    const ui = await mount(locale, () => ++attempt === 2 ? held.response : json(november));
    expect(ui.all("ARTICLE")).toHaveLength(2);
    const refresh = ui.client.invalidateQueries({ queryKey: ["withholding"] });
    await settle();
    ui.noReport();
    expect(ui.role("status")).toMatch(th ? /กำลังโหลด/ : /Loading/);
    held.resolve(json({ error: "invalid_request", message: "private-error" }, 400));
    await refresh;
    await settle();
    ui.noReport();
    expect(ui.role("alert")).toMatch(th ? /โหลด.*ไม่ได้/ : /Could not load/);
    expect(ui.role("alert")).not.toMatch(invalidData);
    expect(ui.container.textContent).not.toMatch(/invalid_request|private-error|HTTP|\/api/);
    await ui.click(ui.button(/Retry|ลองอีกครั้ง/));
    expect(ui.all("ARTICLE")).toHaveLength(2);
    expect(ui.fetcher).toHaveBeenCalledTimes(3);
    expect(ui.print).not.toHaveBeenCalled();
  });

  it("replaces a technical response with localized retry guidance", async () => {
    const ui = await mount(locale, () => json({ error: "invalid_request" }, 400));
    ui.noReport();
    expect(ui.container.textContent).not.toMatch(/invalid_request|HTTP|\/api/);
    expect(ui.role("alert")).toMatch(th ? /โหลด.*ไม่ได้/ : /Could not load/);
    expect(ui.button(/Retry|ลองอีกครั้ง/).textContent).toBeTruthy();
  });

  it.each(["missing", "throws"])("explains manual printing if window.print %s", async mode => {
    const ui = await mount(locale);
    if (mode === "missing") Object.assign(ui.win, { print: undefined });
    else ui.print.mockImplementation(() => { throw new Error("private-error"); });
    await ui.click(ui.printButton());
    expect(ui.print).toHaveBeenCalledTimes(mode === "missing" ? 0 : 1);
    expect(ui.role("alert")).toMatch(th ? /เปิดหน้าต่างพิมพ์ไม่ได้/ : /Cannot open the print dialog/);
    expect(ui.role("alert")).toMatch(/Ctrl.*(?:⌘|Command)/);
    expect(ui.role("alert")).toMatch(desktopHelp);
    expect(ui.role("alert")).toMatch(browserHelp);
    expect(ui.container.textContent).not.toMatch(/printed|success|พิมพ์แล้ว|สำเร็จ|private-error/i);
    await ui.month("2026-13");
    ui.noReport();
    expect(ui.container.textContent).not.toContain("Ctrl");
  });
});

it("withdraws filtered November output while December loads and resets the print scope", async () => {
  const held = pending();
  const ui = await mount("en", url => url === endpoint + nov ? json(november) : held.response);
  await ui.filter("Test-A");
  await ui.click(ui.printButton());
  await ui.month(dec);
  ui.noReport();
  expect(ui.container.textContent).not.toMatch(/Test-A|Ctrl/);
  expect(ui.role("status")).toContain(dec);
  held.resolve(json(december));
  await settle();
  expect(ui.all("ARTICLE")).toHaveLength(1);
  expect(ui.printButton().textContent).toContain("Print all");
  expect(ui.role("status")).toContain(dec);
  expect(ui.role("status")).toContain("All certificates (1)");
  expect(ui.print).toHaveBeenCalledTimes(1);
});

it("invalidates a loaded month immediately for incomplete native and fallback input", async () => {
  const ui = await mount("en");
  expect(ui.all("ARTICLE")).toHaveLength(2);
  await ui.month(nov, true);
  ui.noReport();
  await fire(ui.all("INPUT")[0], "onChange", { target: { value: "2026-13" } });
  ui.noReport();
  expect(ui.fetcher).toHaveBeenCalledTimes(1);
  expect(ui.role("alert")).toContain("YYYY-MM");
  expect(ui.print).not.toHaveBeenCalled();
});

it.each(["late list", "late error"])("ignores a November %s after switching to December", async scenario => {
  const held = pending();
  const ui = await mount("en", url => url === endpoint + nov ? held.response : json(december));
  expect(ui.role("status")).toContain("Loading");
  ui.noReport();
  await ui.month(dec);
  expect(ui.container.textContent).toContain("December-only");
  held.resolve(scenario === "late list" ? json(november) : json({ error: "private-error" }, 500));
  await settle();
  expect(ui.role("status")).toContain(dec);
  expect(ui.container.textContent).not.toMatch(/Test-A|private-error/);
  expect(ui.role("alert")).toBe("");
  expect(ui.all("ARTICLE")).toHaveLength(1);
  expect(ui.print).not.toHaveBeenCalled();
});

it.each([
  { ...november, period: dec }, { ...november, certificates: [...november.certificates, ...december.certificates] },
  { period: nov, certificates: null }, { period: nov, certificates: [{ ...first, wht_satang: null }] },
])("rejects an inconsistent or incomplete report as a whole %#", async report => {
  const ui = await mount("en", () => json(report));
  ui.noReport();
  expect(ui.role("alert")).toContain("Could not load");
  expect(ui.container.textContent).not.toMatch(/Test-A|December-only/);
});

function Session({ changeTo }: { changeTo: string }) {
  const auth = useAuthSession();
  const [changed, setChanged] = useState(false);
  const session = {
    authenticated: true, role: "member", hospital: true, operating_site: changed ? "B" : "A",
    permissions: [changed && changeTo === "denied" ? "mixed_vat:access" : "doctor_fees:access"],
  };
  return <AuthContext.Provider value={{ ...auth, session, ready: !(changed && changeTo === "unready") }}>
    <button data-testid="switch" onClick={() => setChanged(true)}>Switch</button>
    <WithholdingPage />
  </AuthContext.Provider>;
}

it.each(["denied", "unready", "site"])("removes loaded rows and print controls on a scope change (%s)", async changeTo => {
  const held = pending();
  let requests = 0;
  const ui = await mount("en", () => ++requests === 1 ? json(november) : held.response, <Session changeTo={changeTo} />);
  expect(ui.all("ARTICLE")).toHaveLength(2);
  await ui.click("switch");
  ui.noReport();
  expect(ui.fetcher).toHaveBeenCalledTimes(changeTo === "site" ? 2 : 1);
  held.resolve(json({ period: nov, certificates: [] }));
  await settle();
  ui.noReport();
  expect(ui.print).not.toHaveBeenCalled();
});
