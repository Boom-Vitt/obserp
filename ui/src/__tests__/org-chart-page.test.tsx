import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { AuthContext, type SessionInfo } from "../components/AuthGate";
import { ToastProvider } from "../components/ToastProvider";
import { I18nProvider } from "../lib/i18n";
import { OrgChartPage } from "../routes/ops/OrgChart";

const SESSION: SessionInfo = {
  authenticated: true,
  email: "owner@creamledger.test",
  role: "owner",
  permissions: ["organization:access"],
};

function renderOrgChart(items: Array<Record<string, unknown>>): string {
  const qc = new QueryClient();
  qc.setQueryData(["module", "/api/v2/ops/org-chart"], { items, total: items.length, has_more: false });
  return renderToStaticMarkup(
    <QueryClientProvider client={qc}>
      <I18nProvider>
        <ToastProvider>
          <AuthContext.Provider
            value={{ status: "authenticated", ready: true, session: SESSION, signOut: async () => {}, landing: false, clearLanding: () => {} }}
          >
            <OrgChartPage />
          </AuthContext.Provider>
        </ToastProvider>
      </I18nProvider>
    </QueryClientProvider>,
  );
}

describe("org chart page (/org-chart)", () => {
  it("shows the Thai unit name when the API sends one, else the English name", () => {
    const html = renderOrgChart([
      { id: "1", name: "Emergency", name_th: "แผนกฉุกเฉิน", manager_name: "นพ. สมชาย", headcount: 4 },
      { id: "2", name: "Warehouse", name_th: "", manager_name: "", headcount: 0 },
    ]);
    expect(html).toContain("แผนกฉุกเฉิน");
    expect(html).not.toContain(">Emergency<");
    expect(html).toContain("Warehouse");
    expect(html).toContain("นพ. สมชาย");
  });
});
