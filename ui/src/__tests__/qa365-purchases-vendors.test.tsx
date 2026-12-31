import { act, useState, type ReactNode } from "react";
import { describe, expect, it, vi } from "vitest";
import { AuthContext, useAuthSession, type SessionInfo } from "../components/AuthGate";
import { PurchasesPage, VendorsPage } from "../routes/finance";
import { fire, settle, type FakeElement, type FakeNode } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

vi.mock("@tanstack/react-router", async original => ({
  ...(await original<typeof import("@tanstack/react-router")>()),
  Link: ({ children }: { children: ReactNode }) => <a>{children}</a>,
}));

const vendors = "/api/v2/finance/vendors";
const purchases = "/api/v2/finance/purchases";
const po = {
  id: "private-order", po_no: "QA-001", vendor_name: "Test A", status: "draft",
  subtotal_baht: "1250.01", vat_baht: "87.50", wht_baht: "0.00", total_baht: "1337.51",
  net_baht: "9007199254740993.01", lines: ["private-item"], received_at: "private-date",
};
const other = { id: "private-other", po_no: "QA-002", vendor_name: "Test B", status: "sent", vat_baht: null, subtotal_satang: 1 };
const vendor = {
  id: "private-vendor", name: "Test A", tax_id_masked: "xxxxxxxxxx123", tax_id: "private-tax",
  payment_terms_days: 45, total_baht: "1030.04", operating_site_code: "private-site",
};
const secondVendor = { id: "private-second", name: "Test B", tax_id_masked: "****4567", payment_terms_days: 1 };
const lineSum = {
  id: "private-order", po_no: "QA-003", vendor_name: "Test A", status: "draft",
  subtotal_satang: 100000, total_satang: 100000, net_satang: 100000, vat_satang: 0, wht_satang: 0,
};
const formattedSum = {
  ...lineSum, subtotal_baht: "1000.00", total_baht: "1000.00", net_baht: "1000.00", vat_baht: "0.00", wht_baht: "0.00",
};
const tags = (root: FakeNode, tag: string) => elements(root).filter(el => el.nodeName === tag);
const texts = (root: FakeNode, tag: string) => tags(root, tag).map(el => el.textContent);
const rows = (root: FakeNode) => tags(root, "TR").filter(el => el.hasAttribute("data-opens"));
const open = (root: FakeNode, index = 0) => fire(rows(root)[index], "onClick", { target: { closest: () => null } });
const button = (root: FakeNode, label: string) => tags(root, "BUTTON").find(el => el.textContent === label)!;
const language = (locale: string) => () => localStorage.setItem("obserp:locale", locale);
const pending = () => {
  let release!: (value: Response) => void;
  const response = new Promise<Response>(resolve => { release = resolve; });
  return { response, release };
};

function Member({ children, permissions, tabs, ready = true }: {
  children: ReactNode; permissions: string[]; tabs?: string[]; ready?: boolean;
}) {
  const auth = useAuthSession();
  const [restricted, setRestricted] = useState(false);
  const session: SessionInfo = {
    authenticated: true, role: "member", effective_tabs: tabs,
    permissions: restricted ? permissions.slice(0, 1) : permissions,
  };
  return (
    <AuthContext.Provider value={{ ...auth, session, ready }}>
      <button data-testid="restrict" onClick={() => setRestricted(!restricted)}>Change permissions</button>
      {children}
    </AuthContext.Provider>
  );
}

