import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { afterEach, expect, it, vi } from "vitest";
import { AuthContext } from "../components/AuthGate";
import { I18nProvider } from "../lib/i18n";
import { QuotesPage } from "../routes/finance";
import { byTestId, FakeDocument, FakeElement, type FakeNode, fire, settle } from "./fakeDom";

vi.mock("@tanstack/react-router", async original => ({
  ...(await original<typeof import("@tanstack/react-router")>()),
  useRouter: () => null,
}));

const longNumber = "QT-" + "7".repeat(61);
const rows = ["draft", "sent", "accepted", "converted", "unknown", "declined", "expired"].map((status, i) => ({
  id: "aaaa0000-0000-4000-8000-00000000000" + i, status, client_name: "Sample " + i, total_baht: "1234.56",
  quote_no: ["QUO-2026-000001", "2026-12-17", longNumber, "QT-4"][i] ?? "QT-" + (i + 1),
}));
const invoice = { kind: "invoice", id: "bbbb0000-0000-4000-8000-000000000001", number: "INV-1", status: "sent" };
const contract = { kind: "longstay", id: "bbbb0000-0000-4000-8000-000000000002", number: "LS-2", status: "active" };
const list = "/api/v2/finance/quotes";
const batch = "/api/v2/erp/conversions?kind=quote&id=" + rows[2].id + "&id=" + rows[3].id;
const tags = (node: FakeNode, tag: string): FakeElement[] => node.childNodes.flatMap(child =>
  child instanceof FakeElement ? [...(child.tagName === tag ? [child] : []), ...tags(child, tag)] : []);
const button = (node: FakeNode, text: string) => tags(node, "BUTTON").find(b => b.textContent === text)!;
const handlers = (el: FakeElement) =>
  (el as unknown as Record<string, { onKeyDown: (event: unknown) => void; onClose: (event: unknown) => void }>)
    [Object.keys(el).find(key => key.startsWith("__reactProps$"))!];
let cleanup: () => void;
afterEach(async () => {
  await act(async () => cleanup());
  vi.unstubAllGlobals();
});

async function mount(locale: string, grants = ["finance:access", "finance:create", "longstay:access", "longstay:create"], items = rows) {
  const doc = new FakeDocument();
  const win = Object.assign(new EventTarget(), { document: doc, HTMLIFrameElement: class {}, setTimeout, clearTimeout,
    location: { search: "" }, localStorage: { getItem: (key: string) => key === "obserp:locale" ? locale : null } });
  doc.defaultView = win;
  const calls: string[] = [];
  const fetch = async (url: string, init?: RequestInit) => {
    calls.push((init?.method ?? "GET") + " " + url);
    if (url === list) return Response.json({ items });
    if (url === batch) return Response.json({ items: [
      { kind: "quote", id: rows[2].id, status: "accepted", invoice: "absent", longstay: "absent" },
      { kind: "quote", id: rows[3].id, status: "converted", invoice: "remaining", related_invoices: [invoice], longstay: contract },
    ] });
    throw new Error("Unexpected request");
  };
  for (const [key, value] of Object.entries({ window: win, document: doc, fetch, IS_REACT_ACT_ENVIRONMENT: true,
    HTMLElement: FakeElement, Element: FakeElement, ShadowRoot: class {} })) vi.stubGlobal(key, value);
  const { createRoot } = await import("react-dom/client");
  const node = doc.body.appendChild(doc.createElement("div"));
  const root = createRoot(node as unknown as Element);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  cleanup = () => { root.unmount(); client.clear(); };
  const session = { authenticated: true, role: "member", hospital: true, org_id: "org", user_id: "reader", permissions: ["quotes:access", ...grants] };
  await act(async () => root.render(<QueryClientProvider client={client}>
    <AuthContext.Provider value={{ ready: true, status: "authenticated", session, landing: false, clearLanding: vi.fn(), signOut: vi.fn() }}>
      <I18nProvider><QuotesPage /></I18nProvider>
    </AuthContext.Provider>
  </QueryClientProvider>));
  await settle();
  return { node, calls, records: tags(node, "TR").slice(1) };
}

function expectTitle(dialog: FakeElement, title: string) {
  const heading = tags(dialog, "H2")[0];
  expect(heading?.textContent).toBe(title);
  expect(heading.getAttribute("id")).toBeTruthy();
  expect(dialog.getAttribute("aria-labelledby")).toBe(heading.getAttribute("id"));
}

