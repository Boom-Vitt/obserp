import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { AuthContext } from "../components/AuthGate";
import { formatBaht } from "../lib/erpSuiteApi";
import { I18nProvider } from "../lib/i18n";
import SelfServicePage from "../routes/self-service";
import { MeetingsPage } from "../routes/workspace";

function render(qc: QueryClient, page: ReactNode) {
  const session = { authenticated: true, email: "staff@example.com", role: "member" };
  return renderToStaticMarkup(
    <QueryClientProvider client={qc}>
      <I18nProvider>
        <AuthContext.Provider value={{ status: "authenticated", ready: true, session, signOut: async () => {}, landing: false, clearLanding: () => {} }}>
          {page}
        </AuthContext.Provider>
      </I18nProvider>
    </QueryClientProvider>,
  );
}

describe("my payslips (/self-service)", () => {
  it("shows every deduction, so net pay is income minus what is shown", () => {
    const qc = new QueryClient();
    qc.setQueryData(["ess", "me"], {
      payslips: [{
        period: "2026-11",
        gross_satang: 1_500_000,
        net_pay_satang: 1_400_000,
        deductions: [{ code: "social_security", amount_satang: 75_000 }, { code: "withholding_tax", amount_satang: 25_000 }],
      }],
      leave_balances: [],
      requests: [],
    });
    const text = render(qc, <SelfServicePage />).replace(/<[^>]*>/g, "");
    expect(text).toContain(`รายได้ ${formatBaht(1_500_000)}`);
    expect(text).toContain(`ประกันสังคม ${formatBaht(75_000)}`);
    expect(text).toContain(`ภาษีหัก ${formatBaht(25_000)}`);
    expect(text).toContain(`สุทธิ ${formatBaht(1_400_000)}`);
  });
});

describe("meetings (/meetings)", () => {
  it("shows every meeting status in Thai", () => {
    const qc = new QueryClient();
    const statuses = ["scheduled", "live", "ended", "cancelled"];
    qc.setQueryData(["module", "/api/v2/workspace/meetings"], {
      items: statuses.map((room, i) => ({ id: `m${i}`, title: `ประชุมทีม ${i}`, room, starts_at: "2026-12-08T10:00:00+07:00", attendees_count: 3 })),
      total: statuses.length,
      has_more: false,
      org_id: "org-1",
    });
    const html = render(qc, <MeetingsPage />);
    for (const word of ["นัดแล้ว", "กำลังประชุม", "สิ้นสุดแล้ว", "ยกเลิก"]) expect(html).toContain(word);
    for (const code of statuses) expect(html).not.toContain(`>${code}<`);
  });
});
