import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { act } from "react";
import { expect, it, vi } from "vitest";
import { AuthContext } from "../components/AuthGate";
import { SupplyChainTab } from "../components/erp-suite/SupplyChainTab";
import type { ErpStockOnHand } from "../lib/erpSuiteApi";
import { FakeElement, fire } from "./fakeDom";
import { elements, mountAiPage } from "./mountAiPage";

const lot = "LOT" + "1234567890".repeat(9);
const rows: ErpStockOnHand[] = Array.from({ length: 27 }, (_, i) => ({
  sku: "TEST-" + i, name: "อุปกรณ์ทดสอบสำหรับคลังสินค้า Extended product description",
  warehouse_code: "WH", warehouse_name: i ? "" : "คลังสินค้าส่วนกลาง Central distribution warehouse",
  qty_on_hand: 7, unit: "กล่อง", reorder_min: i ? 0 : 12, lots_in_stock: 1,
  value_satang: i === 2 ? 123456 : undefined,
  under_reorder: !i, expired: false, near_expiry: false,
  expiring_lots: i ? [] : [{ lot_number: lot, expiry_date: "2030-01-01", quantity: 7, expired: false }],
}));

function mount(on_hand?: ErpStockOnHand[], locale = "en", permissions = ["inventory:access", "purchases:access"]) {
  return mountAiPage(
    <AuthContext.Provider value={{
      ready: true, status: "authenticated", session: { authenticated: true, permissions },
      signOut: async () => {}, clearLanding() {}, landing: false,
    }}>
      <SupplyChainTab data={{ on_hand, lots: [], three_way_matches: [], rfqs: [] }}
        asOf="2026-01-01" onLookupRecall={vi.fn()} />
    </AuthContext.Provider>,
    () => { throw new Error("Unexpected request"); },
    () => window.localStorage.setItem("obserp:locale", locale),
  );
}

const frameOf = (list: FakeElement) => elements(list).find(el => el.getAttribute("class") === "ex-desktop-table")!;
const tags = (root: FakeElement, tag: string) => elements(root).filter(el => el.tagName === tag);

it.each(["th", "en"])("keeps all seven stock fields on desktop and cards (%s)", async locale => {
  const { get } = await mount(rows, locale);
  const list = get("erp-on-hand-list");
  const frame = frameOf(list);
  const th = locale === "th";
  expect((list.parentNode as FakeElement).getAttribute("class")).toContain("ex-on-hand");
  expect(list.parentNode?.textContent).toContain((th ? "สต็อกคงคลังของคุณ" : "Your stock on hand") + "27");
  expect(tags(frame, "TH").map(el => el.textContent)).toEqual(th
    ? ["สินค้า", "คลัง", "คงเหลือ", "จุดสั่งซื้อ", "มูลค่า", "ล็อตใกล้หมดอายุ", "สถานะ"]
    : ["Product", "Warehouse", "On hand", "Reorder at", "Value", "Lots expiring", "Status"]);
  const cards = tags(list, "ARTICLE");
  const records = tags(frame, "TR").slice(1);
  expect(cards).toHaveLength(27);
  expect(records).toHaveLength(27);
  const values = tags(records[0], "TD").map(el => el.textContent);
  expect(values).toEqual([`TEST-0 · ${rows[0].name}`, rows[0].warehouse_name, "7 กล่อง", "12", "—",
    lot + " (2030-01-01)", th ? "ต่ำกว่าจุดสั่งซื้อ" : "Below reorder"]);
  expect(tags(cards[0], "DD").map(el => el.textContent)).toEqual(values);
  expect(tags(records[1], "TD").slice(1, 6).map(el => el.textContent)).toEqual(["WH", "7 กล่อง", "—", "—", "—"]);
  expect(tags(records[2], "TD")[4].textContent).toBe("1,234.56");
  expect(tags(cards[2], "DD")[4].textContent).toBe("1,234.56");
  expect(frame.firstChild?.nodeName).toBe("TABLE");
  expect(frame.getAttribute("role")).toBe("region");
  expect(frame.getAttribute("aria-labelledby")).toBe("on-hand-h");
  expect(frame.getAttribute("tabindex")).toBe("0");
  expect(frameOf(get("erp-rfq-list")).hasAttribute("tabindex")).toBe(false);
  for (const item of [records[0], cards[0]]) expect(item.getAttribute("tabindex")).toBe("0");
  await fire(records[0], "onClick", { target: { closest: () => null } });
  expect(get("record-view").textContent).toContain(lot);
});

it("removes the scroll tab stop while measured cards replace the table", async () => {
  const checks = new Map<FakeElement, () => void>();
  Object.defineProperty(FakeElement.prototype, "firstElementChild", { configurable: true, get() { return this.firstChild; } });
  vi.stubGlobal("ResizeObserver", class {
    constructor(private check: () => void) {}
    observe(el: FakeElement) { checks.set(el, this.check); }
    disconnect() {}
  });
  try {
    const { get } = await mount(rows);
    const list = get("erp-on-hand-list");
    const frame = frameOf(list);
    Object.assign(tags(frame, "TABLE")[0], { offsetWidth: 960 });
    for (const width of [620, 1200]) {
      Object.assign(frame, { clientWidth: width });
      await act(async () => checks.get(frame)!());
      expect(list.getAttribute("class")).toBe(width < 960 ? "ex-list is-stacked" : "ex-list");
      expect(frame.getAttribute("aria-hidden")).toBe(width < 960 ? "true" : null);
      expect(frame.getAttribute("tabindex")).toBe(width < 960 ? null : "0");
    }
  } finally {
    Reflect.deleteProperty(FakeElement.prototype, "firstElementChild");
  }
});

it("leaves empty stock without an extra tab stop", async () => {
  const { get } = await mount([]);
  expect(get("on-hand-empty").textContent).toContain("No stock");
  expect(frameOf(get("erp-on-hand-list")).hasAttribute("tabindex")).toBe(false);
});

it("keeps the legacy lot fallback when stock is absent", async () => {
  const { find, get } = await mount();
  expect(find("erp-on-hand-list")).toBeFalsy();
  expect(frameOf(get("erp-lots-list")).hasAttribute("role")).toBe(false);
});

it("keeps stock hidden from purchases-only users", async () => {
  const { find } = await mount(rows, "en", ["purchases:access"]);
  expect(find("erp-on-hand-list")).toBeFalsy();
});

it("scopes desktop sizing, wrapping, sticky headings and keyboard focus to stock", () => {
  const css = readFileSync(resolve(__dirname, "../components/erp-suite/erp-suite.css"), "utf8");
  const rule = (selector: string) => css.split(".ex-on-hand" + selector + " {")[1]?.split("}")[0] ?? "";
  expect(rule("")).toContain("grid-column: 1 / -1");
  expect(rule(" .ex-desktop-table")).toMatch(/max-height: [^;]+;\s+overflow: auto/);
  expect(rule(" .ex-desktop-table:focus-visible")).toContain("outline:");
  expect(rule(" .ex-table thead th")).toMatch(/position: sticky;\s+top: 0;[^}]*background-color: var\(--card\)/);
  expect(rule(" .ex-table th:first-child")).toContain("min-width: 14rem");
  expect(rule(" .ex-table th:nth-child(2)")).toContain("min-width: 12rem");
  expect(rule(" .ex-table td")).toContain("overflow-wrap: anywhere");
  expect(css).toMatch(/@media \(max-width: 839px\)\s*\{[\s\S]*?\.ex-desktop-table\s*\{\s*display: none;[\s\S]*?\.ex-mobile-cards\s*\{\s*display: grid;/);
});
