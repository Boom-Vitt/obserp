import { focusManager, QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, type ReactNode } from "react";
import { afterEach, expect, it, vi } from "vitest";
import { AuthContext } from "../components/AuthGate";
import { AcceptedQuoteHandoff, ConversionActions, SaleDetail, SaleDocumentReads } from "../components/BusinessActions";
import { ToastProvider } from "../components/ToastProvider";
import { I18nProvider } from "../lib/i18n";
import { FakeDocument, FakeElement, type FakeNode, fire, settle } from "./fakeDom";
import { DealsPage } from "../routes/commercial";
import { QuotesPage } from "../routes/finance";

vi.mock("@tanstack/react-router", async original => ({
  ...(await original<typeof import("@tanstack/react-router")>()),
  useRouter: () => null,
}));

const id = "aaaa0000-0000-4000-8000-000000000001";
const other = "aaaa0000-0000-4000-8000-000000000002";
const row = { id, stage: "won", status: "accepted", client_name: "Synthetic", total_satang: 10000 };
const refs = {
  invoice: { kind: "invoice", id: "bbbb0000-0000-4000-8000-000000000001", number: "INV-13", status: "draft" },
  longstay: { kind: "longstay", id: "bbbb0000-0000-4000-8000-000000000002", number: "LS-14", status: "active" },
};
type Target = keyof typeof refs;
const targets = ["invoice", "longstay"] as const;
const json = (value: unknown, status = 200) => new Response(JSON.stringify(value), { status });
const elements = (node: FakeNode): FakeElement[] => node.childNodes.flatMap(c => c instanceof FakeElement ? [c, ...elements(c)] : []);
const controls = (node: FakeNode, tag = "BUTTON") => elements(node).filter(e => e.tagName === tag);
let cleanup: (() => void) | undefined;
let rerender: (node: ReactNode, user?: string, site?: string) => Promise<void>;
afterEach(async () => {
  await act(async () => cleanup?.());
  cleanup = undefined;
  focusManager.setFocused(undefined);
  await settle();
  vi.unstubAllGlobals();
});

async function mount(node: ReactNode, respond: (url: string, init?: RequestInit) => Promise<Response>, search = "", role = "owner") {
  await act(async () => cleanup?.());
  const doc = new FakeDocument();
  const win = Object.assign(new EventTarget(), { document: doc, HTMLIFrameElement: class {}, setTimeout, clearTimeout,
    location: { search }, innerWidth: 390, localStorage: { getItem: () => null, setItem: () => {} } });
  doc.defaultView = win;
  for (const [k, v] of Object.entries({ window: win, document: doc, fetch: respond, IS_REACT_ACT_ENVIRONMENT: true,
    HTMLElement: FakeElement, Element: FakeElement, ShadowRoot: class {} })) vi.stubGlobal(k, v);
  const { createRoot } = await import("react-dom/client");
  const container = doc.body.appendChild(doc.createElement("div"));
  const root = createRoot(container as unknown as Element);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  cleanup = () => { root.unmount(); client.clear(); };
  rerender = async (content, user = "reader", site = "S") => {
    await act(async () => root.render(<QueryClientProvider client={client}>
      <AuthContext.Provider value={{ ready: true, status: "authenticated", landing: false, clearLanding: vi.fn(), signOut: vi.fn(),
        session: { authenticated: true, role, roles: [role], hospital: true, permissions: role === "ar_claims_acct" ? ["finance:access", "finance:create"] : ["finance:access"], org_id: "org", user_id: user, operating_site: site } }}>
        <I18nProvider><ToastProvider>{content}</ToastProvider></I18nProvider>
      </AuthContext.Provider>
    </QueryClientProvider>));
    await settle();
  };
  await rerender(node);
  return container;
}

