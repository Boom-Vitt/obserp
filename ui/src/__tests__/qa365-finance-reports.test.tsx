import type { ReactNode } from "react";
import { beforeEach, expect, it, vi } from "vitest";
import { AuthContext } from "../components/AuthGate";
import type { FinanceChartPoint } from "../components/charts/FinanceCharts";
import { ReportsPage } from "../routes/finance";
import { settle, type FakeNode } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

vi.mock("@tanstack/react-router", async original => ({
  ...(await original<typeof import("@tanstack/react-router")>()),
  useRouter: () => null,
  Link: ({ children, to }: { children: ReactNode; to: string }) => <a href={to}>{children}</a>,
}));

// Capture what the real lazy chart sends to Recharts, without measuring a browser viewport.
const chart = vi.hoisted(() => ({
  BarChart: vi.fn(({ children }: { children: ReactNode; data: FinanceChartPoint[] }) => children),
  Bar: vi.fn((_props: { dataKey: string; name: string }) => null),
  Tooltip: vi.fn((_props: { formatter?: (value: number) => string }) => null),
  Legend: vi.fn(() => null),
}));
vi.mock("recharts", () => ({
  ...chart, ResponsiveContainer: ({ children }: { children: ReactNode }) => children,
  CartesianGrid: () => null, XAxis: () => null, YAxis: () => null,
}));
beforeEach(() => vi.clearAllMocks());

const overview = "/api/v2/finance/overview";
const snapshot = {
  invoiced_total_satang: "278300000", verified_paid_satang: "152600000", unpaid_satang: "1230049",
  costs_total_satang: "598419450", monthly_burn_satang: 350000, pending_expense_claims_satang: "454500",
  pending_claims_satang: "910000", invoiced_baht: "11.00",
};
const grants = ["reports:access", "finance:access", "expenses:access"];
const tags = (node: FakeNode, tag: string) => elements(node).filter(e => e.tagName === tag);
function mount(locale: string, reply: () => Response | Promise<Response> = () => json({ snapshot }),
  permissions = grants, effective_tabs?: string[]) {
  return mountAiPage(
    <AuthContext.Provider value={{ ready: true, status: "authenticated", landing: false,
      clearLanding: vi.fn(), signOut: vi.fn(), session: { authenticated: true, role: "member", permissions, effective_tabs } }}>
      <ReportsPage />
    </AuthContext.Provider>, reply, () => window.localStorage.setItem("obserp:locale", locale),
  );
}

