import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { afterEach, expect, it, vi } from "vitest";
import { AuthContext } from "../components/AuthGate";
import { I18nProvider } from "../lib/i18n";
import { DealsPage } from "../routes/commercial";
import { FakeDocument, FakeElement, type FakeNode, fire, settle } from "./fakeDom";

vi.mock("@tanstack/react-router", async original => ({
  ...(await original<typeof import("@tanstack/react-router")>()),
  useRouter: () => null,
}));

const stages = ["lead", "contacted", "discovery", "proposal", "negotiation", "won", "lost"];
const deals = "/api/v2/commercial/deals";
const reasons = "/api/v2/commercial/deal-lost-reasons";
const elements = (node: FakeNode): FakeElement[] =>
  node.childNodes.flatMap(c => c instanceof FakeElement ? [c, ...elements(c)] : []);
const tags = (node: FakeNode, tag: string) => elements(node).filter(e => e.tagName === tag);
const props = (node: FakeElement) =>
  (node as unknown as Record<string, Record<string, string>>)[Object.keys(node).find(k => k.startsWith("__reactProps$"))!];
const values = (select: FakeElement) => tags(select, "OPTION").map(o => props(o).value);
const change = (el: FakeElement, value: string) => fire(el, "onChange", { target: { value } });
let cleanup: () => void;
afterEach(async () => {
  await act(async () => cleanup());
  vi.unstubAllGlobals();
});

async function mount(locale: string, actions = ["create", "edit"], innerWidth = 1024) {
  const doc = new FakeDocument();
  const win = Object.assign(new EventTarget(), { document: doc, HTMLIFrameElement: class {}, setTimeout, clearTimeout,
    location: { search: "" }, innerWidth, scrollTo: vi.fn(), localStorage: { getItem: (k: string) => k === "obserp:locale" ? locale : null } });
  doc.defaultView = win;
  const requests: string[] = [];
  const fetch = async (url: string, init?: RequestInit) => {
    requests.push(`${init?.method ?? "GET"} ${url}`);
    const items = url === reasons ? [{ id: "r1", name: "No budget" }] : [
      { id: "d1", title: "Example", stage: "lead" }, { id: "d2", title: "Closed", stage: "lost" },
    ];
    return Response.json({ items });
  };
  for (const [key, value] of Object.entries({ window: win, document: doc, fetch, IS_REACT_ACT_ENVIRONMENT: true,
    HTMLElement: FakeElement, Element: FakeElement, ShadowRoot: class {} })) vi.stubGlobal(key, value);
  const { createRoot } = await import("react-dom/client");
  const node = doc.body.appendChild(doc.createElement("div"));
  const root = createRoot(node as unknown as Element);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  cleanup = () => { root.unmount(); client.clear(); };
  const permissions = ["deals:access", ...actions.map(a => `deals:${a}`)];
  await act(async () => root.render(<QueryClientProvider client={client}>
    <AuthContext.Provider value={{ ready: true, status: "authenticated", landing: false, clearLanding: vi.fn(), signOut: vi.fn(),
      session: { authenticated: true, role: "member", permissions } }}>
      <I18nProvider><DealsPage /></I18nProvider>
    </AuthContext.Provider>
  </QueryClientProvider>));
  await settle();
  const form = tags(node, "FORM")[0];
  const field = (name: string) => elements(form).find(el => props(el).name === name)!;
  const byId = (id: string | null) => elements(node).find(el => id && el.getAttribute("id") === id)!;
  const board = () => elements(node).find(e => e.getAttribute("class")?.includes("cl-kanban-grid"));
  const jumps = () => tags(node, "BUTTON").filter(b => b.hasAttribute("aria-controls"));
  const switchView = (name: RegExp) => fire(tags(node, "BUTTON").find(b => name.test(b.textContent))!, "onClick");
  return { doc, win, node, form, field, byId, board, jumps, switchView, requests };
}

