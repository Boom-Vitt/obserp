import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { renderToStaticMarkup } from "react-dom/server";
import { expect, it } from "vitest";
import { AuthContext } from "../components/AuthGate";
import { I18nProvider } from "../lib/i18n";
import { ClientsPage } from "../routes/commercial";

it("/clients shows a dash, not ฿0.00, when no lifetime value is sent", () => {
  const qc = new QueryClient();
  qc.setQueryData(["commercial", "clients", "all"], {
    items: [
      { id: "c1", name: "Acme", period: "all", lifetime_satang: 250000, lifetime_baht: "2500.00" },
      { id: "c2", name: "Bangkok Co", period: "all", lifetime_satang: null },
    ],
    total: 2,
    has_more: false,
    org_id: "org-1",
  });
  const session = { authenticated: true, email: "owner@example.com", role: "owner" };
  const text = renderToStaticMarkup(
    <QueryClientProvider client={qc}>
      <I18nProvider>
        <AuthContext.Provider value={{ status: "authenticated", ready: true, session, signOut: async () => {}, landing: false, clearLanding: () => {} }}>
          <ClientsPage />
        </AuthContext.Provider>
      </I18nProvider>
    </QueryClientProvider>,
  ).replace(/<[^>]*>/g, "|");
  expect(text).toMatch(/2,500\.00/);
  expect(text).toMatch(/Bangkok Co\|+[^|]*\|+—/);
  expect(text).not.toMatch(/0\.00(?<!2,500\.00)/);
});
