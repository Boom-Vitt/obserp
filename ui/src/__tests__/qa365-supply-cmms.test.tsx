import { act, useState, type ComponentProps } from "react";
import { describe, expect, it, vi } from "vitest";
import { AuthContext } from "../components/AuthGate";
import { OperationsTab } from "../components/erp-suite/OperationsTab";
import { SupplyChainTab } from "../components/erp-suite/SupplyChainTab";
import { createErpCmmsWorkOrder, evaluateThreeWayMatchLocal, type ErpCmmsAsset, type ErpOverviewData, type ErpStockLot } from "../lib/erpSuiteApi";
import { FakeElement, fire, settle } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

const date = "2026-12-17";
const line = { po_no: "PO-A", sku: "SKU-A", po_qty: 4, po_unit_satang: 1225, grn_no: "", grn_qty: 0 };
const lot: ErpStockLot = {
  lot_no: "LOT-A", sku: line.sku, item_name: "Test", warehouse_id: "WH-A", warehouse_name: "Test",
  qty: 4, expiry: "2027-01-01", unit: "box", unit_cost_satang: 1225, status: "AVAILABLE",
};
const asset = (asset_tag: string): ErpCmmsAsset => ({
  asset_tag, name_en: "Test", name_th: "ทดสอบ", department: "Test", next_pm_date: date,
  calibration_expiry: date, status: "OPERATIONAL",
});
const empty: ErpOverviewData["supply_chain"] = { lots: [], three_way_matches: [], rfqs: [] };
const ready = {
  ...empty, items: [{ sku: line.sku, name: "Test" }], warehouses: ["WH-A", "WH-B"],
  lots: [lot], purchase_order_lines: [line],
};
const received = { ...line, po_no: "PO-B", sku: "SKU-B", grn_no: "GRN-B", grn_qty: 1 };
const two = {
  ...ready, items: [...ready.items, { sku: received.sku, name: "Other" }],
  purchase_order_lines: [line, received],
  lots: [lot, { ...lot, lot_no: "LOT-B", warehouse_id: "WH-B" }, { ...lot, lot_no: "LOT-C", sku: received.sku }],
};
const grants = ["purchases:access", "purchases:create", "inventory:access", "inventory:create", "inventory:edit",
  "finance:access", "finance:edit", "cmms:access", "cmms:create", "tickets:access", "tickets:create"];
type State = { supply: typeof empty; assets: ErpCmmsAsset[]; busy: boolean };
const fieldName = (el: FakeElement) => el.getAttribute("name") ?? (el as FakeElement & { name?: string }).name;
const named = (form: FakeElement, name: string) => elements(form).find(el => fieldName(el) === name)!;
const options = (el: FakeElement) => elements(el).filter(o => o.tagName === "OPTION");
// The fake DOM does not synchronize selected options when React renders a controlled select.
const renderedValue = (el: FakeElement) =>
  (el as unknown as Record<string, { value?: string | number }>)[Object.keys(el).find(k => k.startsWith("__reactProps$"))!].value;
const button = (form: FakeElement) => elements(form).find(el => el.tagName === "BUTTON")!;
const change = async (el: FakeElement, value: string) => {
  Object.assign(el, { value });
  if (el.tagName === "SELECT" && renderedValue(el) === undefined) return; // Uncontrolled select
  await fire(el, "onChange", { target: el });
};
const submit = (form: FakeElement) => fire(form, "onSubmit", { preventDefault() {}, currentTarget: form });
// Dispatch twice before React has rendered a disabled button.
async function submitTwice(form: FakeElement) {
  const key = Object.keys(form).find(k => k.startsWith("__reactProps$"))!;
  const { onSubmit } = (form as unknown as Record<string, { onSubmit: (e: unknown) => void }>)[key];
  await act(async () => {
    for (let i = 0; i < 2; i++) onSubmit({ preventDefault() {}, currentTarget: form });
  });
  await settle();
}
const formOf = (el: FakeElement) => {
  let parent = el.parentNode;
  while (parent && parent.nodeName !== "FORM") parent = parent.parentNode;
  return parent as FakeElement;
};
const fill = (form: FakeElement, fields: Record<string, string>) => {
  for (const [key, value] of Object.entries(fields)) Object.assign(named(form, key), { value });
};