function server() {
  const saved = new Set<string>();
  const posts: string[] = [];
  const state = { offline: false, loseReply: false, unknown: false, wait: Promise.resolve(), reject: false };
  const respond = async (url: string, init?: RequestInit) => {
    if (init?.method === "POST") {
      const { source_type, source_id, target } = JSON.parse(String(init.body));
      const key = [source_type, source_id, target].join("/");
      posts.push(key);
      await state.wait;
      if (state.reject) { state.offline = true; return json({ error: "credit_hold" }, 422); }
      saved.add(key);
      if (state.loseReply) throw new Error("timeout");
      return json({ record_ref: refs[target as Target].id, target });
    }
    if (state.offline) throw new Error("offline");
    const params = new URL(url, "https://example.invalid").searchParams;
    const kind = params.get("kind");
    const items = params.getAll("id").map(sourceId => {
      const link = (target: Target) => saved.has([kind, sourceId, target].join("/")) ? refs[target] : "absent";
      return { kind, id: sourceId, status: kind === "deal" ? "won" : "accepted",
        invoice: state.unknown ? null : link("invoice"), longstay: link("longstay") };
    });
    return json(items.length === 1 ? items[0] : { items: items.reverse() });
  };
  return { saved, posts, state, respond };
}

for (const source of ["deal", "quote"] as const) {
  for (const first of targets) it(`rehydrates ${source} after ${first} first, in both fresh clients`, async () => {
    const { respond, posts } = server();
    const second = first === "invoice" ? "longstay" : "invoice";
    const view = () => mount(<ConversionActions source={source} row={row} />, respond);
    const initial = await view();
    await fire(controls(initial)[targets.indexOf(first)], "onClick");
    const reopened = await view();
    expect(controls(reopened, "A").map(el => el.textContent).join()).toContain(refs[first].number);
    expect(controls(reopened).length).toBe(1);
    await fire(controls(reopened)[0], "onClick");
    const complete = await view();
    expect(controls(complete).length).toBe(0);
    expect(controls(complete, "A").map(a => a.getAttribute("href"))).toEqual([
      "/finance?sale=" + refs.invoice.id, "/hospital?tab=longstay&sale=" + refs.longstay.id,
    ]);
    expect(posts).toEqual([first, second].map(t => [source, id, t].join("/")));
  });
}

it("shares pending across renderers, isolates identical ids and same-customer records, and reconciles a lost reply", async () => {
  const { state, respond, posts } = server();
  let release!: () => void;
  state.wait = new Promise<void>(r => { release = r; });
  state.loseReply = true;
  const node = await mount(<><ConversionActions source="quote" row={row} /><ConversionActions source="quote" row={row} />
    <ConversionActions source="deal" row={row} /><ConversionActions source="quote" row={{ ...row, id: other }} /></>, respond);
  const buttons = controls(node);
  await fire(buttons[0], "onClick");
  await fire(buttons[2], "onClick");
  expect(posts).toHaveLength(1);
  expect(buttons.slice(0, 4).every(b => b.hasAttribute("disabled"))).toBe(true);
  expect(buttons.slice(4).every(b => !b.hasAttribute("disabled"))).toBe(true);
  await act(async () => release());
  await settle();
  expect(controls(node, "A").length).toBe(2);
  expect(controls(node).length).toBe(6);
  expect(posts).toHaveLength(1);
});

it("keeps an unreadable target closed, retries only the read and recovers an external commit", async () => {
  const { state, respond, posts, saved } = server();
  state.offline = true;
  const node = await mount(<ConversionActions source="deal" row={row} />, respond);
  expect(controls(node).length).toBe(1);
  state.offline = false;
  state.unknown = true;
  await fire(controls(node)[0], "onClick");
  expect(posts).toHaveLength(0);
  expect(controls(node).length).toBe(2);
  saved.add("deal/" + id + "/invoice");
  state.unknown = false;
  await fire(controls(node)[0], "onClick");
  expect(node.textContent).toContain("INV-13");
  expect(posts).toHaveLength(0);
});