for (const locale of ["th", "en"]) {
  const th = locale === "th";
  const title = th ? "รายละเอียดใบเสนอราคา" : "Quote details";
  const review = th ? "ตรวจรายการที่เลือก" : "Review selected";
  const conditions = th ? /สิทธิ์.*สถานะ.*เอกสาร/ : /permissions.*status.*documents/i;

  it(`84: keeps numbers intact, reserves desktop space and retains the narrow table fallback (${locale})`, async () => {
    const { node, records } = await mount(locale);
    expect.soft(records.map(tr => tags(tr, "TD")[0].textContent)).toEqual(rows.map(row => row.quote_no));
    const table = tags(node, "TABLE")[0];
    expect(table.getAttribute("class")).toContain("cl-table-stack");
    expect((table.parentNode as FakeElement).getAttribute("class")).toContain("overflow-x-auto");
    expect(tags(node, "SECTION")[0].getAttribute("class")).toContain("[overflow-wrap:anywhere]");
    expect(tags(node, "DIV").some(el => el.contains(table) &&
      el.getAttribute("class")?.includes("md:[&_td:nth-child(1_of_[data-label])]:min-w-[18ch]"))).toBe(true);
  });

  it(`84: explains acceptance and other statuses without offering actions or reading those rows (${locale})`, async () => {
    const { records, calls } = await mount(locale);
    for (const i of [0, 1, 4, 5, 6]) {
      const cell = tags(records[i], "TD")[1];
      expect.soft(cell.textContent).toMatch(i < 2 ? (th ? /ลูกค้า.*ตอบรับ/ : /customer.*accept/i)
        : (th ? /สถานะนี้/ : /unavailable.*status/i));
      expect([...tags(cell, "A"), ...tags(cell, "BUTTON")]).toHaveLength(0);
    }
    expect(calls).toEqual(["GET " + list, "GET " + batch]);
  });

  it(`84: explains permissions and document state alongside both actions, remaining items and links (${locale})`, async () => {
    const { records, calls } = await mount(locale);
    const [accepted, converted] = records.slice(2, 4);
    expect(tags(accepted, "BUTTON").map(b => b.textContent)).toEqual(th
      ? ["สร้างใบแจ้งหนี้", "สร้างสัญญาดูแลระยะยาว"] : ["Create invoice", "Create long-stay contract"]);
    expect(tags(converted, "BUTTON").map(b => b.textContent)).toEqual([th ? "สร้างใบแจ้งหนี้ส่วนที่เหลือ" : "Invoice remaining items"]);
    expect(tags(converted, "A").map(a => a.getAttribute("href"))).toEqual([
      "/finance?sale=" + invoice.id, "/hospital?tab=longstay&sale=" + contract.id,
    ]);
    for (const tr of [accepted, converted]) expect.soft(tags(tr, "TD")[1].textContent).toMatch(conditions);
    expect(calls).toEqual(["GET " + list, "GET " + batch]);
  });

  it(`84: names ordinary details, handles Enter and close separately from two-row review (${locale})`, async () => {
    const { node, records, calls } = await mount(locale);
    const tr = records[2];
    const preventDefault = vi.fn();
    await act(async () => handlers(tr).onKeyDown({ key: "Enter", target: tr, currentTarget: tr, preventDefault }));
    expect(preventDefault).toHaveBeenCalledOnce();
    const detail = byTestId(node, "record-view")!;
    expectTitle(detail, title);
    expect(detail.textContent).toContain(longNumber);
    expect(detail.textContent).toContain("฿1,234.56");
    expect(tags(detail, "BUTTON")[0].getAttribute("aria-label")).toBe(th ? "ปิด" : "Close");
    expect(tags(detail, "FORM")[0].getAttribute("method")).toBe("dialog");
    await act(async () => handlers(detail).onClose({ currentTarget: { open: false } }));
    expect(tags(node, "DIALOG")).toHaveLength(0);
    await fire(button(node, th ? "เลือกแถว" : "Select rows"), "onClick");
    for (const i of [2, 3]) {
      const checkbox = tags(records[i], "INPUT")[0];
      expect(checkbox.getAttribute("aria-label")).toContain(rows[i].quote_no);
      await fire(checkbox, "onChange", { currentTarget: { checked: true } });
    }
    await fire(button(node, review), "onClick");
    const dialog = tags(node, "DIALOG")[0];
    expectTitle(dialog, review);
    expect(dialog.textContent).toContain(longNumber);
    await fire(button(dialog, th ? "ถัดไป" : "Next"), "onClick");
    expect(dialog.textContent).toContain("QT-4");
    expect(tags(dialog, "A")).toHaveLength(2);
    await fire(button(dialog, th ? "ก่อนหน้า" : "Previous"), "onClick");
    expect(dialog.textContent).toContain(longNumber);
    expect(calls).toEqual(["GET " + list, "GET " + batch]);
  });

  it(`84: read-only guidance reveals no hidden target or create button (${locale})`, async () => {
    const { node, records, calls } = await mount(locale, ["finance:access"]);
    for (const tr of records.slice(0, 2)) {
      const hint = tags(tr, "TD")[1].textContent;
      expect.soft(hint).toBe(th
        ? "ลูกค้าต้องตอบรับใบเสนอราคา และคุณต้องมีสิทธิ์สร้างเอกสารนั้น"
        : "The customer must accept the quote and you must have permission to create that document.");
      expect(hint).not.toMatch(/invoice|contract|ใบแจ้งหนี้|สัญญา/i);
      expect([...tags(tr, "BUTTON"), ...tags(tr, "A"), ...tags(tr, "INPUT")]).toHaveLength(0);
    }
    expect(tags(records[2], "BUTTON")).toHaveLength(0);
    expect(tags(records[3], "A").map(a => a.getAttribute("href"))).toEqual(["/finance?sale=" + invoice.id]);
    expect(node.textContent).not.toMatch(/LS-2|long-stay|ระยะยาว/i);
    expect(tags(records[2], "TD")[1].textContent).toMatch(conditions);
    expect(calls).toEqual(["GET " + list, "GET " + batch]);
  });

  it(`84: preserves draft numbers and masks embedded UUIDs in rows, details and selection (${locale})`, async () => {
    const uuid = "cccc0000-0000-4000-8000-000000000003";
    const items = ["DRAFT-QUO-0001", "DRAFT-QUO-" + uuid, "QUO-" + uuid].map((quote_no, i) =>
      ({ ...rows[0], id: rows[i].id, quote_no }));
    const { node, records, calls } = await mount(locale, ["finance:access"], items);
    const numbers = ["DRAFT-QUO-0001", th ? "ฉบับร่าง" : "Draft", "—"];
    for (const [i, tr] of records.entries()) {
      expect(tags(tr, "TD")[0].textContent).toBe(numbers[i]);
      await fire(tr, "onClick", { target: { closest: () => null } });
      const detail = byTestId(node, "record-view")!;
      expect(tags(detail, "DD")[0].textContent).toBe(numbers[i]);
      expect(detail.textContent).not.toContain(uuid);
      await act(async () => handlers(detail).onClose({ currentTarget: { open: false } }));
    }
    await fire(button(node, th ? "เลือกแถว" : "Select rows"), "onClick");
    expect(records.map(tr => tags(tr, "INPUT")[0].getAttribute("aria-label"))).toEqual(
      numbers.map((number, i) => `${th ? "เลือกแถว" : "Select row"} ${i + 1} ${number}`));
    expect(calls).toEqual(["GET " + list]);
  });

  it(`84: no target access hides the column and makes no conversion request even on row click (${locale})`, async () => {
    const { node, records, calls } = await mount(locale, []);
    expect(tags(node, "TH")).toHaveLength(4);
    await fire(records[3], "onClick", { target: { closest: () => null } });
    const detail = byTestId(node, "record-view")!;
    expect(tags(detail, "DD")).toHaveLength(4);
    const close = tags(detail, "BUTTON")[0];
    const fields = { querySelector: vi.fn().mockReturnValueOnce(null).mockReturnValueOnce({}) };
    Object.assign(detail, { querySelector: () => fields });
    const preventDefault = vi.fn();
    handlers(close).onKeyDown({ key: "Tab", shiftKey: true, preventDefault });
    expect(preventDefault).toHaveBeenCalledOnce();
    handlers(close).onKeyDown({ key: "Tab", preventDefault });
    handlers(close).onKeyDown({ key: "Escape", preventDefault });
    expect(preventDefault).toHaveBeenCalledOnce();
    expect(node.textContent).not.toMatch(/สร้างเอกสาร|Convert\b|INV-1|LS-2/i);
    expect(calls).toEqual(["GET " + list]);
  });
}

