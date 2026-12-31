import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { AuthContext } from "../components/AuthGate";
import { HttpError, writeErrorKey } from "../lib/api";
import { I18nProvider } from "../lib/i18n";
import { ExpensesPage, QuotesPage } from "../routes/finance";
import { RequisitionsPage, WarehousePage } from "../routes/ops";

function render(page: ReactNode, qc = new QueryClient()) {
  const session = { authenticated: true, email: "owner@example.com", role: "owner" };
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

describe("Thai labels on forms (F4)", () => {
  it("/requisitions: every field has a Thai placeholder, never the raw field name", () => {
    const html = render(<RequisitionsPage />);
    for (const p of ["เลขที่คำขอ เช่น PR-2026-001", "รหัสสาขา", "รหัสแผนก", "รหัสสินค้า (SKU)", "จำนวน (ชิ้น)", "ราคาต่อหน่วย (บาท)"]) {
      expect(html).toContain(`placeholder="${p}"`);
    }
    expect(html).not.toMatch(/placeholder="(id|site_code|department_code|sku|qty|unit_price_baht)"/);
  });

  it("/expenses: the claim number is assigned by the database, so the form has no number field", () => {
    const html = render(<ExpensesPage />);
    expect(html).not.toContain('name="claim_no"');
    expect(html).toContain('name="category"');
  });

  it("/quotes: the optional quote number placeholder is Thai", () => {
    const html = render(<QuotesPage />);
    expect(html).toContain('placeholder="เลขที่ (ไม่บังคับ)"');
    expect(html).not.toContain("Quote no");
  });

  it("/warehouse: the default warehouse and its capacity line read in Thai", () => {
    const qc = new QueryClient();
    qc.setQueryData(["module", "/api/v2/ops/warehouse"], {
      items: [{ id: "w1", code: "MAIN", name: "Main warehouse", city: null, capacity_pct: 0 }],
      total: 1,
      has_more: false,
      org_id: "org-1",
    });
    const text = render(<WarehousePage />, qc).replace(/<[^>]*>/g, "");
    expect(text).toContain("คลังหลัก");
    expect(text).toContain("เมืองหรือที่อยู่ ไม่ระบุ");
    expect(text).toContain("สต็อกเทียบเกณฑ์สูงสุด 0%");
    expect(text).not.toContain("ประเทศไทย");
    expect(text).not.toMatch(/Main warehouse|capacity|Thailand/);
  });

  it("a refused save (403) gets its own reason; other failures keep the generic message", () => {
    expect(writeErrorKey(new HttpError(403, "forbidden"))).toBe("saveRestricted");
    expect(writeErrorKey(new HttpError(500, "boom"))).toBe("saveFailed");
    expect(writeErrorKey(new Error("network"))).toBe("saveFailed");
  });
});

describe("expense category labels", () => {
  it("/expenses: the cost_category enum reads in Thai; typed text stays as typed", () => {
    const qc = new QueryClient();
    qc.setQueryData(["module", "/api/v2/finance/expenses"], {
      items: [
        { id: "e1", claim_no: "EXP-1", category: "inventory", status: "paid", net_baht: "12.84" },
        { id: "e2", claim_no: "EXP-2", category: "Utilities", status: "paid", net_baht: "1" },
      ],
      total: 2,
      has_more: false,
      org_id: "org-1",
    });
    const text = render(<ExpensesPage />, qc).replace(/<[^>]*>/g, "");
    expect(text).toContain("สินค้าคงคลัง");
    expect(text).toContain("Utilities");
    expect(text).not.toContain("inventory");
  });
});