it("never enables a blind retry after a failed POST and failed status read", async () => {
  const { state, respond, posts } = server();
  const node = await mount(<ConversionActions source="deal" row={row} />, respond);
  state.reject = true;
  await fire(controls(node)[0], "onClick");
  expect(controls(node).length).toBe(1);
  state.offline = state.reject = false;
  await fire(controls(node)[0], "onClick");
  expect(posts).toHaveLength(1);
  expect(controls(node).length).toBe(2);
  await fire(controls(node)[0], "onClick");
  expect(posts).toHaveLength(2);
  expect(node.textContent).toContain("INV-13");
});

it("rechecks a stale client before POST and resolves a concurrent writer without writing again", async () => {
  const { respond, saved, posts } = server();
  const node = await mount(<ConversionActions source="deal" row={row} />, respond);
  saved.add("deal/" + id + "/invoice");
  await fire(controls(node)[0], "onClick");
  expect(posts).toHaveLength(0);
  expect(node.textContent).toContain("INV-13");
  expect(controls(node).length).toBe(1);
});

it("keeps reads pending or mismatched closed and never replays an offline submit", async () => {
  let resolve!: (res: Response) => void;
  const wait = new Promise<Response>(r => { resolve = r; });
  const { state, respond, posts } = server();
  let initial = true;
  const node = await mount(<ConversionActions source="deal" row={row} />, async (...args) => initial ? wait : respond(...args));
  expect(controls(node).length).toBe(0);
  await act(async () => resolve(json({ kind: "quote", id, invoice: "absent", longstay: "absent", status: "accepted" })));
  await settle();
  expect(controls(node).length).toBe(1);
  initial = false;
  await fire(controls(node)[0], "onClick");
  state.offline = true;
  await fire(controls(node)[0], "onClick");
  state.offline = false;
  await fire(controls(node)[0], "onClick");
  expect(posts).toHaveLength(0);
  expect(controls(node).length).toBe(2);
});

it("preserves invoice history without treating a cancelled draft as permission to reissue", async () => {
  const node = await mount(<ConversionActions source="quote" row={row} />, async () =>
    json({ kind: "quote", id, status: "accepted", invoice: null, longstay: refs.longstay,
      related_invoices: [{ ...refs.invoice, status: "cancelled" }] }));
  expect(node.textContent).toContain("INV-13");
  expect(node.textContent).toContain("LS-14");
  expect(controls(node, "A").length).toBe(2);
  expect(controls(node).some(b => /สร้าง|Create/.test(b.textContent))).toBe(false);
  expect(controls(node)).toHaveLength(0);
});

for (const status of ["draft", "paid"]) it(`offers only an explicit remaining intent after ${status} history`, async () => {
  const { respond, posts } = server();
  const history = { ...refs.invoice, id: other, number: "EARLIER", status };
  const node = await mount(<ConversionActions source="quote" row={row} />, async (url, init) =>
    init?.method === "POST" ? respond(url, init) : json({ kind: "quote", id, status: "converted",
      invoice: posts.length ? refs.invoice : "remaining", longstay: refs.longstay, related_invoices: [history] }));
  expect(controls(node)[0].textContent).toMatch(/ส่วนที่เหลือ|remaining/i);
  await fire(controls(node)[0], "onClick");
  expect(posts).toEqual(["quote/" + id + "/invoice"]);
  expect(controls(node, "A").map(a => a.textContent).join()).toMatch(/EARLIER.*INV-13.*LS-14/);
  expect(controls(node)).toHaveLength(0);
});

it("fails closed on contradictory or incomplete invoice history and rechecks remaining eligibility before POST", async () => {
  const { respond, posts } = server();
  let invoice = "remaining";
  const view = (history: unknown[], status = "converted") => mount(<ConversionActions source="quote" row={row} />, async (url, init) =>
    init?.method === "POST" ? respond(url, init) : json({ kind: "quote", id, status, invoice, longstay: refs.longstay, related_invoices: history }));
  const node = await view([refs.invoice]);
  invoice = "absent";
  await fire(controls(node)[0], "onClick");
  expect(posts).toEqual([]);
  const hasCreate = (n: FakeNode) => controls(n).some(b => /สร้าง|ออกใบ|Create|remaining/i.test(b.textContent));
  expect(hasCreate(await view([refs.invoice], "accepted"))).toBe(false);
  invoice = "remaining";
  expect(hasCreate(await view([]))).toBe(false);
  expect(hasCreate(await view([{ ...refs.invoice, status: "cancelled" }]))).toBe(false);
  expect(hasCreate(await view([{ ...refs.invoice, status: "unknown" }]))).toBe(false);
});

