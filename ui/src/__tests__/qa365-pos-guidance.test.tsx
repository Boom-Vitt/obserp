import { onlineManager, QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { afterEach, expect, it, vi } from "vitest";
import { AuthContext, type SessionInfo } from "../components/AuthGate";
import { I18nProvider } from "../lib/i18n";
import { PosPage } from "../routes/commercial";
import { byTestId, FakeDocument, FakeElement, type FakeNode, fire, settle } from "./fakeDom";

const encode = vi.hoisted(() => vi.fn<(payload: string) => Promise<string>>());
vi.mock("qrcode", () => ({ default: { toDataURL: encode } }));
vi.mock("@tanstack/react-router", async original => ({
  ...(await original<typeof import("@tanstack/react-router")>()),
  useRouter: () => null,
  Link: "a",
}));

const products = "/api/v2/ops/products";
const pos = "/api/v2/commercial/pos";
const four = { id: "p4", sku: "SUP-004", name: "Sample four", unit_price_baht: "1234.56" };
const two = { id: "p2", sku: "SUP-002", name: "Sample two", unit_price_baht: "0.01" };
const uuid = "aaaa0000-0000-4000-8000-000000000001";
const receipts = [
  { receipt_no: "RC-004", payment_method: "", total_baht: "90071992547409.91" },
  { receipt_no: "RC-002", payment_method: "PromptPay", total_baht: "1200.01" },
  { receipt_no: "RC-003", payment_method: "  " }, { receipt_no: uuid }, { payment_method: null },
  { payment_method: "cash" }, { payment_method: "transfer" }, { payment_method: { raw: "private-field" } },
].map((row, i) => ({ id: "receipt-" + i, status: "pending", ...row }));
const tags = (node: FakeNode, tag: string): FakeElement[] => node.childNodes.flatMap(child =>
  child instanceof FakeElement ? [...(child.tagName === tag ? [child] : []), ...tags(child, tag)] : []);
const button = (node: FakeNode, text: string) => tags(node, "BUTTON").find(b => b.textContent.includes(text))!;
const image = (node: FakeNode) => tags(node, "IMG")[0];
const catalog = (items: unknown, org_id = "org") => Response.json({ items, org_id });
const standard = () => catalog([four, two]);
const session = { authenticated: true, role: "member", org_id: "org", user_id: "reader",
  session_id: "session", permissions: ["pos:access", "products:access"] };

function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>(done => { resolve = done; });
  return { promise, resolve };
}

let cleanup: () => void;
afterEach(async () => {
  await act(async () => cleanup());
  onlineManager.setOnline(true);
  vi.unstubAllGlobals();
  encode.mockReset();
});

async function mount(locale: string, read: () => Response | Promise<Response> = standard, receiptRows: Record<string, unknown>[] = receipts) {
  encode.mockImplementation(async payload => "stub-" + payload);
  const doc = new FakeDocument();
  const win = Object.assign(new EventTarget(), { document: doc, HTMLIFrameElement: class {}, setTimeout, clearTimeout,
    location: { search: "" }, localStorage: { getItem: (key: string) => key === "obserp:locale" ? locale : null } });
  doc.defaultView = win;
  const calls: string[] = [];
  const fetch = async (url: string, init?: RequestInit) => {
    calls.push((init?.method ?? "GET") + " " + url);
    if (url === products) return read();
    if (url === pos) return catalog(receiptRows);
    throw new Error("Unexpected request");
  };
  for (const [key, value] of Object.entries({ window: win, document: doc, fetch, IS_REACT_ACT_ENVIRONMENT: true,
    HTMLElement: FakeElement, Element: FakeElement, ShadowRoot: class {} })) vi.stubGlobal(key, value);
  const { createRoot } = await import("react-dom/client");
  const node = doc.body.appendChild(doc.createElement("div"));
  const root = createRoot(node as unknown as Element);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  cleanup = () => { root.unmount(); client.clear(); };
  const render = async (identity: Partial<SessionInfo> = {}, ready = true) => {
    await act(async () => root.render(<QueryClientProvider client={client}>
      <AuthContext.Provider value={{ ready, status: "authenticated", session: { ...session, ...identity },
        landing: false, clearLanding: vi.fn(), signOut: vi.fn() }}>
        <I18nProvider><PosPage /></I18nProvider>
      </AuthContext.Provider>
    </QueryClientProvider>));
    await settle();
  };
  const refresh = async (reply: Response | Promise<Response>) => {
    const previous = read;
    read = () => { read = previous; return reply; };
    await act(async () => { void client.invalidateQueries({ queryKey: ["module", products] }); });
    await settle();
  };
  await render();
  return { node, calls, render, refresh, rows: tags(node, "TR").slice(1) };
}

