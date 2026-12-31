import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { AuthContext, type SessionInfo } from "../components/AuthGate";
import { I18nProvider } from "../lib/i18n";
import { valueLabel } from "../lib/labels";
import SelfServicePage from "../routes/self-service";

function render(qc: QueryClient, page: ReactNode, session: SessionInfo) {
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

describe("leave balances (/self-service)", () => {
  it("renders a balance row per leave type in วันลาคงเหลือ", () => {
    const qc = new QueryClient();
    qc.setQueryData(["ess", "me"], {
      payslips: [],
      leave_balances: [
        { year: 2026, leave_type: "ลาพักร้อน", remaining_days: 13 },
        { year: 2026, leave_type: "ลาป่วย", remaining_days: 29 },
        { year: 2026, leave_type: "ลากิจ", remaining_days: 3 },
        { year: 2026, leave_type: "ลาคลอดบุตร", remaining_days: 98 },
        { year: 2026, leave_type: "ลาอุปสมบท", remaining_days: 15 },
      ],
      requests: [],
    });
    const text = render(qc, <SelfServicePage />, { authenticated: true, email: "staff@example.com", role: "member", permissions: ["leave:access", "leave:create"] }).replace(/<[^>]*>/g, "");
    expect(text).toContain("วันลาคงเหลือ");
    for (const [label, days] of [["ลาพักร้อน", 13], ["ลาป่วย", 29], ["ลากิจ", 3], ["ลาคลอดบุตร", 98], ["ลาอุปสมบท", 15]] as const) {
      expect(text).toContain(`${label} · ${days} วัน`);
    }
    expect(valueLabel("ลาป่วย", "en")).toBe("Sick leave");
    expect(valueLabel("ลาอุปสมบท", "en")).toBe("Ordination leave");
  });
});
