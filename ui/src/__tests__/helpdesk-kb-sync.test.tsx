import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { AuthContext } from "../components/AuthGate";
import { OperationsTab } from "../components/erp-suite/OperationsTab";
import { getFixtureErpOverview } from "../components/erp-suite/fixtures";
import { buildAccess } from "../lib/access";
import { I18nProvider } from "../lib/i18n";
import { menuEntries } from "../lib/menu";

function renderTickets(permissions: string[], departments = [{ id: "hr", name: "HR" }]) {
  const client = new QueryClient();
  client.setQueryData(["kb", "manage", "context"], { permissions, departments });
  const data = getFixtureErpOverview().operations;
  const ticket = { ...data.helpdesk_tickets[0], subject: "Print queue stalled", department: "IT" };
  return renderToStaticMarkup(
    <QueryClientProvider client={client}>
      <I18nProvider>
        <AuthContext.Provider value={{
          session: { authenticated: true, role: "member", permissions },
          status: "authenticated", ready: true, landing: false, clearLanding() {}, async signOut() {},
        }}>
          <OperationsTab data={{ ...data, helpdesk_tickets: [
            { ...ticket, ticket_no: "HD-1", status: "OPEN" },
            { ...ticket, ticket_no: "HD-2", status: "RESOLVED" },
          ] }} initialTicketSubject="Printer offline" onCreateTicket={async () => {}} />
        </AuthContext.Provider>
      </I18nProvider>
    </QueryClientProvider>,
  );
}

describe("Helpdesk to KB", () => {
  it("uses the member's ERP modules without granting finance or exposing the ERP suite to KB-only users", () => {
    const keys = (permissions: string[]) => menuEntries("member", buildAccess({ role: "member", permissions })).map((e) => e.key);
    expect(keys(["tickets:access", "kb:ask"])).toContain("erp-suite");
    expect(keys(["tickets:access"])).not.toContain("finance");
    expect(keys(["kb:ask"])).not.toContain("erp-suite");
  });

  it("preserves the AI question, offers business categories and limits actions by status", () => {
    const html = renderTickets(["tickets:access", "tickets:create", "tickets:edit", "kb:author"]);
    expect(html).toContain("Printer offline");
    for (const category of ["general", "it", "finance", "hr"]) expect(html).toContain(`value="${category}"`);
    expect(html).not.toMatch(/Pharmacy Vault|เซนเซอร์คลังยา|Cold-chain/);
    expect(html).toContain("helpdesk-resolve-HD-1");
    expect(html).not.toContain("helpdesk-resolve-HD-2");
    expect(html).toContain("helpdesk-kb-HD-2");
    expect(html).not.toContain("helpdesk-kb-HD-1");
  });

  it("hides restricted actions for readers and authors without an assigned department", () => {
    expect(renderTickets(["tickets:access", "kb:ask"])).not.toMatch(/helpdesk-(resolve|kb)-HD/);
    expect(renderTickets(["tickets:access", "kb:author"], [])).not.toContain("helpdesk-kb-HD");
  });
});