const fields = ["name", "tax_id", "payment_terms_days"] as const;
type Field = typeof fields[number];
async function mountVendor(locale = "en", page = <VendorsPage />) {
  const ui = await mountAiPage(page, (_, init) => init?.method === "POST"
    ? json({ item: vendor }, 201) : json({ items: [vendor, secondVendor] }), language(locale));
  const form = () => tags(ui.container, "FORM")[0];
  const input = (key: Field) => tags(form(), "INPUT").find(el => (el as FakeElement & { name: string }).name === key)!;
  const change = (key: Field, value: string) => fire(input(key), "onChange", { target: { value } });
  const values = () => fields.map(key => (input(key) as FakeElement & { value: string }).value);
  const hint = (key: Field) => (input(key).getAttribute("aria-describedby") ?? "").split(" ")
    .map(id => elements(form()).find(el => el.getAttribute("id") === id)?.textContent).join(" ");
  const submitEvent = { preventDefault() {}, currentTarget: { elements: { namedItem: input } } };
  const submit = () => fire(form(), "onSubmit", submitEvent);
  const posts = () => ui.fetcher.mock.calls.filter(([, init]) => init?.method === "POST")
    .map(([url, init]) => [url, JSON.parse(String(init?.body))]);
  return { ...ui, form, input, values, change, hint, submit, submitEvent, posts };
}

it.each([
  { ready: false, permissions: ["purchases:access", "vendors:access", "vendors:create"] },
  { ready: true, permissions: ["dashboard:access"] },
])("withholds both pages and requests while access is pending or denied (ready=$ready)", async ({ ready, permissions }) => {
  const { container, fetcher } = await mountAiPage(
    <Member ready={ready} permissions={permissions}><PurchasesPage /><VendorsPage /></Member>,
    () => json({ items: [po, vendor] }));
  expect(fetcher).not.toHaveBeenCalled();
  expect(texts(container, "H1")).toEqual([]);
  expect(tags(container, "FORM")).toHaveLength(0);
  expect(rows(container)).toHaveLength(0);
});

it.each(["purchases", "vendors"])("drops a pending %s list on loss of read access", async route => {
  const wait = pending();
  const { container, click, get, find, fetcher } = await mountAiPage(
    <Member permissions={["dashboard:access", route + ":access"]}>
      {route === "purchases" ? <PurchasesPage /> : <VendorsPage />}
    </Member>, () => wait.response);
  expect(get("loading-state").textContent).toBeTruthy();
  expect(rows(container)).toHaveLength(0);
  await click("restrict");
  wait.release(json({ items: [route === "purchases" ? po : vendor] }));
  await settle();
  expect(find("loading-state")).toBeNull();
  expect(container.textContent).not.toContain("Test A");
  expect(fetcher).toHaveBeenCalledTimes(1);
});

