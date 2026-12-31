import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, type ReactNode } from "react";
import { afterEach, expect, it, vi } from "vitest";
import { AuthContext } from "../components/AuthGate";
import { I18nProvider } from "../lib/i18n";
import { DealsPage } from "../routes/commercial";
import { FinancePage, QuotesPage } from "../routes/finance";
import { FakeDocument, FakeElement, type FakeNode, fire, settle } from "./fakeDom";

vi.mock("@tanstack/react-router", async original => ({
  ...(await original<typeof import("@tanstack/react-router")>()),
  useRouter: () => null,
}));

const elements = (node: FakeNode): FakeElement[] =>
  node.childNodes.flatMap(c => c instanceof FakeElement ? [c, ...elements(c)] : []);
const tags = (node: FakeNode, tag: string) => elements(node).filter(e => e.tagName === tag);
const propsOf = (el: FakeElement) =>
  (el as unknown as Record<string, { value: string; onSubmit: (event: unknown) => void }>)[Object.keys(el).find(k => k.startsWith("__reactProps$"))!];
const json = (value: unknown, status = 200) => new Response(JSON.stringify(value), { status });
const deals = "/api/v2/commercial/deals";
const id = "aaaa0000-0000-4000-8000-000000000001";
let cleanup: () => void;
afterEach(async () => {
  await act(async () => cleanup());
  vi.unstubAllGlobals();
});

async function mount(page: ReactNode, locale = "th", role = "owner") {
  const doc = new FakeDocument();
  const win = Object.assign(new EventTarget(), { document: doc, HTMLIFrameElement: class {}, setTimeout, clearTimeout,
    location: { search: "" }, innerWidth: 390, localStorage: { getItem: (k: string) => k === "obserp:locale" ? locale : null } });
  doc.defaultView = win;
  const posts: unknown[] = [];
  const reads: string[] = [];
  const server = { save: async () => json({ item: { id } }) };
  const fetch = async (url: string, init?: RequestInit) => {
    if (init?.method === "POST") {
      posts.push([url, JSON.parse(String(init.body))]);
      return server.save();
    }
    reads.push(url);
    if (url.startsWith("/api/v2/erp/conversions?")) {
      const kind = new URL(url, "https://example.invalid").searchParams.get("kind");
      return json({ id, kind, status: kind === "deal" ? "won" : "accepted", invoice: "absent", longstay: "absent" });
    }
    return json({ items: url === deals || url.endsWith("/quotes")
      ? [{ id, title: "Sample", stage: "won", status: "accepted", quote_no: "QT-1" }] : [] });
  };
  for (const [key, value] of Object.entries({ window: win, document: doc, fetch, IS_REACT_ACT_ENVIRONMENT: true,
    HTMLElement: FakeElement, Element: FakeElement, ShadowRoot: class {} })) vi.stubGlobal(key, value);
  const { createRoot } = await import("react-dom/client");
  const node = doc.body.appendChild(doc.createElement("div"));
  const root = createRoot(node as unknown as Element);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  cleanup = () => { root.unmount(); client.clear(); };
  await act(async () => root.render(<QueryClientProvider client={client}>
    <AuthContext.Provider value={{ ready: true, status: "authenticated", landing: false, clearLanding: vi.fn(), signOut: vi.fn(),
      session: { authenticated: true, role, hospital: true, permissions: ["deals:access", "quotes:access", "finance:access"] } }}>
      <I18nProvider>{page}</I18nProvider>
    </AuthContext.Provider>
  </QueryClientProvider>));
  await settle();
  const form = tags(node, "FORM")[0];
  const nameOf = (e: FakeElement) => (e as FakeElement & { name?: string }).name || e.getAttribute("name");
  const field = (name: string) => elements(form).find(e => nameOf(e) === name)!;
  const submit = () => fire(form, "onSubmit", { preventDefault() {}, currentTarget: { elements: { namedItem: field } } });
  const change = (name: string, value: string) => fire(field(name), "onChange", { target: { value } });
  const invalid = () => tags(form, "INPUT").filter(el => el.getAttribute("aria-invalid") === "true").map(nameOf);
  const error = (name: string) => {
    const ref = field(name).getAttribute("aria-describedby");
    expect(ref).toBeTruthy();
    const messages = elements(form).filter(el => el.getAttribute("id") === ref && el.getAttribute("role") === "alert");
    expect(messages).toHaveLength(1);
    return messages[0].textContent;
  };
  return { node, doc, posts, reads, server, form, field, change, submit, invalid, error };
}

