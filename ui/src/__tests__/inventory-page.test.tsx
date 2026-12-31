import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { AuthContext, type SessionInfo } from "../components/AuthGate";
import { I18nProvider } from "../lib/i18n";
import { InventoryPage } from "../routes/ops/index";

const SESSION: SessionInfo = {
  authenticated: true,
  email: "warehouse@creamledger.test",
  role: "member",
  permissions: ["inventory:access"],
};

function renderInventory(items: Array<Record<string, unknown>>): string {
  const qc = new QueryClient();
  qc.setQueryData(["module", "/api/v2/ops/inventory"], { items, total: items.length, has_more: false });
  return renderToStaticMarkup(
    <QueryClientProvider client={qc}>
      <I18nProvider>
        <AuthContext.Provider
          value={{ status: "authenticated", ready: true, session: SESSION, signOut: async () => {}, landing: false, clearLanding: () => {} }}
        >
          <InventoryPage />
        </AuthContext.Provider>
      </I18nProvider>
    </QueryClientProvider>,
  );
}

describe("inventory page (/inventory)", () => {
  it("shows Thai headers, store names, and the near-expiry and below-reorder badges", () => {
    const html = renderInventory([
      {
        id: "1",
        sku: "DRG-OK",
        name: "พาราเซตามอล 500 มก.",
        qty_on_hand: 180,
        warehouse_code: "PHARM",
        warehouse_name: "คลังยาเภสัชกรรม",
        near_expiry: false,
        under_reorder: false,
      },
      {
        id: "2",
        sku: "DRG-EXP",
        name: "เซฟไตรอะโซน 1 กรัม",
        qty_on_hand: 90,
        warehouse_code: "PHARM",
        warehouse_name: "คลังยาเภสัชกรรม",
        near_expiry: true,
        under_reorder: false,
      },
      {
        id: "3",
        sku: "SUP-LOW",
        name: "หน้ากากอนามัย N95",
        qty_on_hand: 22,
        warehouse_code: "MEDSUP",
        warehouse_name: "คลังเวชภัณฑ์",
        near_expiry: false,
        under_reorder: true,
      },
      {
        id: "4",
        sku: "DRG-PAST",
        name: "ยาหมดอายุ",
        qty_on_hand: 30,
        warehouse_code: "PHARM",
        warehouse_name: "คลังยาเภสัชกรรม",
        expired: true,
        near_expiry: false,
        under_reorder: false,
      },
      {
        id: "5",
        sku: "DRG-ALL",
        name: "อะดรีนาลีน 1 มก.",
        qty_on_hand: 12,
        warehouse_code: "BKK-01",
        expired: true,
        near_expiry: true,
        under_reorder: true,
      },
    ]);

    for (const heading of ["รหัสสินค้า", "รายการ", "คงเหลือ", "คลัง", "สถานะ"]) {
      expect(html).toContain(heading);
    }
    expect(html).toContain("คลังยาเภสัชกรรม");
    expect(html).toContain("คลังเวชภัณฑ์");
    expect(html).toContain("BKK-01");
    expect(html.match(/data-testid="inventory-expired"/g)).toHaveLength(2);
    expect(html.match(/data-testid="inventory-near-expiry"/g)).toHaveLength(2);
    expect(html.match(/data-testid="inventory-under-reorder"/g)).toHaveLength(2);
    expect(html).toContain("หมดอายุแล้ว");
    expect(html).toContain("ใกล้หมดอายุ");
    expect(html).toContain("ต่ำกว่าจุดสั่งซื้อ");
    expect(html).toContain(">—<");

    const comboRow = html.slice(html.indexOf("DRG-ALL"));
    expect(comboRow.indexOf("หมดอายุแล้ว")).toBeGreaterThan(-1);
    expect(comboRow.indexOf("หมดอายุแล้ว")).toBeLessThan(comboRow.indexOf("ใกล้หมดอายุ"));
    expect(comboRow.indexOf("ใกล้หมดอายุ")).toBeLessThan(comboRow.indexOf("ต่ำกว่าจุดสั่งซื้อ"));
  });
});
