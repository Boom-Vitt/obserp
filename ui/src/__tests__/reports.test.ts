import { describe, expect, it } from "vitest";
import { reportFigures } from "../routes/finance";

describe("financial reports", () => {
  it("shows the books' own totals and invents no period split", () => {
    const { figures, chart } = reportFigures({ invoiced_total_satang: "1000000", costs_total_satang: "250050", unpaid_satang: "300" }, true);
    expect(chart).toEqual([{ label: "สะสมทั้งหมด", revenueBaht: 10000, expenseBaht: 2501 }]);
    expect(figures.find((f) => f.key === "unpaid_satang")?.satang).toBe(300);
    expect(figures.find((f) => f.key === "verified_paid_satang")?.satang).toBe(0);
  });

  it("rounds the single invoiced/cost point half away from zero independently of payments", () => {
    const { chart } = reportFigures({
      invoiced_total_satang: "-123450", costs_total_satang: "678950",
      verified_paid_satang: "500000", monthly_burn_satang: "100000",
    }, false);
    expect(chart).toEqual([{ label: "To date", revenueBaht: -1235, expenseBaht: 6790 }]);
    expect(reportFigures(undefined, false).figures.map(f => f.satang)).toEqual([0, 0, 0, 0, 0, 0]);
  });

  it.each([[123449, 1234], [123450, 1235], [123451, 1235]])(
    "rounds both signs at %i satang without changing card inputs", (satang, baht) => {
      const { figures, chart } = reportFigures({ invoiced_total_satang: satang, costs_total_satang: -satang }, false);
      expect(figures.find(f => f.key === "invoiced_total_satang")?.satang).toBe(satang);
      expect(figures.find(f => f.key === "costs_total_satang")?.satang).toBe(-satang);
      expect(chart[0]).toMatchObject({ revenueBaht: baht, expenseBaht: -baht });
    },
  );
});
