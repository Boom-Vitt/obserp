import { describe, expect, it } from "vitest";
import { InventoryPage, WarehousePage } from "../routes/ops";
import { SharedDomainPage } from "../routes/SharedDomainPage";
import { fire, settle, type FakeElement, type FakeNode } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

const tags = (node: FakeNode, tag: string) => elements(node).filter(el => el.nodeName === tag);
const texts = (node: FakeNode, tag: string) => tags(node, tag).map(el => el.textContent);
const rows = (node: FakeNode) => tags(node, "TR").filter(el => el.hasAttribute("data-opens"));
const classes = (node: FakeElement) => node.getAttribute("class") ?? "";
const button = (node: FakeNode, label: string) => tags(node, "BUTTON").find(el => el.textContent === label)!;
const open = (row: FakeElement) => fire(row, "onClick", { target: { closest: () => null } });
const warehouses = [
  { id: "w1", code: "MAIN", name: "Main warehouse", city: null, capacity_pct: 0 },
  { id: "w2", code: "2026-12", name: "North".repeat(30), city: "Road 12, North".repeat(15) },
];
const inventory = Array.from({ length: 27 }, (_, i) => ({
  id: "stock-" + i, sku: i === 0 || i === 7 ? "ABC-001-XYZ" : "SKU-" + i, name: "Pack 500 mg ".repeat(12),
  warehouse_name: "Main warehouse", warehouse_code: "WH-" + i, qty_on_hand: i,
  expired: Boolean(i & 1), near_expiry: Boolean(i & 2), under_reorder: Boolean(i & 4),
}));

