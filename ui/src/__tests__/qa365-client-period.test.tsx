import { onlineManager, QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { afterEach, expect, it, vi } from "vitest";
import { AuthContext } from "../components/AuthGate";
import { I18nProvider } from "../lib/i18n";
import { ClientsPage } from "../routes/commercial";
import { FakeDocument, FakeElement, type FakeNode, fire, settle } from "./fakeDom";

const url = "/api/v2/commercial/clients?period=";
const all = url + "all";
const month = url + "this_month";
const customer = (name: string, amount?: string | null, period = "all") =>
  ({ id: name, name, email: name + "@example.invalid", lifetime_baht: amount, period });
type Items = Record<string, unknown>[];
const response = (items: Items, hasMore = false) => Response.json({ items, total: hasMore ? null : items.length, has_more: hasMore });
const elements = (node: FakeNode): FakeElement[] =>
  node.childNodes.flatMap(c => c instanceof FakeElement ? [c, ...elements(c)] : []);
const tags = (node: FakeNode, tag: string) => elements(node).filter(e => e.tagName === tag);

let cleanup: () => void;
afterEach(async () => {
  await act(async () => cleanup());
  onlineManager.setOnline(true);
  vi.unstubAllGlobals();
});

async function invalidate(client: QueryClient) {
  await act(async () => { void client.invalidateQueries({ queryKey: ["commercial", "clients"] }); });
  await settle();
}

async function mount(items: Items, monthly: Items = [], locale = "en", role = "owner") {
  const doc = new FakeDocument();
  const window = Object.assign(new EventTarget(), { document: doc, HTMLIFrameElement: class {}, setTimeout, clearTimeout,
    location: { search: "" }, localStorage: { getItem: (k: string) => k === "obserp:locale" ? locale : null } });
  doc.defaultView = window;
  const reads: string[] = [];
  const server = { read: async (path: string) => response(path === month ? monthly : items) };
  const fetch = (path: string, init?: RequestInit) => {
    reads.push(init?.method && init.method !== "GET" ? init.method + " " + path : path);
    return server.read(path);
  };
  for (const [key, value] of Object.entries({ window, document: doc, fetch, IS_REACT_ACT_ENVIRONMENT: true,
    HTMLElement: FakeElement, Element: FakeElement, ShadowRoot: class {} })) vi.stubGlobal(key, value);
  const { createRoot } = await import("react-dom/client");
  const node = doc.body.appendChild(doc.createElement("div"));
  const root = createRoot(node as unknown as Element);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const caches = [client];
  cleanup = () => { root.unmount(); caches.forEach(cache => cache.clear()); };
  // BranchWorkspace keys its provider by snapshot version and gives each a new cache.
  const render = async (role: string, ready = true, cache = client) => {
    if (!caches.includes(cache)) caches.push(cache);
    await act(async () => root.render(<QueryClientProvider key={caches.indexOf(cache)} client={cache}>
      <AuthContext.Provider value={{ ready, status: ready ? "authenticated" : "checking", landing: false,
        clearLanding: vi.fn(), signOut: vi.fn(), session: { authenticated: true, role, permissions: ["clients:access"] } }}>
        <I18nProvider><ClientsPage /></I18nProvider>
      </AuthContext.Provider>
    </QueryClientProvider>));
    await settle();
  };
  await render(role);
  const rows = () => tags(node, "TR").filter(e => e.hasAttribute("data-opens"));
  const cells = (i: number) => rows().map(row => tags(row, "TD")[i].textContent);
  const button = (label: string) => tags(node, "BUTTON").find(b => b.textContent === label)!;
  const th = locale === "th";
  const enter = async () => {
    const row = rows()[0];
    expect(row.getAttribute("tabindex")).toBe("0");
    const key = Object.keys(row).find(k => k.startsWith("__reactProps$"))!;
    const props = (row as unknown as Record<string, { onKeyDown: (e: unknown) => void }>)[key];
    const preventDefault = vi.fn();
    await act(async () => props.onKeyDown({ key: "Enter", target: row, currentTarget: row, preventDefault }));
    expect(preventDefault).toHaveBeenCalledOnce();
  };
  return { node, rows, cells, enter, render, button, reads, server, client,
    dialog: () => tags(node, "DIALOG")[0]?.textContent,
    sort: () => fire(tags(tags(node, "TH")[3], "BUTTON")[0], "onClick"),
    search: (value: string) => fire(tags(node, "INPUT")[0], "onChange", { target: { value } }),
    thisMonth: () => fire(button(th ? "เดือนนี้" : "This Month"), "onClick"),
    allPeriods: () => fire(button(th ? "ทั้งหมด" : "All Periods"), "onClick"),
  };
}

for (const locale of ["th", "en"]) {
  const th = locale === "th";
  it("33: partial results explain local search and sorting without another page " + locale, async () => {
    const { node, server, thisMonth, cells, sort, search, reads } = await mount([], [], locale);
    server.read = async () => response([customer("Pear", "90", "this_month"), customer("Fig", "8", "this_month")], true);
    await thisMonth();
    expect(node.textContent).toContain(th ? "เดือนที่สร้างลูกค้า" : "Client creation month");
    await sort();
    expect(cells(0)).toEqual(["Fig", "Pear"]);
    expect(node.textContent).toMatch(th ? /ค้นหา.*เรียง.*โหลด/ : /search.*sort.*loaded/i);
    await search("Unseen");
    expect(cells(0)).toEqual([]);
    expect(node.textContent).toMatch(th ? /ไม่พบ.*โหลด/ : /no match.*loaded/i);
    expect(node.textContent).not.toMatch(/No clients match your search|ไม่พบลูกค้าที่ตรงกับคำค้นหา/);
    expect(reads).toEqual([all, month]);
  });

  it("34: paused first read waits for reconnect without implying an empty list " + locale, async () => {
    onlineManager.setOnline(false);
    const { node, reads, cells } = await mount([customer("Willow")], [], locale);
    expect(reads).toEqual([]);
    expect(node.textContent).toMatch(th ? /ออฟไลน์.*เชื่อมต่อ/ : /offline.*reconnect/i);
    expect(node.textContent).not.toMatch(/Loading|No records|กำลังโหลด|ยังไม่มีข้อมูล/i);
    await act(async () => onlineManager.setOnline(true));
    await settle();
    expect(cells(0)).toEqual(["Willow"]);
    expect(node.textContent).not.toMatch(/ออฟไลน์|offline/i);
    expect(reads).toEqual([all]);
  });

  it("34: cached paused month is marked stale until reconnect " + locale, async () => {
    const current = customer("Aspen", "2", "this_month");
    const { node, reads, cells, client, server, thisMonth, dialog, enter } = await mount([customer("Other")], [current], locale);
    await thisMonth();
    await enter();
    await act(async () => onlineManager.setOnline(false));
    await invalidate(client);
    expect(cells(0)).toEqual(["Aspen"]);
    expect(node.textContent).toMatch(th ? /ออฟไลน์.*อาจไม่เป็นปัจจุบัน/ : /offline.*out of date/i);
    expect(dialog()).toMatch(th ? /ออฟไลน์.*อาจไม่เป็นปัจจุบัน/ : /offline.*out of date/i);
    expect(node.textContent).not.toMatch(/Loading|กำลังโหลด|Other/);
    expect(reads).toEqual([all, month]);
    server.read = async () => response([customer("Newer", "4", "this_month"), customer("Virtual")]);
    await act(async () => onlineManager.setOnline(true));
    await settle();
    expect(cells(0)).toEqual(["Newer"]);
    expect(dialog()).toBeUndefined();
    expect(node.textContent).not.toMatch(/ออฟไลน์|offline|Virtual|Aspen/i);
    expect(reads).toEqual([all, month, month]);
  });

  it("34: same-scope refresh preserves the table and valid detail until the row changes " + locale, async () => {
    const data = [customer("Amber", "13.01"), customer("Blue", "5")];
    const { node, client, server, search, cells, dialog, enter, reads } = await mount(data, [], locale);
    const table = tags(node, "TABLE")[0];
    await enter();
    await search("Am");
    await search("Amb");
    expect(tags(node, "TABLE")[0] === table).toBe(true);
    expect(dialog()).toContain("Amber");
    let finish!: (res: Response) => void;
    server.read = () => new Promise(resolve => { finish = resolve; });
    await invalidate(client);
    expect(cells(0)).toEqual(["Amber"]);
    expect(dialog()).toContain("฿13.01");
    expect(node.textContent).toMatch(th ? /กำลังอัปเดต.*อาจไม่เป็นปัจจุบัน/ : /refreshing.*out of date/i);
    expect(dialog()).toMatch(th ? /กำลังอัปเดต.*อาจไม่เป็นปัจจุบัน/ : /refreshing.*out of date/i);
    finish(response(data));
    await settle();
    expect(tags(node, "TABLE")[0] === table).toBe(true);
    expect(dialog()).toContain("฿13.01");
    expect(node.textContent).not.toMatch(/กำลังอัปเดต|refreshing/i);
    await invalidate(client);
    finish(response([customer("Amber", "13.02"), data[1]]));
    await settle();
    expect(dialog()).toBeUndefined();
    expect(cells(3)).toEqual(["฿13.02"]);
    await search("");
    expect(cells(0)).toEqual(["Amber", "Blue"]);
    expect(reads).toEqual([all, all, all]);
  });

  it("33: sorts the six displayed amounts numerically in both directions " + locale, async () => {
    const amounts = ["0.00", "0.00", "240000.00", "320000.00", "480000.00", "96000.00"];
    const { node, cells, sort, reads } = await mount(amounts.map((a, i) => customer("C" + i, a)), [], locale);
    const expected = ["฿0.00", "฿0.00", "฿96,000.00", "฿240,000.00", "฿320,000.00", "฿480,000.00"];
    await sort();
    expect.soft(cells(3)).toEqual(expected);
    expect.soft(tags(node, "TH")[3].getAttribute("aria-sort")).toBe("ascending");
    await sort();
    expect.soft(cells(3)).toEqual(expected.reverse());
    expect(tags(node, "TH")[3].getAttribute("aria-sort")).toBe("descending");
    expect(reads).toEqual([all]);
  });

  it("33: visible fields only in search and keyboard details, even after permissions change " + locale, async () => {
    const data = [{ ...customer("Aurora", "96000.25"), lifetime_satang: 9600025, phone: "private-phone" }, customer("Birch", "0.00")];
    const { node, search, cells, dialog, enter, render, reads, sort } = await mount(data, [], locale, "admin");
    await sort();
    expect(cells(0)).toEqual(["Birch", "Aurora"]);
    await search("private-phone");
    expect(cells(0)).toEqual([]);
    await search("9600025");
    expect(cells(0)).toEqual([]);
    await search("96,000.25");
    expect(cells(0)).toEqual(["Aurora"]);
    await enter();
    expect(dialog()).toContain("฿96,000.25");
    expect(dialog()).not.toContain("private-phone");
    await render("member");
    expect(dialog()).toBeUndefined();
    expect(cells(0)).toEqual([]);
    expect(node.textContent).not.toMatch(/ยอดซื้อสะสม|Lifetime Value|96,000/);
    await search("");
    expect(cells(0)).toEqual(["Aurora", "Birch"]);
    expect(node.textContent).toMatch(th ? /Enter.*รายละเอียด/ : /Enter.*details/i);
    await enter();
    expect(dialog()).toContain("Aurora@example.invalid");
    expect(dialog()).not.toMatch(/ยอดซื้อสะสม|Lifetime Value|96,000|private-phone/);
    expect(reads).toEqual([all]);
  });

  it("34: virtual all response is unavailable, with a return to all periods " + locale, async () => {
    const data = [customer("Pine", "320000.00"), customer("Cedar", "96000.00")];
    const { node, thisMonth, cells, button, reads, search } = await mount(data, data, locale);
    await search("Pine");
    await thisMonth();
    expect(cells(0)).toEqual([]);
    expect(node.textContent).not.toMatch(/Pine|Cedar|320,000|96,000/);
    expect(node.textContent).toMatch(th ? /ไม่สามารถ.*เดือนนี้/ : /cannot.*this month/i);
    expect(button(th ? "เดือนนี้" : "This Month").getAttribute("aria-pressed")).toBe("true");
    await fire(button(th ? "กลับไปดูทุกงวด" : "View all periods"), "onClick");
    expect(button(th ? "ทั้งหมด" : "All Periods").getAttribute("aria-pressed")).toBe("true");
    expect(cells(0)).toEqual(["Pine"]);
    await search("");
    expect(cells(0)).toEqual(["Pine", "Cedar"]);
    expect(reads).toEqual([all, month]);
  });

  it("34: genuine month labels preserve lifetime, with search, clear and cached period switches " + locale, async () => {
    const current = customer("Maple", "240000.01", "this_month");
    const data = [customer("Olive", "320000.00", "last_month"), current];
    const { node, thisMonth, allPeriods, cells, dialog, enter, reads, search } = await mount(data, [current], locale);
    await thisMonth();
    expect(cells(0)).toEqual(["Maple"]);
    expect(cells(2)).toEqual([th ? "เดือนนี้" : "This month"]);
    expect(cells(3)).toEqual(["฿240,000.01"]);
    expect(node.textContent).not.toMatch(/ไม่สามารถ|cannot/i);
    await search("Olive");
    expect(cells(0)).toEqual([]);
    expect(node.textContent).toContain(th ? "ไม่พบลูกค้า" : "No clients match");
    await search("");
    await enter();
    expect(dialog()).toContain("฿240,000.01");
    await allPeriods();
    expect(dialog()).toBeUndefined();
    expect(cells(0)).toEqual(["Olive", "Maple"]);
    await thisMonth();
    expect(dialog()).toBeUndefined();
    expect(reads).toEqual([all, month]);
  });

  it("34: mixed labels show only confirmed month rows and disclose exclusions " + locale, async () => {
    const mixed = [customer("Other", "3", "last_month"), customer("Virtual", "1"), { name: "Missing" },
      customer("Current", "2.50", "this_month")];
    const { node, thisMonth, cells, search, reads } = await mount(mixed, mixed, locale);
    await thisMonth();
    expect(cells(0)).toEqual(["Current"]);
    expect(node.textContent).toMatch(th ? /เฉพาะ.*เดือนนี้/ : /only.*this month/i);
    await search("Other");
    expect(cells(0)).toEqual([]);
    await search("");
    expect(cells(0)).toEqual(["Current"]);
    expect(reads).toEqual([all, month]);
  });
}

it("33: exact satang above safe integers, ties, signed amounts and missing last in either direction", async () => {
  const { cells, sort, search } = await mount([
    { ...customer("Absent"), lifetime_satang: 123 }, customer("Larger", "92233720368547758.07"),
    customer("Smaller", "92233720368547758.06"), customer("Zero", "0"), customer("First", "1.2"),
    customer("Second", "1.20"), customer("Credit", "-0.01"), customer("Null", null), customer("Empty", ""),
    customer("One", "1.19"), customer("Two", "1.21"),
  ]);
  await sort();
  expect(cells(0)).toEqual(["Credit", "Zero", "One", "First", "Second", "Two", "Smaller", "Larger", "Absent", "Null", "Empty"]);
  expect(cells(3).slice(-3)).toEqual(["—", "—", "—"]);
  await sort();
  expect(cells(0)).toEqual(["Larger", "Smaller", "Two", "First", "Second", "One", "Zero", "Credit", "Absent", "Null", "Empty"]);
  await search("฿0.00");
  expect(cells(0)).toEqual(["Zero"]);
  await search("—");
  expect(cells(0)).toEqual(["Absent", "Null", "Empty"]);
});

it("33: Shift-sort uses name to break ties and keeps missing values last both ways", async () => {
  const { node, cells, sort } = await mount([
    customer("Zulu"), customer("Pear", "80"), customer("Fig", "80.00"), customer("Birch", "7"), customer("Ash", null),
  ]);
  await sort();
  await fire(tags(tags(node, "TH")[0], "BUTTON")[0], "onClick", { shiftKey: true });
  expect(cells(0)).toEqual(["Birch", "Fig", "Pear", "Ash", "Zulu"]);
  await fire(tags(tags(node, "TH")[3], "BUTTON")[0], "onClick", { shiftKey: true });
  expect(cells(0)).toEqual(["Fig", "Pear", "Birch", "Ash", "Zulu"]);
});

for (const nextRole of ["owner", "member"]) {
  it("34: a fresh workspace cannot inherit an old refresh or detail as " + nextRole, async () => {
    const { node, dialog, cells, enter, server, client, render, reads } = await mount([customer("Prior", "123.00")]);
    await enter();
    let finish!: (res: Response) => void;
    server.read = () => new Promise(resolve => { finish = resolve; });
    await invalidate(client);
    let next!: (res: Response) => void;
    server.read = () => new Promise(resolve => { next = resolve; });
    await render(nextRole, true, new QueryClient());
    expect(dialog()).toBeUndefined();
    expect(node.textContent).toContain("Loading");
    expect(node.textContent).not.toMatch(/Prior|123\.00/);
    finish(response([customer("Late", "999.00")]));
    await settle();
    expect(cells(0)).toEqual([]);
    next(response([customer("Here", "5.00")]));
    await settle();
    expect(cells(0)).toEqual(["Here"]);
    expect(node.textContent).not.toMatch(/Late|Prior|123\.00|999\.00/);
    await enter();
    if (nextRole === "member") expect(node.textContent).not.toMatch(/Lifetime Value|5\.00/);
    else expect(dialog()).toContain("฿5.00");
    expect(reads).toEqual([all, all, all]);
  });
}

it("34: switching back to a stale period paints its own cache and drops excluded details", async () => {
  const current = customer("Spruce", "12.35", "this_month");
  const { node, thisMonth, allPeriods, enter, client, server, cells, dialog, reads } =
    await mount([customer("Acacia")], [current]);
  await thisMonth();
  await allPeriods();
  await enter();
  await client.invalidateQueries({ queryKey: ["commercial", "clients", "this_month"] });
  let finish!: (res: Response) => void;
  server.read = () => new Promise(resolve => { finish = resolve; });
  await thisMonth();
  expect(dialog()).toBeUndefined();
  expect(cells(0)).toEqual(["Spruce"]);
  expect(node.textContent).toContain("Refreshing");
  await enter();
  finish(response([{ ...current, period: "all" }]));
  await settle();
  expect(dialog()).toBeUndefined();
  expect(cells(0)).toEqual([]);
  expect(node.textContent).toMatch(/cannot.*this month/i);
  expect(node.textContent).not.toMatch(/Acacia|Spruce|12\.35|Refreshing/);
  expect(reads).toEqual([all, month, month]);
});

it("33: a row click opens only its visible fields and search clears the prior detail", async () => {
  const { rows, dialog, search, reads } = await mount([customer("Found", "21.20"), customer("Next")], [], "en", "member");
  await fire(rows()[0], "onClick", { target: { closest: () => null } });
  expect(dialog()).toContain("Found");
  expect(dialog()).not.toMatch(/21\.20|Lifetime Value/);
  await search("Next");
  expect(dialog()).toBeUndefined();
  await search("");
  expect(dialog()).toBeUndefined();
  expect(reads).toEqual([all]);
});

it("34: absent labels are unconfirmed even without an all label", async () => {
  const { node, thisMonth, cells } = await mount([], [{ name: "Missing" }, { name: "Blank", period: "" }, { name: "Null", period: null }]);
  await thisMonth();
  expect(cells(0)).toEqual([]);
  expect(node.textContent).toMatch(/cannot.*this month/i);
});

it("34: a successful empty response keeps the normal empty state", async () => {
  const { node, thisMonth, reads } = await mount([customer("Before")]);
  await thisMonth();
  expect(node.textContent).toContain("No records yet");
  expect(node.textContent).not.toMatch(/cannot|Before|Failed/i);
  expect(reads).toEqual([all, month]);
});

it("34: pending, failed and retried month reads never reopen old details", async () => {
  const { node, thisMonth, enter, dialog, server, reads, button, cells, render, client } = await mount([customer("Old")]);
  await enter();
  let finish!: (res: Response) => void;
  server.read = () => new Promise(resolve => { finish = resolve; });
  await thisMonth();
  expect(node.textContent).toContain("Loading");
  expect(dialog()).toBeUndefined();
  expect(node.textContent).not.toMatch(/Old|cannot|No records/i);
  finish(new Response("private-error", { status: 500 }));
  await settle();
  expect(node.textContent).toContain("Failed to load");
  expect(node.textContent).not.toMatch(/private-error|cannot|No records/i);
  server.read = async () => response([customer("Refreshed", "23.00", "this_month")]);
  await fire(button("Retry"), "onClick");
  expect(cells(0)).toEqual(["Refreshed"]);
  await enter();
  await render("owner", false);
  expect(dialog()).toBeUndefined();
  expect(node.textContent).not.toContain("Refreshed");
  await render("owner");
  expect(dialog()).toBeUndefined();
  await enter();
  server.read = () => new Promise(resolve => { finish = resolve; });
  await act(async () => { void client.invalidateQueries({ queryKey: ["commercial", "clients"] }); });
  await settle();
  expect(cells(0)).toEqual(["Refreshed"]);
  expect(dialog()).toContain("฿23.00");
  expect(node.textContent).toMatch(/refreshing.*out of date/i);
  finish(new Response(null, { status: 503 }));
  await settle();
  expect(node.textContent).toContain("Failed to load");
  expect(node.textContent).not.toMatch(/Refreshed|23\.00|refreshing/i);
  expect(dialog()).toBeUndefined();
  expect(reads).toEqual([all, month, month, month]);
  server.read = () => new Promise(resolve => { finish = resolve; });
  await fire(button("Retry"), "onClick");
  expect(node.textContent).toContain("Loading");
  expect(node.textContent).not.toMatch(/Refreshed|23\.00|Failed to load/);
  finish(response([customer("Recovered", "24.00", "this_month")]));
  await settle();
  expect(cells(0)).toEqual(["Recovered"]);
  expect(dialog()).toBeUndefined();
  expect(reads).toEqual([all, month, month, month, month]);
});