async function mount(initial: Partial<State> = {}, locale = "en", permissions = grants) {
  const work = vi.fn<NonNullable<ComponentProps<typeof OperationsTab>["onCreateWorkOrder"]>>().mockResolvedValue(undefined);
  const allocate = vi.fn<NonNullable<ComponentProps<typeof SupplyChainTab>["onAllocateFefo"]>>();
  const match = vi.fn<NonNullable<ComponentProps<typeof SupplyChainTab>["onEvaluateThreeWay"]>>();
  const respond = vi.fn(async () => json({ no: "TEST" }));
  let refresh: (patch: Partial<State>) => void;
  function Panels() {
    const [state, set] = useState<State>({ supply: empty, assets: [], busy: false, ...initial });
    refresh = patch => set(prev => ({ ...prev, ...patch }));
    return <AuthContext.Provider value={{
      ready: true, status: "authenticated", session: { authenticated: true, permissions },
      signOut: async () => {}, clearLanding() {}, landing: false,
    }}>
      <SupplyChainTab data={state.supply} asOf={date} isBusy={state.busy} onLookupRecall={vi.fn()}
        onAllocateFefo={permissions.includes("inventory:edit") ? allocate : undefined}
        onEvaluateThreeWay={permissions.includes("finance:edit") ? match : undefined} />
      <OperationsTab isBusy={state.busy} data={{ cmms_assets: state.assets, cmms_work_orders: [],
        helpdesk_tickets: [], projects: [], mrp_orders: [], fleet: [] }}
        onCreateWorkOrder={permissions.includes("cmms:create") ? work : undefined} onCreateTicket={vi.fn()} />
    </AuthContext.Provider>;
  }
  // Snapshot explicit DOM overrides, controlled values, then native first-option defaults.
  vi.stubGlobal("FormData", class {
    private values = new Map<string, string>();
    constructor(form: FakeElement) {
      for (const el of elements(form)) {
        const name = fieldName(el);
        const first = options(el)[0];
        if (name) this.values.set(name, String((el as FakeElement & { value?: string }).value ?? renderedValue(el)
          ?? first?.getAttribute("value") ?? first?.textContent ?? ""));
      }
    }
    get(name: string) { return this.values.get(name) ?? null; }
  });
  const page = await mountAiPage(<Panels />, respond, () => window.localStorage.setItem("obserp:locale", locale));
  const wo = () => formOf(page.get("cmms-wo-submit"));
  const summary = () => elements(wo()).find(el => el.tagName === "INPUT")!;
  const selects = () => elements(wo()).filter(el => el.tagName === "SELECT");
  const description = (el: FakeElement) => elements(page.container).find(n => n.getAttribute("id") === el.getAttribute("aria-describedby") && n.hasAttribute("id"))?.textContent;
  const requests = () => page.fetcher.mock.calls.map(([url, init]) => [url, init?.method, JSON.parse(String(init?.body))]);
  return { ...page, update: (patch: Partial<State>) => act(async () => refresh(patch)), wo, summary,
    selects, description, work, allocate, match, requests, respond };
}