it("does not silently change an ordinary invoice click into a remaining invoice", async () => {
  const { respond, posts } = server();
  let reads = 0;
  const node = await mount(<ConversionActions source="quote" row={row} />, async (url, init) =>
    init?.method === "POST" || ++reads === 1 ? respond(url, init) : json({ kind: "quote", id,
      status: "converted", invoice: "remaining", related_invoices: [refs.invoice], longstay: refs.longstay }));
  await fire(controls(node)[0], "onClick");
  expect(posts).toEqual([]);
  expect(reads).toBe(3);
  expect(controls(node)[0].textContent).toMatch(/ส่วนที่เหลือ|remaining/i);
});

it("splits batches at 50, omits hidden rows and ignores a late reply from the old scope", async () => {
  const ids = Array.from({ length: 51 }, (_, i) => id.slice(0, -3) + String(i + 1).padStart(3, "0"));
  const view = <SaleDocumentReads>{ids.map(id => <ConversionActions key={id} source="quote" row={{ ...row, id }} />)}</SaleDocumentReads>;
  const sizes: number[] = [];
  let release!: (response: Response) => void;
  const blocked = new Promise<Response>(r => { release = r; });
  const visible = { kind: "quote", id, status: "converted", ...refs };
  const node = await mount(view, async url => {
    const keys = new URL(url, "https://example.invalid").searchParams.getAll("id");
    sizes.push(keys.length);
    if (sizes.length === 1) return blocked;
    if (keys.length === 1) return json({ error: "not_found" }, 404);
    return json({ items: [{ ...visible, id: other, invoice: null, related_invoices: [refs.invoice] }] });
  });
  expect(controls(node)).toHaveLength(0);
  await rerender(view, "other-viewer");
  expect(sizes).toEqual([50, 1, 50, 1]);
  expect(controls(node, "A")).toHaveLength(2);
  expect(controls(node)).toHaveLength(0);
  await act(async () => release(json({ items: [{ ...visible, invoice: { ...refs.invoice, number: "OLD-PRIVATE" } }] })));
  await settle();
  expect(node.textContent).not.toContain("OLD-PRIVATE");
  expect(controls(node, "A")).toHaveLength(2);
});

it("retries only the failed row after a batch transport error and never posts on failed preflight", async () => {
  const view = <SaleDocumentReads><ConversionActions source="deal" row={row} />
    <ConversionActions source="deal" row={{ ...row, id: other }} /></SaleDocumentReads>;
  const { respond, posts } = server();
  const reads: string[][] = [];
  const node = await mount(view, async (url, init) => {
    if (init?.method === "POST") return respond(url, init);
    reads.push(new URL(url, "https://example.invalid").searchParams.getAll("id"));
    return reads.length === 2 ? respond(url, init) : json({ error: "unavailable" }, 503);
  });
  expect(controls(node)).toHaveLength(2);
  await fire(controls(node)[0], "onClick");
  expect(controls(node)).toHaveLength(3);
  await fire(controls(node)[0], "onClick");
  expect(controls(node)).toHaveLength(2);
  expect(reads).toEqual([[id, other], [id], [id], [id]]);
  expect(posts).toEqual([]);
});

