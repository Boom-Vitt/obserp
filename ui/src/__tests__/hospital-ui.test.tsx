import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { DoctorFeePanel } from "../components/hospital/DoctorFeePanel";
import { demoBiomedAssets, demoOverview, sampleMessages, scopeEntity } from "../components/hospital/fixtures";
import { LongstayPanel } from "../components/hospital/LongstayPanel";
import { MixedVatPanel } from "../components/hospital/MixedVatPanel";
import { alertCount, PharmacyBiomedPanel } from "../components/hospital/PharmacyBiomedPanel";
import { TieOutPanel } from "../components/hospital/TieOutPanel";
import { I18nProvider } from "../lib/i18n";
import { AuthContext } from "../components/AuthGate";
import { HospitalPage } from "../routes/hospital";
import { HospitalUnavailableError } from "../components/hospital/source";
import { HospitalAuthError } from "../lib/hospitalApi";
import { fmtBaht, fmtDate, sumSatang } from "../components/hospital/ui";
import { formatDateValue } from "../lib/labels";
import { MobileInvoiceList } from "../components/finance/MobileInvoiceList";

const render = (node: ReactNode) =>
  renderToStaticMarkup(
    <QueryClientProvider client={new QueryClient()}>
      <I18nProvider>{node}</I18nProvider>
    </QueryClientProvider>,
  );

const overview = demoOverview();
const biomed = demoBiomedAssets(overview.as_of);

