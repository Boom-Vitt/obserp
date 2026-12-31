import { afterEach, describe, expect, it, vi } from "vitest";
import capture from "../components/hospital/__fixtures__/server-capture.json";
import {
  apportionVat,
  applySimLedger,
  assetAlert,
  calculateDf,
  createSimLedger,
  daysBetween,
  employmentWht,
  fmtMilliC,
  fmtMinor,
  ingestHl7,
  mulDiv,
  parseBaht,
  progressiveTax,
  ratioBps,
  VatInputOverflowError,
} from "../components/hospital/engine";
import { demoBiomedAssets, demoOverview, sampleMessages, scopeEntity } from "../components/hospital/fixtures";
import { errorAdvice, HospitalUnavailableError, ingestHis, loadOverview, runDf, runVat } from "../components/hospital/source";
import { HttpError } from "../lib/api";
import { HospitalAuthError, numbersAreIntegers, type DfRequest, type HospitalOverview, type VatRequest } from "../lib/hospitalApi";

const B = (baht: string) => parseBaht(baht) as number;

describe("hospital money primitives (integer satang only)", () => {
  it("parses baht strings exactly and rejects anything that is not a plain amount", () => {
    expect(parseBaht("1,284.50")).toBe(128_450);
    expect(parseBaht(" 0.1 ")).toBe(10);
    expect(parseBaht("70")).toBe(7_000);
    expect(B("0.10") + B("0.20")).toBe(30);
    expect(parseBaht("90071992547409.91")).toBe(Number.MAX_SAFE_INTEGER);
    for (const bad of ["", "-1", "1.005", "1e3", "12.", ".5", "abc", "1 000", "90071992547409.92", "99999999999999"]) {
      expect(parseBaht(bad)).toBeNull();
    }
  });

  it("formats minor units and milli-Celsius by integer slicing without floats", () => {
    expect(fmtMinor(0)).toBe("0.00");
    expect(fmtMinor(5)).toBe("0.05");
    expect(fmtMinor(123_456_789)).toBe("1,234,567.89");
    expect(fmtMinor(-128_450)).toBe("(1,284.50)");
    expect(fmtMinor(5_420_000, 0)).toBe("5,420,000");
    expect(fmtMinor(Number.MAX_SAFE_INTEGER)).toBe("90,071,992,547,409.91");
    expect(fmtMilliC(8400)).toBe("8.4 °C");
    expect(fmtMilliC(-500)).toBe("−0.5 °C");
  });

  it("rounds half-up in BigInt and refuses floats or overflows", () => {
    expect(mulDiv(5, 1, 2)).toBe(3);
    expect(mulDiv(-5, 1, 2)).toBe(-3);
    expect(mulDiv(4, 1, 3)).toBe(1);
    expect(mulDiv(100_000, 300, 10_000)).toBe(3_000);
    expect(mulDiv(9_000_000_000_000_001, 7_000, 10_000)).toBe(6_300_000_000_000_001);
    expect(ratioBps(899_999_999, 1_000_000_000)).toBe(8999);
    expect(() => mulDiv(10.5, 1, 2)).toThrow(RangeError);
  });

  it("rejects non-integer JSON payloads at the trust boundary", () => {
    expect(numbersAreIntegers({ a: 100, b: [0, -500] })).toBe(true);
    expect(numbersAreIntegers({ a: 100.5 })).toBe(false);
    expect(numbersAreIntegers({ nested: [{ fee_satang: 1.2 }] })).toBe(false);
  });
});

describe("Demo overview fixtures (real Go obserpd -memory-fixture capture)", () => {
  const overview = demoOverview();

  it("matches the Go contract, ties out to zero satang across 9 entities, and carries zero PHI/PAN", () => {
    expect(numbersAreIntegers(overview)).toBe(true);
    expect(overview.entities.length).toBe(9);
    expect(overview.consolidated.id).toBe("GROUP");
    expect(overview.consolidated.tie_out.tied).toBe(true);
    expect(overview.consolidated.tie_out.diff_satang).toBe(0);
    expect(overview.consolidated.tie_out.his_net_satang).toBe(4_624_319_686);
    for (const e of [...overview.entities, overview.consolidated]) {
      expect(e.tie_out.tied).toBe(true);
      expect(e.tie_out.diff_satang).toBe(0);
      expect(e.tie_out.his_net_satang).toBe(e.tie_out.erp_gl_satang);
    }
    expect(scopeEntity(overview, "group").id).toBe("GROUP");
    expect(scopeEntity(overview, "longstay").id).toBe("LONGSTAY");
    expect(scopeEntity(overview, "new_hospital").id).toBe("DGH-NEW");

    const text = JSON.stringify({ ...overview, sample_hl7: undefined });
    for (const key of ["patient", "hn", "diagnosis", "icd", "dob", "national_id", "card_number", "pan"]) {
      expect(text.toLowerCase()).not.toContain(`"${key}`);
    }
    expect(text).not.toMatch(/\b\d{13,19}\b/);
  });

  it("builds sample HL7 messages matching the server capture", () => {
    const samples = sampleMessages(overview.sample_hl7, overview.as_of);
    expect(samples.map((s) => s.hl7)).toEqual([overview.sample_hl7, capture.samples.credit, capture.samples.void]);
  });
});

