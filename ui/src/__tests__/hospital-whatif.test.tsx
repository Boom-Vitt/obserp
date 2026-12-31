import { submitVatBoundary } from "./hospitalVatInput";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, type ReactNode } from "react";
import { afterAll, beforeAll, describe, expect, it, vi } from "vitest";
import { DoctorFeePanel } from "../components/hospital/DoctorFeePanel";
import { apportionVat, calculateDf, type BiomedAsset } from "../components/hospital/engine";
import { demoOverview } from "../components/hospital/fixtures";
import { MixedVatPanel } from "../components/hospital/MixedVatPanel";
import { PharmacyBiomedPanel } from "../components/hospital/PharmacyBiomedPanel";
import type { DfContractResult, DfDoctorResult, DfRequest, DfResult } from "../lib/hospitalApi";
import { I18nProvider } from "../lib/i18n";
import { byTestId, FakeDocument, FakeElement, type FakeNode } from "./fakeDom";

// A what-if result panel shows only the answer to the request on screen: never the booked
// figures, never the previous answer, while that request is pending or after it failed (T3).
let doc: FakeDocument;
let createRoot: typeof import("react-dom/client").createRoot;
let reply: (url: string, body: unknown) => Promise<Response>;

const json = (status: number, body: unknown) =>
  new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
const never = () => new Promise<Response>(() => {});

beforeAll(async () => {
  doc = new FakeDocument();
  const win = Object.assign(new EventTarget() as EventTarget & Record<string, unknown>, { document: doc, HTMLIFrameElement: class {} });
  doc.defaultView = win;
  vi.stubGlobal("window", win);
  vi.stubGlobal("document", doc);
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.stubGlobal("fetch", vi.fn(async (input: string, init?: RequestInit) => reply(String(input), init?.body ? JSON.parse(String(init.body)) : null)));
  ({ createRoot } = await import("react-dom/client"));
});

afterAll(() => {
  vi.unstubAllGlobals();
});

const settle = async () => {
  for (let i = 0; i < 5; i++) await act(async () => new Promise((r) => setTimeout(r, 0)));
};

// The fake DOM has no event dispatch, so call the handler React attached to the element.
async function fire(el: FakeNode, handler: "onChange" | "onClick" | "onSubmit", target: Record<string, unknown> = {}) {
  const key = Object.keys(el).find((k) => k.startsWith("__reactProps$"))!;
  const props = (el as unknown as Record<string, Record<string, (e: unknown) => void>>)[key];
  await act(async () => props[handler]({ target, preventDefault() {} }));
  await settle();
}

function all(root: FakeNode, tag: string, out: FakeElement[] = []): FakeElement[] {
  for (const child of root.childNodes) {
    if (child instanceof FakeElement && child.tagName === tag) out.push(child);
    all(child, tag, out);
  }
  return out;
}

async function mount(node: ReactNode) {
  const container = doc.body.appendChild(doc.createElement("div"));
  const root = createRoot(container as unknown as HTMLElement);
  await act(async () => {
    root.render(
      <QueryClientProvider client={new QueryClient()}>
        <I18nProvider>{node}</I18nProvider>
      </QueryClientProvider>,
    );
  });
  await settle();
  return container;
}

const overview = demoOverview();
const vatPanel = <MixedVatPanel entity={overview.entities[0]} entities={overview.entities} asOf={overview.as_of} source="live" />;

const makeDfContract = (over: Partial<Record<keyof DfContractResult, unknown>> = {}): DfContractResult => ({
  income_type: "40(6)",
  revenue_satang: 100_000,
  doctor_share_satang: 100_000,
  hospital_share_satang: 0,
  accrued_satang: 0,
  held_insurance_satang: 0,
  payable_share_satang: 100_000,
  guarantee_top_up_satang: 0,
  fixed_satang: 0,
  payable_gross_satang: 100_000,
  wht_satang: 3_000,
  net_payable_satang: 97_000,
  wht_method: "FLAT_3_PERCENT",
  wht_form: "PND.3",
  deemed_expense_bps: 6000,
  deemed_expense_cap_satang: 0,
  ...(over as Partial<DfContractResult>),
});