for (const locale of ["th", "en"]) {
  const th = locale === "th";
  it(`204: all deal errors, focus and corrections preserve stage and exact satang (${locale})`, async () => {
    const { field, change, submit, invalid, error, doc, posts } = await mount(<DealsPage />, locale);
    const names = ["title", "owner_name", "value_baht"];
    expect(invalid()).toHaveLength(0);
    for (const blank of ["", "  "]) {
      for (const name of names) await change(name, blank);
      await submit();
      expect(posts).toEqual([]);
      expect(invalid()).toEqual(names);
      expect(doc.activeElement).toBe(field("title"));
      expect(error("title")).toMatch(th ? /ชื่อดีล/ : /deal title/i);
      expect(error("owner_name")).toMatch(th ? /ผู้รับผิดชอบ/ : /owner/i);
      expect(error("value_baht")).toMatch(th ? /จำนวนเงิน.*1,250.50/ : /amount.*1,250.50/);
    }
    expect(field("stage").getAttribute("aria-label")).toBe(th ? "ขั้นการขาย" : "Stage");
    for (const name of names) expect(field(name).getAttribute("aria-label")).toBe(field(name).getAttribute("placeholder"));
    await change("stage", "won");
    await change("title", "Sample");
    expect(field("title").hasAttribute("aria-describedby")).toBe(false);
    expect(invalid()).toEqual(names.slice(1));
    await submit();
    expect(doc.activeElement).toBe(field("owner_name"));
    await change("owner_name", "Team");
    await change("value_baht", "-1");
    await submit();
    expect(doc.activeElement).toBe(field("value_baht"));
    expect(posts).toEqual([]);
    await change("value_baht", "1,250.50");
    expect(invalid()).toHaveLength(0);
    await submit();
    expect(posts).toEqual([[deals, { title: "Sample", owner_name: "Team", value_satang: 125050, stage: "won" }]]);
    expect(invalid()).toHaveLength(0);
  });

  for (const source of ["deal", "quote"]) it(`205: ${source} action in narrow rows, board and detail (${locale})`, async () => {
    const { node, posts } = await mount(source === "deal" ? <DealsPage /> : <QuotesPage />, locale);
    const label = th ? "สร้างสัญญาดูแลระยะยาว" : "Create long-stay contract";
    const check = (area: FakeNode) => {
      const button = tags(area, "BUTTON").find(b => b.textContent === label)!;
      expect(button.getAttribute("aria-label") ?? button.textContent).toBe(label);
      expect(button.getAttribute("class")).toContain("max-w-full whitespace-normal");
      if (th) {
        const words = tags(button, "SPAN").filter(s => s.getAttribute("class")?.includes("whitespace-nowrap"));
        expect(words.map(s => s.textContent)).toEqual(["สร้าง", "สัญญา", "ดูแล", "ระยะยาว"]);
        expect(words.every(word => word.getAttribute("class")?.includes("inline-block"))).toBe(true);
        expect(tags(button, "WBR")).toHaveLength(3);
      }
    };
    let row = tags(node, "TR").at(-1)!;
    check(row);
    if (source === "deal") {
      await fire(tags(node, "BUTTON").find(b => /คัมบัง|Kanban/.test(b.textContent))!, "onClick");
      row = elements(node).find(e => e.getAttribute("class") === "cl-kanban-card")!;
      check(row);
    }
    await fire(row, "onClick", { target: { closest: () => null } });
    check(tags(node, "DIALOG")[0]);
    expect(posts).toEqual([]);
  });
}

