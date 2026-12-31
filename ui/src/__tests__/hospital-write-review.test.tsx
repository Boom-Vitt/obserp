import { readFileSync } from "node:fs";
import { onlineManager, QueryClient, QueryClientProvider, useQuery } from "@tanstack/react-query";
import { act, type ReactNode } from "react";
import type { Root } from "react-dom/client";
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { AuthContext } from "../components/AuthGate";
import { DoctorFeePanel } from "../components/hospital/DoctorFeePanel";
import * as engine from "../components/hospital/engine";
import { DoctorFeeStatementForm, LongstayWorkflowForms, PharmacyDispenseForm, VATPeriodForm } from "../components/hospital/HospitalWorkflowForms";
import { PharmacyBiomedPanel } from "../components/hospital/PharmacyBiomedPanel";
import type { HospitalWorkflowRecord, ScopedHospitalOverview } from "../lib/hospitalApi";
import { fetchJSON } from "../lib/api";
import { I18nProvider } from "../lib/i18n";
import { byTestId, FakeDocument, FakeElement, type FakeNode, fire, settle } from "./fakeDom";

// T7: a hospital write is checked locally, reviewed once, then sent once. Every row also
// counts the requests that left the browser, because a review step that leaks a POST is worse than none.

type Reply = number | "network" | { status: number; body: unknown };
let doc: FakeDocument;
let createRoot: typeof import("react-dom/client").createRoot;
let replies: Array<Reply | Promise<Reply>> = [];
let sent: Array<{ path: string; body: unknown }> = [];
let root: Root | null = null;

const DRUG = "100000000000000000000001";
const today = new Date().toLocaleDateString("sv-SE", { timeZone: "Asia/Bangkok" });
const base = (records: HospitalWorkflowRecord[] = []) => ({
  as_of: "2026-12-12",
  workflow_records: records,
  pharmacy: { real_stock: false, stock_levels: [{ drug_code: DRUG, name: "Example tablet", pack_unit: "กล่อง", base_unit: "เม็ด", qty_base: 40 }] },
}) as unknown as ScopedHospitalOverview;
const record = (kind: HospitalWorkflowRecord["kind"], ref: string): HospitalWorkflowRecord =>
  ({ kind, ref, status: "posted", total_satang: 0, tax_satang: 0, journal: { entry_ref: "JE-" + ref } }) as HospitalWorkflowRecord;

function walk(node: FakeNode, out: FakeElement[] = []): FakeElement[] {
  for (const child of node.childNodes) {
    if (child instanceof FakeElement) out.push(child);
    walk(child, out);
  }
  return out;
}
// React sets an input's name as a property and a select's as an attribute.
const nameOf = (el: FakeElement) => el.getAttribute("name") ?? (el as unknown as { name?: string }).name ?? null;
const named = (node: FakeNode) => walk(node).filter((el) => (el.tagName === "INPUT" || el.tagName === "SELECT") && nameOf(el));
const valueOf = (el: FakeElement) => {
  const own = (el as unknown as { value?: string }).value;
  if (own !== undefined) return own;
  if (el.tagName !== "SELECT") return "";
  const first = walk(el).find((o) => o.tagName === "OPTION");
  return first ? (first.getAttribute("value") ?? first.textContent) : "";
};

