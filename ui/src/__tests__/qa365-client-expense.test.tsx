import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, type ReactNode } from "react";
import { afterEach, expect, it, vi } from "vitest";
import { AuthContext } from "../components/AuthGate";
import { I18nProvider } from "../lib/i18n";
import { ClientsPage } from "../routes/commercial";
import { ExpensesPage } from "../routes/finance";
import { FakeDocument, FakeElement, type FakeNode, fire, settle } from "./fakeDom";

vi.mock("@tanstack/react-router", async original => ({
  ...(await original<typeof import("@tanstack/react-router")>()),
  useRouter: () => null,
  Link: ({ children }: { children: ReactNode }) => <a>{children}</a>,
}));

const clients = "/api/v2/commercial/clients";
const expenses = "/api/v2/finance/expenses";
const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });
const elements = (node: FakeNode): FakeElement[] =>
  node.childNodes.flatMap(c => c instanceof FakeElement ? [c, ...elements(c)] : []);
const tags = (node: FakeNode, tag: string) => elements(node).filter(e => e.tagName === tag);
const props = (el: FakeElement) =>
  (el as unknown as Record<string, { name: string; type: string; value: string; onSubmit: (event: unknown) => void }>)[Object.keys(el).find(k => k.startsWith("__reactProps$"))!];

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
  const server = { save: async () => json({ item: { claim_no: "EXP-1" } }) };
  const fetch = async (url: string, init?: RequestInit) => {
    if (init?.method === "POST") {
      posts.push([url, JSON.parse(String(init.body))]);
      return server.save();
    }
    return json({ items: url.startsWith(clients) ? [{ id: "1", name: "Sample A" }, { id: "2", name: "Sample B" }] : [] });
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
      session: { authenticated: true, role, permissions: ["clients:access", "expenses:access"] } }}>
      <I18nProvider>{page}</I18nProvider>
    </AuthContext.Provider>
  </QueryClientProvider>));
  await settle();

  const form = tags(node, "FORM").find(f => tags(f, "INPUT").length > 0)!;
  const field = (name: string) => tags(form, "INPUT").find(e => props(e).name === name)!;
  const event = { preventDefault() {}, currentTarget: { elements: { namedItem: field } } };
  const submit = () => fire(form, "onSubmit", event);
  // The DOM shim does not implement the browser's type=email validity check.
  const change = (name: string, value: string, typeMismatch = false) =>
    fire(field(name), "onChange", { target: { value, validity: { typeMismatch } } });
  const error = (name: string) => {
    const input = field(name);
    const id = input.getAttribute("aria-describedby");
    if (!id) {
      expect(input.hasAttribute("aria-invalid")).toBe(false);
      return "";
    }
    expect(input.getAttribute("aria-invalid")).toBe("true");
    const messages = elements(form).filter(e => e.getAttribute("id") === id && e.getAttribute("role") === "alert");
    expect(messages).toHaveLength(1);
    return messages[0].textContent;
  };
  const label = (name: string) => {
    const input = field(name);
    expect(input.hasAttribute("required")).toBe(true);
    const id = input.getAttribute("id");
    expect(id).toBeTruthy();
    return tags(form, "LABEL").find(e => e.getAttribute("for") === id)?.textContent;
  };
  return { doc, node, form, server, posts, field, submit, event, change, error, label };
}

for (const locale of ["th", "en"]) {
  const th = locale === "th";
  it("162: linked required errors, corrected email and independent search (" + locale + ")", async () => {
    const { doc, node, form, field, submit, change, error, posts, label } = await mount(<ClientsPage />, locale);
    await submit();
    expect(error("name")).toMatch(th ? /ชื่อลูกค้า/ : /client name/i);
    expect(error("email")).toMatch(th ? /อีเมล/ : /email/i);
    expect(doc.activeElement).toBe(field("name"));
    expect(form.hasAttribute("noValidate")).toBe(true);
    expect(props(field("email")).type).toBe("email");
    await change("name", "   ");
    await change("email", " ");
    await submit();
    expect(error("name")).toBeTruthy();
    expect(error("email")).toBeTruthy();
    await change("name", "Sample");
    expect(error("name")).toBe("");
    await change("email", "bad@", true);
    await submit();
    expect(error("email")).toMatch(th ? /อีเมล.*ถูกต้อง/ : /valid.*email/i);
    expect(doc.activeElement).toBe(field("email"));
    expect(posts).toEqual([]);
    await change("email", "sample@example.invalid");
    expect(error("email")).toBe("");
    expect(label("name")).toMatch(th ? /ชื่อลูกค้า/ : /client name/i);
    expect(label("email")).toMatch(th ? /อีเมล/ : /email/i);
    await fire(tags(node, "INPUT").find(e => props(e).type === "search")!, "onChange", { target: { value: "Sample B" } });
    expect(node.textContent).toContain("Sample B");
    expect(node.textContent).not.toContain("Sample A");
    await submit();
    expect(posts).toEqual([[clients, { name: "Sample", email: "sample@example.invalid", period: "this_month" }]]);
  });

  it("168: blank, 1.23 without category, specific feedback while editing (" + locale + ")", async () => {
    const { doc, field, submit, change, error, posts, label } = await mount(<ExpensesPage />, locale);
    await submit();
    expect(error("category")).toMatch(th ? /หมวดหมู่/ : /category/i);
    expect(error("subtotal_baht")).toMatch(th ? /จำนวนเงิน/ : /amount/i);
    expect(doc.activeElement).toBe(field("category"));
    await change("subtotal_baht", "1.23");
    expect(error("subtotal_baht")).toBe("");
    await submit();
    expect(error("category")).toMatch(th ? /หมวดหมู่/ : /category/i);
    await change("category", "   ");
    expect(error("category")).toBeTruthy();
    await change("category", "Travel");
    expect(error("category")).toBe("");
    await change("subtotal_baht", "-1");
    await submit();
    expect(doc.activeElement).toBe(field("subtotal_baht"));
    expect(error("subtotal_baht")).toMatch(th ? /ติดลบ/ : /negative/i);
    await change("subtotal_baht", "1.234");
    expect(error("subtotal_baht")).toMatch(th ? /ทศนิยม.*2/ : /2 decimal/i);
    await change("subtotal_baht", "90071992547409.92");
    expect(error("subtotal_baht")).toContain("90,071,992,547,409.91");
    expect(posts).toEqual([]);
    await change("subtotal_baht", "1.23");
    expect(error("subtotal_baht")).toBe("");
    expect(label("category")).toMatch(th ? /หมวดหมู่/ : /category/i);
    expect(label("subtotal_baht")).toMatch(th ? /จำนวนเงิน.*บาท/ : /amount.*baht/i);
    expect(field("subtotal_baht").getAttribute("inputMode")).toBe("decimal");
    await submit();
    expect(posts).toEqual([[expenses, { category: "Travel", subtotal_satang: 123 }]]);
  });
}