describe("Golden parity against Go server-capture.json", () => {
  it("replays every his-ingest call (200/400/409) and reproduces overview_after satang-for-satang", () => {
    const base = demoOverview();
    const ledger = createSimLedger(base);
    const hisCalls = capture.calls.filter((c) => c.path === "his-ingest" && c.name !== "unknown-field");
    expect(hisCalls.length).toBe(8);

    for (const c of hisCalls) {
      const hl7 = (c.request as { hl7: string }).hl7;
      if (c.status === 200) {
        expect(ingestHl7(ledger, hl7)).toEqual(c.response);
      } else {
        let caught: unknown;
        try {
          ingestHl7(ledger, hl7);
        } catch (err) {
          caught = err;
        }
        expect(caught).toBeInstanceOf(Error);
        expect((caught as Error).message).toBe((c.response as { detail: string }).detail);
      }
    }

    expect(applySimLedger(base, ledger)).toEqual(capture.overview_after);
  });

  it("matches every df/calculate call (200/400) satang-for-satang", () => {
    const dfCalls = capture.calls.filter((c) => c.path === "df/calculate");
    expect(dfCalls.length).toBe(4);
    expect(progressiveTax(B("1,640,000.00"))).toBe(B("275,000.00"));
    expect(employmentWht(B("150,000.00"), 0)).toBe(B("22,916.66"));

    for (const c of dfCalls) {
      const req = c.request as DfRequest;
      if (c.status === 200) {
        expect(calculateDf(req)).toEqual(c.response);
      } else {
        expect(() => calculateDf(req)).toThrow((c.response as { detail: string }).detail);
      }
    }
  });

  it("matches every vat/apportion call (200/400) including exact 89.99% vs 90.00% boundary", () => {
    const vatCalls = capture.calls.filter((c) => c.path === "vat/apportion");
    expect(vatCalls.length).toBe(7);

    for (const c of vatCalls) {
      const req = c.request as VatRequest;
      if (c.status === 200) {
        expect(apportionVat(req)).toEqual(c.response);
      } else {
        expect(() => apportionVat(req)).toThrow((c.response as { detail: string }).detail);
      }
    }
  });
});

describe("Biomed CMMS helpers", () => {
  it("flags overdue, down, due-soon and commissioning assets against as_of", () => {
    const asOf = demoOverview().as_of;
    const alerts = Object.fromEntries(demoBiomedAssets(asOf).map((a) => [a.asset_tag, assetAlert(a, asOf)]));
    expect(alerts).toMatchObject({
      "BME-9-0377": "DOWN",
      "BME-9-0142": "PM_OVERDUE",
      "BME-9-0410": "CAL_OVERDUE",
      "BME-1-0058": "DUE_SOON",
      "BME-3-0021": "DUE_SOON",
      "BME-P-0096": "OK",
      "BME-N-0001": "COMMISSIONING",
    });
    expect(daysBetween("2026-12-02", "2026-12-14")).toBe(12);
    expect(daysBetween("2026-12-02", "2026-11-26")).toBe(-6);
  });
});