it("bounds mounted row reads, shares a dialog, isolates scope changes and always checks a fresh scalar before posting", async () => {
  const { respond, posts, saved } = server();
  const rows = Array.from({ length: 6 }, (_, i) => ({ ...row, id: id.slice(0, -1) + (i + 1), title: "Deal " + i }));
  const reads: string[][] = [];
  saved.add("deal/" + id + "/invoice");
  const node = await mount(<DealsPage />, async (url, init) => {
    if (url.startsWith("/api/v2/commercial/")) return json({ items: rows });
    if (init?.method !== "POST") reads.push(new URL(url, "https://example.invalid").searchParams.getAll("id"));
    return respond(url, init);
  });
  const counts = [reads.length];
  expect(controls(node, "A")).toHaveLength(1);
  await fire(controls(node, "TR").find(e => e.textContent.includes("Deal 0"))!, "onClick", { target: { closest: () => null } });
  expect(controls(controls(node, "DIALOG")[0], "A")).toHaveLength(1);
  counts.push(reads.length);
  await rerender(<DealsPage />);
  counts.push(reads.length);
  await act(async () => { focusManager.setFocused(false); focusManager.setFocused(true); });
  await settle();
  counts.push(reads.length);
  saved.clear();
  await rerender(<DealsPage />, "reader", "N");
  expect(controls(node, "A")).toHaveLength(0);
  counts.push(reads.length);
  await rerender(<DealsPage />, "viewer", "N");
  counts.push(reads.length);
  const dialog = controls(node, "DIALOG")[0];
  await fire(controls(dialog).find(b => /สร้างใบแจ้งหนี้|Create invoice/.test(b.textContent))!, "onClick");
  counts.push(reads.length);
  expect(posts).toEqual(["deal/" + id + "/invoice"]);
  expect(controls(node, "A")).toHaveLength(2);
  expect(counts).toEqual([1, 1, 1, 1, 2, 3, 5]);
  expect(reads.slice(-2)).toEqual([[id], [id]]);
  expect(reads[0].sort()).toEqual(rows.map(r => r.id));
});

for (const kind of targets) for (const source of ["deal", "quote"] as const) {
  it(`opens exact ${kind} detail and its authorized ${source} source after reload`, async () => {
    const target = refs[kind];
    const node = await mount(<SaleDetail kind={kind} />, async url => {
      expect(url).toBe("/api/v2/erp/conversions?kind=" + kind + "&id=" + target.id);
      return json({ ...target, source: { kind: source, number: "SYN-SOURCE", status: "won", id } });
    }, "?sale=" + target.id);
    expect(node.textContent).toContain(target.number);
    expect(node.textContent).toContain("SYN-SOURCE");
    expect(controls(node, "A")[0].getAttribute("href")).toBe("/" + source + "s?sale=" + id);
  });
}

it("does not expose a forbidden source or display a draft UUID as a number", async () => {
  const node = await mount(<SaleDetail kind="invoice" id={id} />, async () => json({
    kind: "invoice", id, number: "DRAFT-" + other, status: "draft",
    source: { kind: "quote", number: "HIDDEN", id: other, status: "converted" },
  }), "", "member");
  expect(controls(node, "A").length).toBe(0);
  expect(node.textContent).not.toContain(other);
  expect(node.textContent).not.toContain("HIDDEN");
});

it("keeps both targets after moving between deal table, board and record", async () => {
  const { saved, respond } = server();
  saved.add("deal/" + id + "/longstay");
  const node = await mount(<DealsPage />, async (url, init) => url.startsWith("/api/v2/commercial/")
    ? json({ items: [{ ...row, title: "Deal A" }] }) : respond(url, init));
  expect(controls(node, "A")[0].textContent).toContain("LS-14");
  await fire(controls(node)[0], "onClick");
  const card = elements(node).find(e => e.getAttribute("class") === "cl-kanban-card")!;
  expect(card.textContent).toContain("LS-14");
  await fire(card, "onClick", { target: { closest: () => null } });
  const detail = controls(node, "DIALOG")[0];
  expect(detail.textContent).toContain("LS-14");
  expect(detail.textContent).toMatch(/สร้างใบแจ้งหนี้|Create invoice/);
});