const makeDfDoctor = (doctor_ref: string, contracts: DfContractResult[]): DfDoctorResult => ({
  doctor_ref,
  payee_kind: "INDIVIDUAL",
  payable_gross_satang: 100_000,
  wht_satang: 3_000,
  net_payable_satang: 97_000,
  contracts,
  tawi_50: {
    doctor_ref,
    period: "2026-12",
    rows: [{ item: "5", income_type: "40(6)", wht_form: "PND.3", income_satang: 100_000, wht_satang: 3_000 }],
    total_income_satang: 100_000,
    total_wht_satang: 3_000,
  },
});

const inputVal = (el: FakeElement) => (el as unknown as { value?: string }).value ?? el.getAttribute("value") ?? "";

describe("what-if panels show only the answer to the current request (T3)", () => {
  it("VAT: uses entered revenues for the 90% threshold without sample shortcuts", async () => {
    const view = await mount(<MixedVatPanel entity={overview.entities[0]} entities={overview.entities} asOf={overview.as_of} source="demo" />);
    expect(byTestId(view, "vat-boundary-8999")).toBeNull();
    expect(byTestId(view, "vat-boundary-9000")).toBeNull();
    await submitVatBoundary(view, 8999);
    expect(byTestId(view, "vat-exempt-ratio")!.textContent).toBe("89.99%");
    expect(byTestId(view, "vat-rule")!.textContent).toBe("เฉลี่ยตามสัดส่วน");
    await submitVatBoundary(view, 9000);
    expect(byTestId(view, "vat-exempt-ratio")!.textContent).toBe("90.00%");
    expect(byTestId(view, "vat-rule")!.textContent).toBe("ไม่เครดิตภาษีซื้อส่วนกลาง");
  });

  it.each(["th", "en"])("VAT: a local overflow gives corrective advice in %s and clears stale figures", async (locale) => {
    const mixed_vat = apportionVat({
      revenue: [{ class: "MEDICAL", amount_satang: 300 }, { class: "COSMETIC", amount_satang: 100 }],
      direct_vatable_input_vat_satang: 0,
      direct_exempt_input_vat_satang: 0,
      common_input_vat_satang: 1,
    });
    const entity = { ...overview.entities[0], mixed_vat };
    vi.mocked(fetch).mockClear();
    Object.assign(window, { localStorage: { getItem: (key: string) => key === "obserp:locale" ? locale : null } });
    const view = await mount(<MixedVatPanel entity={entity} entities={[entity]} asOf={overview.as_of} source="demo" />)
      .finally(() => Reflect.deleteProperty(window, "localStorage"));
    const form = all(view, "FORM")[0];
    const medical = all(form, "INPUT").find((el) => el.getAttribute("aria-labelledby") === "hx-vat-MEDICAL")!;
    const [taxable, exempt] = all(form, "INPUT").filter((el) => !el.hasAttribute("aria-labelledby"));
    const alert = () => all(view, "P").find((el) => el.getAttribute("role") === "alert")?.textContent;
    expect(byTestId(view, "vat-exempt-ratio")!.textContent).toBe("75.00%");
    await fire(medical, "onChange", { value: "1.00" });
    await fire(form, "onSubmit");
    expect(byTestId(view, "vat-exempt-ratio")!.textContent).toBe("50.00%");

    await fire(taxable, "onChange", { value: "90071992547409.91" });
    await fire(form, "onSubmit");
    expect(byTestId(view, "vat-whatif")).not.toBeNull();
    for (const id of ["vat-result", "vat-exempt-ratio", "vat-rule", "vat-net"]) expect(byTestId(view, id)).toBeNull();
    expect(alert()).toMatch(locale === "th" ? /ลดภาษีซื้อโดยตรง.*กิจการที่เสีย VAT.*ภาษีซื้อส่วนกลาง/ : /Reduce direct input VAT.*taxable.*common input VAT/);
    expect(alert()).not.toMatch(/ผู้ดูแลระบบ|administrator|hospital:|satang|\d/i);

    await fire(taxable, "onChange", { value: "90071992547409.90" });
    await fire(form, "onSubmit");
    expect(alert()).toBeUndefined();
    expect(byTestId(view, "vat-result")!.textContent).toContain("90,071,992,547,409.91");

    await fire(exempt, "onChange", { value: "90071992547409.91" });
    await submitVatBoundary(view, 9000);
    expect(alert()).toMatch(locale === "th" ? /ลดภาษีซื้อโดยตรง.*กิจการยกเว้น/ : /Reduce direct input VAT.*exempt/);
    expect(byTestId(view, "vat-result")).toBeNull();
    await fire(all(byTestId(view, "vat-whatif")!, "BUTTON")[0], "onClick");
    expect(alert()).toBeUndefined();
    expect(byTestId(view, "vat-whatif")).toBeNull();
    expect(byTestId(view, "vat-exempt-ratio")!.textContent).toBe("75.00%");
    expect(inputVal(taxable)).toBe("0.00");
    expect(inputVal(exempt)).toBe("0.00");
    expect(fetch).not.toHaveBeenCalled();
  });

  it("VAT: a failed 89.99% what-if shows the Thai advice and no booked figures", async () => {
    reply = async () => json(502, { error: "upstream down" });
    const view = await mount(vatPanel);
    const booked = byTestId(view, "vat-exempt-ratio")!.textContent;
    await submitVatBoundary(view);
    expect(byTestId(view, "vat-whatif")).not.toBeNull();
    expect(view.textContent).toContain("ระบบขัดข้อง");
    expect(byTestId(view, "vat-exempt-ratio")).toBeNull();
    expect(byTestId(view, "vat-net")).toBeNull();
    expect(view.textContent).not.toContain(booked);
  });

  it("VAT: a pending what-if shows that it is calculating, not the booked figures", async () => {
    reply = never;
    const view = await mount(vatPanel);
    await submitVatBoundary(view);
    expect(byTestId(view, "vat-exempt-ratio")).toBeNull();
    expect(view.textContent).toContain("กำลังคำนวณ");
  });

  it("DF: a new request that is still pending does not show the previous answer", async () => {
    reply = async (_url, body) => json(200, calculateDf(body as Parameters<typeof calculateDf>[0]));
    const view = await mount(<DoctorFeePanel df={overview.doctor_fees} period={overview.as_of.slice(0, 7)} source="live" />);
    expect(byTestId(view, "df-compare")).toBeNull();
    const fields = all(view, "INPUT");
    expect(fields.map(inputVal)).toEqual(["", "", "", ""]);
    for (const [index, value] of ["1250.55", "70", "0", "0"].entries()) {
      await fire(fields[index], "onChange", { value });
    }
    expect(byTestId(view, "df-compare")).toBeNull();
    await fire(all(view, "FORM")[0], "onSubmit");
    expect(byTestId(view, "df-compare")).not.toBeNull();
    reply = never;
    await fire(all(view, "INPUT")[0], "onChange", { value: "2,000,000.00" });
    expect(byTestId(view, "df-compare")).toBeNull();
    await fire(all(view, "FORM")[0], "onSubmit");
    expect(byTestId(view, "df-compare")).toBeNull();
    expect(view.textContent).toContain("กำลังคำนวณ");
  });

  it("DF: selecting a doctor with missing held and 50,000 accrued refuses to submit zero held as all collected", async () => {
    const sent: DfRequest[] = [];
    reply = async (_url, body) => {
      const req = body as DfRequest;
      sent.push(req);
      return json(200, calculateDf(req));
    };
    const df: DfResult = {
      period: "2026-12",
      totals: [],
      doctors: [
        makeDfDoctor("DR-MISSING-HELD", [makeDfContract({ held_insurance_satang: undefined, accrued_satang: 50_000 })]),
        makeDfDoctor("DR-VALID-HELD", [makeDfContract({ doctor_share_satang: 70_000, held_insurance_satang: 35_000, accrued_satang: 0 })]),
      ],
    };
    const view = await mount(<DoctorFeePanel df={df} period="2026-12" source="live" />);
    expect(sent).toHaveLength(0);
    const buttons = all(byTestId(view, "df-physicians")!, "BUTTON");
    await fire(buttons[0], "onClick");
    const inputs = all(view, "INPUT");
    expect(sent).toHaveLength(0);
    expect(inputVal(inputs[3])).toBe("");
    expect(inputs[3].getAttribute("aria-invalid")).toBe("true");
    const calcBtn = byTestId(view, "df-calculate")! as FakeElement & { disabled?: boolean };
    expect(Boolean(calcBtn.disabled || calcBtn.hasAttribute("disabled"))).toBe(true);
    expect(byTestId(view, "df-compare")).toBeNull();
    expect(view.textContent).not.toContain("กำลังคำนวณ");

    // Positive control: valid positive held submits both collected and held lines.
    await fire(buttons[1], "onClick");
    expect(sent).toHaveLength(0);
    await fire(all(view, "FORM")[0], "onSubmit");
    expect(sent).toHaveLength(1);
    expect(inputVal(inputs[3])).toBe("500.00");
    expect(sent[0].doctors[0].contracts[0].lines).toEqual([
      { encounter_ref: "CALC-COLLECTED", payer_type: "SELF_PAY", fee_satang: 50_000, collected: true },
      { encounter_ref: "CALC-HELD", payer_type: "INSURER_GOP", fee_satang: 50_000, collected: false },
    ]);
  });

  it("DF: selecting a doctor with null revenue/share/topUp/fixed or empty contracts leaves fields blank instead of zero, while preserving valid zeros", async () => {
    const sent: DfRequest[] = [];
    reply = async (_url, body) => {
      const req = body as DfRequest;
      sent.push(req);
      return json(200, calculateDf(req));
    };
    const df: DfResult = {
      period: "2026-12",
      totals: [],
      doctors: [
        makeDfDoctor("DR-NULL-REV", [makeDfContract({ revenue_satang: null, doctor_share_satang: 70_000 })]),
        makeDfDoctor("DR-NULL-REV-FIXED", [makeDfContract({ revenue_satang: null, fixed_satang: 15_000_000, doctor_share_satang: 0 })]),
        makeDfDoctor("DR-NULL-SHARE", [makeDfContract({ revenue_satang: 100_000, doctor_share_satang: null })]),
        makeDfDoctor("DR-NULL-TOPUP", [makeDfContract({ guarantee_top_up_satang: null })]),
        makeDfDoctor("DR-ZERO-REV-NULL-FIXED", [makeDfContract({ revenue_satang: 0, fixed_satang: null, doctor_share_satang: 0 })]),
        makeDfDoctor("DR-FIXED-NULL-SHARE", [makeDfContract({ revenue_satang: 0, fixed_satang: 15_000_000, doctor_share_satang: null })]),
        makeDfDoctor("DR-NULL-HELD-ZERO-ACCRUED", [makeDfContract({ held_insurance_satang: null, accrued_satang: 0 })]),
        makeDfDoctor("DR-NO-CONTRACTS", []),
        makeDfDoctor("DR-ZERO-SHARE", [makeDfContract({ revenue_satang: 100_000, doctor_share_satang: 0 })]),
        makeDfDoctor("DR-ALL-ZERO", [makeDfContract({ revenue_satang: 0, fixed_satang: 0, doctor_share_satang: 0 })]),
        makeDfDoctor("DR-FIXED-OK", [makeDfContract({ income_type: "40(1)", revenue_satang: 0, fixed_satang: 15_000_000, doctor_share_satang: 0 })]),
      ],
    };
    const view = await mount(<DoctorFeePanel df={df} period="2026-12" source="live" />);
    expect(sent).toHaveLength(0);
    const buttons = all(byTestId(view, "df-physicians")!, "BUTTON");
    const inputs = all(view, "INPUT");
    const vals = () => inputs.map(inputVal);

    await fire(buttons[0], "onClick");
    expect(sent).toHaveLength(0);
    expect(vals()).toEqual(["", "", "0.00", "0.00"]);

    await fire(buttons[1], "onClick");
    expect(sent).toHaveLength(0);
    await fire(all(view, "FORM")[0], "onSubmit");
    expect(sent).toHaveLength(0);
    expect(vals()).toEqual(["", "", "0.00", "0.00"]);

    await fire(buttons[2], "onClick");
    expect(sent).toHaveLength(0);
    expect(vals()).toEqual(["1,000.00", "", "0.00", "0.00"]);

    await fire(buttons[3], "onClick");
    expect(sent).toHaveLength(0);
    expect(vals()).toEqual(["1,000.00", "100.00", "", "0.00"]);

    await fire(buttons[4], "onClick");
    expect(sent).toHaveLength(0);
    expect(vals()).toEqual(["", "", "0.00", "0.00"]);

    await fire(buttons[5], "onClick");
    expect(sent).toHaveLength(0);
    expect(vals()).toEqual(["150,000.00", "", "0.00", "0.00"]);

    await fire(buttons[6], "onClick");
    expect(sent).toHaveLength(0);
    expect(vals()).toEqual(["1,000.00", "100.00", "0.00", ""]);

    await fire(buttons[7], "onClick");
    expect(sent).toHaveLength(0);
    expect(vals()).toEqual(["", "", "", ""]);
    expect(byTestId(view, "df-tawi50")!.textContent).not.toContain("พร้อมจ่ายทั้งจำนวน");

    // Positive controls: valid 0 values and fixed pay still fill and submit cleanly.
    await fire(buttons[8], "onClick");
    expect(sent).toHaveLength(0);
    await fire(all(view, "FORM")[0], "onSubmit");
    expect(sent).toHaveLength(1);
    expect(vals()).toEqual(["1,000.00", "0.00", "0.00", "0.00"]);
    expect(sent[0].doctors[0].contracts[0].tiers).toEqual([{ up_to_satang: 0, doctor_bps: 0 }]);

    await fire(buttons[9], "onClick");
    expect(sent).toHaveLength(1);
    await fire(all(view, "FORM")[0], "onSubmit");
    expect(sent).toHaveLength(2);
    expect(vals()).toEqual(["0.00", "70.00", "0.00", "0.00"]);

    await fire(buttons[10], "onClick");
    expect(sent).toHaveLength(2);
    await fire(all(view, "FORM")[0], "onSubmit");
    expect(sent).toHaveLength(3);
    expect(vals()).toEqual(["150,000.00", "100.00", "0.00", "0.00"]);
  });

  it("opens biomed asset record view with em-dash for null work orders/book value and preserves real 0", async () => {
    const proto = FakeElement.prototype as unknown as { showModal?: () => void; close?: () => void };
    const prevShow = proto.showModal;
    const prevClose = proto.close;
    proto.showModal = () => {};
    proto.close = () => {};
    try {
      const assets: BiomedAsset[] = [
        {
          entity_id: "DGH9",
          asset_tag: "BME-NULL",
          device: { th: "เครื่องตรวจ null", en: "Null device" },
          cost_center: "ICU",
          status: "IN_SERVICE",
          pm_due_date: "2027-01-10",
          calibration_due_date: "2027-02-10",
          open_work_orders: null as unknown as number,
          book_value_satang: null as unknown as number,
        },
        {
          entity_id: "DGH9",
          asset_tag: "BME-ZERO",
          device: { th: "เครื่องตรวจ 0", en: "Zero device" },
          cost_center: "ICU",
          status: "IN_SERVICE",
          pm_due_date: "2027-01-10",
          calibration_due_date: "2027-02-10",
          open_work_orders: 0,
          book_value_satang: 0,
        },
      ];
      const view = await mount(
        <PharmacyBiomedPanel
          pharmacy={{ lots: 0, stock_levels: [], expiry_alerts: [], recalls: [], cold_chain_alerts: [] }}
          assets={assets}
          asOf="2026-12-13"
          demoAssets={true}
        />,
      );
      const table = byTestId(view, "cmms-assets")!;
      const rows = all(table, "TR").filter((n) => n.getAttribute("data-opens") !== null);
      expect(rows).toHaveLength(2);

      const readFields = () => {
        const dialog = byTestId(view, "record-view")!;
        const dts = all(dialog, "DT").map((n) => n.textContent);
        const dds = all(dialog, "DD").map((n) => n.textContent);
        return Object.fromEntries(dts.map((k, i) => [k, dds[i]]));
      };

      await fire(rows[0], "onClick", { closest: () => null });
      const nullFields = readFields();
      expect(nullFields["ใบสั่งงาน"]).toBe("—");
      expect(nullFields["มูลค่าตามบัญชี (บาท)"]).toBe("—");

      await fire(rows[1], "onClick", { closest: () => null });
      const zeroFields = readFields();
      expect(zeroFields["ใบสั่งงาน"]).toBe("0");
      expect(zeroFields["มูลค่าตามบัญชี (บาท)"]).toBe("0.00");
    } finally {
      proto.showModal = prevShow;
      proto.close = prevClose;
    }
  });
});
