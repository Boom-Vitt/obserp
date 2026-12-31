import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createMemoryHistory, createRootRoute, createRoute, createRouter, Outlet, RouterProvider } from "@tanstack/react-router";
import type { ReactNode } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { AuthContext, type SessionInfo } from "../components/AuthGate";
import { I18nProvider } from "../lib/i18n";
import { valueLabel } from "../lib/labels";
import SelfServicePage from "../routes/self-service";
import { DrivePage } from "../routes/workspace";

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

describe("drive (/drive)", () => {
  it("shows real file metadata and renders an open download link on the file name", async () => {
    const qc = new QueryClient();
    const id = "44444444-4444-4444-8444-444444444444";
    qc.setQueryData(["module", "/api/v2/workspace/drive"], {
      items: [{ id, org_id: "org-1", name: "PND53-Nov2026.pdf", mime_type: "application/pdf", size_bytes: 184320, updated_at: "2026-11-26T09:30:00Z" }],
      total: 1,
      has_more: false,
      org_id: "org-1",
    });
    const session: SessionInfo = { authenticated: true, email: "staff@example.com", role: "owner", permissions: ["drive:access"] };
    const root = createRootRoute({
      component: () => (
        <QueryClientProvider client={qc}>
          <I18nProvider>
            <AuthContext.Provider value={{ status: "authenticated", ready: true, session, signOut: async () => {}, landing: false, clearLanding: () => {} }}>
              <Outlet />
            </AuthContext.Provider>
          </I18nProvider>
        </QueryClientProvider>
      ),
    });
    const driveRoute = createRoute({ getParentRoute: () => root, path: "/drive", component: DrivePage });
    const router = createRouter({
      routeTree: root.addChildren([driveRoute]),
      history: createMemoryHistory({ initialEntries: ["/drive"] }),
    });
    await router.load();
    const html = renderToStaticMarkup(<RouterProvider router={router} />);
    expect(html).toContain(`href="/api/v2/workspace/drive/${id}"`);
    expect(html).toContain('download="PND53-Nov2026.pdf"');
    expect(html).toContain(">PND53-Nov2026.pdf</a>");
    expect(html).toContain("application/pdf");
    expect(html).toContain("184320");
  });
});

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
