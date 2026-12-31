import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { AuthContext } from "../components/AuthGate";
import { I18nProvider } from "../lib/i18n";
import { VendorsPage } from "../routes/finance";
import { ProductsPage } from "../routes/ops";
import { ChatPage } from "../routes/workspace";

function render(page: ReactNode, qc = new QueryClient()) {
  const session = { authenticated: true, user_id: "owner", org_id: "org-1", email: "owner@example.com", role: "owner" };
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

describe("open web-ui rows in Thai", () => {
  it("/chat (U4): a message stored by user id names its author สมาชิก, never the id", () => {
    const qc = new QueryClient();
    const id = "a6862793-0000-4000-8000-000000000001";
    const key = ["workspace", "chat", "org-1", "owner", undefined, undefined];
    qc.setQueryData([...key, "channels"], {
      user_id: "owner", people: [],
      channels: [
        { id: "main", kind: "public", name: "general", joined: true },
        { id: "unnamed", kind: "group", name: id, joined: true },
      ],
    });
    qc.setQueryData([...key, "main"], {
      items: [
        { id: "m1", channel_id: "main", channel: "general", author_name: id, body: "สวัสดี", created_at: "2026-12-05T02:10:00Z" },
        { id: "m2", channel_id: "main", channel: "general", author_name: "Pim", body: "ปิดงบแล้ว", created_at: "2026-12-05T02:35:00Z" },
      ],
      total: 2,
      has_more: false,
      org_id: "org-1",
    });
    const text = render(<ChatPage />, qc).replace(/<[^>]*>/g, "");
    expect(text).toContain("ห้องแชท");
    expect(text).toContain("ทั่วไป");
    expect(text).toContain("สมาชิก");
    expect(text).toContain("Pim");
    expect(text).toContain("สวัสดี");
    expect(text).not.toContain("a6862793");
  });

  it("/products (U5): the stored unit piece is listed as ชิ้น, and the form leaves it to the server", () => {
    const qc = new QueryClient();
    qc.setQueryData(["module", "/api/v2/ops/products"], {
      items: [{ id: "p1", sku: "GLV-01", name: "ถุงมือ", unit: "piece", unit_price_baht: "120.00" }],
      total: 1,
      has_more: false,
      org_id: "org-1",
    });
    const html = render(<ProductsPage />, qc);
    expect(html.replace(/<[^>]*>/g, "")).toContain("ถุงมือชิ้น");
    expect(html).not.toContain(">piece<");
    expect(html).toContain('name="unit"');
    expect(html).not.toMatch(/name="unit"[^>]*value="[^"]/);
  });

  it("/vendors (U6): the credit-terms box has a Thai hint", () => {
    const html = render(<VendorsPage />);
    expect(html).toContain('placeholder="เครดิต (วัน)"');
    expect(html).not.toContain("Terms (days)");
  });
});