describe("Supply prerequisites", () => {
  it.each(["en", "th"])("explains each missing selector in %s and distinguishes fully received lines", async locale => {
    const ui = await mount({ supply: { ...empty, lots: [{ ...lot, qty: 0 }, { ...lot, warehouse_id: "" }] } }, locale);
    const th = locale === "th";
    const po = ui.get("create-purchase-order");
    const grn = ui.get("save-goods-receipt");
    for (const form of [po, grn]) {
      const group = elements(form).find(el => el.tagName === "FIELDSET")!;
      expect(group.hasAttribute("disabled")).toBe(true);
      expect(ui.description(group)).toBeTruthy();
    }
    expect(po.textContent).toContain(th ? "ไม่มีสินค้า" : "No items");
    expect(grn.textContent).toContain(th ? "ไม่มีรายการสั่งซื้อค้างรับ" : "No open PO lines");
    expect(grn.textContent).toContain(th ? "ไม่มีคลังสินค้า" : "No warehouses");
    expect(ui.description(ui.get("fefo-sku-select"))).toContain(th ? "ยอดคงเหลือ" : "positive stock");
    expect(ui.description(ui.get("fefo-warehouse-select"))).toBe(ui.description(ui.get("fefo-sku-select")));
    expect(ui.description(ui.get("three-way-po-select"))).toContain(th ? "ไม่มีรายการสั่งซื้อ" : "No PO lines");
    for (const id of ["fefo-sku-select", "fefo-warehouse-select", "three-way-po-select"]) expect(ui.get(id).hasAttribute("disabled")).toBe(true);
    await ui.update({ supply: { ...ready, purchase_order_lines: [{ ...line, grn_qty: 4 }] } });
    expect(grn.textContent).toContain(th ? "ไม่มีรายการสั่งซื้อค้างรับ" : "No open PO lines");
    expect(grn.textContent).not.toContain(th ? "ไม่มีคลังสินค้า" : "No warehouses");
    expect(ui.get("three-way-po-select").hasAttribute("disabled")).toBe(false);
    await ui.update({ supply: { ...ready, warehouses: [] } });
    expect(grn.textContent).not.toContain(th ? "ไม่มีรายการสั่งซื้อค้างรับ" : "No open PO lines");
    expect(grn.textContent).toContain(th ? "ไม่มีคลังสินค้า" : "No warehouses");
    expect(grn.textContent).toContain(th ? "ไม่มีวันหมดอายุ" : "never expires");
  });

  it("rejects direct submits through disabled forms and selectors", async () => {
    const ui = await mount();
    const po = ui.get("create-purchase-order");
    fill(po, { price: "12.25" });
    for (const form of [po, ui.get("save-goods-receipt"), formOf(ui.get("fefo-allocate-btn")), formOf(ui.get("three-way-eval-btn"))]) await submit(form);
    expect([ui.fetcher.mock.calls, ui.allocate.mock.calls, ui.match.mock.calls]).toEqual([[], [], []]);
  });

  it("keeps the PO payload, blocks repeat writes in flight and retries after a failure", async () => {
    const ui = await mount({ supply: ready });
    const po = ui.get("create-purchase-order");
    fill(po, { no: " PO-1 ", supplier: " Vendor ", date, qty: "2", price: "12.25" });
    let finish!: (response: Response) => void;
    ui.respond.mockReturnValueOnce(new Promise(resolve => { finish = resolve; }));
    await submitTwice(po);
    expect(ui.requests()).toEqual([["/api/v2/erp/supply/purchase-orders", "POST",
      { no: "PO-1", supplier: "Vendor", date, lines: [{ sku: line.sku, qty: 2, unit_price_satang: 1225 }] }]]);
    await submit(po);
    expect(ui.fetcher).toHaveBeenCalledTimes(1);
    finish(json({}, 400));
    await settle();
    await submit(po);
    expect(ui.requests()).toEqual([ui.requests()[0], ui.requests()[0]]);
  });

  it("requires a deliberate warehouse and keeps blank expiry and receipt fields", async () => {
    const ui = await mount({ supply: ready });
    const grn = ui.get("save-goods-receipt");
    const warehouse = named(grn, "warehouse");
    fill(grn, { no: " GRN-1 ", date, lot: " TEST-LOT ", qty: "2" });
    await submit(grn);
    expect(ui.fetcher).not.toHaveBeenCalled();
    expect(options(warehouse)[0].getAttribute("value")).toBe("");
    await change(warehouse, "WH-B");
    await submitTwice(grn);
    expect(ui.requests()).toEqual([["/api/v2/erp/supply/goods-receipts", "POST",
      { no: "GRN-1", po_no: "PO-A", date, lines: [{ sku: "SKU-A", lot_no: "TEST-LOT", warehouse: "WH-B", qty: 2, expiry: "" }] }]]);
  });

  it("does not replace withdrawn item, PO, warehouse or stock choices silently", async () => {
    const ui = await mount({ supply: ready });
    await change(ui.get("fefo-qty-input"), "150");
    const po = ui.get("create-purchase-order");
    const grn = ui.get("save-goods-receipt");
    fill(po, { price: "12.25", qty: "1", no: "PO-1", date, supplier: "Test" });
    fill(grn, { no: "GRN-1", date, lot: "TEST", qty: "1" });
    await change(named(grn, "warehouse"), "WH-B");
    await change(named(grn, "po"), "PO-A:SKU-A");
    await change(ui.get("three-way-po-select"), "PO-A:SKU-A");
    await change(ui.get("three-way-bill-no"), "TEST");
    await change(ui.get("fefo-warehouse-select"), "WH-A");
    await ui.update({ supply: { ...ready, warehouses: ["WH-A"], lots: [{ ...lot, warehouse_id: "WH-B" }] } });
    await submit(grn);
    await submit(formOf(ui.get("fefo-allocate-btn")));
    await ui.update({ supply: { ...ready, items: [{ sku: "SKU-B", name: "Other" }],
      purchase_order_lines: [{ ...line, po_no: "PO-B" }], lots: [{ ...lot, sku: "SKU-B" }] } });
    await submit(po);
    await submit(grn);
    await submit(formOf(ui.get("three-way-eval-btn")));
    await submit(formOf(ui.get("fefo-allocate-btn")));
    expect([ui.fetcher.mock.calls, ui.allocate.mock.calls, ui.match.mock.calls]).toEqual([[], [], []]);
    await change(named(grn, "po"), "PO-B:SKU-A");
    await change(named(grn, "warehouse"), "WH-A");
    await submit(grn);
    expect(ui.requests()[0][2]).toMatchObject({ po_no: "PO-B", lines: [{ warehouse: "WH-A" }] });
  });

  it("lets users select refreshed options without sending an old draft to a replacement PO", async () => {
    const ui = await mount({ supply: ready });
    await change(ui.get("fefo-qty-input"), "150");
    const bill = formOf(ui.get("three-way-eval-btn"));
    const fefo = formOf(ui.get("fefo-allocate-btn"));
    const next = { ...line, po_no: "PO-B", sku: "SKU-B" };
    await change(ui.get("three-way-bill-no"), "INV");
    await ui.update({ supply: { ...empty, purchase_order_lines: [{ ...line, sku: "" }] } });
    expect(ui.get("three-way-po-select").hasAttribute("disabled")).toBe(true);
    await ui.update({ supply: { ...ready, items: [{ sku: "SKU-B", name: "Other" }],
      lots: [{ ...lot, sku: "SKU-B" }], purchase_order_lines: [next] } });
    await submit(bill);
    await submit(fefo);
    expect([ui.allocate.mock.calls, ui.match.mock.calls]).toEqual([[], []]);
    await change(ui.get("three-way-po-select"), "PO-B:SKU-B");
    await change(ui.get("fefo-sku-select"), "SKU-B");
    await submit(bill);
    await submit(fefo);
    expect(ui.match.mock.calls).toEqual([[{ ...next, bill_no: "INV", bill_qty: 1, bill_unit_satang: 1225 }]]);
    expect(ui.allocate.mock.calls).toEqual([[{ sku: "SKU-B", warehouse_id: "WH-A", qty: 150 }]]);
    const po = ui.get("create-purchase-order");
    await change(named(po, "sku"), "SKU-B");
    fill(po, { price: "12.25", qty: "1", no: "PO-1", date, supplier: "Test" });
    await submit(po);
    expect(ui.requests()).toEqual([["/api/v2/erp/supply/purchase-orders", "POST",
      { no: "PO-1", supplier: "Test", date, lines: [{ sku: "SKU-B", qty: 1, unit_price_satang: 1225 }] }]]);
  });

  it("guards blank bills, busy and pending actions, keeping FEFO and unreceived PO inputs intact", async () => {
    const ui = await mount({ supply: ready, busy: true });
    await change(ui.get("fefo-qty-input"), "150");
    const fefo = formOf(ui.get("fefo-allocate-btn"));
    const bill = formOf(ui.get("three-way-eval-btn"));
    await change(ui.get("three-way-bill-no"), "INV");
    await submit(fefo);
    await submit(bill);
    await ui.update({ busy: false });
    await change(ui.get("three-way-bill-no"), "  ");
    await submit(bill);
    expect([ui.allocate.mock.calls, ui.match.mock.calls]).toEqual([[], []]);
    await change(ui.get("three-way-bill-no"), " INV ");
    ui.allocate.mockReturnValue(new Promise(() => {}));
    ui.match.mockReturnValue(new Promise(() => {}));
    for (const form of [fefo, bill]) {
      await submitTwice(form);
      await submit(form);
    }
    expect(ui.allocate.mock.calls).toEqual([[{ sku: line.sku, warehouse_id: "WH-A", qty: 150 }]]);
    expect(ui.match.mock.calls).toEqual([[{ ...line, bill_no: "INV", bill_qty: 1, bill_unit_satang: 1225 }]]);
  });
});