for (const locale of ["th", "en"]) {
  const th = locale === "th";
  it(`shows the same grouped half-baht amounts on cards, caption, bars and tooltip (${locale})`, async () => {
    const { container, get } = await mount(locale, () => json({ snapshot: {
      ...snapshot, invoiced_total_satang: "-123450", costs_total_satang: 678950,
    } }));
    await vi.waitFor(() => expect(chart.Tooltip).toHaveBeenCalled());
    const cards = tags(get("report-figures"), "SUMMARY");
    expect(cards[0].textContent).toContain("-฿1,235");
    expect(cards[3].textContent).toContain("฿6,790");
    const [point] = chart.BarChart.mock.calls.at(-1)![0].data;
    const format = chart.Tooltip.mock.calls.at(-1)![0].formatter!;
    expect({
      values: [point.revenueBaht, point.expenseBaht],
      tooltip: [format(point.revenueBaht), format(point.expenseBaht)],
      caption: tags(container, "FIGCAPTION")[0].textContent,
    }).toEqual({
      values: [-1235, 6790], tooltip: ["-1,235", "6,790"], caption: expect.stringMatching(/-1,235.*6,790/),
    });
  });

  it(`explains the branch scope of transaction totals (${locale})`, async () => {
    const { container } = await mount(locale);
    expect(container.textContent).toMatch(th ? /ยอดจากรายการ.*สิทธิ์ดู.*สาขา/ : /Transaction totals.*can view.*branch/);
  });

  it(`distinguishes the organization setting from scoped monthly costs (${locale})`, async () => {
    const { get } = await mount(locale);
    const monthly = tags(get("report-figures"), "DETAILS")[4];
    expect(monthly.textContent).toMatch(th
      ? /องค์กร.*ตั้งค่า.*หาก.*สิทธิ์ดู.*กรุงเทพฯ.*ไม่รวม.*สินค้าคงคลัง/
      : /organization.*setting.*when available.*Otherwise.*can view.*Bangkok.*excluding inventory/);
  });

  it(`keeps the whole comparison out of the expenses-only tab view (${locale})`, async () => {
    const { container } = await mount(locale, () => json({ snapshot }), grants, ["reports", "expenses"]);
    expect(container.textContent).toContain("฿4,545");
    expect(tags(container, "A").map(a => a.getAttribute("href"))).toEqual(["/expenses"]);
    expect(container.textContent).not.toMatch(/2,783,000|1,526,000|12,300|5,984,195|3,500/);
    expect(container.textContent).not.toMatch(/Net invoiced|ยอดแจ้งหนี้สุทธิ|Recorded costs|ต้นทุนและค่าใช้จ่าย|verified payments|รับชำระ/);
    expect(container.textContent).not.toMatch(/Chart sources|ที่มาของกราฟ|credit notes|ใบลดหนี้|Monthly burn|ค่าใช้จ่ายต่อเดือน/);
    expect(tags(container, "FIGURE")).toHaveLength(0);
    expect(tags(container, "FIGCAPTION")).toHaveLength(0);
    expect(chart.BarChart).not.toHaveBeenCalled();
    expect(chart.Tooltip).not.toHaveBeenCalled();
  });

  it(`keeps the comparison but omits expense claims throughout a finance-only tab view (${locale})`, async () => {
    const { container } = await mount(locale, () => json({ snapshot }), grants, ["reports", "finance"]);
    await vi.waitFor(() => expect(chart.Tooltip).toHaveBeenCalled());
    expect(tags(container, "FIGCAPTION")[0].textContent).toContain("2,783,000");
    expect(tags(container, "A").map(a => a.getAttribute("href"))).toEqual(["/finance", "/finance"]);
    expect(container.textContent).not.toMatch(/4,545|expense claims|ใบเบิก/i);
  });

  it(`labels and groups the actual report bars and supplies a text equivalent (${locale})`, async () => {
    const { container } = await mount(locale);
    await vi.waitFor(() => expect(chart.Legend).toHaveBeenCalled());
    expect(chart.BarChart.mock.calls.at(-1)![0].data).toEqual([
      { label: th ? "สะสมทั้งหมด" : "To date", revenueBaht: 2783000, expenseBaht: 5984195 },
    ]);
    const formatter = chart.Tooltip.mock.calls.at(-1)![0].formatter;
    expect(formatter).toBeTypeOf("function");
    expect([2783000, 5984195, 0, -1234].map(v => formatter!(v))).toEqual(["2,783,000", "5,984,195", "0", "-1,234"]);
    expect(chart.Bar.mock.calls.slice(-2).map(([bar]) => [bar.dataKey, bar.name])).toEqual([
      ["revenueBaht", th ? "ยอดแจ้งหนี้สุทธิ (บาท)" : "Net invoiced (THB)"],
      ["expenseBaht", th ? "ต้นทุนและค่าใช้จ่าย (บาท)" : "Recorded costs (THB)"],
    ]);
    const caption = tags(container, "FIGCAPTION")[0].textContent;
    expect(caption).toContain(th ? "ยอดแจ้งหนี้สุทธิ" : "Net invoiced");
    expect(caption).toContain(th ? "ต้นทุนและค่าใช้จ่าย" : "Recorded costs");
    expect(caption).toContain(th ? "บาท" : "THB");
    expect(caption).toContain("2,783,000");
    expect(caption).toContain("5,984,195");
    expect(caption).not.toContain("1,526,000");
    const basis = tags(tags(container, "FIGURE")[0], "DETAILS")[0];
    expect(basis.textContent).toContain(th ? "ใบลดหนี้" : "credit notes");
    expect(basis.textContent).toContain(th ? "รับชำระ" : "verified payments");
    expect(basis.textContent).toContain(th ? "แยกตามช่วงเวลา" : "period breakdown");
  });

  it(`gives each KPI a local source and only identifies relevant general lists (${locale})`, async () => {
    const { get, fetcher } = await mount(locale);
    expect(tags(get("report-figures"), "A").map(a => a.getAttribute("href"))).toEqual(["/finance", "/finance", "/expenses"]);
    const cards = tags(get("report-figures"), "DETAILS");
    expect(cards).toHaveLength(6);
    const labels = th
      ? ["ยอดแจ้งหนี้สุทธิ", "รับชำระที่ตรวจสอบแล้ว", "ลูกหนี้ค้างรับ", "ต้นทุนและค่าใช้จ่าย", "ค่าใช้จ่ายต่อเดือน", "ใบเบิกรออนุมัติ"]
      : ["Net invoiced", "Verified collections", "Receivables", "Recorded costs", "Monthly burn", "Claims awaiting approval"];
    const amounts = ["2,783,000", "1,526,000", "12,300", "5,984,195", "3,500", "4,545"];
    const sources = th
      ? [/ร่าง.*ยกเลิก.*ใบลดหนี้/, /ตรวจสอบแล้ว/, /ยอดค้างรับ.*ใบแจ้งหนี้/, /รวม.*สินค้าคงคลัง/, /ตั้งค่า.*กรุงเทพฯ.*ไม่รวม.*สินค้าคงคลัง/, /ส่ง.*เก็บถาวร/]
      : [/draft.*cancelled.*credit notes/, /verified payments/, /outstanding.*invoices/, /including inventory/, /setting.*Bangkok.*excluding inventory/, /submitted.*archived/];
    cards.forEach((card, i) => {
      const summary = tags(card, "SUMMARY")[0];
      expect(summary.textContent).toContain(labels[i]);
      expect(summary.textContent).toContain("฿" + amounts[i]);
      expect(summary.textContent).toContain(th ? "ที่มา" : "Source");
      expect(summary.textContent).toContain(th ? "กลับไปดูสรุป" : "Back to summary");
      expect(tags(card, "P")[0].textContent).toMatch(sources[i]);
      const links = tags(card, "A");
      expect(links.map(a => a.getAttribute("href"))).toEqual([["/finance"], [], ["/finance"], [], [], ["/expenses"]][i]);
      for (const link of links) expect(link.textContent).toContain(th ? "ไม่กรอง" : "unfiltered");
    });
    expect(fetcher.mock.calls.map(([url, init]) => [url, init?.method ?? "GET"])).toEqual([[overview, "GET"]]);
  });

  it(`never plots missing amounts as zero or substitutes annotated fields (${locale})`, async () => {
    const { get, container } = await mount(locale, () => json({ snapshot: {
      invoiced_total_satang: 0, costs_total_satang: null, verified_paid_satang: " ", unpaid_satang: "0",
      monthly_burn_satang: false, pending_expense_claims_satang: "bad", payable_baht: "0.00",
    } }));
    const unavailable = th ? "ไม่มีข้อมูล" : "Unavailable";
    expect(get("report-figures").textContent.match(/฿0/g)).toHaveLength(2);
    const cards = tags(get("report-figures"), "SUMMARY");
    expect(cards.map(e => e.textContent.includes("฿0"))).toEqual([true, false, true, false, false, false]);
    expect(cards.filter(e => e.textContent.includes(unavailable))).toHaveLength(4);
    expect(tags(container, "FIGURE")[0].textContent).toContain(unavailable);
    expect(chart.BarChart).not.toHaveBeenCalled();
  });
}