for (const locale of ["th", "en"]) {
  const th = locale === "th";
  it(`77: keeps linked labels after input and preserves invalid focus and error links (${locale})`, async () => {
    const { doc, form, field, byId, requests } = await mount(locale);
    const labels = th ? ["ชื่อดีล", "ขั้นการขาย", "ผู้รับผิดชอบ", "มูลค่า (บาท)"]
      : ["Deal title", "Stage", "Owner name", "Value (baht, e.g. 5,000)"];
    const submit = () => fire(form, "onSubmit", { preventDefault() {}, currentTarget: { elements: { namedItem: field } } });
    await submit();
    expect(doc.activeElement).toBe(field("title"));
    for (const name of ["title", "owner_name", "value_baht"]) {
      expect(field(name).getAttribute("aria-required")).toBe("true");
      expect(byId(field(name).getAttribute("aria-describedby")).getAttribute("role")).toBe("alert");
    }
    await change(field("title"), "Sample");
    await submit();
    expect(doc.activeElement).toBe(field("owner_name"));
    await change(field("owner_name"), "Team");
    await change(field("value_baht"), "1.25");
    await change(field("stage"), "won");
    const fields = ["title", "stage", "owner_name", "value_baht"].map(field);
    expect(fields.map(f => props(f).value)).toEqual(["Sample", "won", "Team", "1.25"]);
    expect(tags(form, "LABEL").map(l => l.textContent)).toEqual(labels);
    tags(form, "LABEL").forEach((label, i) => expect(byId(label.getAttribute("for"))).toBe(fields[i]));
    expect(requests).toEqual([`GET ${deals}`]);
  });

  it(`77: distinguishes six create stages from seven moves and explains the reason and edit access (${locale})`, async () => {
    const { field, byId, board, requests } = await mount(locale);
    const stage = field("stage");
    expect(props(stage).value).toBe("proposal");
    expect(values(stage)).toEqual(stages.slice(0, -1));
    const move = tags(board()!, "SELECT")[0];
    expect(values(move)).toEqual(stages);
    const help = byId(stage.getAttribute("aria-describedby"));
    expect(help?.textContent).toMatch(th ? /แบบฟอร์มนี้.*ไม่ได้งาน.*เหตุผล.*สิทธิ์แก้ไข.*ดีลที่มีอยู่.*คัมบัง/ :
      /Lost.*reason.*this form.*edit access.*existing deal.*Kanban/i);
    await change(move, "lost");
    const reason = tags(board()!, "SELECT")[0];
    expect(reason.getAttribute("aria-label")).toBe(th ? "เหตุผลที่ไม่ได้งาน" : "Lost reason");
    expect(reason.textContent).toContain(th ? "ไม่มีงบประมาณ" : "No budget");
    await change(reason, "cancel");
    expect(values(tags(board()!, "SELECT")[0])).toEqual(stages);
    expect(requests).toEqual([`GET ${deals}`, `GET ${reasons}`]);
  });

  it(`77: top stage buttons move only the board at narrow, partial and full widths (${locale})`, async () => {
    const { node, board, jumps, byId, requests, win, doc, field } = await mount(locale);
    const grid = board()!;
    const cols = grid.childNodes.filter(c => c instanceof FakeElement);
    expect(cols).toHaveLength(7);
    const buttons = jumps();
    expect(buttons).toHaveLength(7);
    const group = buttons[0].parentNode as FakeElement;
    expect(group.getAttribute("role")).toBe("group");
    expect(byId(group.getAttribute("aria-labelledby")).textContent).toMatch(th ? /เลื่อน.*ขั้นการขาย/ : /jump to a stage/i);
    expect(elements(node).indexOf(buttons[6])).toBeLessThan(elements(node).indexOf(grid));
    expect(buttons[6].textContent).toBe(th ? "ไม่ได้งาน" : "Lost");
    expect(grid.getAttribute("class")).toContain("overflow-x-auto");
    expect(grid.getAttribute("class")).toContain("relative");
    await change(field("stage"), "negotiation");
    // The shim has no layout. Model a positioned flex row and the browser's scrollLeft clamp.
    let left = 0;
    let max = 0;
    Object.defineProperties(grid, {
      children: { value: cols },
      scrollLeft: { get: () => left, set: (v: number) => { left = Math.max(0, Math.min(max, v)); } },
    });
    const focus = cols.map(col => vi.spyOn(col, "focus"));
    for (const width of [264, 791, 1920]) {
      const stride = Math.max(240, (width - 60) / 7) + 10;
      max = Math.max(0, stride * 7 - 10 - width);
      cols.forEach((col, i) => Object.assign(col, { offsetLeft: i * stride }));
      for (const i of [6, 3, 0, 5, 2, 4, 1]) {
        const b = buttons[i];
        expect(b.getAttribute("type")).toBe("button");
        expect(b.hasAttribute("disabled")).toBe(false);
        expect(byId(b.getAttribute("aria-controls"))).toBe(cols[i]);
        expect(cols[i].getAttribute("aria-label")).toBe(b.textContent);
        expect(cols[i].getAttribute("tabindex")).toBe("-1");
        await fire(b, "onClick");
        expect(left).toBeCloseTo(Math.min(max, i * stride));
        expect(doc.activeElement).toBe(cols[i]);
        expect(focus[i].mock.calls.at(-1)).toEqual([{ preventScroll: true }]);
      }
    }
    expect(props(field("stage")).value).toBe("negotiation");
    expect(win.scrollTo).not.toHaveBeenCalled();
    expect(tags(node, "DIALOG")).toHaveLength(0);
    expect(requests).toEqual([`GET ${deals}`]);
  });
}

for (const actions of [[], ["create"], ["edit"]]) {
  it(`77: mobile defaults to table, board navigation stays independent of ${actions[0] ?? "read-only"} access`, async () => {
    const { node, form, board, jumps, switchView, requests } = await mount("en", actions, 390);
    expect(Boolean(form)).toBe(actions.includes("create"));
    expect(tags(node, "TABLE")).toHaveLength(1);
    expect(jumps()).toHaveLength(0);
    await switchView(/Kanban/);
    expect(tags(board()!, "SELECT")).toHaveLength(actions.includes("edit") ? 2 : 0);
    if (form) expect(form.textContent).toMatch(/edit access/);
    expect(jumps()).toHaveLength(7);
    await switchView(/Table/);
    expect(jumps()).toHaveLength(0);
    expect(board()).toBeUndefined();
    expect(tags(node, "TABLE")).toHaveLength(1);
    expect(requests).toEqual([`GET ${deals}`]);
  });
}
