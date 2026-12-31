import { readFileSync } from "node:fs";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createMemoryHistory, createRootRoute, createRouter, RouterProvider } from "@tanstack/react-router";
import type { ReactNode } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it, vi } from "vitest";
import { AuthContext, type SessionInfo } from "../components/AuthGate";
import { DoctorFeePanel } from "../components/hospital/DoctorFeePanel";
import { DoctorFeeStatementForm, LongstayWorkflowForms, PharmacyDispenseForm, VATPeriodForm } from "../components/hospital/HospitalWorkflowForms";
import { PharmacyBiomedPanel } from "../components/hospital/PharmacyBiomedPanel";
import type { BiomedAsset } from "../components/hospital/engine";
import type { DfResult, PharmacySummary, ScopedHospitalOverview } from "../lib/hospitalApi";
import { menuEntries } from "../lib/menu";
import { buildAccess } from "../lib/access";
import { I18nProvider } from "../lib/i18n";
import { DeskEntry, HospitalDeskPage } from "../routes/commercial/HospitalDeskPage";

async function renderInRouter(node: ReactNode) {
  const router = createRouter({ routeTree: createRootRoute({ component: () => node }), history: createMemoryHistory({ initialEntries: ["/clinic"] }) });
  await router.load();
  return renderToStaticMarkup(<RouterProvider router={router} />);
}