describe("Live API client: demo fallback only on 404/405 and fail-closed on auth/errors", () => {
  afterEach(() => vi.unstubAllGlobals());
  const respond = (status: number, body: unknown) => {
    const spy = vi.fn(async (_url: string, _init?: RequestInit) => new Response(typeof body === "string" ? body : JSON.stringify(body), { status }));
    vi.stubGlobal("fetch", spy);
    return spy;
  };

  it.each(["direct_vatable_input_vat_satang", "direct_exempt_input_vat_satang"] as const)(
    "checks the last safe satang for %s plus its common share in local what-if", async (field) => {
      const fetch = respond(500, "");
      const max = Number.MAX_SAFE_INTEGER;
      const req: VatRequest = {
        revenue: [{ class: "MEDICAL", amount_satang: 100 }, { class: "COSMETIC", amount_satang: 100 }],
        common_input_vat_satang: 2,
        direct_vatable_input_vat_satang: max - 1,
        direct_exempt_input_vat_satang: max - 1,
      };
      await expect(runVat(false, req)).resolves.toMatchObject({
        source: "demo",
        data: { claimable_input_vat_satang: max, cit_deductible_expense_satang: max },
      });
      const over = { ...req, [field]: max };
      await expect(runVat(false, over)).rejects.toBeInstanceOf(RangeError);
      expect(fetch).not.toHaveBeenCalled();
    },
  );

  it.each([
    { rule: "APPORTIONED", medical: 100, cosmetic: 100, credited: 1, disallowed: 0 },
    { rule: "APPORTIONED", medical: 100, cosmetic: 100, credited: 1, disallowed: 1 },
    { rule: "EXEMPT_GE_90", medical: 900, cosmetic: 100, credited: 0, disallowed: 10 },
    { rule: "VATABLE_GE_90", medical: 100, cosmetic: 900, credited: 10, disallowed: 0 },
  ])("identifies overflow for $rule with $credited credited and $disallowed disallowed", async ({ rule, medical, cosmetic, credited, disallowed }) => {
    const fetch = respond(500, "");
    const max = Number.MAX_SAFE_INTEGER;
    const vatable = credited > 0;
    const exempt = disallowed > 0;
    const req: VatRequest = {
      revenue: [{ class: "MEDICAL", amount_satang: medical }, { class: "COSMETIC", amount_satang: cosmetic }],
      common_input_vat_satang: credited + disallowed,
      direct_vatable_input_vat_satang: max,
      direct_exempt_input_vat_satang: max,
    };
    const error = await runVat(false, req).catch((err: unknown) => err);
    expect(error).toBeInstanceOf(VatInputOverflowError);
    expect(error).toMatchObject({ vatable, exempt });
    const { th, en } = errorAdvice(error);
    expect(th.includes("กิจการที่เสีย VAT")).toBe(vatable);
    expect(th.includes("กิจการยกเว้น")).toBe(exempt);
    expect(en.includes("taxable")).toBe(vatable);
    expect(en.includes("exempt")).toBe(exempt);
    expect(th).toMatch(/ลด.*ภาษีซื้อส่วนกลาง/);
    expect(en).toMatch(/Reduce.*common input VAT/);
    await expect(runVat(false, {
      ...req,
      direct_vatable_input_vat_satang: max - credited,
      direct_exempt_input_vat_satang: max - disallowed,
    })).resolves.toMatchObject({ data: { rule, claimable_input_vat_satang: max, cit_deductible_expense_satang: max } });
    expect(fetch).not.toHaveBeenCalled();
  });

  it("does not classify generic or live errors as local VAT overflow based on their message", () => {
    const { message } = new VatInputOverflowError(true, false);
    const generic = errorAdvice(new Error("unrelated"));
    expect(errorAdvice(new RangeError(message))).toEqual(generic);
    expect(errorAdvice(new HttpError(502, message))).toEqual(generic);
    expect(errorAdvice(new HttpError(403, message))).toEqual(errorAdvice(new HospitalAuthError("denied")));
    expect(errorAdvice(new HttpError(422, message))).toEqual(errorAdvice(new HttpError(400, "invalid")));
  });

  it("rejects missing hospital services without substituting fixtures", async () => {
    for (const status of [404, 405]) {
      respond(status, "not found");
      await expect(loadOverview()).rejects.toBeInstanceOf(HospitalUnavailableError);
    }
  });

  it("fails closed on 401/403, 5xx, network errors, invalid shapes, and float satang values", async () => {
    respond(401, { error: "authentication_required" });
    await expect(loadOverview()).rejects.toBeInstanceOf(HospitalAuthError);

    respond(403, { message: "forbidden" });
    await expect(loadOverview()).rejects.toThrow("forbidden (HTTP 403)");

    respond(502, "bad gateway");
    await expect(loadOverview()).rejects.toThrow("Request failed (HTTP 502)");

    vi.stubGlobal("fetch", vi.fn(async () => Promise.reject(new TypeError("Failed to fetch"))));
    await expect(loadOverview()).rejects.toThrow("Failed to fetch");

    const badFloat: HospitalOverview = demoOverview();
    badFloat.consolidated.tie_out.his_net_satang = 100.5;
    respond(200, badFloat);
    await expect(loadOverview()).rejects.toThrow("Unexpected response from /api/v2/hospital/overview");

    respond(200, { unexpected: "shape" });
    await expect(loadOverview()).rejects.toThrow("Unexpected response from /api/v2/hospital/overview");
  });

  it("accepts a doctor-fees-only live overview without finance or pharmacy sections", async () => {
    const { as_of, persistence, scope, doctor_fees } = demoOverview();
    respond(200, { as_of, demo: false, persistence, scope, doctor_fees, workflow_records: [] });
    const { source, data } = await loadOverview();
    expect(source).toBe("live");
    expect(data.doctor_fees).toEqual(doctor_fees);
    expect(data.consolidated).toBeUndefined();
    expect(data.pharmacy).toBeUndefined();
  });

  it("keeps only verified organisation stock on a seeded book and never preloads a HIS sample", async () => {
    const seeded = demoOverview();
    for (const real_stock of [false, undefined]) {
      respond(200, { ...seeded, pharmacy: { ...seeded.pharmacy, real_stock } });
      await expect(loadOverview()).rejects.toBeInstanceOf(HospitalUnavailableError);
    }
    const pharmacy = { ...seeded.pharmacy, real_stock: true };
    respond(200, { ...seeded, pharmacy });
    const { data } = await loadOverview();
    expect(data.pharmacy).toEqual(pharmacy);
    expect(data.entities).toBeUndefined();
    expect(data.consolidated).toBeUndefined();
    expect(data.doctor_fees).toBeUndefined();
    expect(data.longstay).toBeUndefined();
    expect(data.sample_hl7).toBeUndefined();
    respond(200, { ...seeded, demo: false });
    expect((await loadOverview()).data.sample_hl7).toBeUndefined();
  });

  it("uses live API when valid 200 is returned and forwards exact payloads", async () => {
    const live = demoOverview();
    live.demo = false;
    const ovSpy = respond(200, live);
    const loaded = await loadOverview();
    expect([loaded.source, loaded.data.demo]).toEqual(["live", false]);
    expect(ovSpy.mock.calls[0][0]).toBe("/api/v2/hospital/overview");
    expect(ovSpy.mock.calls[0][1]).toMatchObject({ method: "GET", credentials: "same-origin" });

    const dfReq = capture.calls.find((c) => c.name === "df-compare")!.request as DfRequest;
    const dfRes = capture.calls.find((c) => c.name === "df-compare")!.response;
    const dfSpy = respond(200, dfRes);
    expect(await runDf(true, dfReq)).toEqual({ source: "live", data: dfRes });
    expect(dfSpy.mock.calls[0][0]).toBe("/api/v2/hospital/df/calculate");
    expect(JSON.parse(String(dfSpy.mock.calls[0][1]?.body))).toEqual(dfReq);

    const vatReq = capture.calls.find((c) => c.name === "vat-8999")!.request as VatRequest;
    const vatRes = capture.calls.find((c) => c.name === "vat-8999")!.response;
    const vatSpy = respond(200, vatRes);
    expect(await runVat(true, vatReq)).toEqual({ source: "live", data: vatRes });
    expect(vatSpy.mock.calls[0][0]).toBe("/api/v2/hospital/vat/apportion");

    const ledger = createSimLedger(demoOverview());
    const postedCall = capture.calls.find((c) => c.name === "posted")!;
    const hl7 = (postedCall.request as { hl7: string }).hl7;
    const hisSpy = respond(200, postedCall.response);
    const hisRes = await ingestHis(true, hl7, ledger);
    expect(hisRes.source).toBe("live");
    expect(hisRes.data).toEqual(postedCall.response);
    // The message goes out exactly as entered (commander r4: no HL7 rewriting in the UI).
    expect(hisSpy.mock.calls[0][1]?.body).toBe(JSON.stringify({ hl7 }));

    // Demo mode never touches fetch.
    const idle = respond(500, "");
    expect((await runDf(false, dfReq)).source).toBe("demo");
    expect((await runVat(false, vatReq)).source).toBe("demo");
    expect((await ingestHis(false, hl7, ledger)).source).toBe("demo");
    expect(idle).not.toHaveBeenCalled();

    // In a live view a 404 rejects (no demo total); 409/400 throws server reason.
    respond(404, "not found");
    await expect(runDf(true, dfReq)).rejects.toBeInstanceOf(HospitalUnavailableError);
    respond(409, { detail: "hospital: this message key was already posted with different content", error: "idempotency_conflict" });
    await expect(ingestHis(true, hl7, ledger)).rejects.toThrow("already posted with different content (HTTP 409)");
  });
});