it("204: blocks invalid text, keeps zero, prevents pending repeats and allows a corrected retry", async () => {
  const { change, submit, invalid, posts, server, form } = await mount(<DealsPage />, "en");
  await change("title", "a".repeat(201));
  await change("owner_name", "Team\tA");
  await change("value_baht", "0");
  await submit();
  expect(posts).toEqual([]);
  expect(invalid()).toEqual(["title", "owner_name"]);
  await change("title", "A");
  await change("owner_name", "Team");
  let release!: () => void;
  server.save = () => new Promise(resolve => { release = () => resolve(json({}, 403)); });
  await submit();
  expect(tags(form, "BUTTON")[0].hasAttribute("disabled")).toBe(true);
  await submit();
  expect(posts).toEqual([[deals, { title: "A", owner_name: "Team", stage: "proposal", value_satang: 0 }]]);
  await act(async () => release());
  await settle();
  expect(form.textContent).toContain("Not saved");
  await change("title", "B");
  expect(form.textContent).not.toContain("Not saved");
  server.save = async () => json({ item: { id } });
  await submit();
  expect(posts).toHaveLength(2);
  expect(posts[1]).toEqual([deals, { title: "B", owner_name: "Team", stage: "proposal", value_satang: 0 }]);
});

it("204: leaves the create form hidden without create access", async () => {
  const { node } = await mount(<DealsPage />, "th", "member");
  expect(tags(node, "FORM")).toHaveLength(0);
});

for (const invoice of [false, true]) {
  const area = invoice ? "163 invoice" : "165 quote";
  const page = invoice ? <FinancePage /> : <QuotesPage />;
  const url = invoice ? "/api/v2/finance/invoices" : "/api/v2/finance/quotes";
  const number = invoice ? "doc_no" : "quote_no";
  const client = "client_name";
  const amount = "subtotal_baht";
  const names = [number, client, amount];

  for (const locale of ["th", "en"]) it(`${area}: required fields, first focus and pre-tax subtotal (${locale})`, async () => {
    const { field, change, submit, invalid, error, doc, posts, form } = await mount(page, locale);
    const th = locale === "th";
    expect(invalid()).toEqual([]);
    const required = invoice ? names : [client, amount];
    for (const blank of ["", "  "]) {
      for (const name of names) await change(name, blank);
      await submit();
      expect(posts).toEqual([]);
      expect(invalid()).toEqual(required);
      expect(doc.activeElement).toBe(field(required[0]));
      if (invoice) expect(error(number)).toMatch(th ? /เลขที่/ : /invoice number/i);
      expect(error(client)).toMatch(th ? /ชื่อลูกค้า/ : /client name/i);
      expect(error(amount)).toMatch(th ? /ยอดก่อนภาษี.*1,250.50/ : /subtotal.*1,250.50/i);
      expect(form.textContent).not.toMatch(/ยอดสุทธิ|\bnet\b/i);
    }
    for (const name of names) expect(field(name).getAttribute("aria-label")).toBe(field(name).getAttribute("placeholder"));
    expect(field(amount).getAttribute("aria-label")).toMatch(th ? /ยอดก่อนภาษี/ : /Subtotal/);
    await change(number, invoice ? "INV-01" : "");
    await change(client, "Sample");
    expect(invalid()).toEqual([amount]);
    for (const bad of ["-5", "1.234", "90071992547409.92"]) {
      await change(amount, bad);
      await submit();
      expect(doc.activeElement).toBe(field(amount));
      expect(invalid()).toEqual([amount]);
    }
    expect(posts).toEqual([]);
    await change(amount, "1,250.50");
    expect(invalid()).toEqual([]);
    expect(field(amount).hasAttribute("aria-describedby")).toBe(false);
    await submit();
    expect(posts).toEqual([[url, { [number]: invoice ? "INV-01" : "", client_name: "Sample", subtotal_satang: 125050 }]]);
    expect(invalid()).toEqual([]);
  });

  for (const locale of ["th", "en"]) it(`${area}: rejects unsafe gross totals and accepts the corrected maximum (${locale})`, async () => {
    const { change, field, submit, invalid, error, doc, posts } = await mount(page, locale);
    await change(number, "N1");
    await change(client, "Sample");
    for (const value of ["84,179,432,287,298.99", "90,071,992,547,409.91", "90,071,992,547,409.92"]) {
      await change(amount, value);
      await submit();
      expect(posts, value).toEqual([]);
      expect(invalid()).toEqual([amount]);
      expect(doc.activeElement).toBe(field(amount));
      expect(propsOf(field(amount)).value).toBe(value);
      expect(error(amount)).toMatch(locale === "th"
        ? /ยอดก่อนภาษี.*ไม่เกิน ฿84,179,432,287,298\.98/
        : /pre-tax subtotal.*at most ฿84,179,432,287,298\.98/i);
    }
    await change(amount, "84,179,432,287,298.98");
    expect(invalid()).toEqual([]);
    expect(field(amount).hasAttribute("aria-describedby")).toBe(false);
    await submit();
    expect(posts).toEqual([[url, { [number]: "N1", client_name: "Sample", subtotal_satang: 8_417_943_228_729_898 }]]);
  });

  it(`${area}: preserves grouped leading zeros one satang below the limit`, async () => {
    const { change, submit, posts } = await mount(page);
    await change(number, "N1");
    await change(client, "Sample");
    await change(amount, "฿084,179,432,287,298.97");
    await submit();
    expect(posts).toEqual([[url, { [number]: "N1", client_name: "Sample", subtotal_satang: 8_417_943_228_729_897 }]]);
  });

  it(`${area}: enforces text limits and keeps zero and other inputs through rejected and repeated saves`, async () => {
    const { change, submit, invalid, error, posts, reads, form, server } = await mount(page, "en");
    await change(number, "N".repeat(65));
    await change(client, "c".repeat(201));
    await change(amount, "0");
    await submit();
    expect(posts).toEqual([]);
    expect(invalid()).toEqual([number, client]);
    await change(number, "N1");
    await change(client, "Sample");
    let release!: () => void;
    server.save = () => new Promise(resolve => {
      release = () => resolve(invoice ? json({ error: "duplicate_document" }, 409) : json({}, 500));
    });
    const count = () => reads.filter(r => r === url).length;
    const before = count();
    await submit();
    expect(tags(form, "BUTTON")[0].hasAttribute("disabled")).toBe(true);
    await submit();
    expect(posts).toEqual([[url, { [number]: "N1", client_name: "Sample", subtotal_satang: 0 }]]);
    await act(async () => release());
    await settle();
    if (invoice) {
      expect(error(number)).toContain("already in use");
      expect(count()).toBe(before + 1);
    } else expect(form.textContent).toContain("Failed to save record");
    await change(number, "N2");
    expect(form.textContent).not.toMatch(/already in use|Failed to save record/);
    expect(invalid()).toEqual([]);
    server.save = async () => json({ item: { id } });
    await submit();
    expect(posts).toHaveLength(2);
    expect(posts[1]).toEqual([url, { [number]: "N2", client_name: "Sample", subtotal_satang: 0 }]);
  });

  it(`${area}: hides creation without create access`, async () => {
    const { node } = await mount(page, "th", "member");
    expect(tags(node, "FORM")).toHaveLength(0);
  });
}