describe.each(["th", "en"])("QA365 purchases and vendors (%s)", locale => {
  const th = locale === "th";
  const refresh = th ? "รีเฟรช" : "Refresh";
  const refreshed = th ? "รีเฟรชรายการใบสั่งซื้อแล้ว" : "Purchase orders refreshed.";
  const amountLabel = th ? "ยอดใบสั่งซื้อ" : "PO amount";
  const unavailable = th ? "ไม่ระบุในข้อมูลที่ได้รับ" : "Not available in supplied data";

  it.each(["PO", "vendor"])("does not report placeholder zeros in the %s table or single detail", async kind => {
    const order = kind === "PO";
    const row = order ? formattedSum : { ...vendor, total_baht: "0.00", total_satang: 0 };
    const { container, get, fetcher } = await mountAiPage(order ? <PurchasesPage /> : <VendorsPage />,
      () => json({ items: [row] }), language(locale));
    await open(container);
    const dialog = get("record-view");
    expect(container.textContent).not.toContain("฿0.00");
    if (order) {
      expect(texts(container, "TH").at(-1)).toBe(amountLabel);
      expect(texts(rows(container)[0], "TD").at(-1)).toBe("฿1,000.00");
      expect(texts(dialog, "DT").slice(3, -1)).toEqual(th
        ? ["ภาษีมูลค่าเพิ่ม", "ภาษีหัก ณ ที่จ่าย", amountLabel] : ["VAT", "WHT", amountLabel]);
      expect(texts(dialog, "DD").slice(3, -1)).toEqual([unavailable, unavailable, "฿1,000.00"]);
    } else {
      expect(texts(rows(container)[0], "TD")[3]).toBe(unavailable);
      expect(texts(dialog, "DD")).toEqual(["Test A", "xxxxxxxxxx123", "45", unavailable]);
    }
    expect(fetcher.mock.calls.map(([url]) => url)).toEqual([order ? purchases : vendors]);
  });

  it.each(["PO", "vendor"])("keeps distinct %s figures and handles repeated amounts in selected review", async kind => {
    const order = kind === "PO";
    const items = order ? [lineSum, {
      ...other, subtotal_satang: 100000, vat_satang: 7000, wht_satang: 3000, total_satang: 107000, net_satang: 104000,
    }] : [
      { ...secondVendor, total_satang: 0 }, { ...vendor, total_baht: "9007199254740993.01" },
    ];
    const { container, click, fetcher } = await mountAiPage(order ? <PurchasesPage /> : <VendorsPage />,
      () => json({ items }), language(locale));
    expect(rows(container).map(row => texts(row, "TD")[3])).toEqual(order
      ? ["฿1,000.00", "฿1,040.00"] : [unavailable, "฿9,007,199,254,740,993.01"]);
    await click(button(container, th ? "เลือกแถว" : "Select rows"));
    for (const row of rows(container)) await fire(tags(row, "INPUT")[0], "onChange", { currentTarget: { checked: true } });
    await click(button(container, th ? "ตรวจรายการที่เลือก" : "Review selected"));
    const dialog = tags(container, "DIALOG")[0];
    const amounts = () => texts(dialog, "DD").slice(3, order ? -1 : undefined);
    expect(amounts()).toEqual(order ? [unavailable, unavailable, "฿1,000.00"] : [unavailable]);
    if (order) expect(texts(dialog, "DT").slice(3, -1).at(-1)).toBe(amountLabel);
    await click(button(dialog, th ? "ถัดไป" : "Next"));
    expect(amounts()).toEqual(order ? ["฿1,000.00", "฿70.00", "฿30.00", "฿1,070.00", "฿1,040.00"] : ["฿9,007,199,254,740,993.01"]);
    expect(container.textContent).not.toContain("private-");
    expect(fetcher).toHaveBeenCalledTimes(1);
  });

  it("distinguishes a zero PO amount from unavailable values", async () => {
    const zero = { ...lineSum, subtotal_baht: "0.00", subtotal_satang: 0, total_satang: 0, net_satang: 0 };
    const { container, get } = await mountAiPage(<PurchasesPage />, () => json({ items: [zero, other] }), language(locale));
    expect(rows(container).map(row => texts(row, "TD").at(-1))).toEqual(["฿0.00", "—"]);
    await open(container);
    expect(texts(get("record-view"), "DD").slice(3, -1)).toEqual([unavailable, unavailable, "฿0.00"]);
  });

  it("retains both reported taxes even when all three PO amounts coincide", async () => {
    const row = { ...formattedSum, vat_baht: "1.00", wht_baht: "1.00", vat_satang: 100, wht_satang: 100 };
    const { container, get } = await mountAiPage(<PurchasesPage />, () => json({ items: [row] }), language(locale));
    await open(container);
    expect(texts(get("record-view"), "DD").slice(3, -1)).toEqual(["฿1.00", "฿1.00", "฿1,000.00"]);
  });

  it("keeps different exact subtotal and VAT when reported total and PO amount coincide", async () => {
    const row = { ...po, subtotal_baht: "9007199254740993.00", vat_baht: "0.01", total_baht: po.net_baht };
    const { container, get } = await mountAiPage(<PurchasesPage />, () => json({ items: [row] }), language(locale));
    await open(container);
    expect(texts(get("record-view"), "DD").slice(3, -1)).toEqual([
      "฿9,007,199,254,740,993.00", "฿0.01", unavailable, "฿9,007,199,254,740,993.01",
    ]);
  });

  it("names the PO and shows only returned amounts and permission-appropriate receipt instructions", async () => {
    const { container, get, fetcher } = await mountAiPage(<PurchasesPage />, () => json({ items: [po, other] }), language(locale));
    await open(container);
    const dialog = get("record-view");
    const heading = th ? "รายละเอียดใบสั่งซื้อ" : "Purchase order details";
    expect(texts(dialog, "H2")).toEqual([heading]);
    expect(dialog.getAttribute("aria-label")).toBe(heading);
    expect(texts(dialog, "DT")).toEqual(th
      ? ["เลขที่ใบสั่งซื้อ", "ผู้ขาย", "สถานะ", "ยอดย่อยตามข้อมูล", "ภาษีมูลค่าเพิ่ม", "ภาษีหัก ณ ที่จ่าย", "ยอดรวมตามข้อมูล", amountLabel, "การรับสินค้า"]
      : ["PO No", "Vendor", "Status", "Reported subtotal", "VAT", "WHT", "Reported total", amountLabel, "Goods receipts"]);
    expect(texts(dialog, "DD")).toEqual([
      "QA-001", "Test A", th ? "ร่าง" : "Draft", "฿1,250.01", "฿87.50", unavailable, "฿1,337.51", "฿9,007,199,254,740,993.01",
      expect.stringMatching(th ? /คลังและตรวจรับ.*PO.*SKU.*GRN.*บันทึกใบรับสินค้า/ : /Supply Chain & FEFO.*PO.*SKU.*GRN.*Save goods receipt/),
    ]);
    expect(texts(rows(container)[0], "TD").at(-1)).toBe("฿9,007,199,254,740,993.01");
    expect(texts(rows(container)[1], "TD").at(-1)).toBe("—");
    expect(container.textContent).not.toContain("private-");
    expect(tags(dialog, "BUTTON")).toHaveLength(1);
    expect(tags(dialog, "A")).toHaveLength(0);
    expect(fetcher.mock.calls.map(([url]) => url)).toEqual([purchases]);
  });

  it("keeps the vendor mask unchanged in named read-only details and withholds unexpected raw values", async () => {
    const { container, get, find, client, fetcher } = await mountVendor(locale,
      <Member permissions={["vendors:access"]}><VendorsPage /></Member>);
    expect(tags(container, "FORM")).toHaveLength(0);
    expect(find("row-more")).toBeNull();
    await open(container);
    const dialog = get("record-view");
    const heading = th ? "รายละเอียดผู้ขาย" : "Vendor details";
    expect(dialog.getAttribute("aria-label")).toBe(heading);
    expect(texts(dialog, "H2")).toEqual([heading]);
    expect(texts(dialog, "DT")).toEqual(texts(container, "TH"));
    expect(texts(dialog, "DD")).toEqual(["Test A", "xxxxxxxxxx123", "45", "฿1,030.04"]);
    expect(texts(rows(container)[1], "TD")).toEqual(["Test B", "****4567", "1", "—"]);
    expect(tags(dialog, "INPUT")).toHaveLength(0);
    client.setQueriesData({ queryKey: ["module", vendors] }, { items: [{ ...vendor, tax_id_masked: "1234567890123" }] });
    await settle();
    expect(texts(dialog, "DD")[1]).toBe("—");
    expect(container.textContent).not.toMatch(/private-|1234567890123/);
    expect(fetcher).toHaveBeenCalledTimes(1);
  });

  it.each(["PO", "vendor"])("reviews two %s rows in display order, next and back", async kind => {
    const order = kind === "PO";
    const { container, click, fetcher } = await mountAiPage(order ? <PurchasesPage /> : <VendorsPage />,
      () => json({ items: order ? [po, other] : [vendor, secondVendor] }), language(locale));
    await click(button(container, th ? "เลือกแถว" : "Select rows"));
    for (const row of rows(container).reverse()) await fire(tags(row, "INPUT")[0], "onChange", { currentTarget: { checked: true } });
    await click(button(container, th ? "ตรวจรายการที่เลือก" : "Review selected"));
    const dialog = tags(container, "DIALOG")[0];
    const first = texts(dialog, "DD");
    expect(dialog.textContent).toContain("1 / 2");
    expect(first).toContain(order ? unavailable : "xxxxxxxxxx123");
    if (order) expect(first).not.toContain("฿0.00");
    await click(button(dialog, th ? "ถัดไป" : "Next"));
    expect(dialog.textContent).toContain("2 / 2");
    expect(dialog.textContent).toContain("Test B");
    if (order) expect(texts(dialog, "DD").slice(3, 8)).toEqual(["฿0.01", "—", "—", "—", "—"]);
    else expect(texts(dialog, "DD")).toEqual(["Test B", "****4567", "1", "—"]);
    await click(button(dialog, th ? "ก่อนหน้า" : "Previous"));
    expect(dialog.textContent).toContain("1 / 2");
    expect(texts(dialog, "DD")).toEqual(first);
    expect(container.textContent).not.toContain("private-");
    expect(fetcher).toHaveBeenCalledTimes(1);
  });

  it("announces only completed manual refreshes and drops feedback on failure or permission change", async () => {
    const { container, fetcher, click, get } = await mountAiPage(
      <Member permissions={["purchases:access", "inventory:access"]}><PurchasesPage /></Member>,
      () => json({ items: [po] }), language(locale));
    const reload = () => click(button(container, refresh));
    const wait = pending();
    fetcher.mockReturnValueOnce(wait.response);
    await reload();
    expect(container.textContent).not.toContain(refreshed);
    wait.release(json({ items: [other] }));
    await settle();
    expect(elements(container).filter(el => el.getAttribute("role") === "status").map(el => el.textContent)).toContain(refreshed);
    expect(container.textContent).toContain("QA-002");
    fetcher.mockResolvedValueOnce(json({ error: "private-error" }, 500));
    await reload();
    expect(get("error-state").getAttribute("role")).toBe("alert");
    expect(container.textContent).not.toContain(refreshed);
    await reload();
    expect(container.textContent).toContain(refreshed);
    await click("restrict");
    expect(container.textContent).not.toContain(refreshed);
    expect(container.textContent).not.toContain("private-");
  });

  it("labels all three filled inputs, links blank-name feedback and explains the server default", async () => {
    const { input, change, hint, form, submit, posts, values } = await mountVendor(locale);
    expect(values()).toEqual(["", "", "30"]);
    await submit();
    expect(posts()).toEqual([]);
    expect(input("name").getAttribute("aria-invalid")).toBe("true");
    await change("name", "\u0085  ");
    await change("tax_id", "1234567890123");
    const labels = fields.map(key => tags(form(), "LABEL").find(el => el.getAttribute("for") === input(key).getAttribute("id"))?.textContent);
    expect(labels).toEqual(th ? ["ชื่อผู้ขาย", "เลขประจำตัวผู้เสียภาษี (ไม่บังคับ)", "เครดิต (วัน)"]
      : ["Vendor name", "Tax ID (optional)", "Terms (days)"]);
    expect(hint("name")).toMatch(/200/);
    expect(hint("tax_id")).toMatch(/80/);
    expect(hint("payment_terms_days")).toMatch(th ? /1.*3650.*ว่าง.*0.*30 วัน/ : /1.*3650.*blank.*0.*30 days/i);
    await submit();
    expect(posts()).toEqual([]);
    expect(input("name").getAttribute("aria-invalid")).toBe("true");
    expect(form().ownerDocument?.activeElement === input("name")).toBe(true);
    expect(hint("name")).toMatch(th ? /กรุณาระบุชื่อผู้ขาย/ : /Enter a vendor name/);
    await change("name", "Test");
    expect(input("name").getAttribute("aria-invalid")).not.toBe("true");
    expect(form().textContent).not.toContain("1234567890123");
  });

  it("rejects blank, zero, partial and non-whole terms without falling back or truncating", async () => {
    const { input, change, hint, submit, posts } = await mountVendor(locale);
    await change("name", "Test");
    for (const value of ["", " ", "0", "-1", "1.2", "2e2", "12xyz", "3651", "๐", "-๑", "+๑", "๑.๕", "๓๖๕๑"]) {
      await change("payment_terms_days", value);
      await submit();
      expect(posts(), value).toEqual([]);
      expect(input("payment_terms_days").getAttribute("aria-invalid")).toBe("true");
      expect(hint("payment_terms_days")).toMatch(th ? /กรอกจำนวนเต็ม/ : /Enter a whole number/);
    }
  });

  it("accepts Thai and mixed digits as whole credit days without changing the payload or default", async () => {
    const { change, submit, posts, values } = await mountVendor(locale);
    for (const [digits, days] of [["๑", 1], ["๔5", 45], ["๓๖๕๐", 3650]] as const) {
      await change("name", "Test");
      await change("payment_terms_days", digits);
      expect(values()[2]).toBe(digits);
      await submit();
      expect(posts().at(-1)).toEqual([vendors, { name: "Test", tax_id: "", payment_terms_days: days }]);
      expect(values()[2]).toBe("30");
    }
    expect(posts()).toHaveLength(3);
  });

  it("retains the draft on failure, guards same-tick and pending submissions, retries and resets", async () => {
    const { form, posts, input, change, values, submit, submitEvent, fetcher, container } = await mountVendor(locale);
    const wait = pending();
    fetcher.mockReturnValueOnce(wait.response);
    await change("name", "Test");
    await change("tax_id", "1234567890123");
    await change("payment_terms_days", "45");
    const key = Object.keys(form()).find(k => k.startsWith("__reactProps$"))!;
    const { onSubmit } = (form() as unknown as Record<string, { onSubmit: (event: unknown) => void }>)[key];
    await act(async () => { onSubmit(submitEvent); onSubmit(submitEvent); });
    await settle();
    await submit();
    await change("name", "Ignored");
    expect(posts()).toEqual([[vendors, { name: "Test", tax_id: "1234567890123", payment_terms_days: 45 }]]);
    expect(fields.every(key => input(key).hasAttribute("readOnly"))).toBe(true);
    expect(form().textContent).toContain(th ? "กำลังบันทึก" : "Saving");
    await act(async () => wait.release(json({ error: "private-1234567890123" }, 403)));
    await settle();
    expect(form().textContent).toContain(th ? "บันทึกไม่ได้" : "Not saved");
    expect(values()).toEqual(["Test", "1234567890123", "45"]);
    fetcher.mockResolvedValueOnce(json({ item: vendor }, 201));
    await submit();
    expect(posts()).toEqual([posts()[0], posts()[0]]);
    expect(fetcher.mock.calls.at(-1)?.[0]).toBe(vendors);
    expect(fetcher.mock.calls.at(-1)?.[1]?.method ?? "GET").toBe("GET");
    expect(values()).toEqual(["", "", "30"]);
    expect(container.textContent).not.toMatch(/private-|1234567890123/);
    expect(container.textContent).toContain(th ? "บันทึกข้อมูลเรียบร้อย" : "Saved to ledger");
  });

  it("distinguishes active and archived empty lists, failed reads and retry without losing the draft", async () => {
    const { container, get, find, click, fetcher, change, values, posts } = await mountVendor(locale);
    await change("name", "Draft");
    fetcher.mockResolvedValueOnce(json({ items: [] }));
    await click(button(container, refresh));
    expect(get("empty-state").textContent).toContain(th ? "ไม่มีผู้ขายในรายการหลัก" : "No active vendors");
    fetcher.mockResolvedValueOnce(json({ error: "private-error" }, 500));
    await click("show-archived");
    expect(find("empty-state")).toBeNull();
    expect(get("error-state").textContent).toContain(th ? "โหลดข้อมูลไม่สำเร็จ" : "Failed to load");
    expect(container.textContent).not.toContain("private-");
    fetcher.mockResolvedValueOnce(json({ items: [] }));
    await click(tags(get("error-state"), "BUTTON")[0]);
    expect(fetcher.mock.calls.at(-1)?.[0]).toBe(vendors + "?archived=1");
    expect(get("empty-state").textContent).toContain(th ? "ไม่มีผู้ขายที่เก็บเข้าคลัง" : "No archived vendors");
    expect(find("error-state")).toBeNull();
    expect(values()[0]).toBe("Draft");
    expect(posts()).toEqual([]);
  });
});