it("uses collapsed native disclosures with separate open and closed prompts for each source", async () => {
  const { container } = await mount("en");
  const disclosures = tags(container, "DETAILS");
  expect(disclosures).toHaveLength(7);
  for (const details of disclosures) {
    expect(details.hasAttribute("open")).toBe(false);
    expect(details.getAttribute("class")?.split(" ")).toContain("group");
    const summary = tags(details, "SUMMARY")[0];
    expect(details.firstChild).toBe(summary);
    const prompts = tags(summary, "SPAN");
    expect(prompts.find(s => s.getAttribute("class")?.includes("group-open:hidden"))?.textContent).toMatch(/Source and conditions|Chart sources/);
    const back = prompts.find(s => s.textContent === "Back to summary");
    expect(back?.getAttribute("class")?.split(" ")).toEqual(expect.arrayContaining(["hidden", "group-open:inline"]));
    expect(tags(details, "P")[0].parentNode).toBe(details);
  }
});

it("plots two real zeros and keeps expense figures out of a finance-only view", async () => {
  const { get, container } = await mount("en", () => json({ snapshot: { ...snapshot, invoiced_total_satang: "0", costs_total_satang: 0 } }), grants.slice(0, 2));
  expect(tags(get("report-figures"), "SUMMARY")).toHaveLength(5);
  expect(container.textContent).not.toContain("4,545");
  expect(chart.BarChart.mock.calls.at(-1)![0].data).toEqual([{ label: "To date", revenueBaht: 0, expenseBaht: 0 }]);
});