beforeAll(async () => {
  doc = new FakeDocument();
  const win = Object.assign(new EventTarget() as EventTarget & Record<string, unknown>, { document: doc, HTMLIFrameElement: class {} });
  doc.defaultView = win;
  vi.stubGlobal("window", win);
  vi.stubGlobal("document", doc);
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  // Node's FormData refuses a fake form; read the named controls the way a browser would.
  vi.stubGlobal("FormData", class {
    private map: Map<string, string>;
    constructor(form: FakeElement) {
      this.map = new Map(named(form).map((el) => [nameOf(el)!, valueOf(el)]));
    }
    get(name: string) {
      return this.map.get(name) ?? null;
    }
  });
  vi.stubGlobal("fetch", vi.fn(async (input: string, init?: RequestInit) => {
    sent.push({ path: String(input).replace(/^.*\/api\/v2\/hospital\//, ""), body: init?.body ? JSON.parse(String(init.body)) : null });
    const reply = await ((replies.length > 1 ? replies.shift() : replies[0]) ?? 500);
    if (reply === "network") throw new TypeError("Failed to fetch");
    if (typeof reply === "number") return new Response(JSON.stringify({ error: "no" }), { status: reply });
    return new Response(JSON.stringify(reply.body), { status: reply.status, headers: { "Content-Type": "application/json" } });
  }));
  Object.assign(FakeElement.prototype, {
    focus(this: FakeElement) {
      doc.activeElement = this;
    },
    reset(this: FakeElement) {
      for (const el of named(this)) (el as unknown as { value?: string }).value = (el as unknown as { defaultValue?: string }).defaultValue ?? "";
      // The shim stores output.value separately, leaving the initial text as its reset default.
      for (const el of walk(this)) {
        if (el.tagName === "OUTPUT") (el as unknown as { value: string }).value = el.textContent;
      }
    },
  });
  Object.defineProperty(FakeElement.prototype, "elements", {
    configurable: true,
    get(this: FakeElement) {
      return { namedItem: (name: string) => named(this).find((el) => nameOf(el) === name) ?? null };
    },
  });
  ({ createRoot } = await import("react-dom/client"));
});

afterAll(() => vi.unstubAllGlobals());
beforeEach(() => {
  replies = [];
  sent = [];
  doc.activeElement = null;
  onlineManager.setOnline(true);
});
afterEach(async () => {
  await act(async () => root?.unmount());
  root = null;
});

const session = {
  authenticated: true, email: "writer@example.com", role: "member", hospital: true,
  permissions: ["doctor_fees:access", "mixed_vat:access", "pharmacy_stock:access", "longstay:access", "doctor_fees:create", "mixed_vat:create", "pharmacy_stock:edit", "longstay:create", "longstay:edit", "longstay:approve"],
};

async function mount(render: (overview: ScopedHospitalOverview) => ReactNode, overview = base(), permissions = session.permissions) {
  const view = doc.createElement("div");
  doc.body.appendChild(view);
  root = createRoot(view as unknown as HTMLElement);
  const client = new QueryClient();
  const draw = async (next: ScopedHospitalOverview) => {
    await act(async () => root!.render(
      <QueryClientProvider client={client}><I18nProvider>
        <AuthContext.Provider value={{ status: "authenticated", ready: true, session: { ...session, permissions }, signOut: async () => {}, landing: false, clearLanding: () => {} }}>
          {render(next)}
        </AuthContext.Provider>
      </I18nProvider></QueryClientProvider>,
    ));
    await settle();
  };
  await draw(overview);
  return { view, client, redraw: draw };
}

function controlProps(control: FakeElement) {
  const key = Object.keys(control).find((k) => k.startsWith("__reactProps$"))!;
  return (control as unknown as Record<string, { value?: string; onChange?: unknown; onClick: () => void }>)[key];
}

async function change(control: FakeElement, value: string) {
  Object.assign(control, { value });
  if (controlProps(control).onChange) await fire(control, "onChange", { currentTarget: control });
}

function form(view: FakeNode, id: string) {
  const el = byTestId(view, id)!;
  expect(el).toBeTruthy();
  const input = (name: string) => named(el).find((f) => nameOf(f) === name)!;
  return {
    el,
    input,
    type: (values: Record<string, string>) => {
      for (const [name, value] of Object.entries(values)) (input(name) as unknown as { value: string }).value = value;
    },
    submit: () => fire(el, "onSubmit", { preventDefault() {}, currentTarget: el }),
    review: () => byTestId(view, id + "-review"),
    confirm: () => fire(byTestId(view, id + "-confirm")!, "onClick", {}),
    cancel: () => fire(byTestId(view, id + "-cancel")!, "onClick", {}),
  };
}

const errorFor = (view: FakeNode, field: FakeElement) => {
  expect(field.getAttribute("aria-invalid")).toBe("true");
  const id = field.getAttribute("aria-describedby");
  expect(id).toBeTruthy();
  const note = walk(view).find((el) => el.getAttribute("id") === id!.split(" ")[0]);
  expect(note).toBeTruthy();
  return note!.textContent;
};

// One class of case: an unclear send (no answer, timeout, 5xx) taken as landed by a saved record that does not prove
// what was sent. A reference is unique per kind, but another operator can take it, and a saved record cannot show the
// drug, doctor, revenue or contract terms. Only amortise and its reversal spell the whole payload out in the reference.
// Each row: what was saved before the send, what a refresh then shows, and whether that proves this send landed.
const contract = record("longstay", "LS-1");
const posting = (period: string) => record("amortise", "LS-1:" + period);
const units = (qty: number) => ({ ...record("dispense", "RX-4"), picks: [{ lot_no: "L-OTHER", qty_base: qty }] }) as unknown as HospitalWorkflowRecord;
const other = (kind: HospitalWorkflowRecord["kind"], ref: string) => ({ ...record(kind, ref), total_satang: 1 });
const longstay = (o: ScopedHospitalOverview) => <LongstayWorkflowForms overview={o} />;
const writes = {
  doctor_fee: { id: "save-doctor-fee", render: (o: ScopedHospitalOverview) => <DoctorFeeStatementForm overview={o} />, input: { ref: "DF-7", doctor: "DR-1", period: "2026-11", salary: "0", hire: "0", practice: "1000", share: "7000" } },
  mixed_vat: { id: "save-vat-period", render: (o: ScopedHospitalOverview) => <VATPeriodForm overview={o} />, input: { branch: "00001", period: "2026-11", exempt: "1234.5", vatable: "100", vat: "7" } },
  dispense: { id: "save-pharmacy-dispense", render: (o: ScopedHospitalOverview) => <PharmacyDispenseForm overview={o} />, input: { ref: "RX-4", qty: "2" } },
  longstay: { id: "save-longstay-contract", render: longstay, input: { ref: "LS-1", unit: "U-1", package: "P-1", start: "2026-12-01", end: "", received: today, prepaid: "30000", vatable: "10000", exempt: "0" } },
  amortise: { id: "amortise-longstay", render: longstay, input: { contract: "LS-1", period: "2026-11" } },
  void_amortisation: { id: "void-longstay-amortisation", render: longstay, input: { posting: "LS-1:2026-11" } },
};
const unclearSends: Array<[string, keyof typeof writes, HospitalWorkflowRecord[], HospitalWorkflowRecord[], boolean]> = [
  ["nothing saved", "dispense", [], [], false],
  ["another operator's 9-unit RX-4 after an empty cache", "dispense", [], [units(9)], false],
  ["an RX-4 of the same 2 units, which cannot show its drug", "dispense", [], [units(2)], false],
  ["an older RX-4 saved before the send", "dispense", [units(9)], [units(9)], false],
  ["another operator's DF-7", "doctor_fee", [], [other("doctor_fee", "DF-7")], false],
  ["a saved DF-7 with matching gross and tax only", "doctor_fee", [],
    [{ ...record("doctor_fee", "DF-7"), status: "statement_saved", total_satang: 70000, tax_satang: 2100 }], false],
  ["another operator's VAT period 00001:2026-11", "mixed_vat", [], [other("mixed_vat", "00001:2026-11")], false],
  ["another operator's LS-1 contract", "longstay", [], [other("longstay", "LS-1")], false],
  ["nothing saved", "amortise", [contract], [contract], false],
  ["an older LS-1:2026-11 amortisation saved before the send", "amortise", [contract, posting("2026-11")], [contract, posting("2026-11")], false],
  // Must still pass: the reference is the whole payload, so a new record with it proves the send.
  ["a new LS-1:2026-11 amortisation", "amortise", [contract], [contract, posting("2026-11")], true],
  ["a new LS-1:2026-11 reversal", "void_amortisation", [contract, posting("2026-11")],
    [contract, posting("2026-11"), record("void_amortisation", "LS-1:2026-11")], true],
];

describe("stock dispense picker", () => {
  const second = "200000000000000000000002";
  const name = "เวชภัณฑ์ Example " + "LongName".repeat(12);
  const item = { ...base().pharmacy!.stock_levels[0], name, value_satang: 987654 };
  const twin = { ...item, drug_code: second };
  const out = { ...item, drug_code: "300000000000000000000003", qty_base: 0 };
  const overview = (...stock_levels: typeof item[]) => ({
    ...base(), pharmacy: { ...base().pharmacy!, stock_levels, expiry_alerts: [], recalls: [], cold_chain_alerts: [] },
  });
  const { render, id, input } = writes.dispense;
  const search = (el: FakeElement) => walk(el).find((f) => f.tagName === "INPUT" && Reflect.get(f, "type") === "search")!;
  const options = (el: FakeElement) => walk(el).filter((f) => f.tagName === "OPTION").map((f) => f.getAttribute("value"));
  const status = (el: FakeElement) => walk(el).find((f) => f.getAttribute("role") === "status")?.textContent;
  const source = (real: boolean | undefined, ...rows: typeof item[]) => {
    const data = overview(...rows);
    if (real === undefined) delete data.pharmacy.real_stock;
    else data.pharmacy.real_stock = real;
    return { ...data, workflow_records: [units(2)] };
  };
  const withTable = (o: ScopedHospitalOverview) => <>
    {render(o)}<PharmacyBiomedPanel pharmacy={o.pharmacy!} assets={[]} asOf={o.as_of} demoAssets={false} />
  </>;
  const stale = /ข้อมูลสินค้าเปลี่ยน|Item details changed/;
  const delayReply = () => {
    let release!: (reply: Reply) => void;
    replies = [new Promise<Reply>((resolve) => { release = resolve; })];
    return release;
  };

  afterEach(() => { Reflect.deleteProperty(window, "localStorage"); });
  it.each(["th", "en"])("explains inventory and unverified sources only to editors and keeps history and stock in %s", async (locale) => {
    Object.assign(window, { localStorage: { getItem: (key: string) => key === "obserp:locale" ? locale : null } });
    const permissions = ["pharmacy_stock:access", "pharmacy_stock:edit"];
    const { view, redraw } = await mount(withTable, source(true, item), permissions);
    for (const real of [true, undefined]) {
      const reason = real
        ? locale === "th" ? "คลังสินค้าขององค์กร" : "organisation’s inventory"
        : locale === "th" ? "ยืนยันแหล่งที่มา" : "verify the stock source";
      for (const drug_code of ["SKU-17", DRUG]) {
        const data = source(real, { ...item, drug_code });
        await redraw({ ...data, demo: real === true });
        expect(byTestId(view, id)).toBeNull();
        expect(search(view)).toBeUndefined();
        expect(byTestId(view, id + "-confirm")).toBeNull();
        expect(byTestId(view, "pharmacy-stock")!.textContent).toContain(drug_code);
        expect(byTestId(view, "saved-hospital-dispense")!.textContent).toContain("L-OTHER");
        expect(status(view)).toContain(reason);
        expect(status(view)).not.toMatch(/ไม่มีสินค้า|No items/);
        permissions.pop();
        await redraw(data);
        expect(view.textContent).not.toContain(reason);
        expect(byTestId(view, id)).toBeNull();
        expect(byTestId(view, "pharmacy-stock")!.textContent).toContain(drug_code);
        expect(byTestId(view, "saved-hospital-dispense")!.textContent).toContain("L-OTHER");
        permissions.push("pharmacy_stock:edit");
      }
    }
    expect(sent).toHaveLength(0);
  });

  it("treats a malformed source marker or absent pharmacy as unverified", async () => {
    const data = overview(item);
    Reflect.set(data.pharmacy, "real_stock", "false");
    const { view, redraw } = await mount(render, data);
    expect(byTestId(view, id)).toBeNull();
    expect(status(view)).toContain("ยืนยันแหล่งที่มา");
    await redraw({ ...data, pharmacy: undefined });
    expect(byTestId(view, id)).toBeNull();
    expect(status(view)).toContain("ยืนยันแหล่งที่มา");
    expect(sent).toHaveLength(0);
  });

  it("offers only book codes of exactly 24 ASCII digits and preserves leading zeroes on the wire", async () => {
    const code = "0".repeat(23) + "7";
    const invalid = ["SKU-17", DRUG.slice(1), DRUG + "0", " " + DRUG, DRUG + "\n", "๑".repeat(24), "1".repeat(23) + "x"];
    const rows = invalid.map((drug_code) => ({ ...item, drug_code }));
    const { view, redraw } = await mount(render, source(false, ...rows));
    const rx = form(view, id);
    expect(options(rx.el)).toEqual([""]);
    expect(status(rx.el)).not.toMatch(/ไม่มีสินค้าคงเหลือ/);
    await redraw({ ...source(false, ...rows, { ...item, drug_code: code }), demo: true });
    expect(options(rx.el)).toEqual(["", code]);
    replies = [{ status: 201, body: record("dispense", "RX-7") }];
    rx.type({ ...input, ref: "RX-7" });
    await change(rx.input("drug"), code);
    await rx.submit();
    expect(rx.review()!.textContent).toContain(code);
    await rx.confirm();
    expect(sent).toEqual([{ path: "pharmacy/dispenses", body: { ref: "RX-7", drug_code: code, qty_base: 2 } }]);
  });

  it.each([true, undefined])("retires a review when the same code comes from real_stock=%s", async (real) => {
    const { view, redraw } = await mount(render, overview(item));
    const rx = form(view, id);
    rx.type(input);
    await change(rx.input("drug"), DRUG);
    await rx.submit();
    const click = controlProps(byTestId(view, id + "-confirm")!).onClick;
    await redraw(source(real, item));
    expect(rx.review()).toBeNull();
    expect(byTestId(view, id)).toBeNull();
    await act(async () => click());
    await redraw(overview(item));
    const fresh = form(view, id);
    expect(controlProps(fresh.input("drug")).value).toBe("");
    fresh.type(input);
    await change(fresh.input("drug"), DRUG);
    await fresh.submit();
    expect(fresh.review()).toBeTruthy();
    await act(async () => click());
    expect(sent).toHaveLength(0);
  });

  it.each(["th", "en"])("requires a deliberate choice and searches only loaded positive stock in %s", async (locale) => {
    Object.assign(window, { localStorage: { getItem: (key: string) => key === "obserp:locale" ? locale : null } });
    const { view, redraw } = await mount(render, overview(item, twin, out));
    const rx = form(view, id);
    expect(options(rx.el)).toEqual(["", DRUG, second]);
    expect(rx.input("drug").hasAttribute("required")).toBe(true);
    expect(rx.input("drug").parentNode?.textContent).toContain(locale === "th" ? "สินค้า TMT" : "TMT item");
    rx.type(input);
    await rx.submit();
    expect(rx.review()).toBeNull();
    expect(doc.activeElement).toBe(rx.input("drug"));
    expect(errorFor(view, rx.input("drug"))).toContain(locale === "th" ? "เลือก" : "Choose");
    const filter = search(rx.el);
    expect(filter.parentNode?.nodeName).toBe("LABEL");
    expect(filter.parentNode?.textContent).toContain(locale === "th" ? "ชื่อหรือรหัส" : "name or code");
    expect(nameOf(filter)).toBeNull();
    await change(filter, "  EXAMPLE ");
    expect(options(rx.el)).toEqual(["", DRUG, second]);
    await change(filter, "เวชภัณฑ์");
    expect(options(rx.el)).toEqual(["", DRUG, second]);
    await change(filter, "000002");
    expect(options(rx.el)).toEqual(["", second]);
    expect(controlProps(rx.input("drug")).value).toBe("");
    await change(rx.input("drug"), second);
    for (const text of [name, second, "เม็ด"]) expect(status(rx.el)).toContain(text);
    expect(rx.el.textContent).not.toMatch(/987654|9,876\.54/);
    await change(filter, DRUG);
    expect(options(rx.el)).toEqual(["", DRUG]);
    await change(filter, "");
    expect(controlProps(rx.input("drug")).value).toBe("");
    await rx.submit();
    expect(rx.review()).toBeNull();
    await change(filter, out.drug_code);
    expect(options(rx.el)).toEqual([""]);
    expect(status(rx.el)).toContain(locale === "th" ? "ไม่พบ" : "No matching");
    await redraw(overview(out));
    expect(status(rx.el)).toContain(locale === "th" ? "ไม่มี" : "No items");
    expect(sent).toHaveLength(0);
  });

  it("keeps equivalent refreshes, reviews the full identity and sends only that item once", async () => {
    replies = [{ status: 201, body: record("dispense", input.ref) }];
    const { view, redraw } = await mount(render, overview(item, twin));
    const rx = form(view, id);
    rx.type(input);
    await change(search(rx.el), "example");
    await change(rx.input("drug"), second);
    await redraw(overview({ ...twin }, item));
    await rx.submit();
    for (const text of [name, second, "2 เม็ด"]) expect(rx.review()!.textContent).toContain(text);
    expect(rx.review()!.textContent).not.toContain(DRUG);
    await rx.submit();
    expect(sent).toHaveLength(0);
    const click = controlProps(byTestId(view, id + "-confirm")!).onClick;
    await act(async () => { click(); click(); });
    await settle();
    expect(rx.review()).toBeNull();
    expect(controlProps(rx.input("drug")).value).toBe("");
    expect(controlProps(search(rx.el)).value).toBe("");
    await act(async () => click());
    expect(sent).toEqual([{ path: "pharmacy/dispenses", body: { ref: input.ref, drug_code: second, qty_base: 2 } }]);
  });

  it.each([
    ["removed", [twin]], ["zero stock", [twin, { ...item, qty_base: 0 }]],
    ["renamed", [{ ...item, name: "Replacement" }]], ["unit changed", [{ ...item, base_unit: "box" }]],
    ["duplicate code", [item, { ...item, name: "Alias" }]],
  ] as const)("retires the choice and review when %s, even if the code returns", async (_, changed) => {
    const { view, redraw } = await mount(render, overview(item, twin));
    const rx = form(view, id);
    rx.type(input);
    await change(rx.input("drug"), DRUG);
    await rx.submit();
    const click = controlProps(byTestId(view, id + "-confirm")!).onClick;
    expect(doc.activeElement).toBe(rx.review());
    await redraw(overview(...changed));
    expect(rx.review()).toBeNull();
    expect(doc.activeElement).toBe(search(rx.el));
    expect(status(rx.el)).toContain("ข้อมูลสินค้าเปลี่ยน");
    await redraw(overview(item, twin));
    expect(controlProps(rx.input("drug")).value).toBe("");
    await rx.submit();
    expect(rx.review()).toBeNull();
    expect(errorFor(view, rx.input("drug"))).toContain("เลือก");
    await change(rx.input("drug"), second);
    expect(status(rx.el)).not.toMatch(stale);
    await rx.submit();
    expect(rx.review()!.textContent).toContain(second);
    await act(async () => click());
    expect(sent).toHaveLength(0);
  });

  it("returns focus from a review button, but leaves outside focus, cancel and filter edits alone", async () => {
    Object.assign(window, { localStorage: { getItem: () => "en" } });
    const { view, redraw } = await mount(render, overview(item, twin));
    const rx = form(view, id);
    const filter = search(rx.el);
    const outside = doc.body.appendChild(doc.createElement("button")) as FakeElement;
    rx.type(input);
    await change(filter, "example");
    await change(rx.input("drug"), DRUG);
    await rx.submit();
    byTestId(view, id + "-cancel")!.focus();
    await redraw(overview(twin));
    expect(status(rx.el)).toContain("Item details changed");
    expect(doc.activeElement).toBe(filter);
    expect(controlProps(filter).value).toBe("example");
    await change(filter, "no-match");
    expect(doc.activeElement).toBe(filter);
    expect(status(rx.el)).toContain("No matching");
    await change(filter, "");
    await change(rx.input("drug"), second);
    await rx.submit();
    await rx.cancel();
    expect(doc.activeElement?.getAttribute("type")).toBe("submit");
    expect(status(rx.el)).not.toMatch(stale);
    await rx.submit();
    outside.focus();
    await redraw(overview(item));
    expect(status(rx.el)).toContain("Item details changed");
    expect(doc.activeElement).toBe(outside);
    expect(sent).toHaveLength(0);
  });

  it("keeps a late, uncertain receipt across stock and source changes without a second send or focus jump", async () => {
    const release = delayReply();
    const { view, redraw } = await mount(render, overview(item));
    const rx = form(view, id);
    rx.type(input);
    await change(rx.input("drug"), DRUG);
    await rx.submit();
    const click = controlProps(byTestId(view, id + "-confirm")!).onClick;
    await rx.confirm();
    expect(sent).toHaveLength(1);
    await redraw(overview(twin));
    expect(doc.activeElement).not.toBe(search(rx.el));
    expect(status(rx.el)).not.toMatch(stale);
    await redraw(source(true, item));
    expect(byTestId(view, id)).toBeNull();
    await act(async () => { click(); release("network"); });
    await settle();
    expect(view.textContent).toContain("ก่อนส่งซ้ำ");
    await redraw(source(undefined, item));
    expect(view.textContent).toContain("ก่อนส่งซ้ำ");
    await redraw(source(false, item));
    expect(view.textContent).toContain("ก่อนส่งซ้ำ");
    expect(controlProps(form(view, id).input("drug")).value).toBe("");
    await act(async () => click());
    expect(sent).toHaveLength(1);
  });

  it("does not pull focus back from another control when a refreshed, pending review settles", async () => {
    const release = delayReply();
    const { view, redraw } = await mount(render, overview(item));
    const rx = form(view, id);
    rx.type(input);
    await change(rx.input("drug"), DRUG);
    await rx.submit();
    await rx.confirm();
    const outside = doc.body.appendChild(doc.createElement("button")) as FakeElement;
    outside.focus();
    await redraw(overview(twin));
    await act(async () => release("network"));
    await settle();
    expect(view.textContent).toContain("ก่อนส่งซ้ำ");
    expect(doc.activeElement).toBe(outside);
    expect(sent).toHaveLength(1);
  });

  it("keeps uncertain-outcome advice across a stock withdrawal", async () => {
    replies = ["network"];
    const { view, redraw } = await mount(render, overview(item));
    const rx = form(view, id);
    rx.type(input);
    await change(rx.input("drug"), DRUG);
    await rx.submit();
    await rx.confirm();
    await redraw(overview());
    expect(view.textContent).toContain("ก่อนส่งซ้ำ");
    await rx.submit();
    expect(rx.review()).toBeNull();
    expect(view.textContent).toContain("ก่อนส่งซ้ำ");
    expect(sent).toHaveLength(1);
  });

  it("does not re-open an old choice or review after losing edit permission", async () => {
    const permissions = ["pharmacy_stock:access", "pharmacy_stock:edit"];
    const { view, redraw } = await mount(render, overview(item), permissions);
    const rx = form(view, id);
    rx.type(input);
    await change(rx.input("drug"), DRUG);
    await rx.submit();
    const click = controlProps(byTestId(view, id + "-confirm")!).onClick;
    permissions.pop();
    await redraw(overview(item));
    expect(byTestId(view, id)).toBeNull();
    await act(async () => click());
    permissions.push("pharmacy_stock:edit");
    await redraw(overview(item));
    expect(rx.review()).toBeNull();
    expect(controlProps(form(view, id).input("drug")).value).toBe("");
    expect(doc.activeElement).not.toBe(search(form(view, id).el));
    expect(view.textContent).not.toMatch(stale);
    expect(sent).toHaveLength(0);
  });

  it("rejects an unchosen form value and keeps the exact safe whole quantity check", async () => {
    const { view } = await mount(render, overview(item, twin));
    const rx = form(view, id);
    await change(rx.input("drug"), DRUG);
    rx.type({ ...input, drug: second });
    await rx.submit();
    expect(rx.review()).toBeNull();
    expect(errorFor(view, rx.input("drug"))).toContain("เลือก");
    await change(rx.input("drug"), DRUG);
    for (const qty of ["0", "-1", "1e2", "1.0", "9007199254740992"]) {
      rx.type({ qty });
      await rx.submit();
      expect(rx.review()).toBeNull();
      expect(errorFor(view, rx.input("qty"))).toContain("จำนวนเต็ม");
    }
    expect(sent).toHaveLength(0);
  });

  it("keeps the picker private to editors and only the stock table in a named keyboard scroll region", async () => {
    const { view } = await mount(withTable, overview(item), ["pharmacy_stock:access"]);
    expect(byTestId(view, id)).toBeNull();
    expect(search(view)).toBeUndefined();
    const stock = byTestId(view, "pharmacy-stock")!;
    const region = stock.parentNode as FakeElement;
    expect(region.getAttribute("role")).toBe("region");
    expect(region.getAttribute("aria-labelledby")).toBe("hx-stock-h");
    expect(region.getAttribute("tabindex")).toBe("0");
    expect(walk(view).filter((el) => el.getAttribute("class")?.includes("hx-stock-scroll"))).toEqual([region]);
    expect(walk(stock).filter((el) => el.getAttribute("scope") === "col")).toHaveLength(4);
  });

  it("uses native closed disclosure controls for stock and Longstay with a visible open and closed cue", async () => {
    const { view } = await mount((o) => <>{render(o)}{longstay(o)}</>, base([contract, posting("2026-11")]));
    for (const key of [id, writes.longstay.id, writes.amortise.id, writes.void_amortisation.id]) {
      const details = byTestId(view, key)!.parentNode as FakeElement;
      expect(details.tagName).toBe("DETAILS");
      expect(details.hasAttribute("open")).toBe(false);
      const summary = details.firstChild as FakeElement;
      expect(summary.tagName).toBe("SUMMARY");
      expect(summary.hasAttribute("tabindex")).toBe(false);
      expect(summary.getAttribute("class")).toContain("hx-write-summary");
    }
    expect(sent).toHaveLength(0);
  });

  it("scopes desktop stickiness, focus and wrapping without overriding the mobile table", () => {
    const css = readFileSync(new URL("../components/hospital/hospital.css", import.meta.url), "utf8");
    expect(css).toMatch(/\.hx-write-summary::before\s*\{[^}]*content:\s*""[^}]*border/s);
    expect(css).toMatch(/details\[open\] > \.hx-write-summary::before\s*\{[^}]*transform:/);
    expect(css).toMatch(/\.hx-write-summary:focus-visible[^{}]*\{[^}]*outline:/);
    expect(css).toMatch(/\.hx-stock-scroll:focus-visible[^{}]*\{[^}]*outline:/);
    expect(css).toMatch(/\.hx-dispense-selection\s*\{[^}]*overflow-wrap:\s*anywhere/);
    expect(css).toMatch(/@media \(min-width: 840px\)\s*\{\s*\.hx-stock-scroll\s*\{[^}]*max-height:[^}]*overflow:\s*auto/s);
    expect(css).toMatch(/\.hx-stock-scroll thead th\s*\{[^}]*position:\s*sticky[^}]*top:\s*0[^}]*z-index:\s*1[^}]*background-color:\s*var\(--card\)/s);
  });
});