describe("hospital desk", () => {
  // 3D clinic zone opens /clinic; a clinic:access holder without the desk role (a nurse) got 403 from the queue read.
  it("shows a Thai no-access state and sends no queue request without the desk gate", async () => {
    const fetchSpy = vi.spyOn(globalThis, "fetch").mockRejectedValue(new Error("unexpected request"));
    try {
      const render = async (session: SessionInfo) => {
        const client = new QueryClient();
        const html = await renderInRouter(<QueryClientProvider client={client}><I18nProvider>
          <AuthContext.Provider value={{ status: "authenticated", ready: true, session, signOut: async () => {}, landing: false, clearLanding: () => {} }}>
            <HospitalDeskPage />
          </AuthContext.Provider></I18nProvider></QueryClientProvider>);
        await client.refetchQueries();
        // A static render subscribes no observer, so read the option the page gave its one queue query.
        const queries = client.getQueryCache().findAll({ queryKey: ["hospital-desk"] });
        expect(queries).toHaveLength(1);
        return { html, enabled: (queries[0].options as { enabled?: unknown }).enabled };
      };
      const nurse = await render({ authenticated: true, hospital: true, email: "nurseb1@example.com", roles: ["member", "nurse"], permissions: ["clinic:access"] });
      expect(nurse.html).toContain("ไม่มีสิทธิ์เปิดคิว");
      expect(nurse.enabled).toBe(false);
      expect(fetchSpy).not.toHaveBeenCalled();

      const desk = await render({ authenticated: true, hospital: true, email: "desk@example.com", roles: ["member", "pos_clinic_desk"], permissions: ["clinic:access"] });
      expect(desk.html).not.toContain("ไม่มีสิทธิ์เปิดคิว");
      expect(desk.enabled).toBe(true);
    } finally {
      fetchSpy.mockRestore();
    }
  });

  // T7: the review step must not widen who sees a hospital write form, nor send anything on render.
  it("hides each hospital write form without its grant and renders granted ones for local checks", () => {
    const fetchSpy = vi.spyOn(globalThis, "fetch").mockRejectedValue(new Error("unexpected request"));
    const overview = {
      as_of: "2026-12-12",
      workflow_records: [
        { kind: "longstay", ref: "LS-1", status: "active", total_satang: 0, tax_satang: 0 },
        { kind: "amortise", ref: "LS-1:2026-11", status: "posted", total_satang: 0, tax_satang: 0 },
      ],
      pharmacy: { real_stock: false, stock_levels: [{ drug_code: "100000000000000000000001", name: "Example tablet", pack_unit: "box", base_unit: "tab", qty_base: 5 }] },
    } as unknown as ScopedHospitalOverview;
    const render = (permissions: string[]) => renderToStaticMarkup(<QueryClientProvider client={new QueryClient()}><I18nProvider>
      <AuthContext.Provider value={{ status: "authenticated", ready: true, session: { authenticated: true, hospital: true, email: "w@example.com", roles: ["member"], permissions }, signOut: async () => {}, landing: false, clearLanding: () => {} }}>
        <DoctorFeeStatementForm overview={overview} /><VATPeriodForm overview={overview} />
        <PharmacyDispenseForm overview={overview} /><LongstayWorkflowForms overview={overview} />
      </AuthContext.Provider></I18nProvider></QueryClientProvider>);
    try {
      const reader = render(["doctor_fees:access", "mixed_vat:access", "pharmacy_stock:access", "longstay:access"]);
      expect(reader).not.toContain("<form");
      const ids = ["save-doctor-fee", "save-vat-period", "save-pharmacy-dispense", "save-longstay-contract", "amortise-longstay", "void-longstay-amortisation"];
      const writer = render(["doctor_fees:access", "mixed_vat:access", "pharmacy_stock:access", "longstay:access", "doctor_fees:create", "mixed_vat:create", "pharmacy_stock:edit", "longstay:create", "longstay:edit", "longstay:approve"]);
      for (const id of ids) expect(writer).toMatch(new RegExp(`<form[^>]*data-testid="${id}"[^>]*novalidate`, "i"));
      const vatOnly = render(["mixed_vat:access", "mixed_vat:create"]);
      expect(vatOnly.match(/<form/g)).toHaveLength(1);
      expect(vatOnly).not.toMatch(/<input[^>]*type="number"/);
      expect(fetchSpy).not.toHaveBeenCalled();
    } finally {
      fetchSpy.mockRestore();
    }
  });

  it("requires an explicit queue grant for owners with a permission list, separately from charts", () => {
    for (const role of ["owner", "admin"]) {
      const charts = buildAccess({ role, hospital: true, permissions: ["records:access"] });
      expect(charts.canPath("/clinic?queue_ref=example")).toBe(false);
      expect(charts.canPath("/clinic-charts")).toBe(true);
      expect(charts.desk).toBe(false);
      expect(menuEntries(role, charts).map(e => e.to)).not.toContain("/clinic");
      const both = buildAccess({ role, hospital: true, permissions: ["clinic:access", "records:access"] });
      expect(both.canPath("/clinic")).toBe(true);
      expect(both.desk).toBe(true);
      expect(menuEntries(role, both).map(e => e.to)).toContain("/clinic");
      expect(buildAccess({ role, hospital: true }).canPath("/clinic")).toBe(true);
      expect(buildAccess({ role }).canPath("/clinic")).toBe(false);
    }
    expect(buildAccess({ role: "member", hospital: true, permissions: [] }).canPath("/clinic")).toBe(false);
    expect(buildAccess({ role: "pos_clinic_desk", hospital: true, permissions: ["clinic:access"] }).desk).toBe(true);
    expect(buildAccess({ role: "pos_clinic_desk", permissions: ["clinic:access"] }).desk).toBe(false);
    expect(buildAccess(null).desk).toBe(false);
  });

  it("uses separate grants for administrative queue and chart routes", () => {
    const desk = buildAccess({ hospital: true, permissions: ["clinic:access"] });
    const charts = buildAccess({ hospital: true, permissions: ["records:access"] });
    expect(desk.canPath("/clinic?queue_ref=example")).toBe(true);
    expect(desk.canPath("/clinic-charts")).toBe(false);
    expect(charts.canPath("/clinic")).toBe(false);
    expect(charts.canPath("/clinic-charts")).toBe(true);
  });

  it("lists a short queue number, never the stored reference, and only administrative fields", async () => {
    const entry = {
      queue_ref: "fixture-ref", scheduled_at: "2026-12-03T04:25:00Z",
      destination: "Reception", status: "booked", patient_name: "Hidden clinical field",
    };
    for (const locale of ["th", "en"] as const) {
      const listed = await renderInRouter(<DeskEntry entry={entry} locale={locale} number={3} />);
      const opened = renderToStaticMarkup(<DeskEntry entry={entry} locale={locale} />);
      expect(listed.match(/<dt\b/g)).toHaveLength(4);
      expect(opened.match(/<dt\b/g)).toHaveLength(3);
      expect(listed.replace(/<[^>]*>/g, "")).toContain(locale === "th" ? "คิวที่3" : "Queue no.3");
      expect(listed).toContain('href="/clinic?queue_ref=fixture-ref"');
      for (const html of [listed, opened]) {
        for (const value of ["11:25", "Reception", locale === "th" ? "จองแล้ว" : "Booked"]) {
          expect(html).toContain(value);
        }
        expect(html.replace(/<[^>]*>/g, "")).not.toContain("fixture-ref");
        expect(html).not.toContain(entry.patient_name);
      }
    }
  });

  it("keeps .hx-figures responsive on narrow containers with tabular wrapping figures", () => {
    const css = readFileSync(new URL("../components/hospital/hospital.css", import.meta.url), "utf8");
    const block = (selector: string) => {
      const start = css.indexOf(`${selector} {`);
      expect(start).toBeGreaterThan(-1);
      return css.slice(start, css.indexOf("}", start));
    };
    const grid = block(".hx-figures");
    expect(grid).toMatch(/grid-template-columns:\s*repeat\(auto-fit,\s*minmax\(min\(170px,\s*100%\),\s*1fr\)\)/);
    expect(grid).not.toMatch(/minmax\(\s*170px\b/);
    expect(block(".hx-figures > div")).toMatch(/min-width:\s*0/);
    const dd = block(".hx-figures dd");
    expect(dd).toMatch(/font-variant-numeric:\s*tabular-nums/);
    expect(dd).toMatch(/overflow-wrap:\s*anywhere/);
  });

  it("renders PharmacyBiomedPanel null/missing stock value as em-dash while keeping real 0 as ฿0.00", () => {
    const row = (drug_code: string, value_satang?: number | null) => ({
      drug_code,
      name: `Drug ${drug_code}`,
      pack_unit: "box",
      base_unit: "tab",
      base_per_pack: 10,
      qty_base: 10,
      packs: 1,
      loose_base: 0,
      ...(value_satang === undefined ? {} : { value_satang: value_satang as number }),
    });
    const renderPharmacy = (stock_levels: PharmacySummary["stock_levels"]) =>
      renderToStaticMarkup(
        <I18nProvider>
          <PharmacyBiomedPanel
            pharmacy={{ lots: stock_levels.length, stock_levels, expiry_alerts: [], recalls: [], cold_chain_alerts: [] }}
            assets={[]}
            asOf="2026-12-13"
            demoAssets={false}
          />
        </I18nProvider>,
      );

    const withNull = renderPharmacy([row("100000000000000000000001", null)]);
    expect(withNull).toMatch(/มูลค่าคลังยาคงเหลือ<\/dt><dd[^>]*>—/);
    expect(withNull).not.toContain("฿0.00");
    expect(withNull).toMatch(/<table[^>]*data-testid="pharmacy-stock"[\s\S]*?>—<\/td>/);

    const omitted = renderPharmacy([row("100000000000000000000002")]);
    expect(omitted).toMatch(/มูลค่าคลังยาคงเหลือ<\/dt><dd[^>]*>—/);
    expect(omitted).not.toContain("฿0.00");

    const zero = renderPharmacy([row("100000000000000000000003", 0)]);
    expect(zero).toMatch(/มูลค่าคลังยาคงเหลือ<\/dt><dd[^>]*>฿0\.00/);
    expect(zero).toMatch(/<table[^>]*data-testid="pharmacy-stock"[\s\S]*?>0\.00<\/td>/);

    const mixed = renderPharmacy([row("100000000000000000000004", 10000), row("100000000000000000000005", null)]);
    expect(mixed).toMatch(/มูลค่าคลังยาคงเหลือ<\/dt><dd[^>]*>—/);
    expect(mixed).toContain(">100.00</td>");
    expect(mixed).toContain(">—</td>");
  });

  it("renders null/malformed cold-chain temperatures, duration, and readings as em-dash while keeping real 0", () => {
    const renderCold = (cold_chain_alerts: PharmacySummary["cold_chain_alerts"]) =>
      renderToStaticMarkup(
        <I18nProvider>
          <PharmacyBiomedPanel
            pharmacy={{ lots: 0, stock_levels: [], expiry_alerts: [], recalls: [], cold_chain_alerts }}
            assets={[]}
            asOf="2026-12-13"
            demoAssets={false}
          />
        </I18nProvider>,
      );

    const bothNull = renderCold([
      {
        location: "FRIDGE-NULL",
        started_at: "2026-12-13T01:00:00Z",
        ended_at: "2026-12-13T01:30:00Z",
        duration_seconds: null as unknown as number,
        min_milli_c: null as unknown as number,
        max_milli_c: null as unknown as number,
        readings: null as unknown as number,
        open: true,
      },
    ]);
    expect(bothNull).not.toContain("0.0 °C");
    expect(bothNull).not.toContain("0 min");
    expect(bothNull).not.toContain("null ครั้ง");
    expect(bothNull).toContain("— ครั้งที่อ่านเกินช่วง");
    expect(bothNull).toMatch(/<td class="tabular-nums">—<\/td><td class="hx-num tabular-nums">—<\/td>/);

    const malformed = renderCold([
      {
        location: "FRIDGE-BAD",
        started_at: "2026-12-13T02:00:00Z",
        ended_at: "2026-12-13T02:30:00Z",
        duration_seconds: -60,
        min_milli_c: Number.NaN,
        max_milli_c: undefined as unknown as number,
        readings: -2,
        open: false,
      },
    ]);
    expect(malformed).not.toContain("NaN");
    expect(malformed).not.toContain("-1 min");
    expect(malformed).toContain("— ครั้งที่อ่านเกินช่วง");
    expect(malformed).toMatch(/<td class="tabular-nums">—<\/td><td class="hx-num tabular-nums">—<\/td>/);

    const partial = renderCold([
      {
        location: "FRIDGE-HALF-LO",
        started_at: "2026-12-13T03:00:00Z",
        ended_at: "2026-12-13T03:05:00Z",
        duration_seconds: 90,
        min_milli_c: null as unknown as number,
        max_milli_c: 9100,
        readings: 2,
        open: true,
      },
      {
        location: "FRIDGE-HALF-HI",
        started_at: "2026-12-13T04:00:00Z",
        ended_at: "2026-12-13T04:05:00Z",
        duration_seconds: 0,
        min_milli_c: 0,
        max_milli_c: null as unknown as number,
        readings: 0,
        open: false,
      },
    ]);
    expect(partial).toContain(">— – 9.1 °C</td><td class=\"hx-num tabular-nums\">2 min</td>");
    expect(partial).toContain(">0.0 °C – —</td><td class=\"hx-num tabular-nums\">0 min</td>");
    expect(partial).toContain("0 ครั้งที่อ่านเกินช่วง");

    const realZeroAndNeg = renderCold([
      {
        location: "FRIDGE-ZERO",
        started_at: "2026-12-13T05:00:00Z",
        ended_at: "2026-12-13T05:00:00Z",
        duration_seconds: 0,
        min_milli_c: 0,
        max_milli_c: 0,
        readings: 0,
        open: false,
      },
      {
        location: "FRIDGE-NEG",
        started_at: "2026-12-13T06:00:00Z",
        ended_at: "2026-12-13T06:30:00Z",
        duration_seconds: 1800,
        min_milli_c: -500,
        max_milli_c: 8400,
        readings: 4,
        open: true,
      },
    ]);
    expect(realZeroAndNeg).toContain(">0.0 °C – 0.0 °C</td><td class=\"hx-num tabular-nums\">0 min</td>");
    expect(realZeroAndNeg).toContain(">−0.5 °C – 8.4 °C</td><td class=\"hx-num tabular-nums\">30 min</td>");
  });

  it("renders demo asset null/malformed book value and work orders as em-dash while preserving real 0", () => {
    const asset = (tag: string, open_work_orders: unknown, book_value_satang: unknown): BiomedAsset => ({
      entity_id: "DGH9",
      asset_tag: tag,
      device: { th: `เครื่อง ${tag}`, en: `Device ${tag}` },
      cost_center: "ICU",
      status: "IN_SERVICE",
      pm_due_date: "2027-01-10",
      calibration_due_date: "2027-02-10",
      open_work_orders: open_work_orders as number,
      book_value_satang: book_value_satang as number,
    });
    const renderAssets = (assets: BiomedAsset[], demoAssets = true) =>
      renderToStaticMarkup(
        <I18nProvider>
          <PharmacyBiomedPanel
            pharmacy={{ lots: 0, stock_levels: [], expiry_alerts: [], recalls: [], cold_chain_alerts: [] }}
            assets={assets}
            asOf="2026-12-13"
            demoAssets={demoAssets}
          />
        </I18nProvider>,
      );

    const allNull = renderAssets([asset("BME-NULL", null, null)]);
    expect(allNull).toMatch(/ใบสั่งงานซ่อมเครื่องมือแพทย์<\/dt><dd[^>]*>—<small>/);
    expect(allNull).not.toContain(">0.00</td>");
    expect(allNull).toMatch(/BME-NULL[\s\S]*?<td class="hx-num tabular-nums">—<\/td><td class="hx-num tabular-nums">—<\/td>/);

    const mixedNull = renderAssets([asset("BME-OK", 2, 115_000_000), asset("BME-MISS", null, undefined)]);
    expect(mixedNull).toMatch(/ใบสั่งงานซ่อมเครื่องมือแพทย์<\/dt><dd[^>]*>—<small>/);
    expect(mixedNull).toMatch(/BME-OK[\s\S]*?<td class="hx-num tabular-nums">2<\/td><td class="hx-num tabular-nums">1,150,000\.00<\/td>/);
    expect(mixedNull).toMatch(/BME-MISS[\s\S]*?<td class="hx-num tabular-nums">—<\/td><td class="hx-num tabular-nums">—<\/td>/);

    const negativeCancel = renderAssets([asset("BME-NEG", -1, 100_000), asset("BME-POS", 1, 200_000)]);
    expect(negativeCancel).toMatch(/ใบสั่งงานซ่อมเครื่องมือแพทย์<\/dt><dd[^>]*>—<small>/);
    expect(negativeCancel).toMatch(/BME-NEG[\s\S]*?<td class="hx-num tabular-nums">—<\/td><td class="hx-num tabular-nums">1,000\.00<\/td>/);

    const realZero = renderAssets([asset("BME-ZERO", 0, 0)]);
    expect(realZero).toMatch(/ใบสั่งงานซ่อมเครื่องมือแพทย์<\/dt><dd[^>]*>0<small>/);
    expect(realZero).toMatch(/BME-ZERO[\s\S]*?<td class="hx-num tabular-nums">0<\/td><td class="hx-num tabular-nums">0\.00<\/td>/);

    const validSum = renderAssets([asset("BME-1", 2, 100_000), asset("BME-2", 3, 0)]);
    expect(validSum).toMatch(/ใบสั่งงานซ่อมเครื่องมือแพทย์<\/dt><dd[^>]*>5<small>/);
    expect(validSum).toContain(">1,000.00</td>");
    expect(validSum).toContain(">0.00</td>");

    const notDemo = renderAssets([asset("BME-1", 2, 100_000)], false);
    expect(notDemo).toMatch(/ใบสั่งงานซ่อมเครื่องมือแพทย์<\/dt><dd[^>]*>—<small>/);
    expect(notDemo).not.toContain('data-testid="cmms-assets"');

    const nullQtyAndDays = renderToStaticMarkup(
      <I18nProvider>
        <PharmacyBiomedPanel
          pharmacy={{
            lots: null as unknown as number,
            stock_levels: [
              { drug_code: "100000000000000000000099", name: "Null qty", pack_unit: "box", base_unit: "tab", base_per_pack: 10, qty_base: null as unknown as number, packs: null as unknown as number, loose_base: null as unknown as number, value_satang: 0 },
              { drug_code: "100000000000000000000097", name: "Null loose", pack_unit: "box", base_unit: "tab", base_per_pack: 10, qty_base: 10, packs: 1, loose_base: null as unknown as number, value_satang: 0 },
              { drug_code: "100000000000000000000098", name: "Zero qty", pack_unit: "box", base_unit: "tab", base_per_pack: 10, qty_base: 0, packs: 0, loose_base: 0, value_satang: 0 },
            ],
            expiry_alerts: [
              { lot_no: "LOT-NULL", drug_code: "100000000000000000000099", location: "MAIN", expiry: "2027-01-01", days_left: null as unknown as number, qty_base: null as unknown as number, expired: false, status: "AVAILABLE" },
              { lot_no: "LOT-ZERO", drug_code: "100000000000000000000098", location: "MAIN", expiry: "2026-12-13", days_left: 0, qty_base: 0, expired: false, status: "AVAILABLE" },
            ],
            recalls: [{ lot_no: "LOT-R", drug_code: "100000000000000000000099", quarantined_qty_base: null as unknown as number, issued_qty_base: 0, issued: [{ encounter_ref: "ENC-1", qty_base: null as unknown as number }] }],
            cold_chain_alerts: [],
          }}
          assets={[]}
          asOf="2026-12-13"
          demoAssets={false}
        />
      </I18nProvider>,
    );
    expect(nullQtyAndDays).toContain("— ล็อต");
    expect(nullQtyAndDays).not.toContain("null วัน");
    expect(nullQtyAndDays).toMatch(/Null qty[\s\S]*?<td class="hx-num tabular-nums">—<\/td><td class="hx-num tabular-nums">—<\/td><td class="hx-num tabular-nums">0\.00<\/td>/);
    expect(nullQtyAndDays).toMatch(/Null loose[\s\S]*?<td class="hx-num tabular-nums">—<\/td><td class="hx-num tabular-nums">10 tab<\/td>/);
    expect(nullQtyAndDays).toMatch(/Zero qty[\s\S]*?<td class="hx-num tabular-nums">0 box<\/td><td class="hx-num tabular-nums">0 tab<\/td><td class="hx-num tabular-nums">0\.00<\/td>/);
    expect(nullQtyAndDays).toMatch(/LOT-NULL[\s\S]*?<span class="hx-sub">—<\/span>[\s\S]*?>—<\/td>[\s\S]*?หมดอายุภายใน 90 วัน/);
    expect(nullQtyAndDays).toMatch(/LOT-ZERO[\s\S]*?<span class="hx-sub">อีก 0 วัน<\/span>[\s\S]*?>0<\/td>[\s\S]*?หมดอายุภายใน 30 วัน/);
    expect(nullQtyAndDays).toContain("กักคงคลัง — หน่วย · จ่ายออกแล้ว 0 หน่วย");
    expect(nullQtyAndDays).toMatch(/ENC-1<\/th><td class="hx-num tabular-nums">—<\/td>/);
  });

  it("handles null or missing DoctorFeePanel held/accrued fields safely while preserving 0 and positive sums", () => {
    const renderDf = (held_insurance_satang: number | null | undefined, accrued_satang: number | null | undefined) => {
      const df: DfResult = {
        period: "2026-12",
        totals: [],
        doctors: [
          {
            doctor_ref: "DR-1",
            payee_kind: "INDIVIDUAL",
            payable_gross_satang: 100_000,
            wht_satang: 3_000,
            net_payable_satang: 97_000,
            contracts: [
              {
                income_type: "40(6)",
                revenue_satang: 100_000,
                doctor_share_satang: 100_000,
                hospital_share_satang: 0,
                accrued_satang: accrued_satang as number,
                held_insurance_satang: held_insurance_satang as number,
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
              },
            ],
            tawi_50: {
              doctor_ref: "DR-1",
              period: "2026-12",
              rows: [{ item: "5", income_type: "40(6)", wht_form: "PND.3", income_satang: 100_000, wht_satang: 3_000 }],
              total_income_satang: 100_000,
              total_wht_satang: 3_000,
            },
          },
        ],
      };
      return renderToStaticMarkup(
        <QueryClientProvider client={new QueryClient()}>
          <I18nProvider>
            <DoctorFeePanel df={df} period="2026-12" source="demo" />
          </I18nProvider>
        </QueryClientProvider>,
      );
    };

    const bothNull = renderDf(null, null);
    expect(bothNull).toMatch(/สถานะ<\/dt><dd>—<\/dd>/);
    expect(bothNull).not.toContain("พร้อมจ่ายทั้งจำนวน");

    const missingWithPositive = renderDf(undefined, 50_000);
    expect(missingWithPositive).toMatch(/สถานะ<\/dt><dd>—<\/dd>/);
    expect(missingWithPositive).not.toContain("พร้อมจ่ายทั้งจำนวน");

    const realZero = renderDf(0, 0);
    expect(realZero).toContain("พร้อมจ่ายทั้งจำนวน");

    const positiveHeld = renderDf(25_000, 0);
    expect(positiveHeld).toContain("จ่ายเฉพาะส่วนที่เก็บเงินแล้ว ที่เหลือรอเก็บ");

    const negativeCancel = renderDf(-100, 100);
    expect(negativeCancel).toMatch(/สถานะ<\/dt><dd>—<\/dd>/);
    expect(negativeCancel).not.toContain("พร้อมจ่ายทั้งจำนวน");

    const negativeOnly = renderDf(-100, 0);
    expect(negativeOnly).toMatch(/สถานะ<\/dt><dd>—<\/dd>/);
    expect(negativeOnly).not.toContain("พร้อมจ่ายทั้งจำนวน");

    const emptyContracts = renderToStaticMarkup(
      <QueryClientProvider client={new QueryClient()}>
        <I18nProvider>
          <DoctorFeePanel
            df={{
              period: "2026-12",
              totals: [],
              doctors: [
                {
                  doctor_ref: "DR-EMPTY",
                  payee_kind: "INDIVIDUAL",
                  payable_gross_satang: 0,
                  wht_satang: 0,
                  net_payable_satang: 0,
                  contracts: [],
                  tawi_50: { doctor_ref: "DR-EMPTY", period: "2026-12", rows: [], total_income_satang: 0, total_wht_satang: 0 },
                },
              ],
            }}
            period="2026-12"
            source="demo"
          />
        </I18nProvider>
      </QueryClientProvider>,
    );
    expect(emptyContracts).toMatch(/สถานะ<\/dt><dd>—<\/dd>/);
    expect(emptyContracts).not.toContain("พร้อมจ่ายทั้งจำนวน");
  });

  it("renders saved workflow records with null total_satang as em-dash while keeping real 0 as ฿0.00", () => {
    const overview = {
      as_of: "2026-12-13",
      workflow_records: [
        { kind: "doctor_fee", ref: "DF-NULL", status: "posted", total_satang: null, tax_satang: 0 },
        { kind: "doctor_fee", ref: "DF-ZERO", status: "posted", total_satang: 0, tax_satang: 0 },
      ],
    } as unknown as ScopedHospitalOverview;
    const html = renderToStaticMarkup(
      <QueryClientProvider client={new QueryClient()}>
        <I18nProvider>
          <AuthContext.Provider value={{ status: "authenticated", ready: true, session: { authenticated: true, hospital: true, email: "w@example.com", roles: ["member"], permissions: ["doctor_fees:access"] }, signOut: async () => {}, landing: false, clearLanding: () => {} }}>
            <DoctorFeeStatementForm overview={overview} />
          </AuthContext.Provider>
        </I18nProvider>
      </QueryClientProvider>,
    );
    expect(html).toContain("DF-NULL · posted · —");
    expect(html).toContain("DF-ZERO · posted · ฿0.00");
  });
});