it("respects custom tab restrictions and missing snapshots", async () => {
  const { container, get } = await mount("en", () => json({}), grants, ["reports", "finance"]);
  expect(chart.BarChart).not.toHaveBeenCalled();
  expect(tags(get("report-figures"), "SUMMARY").filter(e => e.textContent.includes("Unavailable"))).toHaveLength(5);
  expect(container.textContent).not.toContain("฿0");
  expect(tags(container, "A").some(a => a.getAttribute("href") === "/expenses")).toBe(false);
});

it("keeps finance cards and links hidden when only the expense and report tabs are granted", async () => {
  const { get } = await mount("en", () => json({ snapshot }), grants, ["reports", "expenses"]);
  const grid = get("report-figures");
  expect(tags(grid, "SUMMARY")).toHaveLength(1);
  expect(grid.textContent).toContain("Claims awaiting approval");
  expect(tags(grid, "A").map(a => a.getAttribute("href"))).toEqual(["/expenses"]);
});

it("does not display unsafe, fractional or malformed satang as valid money", async () => {
  const { get } = await mount("en", () => json({ snapshot: {
    invoiced_total_satang: "9007199254740992", costs_total_satang: 10.5, verified_paid_satang: "1e4",
    unpaid_satang: [], monthly_burn_satang: "", pending_expense_claims_satang: "0.00",
  } }));
  expect(tags(get("report-figures"), "SUMMARY").filter(e => e.textContent.includes("Unavailable"))).toHaveLength(6);
  expect(chart.BarChart).not.toHaveBeenCalled();
});

it("reads schedules alone when finance is denied", async () => {
  const { fetcher, find } = await mount("en", () => json({ items: [] }), ["reports:access"]);
  expect(fetcher.mock.calls.map(([url, init]) => [url, init?.method ?? "GET"])).toEqual([["/api/v2/finance/reports", "GET"]]);
  expect(find("report-figures")).toBeNull();
  expect(chart.BarChart).not.toHaveBeenCalled();
});

it("keeps pending and denied reads explicit and retries only on request", async () => {
  let finish!: (r: Response) => void;
  const pending = new Promise<Response>(resolve => { finish = resolve; });
  const reply = vi.fn().mockReturnValueOnce(pending).mockImplementation(() => json({ snapshot }));
  const { container, fetcher, find, click } = await mount("en", reply);
  expect(elements(container).some(e => e.getAttribute("role") === "status")).toBe(true);
  finish(json({}, 403));
  await settle();
  expect(elements(container).find(e => e.getAttribute("role") === "alert")?.textContent).toContain("cannot view");
  expect(find("report-figures")).toBeNull();
  expect(fetcher).toHaveBeenCalledTimes(1);
  await click(tags(container, "BUTTON").find(e => e.textContent === "Retry")!);
  expect(find("report-figures")?.textContent).toContain("1,526,000");
  expect(fetcher.mock.calls.map(([url, init]) => [url, init?.method ?? "GET"])).toEqual([[overview, "GET"], [overview, "GET"]]);
});