describe("/hospital panels render the Go demo fixtures", () => {
  it("shows ฿0.00 variance, consolidated day totals, and all 9 entities on the tie-out panel", () => {
    const html = render(
      <TieOutPanel
        entity={overview.consolidated}
        entities={overview.entities}
        samples={sampleMessages(overview.sample_hl7, overview.as_of)}
        asOf={overview.as_of}
        loadedSample={() => null}
        log={[]}
        onIngest={async () => undefined}
        isPending={false}
        error={null}
      />,
    );
    expect(html).toMatch(/data-testid="tieout-variance">฿0\.00</);
    expect(html).toContain("ยอด HIS ตรงกับ GL พอดี");
    expect(html).not.toContain("สตางค์");
    expect(html).toMatch(/data-testid="tieout-his">฿46,243,196\.86</);
    expect(html).toMatch(/data-testid="tieout-gl">฿46,243,196\.86</);
    expect(html).toMatch(/data-testid="ipd-wip">฿19,339,334\.45/);
    for (const entity of overview.entities) {
      expect(html).toContain(entity.name_th ?? entity.id);
    }
    expect(html).toContain("DFT^P03");
  });

  it("turns the variance critical when HIS and GL disagree", () => {
    const off = {
      ...overview.consolidated,
      tie_out: {
        ...overview.consolidated.tie_out,
        erp_gl_satang: overview.consolidated.tie_out.erp_gl_satang - 125,
        diff_satang: 125,
        tied: false,
      },
    };
    const html = render(
      <TieOutPanel
        entity={off}
        entities={[]}
        samples={sampleMessages(overview.sample_hl7, overview.as_of)}
        asOf={overview.as_of}
        loadedSample={() => null}
        log={[]}
        onIngest={async () => undefined}
        isPending={false}
        error={null}
      />,
    );
    expect(html).toMatch(/hx-variance-figure tabular-nums is-off" data-testid="tieout-variance">฿1\.25</);
    expect(html).toContain("ยอดไม่ตรงกัน ตรวจสอบก่อนปิดวัน");
  });

  it("lists each physician with income type, return, and draft Form 50 Tawi", () => {
    const html = render(<DoctorFeePanel df={overview.doctor_fees} period={overview.as_of.slice(0, 7)} source="demo" />);
    for (const d of overview.doctor_fees?.doctors ?? []) {
      expect(html).toContain(d.doctor_ref);
    }
    expect(html).toContain("ภ.ง.ด.53");
    expect(html).toContain("ภ.ง.ด.1");
    expect(html).toContain("ข้อ 5 เงินได้ที่หัก ณ ที่จ่ายตาม ม.3 เตรส");
    expect(html).toContain("฿252,000.00");
    expect(html).toContain("฿7,560.00");
  });

  it("reports the 90% rule outcome for DGH9, Longstay, and New Hospital", () => {
    const dgh9 = render(<MixedVatPanel entity={overview.entities[0]} entities={overview.entities} asOf={overview.as_of} source="demo" />);
    expect(dgh9).toMatch(/data-testid="vat-exempt-ratio">95\.23%</);
    expect(dgh9).toMatch(/data-testid="vat-rule">ไม่เครดิตภาษีซื้อส่วนกลาง</);

    const longstay = render(<MixedVatPanel entity={scopeEntity(overview, "longstay")} entities={overview.entities} asOf={overview.as_of} source="demo" />);
    expect(longstay).toMatch(/data-testid="vat-exempt-ratio">4\.04%</);
    expect(longstay).toMatch(/data-testid="vat-rule">เครดิตส่วนกลางทั้งจำนวน</);

    const newHosp = render(<MixedVatPanel entity={scopeEntity(overview, "new_hospital")} entities={overview.entities} asOf={overview.as_of} source="demo" />);
    expect(newHosp).toMatch(/data-testid="vat-exempt-ratio">58\.92%</);
    expect(newHosp).toMatch(/data-testid="vat-rule">เฉลี่ยตามสัดส่วน</);
  });

  it("flags pharmacy expiry, recall trace, cold-chain excursions, and biomed CMMS alerts", () => {
    const html = render(<PharmacyBiomedPanel pharmacy={overview.pharmacy} assets={biomed} asOf={overview.as_of} demoAssets={true} />);
    for (const text of [
      "ถูกเรียกคืน กักไว้",
      "หมดอายุแล้ว กักไว้",
      "หมดอายุภายใน 90 วัน",
      "AN261202-0002",
      "8.4 °C – 9.1 °C",
      "ระบบไม่ตัดสินว่ายาคงคุณภาพหรือต้องทำลาย",
      "หยุดใช้งาน รอซ่อม",
      "สอบเทียบเกินกำหนด",
    ]) {
      expect(html).toContain(text);
    }
    // 4 expiry alerts + 1 cold-chain alert; the built-in demo biomed assets are not the org's records and never count.
    expect(alertCount(overview.pharmacy)).toBe(5);
    expect(alertCount({ lots: 0, stock_levels: [], expiry_alerts: [], recalls: [], cold_chain_alerts: [] })).toBe(0);
  });

  it("shows Longstay unit-day occupancy, MRR, prorated invoices, and jump links", () => {
    const html = render(<LongstayPanel longstay={overview.longstay} jumps={<a href="/finance">ledger</a>} />);
    expect(html).toMatch(/data-testid="longstay-occupancy">63\.79%</);
    expect(html).toMatch(/data-testid="longstay-mrr">฿2,672,774\.20/);
    expect(html).toMatch(/data-testid="longstay-total">฿2,852,308\.40/);
    expect(html).toContain("LS-LSC-008-2026-12");
    expect(html).toContain("27/31");
    expect(html).toContain("เฉลี่ยรายวัน");
    expect(html).toContain('<a href="/finance">ledger</a>');
  });
});

// T13: every baht value a person reads carries ฿ (fmtMinor underneath), dates come from one UTC formatter.
describe("hospital and invoice numbers read as baht and Thai dates (T13)", () => {
  const bareBaht = (html: string) => html.match(/>\(?-?\d{1,3}(?:,\d{3})*\.\d{2}\)?</g) ?? [];
  const tieOut = (tie: Partial<typeof overview.consolidated.tie_out>) =>
    render(
      <TieOutPanel
        entity={{ ...overview.consolidated, tie_out: { ...overview.consolidated.tie_out, ...tie } }}
        entities={overview.entities}
        samples={sampleMessages(overview.sample_hl7, overview.as_of)}
        asOf={overview.as_of}
        loadedSample={() => null}
        log={[]}
        onIngest={async () => undefined}
        isPending={false}
        error={null}
      />,
    );

  it("fmtBaht adds ฿ to fmtMinor and keeps accounting parentheses", () => {
    expect(fmtBaht(1)).toBe("฿0.01");
    expect(fmtBaht(123450)).toBe("฿1,234.50");
    expect(fmtBaht(0)).toBe("฿0.00");
    expect(fmtBaht(-125)).toBe("฿(1.25)");
    expect(fmtBaht(4624319686)).toBe("฿46,243,196.86");
  });

  // Fix round 1: client sums past 2^53 lost satang, and fmtMinor(null) read as ฿0.00.
  it.each([
    [5n, "฿0.05"],
    [-125n, "฿(1.25)"],
    [48_000_000_000_000_012n, "฿480,000,000,000,000.12"],
    [Number.MAX_SAFE_INTEGER, "฿90,071,992,547,409.91"],
  ])("fmtBaht(%s) is exact: %s", (minor, text) => expect(fmtBaht(minor)).toBe(text));

  it.each([[null], [undefined], [Number.NaN], [1.5], ["700"], [2 ** 53], [-(2 ** 53)], [{}]])("fmtBaht(%s) is unknown, never ฿0.00", (bad) => {
    expect(fmtBaht(bad as never)).toBe("—");
  });

  it("sumSatang adds exactly in BigInt and turns unknown when any part is missing or malformed", () => {
    expect(sumSatang([4_000_000_000_000_001], 12)).toBe(48_000_000_000_000_012n);
    expect(sumSatang([Number.MAX_SAFE_INTEGER, 1, 1])).toBe(9_007_199_254_740_993n);
    expect(sumSatang([125], -1)).toBe(-125n);
    expect(sumSatang([])).toBe(0n);
    for (const bad of [null, undefined, 0.5, "7", 2 ** 53]) expect(sumSatang([700, bad as never])).toBeNull();
  });

  const MONTHLY = 4_000_000_000_000_001; // ฿40,000,000,000,000.01
  const lsInvoice = (ref: string, over: Partial<NonNullable<typeof overview.longstay>["invoices"][number]> = {}) => ({
    invoice_ref: ref, contract_ref: `C-${ref}`, unit_ref: "LS-01", package_code: "LS-SUITE", period: "2026-12",
    days_billed: 31, days_in_month: 31, vatable_satang: MONTHLY, exempt_satang: 0, vat_satang: 700, total_satang: MONTHLY + 700, ...over,
  });
  const longstayRun = (over: Partial<NonNullable<typeof overview.longstay>>) =>
    render(<LongstayPanel longstay={{ ...overview.longstay!, invoices: [lsInvoice("INV-1")], vatable_satang: MONTHLY, exempt_satang: 0, vat_satang: 700, total_satang: MONTHLY + 700, ...over }} jumps={null} />);

  it("Longstay annualises ฿40,000,000,000,000.01 a month to exactly ฿480,000,000,000,000.12", () => {
    const html = longstayRun({});
    expect(html).toContain("฿480,000,000,000,000.12");
    expect(html).not.toContain("฿480,000,000,000,000.20");
  });

  it("Longstay package and row sums past 2^53 keep every satang", () => {
    const html = longstayRun({ invoices: ["A", "B", "C"].map((r) => lsInvoice(r)), vatable_satang: 0 });
    expect(html).toContain("฿120,000,000,000,000.03"); // package VATable base: 3 × ฿40,000,000,000,000.01
    const row = longstayRun({ invoices: [lsInvoice("INV-1", { exempt_satang: 6_000_000_000_000_000 })] });
    expect(row).toContain("฿100,000,000,000,000.01"); // ex-VAT base cell: 10^16 + 1 satang
  });

  it("Longstay shows a malformed run VAT as unknown, never ฿0.00, while the invoice VAT stays ฿7.00", () => {
    const html = longstayRun({ vat_satang: null as never });
    expect(html).toMatch(/ภาษีขาย 7%<\/dt><dd class="tabular-nums">—</);
    expect(html).toMatch(/<tfoot><tr><th scope="row">รวมทั้งรอบ<\/th>(?:<td[^>]*>[^<]*<\/td>){3}<td class="hx-num tabular-nums">—<\/td>/); // run-total VAT cell
    expect(html).toContain("฿7.00");
    const pkg = longstayRun({ invoices: [lsInvoice("INV-1"), lsInvoice("INV-2", { vat_satang: null as never })] });
    expect(pkg.match(/<table[^>]*data-testid="longstay-packages"[\s\S]*?<\/tbody>/)?.[0]).toMatch(/>—</); // package VAT with an unknown part
    expect(longstayRun({ occupancy_bps: null as never })).toMatch(/data-testid="longstay-occupancy">—/);
    expect(longstayRun({ exempt_satang: undefined as never })).toMatch(/data-testid="longstay-mrr">—/);
  });

  it("DoctorFee totals turn unknown when one doctor's figure is missing, never a partial sum", () => {
    const df = overview.doctor_fees!;
    const html = render(<DoctorFeePanel df={{ ...df, doctors: df.doctors.map((d, i) => (i === 0 ? { ...d, wht_satang: null as never } : d)) }} period={overview.as_of.slice(0, 7)} source="demo" />);
    const foot = html.match(/<tfoot>[\s\S]*?<\/tfoot>/g)?.find((f) => f.includes("hx-num")) ?? "";
    expect(foot).toMatch(/>—</);
  });

  it.each([
    ["2026-12-12", "12 ธ.ค. 2569"],
    ["2026-11", "พ.ย. 2569"],
    ["2026-12-31", "31 ธ.ค. 2569"],
    ["2027-01-01", "1 ม.ค. 2570"],
  ])("dates %s as %s, the same as the shared label formatter", (iso, th) => {
    expect(fmtDate(iso, true)).toBe(th);
    expect(fmtDate(iso, true)).toBe(formatDateValue(iso, "th"));
    expect(fmtDate(iso, false)).toBe(formatDateValue(iso, "en"));
    expect(fmtDate(iso, true)).not.toMatch(/3112|\//);
  });

  it("tie-out shows ฿ cents, the Buddhist date, and a negative variance in parentheses with its alert", () => {
    const html = tieOut({
      business_date: "2026-12-12",
      tied: false,
      diff_satang: -125,
      by_payer: [{ payer_type: "SELF_PAY", his_satang: 123450, gl_satang: 123449, diff_satang: 1 }],
    });
    expect(html).toContain("12 ธ.ค. 2569");
    expect(html).toMatch(/>฿1,234\.50</);
    expect(html).toMatch(/>฿1,234\.49</);
    expect(html).toMatch(/>฿0\.01</);
    expect(html).toMatch(/hx-variance-figure tabular-nums is-off" data-testid="tieout-variance">฿\(1\.25\)</);
    expect(html).toContain("ยอดไม่ตรงกัน ตรวจสอบก่อนปิดวัน");
    expect(bareBaht(html)).toEqual([]);
  });

  it("no hospital panel shows a bare baht figure", () => {
    const panels = [
      tieOut({}),
      render(<DoctorFeePanel df={overview.doctor_fees} period={overview.as_of.slice(0, 7)} source="demo" />),
      ...[overview.entities[0], scopeEntity(overview, "longstay"), scopeEntity(overview, "new_hospital")].map((entity) =>
        render(<MixedVatPanel entity={entity} entities={overview.entities} asOf={overview.as_of} source="demo" />),
      ),
      render(<LongstayPanel longstay={overview.longstay} jumps={null} />),
    ];
    for (const html of panels) expect(bareBaht(html)).toEqual([]);
  });

  it("Longstay names the room and package in Thai, never the bare unit code", () => {
    const html = render(<LongstayPanel longstay={overview.longstay} jumps={null} />);
    expect(html).toContain("ห้อง LS-01");
    expect(html).toContain("แพ็กเกจ LS-SUITE");
    expect(html).toContain("วัน-ห้อง");
    expect(html).not.toContain("ยูนิต");
    expect(html).not.toMatch(/>LS-01 · /);
  });

  it("a phone invoice row keeps its total masked", () => {
    const session = { authenticated: true, email: "owner@example.com", role: "owner", hospital: true, permissions: [] };
    const html = renderToStaticMarkup(
      <I18nProvider>
        <AuthContext.Provider value={{ status: "authenticated", ready: true, session, signOut: async () => {}, landing: false, clearLanding: () => {} }}>
          <MobileInvoiceList
            invoices={[{ id: "inv-1", doc_no: "INV-2026-12-000123", client_name: "บริษัท ทดสอบ จำกัด", total: "1234.50", total_satang: 123450, status: "issued", due_date: "2026-12-31" }]}
            onOpen={() => {}}
          />
        </AuthContext.Provider>
      </I18nProvider>,
    );
    expect(html).toMatch(/class="cl-minv-amount" aria-label="ยอดเงินถูกซ่อน">฿•••••</);
    expect(html).not.toMatch(/1,?234/);
  });
});

describe("/hospital keeps sample assets out of live views (T3)", () => {
  const page = (loaded: { source: "live" | "demo"; data: unknown }, refetchError?: Error) => {
    const qc = new QueryClient();
    qc.setQueryData(["hospital", "overview"], loaded.source === "demo" ? { ...loaded, assets: biomed } : loaded);
    const q = qc.getQueryCache().find({ queryKey: ["hospital", "overview"] })!;
    if (refetchError) q.setState({ ...q.state, status: "error", error: refetchError, fetchStatus: "idle" });
    const session = { authenticated: true, email: "pharmacist@example.com", role: "member", hospital: true, permissions: ["pharmacy_stock:access"] };
    return renderToStaticMarkup(
      <QueryClientProvider client={qc}>
        <I18nProvider>
          <AuthContext.Provider value={{ status: "authenticated", ready: true, session, signOut: async () => {}, landing: false, clearLanding: () => {} }}>
            <HospitalPage />
          </AuthContext.Provider>
        </I18nProvider>
      </QueryClientProvider>,
    );
  };
  const live = (persistence: string) => ({ source: "live" as const, data: { ...overview, demo: false, persistence } });
  const cmmsRows = (html: string) => html.match(/<table[^>]*data-testid="cmms-assets"[\s\S]*?<\/table>/)?.[0].match(/<tr[^>]*data-opens/g)?.length ?? 0;

  for (const persistence of ["postgres", "memory"]) {
    it(`a live ${persistence} view has no CMMS source, so it shows no sample asset or work-order total`, () => {
      const html = page(live(persistence));
      expect(html).toMatch(/data-source="live"/);
      expect(html).not.toContain("BME-");
      expect(cmmsRows(html)).toBe(0);
      expect(html).toContain("ยังไม่ได้เชื่อมระบบซ่อมบำรุง");
      expect(html).toMatch(/ใบสั่งงานซ่อมเครื่องมือแพทย์<\/dt><dd class="tabular-nums">—/);
      expect(html).not.toContain("ตัวอย่าง ยังไม่ได้เชื่อม CMMS");
      if (persistence === "memory") expect(html).not.toContain("โหมดสาธิต");
    });
  }

  it("the explicit demo view still shows the labelled sample assets", () => {
    const html = page({ source: "demo", data: overview });
    expect(html).toMatch(/data-source="demo"/);
    expect(cmmsRows(html)).toBe(biomed.length);
    expect(html).toContain("ตัวอย่าง ยังไม่ได้เชื่อม CMMS");
  });

  for (const persistence of ["memory", "postgres"]) {
    it(`a live ${persistence} overview the server flags demo=true is labelled demo, never real`, () => {
      const html = page({ source: "live", data: { ...overview, demo: true, persistence } });
      expect(html).not.toContain("ข้อมูลจริง");
      expect(html).toContain("ข้อมูลสาธิต");
      expect(html).toContain('data-testid="hospital-seeded-notice"');
      expect(html).not.toContain('data-testid="hospital-memory-notice"');
    });
  }

  it("a 403 refetch hides the cached figures and shows the refusal", () => {
    const html = page(live("postgres"), new HospitalAuthError("forbidden (HTTP 403)"));
    expect(html).toContain('data-testid="hospital-error"');
    expect(html).toContain("ขอสิทธิ์");
    expect(html).not.toContain('data-testid="pharmacy-stock"');
    expect(html).not.toContain("HTTP");
  });

  it("any other failed refetch keeps the cached figures under an alert that they are from the earlier load", () => {
    const html = page(live("postgres"), new Error("upstream down (HTTP 502)"));
    expect(html).toMatch(/<div[^>]*role="alert"[^>]*data-testid="hospital-stale"/);
    expect(html).toContain("ครั้งก่อน");
    expect(html).toContain('data-testid="pharmacy-stock"');
    expect(html).not.toContain("HTTP");
  });
});

describe("live DF and VAT panels explain a failed call in plain Thai (T3)", () => {
  // Each mount asks under its own key, so the panel's query is marked failed as soon as this render registers it.
  const failed = (node: ReactNode, prefix: string, error: Error) => {
    const qc = new QueryClient({ defaultOptions: { queries: { retryOnMount: false } } }); // keep the failed state on mount
    const stop = qc.getQueryCache().subscribe((e) => {
      if (e.type === "added" && e.query.queryKey[1] === prefix) e.query.setState({ ...e.query.state, status: "error", error, fetchStatus: "idle" });
    });
    try {
      return renderToStaticMarkup(<QueryClientProvider client={qc}><I18nProvider>{node}</I18nProvider></QueryClientProvider>);
    } finally {
      stop();
    }
  };
  const panels = [
    ["df", <DoctorFeePanel df={overview.doctor_fees} period={overview.as_of.slice(0, 7)} source="live" />],
    ["vat", <MixedVatPanel entity={overview.entities[0]} entities={overview.entities} asOf={overview.as_of} source="live" />],
  ] as const;
  it.each(panels)("%s: missing endpoint and 403 show advice, never the raw message", (prefix, node) => {
    const missing = failed(node, prefix, new HospitalUnavailableError("Hospital endpoint not available on this server"));
    expect(missing).toContain("ระบบนี้ยังไม่เปิดใช้งาน");
    expect(missing).not.toContain("not available");
    const denied = failed(node, prefix, new HospitalAuthError("forbidden (HTTP 403)"));
    expect(denied).toContain("ขอสิทธิ์");
    expect(denied).not.toMatch(/HTTP|403/);
  });
});
