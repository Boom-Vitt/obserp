import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { I18nProvider } from "../lib/i18n";
import { MonthlyCosts } from "../routes/finance";

describe("monthly costs on the finance page", () => {
  const render = (monthly_burn_satang: string) => {
    const qc = new QueryClient();
    qc.setQueryData(["finance", "overview"], { snapshot: { monthly_burn_satang } });
    return renderToStaticMarkup(
      <QueryClientProvider client={qc}>
        <I18nProvider>
          <MonthlyCosts />
        </I18nProvider>
      </QueryClientProvider>,
    );
  };

  it("shows the snapshot figure ถาม AI quotes, digit for digit", () => {
    // The memory fixture's snapshot; ai_money_view_test.go pins the AI reading it as "monthly_burn_baht":"12,500.00".
    expect(render("1250000")).toContain("ค่าใช้จ่ายต่อเดือน ฿12,500.00");
    // The demo snapshot from U16, which the AI quoted as 1,026,156.50 baht.
    expect(render("102615650")).toContain("ค่าใช้จ่ายต่อเดือน ฿1,026,156.50");
  });
});
