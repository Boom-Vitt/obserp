import { describe, expect, it } from "vitest";
import { AuthContext } from "../components/AuthGate";
import { formatBaht } from "../lib/erpSuiteApi";
import { formatDateValue } from "../lib/labels";
import SelfServicePage from "../routes/self-service";
import { fire, type FakeElement, type FakeNode } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

const slips = [
  // Deliberately off by one satang to detect a client-side recalculation.
  { period: "2026-10", gross_satang: 1_234_567, net_pay_satang: 1_151_224, deductions: [
    { code: "social_security", amount_satang: 75_000 },
    { code: "withholding_tax", amount_satang: 8_343 },
    { code: "other", amount_satang: 1 },
  ] },
  { period: "2026-12", gross_satang: 999_999, net_pay_satang: 998_888,
    deductions: [{ code: "union_dues", amount_satang: 1_111 }] },
  { period: "2026-11", gross_satang: 800_001, net_pay_satang: 800_001, deductions: [] },
];

const tags = (root: FakeNode, name: string) => elements(root).filter(el => el.tagName === name);
async function mount(locale: string, payslips = slips, permissions = ["leave:access", "leave:create", "expenses:access", "expenses:create"]) {
  return mountAiPage(
    <AuthContext.Provider value={{ status: "authenticated", ready: true, landing: false, clearLanding() {}, signOut: async () => {},
      session: { authenticated: true, email: "employee@example.invalid", role: "member", permissions } }}>
      <SelfServicePage />
    </AuthContext.Provider>,
    (url, init) => {
      if (url === "/api/v2/finance/expenses/approver" && !init?.method) return json({ assigned: true, name: "Somchai" });
      if (url !== "/api/v2/erp/ess/me" || init?.method) throw Error("Unexpected request");
      return json({ payslips, leave_balances: [], requests: [] });
    },
    () => localStorage.setItem("obserp:locale", locale),
  );
}