it.each(["PO", "vendor"])("does not stringify private objects or guess malformed %s values", async kind => {
  const isPO = kind === "PO";
  const unexpected = { tax_id: "private-tax" };
  const row = isPO
    ? { ...po, po_no: ["private-ref"], vendor_name: unexpected, status: unexpected, net_baht: "private-net",
      total_baht: "1.235", total_satang: Number.MAX_SAFE_INTEGER + 1 }
    : { ...vendor, name: unexpected, payment_terms_days: unexpected, tax_id_masked: "private-tax", total_baht: "1e5" };
  const { container, get } = await mountAiPage(isPO ? <PurchasesPage /> : <VendorsPage />,
    () => json({ items: [row] }), language("en"));
  await open(container);
  expect(container.textContent).not.toContain("private-");
  expect(texts(rows(container)[0], "TD").slice(0, 4)).toEqual(["—", "—", "—", "—"]);
  expect(texts(get("record-view"), "DD").slice(isPO ? 6 : 3, isPO ? 8 : 4)).toEqual(isPO ? ["—", "—"] : ["—"]);
});

it.each([
  { permissions: ["purchases:access"], grn: false, save: false },
  { permissions: ["purchases:access", "finance:access"], grn: false, save: false },
  { permissions: ["purchases:access", "inventory:access"], grn: false, save: false },
  { permissions: ["purchases:access", "inventory:access", "finance:access"], grn: true, save: false },
  { permissions: ["purchases:access", "inventory:access", "inventory:create"], grn: false, save: true },
  { permissions: ["purchases:access", "inventory:access", "inventory:create", "finance:access"], tabs: ["purchases"], grn: false, save: false },
])("limits receipt guidance to visible ERP panels ($permissions, $tabs)", async ({ permissions, tabs, grn, save }) => {
  const { container, get, fetcher } = await mountAiPage(
    <Member permissions={permissions} tabs={tabs}><PurchasesPage /></Member>, () => json({ items: [po] }), language("en"));
  await open(container);
  const dialog = get("record-view");
  expect(dialog.textContent).toContain("Goods receipts");
  expect(dialog.textContent.includes("Supply Chain & FEFO")).toBe(grn || save);
  expect(dialog.textContent.includes("GRN")).toBe(grn);
  expect(dialog.textContent.includes("Save goods receipt")).toBe(save);
  if (!grn && !save) expect(dialog.textContent).toContain("warehouse team");
  expect(fetcher).toHaveBeenCalledTimes(1);
});

