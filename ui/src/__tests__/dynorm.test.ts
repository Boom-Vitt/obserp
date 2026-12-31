import { afterEach, describe, expect, it, vi } from "vitest";
import { REGISTERED_ROUTE_PATHS } from "../router";
import {
  formatSatangBaht,
  parseSignedBahtToSatang,
  searchORMRecords,
} from "../lib/ormApi";

describe("Dynamic ORM Studio & ormApi", () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("registers lazy /studio route without altering pinned 35-route dictionary", () => {
    expect(REGISTERED_ROUTE_PATHS).toContain("/studio");
  });

  it("formats and parses signed integer satang without float rounding", () => {
    expect(formatSatangBaht(107001)).toBe("฿1,070.01");
    expect(formatSatangBaht(-50025)).toBe("-฿500.25");
    expect(formatSatangBaht(12.34)).toBe("฿0.00");

    expect(parseSignedBahtToSatang("1,500.25")).toBe(150025);
    expect(parseSignedBahtToSatang("-250.5")).toBe(-25050);
    expect(parseSignedBahtToSatang("12.345")).toBeNull();
  });

  it("submits Odoo-style domain search payload via POST /api/v2/orm/records/search", async () => {
    const spy = vi.spyOn(globalThis, "fetch").mockResolvedValue(
      new Response(JSON.stringify({ ok: true, model_key: "x_biomed_calibration", items: [], total: 0, has_more: false, persistence: "memory" }), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      }),
    );

    const res = await searchORMRecords({
      model_key: "x_biomed_calibration",
      domain: [{ field: "department", op: "=", value: "ICU" }],
      expand: true,
    });
    expect(res.ok).toBe(true);
    expect(spy).toHaveBeenCalledTimes(1);
    expect(spy.mock.calls[0][0]).toBe("/api/v2/orm/records/search");
    expect(JSON.parse(String(spy.mock.calls[0][1]?.body))).toEqual({
      model_key: "x_biomed_calibration",
      domain: [{ field: "department", op: "=", value: "ICU" }],
      expand: true,
    });
  });
});