describe.each(["th", "en"] as const)("QA 365 desktop ESS (%s)", locale => {
  const th = locale === "th";
  it("connects persistent expense-only help to the optional receipt field and fetches only who decides", async () => {
    const { container, fetcher } = await mount(locale);
    const changeKind = (value: string) => fire(tags(container, "SELECT")[0], "onChange", { target: { value } });
    const receipt = () => (tags(container, "INPUT") as (FakeElement & { name: string; value: string })[]).find(el => el.name === "receipt_ref");
    const help = th ? /ฝ่ายการเงิน/ : /Finance/;
    expect(receipt()).toBeUndefined();
    expect(container.textContent).not.toMatch(help);
    await changeKind("expense");
    const input = receipt()!;
    expect(input.hasAttribute("required")).toBe(false);
    const id = input.getAttribute("aria-describedby");
    expect(id).toBeTruthy();
    const descriptions = elements(container).filter(el => el.getAttribute("id") === id);
    expect(descriptions).toHaveLength(1);
    const text = descriptions[0].textContent;
    expect(text).toMatch(th ? /ไม่จำเป็น.*เว้นว่าง.*สร้างคำขอเบิกใหม่/ : /optional.*blank.*new claim/i);
    expect(text).toMatch(th ? /คำขอ.*เดิม.*รหัสเอกสาร OCR.*คุณยืนยัน.*ผูก.*วันที่.*ยอดเงิน.*ตรงกัน/ :
      /your existing claim.*linked OCR document ID.*you confirmed.*date.*amount.*match/i);
    expect(text).toMatch(th ? /เฉพาะฉบับร่างของคุณ.*รหัสเอกสาร OCR/ : /only.*your (own )?draft.*linked OCR document ID/i);
    expect(text).toMatch(th ? /รอดำเนินการ.*คำขอของฉัน.*อย่าส่งซ้ำหรือสร้างคำขอใหม่/ :
      /pending.*My requests.*don’t resubmit or create another claim/i);
    expect(text).toMatch(th ? /ฝ่ายการเงิน.*ก่อนส่ง.*ซ้ำ/ : /Finance.*before submitting.*duplicate/i);
    expect(tags(descriptions[0], "A")).toHaveLength(0);
    await fire(input, "onChange", { target: { value: "synthetic-reference" } });
    expect(receipt()!.value).toBe("synthetic-reference");
    expect(container.textContent).toContain(text);
    await changeKind("ot");
    expect(receipt()).toBeUndefined();
    expect(container.textContent).not.toMatch(help);
    await changeKind("expense");
    expect(receipt()!.value).toBe("");
    expect(container.textContent).toContain(text);
    expect(container.textContent).toContain("Somchai");
    expect(fetcher.mock.calls.map(([url]) => url)).toEqual(["/api/v2/erp/ess/me", "/api/v2/finance/expenses/approver"]);
  });

  it.each([
    { status: 422, error: "request_rejected", receipt: " synthetic-id ",
      expected: th ? /ตรวจสอบวันที่ จำนวนเงิน รหัส.*OCR และสถานะคำขอ/ : /check the date, amount, OCR receipt ID and claim status/i },
    { status: 422, error: "request_rejected", receipt: "   ",
      expected: th ? /ตรวจสอบวันที่และจำนวนเงิน$/ : /check the date and amount\.$/i },
    { status: 422, error: "approver_not_assigned", receipt: "synthetic-id",
      expected: th ? /ผู้อนุมัติ.*ฝ่ายบุคคล/ : /approver.*HR/i },
    { status: 403, error: "forbidden", receipt: "synthetic-id",
      expected: th ? /ไม่มีสิทธิ์.*ผู้ดูแลระบบ/ : /administrator.*access/i },
  ])("scopes $status $error feedback to the submitted receipt '$receipt'", async ({ status, error, receipt, expected }) => {
    const { container, fetcher } = await mount(locale, [], ["expenses:access", "expenses:create"]);
    const form = tags(container, "FORM")[0];
    const change = (name: string, value: string) => {
      const input = (tags(form, "INPUT") as (FakeElement & { name: string })[]).find(el => el.name === name)!;
      return fire(input, "onChange", { target: { value } });
    };
    const alerts = () => elements(form).filter(el => el.getAttribute("role") === "alert");
    await change("date", "2026-12-17");
    await change("quantity", "0.29");
    await change("receipt_ref", receipt);
    fetcher.mockResolvedValueOnce(json({ error, message: "private synthetic-id" }, status));
    await fire(form, "onSubmit", { preventDefault() {} });
    const [url, init] = fetcher.mock.calls[2];
    expect(url).toBe("/api/v2/erp/ess/requests");
    expect(init?.method).toBe("POST");
    expect(JSON.parse(String(init?.body))).toEqual({ kind: "expense", date: "2026-12-17", amount_satang: 29,
      ...(receipt.trim() && { receipt_ref: "synthetic-id" }) });
    expect(alerts()).toHaveLength(1);
    const message = alerts()[0].textContent;
    expect(message).toMatch(expected);
    expect(message).not.toMatch(/private|synthetic-id|HTTP|request_rejected|forbidden|approver_not_assigned/);
    if (!receipt.trim() || error !== "request_rejected") expect(message).not.toMatch(/OCR|สถานะคำขอ|claim status/i);
    expect(tags(form, "BUTTON")[0].hasAttribute("disabled")).toBe(false);
    await change("receipt_ref", "edited-id");
    expect(alerts()).toHaveLength(0);
    expect(fetcher).toHaveBeenCalledTimes(3);
  });

  it("allows long unknown deductions and exact figures to wrap within shrinkable columns", async () => {
    const code = "X" + "z".repeat(120);
    const slip = { period: "2026-12", gross_satang: 9_007_199_254_740_991, net_pay_satang: 4_000_000_000_000_001,
      deductions: [{ code, amount_satang: 5_007_199_254_740_990 }] };
    const { container } = await mount(locale, [slip]);
    const dl = tags(container, "DL")[0];
    const [gross, , net] = tags(dl, "DD");
    const [label, amount] = tags(dl, "SPAN");
    expect([gross, label, amount, net].map(el => el.textContent)).toEqual([
      "฿90,071,992,547,409.91", code, "฿50,071,992,547,409.90", "฿40,000,000,000,000.01",
    ]);
    expect(tags(container, "SECTION")[0].getAttribute("class")).toContain("[overflow-wrap:anywhere]");
    for (const el of [dl, ...tags(dl, "DIV"), gross, label, amount, net]) {
      expect(el.getAttribute("class")).toContain("min-w-0");
    }
    for (const el of [gross, amount, net]) expect(el.getAttribute("class")).toContain("text-right");
  });

  it("keeps the reported order and separate aligned gross, deductions and net for every period", async () => {
    const { container } = await mount(locale);
    const rows = tags(container, "ARTICLE");
    expect(rows).toHaveLength(slips.length);
    const labels = th ? ["ประกันสังคม", "ภาษีหัก", "หักอื่น ๆ", "union_dues"]
      : ["Social security", "Withheld", "Other deductions", "Union dues"];
    expect(tags(container, "LI").map(el => el.textContent)).toEqual(
      slips.flatMap(p => p.deductions).map((d, i) => `${labels[i]} ${formatBaht(d.amount_satang)}`));
    rows.forEach((row, i) => {
      const p = slips[i];
      expect(tags(row, "H3")[0].textContent).toBe(formatDateValue(p.period, locale, true));
      expect(row.getAttribute("class")).toContain("lg:grid-cols-");
      expect(row.getAttribute("class")).toContain("tabular-nums");
      expect(tags(row, "DL")[0].getAttribute("class")).toContain("lg:grid-cols-[1fr_2fr_1fr]");
      expect(tags(row, "DT").map(el => el.textContent)).toEqual(th ? ["รายได้", "รายการหัก", "สุทธิ"] : ["Gross", "Deductions", "Net pay"]);
      const [gross, deductions, net] = tags(row, "DD");
      expect(gross.textContent).toBe(formatBaht(p.gross_satang));
      expect(net.textContent).toBe(formatBaht(p.net_pay_satang));
      expect(tags(deductions, "LI")).toHaveLength(p.deductions.length);
      if (!p.deductions.length) expect(deductions.textContent).toBe("—");
      for (const line of tags(deductions, "LI")) {
        expect(line.getAttribute("class")).toContain("flex-wrap");
        expect(tags(line, "SPAN")[1].getAttribute("class")).toContain("ml-auto");
      }
      for (const amount of [gross, net]) {
        const classes = (amount.parentNode as FakeElement).getAttribute("class");
        expect(classes).toContain("flex-wrap");
        expect(classes).toContain("lg:text-right");
      }
    });
  });

  it("retains the empty state and hides expense guidance for leave-only staff", async () => {
    const { container } = await mount(locale, [], ["leave:access", "leave:create"]);
    // Leave days and the form come first; payslips follow.
    const title = tags(container, "H2").at(-1)!;
    expect(title.textContent).toBe(th ? "สลิปเงินเดือนของฉัน" : "My payslips");
    expect(title.parentNode!.textContent).toContain(th ? "ยังไม่มีข้อมูลในหมวดนี้" : "No records yet in this workspace.");
    expect(tags(container, "ARTICLE")).toHaveLength(0);
    expect(container.textContent).not.toMatch(/OCR|ฝ่ายการเงิน|Finance/);
  });
});