for (const locale of ["th", "en"]) {
  const th = locale === "th";
  const missing = th ? "ไม่มีข้อมูลวิธีชำระเงิน" : "Payment method unavailable";
  const known = th ? "พร้อมเพย์" : "Promptpay";
  const expected = ["GET " + products, "GET " + pos];
  const offline = th ? /ออฟไลน์.*เชื่อมต่อ/ : /offline.*reconnect/i;

  it(`80: waits offline before the first read and loads products only after reconnect succeeds (${locale})`, async () => {
    onlineManager.setOnline(false);
    const pending = deferred<Response>();
    const { node, calls } = await mount(locale, () => pending.promise);
    expect.soft(node.textContent).toMatch(offline);
    expect(calls).toEqual([]);
    expect(encode).not.toHaveBeenCalled();
    await act(async () => onlineManager.setOnline(true));
    await settle();
    expect(node.textContent).not.toMatch(offline);
    expect(node.textContent).toContain(th ? "กำลังโหลดสินค้า" : "Loading products");
    expect(encode).not.toHaveBeenCalled();
    await act(async () => pending.resolve(standard()));
    await settle();
    expect(node.textContent).toContain("฿1,234.56");
    expect(calls.sort()).toEqual(expected.slice().sort());
  });

  it(`80: reads products and receipts without offering a payment or encoding a QR (${locale})`, async () => {
    const { node, calls, refresh } = await mount(locale);
    expect(node.textContent).toContain(four.name);
    expect(node.textContent).toContain("฿0.01");
    expect(node.textContent).toContain("RC-004");
    expect(node.textContent).not.toMatch(/QR|preview|ตัวอย่าง|ใบเสร็จ|receipt/i);
    expect(button(node, four.sku)).toBeUndefined();
    expect(image(node)).toBeUndefined();
    expect(encode).not.toHaveBeenCalled();
    expect(calls.sort()).toEqual(expected.slice().sort());
    await refresh(catalog([{ ...two, unit_price_baht: "90071992547409.91" }]));
    expect(node.textContent).not.toContain(four.name);
    expect(tags(node, "LI").some(item => item.textContent.includes("฿90,071,992,547,409.91"))).toBe(true);
    await refresh(catalog([{ ...two, unit_price_baht: "0.00" }]));
    expect(node.textContent).toContain("฿0.00");
    expect(encode).not.toHaveBeenCalled();
  });

  it(`80: marks cached products stale, then displays the new price (${locale})`, async () => {
    const { node, calls, refresh } = await mount(locale);
    const next = deferred<Response>();
    await act(async () => onlineManager.setOnline(false));
    await refresh(next.promise);
    expect.soft(node.textContent).toMatch(offline);
    expect.soft(node.textContent).toContain(th ? "อาจไม่เป็นปัจจุบัน" : "out of date");
    expect(image(node)).toBeUndefined();
    expect(calls).toHaveLength(2);
    await act(async () => onlineManager.setOnline(true));
    await settle();
    expect(node.textContent).not.toMatch(offline);
    expect.soft(node.textContent).toContain(th ? "กำลังอัปเดตข้อมูลสินค้า" : "Refreshing products");
    await act(async () => next.resolve(catalog([{ ...two, unit_price_baht: "19.95" }, four])));
    await settle();
    expect(node.textContent).toContain("฿19.95");
    expect(node.textContent).not.toContain("฿0.01");
    await act(async () => onlineManager.setOnline(false));
    await refresh(catalog([four]));
    expect(image(node)).toBeUndefined();
    await act(async () => onlineManager.setOnline(true));
    await settle();
    expect(image(node)).toBeUndefined();
    expect(calls.sort()).toEqual([...expected, "GET " + products, "GET " + products].sort());
  });

  it(`80: distinguishes pending, empty and failed lists and hides retained data on a failed refresh (${locale})`, async () => {
    const pending = deferred<Response>();
    const { node, refresh, calls } = await mount(locale, () => pending.promise);
    expect.soft(node.textContent).toContain(th ? "กำลังโหลด" : "Loading");
    expect(encode).not.toHaveBeenCalled();
    await act(async () => pending.resolve(catalog([])));
    await settle();
    expect.soft(node.textContent).toContain(th ? "ไม่มีสินค้า" : "No products");
    await refresh(standard());
    const next = deferred<Response>();
    await refresh(next.promise);
    expect.soft(Boolean(image(node))).toBe(false);
    await act(async () => next.resolve(new Response("private-failure", { status: 500 })));
    await settle();
    expect(node.textContent).not.toMatch(/SUP-|private-/);
    expect(node.textContent).toContain(th ? "โหลดข้อมูลไม่สำเร็จ" : "Failed to load");
    expect(node.textContent).toContain("RC-004");
    expect(image(node)).toBeUndefined();
    await refresh(standard());
    expect(image(node)).toBeUndefined();
    await refresh(new Response("private-denial", { status: 403 }));
    const alert = tags(node, "P").find(p => p.getAttribute("role") === "alert")!;
    expect(alert.textContent).toContain(th ? "บัญชีนี้ไม่มีสิทธิ์ดูข้อมูลส่วนนี้" : "Your account cannot view this data");
    expect(node.textContent).not.toMatch(/SUP-|private-|Failed to load|โหลดข้อมูลไม่สำเร็จ/);
    expect(image(node)).toBeUndefined();
    expect(node.textContent).toContain("RC-004");
    expect(calls.sort()).toEqual(["GET " + pos, ...Array(5).fill("GET " + products)].sort());
  });

  it(`81: keeps totals tabular and distinguishes exact zero from absent or malformed amounts (${locale})`, async () => {
    const { rows } = await mount(locale, standard, [
      ...receipts.slice(0, 3), { ...receipts[3], total_baht: "0.00" }, { ...receipts[4], total_baht: "1.234" },
    ]);
    const totals = rows.map(row => tags(row, "TD")[3]);
    expect(totals.map(td => td.textContent)).toEqual(["฿90,071,992,547,409.91", "฿1,200.01", "—", "฿0.00", "—"]);
    for (const td of totals) expect(td.getAttribute("class") ?? "").toContain("tabular-nums");
  });

  it(`81: labels absent methods, preserves known methods, masks numbers and names POS document details (${locale})`, async () => {
    const { node, rows, calls } = await mount(locale);
    expect.soft(rows.map(row => tags(row, "TD")[1].textContent)).toEqual([
      missing, known, missing, missing, missing, th ? "เงินสด" : "Cash", th ? "โอนเงิน" : "Transfer", missing,
    ]);
    expect(node.textContent).not.toContain(uuid);
    expect.soft(node.textContent).not.toMatch(/private-|฿0\.00/);
    await fire(rows[0], "onClick", { target: { closest: () => null } });
    const detail = byTestId(node, "record-view")!;
    const heading = tags(detail, "H2")[0];
    expect(heading?.textContent).toBe(th ? "รายละเอียดเอกสารหน้าร้าน" : "POS document details");
    expect(heading.getAttribute("id")).toBeTruthy();
    expect(detail.getAttribute("aria-labelledby")).toBe(heading.getAttribute("id"));
    expect(tags(detail, "DD").map(dd => dd.textContent)).toEqual([
      "RC-004", missing, tags(rows[0], "TD")[2].textContent, "฿90,071,992,547,409.91",
    ]);
    expect(calls.sort()).toEqual(expected.slice().sort());
  });

  it(`81: keeps next and previous in two-row receipt review with exact amounts (${locale})`, async () => {
    const { node, rows, calls } = await mount(locale);
    await fire(button(node, th ? "เลือกแถว" : "Select rows"), "onClick");
    for (const row of rows.slice(0, 2)) await fire(tags(row, "INPUT")[0], "onChange", { currentTarget: { checked: true } });
    await fire(button(node, th ? "ตรวจรายการที่เลือก" : "Review selected"), "onClick");
    const dialog = tags(node, "DIALOG")[0];
    expect.soft(dialog.textContent).toContain(missing);
    expect(dialog.textContent).toContain("1 / 2");
    await fire(button(dialog, th ? "ถัดไป" : "Next"), "onClick");
    expect(dialog.textContent).toContain("2 / 2");
    expect(dialog.textContent).toContain("RC-002");
    expect(dialog.textContent).toContain(known);
    expect(dialog.textContent).toContain("฿1,200.01");
    expect(dialog.textContent).not.toContain(missing);
    await fire(button(dialog, th ? "ก่อนหน้า" : "Previous"), "onClick");
    expect(dialog.textContent).toContain("RC-004");
    expect(dialog.textContent).toContain(missing);
    expect(dialog.textContent).toContain("฿90,071,992,547,409.91");
    expect(calls.sort()).toEqual(expected.slice().sort());
  });
}