for (const locale of ["th", "en"]) {
  it(`165: manual quote keeps generic syntax feedback and the ordinary button (${locale})`, async () => {
    const { change, submit, error, form, posts } = await mount(<QuotesPage />, locale);
    expect(tags(form, "BUTTON")[0].getAttribute("class")).toBe("cl-btn cl-btn-primary");
    await change("client_name", "Sample");
    await submit();
    const generic = error("subtotal_baht");
    expect(generic).toMatch(locale === "th" ? /ยอดก่อนภาษี.*1,250\.50/ : /subtotal.*1,250\.50/i);
    for (const bad of ["-0", "฿ 5", "1,00", "1.234"]) {
      await change("subtotal_baht", bad);
      await submit();
      expect(error("subtotal_baht")).toBe(generic);
      expect(posts).toEqual([]);
    }
  });

  it(`163: manual invoice explains each rejected pre-tax subtotal (${locale})`, async () => {
    const { change, field, submit, invalid, error, doc, posts } = await mount(<FinancePage />, locale);
    const th = locale === "th";
    const amount = "subtotal_baht";
    await change("doc_no", "INV-01");
    await change("client_name", "Sample");
    const negative = th ? /ยอดก่อนภาษี.*ไม่ติดลบ.*เครื่องหมายลบ/ : /pre-tax subtotal.*negative.*minus sign/i;
    const format = th ? /ยอดก่อนภาษี.*จุลภาค.*ทศนิยม.*2.*฿1,250\.50/ : /pre-tax subtotal.*comma.*2 decimal.*฿1,250\.50/i;
    const cases = [
      ["-5", negative], ["฿-1,250.50", negative],
      ["-0", negative], ["฿-0.00", negative], ["−5", negative], ["฿−0", negative],
      ["-90,071,992,547,409.92", negative],
      ["  ", th ? /กรุณาระบุยอดก่อนภาษี.*1,250\.50/ : /enter the pre-tax subtotal.*1,250\.50/i],
      ["฿", format], ["฿ 5", format], ["1,00", format], ["1.234", format],
    ] as const;
    for (const [value, reason] of cases) {
      await change(amount, value);
      await submit();
      expect(posts).toEqual([]);
      expect(invalid()).toEqual([amount]);
      expect(doc.activeElement).toBe(field(amount));
      expect(propsOf(field(amount)).value).toBe(value);
      expect(error(amount), value).toMatch(reason);
    }
    await change(amount, "฿1,250.50");
    expect(invalid()).toEqual([]);
    expect(field(amount).hasAttribute("aria-describedby")).toBe(false);
    await submit();
    expect(posts).toEqual([["/api/v2/finance/invoices", {
      doc_no: "INV-01", client_name: "Sample", subtotal_satang: 125050,
    }]]);
  });

  it(`163: manual invoice identifies a missing customer or number independently (${locale})`, async () => {
    const { change, field, submit, invalid, error, doc, posts } = await mount(<FinancePage />, locale);
    await change("subtotal_baht", "0");
    await change("doc_no", "INV-01");
    for (const [name, value, label] of [
      ["client_name", "Sample", locale === "th" ? /ชื่อลูกค้า/ : /client name/i],
      ["doc_no", "INV-01", locale === "th" ? /เลขที่ใบแจ้งหนี้/ : /invoice number/i],
    ] as const) {
      await change(name, "  ");
      await submit();
      expect(posts).toEqual([]);
      expect(invalid()).toEqual([name]);
      expect(doc.activeElement).toBe(field(name));
      expect(error(name)).toMatch(label);
      await change(name, value);
      expect(invalid()).toEqual([]);
      expect(field(name).hasAttribute("aria-describedby")).toBe(false);
    }
  });

  it(`163: delayed duplicate stays with the submitted number until corrected (${locale})`, async () => {
    const { change, field, submit, posts, error, invalid, server, form } = await mount(<FinancePage />, locale);
    const button = tags(form, "BUTTON")[0];
    expect(button.hasAttribute("disabled")).toBe(false);
    await change("doc_no", "N1");
    await change("client_name", "Sample");
    await change("subtotal_baht", "10");
    let reply!: (response: Response) => void;
    server.save = () => new Promise(resolve => { reply = resolve; });
    await submit();
    expect(button.hasAttribute("disabled")).toBe(true);
    await change("doc_no", "N2");
    await act(async () => reply(json({ error: "duplicate_document" }, 409)));
    await settle();
    expect(button.hasAttribute("disabled")).toBe(false);
    expect(posts).toEqual([["/api/v2/finance/invoices", { doc_no: "N1", client_name: "Sample", subtotal_satang: 1000 }]]);
    expect(propsOf(field("doc_no")).value).toBe("N1");
    expect(error("doc_no")).toContain(locale === "th" ? "มีอยู่แล้ว" : "already in use");
    await change("client_name", "Other");
    expect(invalid()).toEqual(["doc_no"]);
    await change("doc_no", "N2");
    expect(invalid()).toEqual([]);
    expect(propsOf(field("doc_no")).value).toBe("N2");
  });
}