it.each(["th", "en"])("filters loaded quotes by number and client without requesting new data (%s)", async locale => {
  const hidden = "cccc0000-0000-4000-8000-000000000003";
  const { node, calls } = await mount(locale, [], [...rows.slice(0, -1), { ...rows.at(-1)!, quote_no: "DRAFT-" + hidden }]);
  const search = tags(node, "INPUT").find(input => "type" in input && input.type === "search");
  expect(search).toBeTruthy();
  const filter = (value: string) => fire(search!, "onChange", { currentTarget: { value } });
  await fire(button(node, locale === "th" ? "เลือกแถว" : "Select rows"), "onClick");
  await filter(" quo-๒๐๒๖ ");
  expect(tags(node, "TR").slice(1).map(row => row.textContent)).toEqual([expect.stringContaining(rows[0].quote_no)]);
  expect(tags(node, "TR")[1].textContent).toContain("Sample 0");
  expect(tags(node, "TR")[1].textContent).not.toContain("Convert");
  expect(button(node, locale === "th" ? "เลือกแถว" : "Select rows")).toBeTruthy();
  await filter("sample 4");
  expect(tags(node, "TR")[1].textContent).toContain("Sample 4");
  await filter(hidden);
  expect(byTestId(node, "empty-state")?.textContent).toMatch(/ไม่พบใบเสนอราคา|No matching quote/);
  await fire(button(node, locale === "th" ? "ล้างการค้นหา" : "Clear search"), "onClick");
  expect(tags(node, "TR")).toHaveLength(rows.length + 1);
  expect(calls).toEqual(["GET " + list]);
});
