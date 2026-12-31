import { onlineManager, QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { afterEach, expect, it, vi } from "vitest";
import { AuthContext, type SessionInfo } from "../components/AuthGate";
import { I18nProvider } from "../lib/i18n";
import { FinancePage, QuotesPage } from "../routes/finance";
import { byTestId, FakeDocument, FakeElement, type FakeNode, fire, settle } from "./fakeDom";

vi.mock("@tanstack/react-router", async original => ({
  ...(await original<typeof import("@tanstack/react-router")>()),
  useRouter: () => null,
}));

const first = {
  id: "aaaa0000-0000-4000-8000-000000000001", doc_no: "INV-A", client_name: "Alpha", status: "draft",
  subtotal_baht: "180000.00", vat_baht: "0.00", wht_baht: "0.00", net_baht: "180000.00", outstanding_baht: "0.00",
};
const second = {
  id: "bbbb0000-0000-4000-8000-000000000002", doc_no: "INV-B", client_name: "Beta", status: "paid",
  subtotal_baht: "98765.43", vat_baht: "1.01", wht_baht: "0.02", net_baht: "98766.42", outstanding_baht: "0.00",
};
const reader = { authenticated: true, org_id: "org", user_id: "reader", session_id: "session", operating_site: "A",
  role: "member", permissions: ["finance:access", "quotes:access"] };
const elements = (node: FakeNode): FakeElement[] =>
  node.childNodes.flatMap(c => c instanceof FakeElement ? [c, ...elements(c)] : []);
const tags = (node: FakeNode, tag: string) => elements(node).filter(e => e.tagName === tag);
const props = (el: FakeElement) =>
  (el as unknown as Record<string, { value: string; onClick: () => void; onKeyDown: (e: unknown) => void; onCancel: (e: unknown) => void }>)
    [Object.keys(el).find(k => k.startsWith("__reactProps$"))!];
const json = (data: unknown, status = 200) => new Response(JSON.stringify(data), { status });
const list = (items: unknown[], org_id = "org") => ({ items, org_id, total: items.length, has_more: false });
const queryKey = ["finance", "invoices"];
let cleanup: () => void;
afterEach(async () => {
  await act(async () => cleanup());
  onlineManager.setOnline(true);
  vi.unstubAllGlobals();
});

async function mount(locale = "en", initial: SessionInfo = reader, quote = false, initialItems: unknown[] = [first, second],
  mobile = false, invoices = async () => json(list(initialItems))) {
  const doc = new FakeDocument();
  const portal = doc.body.appendChild(doc.createElement("div"));
  Object.assign(doc, { getElementById: (id: string) => id === "cl-portal-root" ? portal : null });
  const win = Object.assign(new EventTarget(), { document: doc, HTMLIFrameElement: class {}, setTimeout, clearTimeout,
    location: { search: "" }, innerWidth: 390, localStorage: { getItem: (key: string) => key === "obserp:locale" ? locale : null } });
  if (mobile) Object.assign(win, { obserpNativeAndroid: {} });
  doc.defaultView = win;
  const reads: string[] = [], writes: string[] = [];
  const server = { invoices, ledger: async () => json(list([])) };
  const fetch = async (url: string, init?: RequestInit) => {
    if ((init?.method ?? "GET") !== "GET") writes.push(url);
    reads.push(url);
    if (url.startsWith("/api/v2/finance/ledger?")) return server.ledger();
    if (url === "/api/v2/finance/invoices") return server.invoices();
    if (url.endsWith("/quotes")) return json(list([{ id: first.id, quote_no: "QT-A", status: "draft" }]));
    if (url.startsWith("/api/v2/erp/conversions?")) {
      const id = new URL(url, "https://example.invalid").searchParams.get("id");
      return json({ kind: "invoice", id, status: "draft",
        source: { kind: "quote", id: "source", status: "converted", number: id === second.id ? "QT-B" : "QT-A" } });
    }
    return json(list([]));
  };
  for (const [key, value] of Object.entries({ window: win, document: doc, fetch, IS_REACT_ACT_ENVIRONMENT: true,
    HTMLElement: FakeElement, Element: FakeElement, ShadowRoot: class {} })) vi.stubGlobal(key, value);
  const { createRoot } = await import("react-dom/client");
  const node = doc.body.appendChild(doc.createElement("div"));
  const root = createRoot(node as unknown as Element);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  cleanup = () => { root.unmount(); client.clear(); };
  const render = async (session: SessionInfo = reader, ready = true) => {
    await act(async () => root.render(<QueryClientProvider client={client}>
      <AuthContext.Provider value={{ ready, status: "authenticated", session, landing: false, clearLanding: vi.fn(), signOut: vi.fn() }}>
        <I18nProvider>{quote ? <QuotesPage /> : <FinancePage />}</I18nProvider>
      </AuthContext.Provider>
    </QueryClientProvider>));
    await settle();
  };
  await render(initial);
  const replace = async (items: unknown[], org?: string) => {
    await act(async () => { client.setQueriesData({ queryKey }, list(items, org)); });
    await settle();
  };
  const row = (invoice: typeof first) => tags(node, "TR").find(tr => tr.textContent.includes(invoice.doc_no))!;
  const buttons = () => tags(node, "BUTTON").filter(b => b.getAttribute("aria-haspopup") === "dialog");
  const dialog = () => byTestId(portal, "pdf-preview-modal");
  const open = async (invoice: typeof first) => {
    const button = tags(row(invoice), "BUTTON")[0];
    expect(button).toBeTruthy();
    button.focus();
    await fire(button, "onClick");
    await settle();
    return button;
  };
  const refresh = async () => {
    await act(async () => { await client.invalidateQueries({ queryKey }); });
    await settle();
  };
  const deferRefresh = async () => {
    let release!: (response: Response) => void;
    server.invoices = () => new Promise(resolve => { release = resolve; });
    const pending = client.invalidateQueries({ queryKey });
    await settle();
    return async (response: Response) => {
      await act(async () => { release(response); await pending; });
      await settle();
    };
  };
  return { node, doc, dialog, row, open, buttons, replace, render, client, server, reads, writes, refresh, deferRefresh };
}

for (const locale of ["th", "en"]) {
  const th = locale === "th";
  const summary = th ? "สรุปใบแจ้งหนี้" : "Invoice summary";
  it(`59: opens the chosen invoice, exact figures and link in a portal, Enter and focus return (${locale})`, async () => {
    const { node, doc, dialog, row, open, buttons, replace, reads, writes } = await mount(locale);
    expect(node.textContent).not.toMatch(/PDF|PostgreSQL|automatically|calculated for you|อัตโนมัติ/i);
    expect(tags(node, "FORM")).toHaveLength(0);
    expect(buttons()).toHaveLength(2);
    expect(buttons()[1].textContent).toContain(summary);
    expect(buttons()[1].getAttribute("aria-label")).toContain("INV-B");
    const trigger = await open(second);
    // First mount loads a split chunk and the linked sale. Wait for the actual
    // portal content instead of relying on the scheduler finishing in one tick.
    await vi.waitFor(async () => {
      await settle();
      const current = dialog();
      expect(current && tags(current, "A").length).toBeGreaterThan(0);
    }, { timeout: 2500 });
    const modal = dialog()!;
    expect(modal.getAttribute("aria-label")).toContain(summary);
    expect(modal.textContent).toContain("INV-B");
    expect(modal.textContent).toContain("Beta");
    expect(modal.textContent).toMatch(th ? /ชำระแล้ว/ : /paid/i);
    expect(modal.textContent).not.toMatch(/INV-A|Alpha|PDF|PostgreSQL|Server Satang|Financial Reports|รายงานการเงิน|%/i);
    expect(modal.textContent).toMatch(th ? /อัตรา.*ยกเว้น/ : /rate.*exempt/i);
    expect(modal.textContent).not.toContain(second.id);
    expect(tags(modal, "TD").map(td => td.textContent)).toEqual(["฿98765.43", "฿1.01", "฿0.02", "฿98766.42"]);
    expect(tags(modal, "A")[0].textContent).toContain("QT-B");
    expect(tags(modal, "A")[0].getAttribute("href")).toBe("/quotes?sale=source");
    expect(reads.filter(url => url.includes("conversions"))).toEqual(["/api/v2/erp/conversions?kind=invoice&id=" + second.id]);
    expect(doc.activeElement).toBe(tags(modal, "BUTTON")[0]);
    await replace([{ ...second, vat_baht: "1.02" }, first]);
    expect(dialog()!.textContent).toContain("INV-B");
    expect(dialog()!.textContent).toContain("฿1.02");
    expect(dialog()!.textContent).not.toContain("฿1.01");
    await fire(tags(modal, "BUTTON")[0], "onClick");
    expect(dialog()).toBeNull();
    expect(doc.activeElement).toBe(trigger);

    const tr = row(first);
    tr.focus();
    const preventDefault = vi.fn();
    await act(async () => props(tr).onKeyDown({ key: "Enter", target: tr, currentTarget: tr, preventDefault }));
    await settle();
    expect(preventDefault).toHaveBeenCalled();
    expect(dialog()!.textContent).toContain("QT-A");
    expect(tags(dialog()!, "TD").map(td => td.textContent)).toEqual(["฿180000.00", "฿0.00", "฿0.00", "฿180000.00"]);
    await act(async () => props(dialog()!).onCancel({ preventDefault }));
    expect(dialog()).toBeNull();
    expect(doc.activeElement).toBe(tr);
    expect(writes).toEqual([]);
  });

  it(`59: shows the discounted pre-VAT amount in both invoice views (${locale})`, async () => {
    // Inclusive prices across taxable, zero-rated and exempt lines.
    const mixed = { ...first, subtotal_baht: "217.50", total_baht: "217.50", vat_baht: "14.00", net_baht: "217.50" };
    const { row, open, dialog, replace } = await mount(locale, reader, false, [mixed]);
    await open(first);
    await vi.waitFor(() => expect(dialog()).toBeTruthy());
    const check = (amounts: string[]) => {
      expect(tags(row(first), "TD").slice(2, 6).map(td => td.textContent)).toEqual(amounts);
      expect(tags(dialog()!, "TD").map(td => td.textContent)).toEqual(amounts);
    };
    check(["฿203.50", "฿14.00", "฿0.00", "฿217.50"]);
    // VAT-exclusive prices, 10.00 discount and 3.00 withheld.
    await replace([{ ...first, subtotal_baht: "110.00", total_baht: "107.00", vat_baht: "7.00", wht_baht: "3.00", net_baht: "104.00" }]);
    check(["฿100.00", "฿7.00", "฿3.00", "฿104.00"]);
    await replace([{ ...mixed, total_baht: "90071992547409.91", vat_baht: "0.01" }]);
    expect(tags(row(first), "TD")[2].textContent).toBe("฿90,071,992,547,409.90");
    expect(tags(dialog()!, "TD")[0].textContent).toBe("฿90071992547409.90");
    for (const invalid of [{ total_baht: null }, { total_baht: "90071992547409.92" }, { vat_baht: undefined },
      { vat_baht: "14.001" }, { vat_baht: "-0.01" }, { vat_baht: "217.51" }]) {
      await replace([{ ...mixed, ...invalid }]);
      expect(tags(row(first), "TD")[2].textContent).toBe("—");
      expect(tags(dialog()!, "TD")[0].textContent).toBe("—");
    }
  });

  for (const quote of [false, true]) it(`59/84: persistent associated ${quote ? "quote" : "invoice"} labels after typing (${locale})`, async () => {
    const { node, writes } = await mount(locale, { ...reader, role: "owner" }, quote);
    const form = tags(node, "FORM")[0];
    const fields = tags(form, "INPUT");
    expect(fields).toHaveLength(3);
    for (const [i, value] of ["N1", "Example", "10.50"].entries()) {
      await fire(fields[i], "onChange", { target: { value } });
      expect(props(fields[i]).value).toBe(value);
    }
    const labels = fields.map(field => {
      const label = tags(form, "LABEL").find(el => el.getAttribute("for") === field.getAttribute("id"));
      expect(label).toBeTruthy();
      expect(label!.hasAttribute("hidden")).toBe(false);
      expect(label!.getAttribute("class")).not.toMatch(/sr-only|hidden/);
      return label!.textContent;
    });
    expect(labels[0]).toMatch(quote ? (th ? /เลขที่.*ไม่บังคับ/ : /quote.*optional/i) : (th ? /เลขที่ใบแจ้งหนี้/ : /invoice number/i));
    expect(labels[1]).toMatch(th ? /ชื่อลูกค้า/ : /client name/i);
    expect(labels[2]).toMatch(th ? /ยอดก่อนภาษี.*บาท/ : /subtotal.*baht/i);
    expect(fields[0].getAttribute("aria-required")).toBe(String(!quote));
    expect(writes).toEqual([]);
  });
}

it("59: unavailable amounts stay unknown, never inferred from satang, net or a default", async () => {
  const { row, open, dialog, replace, writes } = await mount();
  await replace([{ ...first, subtotal_baht: null, vat_baht: "invalid", wht_baht: undefined, net_baht: 0,
    outstanding_baht: undefined, vat_satang: 100 }]);
  expect(tags(row(first), "TD").slice(2).map(td => td.textContent)).toEqual(["—", "—", "—", "—", "—"]);
  await open(first);
  expect(tags(dialog()!, "TD").map(td => td.textContent)).toEqual(["—", "—", "—", "—"]);
  await replace([{ ...first, subtotal_baht: "90071992547409.91", vat_baht: "1.009", wht_baht: " ", outstanding_baht: undefined }]);
  expect(tags(dialog()!, "TD").map(td => td.textContent)).toEqual(["฿90071992547409.91", "—", "—", "฿180000.00"]);
  expect(tags(row(first), "TD").at(-1)!.textContent).toBe("—");
  expect(writes).toEqual([]);
});

it("59: withdrawal, duplicates and unusable identities never open or revive a summary", async () => {
  const { node, open, buttons, dialog, replace, reads, writes } = await mount("en", reader, false, []);
  expect(!!byTestId(node, "open-pdf-preview")).toBe(false);
  expect(buttons()).toHaveLength(0);
  await replace([first, second]);
  await open(second);
  await replace([first]);
  expect(dialog()).toBeNull();
  await replace([second, first]);
  expect(dialog()).toBeNull();
  await open(second);
  await replace([second, { ...first, id: second.id.toUpperCase() }]);
  expect(dialog()).toBeNull();
  expect(buttons()).toHaveLength(0);
  await replace([null, ...[null, undefined, {}, 1, " ", "bad id", "not-a-uuid", " " + first.id].map(id => ({ ...first, id })), second]);
  expect(buttons().length).toBe(1);
  expect(buttons()[0].getAttribute("aria-label")).toContain("INV-B");
  await replace([{ ...second, doc_no: "DRAFT-" + second.id }]);
  await fire(buttons()[0], "onClick");
  expect(node.textContent + dialog()!.textContent).not.toContain(second.id);
  expect(reads.filter(url => url.includes("conversions")).every(url => url.endsWith(second.id))).toBe(true);
  expect(writes).toEqual([]);
});

it.each([401, 403])("59: keep a pending summary until denial (%i), then reject stale cache and mismatched scope", async status => {
  const { server, open, dialog, buttons, replace, writes, node, deferRefresh, refresh } = await mount();
  await open(first);
  const finish = await deferRefresh();
  expect(dialog()?.textContent).toContain("Alpha");
  expect(buttons()).toHaveLength(2);
  await finish(json({}, status));
  expect(dialog()).toBeNull();
  expect(buttons()).toHaveLength(0);
  expect(node.textContent).not.toContain("Alpha");
  expect(node.textContent).toMatch(status === 403 ? /cannot view/ : /Failed to load/);
  server.invoices = async () => { throw new TypeError("offline"); };
  await refresh();
  expect(node.textContent).not.toContain("Alpha");
  expect(buttons()).toHaveLength(0);
  await replace([first], "other");
  expect(buttons()).toHaveLength(0);
  await replace([{ ...first, org_id: "other" }]);
  expect(buttons()).toHaveLength(0);
  await replace([{ ...first, operating_site_code: "B" }]); // No site grant in this session.
  expect(buttons().length).toBe(0);
  await replace([first]);
  expect(dialog()).toBeNull();
  expect(writes).toEqual([]);
});

for (const locale of ["th", "en"]) {
  const th = locale === "th";
  it(`59: deferred success retains rows, focus and selection by ID, then withdraws it (${locale})`, async () => {
    const { doc, node, open, row, dialog, deferRefresh, reads } = await mount(locale);
    const trigger = await open(second);
    const modal = dialog()!;
    const close = tags(modal, "BUTTON")[0];
    const finish = await deferRefresh();
    expect(!!row(first) && !!row(second)).toBe(true);
    expect(dialog() === modal && doc.activeElement === close).toBe(true);
    expect(node.textContent).toMatch(th ? /กำลังอัปเดตใบแจ้งหนี้/ : /Refreshing invoices/);
    await finish(json(list([{ ...second, net_baht: "123.45" }, first])));
    expect(dialog() === modal && doc.activeElement === close).toBe(true);
    expect(modal.textContent).toContain("฿123.45");
    expect(reads.filter(url => url.includes("conversions"))).toHaveLength(1);
    await fire(close, "onClick");
    expect(doc.activeElement === trigger && node.contains(trigger)).toBe(true);
    await open(second);
    const withdraw = await deferRefresh();
    await withdraw(json(list([first])));
    expect(dialog()).toBeNull();
    expect(!!row(second)).toBe(false);
  });

  it(`59: offline errors retain the last list and focused summary with a warning (${locale})`, async () => {
    const { doc, node, server, refresh, row, open, dialog, reads } = await mount(locale);
    await open(first);
    const close = doc.activeElement;
    const warning = th ? /ยังยืนยัน.*ล่าสุดไม่ได้/ : /could not confirm.*latest/i;
    for (const fail of [async () => { throw new TypeError("offline"); }, async () => json({}, 503)]) {
      server.invoices = fail;
      await refresh();
      expect(!!row(first)).toBe(true);
      expect(node.textContent).toMatch(warning);
      expect(dialog()?.textContent).toMatch(warning);
      expect(dialog()?.textContent).toContain("฿180000.00");
      expect(doc.activeElement === close).toBe(true);
      expect(tags(dialog()!, "A")).toHaveLength(0);
      expect(reads.filter(url => url.includes("conversions"))).toHaveLength(1);
    }
    server.invoices = async () => json(list([first]));
    await refresh();
    expect(node.textContent).not.toMatch(warning);
    expect(dialog()?.textContent).toContain("Alpha");
    expect(dialog()?.textContent).toContain("QT-A");
  });

  it(`59: mobile distinguishes initial load, empty and invalid responses (${locale})`, async () => {
    let release!: (response: Response) => void;
    const { node, server, refresh } = await mount(locale, reader, false, [], true, () => new Promise(resolve => { release = resolve; }));
    const count = () => byTestId(node, "invoice-count-all")?.textContent;
    expect(count()).toBeUndefined();
    expect(node.textContent).toMatch(th ? /กำลังโหลดใบแจ้งหนี้/ : /Loading invoices/);
    await act(async () => release(json(list([]))));
    await settle();
    expect(count()).toBe("0");
    expect(node.textContent).toMatch(th ? /ไม่พบใบแจ้งหนี้/ : /No invoices/);
    for (const invalid of [{ items: null, org_id: "org" }, list([first], "elsewhere"), list([{ ...first, org_id: "elsewhere" }])]) {
      server.invoices = async () => json(invalid);
      await refresh();
      expect(count()).toBeUndefined();
      expect(node.textContent).toMatch(th ? /โหลดข้อมูลไม่สำเร็จ/ : /Failed to load/);
    }
  });
}

it("59: unfiltered GET keeps A and B grants plus shared rows, excludes other sites and organizations", async () => {
  const shared = { ...first, id: "inv3", doc_no: "SHARED", operating_site_code: null, branch_code: "HQ" };
  const items = [{ ...first, operating_site_code: "A" }, { ...second, operating_site_code: "B" }, shared,
    { ...first, id: "inv4", doc_no: "FORBIDDEN", operating_site_code: "C" },
    { ...first, id: "inv5", doc_no: "OTHER", org_id: "other" }];
  const { node, row, buttons, render, dialog, open, reads } = await mount("en", { ...reader, allowed_sites: ["A", "B"] }, false, items);
  expect(!!row(second)).toBe(true);
  expect(tags(row(second), "TD")[5].textContent).toBe("฿98,766.42");
  expect(buttons()).toHaveLength(3);
  expect(node.textContent).not.toMatch(/FORBIDDEN|OTHER/);
  await open(second);
  expect(dialog()?.textContent).toContain("QT-B");
  await render({ ...reader, allowed_sites: ["A"] });
  expect(dialog()).toBeNull();
  expect(!!row(first) && !row(second)).toBe(true);
  for (const allowed_sites of [[], undefined]) {
    await render({ ...reader, operating_site: null, allowed_sites });
    expect(buttons()).toHaveLength(1);
    expect(node.textContent).toContain("SHARED");
  }
  expect(reads.filter(url => url.includes("/invoices")).every(url => url === "/api/v2/finance/invoices")).toBe(true);
});

const multiSite = { ...reader, allowed_sites: ["A", "B"] };
const mixed = [{ ...first, operating_site_code: "A" }, { ...second, operating_site_code: "B" },
  { ...first, id: first.id.toUpperCase(), doc_no: "COPY" }, { ...first, id: {}, doc_no: "UNKNOWN" },
  { ...first, id: null, doc_no: "UNKNOWN" }, { ...first, id: "bad", doc_no: "INVALID" }];

it("59: desktop retains the same six mobile rows and only the unique invoice is actionable", async () => {
  const { node, row, buttons, replace, reads } = await mount("en", multiSite, false, mixed);
  const rows = () => tags(node, "TR").filter(el => tags(el, "TD").length > 0);
  expect(rows()).toHaveLength(6);
  expect(buttons()).toHaveLength(1);
  expect(tags(row(second), "BUTTON")[0] === buttons()[0]).toBe(true);
  const duplicate = rows()[2];
  await replace([...mixed].reverse());
  expect(rows()[3] === duplicate).toBe(true);
  expect(reads.some(url => url.includes("conversions"))).toBe(false);
});

it("59: mobile counts all authorized rows, disables ambiguous identities and survives refresh and pause", async () => {
  const { node, doc, reads, dialog, deferRefresh, refresh, server, replace } =
    await mount("en", multiSite, false, mixed, true);
  const count = () => byTestId(node, "invoice-count-all")?.textContent;
  const rows = () => tags(node, "BUTTON").filter(el => el.getAttribute("data-testid") === "invoice-row");
  expect(count()).toBe("6");
  expect(rows().map(el => el.hasAttribute("disabled"))).toEqual([true, false, true, true, true, true]);
  expect(reads.some(url => url.includes("conversions"))).toBe(false);
  const trigger = rows()[1];
  const duplicate = rows()[2];
  trigger.focus();
  await fire(trigger, "onClick");
  const close = doc.activeElement;
  const finish = await deferRefresh();
  expect(count()).toBe("6");
  await finish(json(list([...mixed].reverse())));
  expect(trigger === rows()[4]).toBe(true);
  expect(duplicate === rows()[3]).toBe(true);
  onlineManager.setOnline(false);
  await refresh();
  expect(count()).toBe("6");
  expect(node.textContent).toMatch(/paused/i);
  expect(dialog()?.textContent).toContain("Beta");
  expect(doc.activeElement === close).toBe(true);
  server.invoices = async () => { throw new TypeError("offline"); };
  await act(async () => onlineManager.setOnline(true));
  await settle();
  expect(count()).toBe("6");
  expect(node.textContent).toMatch(/could not confirm/i);
  await replace([second, second]);
  expect(count()).toBe("2");
  expect(dialog()).toBeNull();
  expect(rows().every(el => el.hasAttribute("disabled"))).toBe(true);
  expect(reads.filter(url => url.includes("conversions"))).toEqual(["/api/v2/erp/conversions?kind=invoice&id=" + second.id]);
});

it("59: a superseded opener, role or organization and a late response cannot revive a selection", async () => {
  const { node, buttons, replace, open, dialog, render, deferRefresh, server, reads } = await mount();
  const stale = props(buttons()[0]).onClick;
  await replace([second]);
  await replace([first]);
  await act(async () => stale());
  expect(!!dialog()).toBe(false);
  expect(reads.some(url => url.includes("conversions"))).toBe(false);
  await open(first);
  const finish = await deferRefresh();
  server.invoices = async () => json(list([second]));
  await render({ ...reader, roles: ["accountant"] });
  await finish(json(list([first])));
  expect(dialog()).toBeNull();
  expect(node.textContent).not.toContain("Alpha");
  expect(node.textContent).toContain("Beta");
  await open(second);
  await render({ ...reader, roles: ["accountant"], effective_tabs: ["quotes"] });
  expect(dialog()).toBeNull();
  expect(node.textContent).not.toContain("Beta");
  await render({ ...reader, org_id: "new" });
  expect(node.textContent).not.toMatch(/Alpha|Beta/);
});

it("59: a malformed reply or scope conflict withdraws an open summary, including after a later network failure", async () => {
  const { server, node, open, dialog, refresh, replace } = await mount();
  for (const response of [json({}, 409), new Response("{"), json({ org_id: "org", items: {} })]) {
    await replace([first]);
    await open(first);
    server.invoices = async () => response;
    await refresh();
    expect(dialog()).toBeNull();
    expect(node.textContent).not.toContain("Alpha");
    server.invoices = async () => { throw new TypeError("offline"); };
    await refresh();
    expect(node.textContent).not.toContain("Alpha");
  }
});

it("59: padding is inside the dialog, only genuine backdrop clicks dismiss it", async () => {
  const { open, dialog } = await mount();
  await open(first);
  const modal = dialog()!;
  Object.assign(modal, { getBoundingClientRect: () => ({ left: 40, right: 340, top: 50, bottom: 400 }) });
  const click = (clientX: number) => fire(modal, "onClick", { target: modal, currentTarget: modal, clientX, clientY: 55 });
  await click(43);
  expect(dialog() === modal).toBe(true);
  await click(39);
  expect(dialog()).toBeNull();
});

it("59: scope changes, unready and revoked access close the summary without leaking rows or source links", async () => {
  const { node, server, render, buttons, open, dialog, writes } = await mount();
  await open(first);
  server.invoices = async () => json(list([]));
  for (const session of [{ ...reader, operating_site: "B" }, { ...reader, user_id: "other" },
    { ...reader, session_id: "next" }, { ...reader, allowed_sites: ["B"] }, { ...reader, permissions: ["quotes:access"] }]) {
    await render(session);
    expect(dialog()).toBeNull();
    expect(buttons()).toHaveLength(0);
    expect(node.textContent).not.toContain("Alpha");
    await render();
    expect(dialog()).toBeNull();
    await open(first);
  }
  await render(reader, false);
  expect(dialog()).toBeNull();
  expect(buttons()).toHaveLength(0);
  server.invoices = async () => json(list([first]));
  await render({ ...reader, permissions: ["finance:access"] });
  await open(first);
  expect(tags(dialog()!, "A")).toHaveLength(0);
  expect(tags(node, "FORM")).toHaveLength(0);
  expect(writes).toEqual([]);
});

it("59: fixture invoice IDs retain row inspection without an invalid conversion read", async () => {
  const { row, reads, dialog, writes } = await mount("en", reader, false, [{ ...first, id: "inv1" }]);
  await fire(row(first), "onClick", { target: { closest: () => null } });
  expect(dialog()!.textContent).toContain("INV-A");
  expect(reads.some(url => url.includes("conversions"))).toBe(false);
  const modal = dialog()!;
  await fire(modal, "onClick", { target: modal, currentTarget: modal });
  expect(dialog()).toBeNull();
  expect(writes).toEqual([]);
});

it("only reports an empty ledger after a successful current read", async () => {
  const { node, server, client, writes } = await mount();
  const count = () => byTestId(node, "virtual-ledger-count");
  const refresh = async () => {
    await act(async () => { void client.invalidateQueries({ queryKey: ["finance", "ledger"] }); });
    await settle();
  };
  expect(count()?.textContent).toBe("0 rows");
  await act(async () => onlineManager.setOnline(false));
  await refresh();
  expect(node.textContent).toContain("Ledger loading paused");
  expect(count()).toBeFalsy();
  server.ledger = async () => json({}, 500);
  await act(async () => onlineManager.setOnline(true));
  await settle();
  expect(count()).toBeFalsy();
  server.ledger = async () => json(list([], "elsewhere"));
  await refresh();
  expect(count()).toBeFalsy();
  server.ledger = async () => json(list([]));
  await fire(tags(node, "BUTTON").find(b => b.textContent === "Retry")!, "onClick");
  await settle();
  expect(count()?.textContent).toBe("0 rows");
  expect(writes).toEqual([]);
});

it("discards the first receipt if it returns after another invoice has opened", async () => {
  const { doc, dialog, open } = await mount();
  const original = globalThis.fetch;
  const create = doc.createElement.bind(doc);
  doc.createElement = (tag:string) => Object.assign(create(tag), {
    open:false, showModal(){this.open=true}, close(){this.open=false},
  });
  let release!: (r:Response)=>void;
  const packet=(invoice:typeof first)=>json({
    number:invoice.doc_no,id:invoice.id,org_id:"org",kind:"receipt",status:"paid",issue_date:"2026-12-17",
    seller:{name:"Seller"},buyer:{name:invoice.client_name},prices_include_vat:false,
    lines:[{description:"Item",quantity:1,unit_price_satang:1234,amount_satang:1234,tax_rate_bps:0}],
    subtotal_satang:1234,discount_satang:0,vat_satang:0,total_satang:1234,wht_satang:0,net_satang:1234,
    vat_by_rate:[{rateBps:0,baseSatang:1234,vatSatang:0}],payment_id:"verified",payment_method:"cash",paid_satang:1234,paid_on:"2026-12-18",
  });
  vi.stubGlobal("fetch",(url:string,options?:RequestInit)=>{
    if(!url.endsWith("/print?kind=receipt"))return original(url,options);
    expect(options?.cache).toBe("no-store");
    if(url.includes(first.id))return new Promise<Response>(resolve=>{release=resolve});
    return Promise.resolve(packet(second));
  });
  const openReceipt=async (row:typeof first)=>{
    await open(row);
    await vi.waitFor(async()=>{await settle();expect(byTestId(dialog()!, "open-form-receipt")).toBeTruthy()});
    await fire(byTestId(dialog()!, "open-form-receipt")!,"onClick");
  };
  const preview=()=>tags(doc.body,"DIALOG").find(d=>d.getAttribute("class")==="doc-window")!;
  await openReceipt(first);
  expect(release).toBeTypeOf("function");
  await fire(tags(preview(),"BUTTON")[0],"onClick");
  await fire(tags(dialog()!,"BUTTON")[0],"onClick");
  await openReceipt(second);
  expect(preview().textContent).toContain("INV-B");
  await act(async()=>{ release(packet(first)); });
  await settle();
  expect(preview().textContent).toContain("INV-B");
  expect(preview().textContent).not.toContain("INV-A");
});