describe("Live views never fall back to the demo engine (T3)", () => {
  afterEach(() => vi.unstubAllGlobals());
  const ledger = () => createSimLedger(demoOverview());
  const stub = (status: number, body: unknown = {}) => vi.stubGlobal("fetch", vi.fn(async () => new Response(JSON.stringify(body), { status })));
  // Valid requests the demo engine would accept: a fallback would post or calculate, so only a fail-closed client passes.
  const valid = (name: string) => capture.calls.find((c) => c.name === name)!.request;
  const hl7 = (valid("posted") as { hl7: string }).hl7;
  const dfReq = valid("df-compare") as DfRequest;
  const vatReq = valid("vat-8999") as VatRequest;

  it("the demo engine accepts these requests, so a fallback would show a result", () => {
    const demo = ledger();
    const before = JSON.stringify(demo);
    expect(ingestHl7(demo, hl7).status).toBe("posted");
    expect(JSON.stringify(demo)).not.toBe(before);
    expect(calculateDf(dfReq).doctors.length).toBeGreaterThan(0);
    expect(apportionVat(vatReq).rule).toBeTruthy();
  });

  it("a missing endpoint in a live view rejects instead of posting or calculating in the demo engine", async () => {
    for (const status of [404, 405]) {
      stub(status);
      const before = ledger();
      const snapshot = JSON.stringify(before);
      const err = await ingestHis(true, hl7, before).catch((e: unknown) => e);
      expect(err).toBeInstanceOf(HospitalUnavailableError);
      expect(errorAdvice(err).th).toContain("ติดต่อผู้ดูแลระบบ");
      expect(JSON.stringify(before)).toBe(snapshot);
      await expect(runDf(true, dfReq)).rejects.toBeInstanceOf(HospitalUnavailableError);
      await expect(runVat(true, vatReq)).rejects.toBeInstanceOf(HospitalUnavailableError);
    }
  });

  it("a 403 rejects with HospitalAuthError and tells the user to contact the administrator", async () => {
    stub(403, { message: "forbidden" });
    const before = ledger();
    const snapshot = JSON.stringify(before);
    const err = await ingestHis(true, hl7, before).catch((e: unknown) => e);
    expect(err).toBeInstanceOf(HospitalAuthError);
    expect(JSON.stringify(before)).toBe(snapshot);
    expect(errorAdvice(err).th).toContain("ติดต่อผู้ดูแลระบบ");
    expect(errorAdvice(err).th).not.toMatch(/HTTP|403/);
  });

  it("a timeout never becomes a demo result or a zero, and asks the user to retry", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => Promise.reject(new DOMException("The operation timed out.", "TimeoutError"))));
    await expect(loadOverview()).rejects.toThrow("timed out");
    const before = ledger();
    const snapshot = JSON.stringify(before);
    const err = await ingestHis(true, hl7, before).catch((e: unknown) => e);
    expect(err).toBeInstanceOf(DOMException);
    expect(JSON.stringify(before)).toBe(snapshot);
    await expect(runVat(true, vatReq)).rejects.toBeInstanceOf(DOMException);
    expect(errorAdvice(err).th).toContain("ลองใหม่");
    expect(errorAdvice(new TypeError("Failed to fetch")).th).toContain("ลองใหม่");
    expect(errorAdvice(new Error("Request failed (HTTP 502)")).th).not.toMatch(/HTTP|502/);
  });

  it("a rejected entry says so in Thai, apart from refusals, missing services and outages, with no HTTP code", async () => {
    stub(409, { detail: "hospital: this message key was already posted with different content", error: "idempotency_conflict" });
    const rejected = await ingestHis(true, hl7, ledger()).catch((e: unknown) => e);
    const reject = errorAdvice(rejected);
    expect(reject.th).toContain("ตรวจข้อมูล");
    // Workflow forms post through lib/api fetchJSON, which throws HttpError: the same advice applies.
    const advice = (status: number) => errorAdvice(new HttpError(status, `nope (HTTP ${status})`)).th;
    expect(advice(422)).toBe(reject.th);
    expect(advice(400)).toBe(reject.th);
    expect(advice(403)).toBe(errorAdvice(new HospitalAuthError("x")).th);
    expect(advice(401)).toBe(errorAdvice(new HospitalAuthError("x")).th);
    expect(advice(404)).toBe(errorAdvice(new HospitalUnavailableError("x")).th);
    expect(advice(502)).toBe(errorAdvice(new Error("x")).th);
    for (const s of [400, 401, 403, 404, 409, 422, 500, 502]) expect(advice(s)).not.toMatch(/HTTP|\d{3}|[A-Za-z]/);
  });
});