it("163: manual invoice keeps native control order and emphasizes submit keyboard focus", async () => {
  const { form, field } = await mount(<FinancePage />);
  const button = tags(form, "BUTTON")[0];
  const controls = elements(form).filter(el => ["INPUT", "BUTTON", "SELECT", "TEXTAREA", "A"].includes(el.tagName));
  expect(controls).toEqual([field("doc_no"), field("client_name"), field("subtotal_baht"), button]);
  expect(elements(form).some(el => el.hasAttribute("tabindex") || el.hasAttribute("autofocus"))).toBe(false);
  expect(button.getAttribute("class")).toContain("focus-visible:outline-3!");
  expect(button.getAttribute("class")).toContain("focus-visible:outline-offset-4!");
});

for (const { area, page, names, limits } of [
  { area: "204 deal", page: <DealsPage />, names: ["title", "owner_name", "value_baht"], limits: [200, 120] },
  { area: "165 quote", page: <QuotesPage />, names: ["quote_no", "client_name", "subtotal_baht"], limits: [64, 200] },
  { area: "163 invoice", page: <FinancePage />, names: ["doc_no", "client_name", "subtotal_baht"], limits: [64, 200] },
]) {
  const [numberOrTitle, person, amount] = names;
  const deal = numberOrTitle === "title";
  for (const locale of ["th", "en"]) it(`${area}: locks the submitted draft through a delayed success (${locale})`, async () => {
    const { change, field, submit, server, posts } = await mount(page, locale);
    const values = () => names.map(name => propsOf(field(name)).value);
    await change(numberOrTitle, "N1");
    await change(person, "Sample");
    await change(amount, "0.5");
    let reply!: (response: Response) => void;
    server.save = () => new Promise(resolve => { reply = resolve; });
    await submit();
    await change(numberOrTitle, "N2");
    await change(person, "Other");
    await change(amount, "20");
    if (deal) {
      await change("stage", "won");
      expect(field("stage").hasAttribute("disabled")).toBe(true);
      expect(propsOf(field("stage")).value).toBe("proposal");
    }
    expect(values()).toEqual(["N1", "Sample", "0.5"]);
    expect(names.every(name => field(name).hasAttribute("readOnly"))).toBe(true);
    await act(async () => reply(json({ item: { id } })));
    await settle();
    expect(posts).toHaveLength(1);
    expect(values()).toEqual(["", "", ""]);
    expect(names.some(name => field(name).hasAttribute("readOnly"))).toBe(false);
    if (deal) expect(field("stage").hasAttribute("disabled")).toBe(false);
  });

  it(`${area}: sends once for two submits before React renders pending`, async () => {
    const { change, field, form, posts } = await mount(page);
    await change(numberOrTitle, "N1");
    await change(person, "Sample");
    await change(amount, " ฿90,000.01 ");
    const { onSubmit } = propsOf(form);
    const event = { preventDefault() {}, currentTarget: { elements: { namedItem: field } } };
    await act(async () => { onSubmit(event); onSubmit(event); });
    await settle();
    expect(posts).toHaveLength(1);
    expect(posts[0]).toEqual([expect.any(String), expect.objectContaining({ [deal ? "value_satang" : "subtotal_satang"]: 9000001 })]);
  });

  it(`${area}: rejects misplaced separators and currency before any POST`, async () => {
    const { change, submit, invalid, posts } = await mount(page);
    await change(numberOrTitle, "N1");
    await change(person, "Sample");
    for (const bad of ["1,00", "1,2,3", ",100", "1,000,", "1 00", "1\u00a000", "1฿00", "฿฿1", "1฿", "1.0,1", "90071992547409.92"]) {
      await change(amount, bad);
      await submit();
      expect(posts, bad).toEqual([]);
      expect(invalid()).toEqual([amount]);
    }
  });

  it(`${area}: counts code points including FEFF and trims Unicode White_Space like Go`, async () => {
    const { change, submit, invalid, posts } = await mount(page);
    const [first, second] = limits.map(limit => "𐐀".repeat(limit));
    await change(numberOrTitle, "\uFEFF");
    await change(person, " \uFEFF ");
    await change(amount, deal ? "90,071,992,547,409.91" : "฿100000");
    await submit();
    expect(posts).toEqual([]);
    expect(invalid()).toEqual(numberOrTitle === "quote_no" ? [person] : [numberOrTitle, person]);
    await change(numberOrTitle, "\uFEFF" + first);
    await change(person, second + "\uFEFF");
    await submit();
    expect(posts).toEqual([]);
    expect(invalid()).toEqual([numberOrTitle, person]);
    await change(numberOrTitle, "\u0085" + first);
    await change(person, second + "\u0085");
    expect(invalid()).toEqual([]);
    await submit();
    expect(posts).toHaveLength(1);
    expect(posts[0]).toEqual([expect.any(String), expect.objectContaining(deal
      ? { value_satang: Number.MAX_SAFE_INTEGER } : { subtotal_satang: 10000000 })]);
  });
}