it("clears a PO detail and ignores a late manual refresh when receipt access changes", async () => {
  const { container, click, find, fetcher } = await mountAiPage(
    <Member permissions={["purchases:access", "inventory:access", "finance:access"]}><PurchasesPage /></Member>,
    () => json({ items: [po] }), language("en"));
  const wait = pending();
  fetcher.mockReturnValueOnce(wait.response);
  await click(button(container, "Refresh"));
  await open(container);
  await click("restrict");
  wait.release(json({ items: [other] }));
  await settle();
  expect(!!find("record-view")).toBe(false);
  expect(container.textContent).not.toMatch(/QA-002|refreshed|GRN/);
});

it("rejects internal ASCII controls, excess runes and tax prefixes which the store would drop", async () => {
  const { input, submit, posts, change, hint, form } = await mountVendor();
  for (const key of ["name", "tax_id"] as const) {
    const limit = key === "name" ? 200 : 80;
    await change("name", "Valid");
    for (const value of ["A\u0001B", "A\u007FB", "𐐀".repeat(limit + 1), ...(key === "tax_id" ? [" x01", "X01", "****123"] : [])]) {
      await change(key, value);
      await submit();
      expect(posts()).toEqual([]);
      expect(input(key).getAttribute("aria-invalid")).toBe("true");
      expect(form().ownerDocument?.activeElement === input(key)).toBe(true);
      expect(hint(key)).toMatch(/Remove control|Use at most|unmasked/i);
      expect(form().textContent).not.toContain(value);
    }
  }
});