describe("hospital write review", () => {
  describe.each(["th", "en"])("grouped baht in %s", (locale) => {
    afterEach(() => { Reflect.deleteProperty(window, "localStorage"); });
    it.each([
      ["mixed_vat", "vat"],
      ["longstay", "prepaid"],
      ["doctor_fee", "practice"],
    ] as const)("rejects misplaced commas before review on %s", async (kind, field) => {
      Object.assign(window, { localStorage: { getItem: (key: string) => key === "obserp:locale" ? locale : null } });
      const write = writes[kind];
      const { view } = await mount(write.render);
      const draft = form(view, write.id);
      draft.type(write.input);
      for (const raw of ["1,00", "1,0", "0,100", "01,000", "1,,000", "1,000.0,1", "90,071,992,547,409.92"]) {
        draft.type({ [field]: raw });
        await draft.submit();
        expect(draft.review()?.textContent, raw).toBeUndefined();
        expect(byTestId(view, write.id + "-confirm")).toBeNull();
        expect(doc.activeElement).toBe(draft.input(field));
        expect(errorFor(view, draft.input(field))).toMatch(locale === "th" ? /บาท/ : /baht/);
      }
      draft.type({ [field]: " 90,071,992,547,409.91 " });
      await draft.submit();
      expect(draft.review()!.textContent).toContain("฿90,071,992,547,409.91");
      expect(draft.input(field).getAttribute("aria-invalid")).toBeNull();
      expect(sent).toHaveLength(0);
    });
  });

  describe.each(["th", "en"])("mixed VAT period in %s", (locale) => {
    const th = locale === "th";
    const write = writes.mixed_vat;
    const draft = { ...write.input, exempt: "9,000", vatable: "1,000", vat: "700" };
    const exemptRule = th ? "รายได้ยกเว้นภาษีตั้งแต่ 90%" : "Exempt revenue at least 90%";
    const taxableRule = th ? "รายได้ที่เสียภาษีตั้งแต่ 90%" : "Taxable revenue at least 90%";
    const proportional = th ? "เฉลี่ยตามสัดส่วนรายได้ที่เสียภาษี" : "Apportioned by taxable revenue share";
    const checkEstimate = (review: FakeNode, rule: string, allowed: string, denied: string, total: string) => {
      const rows = walk(review).filter((el) => el.tagName === "DT" || el.tagName === "DD");
      expect(rows.slice(-8).map((el) => el.textContent)).toEqual([
        th ? "กฎที่คาดว่าจะใช้" : "Estimated rule", rule,
        th ? "ภาษีซื้อส่วนกลางที่หักได้โดยประมาณ" : "Estimated claimable common VAT", "฿" + allowed,
        th ? "ภาษีซื้อส่วนกลางที่หักไม่ได้โดยประมาณ" : "Estimated disallowed common VAT", "฿" + denied,
        th ? "ภาษีซื้อที่หักได้รวมส่วนตรงโดยประมาณ" : "Estimated total claimable VAT including direct input", "฿" + total,
      ]);
    };
    beforeEach(() => {
      Object.assign(window, { localStorage: { getItem: (key: string) => key === "obserp:locale" ? locale : null } });
    });
    afterEach(() => { Reflect.deleteProperty(window, "localStorage"); });

    it("reviews the period independently of what-if controls and sends only the edited input", async () => {
      const { view } = await mount(write.render);
      const vat = form(view, write.id);
      vat.type(draft);
      await vat.submit();
      checkEstimate(vat.review()!, exemptRule, "0.00", "700.00", "0.00");
      expect(vat.el.textContent).toMatch(th ? /ผลจำลอง/ : /what-if/i);
      expect(doc.activeElement).toBe(vat.review());
      expect(walk(vat.review()!).find((el) => el.tagName === "DL")!.getAttribute("class")).toBe("hx-vat-review");
      await vat.cancel();
      vat.type({ exempt: "1000", vatable: "9000", vatable_input: "2.03", exempt_input: "45" });
      await vat.submit();
      checkEstimate(vat.review()!, taxableRule, "700.00", "0.00", "702.03");
      expect(sent).toHaveLength(0);
      replies = [409];
      await vat.confirm();
      expect(sent).toEqual([{ path: "vat/periods", body: {
        branch: "00001", period: "2026-11", input: {
          revenue: [{ class: "MEDICAL", amount_satang: 100000 }, { class: "COSMETIC", amount_satang: 900000 }],
          common_input_vat_satang: 70000, direct_vatable_input_vat_satang: 203, direct_exempt_input_vat_satang: 4500,
        },
      } }]);
      expect(vat.review()).toBeNull();
      vat.type({ period: "2026-12", exempt: "1", vatable: "1", vat: "0.05" });
      await vat.submit();
      checkEstimate(vat.review()!, proportional, "0.03", "0.02", "2.06");
      expect(sent).toHaveLength(1);
    });

    it("does not estimate incomplete amounts or expose internal calculation errors", async () => {
      const { view } = await mount(write.render);
      const vat = form(view, write.id);
      const estimate = vi.spyOn(engine, "apportionVat").mockImplementationOnce(() => { throw new Error("internal-test-detail"); });
      try {
        vat.type({ ...draft, vatable_input: "", exempt_input: "1,00" });
        await vat.submit();
        expect(estimate).not.toHaveBeenCalled();
        for (const name of ["vatable_input", "exempt_input"]) {
          expect(errorFor(view, vat.input(name))).toMatch(th ? /บาท/ : /baht/);
        }
        vat.type({ vatable_input: "0", exempt_input: "0" });
        await vat.submit();
        expect(vat.review()).toBeNull();
        expect(errorFor(view, vat.input("vat"))).toMatch(th ? /ประมาณการไม่ได้/ : /Could not estimate/);
        expect(view.textContent).not.toContain("internal-test-detail");
        expect(sent).toHaveLength(0);
      } finally {
        estimate.mockRestore();
      }
    });

    it.each([
      ["89,999.99", "10,000.01", "70.00", "630.00"],
      ["10,000.01", "89,999.99", "630.00", "70.00"],
    ])("keeps the exact rule when %s / %s rounds to 90%%", async (exempt, vatable, allowed, denied) => {
      const { view } = await mount(write.render);
      const vat = form(view, write.id);
      vat.type({ ...draft, exempt, vatable });
      await vat.submit();
      checkEstimate(vat.review()!, proportional, allowed, denied, allowed);
      expect(sent).toHaveLength(0);
    });

    it("requires revenue for positive common VAT but permits direct-only input", async () => {
      const { view } = await mount(write.render);
      const vat = form(view, write.id);
      vat.type({ ...draft, exempt: "0", vatable: "0", vat: "0.01", vatable_input: "1.23" });
      await vat.submit();
      expect(vat.review()?.textContent).toBeUndefined();
      expect(doc.activeElement).toBe(vat.input("vat"));
      expect(errorFor(view, vat.input("vat"))).toMatch(th ? /รายได้/ : /revenue/);
      vat.type({ vat: "0" });
      await vat.submit();
      checkEstimate(vat.review()!, th ? "ไม่มีรายได้และภาษีซื้อส่วนกลางให้เฉลี่ย" : "No revenue or common VAT to apportion", "0.00", "0.00", "1.23");
      expect(sent).toHaveLength(0);
    });

    it("distinguishes zero common VAT from an unreported amount without inferring saved revenue", async () => {
      const result = engine.apportionVat({
        revenue: [], common_input_vat_satang: 0, direct_vatable_input_vat_satang: 123, direct_exempt_input_vat_satang: 0,
      });
      expect(result.rule).toBe("APPORTIONED");
      const direct = {
        ...record("mixed_vat", "00001:2026-11"), status: result.rule,
        total_satang: result.common_input_vat_satang, tax_satang: result.claimable_input_vat_satang,
      };
      const { view } = await mount(write.render, base([
        direct,
        { ...direct, ref: "00002:2026-11", tax_satang: 0 },
        { ...direct, ref: "00003:2026-11", total_satang: undefined } as unknown as HospitalWorkflowRecord,
        { ...direct, ref: "00004:2026-11", status: "VATABLE_GE_90" },
      ]));
      const none = th ? "ไม่มีภาษีซื้อส่วนกลางให้เฉลี่ย" : "No common input VAT to apportion";
      const common = th ? "ภาษีซื้อส่วนกลาง" : "Common input VAT";
      const total = th ? "ภาษีซื้อที่หักได้รวมส่วนตรง" : "Total claimable VAT including direct input";
      const list = byTestId(view, "saved-hospital-mixed_vat")!;
      const rows = walk(list).filter((el) => el.tagName === "LI").map((el) => el.textContent);
      expect(rows[0]).toContain(`${none} · ${common} ฿0.00 · ${total} ฿1.23`);
      expect(rows[1]).toContain(`${none} · ${common} ฿0.00 · ${total} ฿0.00`);
      expect(rows[2]).toContain(th ? "วิธีคำนวณตามสัดส่วนรายได้ที่เสียภาษี" : "Taxable revenue share method");
      expect(rows[2]).not.toContain(common);
      expect(rows[2]).toContain(total + " ฿1.23");
      expect(rows[3]).toContain(taxableRule);
      expect(list.textContent).not.toContain(proportional);
      expect(list.textContent).not.toMatch(/ไม่มีรายได้|No revenue|APPORTIONED|ส่วนกลางที่หัก|claimable common|disallowed common/);
      const vat = form(view, write.id);
      vat.type({ ...draft, exempt: "1", vatable: "1", vat: "0" });
      await vat.submit();
      checkEstimate(vat.review()!, none, "0.00", "0.00", "0.00");
      expect(sent).toHaveLength(0);
    });

    it("links both overflowing totals to their fields and reviews only after both are corrected", async () => {
      const { view } = await mount(write.render);
      const vat = form(view, write.id);
      const max = "90071992547409.91";
      vat.type({ ...draft, exempt: "1", vatable: "1", vat: "0.02", vatable_input: max, exempt_input: max });
      await vat.submit();
      expect(vat.review()).toBeNull();
      expect(doc.activeElement).toBe(vat.input("vatable_input"));
      for (const field of ["vatable_input", "exempt_input"]) {
        expect(errorFor(view, vat.input(field))).toContain(th ? "ลด" : "Reduce");
      }
      vat.type({ vatable_input: "90071992547409.90", exempt_input: "90071992547409.90" });
      await vat.submit();
      checkEstimate(vat.review()!, proportional, "0.01", "0.01", "90,071,992,547,409.91");
      expect(sent).toHaveLength(0);
    });

    it.each([
      ["exempt", { exempt: "90071992547409.91", vatable: "0.01" }],
      ["vatable_input", { vatable_input: "90071992547409.91", exempt: "0", vat: "0.01" }],
      ["exempt_input", { exempt_input: "90071992547409.91", vat: "0.01" }],
    ] as const)("blocks unsafe totals at %s and accepts the last safe satang", async (field, changes) => {
      const { view } = await mount(write.render);
      const vat = form(view, write.id);
      vat.type({ ...draft, ...changes });
      await vat.submit();
      expect(vat.review()?.textContent).toBeUndefined();
      expect(doc.activeElement).toBe(vat.input(field));
      expect(errorFor(view, vat.input(field))).toContain(th ? "ลด" : "Reduce");
      expect(named(vat.el).filter((el) => el.getAttribute("aria-invalid") === "true").map(nameOf)).toEqual([field]);
      vat.type({ [field]: "90071992547409.90" });
      await vat.submit();
      expect(vat.review()!.textContent).toContain("฿90,071,992,547,409.90");
      expect(sent).toHaveLength(0);
    });

    it("labels the returned rule, common input and total credit without inventing a saved split", async () => {
      const saved = { ...record("mixed_vat", "00001:2026-11"), journal: undefined, status: "EXEMPT_GE_90", total_satang: 70000 };
      const { view, redraw } = await mount(write.render);
      const vat = form(view, write.id);
      vat.type(draft);
      await vat.submit();
      checkEstimate(vat.review()!, exemptRule, "0.00", "700.00", "0.00");
      expect(byTestId(view, "saved-hospital-mixed_vat")).toBeNull();
      replies = [{ status: 201, body: saved }];
      await vat.confirm();
      expect(vat.review()).toBeNull();
      await redraw(base([
        saved, { ...saved, ref: "00002:2026-11", status: "VATABLE_GE_90", tax_satang: 70000 },
        { ...saved, ref: "00003:2026-11", status: "APPORTIONED", tax_satang: 1234 },
        { ...saved, ref: "00004:2026-11", status: "OTHER", tax_satang: undefined } as unknown as HospitalWorkflowRecord,
      ]));
      const list = byTestId(view, "saved-hospital-mixed_vat")!;
      const rows = walk(list).filter((el) => el.tagName === "LI").map((el) => el.textContent);
      expect(rows[0]).toContain("00001:2026-11");
      expect(rows[0]).toContain((th ? "กฎที่บันทึก" : "Saved rule") + " " + exemptRule);
      expect(rows[0]).toContain((th ? "ภาษีซื้อส่วนกลาง" : "Common input VAT") + " ฿700.00");
      const total = th ? "ภาษีซื้อที่หักได้รวมส่วนตรง" : "Total claimable VAT including direct input";
      expect(rows[0]).toContain(total + " ฿0.00");
      expect(rows[1]).toContain(taxableRule);
      expect(rows[2]).toContain(proportional);
      expect(rows[2]).toContain(total + " ฿12.34");
      expect(rows[3]).toContain("OTHER");
      expect(rows[3]).not.toMatch(/รวมส่วนตรง|Total claimable|฿0\.00/);
      expect(list.textContent).not.toMatch(/_GE_90|APPORTIONED|โดยประมาณ|Estimated|ส่วนกลางที่หัก|claimable common|disallowed common/);
      expect(sent).toHaveLength(1);
    });
  });

  it("keeps values next to their labels only in the VAT period review", () => {
    const css = readFileSync(new URL("../components/hospital/hospital.css", import.meta.url), "utf8");
    const [wide] = css.split("@media (max-width: 420px)");
    const labels = wide.match(/\.hx-vat-review dt\s*\{([^}]*)\}/)?.[1];
    expect(labels).toContain("max-width: 30ch;");
    expect(labels).toContain("overflow-wrap: anywhere;");
    expect(wide).toMatch(/\.hx-vat-review dd\s*\{[^}]*text-align: start;/);
    expect(wide.lastIndexOf(".hx-vat-review dd")).toBeGreaterThan(wide.lastIndexOf(".hx-review dd"));
  });

  describe.each(["th", "en"])("doctor fee statement in %s", (locale) => {
    const th = locale === "th";
    const write = writes.doctor_fee;
    const estimates = th
      ? ["ยอดจ่ายก่อนหักภาษีโดยประมาณ", "ภาษีหัก ณ ที่จ่ายโดยประมาณ", "ยอดจ่ายสุทธิโดยประมาณ"]
      : ["Estimated gross payable", "Estimated withholding tax", "Estimated net payable"];
    const checkTotals = (review: FakeNode, amounts: readonly string[]) => {
      const rows = walk(review).filter((el) => el.tagName === "DT" || el.tagName === "DD");
      expect(rows.slice(-6).map((el) => el.textContent)).toEqual(estimates.flatMap((label, i) => [label, "฿" + amounts[i]]));
    };
    beforeEach(() => {
      Object.assign(window, { localStorage: { getItem: (key: string) => key === "obserp:locale" ? locale : null } });
    });
    afterEach(() => { Reflect.deleteProperty(window, "localStorage"); });

    it("explains missing references before format, then focuses the next invalid field", async () => {
      const { view } = await mount(write.render);
      const df = form(view, write.id);
      df.type({ ...write.input, ref: "", doctor: "  " });
      await df.submit();
      expect(doc.activeElement).toBe(df.input("ref"));
      expect(errorFor(view, df.input("ref"))).toBe(th ? "กรอกรหัสใบสรุป" : "Enter the statement reference.");
      expect(errorFor(view, df.input("doctor"))).toBe(th ? "กรอกรหัสแพทย์" : "Enter the physician staff reference.");
      df.type({ ref: "DF-TEST", doctor: "#bad" });
      await df.submit();
      expect(doc.activeElement).toBe(df.input("doctor"));
      expect(errorFor(view, df.input("doctor"))).toContain("64");
      expect(df.review()).toBeNull();
      expect(sent).toHaveLength(0);
    });

    it("estimates this draft, discards the old review on edit and sends only the confirmed mixed input once", async () => {
      replies = [409];
      const { view } = await mount(write.render);
      const df = form(view, write.id);
      df.type(write.input);
      expect(df.el.textContent).toContain(th ? "การปรับตารางเปรียบเทียบไม่มีผลต่อใบสรุป" : "Changes in the comparison do not affect the statement.");
      await df.submit();
      expect(doc.activeElement).toBe(df.review());
      checkTotals(df.review()!, ["700.00", "21.00", "679.00"]);
      expect(df.review()!.textContent).toContain("7000 / 10000 (70%)");
      expect(df.review()!.textContent).toContain(th ? "ยังไม่ได้บันทึก" : "Not saved yet");
      await df.cancel();
      expect(df.review()).toBeNull();
      expect(byTestId(view, write.id + "-confirm")).toBeNull();
      expect(doc.activeElement?.getAttribute("type")).toBe("submit");
      expect(valueOf(df.input("practice"))).toBe("1000");
      // DF fixed-pay fixture (150,000 + 24,000) with collected practice added.
      df.type({ salary: "150,000", hire: "24000", share: "3333" });
      await fire(df.input("share"), "onChange", { currentTarget: df.input("share") });
      await df.submit();
      checkTotals(df.review()!, ["174,333.30", "28,926.66", "145,406.64"]);
      expect(df.review()!.textContent).toContain("3333 / 10000 (33.33%)");
      expect(sent).toHaveLength(0);
      const button = byTestId(view, write.id + "-confirm")!;
      const key = Object.keys(button).find((k) => k.startsWith("__reactProps$"))!;
      const click = (button as unknown as Record<string, { onClick: () => void }>)[key].onClick;
      await act(async () => { click(); click(); });
      await settle();
      expect(sent).toEqual([{ path: "df/statements", body: {
        ref: "DF-7", input: { period: "2026-11", doctors: [{ doctor_ref: "DR-1", contracts: [
          { income_type: "40(1)", fixed_satang: 15000000 }, { income_type: "40(2)", fixed_satang: 2400000 },
          { income_type: "40(6)", tiers: [{ up_to_satang: 0, doctor_bps: 3333 }],
            lines: [{ encounter_ref: "DF-7", payer_type: "SELF_PAY", fee_satang: 100000, collected: true }] },
        ] }] },
      } }]);
      expect(df.review()).toBeNull();
      expect(valueOf(df.input("share"))).toBe("3333");
      expect(walk(view).find((el) => el.getAttribute("role") === "alert")?.textContent).toMatch(/ไม่รับ|did not accept/);
    });

    it("keeps integer basis points and shows the current percentage including fractional and boundary shares", async () => {
      const { view } = await mount(write.render);
      const df = form(view, write.id);
      const input = df.input("share");
      const hint = walk(view).find((el) => el.getAttribute("id") === input.getAttribute("aria-describedby") && el.tagName === "OUTPUT");
      expect(hint?.textContent).toBe("70%");
      df.type({ share: "70.5" });
      await fire(input, "onChange", { currentTarget: input });
      expect(valueOf(hint!)).toBe("—");
      for (const [share, pct, totals] of [
        ["0", "0%", ["0.00", "0.00", "0.00"]],
        ["10000", "100%", ["0.50", "0.02", "0.48"]],
        ["3300", "33%", ["0.17", "0.01", "0.16"]],
        ["3333", "33.33%", ["0.17", "0.01", "0.16"]],
      ] as const) {
        df.type({ ...write.input, practice: "0.50", share });
        await fire(input, "onChange", { currentTarget: input });
        expect(valueOf(hint!)).toBe(pct);
        expect(valueOf(input)).toBe(share);
        await df.submit();
        expect(df.review()!.textContent).toContain(share + " / 10000 (" + pct + ")");
        checkTotals(df.review()!, totals);
        await df.cancel();
      }
      expect(sent).toHaveLength(0);
    });

    it("handles fixed pay alone and the final safe satang without a comparison request", async () => {
      const { view } = await mount(write.render);
      const df = form(view, write.id);
      df.type({ ...write.input, salary: "150000", practice: "0" });
      await df.submit();
      checkTotals(df.review()!, ["150,000.00", "22,916.66", "127,083.34"]);
      expect(df.review()!.textContent).not.toContain("70%");
      await df.cancel();
      df.type({ salary: "0", practice: "90071992547409.91", share: "10000" });
      await df.submit();
      checkTotals(df.review()!, ["90,071,992,547,409.91", "2,702,159,776,422.30", "87,369,832,770,987.61"]);
      expect(sent).toHaveLength(0);
    });

    it("ignores an unused share, rechecks it for practice and sends only the confirmed fixed contracts", async () => {
      replies = [{ status: 201, body: record("doctor_fee", "DF-7") }];
      const { view } = await mount(write.render);
      const df = form(view, write.id);
      const share = df.input("share");
      df.type({ ...write.input, salary: "1,000.01", hire: "25", practice: "0", share: "" });
      await df.submit();
      expect(df.review()?.textContent).toContain("฿1,000.01");
      expect(share.getAttribute("required")).toBeNull();
      await df.cancel();
      df.type({ practice: "0.01" });
      await df.submit();
      expect(df.review()).toBeNull();
      expect(doc.activeElement).toBe(share);
      expect(errorFor(view, share)).toMatch(th ? /จำนวนเต็ม/ : /whole number/);
      df.type({ practice: "0.00", share: "10001" });
      await df.submit();
      expect(share.getAttribute("aria-invalid")).toBeNull();
      expect(df.review()!.textContent).not.toContain("40(6)");
      expect(sent).toHaveLength(0);
      await df.confirm();
      expect(sent).toEqual([{ path: "df/statements", body: {
        ref: "DF-7", input: { period: "2026-11", doctors: [{ doctor_ref: "DR-1", contracts: [
          { income_type: "40(1)", fixed_satang: 100001 }, { income_type: "40(2)", fixed_satang: 2500 },
        ] }] },
      } }]);
    });

    it("keeps the percentage linked during correction and restores the default share after a save", async () => {
      replies = [{ status: 201, body: record("doctor_fee", "DF-7") }];
      const { view } = await mount(write.render);
      const df = form(view, write.id);
      const share = df.input("share");
      const output = walk(df.el).find((el) => el.tagName === "OUTPUT")!;
      df.type({ ...write.input, share: "10001" });
      await fire(share, "onChange", { currentTarget: share });
      await df.submit();
      expect(errorFor(view, share)).toContain("10,000");
      expect(share.getAttribute("aria-describedby")!.split(" ")).toContain(output.getAttribute("id"));
      df.type({ share: "1234" });
      await fire(share, "onChange", { currentTarget: share });
      expect(valueOf(output)).toBe("12.34%");
      await df.submit();
      await df.confirm();
      expect(valueOf(share)).toBe("7000");
      expect(valueOf(output)).toBe("70%");
      df.type({ ref: "DF-8", doctor: "DR-2", practice: "100" });
      await df.submit();
      expect(df.review()!.textContent).toContain("7000 / 10000 (70%)");
      expect(sent).toHaveLength(1);
    });

    it("blocks an unexpected estimate failure without exposing its details or blaming the amount", async () => {
      const { view } = await mount(write.render);
      const df = form(view, write.id);
      const estimate = vi.spyOn(engine, "calculateDf").mockImplementationOnce(() => { throw new Error("internal-test-detail"); });
      try {
        df.type(write.input);
        await df.submit();
        expect(df.review()).toBeNull();
        expect(doc.activeElement).toBe(df.input("practice"));
        expect(errorFor(view, df.input("practice"))).toMatch(th ? /ประมาณการไม่ได้/ : /could not estimate/i);
        expect(view.textContent).not.toMatch(/internal-test-detail|ลด|Reduce/);
        expect(sent).toHaveLength(0);
      } finally {
        estimate.mockRestore();
      }
    });

    it("links malformed fields and blocks review", async () => {
      const { view } = await mount(write.render);
      const df = form(view, write.id);
      for (const [field, changes] of [
        ["period", { period: "2100-01" }], ["share", { share: "33.33" }], ["share", { share: "-1" }],
        ["practice", { practice: "0.001" }], ["practice", { practice: "90071992547409.92" }],
        ["practice", { practice: "1,0" }],
      ] as const) {
        df.type({ ...write.input, ...changes });
        await df.submit();
        expect(df.review()?.textContent).toBeUndefined();
        expect(doc.activeElement).toBe(df.input(field));
        expect(errorFor(view, df.input(field))).toMatch(th ? /[ก-๙]/ : /[A-Za-z]/);
      }
      expect(sent).toHaveLength(0);
    });

    it.each([
      ["hire", { hire: "90071992547409.91", practice: "0" }],
      ["salary", { salary: "1", practice: "90071992547409.91" }],
    ] as const)("blocks unsafe annualised or combined amounts at %s", async (field, changes) => {
      const { view } = await mount(write.render);
      const df = form(view, write.id);
      df.type({ ...write.input, ...changes });
      await df.submit();
      expect(df.review()?.textContent).toBeUndefined();
      expect(doc.activeElement).toBe(df.input(field));
      expect(errorFor(view, df.input(field))).toContain(th ? "ลด" : "Reduce");
      expect(sent).toHaveLength(0);
    });

    it("translates only saved doctor statements and keeps the recorded gross separate from estimates", async () => {
      const saved = { ...record("doctor_fee", "DF-SYN"), journal: undefined, status: "statement_saved", total_satang: 70000 };
      const { view } = await mount((o) => <>{write.render(o)}<VATPeriodForm overview={o} /></>,
        base([saved, record("doctor_fee", "DF-OLD"), { ...saved, kind: "mixed_vat" }]));
      const list = byTestId(view, "saved-hospital-doctor_fee")!;
      expect(list.textContent).toContain("DF-SYN · " + (th ? "บันทึกใบสรุปแล้ว" : "Statement saved") + " · ฿700.00");
      expect(list.textContent).toContain("posted");
      expect(list.textContent).not.toMatch(/statement_saved|โดยประมาณ|Estimated/);
      expect(byTestId(view, "saved-hospital-mixed_vat")!.textContent).toContain("statement_saved");
      expect(sent).toHaveLength(0);
    });
  });

  it("gives the comparison its own full row, readable headers and local horizontal scrolling", async () => {
    replies = [{ status: 200, body: { period: "2026-11", doctors: [], totals: [] } }];
    const { view } = await mount(() => <DoctorFeePanel period="2026-11" source="live" />);
    expect(sent).toHaveLength(0);
    const inputs = walk(view).filter(el => el.tagName === "INPUT");
    for (const [i, value] of ["1250.55", "70", "0", "0"].entries()) {
      await fire(inputs[i], "onChange", { target: { value } });
    }
    expect(sent).toHaveLength(0);
    await fire(walk(view).find(el => el.tagName === "FORM")!, "onSubmit", { preventDefault() {} });
    const table = byTestId(view, "df-compare")!;
    expect((view.firstChild as FakeElement).getAttribute("class")).toBe("hx-stack");
    expect(table.getAttribute("class")).toContain("hx-df-compare");
    const scroll = table.parentNode as FakeElement;
    expect(scroll.getAttribute("class")).toBe("hx-scroll");
    expect(scroll.getAttribute("tabindex")).toBe("0");
    expect(scroll.getAttribute("aria-label")).toBeTruthy();
    expect(walk(table).filter((el) => el.getAttribute("scope") === "col")).toHaveLength(4);
    const css = readFileSync(new URL("../components/hospital/hospital.css", import.meta.url), "utf8");
    expect(css).toMatch(/\.hx-scroll\s*\{[^}]*overflow-x: auto;/);
    expect(css).toMatch(/\.hx-df-compare\s*\{[^}]*min-width: \d+rem;/);
    expect(css).toMatch(/\.hx-df-compare thead th\s*\{[^}]*text-wrap: balance;/);
    expect(css).toMatch(/\.hx-scroll:has\(> \.hx-df-compare\):focus-visible\s*\{[^}]*outline: 2px solid var\(--primary\);/);
    expect(sent.map((s) => s.path)).toEqual(["df/calculate"]);
  });

  describe.each(["th", "en"])("manual Longstay in %s", (locale) => {
    const th = locale === "th";
    beforeEach(() => {
      Object.assign(window, { localStorage: { getItem: (key: string) => key === "obserp:locale" ? locale : null } });
    });
    afterEach(() => {
      Reflect.deleteProperty(window, "localStorage");
    });

    it("links required feedback to blank and whitespace fields in order, excluding an empty end", async () => {
      const { view } = await mount(longstay);
      const ls = form(view, writes.longstay.id);
      ls.type({ ref: "  ", unit: "", package: " \t", start: "", received: "", prepaid: "  ", vatable: "", exempt: " " });
      await ls.submit();
      expect(doc.activeElement).toBe(ls.input("ref"));
      for (const [name, message] of Object.entries(th ? {
        ref: /กรอกรหัสสัญญา/, unit: /กรอกรหัสห้อง/, package: /กรอกรหัสแพ็กเกจ/, start: /เลือกวันเริ่ม/, received: /เลือกวันที่รับเงิน/,
        prepaid: /กรอกเงินรับล่วงหน้า/, vatable: /กรอก.*เสีย VAT/, exempt: /กรอก.*ยกเว้น VAT/,
      } : {
        ref: /Enter the contract reference/, unit: /Enter the unit reference/, package: /Enter the package code/,
        start: /Choose the start date/, received: /Choose the received date/, prepaid: /Enter the prepaid amount/,
        vatable: /Enter the monthly vatable amount/, exempt: /Enter the monthly exempt amount/,
      })) expect.soft(errorFor(view, ls.input(name))).toMatch(message);
      expect(ls.input("end").getAttribute("aria-invalid")).toBeNull();
      expect(ls.review()).toBeNull();
      expect(sent).toHaveLength(0);
    });

    it("explains required dates before review without supplying a start or losing the received default", async () => {
      const { view } = await mount(longstay);
      const ls = form(view, writes.longstay.id);
      expect(valueOf(ls.input("start"))).toBe("");
      expect(valueOf(ls.input("received"))).toBe(base().as_of);
      for (const name of ["start", "received"]) {
        const id = ls.input(name).getAttribute("aria-describedby");
        expect(id).toBeTruthy();
        const hint = walk(view).find((el) => el.getAttribute("id") === id)?.textContent;
        expect(hint).toMatch(th ? /ต้องระบุ/ : /Required/);
        if (name === "start") expect(hint).toMatch(th ? /ไม่มีวันที่เลือกไว้ล่วงหน้า/ : /No start date is preselected/);
      }
    });

    it("keeps incomplete, malformed, range and cross-field corrections distinct", async () => {
      const { view } = await mount(longstay);
      const ls = form(view, writes.longstay.id);
      ls.type({ ...writes.longstay.input, ref: "#bad", package: "Z".repeat(65), start: "", end: "2025-02-29", received: "1999-12-31", prepaid: "1.234" });
      Object.defineProperty(ls.input("start"), "validity", { configurable: true, value: { badInput: true } });
      await ls.submit();
      for (const name of ["ref", "package"]) expect(errorFor(view, ls.input(name))).toContain("64");
      expect(errorFor(view, ls.input("start"))).toMatch(th ? /ไม่ครบ/ : /incomplete/);
      expect(errorFor(view, ls.input("end"))).toMatch(th ? /วัน เดือน และปี/ : /valid calendar date/);
      expect(errorFor(view, ls.input("received"))).toContain("2099");
      expect(errorFor(view, ls.input("prepaid"))).toMatch(th ? /ทศนิยม/ : /decimal/);
      Object.defineProperty(ls.input("start"), "validity", { value: { badInput: false } });
      ls.type({ ...writes.longstay.input, start: "2025-02-29", end: "2025-02-28", prepaid: "90071992547409.92" });
      await ls.submit();
      expect(doc.activeElement).toBe(ls.input("start"));
      expect(errorFor(view, ls.input("start"))).toMatch(th ? /วัน เดือน และปี/ : /valid calendar date/);
      expect(ls.input("end").getAttribute("aria-invalid")).toBeNull();
      expect(ls.input("prepaid").getAttribute("aria-invalid")).toBe("true");
      ls.type({ start: "2024-02-29", end: "2024-02-28", received: "2099-12-31", prepaid: "0", vatable: "0" });
      await ls.submit();
      expect(doc.activeElement).toBe(ls.input("end"));
      expect(errorFor(view, ls.input("end"))).toMatch(th ? /ก่อนวันเริ่ม/ : /before the start/);
      expect(errorFor(view, ls.input("received"))).toMatch(th ? /วันนี้/ : /future/);
      expect(errorFor(view, ls.input("prepaid"))).toMatch(th ? /มากกว่า 0/ : /above 0/);
      expect(errorFor(view, ls.input("vatable"))).toMatch(th ? /อย่างน้อย/ : /at least one/);
      expect(ls.review()).toBeNull();
      expect(sent).toHaveLength(0);
    });

    it("keeps exact review pairs, focus and edits local until one explicit confirmation", async () => {
      const ref = "A_.:/#-" + "B".repeat(57);
      replies = [{ status: 201, body: { ...record("longstay", ref), status: "prepaid" } }];
      const { view } = await mount(longstay);
      const ls = form(view, writes.longstay.id);
      ls.type({ ...writes.longstay.input, ref, start: "2024-02-29", end: "2100-01-01", prepaid: "12,345.67", vatable: "0.01" });
      await ls.submit();
      const review = ls.review()!;
      expect(doc.activeElement).toBe(review);
      expect(review.getAttribute("class")).toContain("hx-longstay-review");
      expect(walk(review).filter((el) => el.tagName === "DD").map((el) => el.textContent)).toEqual(expect.arrayContaining([
        ref, th ? "29 ก.พ. 2567" : "29 Feb 2024", th ? "1 ม.ค. 2643" : "1 Jan 2100", "฿12,345.67", "฿0.01", "฿0.00",
      ]));
      await ls.cancel();
      expect(doc.activeElement?.getAttribute("type")).toBe("submit");
      expect(valueOf(ls.input("ref"))).toBe(ref);
      ls.type({ end: "", prepaid: "45.09" });
      // An incomplete date and a deliberately cleared date both have an empty value.
      const end = ls.input("end");
      Object.defineProperty(end, "validity", { configurable: true, value: { badInput: true } });
      await ls.submit();
      expect(valueOf(end)).toBe("");
      expect(errorFor(view, end)).toMatch(th ? /ไม่ครบ/ : /incomplete/);
      expect(doc.activeElement).toBe(end);
      expect(ls.review()).toBeNull();
      expect(sent).toHaveLength(0);
      Object.defineProperty(end, "validity", { value: { badInput: false } });
      await ls.submit();
      expect(end.getAttribute("aria-invalid")).toBeNull();
      expect(doc.activeElement).toBe(ls.review());
      expect(ls.review()!.textContent).toContain("฿45.09");
      expect(sent).toHaveLength(0);
      await ls.confirm();
      expect(sent).toEqual([{ path: "longstay/contracts", body: {
        received: today, prepaid_satang: 4509,
        contract: { contract_ref: ref, unit_ref: "U-1", package_code: "P-1", start: "2024-02-29", end: "", monthly_vatable_satang: 1, monthly_exempt_satang: 0 },
      } }]);
      expect(ls.review()).toBeNull();
      expect(valueOf(ls.input("start"))).toBe("");
      expect(valueOf(ls.input("received"))).toBe(base().as_of);
    });

    it("discloses just the visible saved reference, record status and amount, without a request", async () => {
      const saved = { ...record("longstay", "private-ref"), status: "prepaid", total_satang: 123456, period: "1999-12",
        journal: { entry_ref: "JE-A", date: "1999-12-01", lines: [], total_satang: 123456 } };
      const { view } = await mount(longstay, base([
        saved, { ...record("longstay", "LS-B"), status: "unexpected", journal: undefined, total_satang: 201 },
        { ...record("amortise", "LS-C:2024-01"), status: "amortised", total_satang: 302 },
        { ...record("void_amortisation", "LS-D:2024-02"), status: "voided", total_satang: 403 },
        { ...record("amortise", "LS-E:2024-03"), status: "prepaid", total_satang: 504 },
        record("doctor_fee", "other"),
      ]));
      const list = byTestId(view, "saved-hospital-longstay")!;
      const status = th ? "รับเงินล่วงหน้าแล้ว" : "Prepayment received";
      expect(list.textContent).toContain(status);
      expect(list.textContent).toContain(th ? "รับรู้รายได้แล้ว" : "Revenue recognised");
      expect(list.textContent).toContain(th ? "กลับรายการแล้ว" : "Reversed");
      expect(list.textContent).toContain(th ? "ไม่ทราบสถานะ" : "Unknown status");
      expect(list.textContent).toContain("LS-B");
      expect(list.textContent).not.toMatch(/private-ref|1999|other|prepaid|amortised|voided/);
      const title = th ? "ดูสรุปรายการที่บันทึก" : "View saved record summary";
      const unknown = th ? "ไม่ทราบสถานะ" : "Unknown status";
      const expected = [
        ["JE-A", status, "฿1,234.56"],
        ["LS-B", unknown, "฿2.01"],
        ["JE-LS-C:2024-01", th ? "รับรู้รายได้แล้ว" : "Revenue recognised", "฿3.02"],
        ["JE-LS-D:2024-02", th ? "กลับรายการแล้ว" : "Reversed", "฿4.03"],
        ["JE-LS-E:2024-03", unknown, "฿5.04"],
      ];
      const disclosures = walk(list).filter((el) => el.tagName === "DETAILS");
      expect(disclosures).toHaveLength(expected.length);
      disclosures.forEach((disclosure, i) => {
        expect(disclosure.getAttribute("class")).toBe("hx-review hx-longstay-review");
        expect(disclosure.childNodes[0].nodeName).toBe("SUMMARY");
        expect(disclosure.childNodes[0].textContent).toBe([title, ...expected[i]].join(" · "));
        expect(walk(disclosure).filter((el) => el.tagName === "DD").map((el) => el.textContent)).toEqual(expected[i]);
      });
      expect(walk(list).some((el) => ["A", "BUTTON", "FORM"].includes(el.tagName))).toBe(false);
      expect(sent).toHaveLength(0);
    });
  });

  it.each([
    ["longstay", true], ["amortise", true], ["void_amortisation", true],
    ["doctor_fee", false], ["mixed_vat", false], ["dispense", false],
  ] as const)("scopes the Longstay and VAT review styles for %s", async (kind, compact) => {
    const write = writes[kind];
    const { view } = await mount(write.render, base([contract, posting("2026-11")]));
    const entry = form(view, write.id);
    entry.type(write.input);
    if (kind === "dispense") await change(entry.input("drug"), DRUG);
    await entry.submit();
    expect(entry.review()!.getAttribute("class")).toBe(compact ? "hx-review hx-longstay-review" : "hx-review");
    const vatStyled = walk(entry.review()!).filter((el) => el.getAttribute("class")?.split(/\s+/).includes("hx-vat-review"));
    expect(vatStyled.map((el) => el.tagName)).toEqual(kind === "mixed_vat" ? ["DL"] : []);
    expect(sent).toHaveLength(0);
  });

  it("places Longstay values beside labels on wide screens and keeps the narrow review stack", () => {
    const css = readFileSync(new URL("../components/hospital/hospital.css", import.meta.url), "utf8");
    expect(css).toMatch(/\.hx-review dd\s*\{[^}]*overflow-wrap: anywhere;/);
    expect(css).toMatch(/\.hx-longstay-review dd\s*\{[^}]*text-align: start;/);
    // The two selectors have equal specificity. The last wide declaration wins.
    const [wide] = css.split("@media (max-width: 420px)");
    const alignments = [...wide.matchAll(/\.hx-(?:longstay-)?review dd\s*\{[^}]*text-align:\s*([^;]+);/g)];
    expect(alignments.at(-1)?.[1]).toBe("start");
    expect(css).toMatch(/details\.hx-longstay-review\s*\{[^}]*display: revert;/);
    expect(css).toMatch(/\.hx-longstay-review summary\s*\{[^}]*overflow-wrap: anywhere;/);
    expect(css).toMatch(/@media \(max-width: 420px\)\s*\{\s*\.hx-review dl\s*\{\s*grid-template-columns: minmax\(0, 1fr\);/);
  });

  it("shows Thai errors linked to each bad field, focuses the first, and sends nothing", async () => {
    const { view } = await mount((o) => <VATPeriodForm overview={o} />);
    const vat = form(view, "save-vat-period");
    // React keeps the JSX casing on the fake DOM; real HTML attributes ignore case.
    expect(vat.el.getAttribute("noValidate")).not.toBeNull();
    vat.type({ branch: "12", period: "1999-01", exempt: "abc", vatable: "", vat: "1.234" });
    await vat.submit();
    expect(errorFor(view, vat.input("branch"))).toMatch(/5 หลัก/);
    expect(errorFor(view, vat.input("period"))).toMatch(/งวด/);
    for (const name of ["exempt", "vatable", "vat"]) expect(errorFor(view, vat.input(name))).toMatch(/บาท/);
    expect(vat.input("vatable_input").getAttribute("aria-invalid")).not.toBe("true");
    expect(doc.activeElement).toBe(vat.input("branch"));
    expect(vat.review()).toBeNull();
    expect(sent).toHaveLength(0);
  });

  it("gives the review, confirm and cancel buttons a 44 px touch target", async () => {
    const css = readFileSync(new URL("../components/hospital/hospital.css", import.meta.url), "utf8");
    const rule = css.slice(css.indexOf(".hx-tap {"), css.indexOf("}", css.indexOf(".hx-tap {")));
    expect(rule).toMatch(/min-height: 44px/);
    const { view } = await mount((o) => <VATPeriodForm overview={o} />);
    const vat = form(view, "save-vat-period");
    vat.type({ branch: "00001", period: "2026-11", exempt: "0", vatable: "1234.50", vat: "100" });
    await vat.submit();
    const buttons = [...walk(vat.el), ...walk(vat.review()!)].filter((el) => el.tagName === "BUTTON");
    expect(buttons).toHaveLength(3);
    for (const b of buttons) expect((b.getAttribute("className") ?? b.getAttribute("class") ?? "").split(" ")).toContain("hx-tap");
  });

  it("reviews scope, reference, exact baht and the Buddhist period; cancel keeps the values and sends nothing", async () => {
    const { view } = await mount((o) => <VATPeriodForm overview={o} />);
    const vat = form(view, "save-vat-period");
    vat.type({ branch: "00001", period: "2026-11", exempt: "1234.5", vatable: "100", vat: "7" });
    await vat.submit();
    const text = vat.review()!.textContent;
    expect(text).toContain("เฉลี่ยภาษีซื้อ");
    expect(text).toContain("00001");
    expect(text).toContain("1,234.50");
    expect(text).toContain("พ.ย. 2569");
    expect(text).not.toMatch(/satang|api\/|2026-11/i);
    expect(sent).toHaveLength(0);
    await vat.cancel();
    expect(vat.review()).toBeNull();
    expect(valueOf(vat.input("exempt"))).toBe("1234.5");
    expect(doc.activeElement?.getAttribute("type")).toBe("submit");
    expect(sent).toHaveLength(0);
  });

  it("sends today's exact payload once, even on a double confirm, and shows one receipt", async () => {
    replies = [{ status: 201, body: record("mixed_vat", "00001:2026-11") }];
    const { view } = await mount((o) => <VATPeriodForm overview={o} />);
    const vat = form(view, "save-vat-period");
    vat.type({ branch: "00001", period: "2026-11", exempt: "1234.5", vatable: "100", vat: "7" });
    await vat.submit();
    const button = byTestId(view, "save-vat-period-confirm")!;
    const key = Object.keys(button).find((k) => k.startsWith("__reactProps$"))!;
    const click = (button as unknown as Record<string, { onClick: (e: unknown) => void }>)[key].onClick;
    await act(async () => {
      click({});
      click({});
    });
    await settle();
    expect(sent).toEqual([{
      path: "vat/periods",
      body: {
        branch: "00001", period: "2026-11",
        input: {
          revenue: [{ class: "MEDICAL", amount_satang: 123450 }, { class: "COSMETIC", amount_satang: 10000 }],
          common_input_vat_satang: 700, direct_vatable_input_vat_satang: 0, direct_exempt_input_vat_satang: 0,
        },
      },
    }]);
    const receipts = walk(view).filter((el) => el.getAttribute("role") === "status");
    expect(receipts).toHaveLength(1);
    expect(receipts[0].textContent).toContain("JE-00001:2026-11");
    expect(vat.review()).toBeNull();
  });

  it("keeps the same doctor fee payload and reviews the share as a percentage", async () => {
    replies = [{ status: 201, body: record("doctor_fee", "DF-7") }];
    const { view } = await mount((o) => <DoctorFeeStatementForm overview={o} />);
    const df = form(view, "save-doctor-fee");
    df.type({ ref: "DF-7", doctor: "DR-1", period: "2026-11", salary: "0", hire: "0", practice: "abc", share: "7000" });
    await df.submit();
    expect(errorFor(view, df.input("practice"))).toMatch(/บาท/);
    expect(df.input("salary").getAttribute("aria-invalid")).not.toBe("true");
    df.type({ practice: "0" });
    await df.submit();
    expect(errorFor(view, df.input("salary"))).toMatch(/อย่างน้อย/);
    df.type({ practice: "1000", share: "10001" });
    await df.submit();
    expect(errorFor(view, df.input("share"))).toMatch(/0.*10,?000/);
    df.type({ share: "7000" });
    await df.submit();
    expect(df.review()!.textContent).toContain("70%");
    expect(df.review()!.textContent).toContain("1,000.00");
    await df.confirm();
    expect(sent.map((s) => s.body)).toEqual([{
      ref: "DF-7",
      input: {
        period: "2026-11",
        doctors: [{
          doctor_ref: "DR-1",
          contracts: [{
            income_type: "40(6)", tiers: [{ up_to_satang: 0, doctor_bps: 7000 }],
            lines: [{ encounter_ref: "DF-7", payer_type: "SELF_PAY", fee_satang: 100000, collected: true }],
          }],
        }],
      },
    }]);
  });

  it("reviews a dispense in its base unit, takes whole numbers only, and holds no patient field", async () => {
    replies = [{ status: 201, body: record("dispense", "RX-1") }];
    const { view } = await mount((o) => <PharmacyDispenseForm overview={o} />);
    const rx = form(view, "save-pharmacy-dispense");
    expect(named(rx.el).map(nameOf)).toEqual(["ref", "drug", "qty"]);
    expect(rx.input("qty").getAttribute("inputMode")).toBe("numeric");
    rx.type({ ref: "RX-1", qty: "1.5" });
    await change(rx.input("drug"), DRUG);
    await rx.submit();
    expect(errorFor(view, rx.input("qty"))).toMatch(/จำนวนเต็ม/);
    rx.type({ qty: "3" });
    await rx.submit();
    expect(rx.review()!.textContent).toContain("3 เม็ด");
    expect(rx.review()!.textContent).toContain("Example tablet");
    await rx.confirm();
    expect(sent.map((s) => s.body)).toEqual([{ ref: "RX-1", drug_code: DRUG, qty_base: 3 }]);
  });

  it("refuses a future received date and reviews long-stay dates in the Buddhist calendar", async () => {
    replies = [{ status: 201, body: record("longstay", "LS-1") }];
    const { view } = await mount((o) => <LongstayWorkflowForms overview={o} />);
    const ls = form(view, "save-longstay-contract");
    ls.type({ ref: "LS-1", unit: "U-1", package: "P-1", start: "2026-12-01", end: "", received: "2999-01-01", prepaid: "30000", vatable: "0", exempt: "0" });
    await ls.submit();
    expect(errorFor(view, ls.input("received"))).toMatch(/วันที่/);
    expect(errorFor(view, ls.input("vatable"))).toMatch(/อย่างน้อย/);
    ls.type({ received: today, vatable: "10000" });
    await ls.submit();
    expect(ls.review()!.textContent).toContain("1 ธ.ค. 2569");
    expect(ls.review()!.textContent).toContain("30,000.00");
    await ls.confirm();
    expect(sent.map((s) => s.body)).toEqual([{
      received: today, prepaid_satang: 3000000,
      contract: { contract_ref: "LS-1", unit_ref: "U-1", package_code: "P-1", start: "2026-12-01", end: "", monthly_vatable_satang: 1000000, monthly_exempt_satang: 0 },
    }]);
  });

  it("keeps the corrections after a refusal and does not retry", async () => {
    replies = [409];
    const { view } = await mount((o) => <PharmacyDispenseForm overview={o} />);
    const rx = form(view, "save-pharmacy-dispense");
    rx.type({ ref: "RX-2", qty: "2" });
    await change(rx.input("drug"), DRUG);
    await rx.submit();
    await rx.confirm();
    await settle();
    expect(sent).toHaveLength(1);
    expect(valueOf(rx.input("ref"))).toBe("RX-2");
    expect(valueOf(rx.input("drug"))).toBe(DRUG);
    expect(walk(view).find((el) => el.getAttribute("role") === "alert")?.textContent).toMatch(/ไม่รับ/);
    expect(walk(rx.el).find((el) => el.tagName === "FIELDSET")?.getAttribute("disabled")).toBeNull();
    expect(doc.activeElement?.getAttribute("type")).toBe("submit");
  });

  it("does not pause offline and resume later; an uncertain send asks to check saved records", async () => {
    onlineManager.setOnline(false);
    replies = ["network"];
    const { view } = await mount((o) => <PharmacyDispenseForm overview={o} />);
    const rx = form(view, "save-pharmacy-dispense");
    rx.type({ ref: "RX-3", qty: "2" });
    await change(rx.input("drug"), DRUG);
    await rx.submit();
    await rx.confirm();
    expect(sent).toHaveLength(1);
    await act(async () => onlineManager.setOnline(true));
    await settle();
    expect(sent).toHaveLength(1);
    expect(walk(view).find((el) => el.getAttribute("role") === "alert")?.textContent).toMatch(/ก่อนส่งซ้ำ/);
  });
  // A browser empties a half-typed date, month or number and only flags it in validity.badInput;
  // with noValidate the form must read that flag itself or an optional end date saves as open-ended.
  it("refuses a half-typed date or month instead of reading it as empty", async () => {
    const { view } = await mount((o) => <LongstayWorkflowForms overview={o} />);
    const ls = form(view, "save-longstay-contract");
    ls.type({ ref: "LS-5", unit: "U-5", package: "P-5", start: "2026-12-01", end: "", received: today, prepaid: "30000", vatable: "10000", exempt: "0" });
    Object.defineProperty(ls.input("end"), "validity", { configurable: true, value: { badInput: true } });
    await ls.submit();
    expect(ls.review()).toBeNull();
    expect(errorFor(view, ls.input("end"))).toMatch(/ไม่ครบ/);
    expect(doc.activeElement).toBe(ls.input("end"));
    // An end date left empty on purpose (no bad input) still reviews as open-ended.
    Object.defineProperty(ls.input("end"), "validity", { configurable: true, value: { badInput: false } });
    await ls.submit();
    expect(ls.review()).toBeTruthy();
    expect(sent).toHaveLength(0);
  });

  it("refuses a half-typed tax month instead of reading it as empty", async () => {
    const vat = await mount((o) => <VATPeriodForm overview={o} />);
    const period = form(vat.view, "save-vat-period");
    period.type({ branch: "00000", exempt: "1", vatable: "1", vat: "1" });
    Object.defineProperty(period.input("period"), "validity", { configurable: true, value: { badInput: true } });
    await period.submit();
    expect(period.review()).toBeNull();
    expect(errorFor(vat.view, period.input("period"))).toMatch(/ไม่ครบ/);
    expect(sent).toHaveLength(0);
  });

  it("refuses start and received dates outside 2000-2099, as the server does", async () => {
    const { view } = await mount((o) => <LongstayWorkflowForms overview={o} />);
    const ls = form(view, "save-longstay-contract");
    ls.type({ ref: "LS-6", unit: "U-6", package: "P-6", start: "1999-12-31", end: "", received: "1999-12-31", prepaid: "30000", vatable: "10000", exempt: "0" });
    await ls.submit();
    expect(ls.review()).toBeNull();
    expect(errorFor(view, ls.input("start"))).toMatch(/วันที่/);
    expect(errorFor(view, ls.input("received"))).toMatch(/วันที่/);
    ls.type({ start: "2000-01-01", received: "2000-01-01" });
    await ls.submit();
    expect(ls.review()).toBeTruthy();
    expect(sent).toHaveLength(0);
  });

  it.each(unclearSends)("after an unclear send, %s on the %s form proves it landed: %j", async (_, kind, before, after, landed) => {
    replies = [{ status: 200, body: base(before) }, "network", { status: 200, body: base(after) }];
    const write = writes[kind];
    function Workflow() {
      const overview = useQuery({
        queryKey: ["hospital", "overview"],
        queryFn: () => fetchJSON<ScopedHospitalOverview>("/api/v2/hospital/overview"),
      });
      return overview.data ? write.render(overview.data) : null;
    }
    const { view } = await mount(() => <Workflow />);
    await settle();
    const f = form(view, write.id);
    f.type(write.input);
    if (kind === "dispense") await change(f.input("drug"), DRUG);
    await f.submit();
    await f.confirm();
    await settle();
    const said = (role: string) => walk(view).filter((el) => el.getAttribute("role") === role).map((el) => el.textContent).join(" ");
    expect(sent).toHaveLength(3);
    expect(sent.filter(({ body }) => body !== null)).toHaveLength(1);
    expect(sent[2].path).toBe("overview");
    expect(said("status").includes("พบรายการนี้")).toBe(landed);
    expect(said("alert").includes("ก่อนส่งซ้ำ")).toBe(!landed);
    if (kind === "void_amortisation") expect(byTestId(view, write.id)).toBeNull();
  });
});