it("168: correcting the amount removes its warning before resubmission", async () => {
  const { form, change, submit, posts } = await mount(<ExpensesPage />);
  await change("category", "Travel");
  await submit();
  const alerts = () => elements(form).filter(e => e.getAttribute("role") === "alert").map(e => e.textContent);
  expect(alerts()).toHaveLength(1);
  await change("subtotal_baht", "1.23");
  expect(alerts()).toHaveLength(0);
  expect(posts).toEqual([]);
});

it("168: no POST for bad amounts even with a category", async () => {
  const { change, submit, posts, error } = await mount(<ExpensesPage />);
  await change("category", "Travel");
  for (const raw of ["1,00", "1 00", "1\u00a000", "฿฿1", "1฿", "1.0,1", "-0.01", "1e2", "1.234", "90071992547409.92", "", "  "]) {
    await change("subtotal_baht", raw);
    await submit();
    expect(posts, raw).toEqual([]);
    expect(error("subtotal_baht")).toBeTruthy();
    expect(error("category")).toBe("");
  }
});

it("168: manual drafts accept zero and exact grouped baht through the safe limit", async () => {
  const { change, submit, posts } = await mount(<ExpensesPage />);
  const cases = [["0", 0], ["0.01", 1], ["2.34", 234], [" 1,250.50 ", 125050], ["฿90,071,992,547,409.91", Number.MAX_SAFE_INTEGER]] as const;
  for (const [raw] of cases) {
    await change("category", "Travel");
    await change("subtotal_baht", raw);
    await submit();
  }
  expect(posts).toEqual(cases.map(([, subtotal_satang]) => [expenses, { category: "Travel", subtotal_satang }]));
});

for (const [page, path, name, value, other, otherValue, limit] of [
  [<ClientsPage />, clients, "name", "Sample", "email", "sample@example.invalid", 200],
  [<ExpensesPage />, expenses, "category", "Travel", "subtotal_baht", "1,250.50", 120],
] as const) {
  it(path + " hides creation without the grant", async () => {
    const { form, posts } = await mount(page, "en", "member");
    expect(form).toBeUndefined();
    expect(posts).toEqual([]);
  });

  it(path + " enforces cleaned code-point limits and controls", async () => {
    const { posts, error, change, submit } = await mount(page);
    const max = "𐐀".repeat(limit);
    await change(other, otherValue);
    for (const bad of ["\uFEFF" + max, "A\tB", "a\x7fb", "\u0085", " \uFEFF "]) {
      await change(name, bad);
      await submit();
      expect(posts).toEqual([]);
      expect(error(name)).toBeTruthy();
    }
    await change(name, "\u0085" + max);
    if (path === clients) {
      const address = "a".repeat(50) + "@" + ("b".repeat(48) + ".").repeat(3) + "co";
      expect(address).toHaveLength(200);
      await change(other, address + "m");
      await submit();
      expect(posts).toEqual([]);
      expect(error(other)).toContain("200");
      await change(other, address);
    }
    await submit();
    expect(posts).toHaveLength(1);
  });

  it(path + " submits once before rerender, locks pending changes and permits retry after refusal", async () => {
    const { form, field, change, event, submit, posts, server } = await mount(page, "en");
    await change(name, value);
    await change(other, otherValue);
    let release!: (response: Response) => void;
    server.save = () => new Promise(resolve => { release = resolve; });
    const { onSubmit } = props(form);
    await act(async () => { onSubmit(event); onSubmit(event); });
    await settle();
    expect(posts).toHaveLength(1);
    await submit();
    expect(tags(form, "BUTTON")[0].hasAttribute("disabled")).toBe(true);
    expect(posts).toHaveLength(1);
    await act(async () => release(json({}, 403)));
    await settle();
    expect(form.textContent).toContain("Not saved");
    expect(props(field(name)).value).toBe(value);
    await change(name, "Corrected");
    expect(form.textContent).not.toContain("Not saved");
    await submit();
    expect(posts).toHaveLength(2);
    for (const input of [name, other]) {
      expect(field(input).hasAttribute("readOnly")).toBe(true);
      await change(input, "Unsent");
    }
    expect(props(field(name)).value).toBe("Corrected");
    expect(props(field(other)).value).toBe(otherValue);
    await act(async () => release(json({ item: { claim_no: "EXP-2" } })));
    await settle();
    for (const input of [name, other]) {
      expect(field(input).hasAttribute("readOnly")).toBe(false);
      expect(props(field(input)).value).toBe("");
    }
    expect(tags(form, "SPAN").filter(el => el.getAttribute("role") === "alert")).toHaveLength(0);
  });
}