describe.each(["en", "th"])("Supply and equipment refresh (%s)", locale => {
  const th = locale === "th";

  it("starts without a quantity or allocation and previews only an explicit quantity", async () => {
    const ui = await mount({ supply: ready }, locale);
    const qty = ui.get("fefo-qty-input");
    expect(renderedValue(qty)).toBe("");
    expect(ui.description(qty)).toBeUndefined();
    expect(ui.find("fefo-result")).toBeNull();
    expect(ui.get("fefo-allocate-btn").hasAttribute("disabled")).toBe(true);
    await submit(formOf(qty));
    await change(qty, "3");
    expect(ui.get("fefo-result").textContent).toContain("3/3");
    expect(ui.allocate).not.toHaveBeenCalled();
  });

  it("does not issue one unit for a blank quantity", async () => {
    const ui = await mount({ supply: ready }, locale);
    const qty = ui.get("fefo-qty-input");
    await change(qty, "");
    await submit(formOf(qty));
    expect(ui.allocate.mock.calls).toEqual([]);
    expect(ui.find("fefo-result")).toBeNull();
    expect(ui.get("fefo-allocate-btn").hasAttribute("disabled")).toBe(true);
    expect(ui.description(qty)).toContain(th ? "จำนวนเต็ม" : "whole number");
  });

  it("previews and submits only exact positive whole quantities through the safe limit", async () => {
    const ui = await mount({ supply: ready }, locale);
    const qty = ui.get("fefo-qty-input");
    const issue = ui.get("fefo-allocate-btn");
    for (const input of [" ", "0", "-1", "1.5", "1.00000000000000001", "1e2", "0x10", "NaN", "Infinity", "1e309", "1kg", "9007199254740992"]) {
      await change(qty, input);
      await submit(formOf(qty));
      expect(ui.allocate.mock.calls, input).toEqual([]);
      expect(issue.hasAttribute("disabled")).toBe(true);
      expect(ui.find("fefo-result")).toBeNull();
      expect(qty.getAttribute("aria-invalid")).toBe("true");
      expect(ui.description(qty)).toContain(th ? "จำนวนเต็ม" : "whole number");
    }
    for (const input of ["1", "002", "9007199254740991"]) {
      await change(qty, input);
      expect(ui.description(qty)).toBeUndefined();
      expect(issue.hasAttribute("disabled")).toBe(false);
      expect(ui.get("fefo-result").textContent).toContain("/" + Number(input));
      await submitTwice(formOf(qty));
    }
    expect(ui.allocate.mock.calls).toEqual([1, 2, Number.MAX_SAFE_INTEGER].map(qty => [{ sku: line.sku, warehouse_id: "WH-A", qty }]));
  });

  it("retains default B when A receives stock, using refreshed B quantities and price", async () => {
    const ui = await mount({ supply: two }, locale);
    const po = ui.get("three-way-po-select");
    expect(renderedValue(po)).toBe("PO-B:SKU-B");
    await change(ui.get("three-way-bill-no"), "INV");
    const updated = { ...received, po_qty: 8, grn_qty: 3, grn_no: "GRN-2", po_unit_satang: 2345 };
    await ui.update({ supply: { ...two, purchase_order_lines: [{ ...line, grn_qty: 1 }, updated] } });
    await submit(formOf(po));
    expect(ui.match.mock.calls).toEqual([[{ ...updated, bill_no: "INV", bill_qty: 1, bill_unit_satang: 2345 }]]);
    expect(renderedValue(po)).toBe("PO-B:SKU-B");
    expect(renderedValue(ui.get("three-way-grn-qty"))).toBe(3);
    expect(elements(formOf(po)).filter(el => el.tagName === "INPUT").map(renderedValue)).toEqual(["INV", 8, "23.45", 3, "1", "23.45"]);
  });

  it("keeps present selections on reorder and requires deliberate reselection after withdrawal and return", async () => {
    const assets = [asset("A"), asset("B")];
    const ui = await mount({ supply: two, assets }, locale);
    await change(ui.get("fefo-qty-input"), "150");
    const po = ui.get("create-purchase-order");
    const grn = ui.get("save-goods-receipt");
    const item = named(po, "sku"), order = named(grn, "po"), wh = named(grn, "warehouse");
    const stock = ui.get("fefo-sku-select"), location = ui.get("fefo-warehouse-select");
    const bill = ui.get("three-way-po-select"), equipment = ui.selects()[0];
    const choices = [item, order, wh, stock, location, bill, equipment];
    const values = ["SKU-B", "PO-B:SKU-B", "WH-B", "SKU-B", "WH-A", "PO-B:SKU-B", "B"];
    const choose = async () => {
      for (const [i, el] of choices.entries()) if (el !== location) await change(el, values[i]);
    };
    await choose();
    await change(ui.get("three-way-bill-no"), "INV");
    await change(ui.summary(), "Check");
    fill(po, { no: "PO-1", supplier: "Test", date, qty: "1", price: "12.25" });
    fill(grn, { no: "GRN-1", date, lot: "TEST", qty: "1" });
    await ui.update({ supply: { ...two, items: [...two.items].reverse(), warehouses: ["WH-B", "WH-A"],
      purchase_order_lines: [received, line], lots: [...two.lots].reverse() }, assets: [...assets].reverse() });
    expect(choices.map(el => renderedValue(el) ?? (el as FakeElement & { value?: string }).value)).toEqual(values);
    await ui.update({ supply: { ...ready, warehouses: ["WH-A"] }, assets: [assets[0]] });
    await ui.update({ supply: two, assets });
    const forms = [po, grn, formOf(stock), formOf(bill), ui.wo()];
    for (const form of forms) await submit(form);
    expect([ui.fetcher.mock.calls, ui.allocate.mock.calls, ui.match.mock.calls, ui.work.mock.calls]).toEqual([[], [], [], []]);
    expect(choices.map(renderedValue)).toEqual(choices.map(() => ""));
    for (const el of choices) expect(ui.description(el)).toMatch(th ? /เลือก/ : /select/i);
    for (const form of forms) expect(button(form).hasAttribute("disabled")).toBe(true);
    await choose();
    for (const form of forms) await submit(form);
    expect(ui.requests()).toEqual([
      ["/api/v2/erp/supply/purchase-orders", "POST", { no: "PO-1", supplier: "Test", date, lines: [{ sku: "SKU-B", qty: 1, unit_price_satang: 1225 }] }],
      ["/api/v2/erp/supply/goods-receipts", "POST", { no: "GRN-1", po_no: "PO-B", date, lines: [{ sku: "SKU-B", lot_no: "TEST", warehouse: "WH-B", qty: 1, expiry: "" }] }],
    ]);
    expect(ui.allocate.mock.calls).toEqual([[{ sku: "SKU-B", warehouse_id: "WH-A", qty: 150 }]]);
    expect(ui.match.mock.calls).toEqual([[{ ...received, bill_no: "INV", bill_qty: 1, bill_unit_satang: 1225 }]]);
    expect(ui.work.mock.calls).toEqual([[{ asset_tag: "B", wo_type: "PM", priority: "NORMAL", summary: "Check" }]]);
  });

  it("withdraws only the missing warehouses, even when they return under the same SKU and PO", async () => {
    const ui = await mount({ supply: two }, locale);
    await change(ui.get("fefo-qty-input"), "150");
    const grn = ui.get("save-goods-receipt");
    const wh = named(grn, "warehouse"), location = ui.get("fefo-warehouse-select");
    fill(grn, { no: "GRN-1", date, lot: "TEST", qty: "1" });
    for (const el of [wh, location]) await change(el, "WH-B");
    await ui.update({ supply: { ...ready, warehouses: ["WH-A"] } });
    await ui.update({ supply: two });
    for (const el of [wh, location]) await submit(formOf(el));
    expect([ui.requests(), ui.allocate.mock.calls]).toEqual([[], []]);
    expect(renderedValue(named(grn, "po"))).toBe("PO-A:SKU-A");
    expect(renderedValue(ui.get("fefo-sku-select"))).toBe("SKU-A");
    for (const el of [wh, location]) {
      expect(renderedValue(el)).toBe("");
      expect(ui.description(el)).toContain(th ? "คลัง" : "warehouse");
      await change(el, "WH-B");
      await submit(formOf(el));
    }
    expect(ui.requests()).toHaveLength(1);
    expect(ui.allocate.mock.calls).toEqual([[{ sku: line.sku, warehouse_id: "WH-B", qty: 150 }]]);
  });

  it("rejects mismatched submitted item, line and warehouse even if all options are available", async () => {
    const ui = await mount({ supply: two }, locale);
    const po = ui.get("create-purchase-order"), grn = ui.get("save-goods-receipt");
    await change(named(grn, "warehouse"), "WH-A");
    fill(po, { no: "PO-1", supplier: "Test", date, qty: "1", price: "12.25", sku: "SKU-B" });
    fill(grn, { no: "GRN-1", date, lot: "TEST", qty: "1", po: "PO-B:SKU-B" });
    await submit(po);
    await submit(grn);
    fill(grn, { po: "PO-A:SKU-A", warehouse: "WH-B" });
    await submit(grn);
    expect(ui.requests()).toEqual([]);
    for (const form of [po, grn]) expect(ui.description(button(form))).toMatch(th ? /เลือก/ : /select/i);
  });

  it("blocks direct submit when the controls disagree with the rendered draft", async () => {
    const ui = await mount({ supply: two, assets: [asset("A"), asset("B")] }, locale);
    await change(ui.get("fefo-qty-input"), "150");
    await change(ui.get("three-way-bill-no"), "INV");
    await change(ui.summary(), "Check");
    // Simulate changes with no corresponding change event.
    const qty = ui.get("fefo-qty-input"), bill = ui.get("three-way-po-select"), equipment = ui.selects()[0];
    Object.assign(qty, { value: "" });
    Object.assign(bill, { value: "PO-A:SKU-A" });
    Object.assign(equipment, { value: "B" });
    for (const control of [qty, bill, equipment]) await submit(formOf(control));
    expect([ui.allocate.mock.calls, ui.match.mock.calls, ui.work.mock.calls]).toEqual([[], [], []]);
    expect(ui.description(qty)).toContain(th ? "จำนวนเต็ม" : "whole number");
    for (const el of [bill, equipment]) expect(ui.description(el)).toMatch(th ? /เลือก/ : /select/i);
    await change(qty, "2");
    const warehouse = ui.get("fefo-warehouse-select");
    Object.assign(warehouse, { value: "WH-B" });
    await submit(formOf(qty));
    expect(ui.allocate).not.toHaveBeenCalled();
    expect(ui.description(warehouse)).toContain(th ? "คลัง" : "warehouse");
  });

  it("retains an explicit warehouse on reorder and clears the receipt result when the line closes", async () => {
    const ui = await mount({ supply: two }, locale);
    const grn = ui.get("save-goods-receipt"), wh = named(grn, "warehouse"), order = named(grn, "po");
    const stockWh = ui.get("fefo-warehouse-select");
    for (const el of [wh, stockWh]) await change(el, "WH-B");
    await ui.update({ supply: { ...two, purchase_order_lines: [received, line], lots: [...two.lots].reverse(), warehouses: ["WH-B", "WH-A"] } });
    expect([wh, stockWh, order].map(renderedValue)).toEqual(["WH-B", "WH-B", "PO-A:SKU-A"]);
    fill(grn, { no: "GRN-1", date, lot: "TEST", qty: "1" });
    await submit(grn);
    expect(ui.requests()).toHaveLength(1);
    expect(ui.container.textContent).toContain(th ? "บันทึกแล้ว TEST" : "Saved TEST");
    await ui.update({ supply: { ...two, purchase_order_lines: [{ ...line, grn_qty: line.po_qty }, received] } });
    await ui.update({ supply: two });
    await submit(grn);
    expect(ui.requests()).toHaveLength(1);
    expect([renderedValue(order), renderedValue(wh)]).toEqual(["", "WH-B"]);
    expect(ui.container.textContent).not.toContain(th ? "บันทึกแล้ว TEST" : "Saved TEST");
  });

  it("ignores late failures for withdrawn choices and keeps reappearing choices unselected", async () => {
    const ui = await mount({ supply: ready, assets: [asset("A")] }, locale);
    await change(ui.get("fefo-qty-input"), "150");
    let fail!: (e: Error) => void;
    const pending = new Promise<never>((_, reject) => { fail = reject; });
    ui.work.mockReturnValueOnce(pending);
    ui.allocate.mockReturnValueOnce(pending);
    ui.match.mockReturnValueOnce(pending);
    await change(ui.get("three-way-bill-no"), "INV");
    await change(ui.summary(), "Check");
    const forms = [formOf(ui.get("fefo-allocate-btn")), formOf(ui.get("three-way-eval-btn")), ui.wo()];
    for (const form of forms) await submitTwice(form);
    await ui.update({ supply: empty, assets: [] });
    await ui.update({ supply: ready, assets: [asset("A")] });
    await act(async () => fail(new Error("LATE")));
    expect(ui.container.textContent).not.toMatch(/LATE|Please try again|กรุณาลองอีกครั้ง/);
    for (const form of forms) await submit(form);
    for (const callback of [ui.allocate, ui.match, ui.work]) expect(callback).toHaveBeenCalledTimes(1);
  });

  it("clears saved results when choices disappear and does not revive them on reselection", async () => {
    const ui = await mount({ supply: two }, locale);
    await change(ui.get("fefo-qty-input"), "150");
    ui.allocate.mockResolvedValueOnce({ sku: line.sku, requested_qty: 150, allocated_qty: 150, shortage_qty: 0,
      picks: [], blocked_lots: [], status: "ALLOCATED" });
    ui.match.mockImplementationOnce(async input => ({ ...evaluateThreeWayMatchLocal(input), id: "TEST-MATCH", vendor_name: "Test" }));
    await change(ui.get("three-way-bill-no"), "INV");
    await submit(formOf(ui.get("fefo-allocate-btn")));
    await submit(formOf(ui.get("three-way-eval-btn")));
    expect(ui.get("fefo-result").textContent).toContain("150/150");
    expect(ui.get("three-way-status").textContent).toContain("TEST-MATCH");
    await ui.update({ supply: empty });
    expect(ui.find("fefo-result")?.textContent).toBeUndefined();
    await ui.update({ supply: two });
    await change(ui.get("fefo-sku-select"), line.sku);
    await change(ui.get("three-way-po-select"), "PO-B:SKU-B");
    expect(ui.get("fefo-result").textContent).toContain("4/150");
    expect(ui.get("three-way-status").textContent).not.toContain("TEST-MATCH");
  });

  it("drops obsolete feedback on edits, permits retry and updates the match after a receipt refresh", async () => {
    const ui = await mount({ supply: two }, locale);
    await change(ui.get("fefo-qty-input"), "150");
    const issue = formOf(ui.get("fefo-allocate-btn")), bill = formOf(ui.get("three-way-eval-btn"));
    ui.allocate.mockRejectedValueOnce(new Error("TEST-ISSUE"));
    ui.match.mockRejectedValueOnce(new Error("TEST-BILL"))
      .mockImplementationOnce(async input => ({ ...evaluateThreeWayMatchLocal(input), id: "OLD-MATCH", vendor_name: "Test" }));
    await change(ui.get("three-way-bill-no"), "INV");
    await submit(issue);
    await submit(bill);
    expect(ui.container.textContent).toContain("TEST-ISSUE");
    expect(ui.container.textContent).toContain("TEST-BILL");
    await change(ui.get("fefo-qty-input"), "3");
    await change(ui.get("three-way-bill-no"), "INV-2");
    expect(ui.container.textContent).not.toMatch(/TEST-ISSUE|TEST-BILL/);
    await submit(issue);
    await submit(bill);
    expect(ui.allocate).toHaveBeenCalledTimes(2);
    expect(ui.match).toHaveBeenCalledTimes(2);
    expect(ui.get("three-way-status").textContent).toContain("OLD-MATCH");
    await ui.update({ supply: { ...two, purchase_order_lines: [line, { ...received, grn_qty: 0 }] } });
    expect(ui.get("three-way-status").textContent).toContain("NO_GRN_RECEIPT");
    expect(ui.get("three-way-status").textContent).not.toContain("OLD-MATCH");
  });
});