it.each([1, 3650])("accepts the exact rune boundaries and sends %i days as an integer", async days => {
  const { submit, posts, change } = await mountVendor();
  const name = "𐐀".repeat(200);
  const tax = days === 1 ? "" : "𐐀".repeat(80);
  await change("name", "\u0085" + name + "  ");
  await change("tax_id", " " + tax + "\t");
  await change("payment_terms_days", String(days));
  await submit();
  expect(posts()).toEqual([[vendors, { name, tax_id: tax, payment_terms_days: days }]]);
});

it("requires confirmation and sends only the chosen vendor id to archive", async () => {
  const { click, get, posts } = await mountVendor();
  await click("row-more");
  await click("row-archive");
  expect(get("archive-confirm").textContent).toContain("Test A");
  expect(get("archive-confirm").textContent).not.toContain("private-");
  expect(posts()).toEqual([]);
  await click("archive-confirm-button");
  expect(posts()).toEqual([[vendors + "/archive", { id: vendor.id }]]);
});

it("drops the form, draft and open archive confirmation when create and delete permissions disappear", async () => {
  const { container, values, click, find, change, posts } = await mountVendor("en",
    <Member permissions={["vendors:access", "vendors:create", "vendors:delete"]}><VendorsPage /></Member>);
  await change("tax_id", "1234567890123");
  await click("row-more");
  await click("row-archive");
  await click("restrict");
  expect(!!find("archive-confirm")).toBe(false);
  expect(find("row-more")).toBeNull();
  expect(tags(container, "FORM")).toHaveLength(0);
  await click("restrict");
  expect(values()).toEqual(["", "", "30"]);
  expect(posts()).toEqual([]);
});

it("hides the detail and draft across read permission loss, even if a save completes late", async () => {
  const { container, click, find, change, submit, fetcher, posts } = await mountVendor("en",
    <Member permissions={["dashboard:access", "vendors:access", "vendors:create"]}><VendorsPage /></Member>);
  const wait = pending();
  fetcher.mockReturnValueOnce(wait.response);
  await change("name", "Draft");
  await submit();
  await open(container);
  await click("restrict");
  await act(async () => wait.release(json({ item: vendor })));
  await settle();
  expect(!!find("record-view")).toBe(false);
  expect(tags(container, "FORM")).toHaveLength(0);
  expect(container.textContent).not.toMatch(/Test A|Draft|Saved to ledger/);
  expect(posts()).toEqual([[vendors, { name: "Draft", tax_id: "", payment_terms_days: 30 }]]);
  expect(fetcher).toHaveBeenCalledTimes(2);
  fetcher.mockResolvedValueOnce(json({ items: [secondVendor] }));
  await click("restrict");
  expect(fetcher).toHaveBeenCalledTimes(3);
  expect(container.textContent).not.toContain("Test A");
});