it("renders both links in a converted quote row, record and batch review", async () => {
  const reply = async (url: string) => url === "/api/v2/finance/quotes"
    ? json({ items: [{ ...row, status: "converted", quote_no: "QT-1" }] })
    : json({ id, kind: "quote", status: "converted", ...refs });
  const node = await mount(<QuotesPage />, reply);
  expect(controls(node, "A").length).toBe(2);
  await fire(controls(node, "TR").at(-1)!, "onClick", { target: { closest: () => null } });
  expect(controls(controls(node, "DIALOG")[0], "A").length).toBe(2);
  const fresh = await mount(<QuotesPage />, reply);
  await fire(controls(fresh).find(b => b.textContent.includes("เลือกแถว"))!, "onClick");
  await fire(controls(fresh, "INPUT").find(b => (b as FakeElement & { type?: string }).type === "checkbox" || b.getAttribute("type") === "checkbox")!, "onChange", { currentTarget: { checked: true } });
  await fire(controls(fresh).find(b => b.textContent.includes("ตรวจรายการที่เลือก"))!, "onClick");
  expect(controls(controls(fresh, "DIALOG")[0], "A").length).toBe(2);
});

it("the AR queue confirms only its invoice intent without fetching quotes or contracts", async () => {
  const calls: string[] = [];
  const node = await mount(<AcceptedQuoteHandoff />, async url => {
    calls.push(url);
    return url.includes("accepted-quotes") ? json({ items: [{ id, number: "QT-42", site_code: "N", total_satang: 10000 }] })
      : json({ id, kind: "handoff", status: "accepted", invoice: "absent" });
  }, "", "ar_claims_acct");
  expect(calls).toEqual(["/api/v2/erp/conversions/accepted-quotes?offset=0", "/api/v2/erp/conversions?kind=handoff&id=" + id]);
  expect(controls(node).length).toBe(1);
  expect(controls(node)[0].textContent).toMatch(/สร้างใบแจ้งหนี้|Create invoice/);
});

it("groups handoff reads within the operating site and never promotes a partial to an AR final", async () => {
  const calls: string[] = [];
  const view = <AcceptedQuoteHandoff />;
  const node = await mount(view, async url => {
    calls.push(url);
    if (url.includes("accepted-quotes")) return json({ items: calls.length === 1
      ? [id, other].map(id => ({ id, number: "AR-ONLY", site_code: "S", total_satang: 10000 })) : [] });
    return json({ items: [{ id, kind: "handoff", status: "accepted", invoice: "absent" },
      { id: other, kind: "handoff", status: "converted", invoice: "remaining", related_invoices: [refs.invoice] }] });
  }, "", "ar_claims_acct");
  expect(controls(node)).toHaveLength(1);
  expect(node.textContent).not.toContain("INV-13");
  await rerender(view, "reader", "N");
  expect(node.textContent).not.toContain("AR-ONLY");
  const queue = "/api/v2/erp/conversions/accepted-quotes?offset=0";
  expect(calls).toEqual([queue, "/api/v2/erp/conversions?kind=handoff&id=" + id + "&id=" + other, queue]);
});

it("revalidates eligibility even if a stale preflight still says absent", async () => {
  const { respond, posts } = server();
  let stale = false;
  const node = await mount(<ConversionActions source="deal" row={row} />, async (url, init) =>
    !stale || init?.method === "POST" ? respond(url, init)
      : json({ kind: "deal", id, status: "lost", invoice: "absent", longstay: "absent" }));
  stale = true;
  await fire(controls(node)[0], "onClick");
  expect(posts).toEqual([]);
  expect(controls(node).some(b => /สร้าง|Create/.test(b.textContent))).toBe(false);
});

it("shows the stored contract reference only with its permitted source, separately from an issued number", async () => {
  const contract = { ...refs.longstay, number: "LS-quote-" + id };
  const open = (source: object | null) => mount(<SaleDetail kind="longstay" />,
    async () => json({ ...contract, source }), "?tab=longstay&sale=" + contract.id);
  const allowed = await open({ kind: "quote", id, number: "Q-1", status: "accepted" });
  expect(controls(allowed, "DETAILS")[0]?.textContent).toContain(contract.number);
  const restricted = await open(null);
  expect(restricted.textContent).not.toContain(id);
});