describe.each(["th", "en"] as const)("QA365 stock and warehouse (%s)", locale => {
  const th = locale === "th";
  const language = () => localStorage.setItem("obserp:locale", locale);
  const missing = th ? "ไม่ระบุ" : "Not provided";
  const invalid = th ? "ข้อมูลไม่ถูกต้อง" : "Invalid value";
  const main = th ? "คลังหลัก" : "Main warehouse";
  const select = th ? "เลือกแถว" : "Select rows";
  const capacity = th ? "สต็อกเทียบเกณฑ์สูงสุด" : "Stock vs. maximum";
  const location = th ? "เมืองหรือที่อยู่" : "City or address";

  it("shows the same literal location and stock percentage in cards, rows and named detail", async () => {
    const cases = [
      [null, missing], ["", missing], ["  ", missing], ["0", "0%"], [" 12.5 ", "12.5%"], [133, "133%"],
      ["not known", invalid], [-1, invalid], [true, invalid], [[], invalid], [{}, invalid], ["0x10", invalid], ["1e999", invalid],
    ] as const;
    const items = [...warehouses, ...cases.map(([capacity_pct], i) => ({
      id: "extra-" + i, code: "W-" + i, name: "Test", city: i === 0 ? { private: "secret" } : "  ", capacity_pct,
    }))];
    const { container, get, fetcher } = await mountAiPage(<WarehousePage />, () => json({ items }), language);
    const cards = tags(container, "ARTICLE");
    expect(cards).toHaveLength(items.length);
    expect(texts(container, "TH").slice(2)).toEqual([location, capacity]);
    const expected = ["0%", missing, ...cases.map(([, text]) => text)];
    const displayed = rows(container).map(row => texts(row, "TD"));
    expect(displayed[0]).toEqual(["MAIN", main, missing, "0%"]);
    expect(displayed[1]).toEqual(["2026-12", warehouses[1].name, warehouses[1].city, missing]);
    expect(displayed.map(cells => cells[3])).toEqual(expected);
    expect(displayed[2][2]).toBe(invalid);
    for (const cells of displayed.slice(3)) expect(cells[2]).toBe(missing);
    cards.forEach((card, i) => {
      expect(texts(card, "P")).toEqual([location + " " + displayed[i][2], capacity + " " + expected[i]]);
      const meter = elements(card).find(el => classes(el).includes("cl-meter-track"));
      if (!expected[i].endsWith("%")) expect(meter).toBeUndefined();
      else expect(elements(meter!)[0].style.width).toBe(expected[i] === "133%" ? "100%" : expected[i]);
    });
    expect(classes(cards[1])).toContain("min-w-0");
    expect(classes(tags(cards[1], "P")[0])).toContain("text-sm");
    expect(container.textContent).not.toMatch(/Thailand|ประเทศไทย|secret|NaN|Infinity|\[object Object\]/);
    await open(rows(container)[1]);
    const dialog = get("record-view");
    const title = th ? "รายละเอียดคลังสินค้า" : "Warehouse details";
    expect(dialog.getAttribute("aria-label")).toBe(title);
    expect(texts(dialog, "H2")).toEqual([title]);
    expect(texts(dialog, "DD")).toEqual(displayed[1]);
    expect(fetcher).toHaveBeenCalledTimes(1);
  });

  it("removes cached warehouse cards and detail on failed refresh and recovers with fresh rows", async () => {
    let attempt = 0;
    const { container, client, get, fetcher } = await mountAiPage(<WarehousePage />, () => {
      attempt++;
      if (attempt === 2) return json({ message: "secret" }, 500);
      return json({ items: attempt === 1 ? warehouses : [{ ...warehouses[0], code: "NEW", capacity_pct: 37 }] });
    }, language);
    await open(rows(container)[0]);
    expect(texts(get("record-view"), "DD")).toContain("MAIN");
    const refresh = () => client.invalidateQueries({ queryKey: ["module", "/api/v2/ops/warehouse"] });
    await refresh();
    await settle();
    expect(get("error-state").getAttribute("role")).toBe("alert");
    expect(container.textContent).not.toMatch(/MAIN|North|secret/);
    expect(rows(container)).toHaveLength(0);
    await refresh();
    await settle();
    expect(texts(get("record-view"), "DD")).toEqual(["NEW", main, missing, "37%"]);
    expect(tags(container, "ARTICLE")).toHaveLength(1);
    expect(fetcher).toHaveBeenCalledTimes(3);
  });

  it("keeps 27 stock rows and all flag combinations readable with and without selection", async () => {
    const { container, click, get, fetcher } = await mountAiPage(<InventoryPage />, () => json({ items: inventory }), language);
    const table = tags(container, "TABLE")[0];
    const region = table.parentNode as FakeElement;
    expect(region.getAttribute("role")).toBe("region");
    expect(region.getAttribute("aria-labelledby")).toBe("title-inventory");
    expect(region.getAttribute("tabindex")).toBe("0");
    expect(classes(region)).toContain("overflow-x-auto");
    expect(classes(region)).toContain("sm:max-h-[60dvh]");
    expect(classes(region)).toContain("sm:overflow-y-auto");
    expect(classes(region)).toContain("sm:scroll-pt-14");
    expect(classes(table)).toContain("cl-table-stack");
    expect(classes(tags(table, "THEAD")[0])).toContain("sm:sticky");
    expect(rows(table)).toHaveLength(27);
    expect(container.textContent).toContain(th ? "ไม่ระบุหน่วยนับ" : "does not include count units");
    expect(classes(tags(rows(table)[0], "TD")[0])).toContain("font-mono");
    await click(button(container, select));
    expect(texts(table, "TH")[0]).toBe(th ? "เลือก" : "Select");
    const flags = th ? ["หมดอายุแล้ว", "ใกล้หมดอายุ", "ต่ำกว่าจุดสั่งซื้อ"] : ["Expired", "Near expiry", "Below reorder"];
    rows(table).forEach((row, i) => {
      const cells = tags(row, "TD");
      expect(classes(cells[1])).toContain("font-mono");
      expect(cells[1].getAttribute("data-label")).toBe(th ? "รหัสสินค้า" : "SKU");
      expect(tags(row, "INPUT")[0].getAttribute("aria-label")).toContain(inventory[i].sku);
      expect(cells[2].textContent).toBe(inventory[i].name);
      expect(cells[3].textContent).toBe(String(i));
      expect(cells[4].textContent).toContain("WH-" + i);
      expect(cells[5].textContent).toBe(flags.filter((_, bit) => i & (1 << bit)).join("") || "—");
    });
    await open(rows(table)[7]);
    const dialog = get("record-view");
    const title = th ? "รายละเอียดสินค้าคงคลัง" : "Inventory details";
    expect(texts(dialog, "H2")).toEqual([title]);
    expect(dialog.getAttribute("aria-label")).toBe(title);
    expect(texts(dialog, "DD").slice(0, 5)).toEqual(texts(rows(table)[7], "TD").slice(1));
    expect(texts(dialog, "DT").slice(-2)).toEqual(th ? ["หน่วย", "จุดสั่งซื้อ"] : ["Unit", "Reorder point"]);
    expect(texts(dialog, "DD").at(-2)).toContain(missing);
    expect(texts(dialog, "DD").at(-1)).toContain(th ? "ต่ำกว่าจำนวนขั้นต่ำของคลังนี้" : "below this warehouse’s minimum");
    expect(texts(dialog, "DD").at(-1)).toContain(th ? "ไม่ระบุจำนวนขั้นต่ำ" : "does not include the minimum quantity");
    expect(texts(dialog, "DD").at(-1)).not.toMatch(/\d/);
    expect(fetcher).toHaveBeenCalledTimes(1);
  });

  it.each(["warehouse", "inventory"])("reviews two distinct %s rows in both directions without extra reads", async route => {
    const stock = route === "inventory";
    const items = stock ? [inventory[0], inventory[7]] : warehouses;
    const { container, click, fetcher } = await mountAiPage(stock ? <InventoryPage /> : <WarehousePage />, () => json({ items }), language);
    const listed = rows(container).map(row => texts(row, "TD"));
    await click(button(container, select));
    for (const box of tags(container, "INPUT")) await fire(box, "onChange", { currentTarget: { checked: true } });
    await click(button(container, th ? "ตรวจรายการที่เลือก" : "Review selected"));
    const check = (i: number) => {
      const fields = texts(container, "DD");
      expect(fields.slice(0, listed[i].length)).toEqual(listed[i]);
      if (stock) {
        expect(fields.at(-2)).toContain(missing);
        expect(fields.at(-1)).toContain(i === 0 ? missing : th ? "ต่ำกว่าจำนวนขั้นต่ำ" : "below this warehouse’s minimum");
      }
    };
    check(0);
    await click(button(container, th ? "ถัดไป" : "Next"));
    check(1);
    await click(button(container, th ? "ก่อนหน้า" : "Previous"));
    check(0);
    expect(tags(container, "A")).toHaveLength(0);
    expect(fetcher.mock.calls.map(([url, init]) => [url, init?.method ?? "GET"])).toEqual([["/api/v2/ops/" + route, "GET"]]);
  });
});

it.each(["products", "vendors"] as const)("keeps the existing %s wrapper and SKU styling", async routeKey => {
  const { container } = await mountAiPage(
    <SharedDomainPage routeKey={routeKey} endpoint={"/api/v2/" + routeKey} columns={[{ key: "sku", label: "SKU" }]} />,
    () => json({ items: [{ id: "one", sku: "SKU-1" }] }),
  );
  expect(classes(tags(container, "THEAD")[0]).includes("sm:sticky")).toBe(routeKey === "products");
  expect(classes(tags(container, "TD")[0])).not.toContain("font-mono");
  expect((tags(container, "TABLE")[0].parentNode as FakeElement).hasAttribute("tabindex")).toBe(false);
});