describe("CMMS work orders", () => {
  it.each([["PM", "preventive", "normal"], ["CALIBRATION", "calibration", "normal"], ["CORRECTIVE", "corrective", "high"]])("preserves %s wire fields through mocked fetch", async (choice, type, priority) => {
    const ui = await mount({ assets: [asset("TEST-A")] });
    ui.work.mockImplementationOnce(async input => { await createErpCmmsWorkOrder(input); });
    await change(ui.selects()[1], choice);
    await change(ui.summary(), "  Check belt  ");
    await submitTwice(ui.wo());
    expect(ui.requests()).toEqual([["/api/v2/erp/ops/cmms/work-orders", "POST",
      { equipment_code: "TEST-A", summary: "Check belt", type, priority }]]);
  });

  it("rejects malformed equipment references and lets the user select a valid refreshed asset", async () => {
    const ui = await mount({ assets: [asset(" "), asset("A".repeat(41))] });
    await change(ui.summary(), "Check");
    await submit(ui.wo());
    await ui.update({ assets: [asset("A".repeat(40))] });
    await submit(ui.wo());
    expect(ui.work).not.toHaveBeenCalled();
    await change(ui.selects()[0], "A".repeat(40));
    await submit(ui.wo());
    expect(ui.work).toHaveBeenCalledTimes(1);
  });

  it.each(["en", "th"])("rejects a missing asset and links the reason in %s", async locale => {
    const ui = await mount({}, locale);
    await change(ui.summary(), "Check");
    await submit(ui.wo());
    expect(ui.work.mock.calls).toEqual([]);
    expect(ui.get("cmms-wo-submit").hasAttribute("disabled")).toBe(true);
    expect(ui.description(ui.selects()[0])).toContain(locale === "th" ? "ไม่มีเครื่องมือ" : "No equipment");
  });

  it.each(["en", "th"])("rejects blank, control and overlong summaries, then clears linked errors in %s", async locale => {
    const ui = await mount({ assets: [asset("TEST-A")] }, locale);
    for (const value of ["", "   ", "A\u007fB", "ก".repeat(201)]) {
      await change(ui.summary(), value);
      await submit(ui.wo());
      expect(ui.work.mock.calls).toEqual([]);
      expect(ui.summary().getAttribute("aria-invalid")).toBe("true");
      expect(ui.description(ui.summary())).toMatch(locale === "th" ? /รายละเอียดงาน/ : /summary/i);
    }
    const summary = "𐐀".repeat(200);
    await change(ui.summary(), "  " + summary + " ");
    expect(ui.summary().getAttribute("aria-invalid")).not.toBe("true");
    await submit(ui.wo());
    expect(ui.work.mock.calls).toEqual([[{ asset_tag: "TEST-A", summary, wo_type: "PM", priority: "NORMAL" }]]);
  });

  it("requires reselection after withdrawal, even if other equipment exists", async () => {
    const ui = await mount({ assets: [asset("TEST-A"), asset("TEST-B")] });
    await change(ui.selects()[0], "TEST-B");
    await change(ui.summary(), "Check");
    await ui.update({ assets: [asset("TEST-A")] });
    await submit(ui.wo());
    expect(ui.work.mock.calls).toEqual([]);
    expect(ui.description(ui.selects()[0])).toMatch(/select/i);
    await change(ui.selects()[0], "TEST-A");
    await submit(ui.wo());
    expect(ui.work.mock.calls).toEqual([[{ asset_tag: "TEST-A", summary: "Check", wo_type: "PM", priority: "NORMAL" }]]);
  });

  it("guards busy and pending, retains input on failure and allows one corrected retry", async () => {
    const ui = await mount({ busy: true, assets: [asset("TEST-A")] });
    await change(ui.selects()[1], "CORRECTIVE");
    await change(ui.summary(), " Tighten bolts ");
    await submit(ui.wo());
    expect(ui.work).not.toHaveBeenCalled();
    await ui.update({ busy: false });
    let fail!: (error: Error) => void;
    ui.work.mockReturnValueOnce(new Promise((_, reject) => { fail = reject; }));
    await submitTwice(ui.wo());
    await submit(ui.wo());
    expect(ui.get("cmms-wo-submit").hasAttribute("disabled")).toBe(true);
    expect(ui.work).toHaveBeenCalledTimes(1);
    await act(async () => fail(new Error("private failure")));
    expect(ui.wo().textContent).toContain("Please try again");
    expect(ui.wo().textContent).not.toContain("private failure");
    await submit(ui.wo());
    const input = { asset_tag: "TEST-A", wo_type: "CORRECTIVE", priority: "HIGH", summary: "Tighten bolts" };
    expect(ui.work.mock.calls).toEqual([[input], [input]]);
    expect((ui.summary() as FakeElement & { value: string }).value).toBe("");
  });

  it.each(["en", "th"])("localizes type and priority options without changing values in %s", async locale => {
    const ui = await mount({ assets: [asset("TEST-A")] }, locale);
    const types = ui.selects()[1];
    const priority = elements(formOf(ui.get("helpdesk-submit"))).filter(el => el.tagName === "SELECT")[1];
    expect(options(types).map(o => o.getAttribute("value"))).toEqual(["PM", "CALIBRATION", "CORRECTIVE"]);
    expect(options(priority).map(o => o.getAttribute("value"))).toEqual(["CRITICAL", "HIGH", "NORMAL"]);
    expect(options(types).map(o => o.textContent)).toEqual(locale === "th"
      ? ["บำรุงรักษาเชิงป้องกัน (PM)", "สอบเทียบ", "ซ่อมแก้ไข"]
      : ["Preventive maintenance (PM)", "Calibration", "Corrective maintenance"]);
    expect(priority.textContent).toBe(locale === "th" ? "วิกฤตสูงปกติ" : "CriticalHighNormal");
    await change(types, "CALIBRATION");
    await change(ui.summary(), "  Test  ");
    await submit(ui.wo());
    expect(ui.work.mock.calls).toEqual([[{ asset_tag: "TEST-A", wo_type: "CALIBRATION", priority: "NORMAL", summary: "Test" }]]);
    expect(ui.fetcher).not.toHaveBeenCalled();
  });
});

it("keeps write forms and actions hidden without grants", async () => {
  const ui = await mount({ supply: ready }, "en", ["cmms:access", "inventory:access", "finance:access", "purchases:access"]);
  for (const id of ["create-purchase-order", "save-goods-receipt", "fefo-allocate-btn", "three-way-eval-btn", "cmms-wo-submit", "helpdesk-submit"]) {
    expect(ui.find(id)).toBeNull();
  }
  expect(ui.fetcher).not.toHaveBeenCalled();
});

it("does not expose hidden module selectors, hints or asset names", async () => {
  const ui = await mount({ assets: [asset("HIDDEN")] }, "en", ["purchases:access", "purchases:create"]);
  expect(ui.get("create-purchase-order").textContent).toContain("No items");
  for (const id of ["save-goods-receipt", "fefo-sku-select", "three-way-po-select", "erp-cmms-assets", "helpdesk-submit"]) {
    expect(ui.find(id)).toBeNull();
  }
  expect(ui.container.textContent).not.toMatch(/No warehouses|No open PO lines|positive stock|No PO lines|HIDDEN/);
  expect(ui.fetcher).not.toHaveBeenCalled();
});