it("80: rejects malformed, masked, out-of-scope rows without guessing prices", async () => {
  const { node, refresh } = await mount("en", () => catalog([{ ...four, id: "" }, two]));
  expect.soft(Boolean(image(node))).toBe(false);
  for (const items of [[{ ...two, org_id: "elsewhere" }],
    [], [null], "invalid"]) {
    await refresh(catalog(items));
    expect(node.textContent).not.toContain(two.sku);
  }
  const count = encode.mock.calls.length;
  for (const unit_price_baht of [undefined, null, "", "  ", "•••", "0.009", "-1", "90071992547409.92", { price: 12 }]) {
    await refresh(catalog([{ ...two, unit_price_baht }]));
    expect(node.textContent).toContain(two.sku);
    expect(node.textContent).not.toContain("฿0.01");
    expect(node.textContent).not.toContain("฿0.00");
  }
  expect(encode.mock.calls).toHaveLength(count);
});

it("80: changing identity or site cannot reuse a previous catalog, even if a late response arrives", async () => {
  let reply: Response | Promise<Response> = standard();
  const { node, render, refresh } = await mount("en", () => reply);
  const old = deferred<Response>();
  await refresh(old.promise);
  reply = catalog([{ ...two, name: "Current" }]);
  await render({ user_id: "new-user" });
  await act(async () => old.resolve(standard()));
  await settle();
  expect(node.textContent).toContain("Current");
  expect(node.textContent).not.toContain(two.name);
  expect(image(node)).toBeUndefined();
  reply = catalog([{ ...two, name: "East" }]);
  await render({ user_id: "new-user", operating_site: "east" });
  expect(node.textContent).toContain("East");
  expect(image(node)).toBeUndefined();
  await render({ operating_site: "east" }, false);
  expect(node.textContent).not.toContain(two.sku);
  expect(image(node)).toBeUndefined();
});

it("80: hides IDs without an SKU and drops a mismatched organization", async () => {
  const { node, refresh } = await mount("en", () => catalog([{ ...four, sku: null, id: uuid }]));
  expect(node.textContent).toContain(four.name);
  expect(node.textContent).not.toContain(uuid);
  await refresh(catalog([four], "elsewhere"));
  expect(node.textContent).not.toContain(four.name);
  expect(image(node)).toBeUndefined();
});

it("80–81: a denied product list leaves the existing POS receipt read usable", async () => {
  let denied = false;
  const { node, render, calls, rows } = await mount("en", () =>
    denied ? new Response("private-denial", { status: 403 }) : standard());
  denied = true;
  await render({ permissions: ["pos:access"], roles: ["pos_clinic_desk"] });
  expect(node.textContent).not.toMatch(/private-|SUP-/);
  expect(image(node)).toBeUndefined();
  await fire(rows[1], "onClick", { target: { closest: () => null } });
  expect(byTestId(node, "record-view")!.textContent).toContain("Promptpay");
  expect(calls.sort()).toEqual(["GET " + products, "GET " + products, "GET " + pos].sort());
});
