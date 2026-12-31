import { readdirSync, readFileSync } from "node:fs";
import { QueryClient, QueryClientProvider, QueryObserver } from "@tanstack/react-query";
import { act, createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it, vi } from "vitest";
import { AuthContext } from "../components/AuthGate";
import { buildAccess } from "../lib/access";
import { fetchJSON, HttpError } from "../lib/api";
import { fetchAiApprovals } from "../lib/erpSuiteApi";
import { OFFICE_ZONES, type DepartmentId } from "../lib/office-world";
import { FLOWS, HOPS, flowsAsked, PARKING, RECEIPT, SOURCES, currentFlows, flowFigures, TRANSFER, activity, describeFigure, figuresOf, readable, sceneCounts, useFlows, useZoneFigures, sceneFacts, type Activity, type Figure, type FigureId, type Figures, type Flow, type Shelf } from "../components/three/figures";
import { COMPANY_BAYS, COMPANY_CAPACITY, companyParts, companyPlaceOf, companyWalkers } from "../components/three/company/build";
import { arc, flowMovers, flowTrails } from "../components/three/shared/flows";
import { along, moverClock, travelled, type Mover } from "../components/three/shared/Movers";
import { stride } from "../components/three/shared/people";
import { C, type Vec3 } from "../components/three/office/furniture";
import { fitSign, signStart } from "../components/three/label-layout";
import { FakeDocument } from "./fakeDom";

vi.mock("../lib/api", async (original) => ({ ...(await original<typeof import("../lib/api")>()), fetchJSON: vi.fn() }));
vi.mock("../lib/erpSuiteApi", async (original) => ({ ...(await original<typeof import("../lib/erpSuiteApi")>()), fetchAiApprovals: vi.fn() }));

const at = new Date(2026, 11, 6, 18, 42).getTime();
const fig = (count: number, extra: Partial<Figure> = {}): Figure => ({ count, at, ...extra });
const page = (rows: Record<string, unknown>[], total: number | null = null, more = false) => ({ items: rows, total, has_more: more, org_id: "org-1" });
const statuses = (...list: string[]) => page(list.map((status) => ({ status })));

/** One reply per list, with rows the figure must skip, and the count each figure must read from it. */
const REPLIES: Record<string, unknown> = {
  "/api/v2/finance/overview": { snapshot: { unpaid_invoice_count: "3" } },
  "/api/v2/finance/expenses": statuses("submitted", "approved", "pending", "draft"),
  "/api/v2/commercial/pos": page([{}, {}, {}]),
  "/api/v2/finance/purchases": statuses("sent", "received", "confirmed", "draft"),
  "/api/v2/ops/requisitions": statuses("pending", "approved"),
  "/api/v2/ops/hr": page([{}, {}], 14, true),
  "/api/v2/ops/payroll": statuses("draft", "posted", "approved"),
  "/api/v2/commercial/inbox/overview": { threads: [{ status: "open", unread: true }, { status: "closed", unread: false }, { status: "open" }] },
  "/api/v2/ai/home": { ocr_pending: 4, edge: { linked_devices: 3 }, data_factory: { documents: 169, chunks: 203 } },
  "/api/v2/data-factory/runs": {
    runs: [
      { status: "imported", counts: { cleaned: 120 } },
      { status: "reverted", reverted_at: "2026-12-07T09:00:00Z", counts: { cleaned: 40 } },
      { status: "approved", counts: { cleaned: 15 } },
    ],
  },
  "/api/v2/ai/data-factory/graph/stats": { stats: { total_nodes: 30, total_edges: 50 } },
  "/api/v2/ops/plans": { plans: [{}, {}, {}] },
  "/api/v2/ai/data-factory/overview": { sources_count: 2, messages: 1234, updated_at: "2026-12-06T11:42:00Z" },
  "/api/v2/ai/data-factory/tasks": { tasks: [{ status: "running" }, { status: "paused" }, { status: "running" }, { status: "failed" }] },
  "/api/v2/ops/settings": { jobs: { count: 1 }, sections: { stale: { count: 2 }, blocked: { count: 0 } } },
  "/api/v2/ops/inventory": page([
    { warehouse_code: "MAIN", warehouse_name: "คลังหลัก", qty_on_hand: "240", under_reorder: false, near_expiry: true },
    { warehouse_code: "CENTRAL", warehouse_name: "คลังกลาง", qty_on_hand: 50, under_reorder: false, near_expiry: false },
    { warehouse_code: "MAIN", warehouse_name: "คลังหลัก", qty_on_hand: 3, under_reorder: true, near_expiry: false },
    { warehouse_code: "MAIN", warehouse_name: "คลังหลัก", qty_on_hand: 0, under_reorder: true, near_expiry: false },
    { warehouse_code: "SPARE", warehouse_name: "คลังอะไหล่", qty_on_hand: 22, under_reorder: true, near_expiry: false },
    { warehouse_code: "MAIN", warehouse_name: "คลังหลัก", qty_on_hand: 12, under_reorder: false, near_expiry: false, expired: true },
    { warehouse_code: "BRANCH-00001", warehouse_name: "คลังสาขา", qty_on_hand: 9, under_reorder: false, near_expiry: false },
  ]),
};
const COUNTS: Record<Exclude<FigureId, `flows.${DepartmentId}`>, number> = {
  inventory: 7, accounting: 3, claims: 2, clinic: 3, purchasing: 2, requisitions: 1, people: 14, payroll: 2,
  crm: 2, documents: 4, projects: 3, assistant: 1, factory: 3, devices: 3, training: 2, knowledge: 169, graph: 30, tasks: 2, settings: 3,
};
const ZONES = Object.keys(OFFICE_ZONES).filter((id) => id !== "overview") as DepartmentId[];
/** A stock line's shelf: anything on hand, below its reorder minimum, a lot expiring soon, an expired lot. */
const line = (onHand: boolean, reorder = false, expiry = false, expired = false): Shelf => ({ onHand, reorder, expired, expiry });
/** The people drawn for a counted list: everyone but department staff. */
const counted = (a: Activity) => companyWalkers(a).filter((w) => w.group !== "staff");
/** What a set of stock lines adds to the warehouse. */
const stocked = (shelves: Shelf[]) => companyParts({ ...activity({}), shelves });

describe("live figures drive the campus", () => {

  it("draws nothing without figures: no people, items, cars or flows are invented", () => {
    expect(activity({})).toEqual({ cars: 0, trucks: 0, runs: [], drawn: {}, staffed: [], staff: [], shelves: [], flows: [] });
    const { boxes, rounds, leaves, glow } = companyParts(activity({}));
    expect([boxes, rounds, leaves, glow]).toEqual([[], [], [], []]);
    expect(companyWalkers(activity({}))).toEqual([]);
    expect(flowMovers(activity({}))).toEqual([]);
    // Open rooms with no figures hold no counted person and no counted thing.
    expect(counted(activity({}, ZONES))).toEqual([]);
    expect(companyParts(activity({}, ZONES)).boxes).toEqual([]);
  });

  it("reads each figure from the rows of the list its click opens", async () => {
    vi.mocked(fetchJSON).mockImplementation(async (url: string) => REPLIES[url] as never);
    vi.mocked(fetchAiApprovals).mockResolvedValue({ source: "live", data: { items: [{ status: "PENDING_APPROVAL" }, { status: "APPROVED" }] } } as never);
    const read: Partial<Record<FigureId, number>> = {};
    for (const source of SOURCES) read[source.id] = (await source.read()).count;
    expect(read).toEqual(COUNTS);
    // A department's own figure counts the page its click opens; second lists open theirs from their people or items.
    for (const zone of ZONES) expect(SOURCES.find((source) => source.id === zone)?.route).toBe(OFFICE_ZONES[zone].route);
    // Sample rows from a server that is down are not a live figure.
    vi.mocked(fetchAiApprovals).mockResolvedValue({ source: "fixture", data: { items: [{ status: "PENDING_APPROVAL" }] } } as never);
    await expect(SOURCES.find((source) => source.id === "assistant")!.read()).rejects.toThrow();
  });

  it("draws one person or item per row, the same number the card says", () => {
    const figures: Figures = {};
    for (const [id, count] of Object.entries(COUNTS)) figures[id as FigureId] = fig(count);
    figures.inventory = fig(COUNTS.inventory, { shelves: Array<Shelf>(COUNTS.inventory).fill(line(true)) });
    figures.factory = fig(COUNTS.factory, { runs: (["imported", "approved", "reverted"] as const).map((state) => ({ id: state, state, rows: 1 })) });
    const a = activity(figures, ZONES);
    expect(a.shelves).toHaveLength(COUNTS.inventory);
    expect(stocked(a.shelves).boxes.length).toBe(COUNTS.inventory * stocked([line(true)]).boxes.length);
    // One lit rack per import run, and nothing else counted is lit but the vehicles' own lamps.
    const lit = (figures: Figures) => companyParts(activity(figures)).glow.length;
    expect(lit({ factory: figures.factory })).toBe(COUNTS.factory);
    const people = companyWalkers(a);
    for (const id of ["purchasing", "requisitions", "claims", "crm", "assistant", "tasks", "clinic"] as const) {
      expect(people.filter((w) => w.group === id), id).toHaveLength(COUNTS[id]);
      expect(a.drawn[id], id).toBe(COUNTS[id]);
    }
    // HR's label keeps its staff count; nobody is drawn for it.
    expect(a.drawn.people).toBeUndefined();
    expect(describeFigure("clinic", figures.clinic!, "หน้าร้าน", true).text).toBe("รายการขายหน้าร้าน 3 รายการ");
    expect(describeFigure("requisitions", figures.requisitions!, "Purchasing", false).text).toBe("1 requisitions to approve");
    expect(a).toMatchObject({ cars: 2, trucks: 2 });
  });

  it("draws a warehouse bay per stock line, stacked when anything is on hand, tagged red below the minimum or expired, yellow near expiry", async () => {
    const warehouse = SOURCES.find((source) => source.id === "inventory")!;
    vi.mocked(fetchJSON).mockImplementation(async (url: string) => REPLIES[url] as never);
    expect(await warehouse.read()).toMatchObject({
      count: 7, items: 3, expired: 1, expiring: 1,
      shelves: [line(true, false, true), line(true), line(true, true), line(false, true), line(true, true), line(true, false, false, true), line(true)],
    });
    // Lines needing action come first (nothing on hand, a red tag, a yellow tag), so the cap never hides them.
    const flagged = [line(true, false, true), line(true, false, false, true), line(true, true), line(false, true)];
    const many = fig(14, { items: 2, expired: 1, expiring: 1, shelves: [...Array<Shelf>(10).fill(line(true)), ...flagged] });
    const shown = activity({ inventory: many }).shelves;
    expect(shown).toEqual([flagged[3], flagged[1], flagged[2], flagged[0], ...Array<Shelf>(8).fill(line(true))]);
    // Each line has a bay of its own.
    const bays = stocked(Array<Shelf>(12).fill(line(true))).boxes.map(({ at: [x, , z] }) => `${x},${z}`);
    expect(new Set(bays).size).toBe(COMPANY_CAPACITY.inventory);
    expect(describeFigure("inventory", many, "คลังสินค้า", true).text).toBe(
      "สินค้าคงคลัง 14 รายการ · ต่ำกว่าจุดสั่งซื้อ 2 · หมดอายุแล้ว 1 · ใกล้หมดอายุ 1 · หมดสต็อก 1 · ในภาพ 12 +2 · ชั้นวางบอกสถานะ ไม่ใช่จำนวน",
    );
    // A server without the flags (before #1010) gives no such counts, not zeros, and no tags.
    vi.mocked(fetchJSON).mockResolvedValueOnce(page([{ warehouse_code: "MAIN", qty_on_hand: 5 }]) as never);
    const before = await warehouse.read();
    expect(before).toMatchObject({ count: 1, items: undefined, expired: undefined, expiring: undefined, shelves: [line(true)] });
    expect(before.stores).toBeUndefined();
    expect(describeFigure("inventory", { ...before, at }, "Warehouse", false).text).toBe("Stock: 1 stock lines · shelves show status, not quantity");
    // Cartons stand only where something is on hand; the fill never says how much.
    const cartons = (shelf: Shelf) => stocked([shelf]).boxes.length;
    expect(cartons(line(false, true))).toBe(0);
    expect(cartons(line(true))).toBeGreaterThan(0);
    expect(cartons(line(true, true))).toBe(cartons(line(true)));
    // One lit tag per line needing action, none for a line that needs none: red below the minimum or with an expired lot,
    // yellow when a lot only nears its expiry.
    const tags = (shelf: Shelf) => stocked([shelf]).glow.map((g) => g.color);
    const red = "#E0574F";
    expect([line(true), line(false), line(true, true), line(true, false, false, true), line(true, true, false, true), line(true, false, true), line(true, true, true)].map(tags))
      .toEqual([[], [], [red], [red], [red], [C.gold], [red]]);
  });

  it("makes no shortage claim for a stock line whose quantity is unknown: no out-of-stock words, no tag, no place ahead of the others", async () => {
    const warehouse = SOURCES.find((source) => source.id === "inventory")!;
    const unknown = [{ warehouse_code: "MAIN", qty_on_hand: null, under_reorder: false, near_expiry: false }, { warehouse_code: "MAIN", under_reorder: false, near_expiry: false }];
    vi.mocked(fetchJSON).mockResolvedValueOnce(page(unknown) as never);
    const read = await warehouse.read();
    expect(read.shelves).toHaveLength(2);
    expect(read.shelves!.filter((s) => s.onHand === false)).toEqual([]);
    expect(describeFigure("inventory", { ...read, at }, "คลังสินค้า", true).text).not.toContain("หมดสต็อก");
    expect(describeFigure("inventory", { ...read, at }, "Warehouse", false).text).not.toContain("out of stock");
    expect(stocked(read.shelves!).glow).toEqual([]);
    const mixed = fig(3, { shelves: [line(true), read.shelves![0], line(false)] });
    expect(activity({ inventory: mixed }).shelves).toEqual([line(false), line(true), read.shelves![0]]);
  });

  it("holds every store's stock lines in the one warehouse, from one request, its card naming each store", async () => {
    vi.mocked(fetchJSON).mockClear();
    vi.mocked(fetchJSON).mockImplementation(async (url: string) => REPLIES[url] as never);
    const warehouse = SOURCES.find((source) => source.id === "inventory")!;
    const read = await warehouse.read();
    expect(vi.mocked(fetchJSON).mock.calls.filter(([url]) => url === "/api/v2/ops/inventory")).toHaveLength(1);
    expect(read).toMatchObject({ count: 7, stores: ["คลังหลัก", "คลังกลาง", "คลังอะไหล่", "คลังสาขา"] });
    expect(warehouse.route).toBe("/inventory");
    expect(figuresOf("inventory")).toEqual(["inventory", "flows.inventory"]);
    expect(figuresOf("purchasing")).toEqual(["purchasing", "requisitions", "flows.purchasing"]);
    expect(describeFigure("inventory", { ...read, at }, "คลังสินค้า", true)).toEqual({
      text: "คลังหลักและคลังกลางและคลังอะไหล่และคลังสาขา 7 รายการ · ต่ำกว่าจุดสั่งซื้อ 3 · หมดอายุแล้ว 1 · ใกล้หมดอายุ 1 · หมดสต็อก 1 · ชั้นวางบอกสถานะ ไม่ใช่จำนวน",
      source: "จาก คลังสินค้า · อัปเดต 18:42",
    });
    const a = activity({ inventory: { ...read, at } }, ZONES);
    expect(a.shelves).toHaveLength(7);
    expect(a.shelves.slice(0, 5)).toEqual([line(false, true), line(true, true), line(true, true), line(true, false, false, true), line(true, false, true)]);
  });

  it("draws nobody as counted from room availability alone: absent, empty, expired or revoked HR data leaves only the staff at rest", async () => {
    // Without a list the campus keeps two staff at rest in each room the viewer may open, standing still, and no one else;
    // a room that is not open has nobody.
    const rest = ZONES.flatMap((zone) => [[zone, "staff", true], [zone, "staff", true]]);
    const seen = (figures: Figures, zones = ZONES) => companyWalkers(activity(figures, zones)).map((w) => [w.zone, w.group, w.from === w.to && !w.load]);
    // Absent: every room open, no HR figure.
    expect(seen({})).toEqual(rest);
    expect(seen({}, [])).toEqual([]);
    expect(seen({}, ["crm"])).toEqual(rest.filter(([zone]) => zone === "crm"));
    // Empty: the HR list answered with no rows.
    expect(seen({ people: fig(0, { staff: [] }) })).toEqual(rest);
    expect(seen({ people: fig(0, { staff: [] }) }, [])).toEqual([]);
    // Expired: every row's contract has ended, so the read keeps nobody to draw while the card still counts the list.
    vi.mocked(fetchJSON).mockResolvedValue(page([{ department: "Warehouse", title: "Store keeper", contract_ended: true }, { department: "Finance", title: "Clerk", contract_end: "2020-01-31" }], 2) as never);
    const expired = await SOURCES.find((source) => source.id === "people")!.read();
    expect(expired).toMatchObject({ count: 2, staff: [] });
    expect(seen({ people: { ...expired, at } })).toEqual(rest);
    expect(seen({ people: { ...expired, at } }, [])).toEqual([]);
    // Revoked: once the server no longer says the viewer holds an HR role, the HR list is not read at all.
    const hr = SOURCES.findIndex((source) => source.id === "people");
    expect(readable(buildAccess({ role: "owner" }), undefined, true)[hr]).toBe(true);
    expect(readable(buildAccess({ role: "owner" }), undefined, false)[hr]).toBe(false);
    // Revoked by an error: a refused flows refetch (a 403) keeps the last good reply in the query cache, and that cached
    // hr_role must not keep the HR list enabled or its cached staff on show.
    const client = new QueryClient();
    client.setQueryData(["scene-flows"], { window_days: 7, cap: 0, hr_role: true, flows: [] });
    client.setQueryData(["scene-figure", "people"], { count: 1, staff: [{ department: "Warehouse", position: "Store keeper" }] });
    const shown = () => {
      let figures: Figures = {};
      const Probe = () => ((figures = useZoneFigures()), null);
      const session = { authenticated: true, email: "owner@example.com", role: "owner", roles: ["owner"], permissions: [] };
      renderToStaticMarkup(createElement(QueryClientProvider, { client }, createElement(AuthContext.Provider, { value: { status: "authenticated", ready: true, session, signOut: async () => {}, landing: false, clearLanding: () => {} } }, createElement(Probe))));
      return figures;
    };
    // A fresh mount shows no cached staff: the cached hr_role is from before this view mounted. The next test's table counts
    // the /hr requests the HR list's own query sends at each point of a revocation.
    expect(shown().people).toBeUndefined();
    await client.prefetchQuery({ queryKey: ["scene-flows"], queryFn: () => Promise.reject(new HttpError(403, "refused")) });
    expect(client.getQueryState(["scene-flows"])).toMatchObject({ status: "error", data: { hr_role: true } });
    expect(shown().people).toBeUndefined();
    // Records draw only their own people, whether or not the viewer may open a room: a claim's clerk, a sale's customers.
    for (const zones of [[], ZONES]) expect(counted(activity({ clinic: fig(2), claims: fig(1) }, zones)).map((w) => w.group)).toEqual(["claims", "clinic", "clinic"]);
  });

  it("grants HR, and shows flows, only from a flows reply to a request started since this view mounted, and still fresh", async () => {
    // One class: a reply that answers a request started before this view mounted (cached by an earlier visit, or still in
    // flight from one when this view joins it) speaks for a grant the server may since have revoked.
    // A step after mount: true or false is the server's answer with that hr_role, "refused" a 403, "refetch" an interval
    // or focus refetch starting, a number that many milliseconds passing.
    type Step = boolean | "refused" | "failed" | "refetch" | number;
    // [form, what an earlier visit left (a reply cached that long ago, a refetch refused since, a request still in flight
    // when it unmounted: the first true, false or "refused" step answers it), steps, [whether the HR list's own query sent an
    // /hr request at mount and at each step ("+" sent), flows shown at the end]]. A grant changes only at a step, and each
    // point also fires the list's interval refetch, so a point where the list is enabled always sends one.
    const forms: [string, { age?: number; refused?: boolean; inFlight?: boolean } | null, Step[], [string, boolean]][] = [
      ["first mount, reply pending", null, [], ["-", false]],
      ["remount 45 s after a grant, refetch pending (the review's case)", { age: 45_000 }, [], ["-", false]],
      ["remount 5 s after a grant, cache still fresh, refetch pending", { age: 5_000 }, [], ["-", false]],
      ["remount, refetch refused", { age: 45_000 }, ["refused"], ["--", false]],
      ["remount, refetch says the role is gone", { age: 45_000 }, [false], ["--", true]],
      ["remount after a refused refetch, refetch pending", { age: 45_000, refused: true }, [], ["-", false]],
      ["granted, then a refetch refused", null, [true, 60_000, "refetch", "refused"], ["-+++-", false]],
      ["granted, then a refetch says the role is gone", null, [true, 60_000, "refetch", false], ["-+++-", true]],
      // A failed (not refused) refresh keeps the last flows on show, with their time and "refresh failed", but grants nothing.
      ["granted, then a refetch fails", null, [true, 60_000, "refetch", "failed"], ["-+++-", true]],
      ["granted, a refetch fails, then 91 s pass", null, [true, 60_000, "refetch", "failed", 91_000], ["-+++--", true]],
      // A failure after a refusal does not bring back the flows the refusal cleared.
      ["granted, a refetch refused, then the next refetch fails", null, [true, 60_000, "refetch", "refused", "refetch", "failed"], ["-+++---", false]],
      ["granted, then the reply goes stale unanswered (tab hidden, interval paused)", null, [true, 91_000], ["-+-", false]],
      ["granted, stale, the focus refetch pending", null, [true, 91_000, "refetch"], ["-+--", false]],
      ["remount while an earlier view's request is in flight, it lands granting after a revocation (the review's case)", { inFlight: true }, [true], ["--", false]],
      ["remount 45 s after a grant, the earlier refetch in flight lands granting", { age: 45_000, inFlight: true }, [true], ["--", false]],
      ["remount, the in-flight request lands with the role gone", { inFlight: true }, [false], ["--", false]],
      ["remount, the in-flight request is refused", { inFlight: true }, ["refused"], ["--", false]],
      ["remount, a refetch joins the in-flight request, which lands granting", { inFlight: true }, ["refetch", true], ["---", false]],
      // Must still grant:
      ["first mount, reply grants", null, [true], ["-+", true]],
      ["remount, refetch grants", { age: 45_000 }, [true], ["-+", true]],
      ["granted, interval refetch pending while the reply is fresh (no blink each minute)", null, [true, 60_000, "refetch"], ["-+++", true]],
      ["granted, interval refetch grants again", null, [true, 60_000, "refetch", true, 60_000], ["-+++++", true]],
      ["granted 89 s ago, nothing since", null, [true, 89_000], ["-++", true]],
      ["remount, the in-flight request lands, then this view's own refetch grants", { inFlight: true }, [true, "refetch", true], ["---+", true]],
      ["remount 45 s after a grant, in-flight lands, the interval refetch grants", { age: 45_000, inFlight: true }, [true, 60_000, "refetch", true], ["----+", true]],
    ];
    const reply = (hr_role: boolean) => ({ window_days: 7, cap: 0, hr_role, flows: [] });
    const pending: { ok: (value: unknown) => void; no: (error: Error) => void }[] = [];
    // /flows waits for a step to answer it; the HR list answers at once with a row, so staff kept on show past a revocation
    // would show; every other list is refused.
    vi.mocked(fetchJSON).mockImplementation(((path: string) =>
      path === "/api/v2/ops/flows" ? new Promise((ok, no) => pending.push({ ok, no }))
      : path === "/api/v2/ops/hr" ? Promise.resolve(page([{ department: "Warehouse", title: "Store keeper" }], 1))
      : Promise.reject(new Error(`read ${path}`))) as never);
    // The scene's own hooks, mounted as scene.tsx mounts them: the /hr requests counted are the ones useZoneFigures' own
    // query sends, not a copy of its wiring.
    const doc = new FakeDocument();
    doc.defaultView = Object.assign(new EventTarget(), { document: doc, HTMLIFrameElement: class {} });
    vi.stubGlobal("window", doc.defaultView);
    vi.stubGlobal("document", doc);
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    // react-dom/client probes `window` when it loads, so import it only after the shim exists.
    const { createRoot } = await import("react-dom/client");
    let figures: Figures = {};
    let flows: ReturnType<typeof useFlows>;
    const Probe = () => ((figures = useZoneFigures()), (flows = useFlows()), null);
    const session = { authenticated: true, email: "owner@example.com", role: "owner", roles: ["owner"], permissions: [] };
    const start = Date.now();
    let now = start;
    const clock = vi.spyOn(Date, "now").mockImplementation(() => now);
    const settle = () => act(async () => { await new Promise((done) => setTimeout(done, 0)); });
    const asked = () => vi.mocked(fetchJSON).mock.calls.filter(([path]) => String(path).startsWith("/api/v2/ops/hr")).length;
    const seen: [string, string, boolean][] = [];
    const leaked: string[] = [];
    for (const [form, cached, steps] of forms) {
      const client = new QueryClient();
      now = start;
      pending.length = 0;
      if (cached?.age !== undefined) client.setQueryData(FLOWS.queryKey, { ...reply(true), request: flowsAsked() }, { updatedAt: now - cached.age });
      if (cached?.refused) await client.prefetchQuery({ queryKey: FLOWS.queryKey, queryFn: () => Promise.reject(new HttpError(403, "refused")) });
      // The earlier view leaves while its request is out; the request is not aborted, and this view's mount joins it.
      if (cached?.inFlight) new QueryObserver(client, FLOWS).subscribe(() => {})();
      const tree = () => createElement(QueryClientProvider, { client }, createElement(AuthContext.Provider, { value: { status: "authenticated", ready: true, session, signOut: async () => {}, landing: false, clearLanding: () => {} } }, createElement(Probe)));
      const root = createRoot(doc.body.appendChild(doc.createElement("div")) as never);
      let count = asked();
      // A point: a render now (as a landed reply, or the stale timer at 90 s, renders the view), then the HR list's interval
      // refetch, which sends a request only while the hook keeps that query enabled.
      const point = async () => {
        await act(async () => root.render(tree()));
        await act(async () => { await client.refetchQueries({ queryKey: ["scene-figure", "people"] }); });
        await settle();
        if (figures.people && flows?.hr_role !== true) leaked.push(form);
        const more = asked() > count;
        count = asked();
        return more ? "+" : "-";
      };
      let grants = await point();
      for (const step of steps) {
        if (typeof step === "number") now += step;
        else if (step === "refetch") void client.refetchQueries({ queryKey: FLOWS.queryKey });
        else if (step === "refused") pending.shift()!.no(new HttpError(403, "refused"));
        else if (step === "failed") pending.shift()!.no(new HttpError(502, "bad gateway"));
        else pending.shift()!.ok(reply(step));
        await settle();
        grants += await point();
      }
      seen.push([form, grants, flows !== undefined]);
      await act(async () => root.unmount());
      client.clear();
    }
    clock.mockRestore();
    vi.unstubAllGlobals();
    vi.mocked(fetchJSON).mockReset();
    expect(seen).toEqual(forms.map(([form, , , expected]) => [form, ...expected]));
    // Staff are on show only while a current reply grants HR.
    expect(leaked).toEqual([]);
  });

  it("draws at most what the room holds and names the rest on the card", () => {
    const room = COMPANY_CAPACITY as Required<typeof COMPANY_CAPACITY>;
    expect(Math.max(...Object.values(room))).toBeLessThanOrEqual(12);
    const runs = Array.from({ length: 9 }, (_, k) => ({ id: `run-${k}`, state: "imported" as const, rows: 10 }));
    const busy = activity({ clinic: fig(40), crm: fig(30), factory: fig(9, { runs }), inventory: fig(50, { more: true, shelves: Array<Shelf>(50).fill(line(true)) }) });
    expect(busy).toMatchObject({ cars: PARKING, drawn: { clinic: room.clinic, crm: room.crm, inventory: room.inventory, factory: room.factory } });
    expect([busy.shelves.length, busy.runs.length]).toEqual([room.inventory, room.factory]);
    expect(companyWalkers(busy).filter((w) => w.group === "crm")).toHaveLength(room.crm);
    expect(describeFigure("crm", fig(30), "ฝ่ายขาย", true).text).toBe(`แชทลูกค้าที่ยังเปิดอยู่ 30 เรื่อง · ในภาพ ${room.crm} +${30 - room.crm}`);
    expect(describeFigure("inventory", fig(50, { more: true }), "Warehouse", false).text).toBe(`Stock: 50+ stock lines · ${room.inventory} drawn +${50 - room.inventory}`);
    expect(describeFigure("crm", fig(3), "Sales", false).text).toBe("3 open customer chats");
    expect(describeFigure("factory", fig(9, { runs }), "Data Factory", false).text).toBe(`9 data imports: 9 imported, 90 rows · ${room.factory} drawn +${9 - room.factory}`);
  });

  it("says what the figure counts, where it came from and when, in Thai", () => {
    // Accounting counts unpaid invoices and names the home's receivable figure as its source, so 0 never sits beside a balance.
    expect(describeFigure("accounting", fig(3), "บัญชีและการเงิน", true)).toEqual({
      text: "ใบแจ้งหนี้รอรับเงิน 3 ใบ",
      source: expect.stringMatching(/^จาก ลูกหนี้ค้างรับ · อัปเดต 18:42$/),
    });
    expect(describeFigure("projects", fig(2), "แผนงาน", true).text).toBe("แผนงานที่มีอยู่ 2 แผน");
    expect(describeFigure("training", fig(2, { items: 1234 }), "โรงงานข้อมูล", true)).toMatchObject({
      text: "ข้อมูลฝึก AI 2 แหล่ง · 1,234 ข้อความ",
      source: expect.stringMatching(/^จาก โรงงานข้อมูล · /),
    });
  });

  it("stands one truck per order to receive in its own bay, and none once the orders are received", () => {
    expect(activity({ purchasing: fig(3) }).trucks).toBe(3);
    expect(activity({ purchasing: fig(9) }).trucks).toBe(COMPANY_BAYS.length);
    expect(COMPANY_CAPACITY.purchasing).toBe(COMPANY_BAYS.length);
    expect(describeFigure("purchasing", fig(9), "Purchasing", false).text).toBe(`9 orders to receive · ${COMPANY_BAYS.length} drawn +${9 - COMPANY_BAYS.length}`);
    const parked = (orders: number) => COMPANY_BAYS.map((bay) => companyParts(activity({ purchasing: fig(orders) })).boxes.filter(({ at: [x] }) => Math.abs(x - bay) < 1.3).length > 0);
    for (let orders = 0; orders <= COMPANY_BAYS.length; orders++) expect(parked(orders)).toEqual(COMPANY_BAYS.map((_, bay) => bay < orders));
    // A porter carries from the truck in their bay; with no truck in, they wait at their spot.
    const hauling = (trucks: number) => companyWalkers({ ...activity({ purchasing: fig(3) }), trucks }).map((w) => [w.load, w.from !== w.to]);
    expect(hauling(3)).toEqual(Array(3).fill(["box", true]));
    expect(hauling(1)).toEqual([["box", true], ["box", false], ["box", false]]);
  });

  it("places each person on the HR list by department, without names or ended contracts", async () => {
    const hr = page(
      [
        { full_name: "A", employee_code: "E1", department: "Warehouse", title: "Store keeper" },
        { full_name: "B", employee_code: "E2", department: "Security", title: "Guard", contract_end: "2020-01-31" },
        { full_name: "C", employee_code: "E3", department: "Transport", title: "Driver", contract_ended: true },
        { full_name: "D", employee_code: "E4", department: "", title: "Clerk" },
        { full_name: "E", employee_code: "E5", department: "Sales", title: "Sales rep", contract_end: "2999-12-31" },
      ],
      5,
    );
    vi.mocked(fetchJSON).mockResolvedValue(hr as never);
    const people = await SOURCES.find((source) => source.id === "people")!.read();
    // The card keeps the list's count; only department and position leave the query.
    expect(people).toEqual({ count: 5, more: false, staff: [{ department: "Warehouse", position: "Store keeper" }, { department: "Sales", position: "Sales rep" }] });
    // Those two and nobody else are drawn, each in their department's zone.
    expect(companyWalkers(activity({ people: { ...people, at } }, ZONES)).map((w) => [w.group, w.zone])).toEqual([["staff", "inventory"], ["staff", "crm"]]);
  });

  it("keeps each company department in its zone", () => {
    // Any listed word anywhere in the name, in this priority order.
    const company: Record<string, DepartmentId> = {
      Telesales: "crm", Telemarketing: "crm", "Telesales Team": "crm", "Inside Sales": "crm", Presales: "crm", Wholesale: "crm", "ฝ่ายขายส่ง": "crm", Marketing: "crm",
      "ฝ่ายการตลาด": "crm", "Customer Service": "crm", Logistics: "inventory", Delivery: "inventory", "งานจัดส่ง": "inventory", "Stock Control": "inventory",
      "แผนกคลังสินค้า": "inventory", Storefront: "inventory", Retail: "clinic", Cashier: "clinic", POS: "clinic", Workshop: "clinic", "จัดซื้อ": "purchasing",
      Procurement: "purchasing", Accounts: "accounting", "Human Resources": "people", Personnel: "people", "ฝ่ายแผนงาน": "projects", "แผนกกฎหมาย": "projects",
      "แผนกผลิต": "projects", Plant: "projects", IT: "assistant", "Information Technology": "assistant", Admin: "settings", "ธุรการ": "settings", "Board of Directors": "settings",
      "Executive office": "settings", Legal: "documents", Roastery: "documents", "ฝ่ายเทเลเซลส์": "documents",
      // Every zone's own name, English and Thai (office-world.ts COMPANY_ZONES):
      Company: "documents", "บริษัท": "documents", Finance: "accounting", "การเงิน": "accounting", Shop: "clinic", "หน้าร้าน": "clinic", Warehouse: "inventory",
      "คลังสินค้า": "inventory", Receiving: "purchasing", "จัดซื้อรับของ": "purchasing", HR: "people", "บุคคล": "people", Sales: "crm", "ฝ่ายขาย": "crm", Documents: "documents",
      "เอกสาร": "documents", Planning: "projects", "แผนงาน": "projects", "AI Centre": "documents", "ศูนย์ AI": "documents", "Data Factory": "assistant",
      "โรงงานข้อมูล": "assistant", Management: "settings", "ผู้บริหาร": "settings",
    };
    expect(Object.values(OFFICE_ZONES).flatMap((zone) => [zone.label, zone.labelTh]).filter((name) => !(name in company))).toEqual([]);
    expect(Object.keys(company).map((name) => [name, companyPlaceOf(name)])).toEqual(Object.entries(company));
  });

  it("draws one person per HR row in their department's zone, on the documents floor where no word names one", () => {
    const staff = ["Warehouse", "Finance", "Sales", "Sales", "Purchasing", "Legal"].map((department) => ({ department, position: "" }));
    const placed = { ...activity({}, ZONES), staff };
    const people = companyWalkers(placed);
    // One each, in their own zone and at a spot of their own; no one is invented for rooms with no staff on the list.
    expect(people.map((w) => [w.group, w.zone])).toEqual(["inventory", "accounting", "crm", "crm", "purchasing", "documents"].map((zone) => ["staff", zone]));
    expect(new Set(people.map((w) => w.to.join())).size).toBe(staff.length);
    // They stand still, with a truck in or not: only a counted order's porter carries its boxes.
    expect(companyWalkers({ ...placed, trucks: 1 }).every((w) => w.from === w.to && !w.load)).toBe(true);
    // A zone holds as many as it has spots; the HR card still counts everyone.
    const many = Array.from({ length: 9 }, () => ({ department: "Sales", position: "" }));
    expect(companyWalkers({ ...placed, staff: many })).toHaveLength(7);
    expect(describeFigure("people", fig(many.length), "HR", false).text).toContain(String(many.length));
  });

  it("reads the HR list only for viewers who may open it and hold an HR role, and payroll for whoever may open its desk", () => {
    // hrRole is the flows endpoint's answer: the server's one check for HR desk flows and people by position.
    const reads = (session: Parameters<typeof buildAccess>[0], hrRole = false) => {
      const access = buildAccess(session);
      const locked = new Set(ZONES.filter((id) => !access.canPath(OFFICE_ZONES[id].route)));
      const allowed = readable(access, locked, hrRole);
      return { ids: SOURCES.filter((_, i) => allowed[i]).map((s) => s.id), open: ZONES.filter((id) => !locked.has(id)) };
    };
    // The accountant's role holds finance, hospital finance and reports, and no HR module.
    const accountant = reads({ role: "accountant", permissions: ["finance:access", "finance:create", "finance:edit", "hospital_finance:access", "reports:access"] });
    expect(accountant.ids).toContain("accounting");
    expect(accountant.ids).not.toContain("people");
    expect(accountant.ids).not.toContain("payroll");
    // Without HR rows the counted people are the records' alone, and only open rooms keep staff at rest.
    const drawn = companyWalkers(activity({ accounting: fig(3), claims: fig(2) }, accountant.open));
    expect(drawn.filter((w) => w.group !== "staff").map((w) => w.group)).toEqual(["claims", "claims"]);
    expect(new Set(drawn.map((w) => w.zone))).toEqual(new Set(accountant.open));
    // Locked out of /hr by the same canPath the route uses, the people zone shows no figure and no count.
    expect(accountant.open).not.toContain("people");
    expect(drawn.filter((w) => w.zone === "people")).toEqual([]);
    // An HR role holding hr:edit opens the people zone. Until the server says it holds an HR role, it gets no people by
    // position: the open room keeps its two at rest and draws no list.
    const hrStaff = { role: "hr", permissions: ["hr:access", "hr:edit"] };
    const waiting = reads(hrStaff);
    expect(waiting.open).toContain("people");
    expect(waiting.ids).not.toContain("people");
    expect(companyWalkers(activity({}, waiting.open)).filter((w) => w.zone === "people").map((w) => w.group)).toEqual(["staff", "staff"]);
    expect(counted(activity({}, waiting.open))).toEqual([]);
    // HR staff, HR managers, owners and admins hold an HR role and read it.
    const hrManager = { role: "hr_manager", permissions: ["hr:access", "hr:edit", "hr:approve"] };
    for (const session of [hrStaff, hrManager, { role: "owner" }, { role: "admin" }]) expect(reads(session, true).ids).toContain("people");
    // The payroll count follows the payroll desk, not the HR room. The payroll specialist's grants (payroll, rosters
    // and leave, no hr:edit or hr:approve) leave the HR room locked: the payroll runs are read, with no staff and no HR
    // count, even were the server to answer hrRole. The accountant, above, reads neither payroll nor people.
    const payrollDesk = reads({ role: "payroll_specialist", permissions: ["payroll:access", "payroll:create", "payroll:edit", "payroll:approve", "rosters:access", "leave:access"] }, true);
    expect(payrollDesk.open).not.toContain("people");
    expect(payrollDesk.ids).toContain("payroll");
    expect(payrollDesk.ids).not.toContain("people");
    expect(describeFigure("payroll", fig(2), "HR", false).text).toBe("2 payroll runs not yet posted");
    expect(companyWalkers(activity({ payroll: fig(2) }, payrollDesk.open)).filter((w) => w.zone === "people")).toEqual([]);
  });

  it("flies the newest records between departments, kind and direction only, and nothing it cannot place", () => {
    const flow = (module: string, kind: string, action: string): Flow => ({ module, kind, action, at: "2026-12-08T09:00:00Z" });
    const flows = [
      flow("purchases", "purchase_order", "received"),
      flow("finance", "payment", "payment_verified"),
      flow("hr", "hr_leave_request", "approved"),
      flow("finance", "journal", "journal_draft_posted"),
    ];
    // A PO receipt's goods fly from receiving into the warehouse.
    expect(activity({}, [], flows).flows).toEqual([
      { from: "purchasing", to: "inventory", look: "goods", key: "purchase_order:received@2026-12-08T09:00:00Z" },
      { from: "crm", to: "accounting", look: "money", key: "payment:payment_verified@2026-12-08T09:00:00Z" },
      { from: "people", to: "overview", look: "paper", key: "hr_leave_request:approved@2026-12-08T09:00:00Z" },
    ]);
    // Every kind the endpoint may send has its hop, and no other: the allowlist of the newest migration that defines
    // recent_flows (installs keep a migration by name, so a change to the function comes as a new file), pair for pair.
    const migrations = new URL("../../../db/migrations/", import.meta.url);
    const newest = readdirSync(migrations).filter((name) => name.includes("_recent_flows")).sort().at(-1) ?? "";
    const sql = readFileSync(new URL(newest, migrations), "utf8");
    const allowed = [...sql.matchAll(/\('([a-z_]+)','([a-z_]+)','[a-z_]+',(?:true|false)\)/g)].map(([, kind, action]) => `${kind}:${action}`);
    // Stock transfers and PO receipts are the pairs kept apart from the hops (flow-coverage.test.ts).
    expect(allowed.length).toBe(22);
    expect([...Object.keys(HOPS), TRANSFER, RECEIPT].sort()).toEqual(allowed.sort());
    // Each arc leaves its first department, reaches the second, and bulges up and towards the viewer on the way, in
    // front of the walls between them.
    for (const [from, to] of [...Object.values(HOPS), ["purchasing", "inventory"] as const]) {
      const path = arc(from, to);
      const [a, b, mid] = [path[0], path[path.length - 1], path[6]];
      expect(a).not.toEqual(b);
      expect(mid[1]).toBeGreaterThan((a[1] + b[1]) / 2 + 1);
      expect(mid[2]).toBeGreaterThan((a[2] + b[2]) / 2 + 1);
    }
    // Records on the same hop start apart; with no flows nothing flies.
    const [first, second] = flowMovers(activity({}, [], [flows[1], flows[1]]));
    expect(along(first.path, first.offset).at).not.toEqual(along(second.path, second.offset).at);
    expect(flowMovers(activity({}))).toEqual([]);
  });

  it("plays each journey once, then rests at its end or goes out there (at once under reduced motion); no endless loop", () => {
    const path: Vec3[] = [[0, 0, 0], [4, 0, 0]];
    for (const once of ["rest", "out"] as const) {
      expect(along(path, -1, once).scale).toBe(0);
      expect(along(path, 2, once)).toEqual({ at: [2, 0, 0], scale: 1 });
    }
    expect(along(path, 100, "rest")).toEqual({ at: [4, 0, 0], scale: 1 });
    expect(along(path, Infinity, "rest")).toEqual({ at: [4, 0, 0], scale: 1 });
    expect(along(path, Infinity, "out")).toEqual({ at: [4, 0, 0], scale: 0 });
    expect(along(path, 100).at).toEqual([0, 0, 0]);
    // A record flies into its room once and goes out there; its hop's trail stays, still.
    const flows: Flow[] = [{ module: "finance", kind: "payment", action: "payment_verified", at: "2026-12-08T09:00:00Z" }];
    const a = activity({}, [], flows);
    expect([flowMovers(a).map((m) => m.once), flowTrails(a).length]).toEqual([["out"], 1]);
  });

  it("plays a once item from when its batch came, not from the mount; a looping one keeps the scene's clock", () => {
    const crate: Mover = { path: [[0, 0, 0], [4, 0, 0]], offset: 0, once: "rest", color: "#000", size: [1, 1, 1] };
    // A run imported a minute after the scene mounted starts at the belt's front, then rides.
    expect(along(crate.path, travelled(crate, true, 60, 60, 0.5), "rest").at).toEqual([0, 0, 0]);
    expect(along(crate.path, travelled(crate, true, 62, 60, 0.5), "rest").at).toEqual([1, 0, 0]);
    expect(travelled(crate, false, 62, 60, 0.5)).toBe(Infinity);
    const loop = { ...crate, once: undefined };
    expect(travelled(loop, true, 62, 60, 0.5)).toBe(31);
    expect(travelled(loop, false, 62, 60, 0.5)).toBe(0);
  });

  it("plays a once item from when the record it stands for came, by the movers' own clock, not from when the drawing changed", () => {
    // One class: a once item started by what is drawn, not by the record it stands for, so a new record drawn the same as
    // the one it replaced (at a cap, or as another leaves the window) never played, and an unrelated change replayed all.
    // [form, the scene before (played out), the scene after, what draws it, each item after: S at its start about to play,
    // e at its end, - standing].
    // Newest first, as the server sends them.
    const ids = (from: number, to: number) => Array.from({ length: from - to + 1 }, (_, k) => from - k);
    const record = (kind: string, action: string) => (minute: number): Flow => ({ module: "m", kind, action, at: new Date(Date.UTC(2026, 11, 8, 9, minute)).toISOString() });
    const goods = (minutes: number[]) => flowMovers(activity({ purchasing: fig(2) }, [], minutes.map(record("purchase_order", "received"))));
    const money = (minutes: number[]) => flowMovers(activity({}, [], minutes.map(record("payment", "payment_verified"))));
    const transferred = (minutes: number[]) => flowMovers(activity({ purchasing: fig(2) }, [], [...minutes.map(record("purchase_order", "received")), record("product", "stock_transferred")(0)]));
    // Items that ride in and stay, one per lane by their place in the list, so a new one is drawn as the one it replaced.
    const riding = (...list: number[]) => list.map((id, k): Mover => ({ path: [[k, 0, 0], [k, 0, 4]], offset: -k * 0.8, once: "rest", key: `run-${id}`, color: "#000", size: [1, 1, 1] }));
    const waiting = (id: number): Mover => ({ path: [[9, 0, 0]], offset: 0, key: `run-${id}`, color: "#000", size: [1, 1, 1] });
    const rows: [string, Mover[] | null, Mover[], string][] = [
      ["a ninth item replaces the oldest of eight (the review's case)", riding(...ids(8, 1)), riding(...ids(9, 2)), "Seeeeeee"],
      ["a new record at the flows cap of 24", money(ids(24, 1)), money(ids(25, 2)), "S" + "e".repeat(23)],
      ["a record leaves the week as another comes, under the cap", money([2, 1]), money([3, 2]), "Se"],
      ["a receipt flies into the warehouse as another leaves", goods([2, 1]), goods([3, 2]), "Se"],
      ["an item waiting beside ones already played (nothing new to play)", riding(2, 1), [...riding(2, 1), waiting(3)], "ee-"],
      ["a third receipt joins two already played", goods([2, 1]), goods([3, 2, 1]), "See"],
      ["a stock transfer beside receipts already played (nothing to play)", goods([2, 1]), transferred([2, 1]), "ee"],
      // Must still pass:
      ["the same records again (a refetch)", money([2, 1]), money([2, 1]), "ee"],
      ["the first mount plays every one from its start", null, [...riding(2, 1), waiting(3)], "SS-"],
      ["the first mount, flows", null, money([2, 1]), "SS"],
      ["two new records at once play one after another", money([1]), money([3, 2, 1]), "SSe"],
    ];
    const same = (u: number[], v: number[]) => u.every((x, i) => Math.abs(x - v[i]) < 1e-9);
    const where = (item: Mover, { at, scale }: { at: number[]; scale: number }) =>
      item.path.length === 1 ? "-" : scale === 0 && same(at, item.path[0]) ? "S" : same(at, item.path.at(-1)!) ? "e" : "m";
    const seen = rows.map(([form, before, items]) => {
      const clock = moverClock();
      if (before) {
        clock.places(before, true, 5);
        for (let k = 0; k < 600; k++) clock.tick(0.1);
      }
      return [form, clock.places(items, true, 5).map((place, i) => where(items[i], place)).join("")];
    });
    expect(seen).toEqual(rows.map(([form, , , end]) => [form, end]));
    // Under reduced motion every once item is at its end from the first frame.
    const still = [...riding(2, 1), ...money([1])];
    expect(moverClock().places(still, false, 5).map((place, i) => where(still[i], place)).join("")).toBe("eee");
  });

  it("says each zone's recent records on its card: the window, the way, receipts apart from transfers, at least when full, and the refresh", () => {
    const f = (kind: string, action: string): Flow => ({ module: "m", kind, action, at: "2026-12-08T09:00:00Z" });
    const reply = (flows: Flow[], extra = {}) => ({ window_days: 7, cap: 24, hr_role: false, flows, request: 1, at, ...extra });
    const figures = flowFigures(reply([f("purchase_order", "received"), f("product", "stock_transferred"), f("purchase_order", "bill_created"), f("purchase_requisition", "submitted")]));
    expect(describeFigure("flows.purchasing", figures["flows.purchasing"]!, "Purchasing", false)).toEqual({
      text: "Last 7 days: 1 PO receipts in · 1 stock transfers between stores, direction unknown · 1 records sent on · 1 records received",
      source: "From recent activity · updated 18:42",
    });
    expect(describeFigure("flows.inventory", figures["flows.inventory"]!, "คลังสินค้า", true).text).toBe("7 วันล่าสุด: โอนสต็อกระหว่างคลัง 1 ครั้ง ไม่ทราบทิศทาง");
    const full = flowFigures(reply(Array(24).fill(f("payment", "payment_verified"))));
    expect(describeFigure("flows.accounting", full["flows.accounting"]!, "Accounting", false).text).toBe("Last 7 days: at least 24 records received");
    const failed = flowFigures(reply([f("payment", "payment_verified")], { failed: true }));
    expect(describeFigure("flows.accounting", failed["flows.accounting"]!, "การเงิน", true).source).toBe("จาก ความเคลื่อนไหวล่าสุด · อัปเดต 18:42 · รีเฟรชไม่สำเร็จ");
    // The card lists a zone's flow figure last, after its own counts.
    expect(figuresOf("accounting").at(-1)).toBe("flows.accounting");
  });

  it("keeps the last flows with their time after a failed refresh, never after a refusal, and never grants HR from them", () => {
    const data = { window_days: 7, cap: 24, hr_role: true, flows: [], request: 2 };
    const state = (extra: object) => ({ data, isError: false, isStale: false, error: null, dataUpdatedAt: at, ...extra }) as never;
    expect(currentFlows(state({}), 1)).toEqual({ ...data, at });
    expect(currentFlows(state({ isError: true, error: new TypeError("Failed to fetch") }), 1)).toEqual({ ...data, at, hr_role: false, failed: true });
    expect(currentFlows(state({ isError: true, isStale: true, error: new HttpError(500, "boom") }), 1)).toMatchObject({ hr_role: false, failed: true });
    for (const status of [401, 403]) expect(currentFlows(state({ isError: true, error: new HttpError(status, "no") }), 1)).toBeUndefined();
    expect(currentFlows(state({ isStale: true }), 1)).toBeUndefined();
    expect(currentFlows(state({ isError: true, error: new TypeError("Failed to fetch") }), 2)).toBeUndefined();
  });

  it("shows no flows, and no HR, for a 200 reply whose body is null or {} (as before), and never throws", () => {
    for (const body of [null, {}]) {
      const state = { data: { ...body, request: 2 }, isError: false, isStale: false, error: null, dataUpdatedAt: at } as never;
      expect(currentFlows(state, 1)).toBeUndefined();
      expect(flowFigures(currentFlows(state, 1))).toEqual({});
    }
  });

  it("keeps the last flows, marked failed, only when a refresh after a good reply went unanswered; any other answer clears them", async () => {
    // One class: a /flows outcome that is not a failed refresh (an empty, non-JSON or misshapen 2xx body, a 4xx answer, a
    // workspace change) was kept as one, so the last reply's flows stayed on show. Each row runs through useFlows, the real
    // fetchJSON and fetch, after a good reply: [form, the replies that follow it in order, what shows at the end].
    const flow = { module: "inventory", kind: "product", action: "stock_transferred", at: "2026-12-08T09:00:00Z" };
    const good = { window_days: 7, cap: 24, hr_role: true, flows: [flow] };
    const json = (value: unknown) => JSON.stringify(value);
    const body = (text: string | null, status = 200) => () => Promise.resolve(new Response(text, { status }));
    const down = (error: Error) => () => Promise.reject(error);
    const ok = body(json(good));
    const rows: [string, (() => Promise<Response>)[], "shown" | "failed" | "none"][] = [
      ["a zero-byte 200 (the review's case)", [body("")], "none"],
      ["a 200 of whitespace", [body(" \n")], "none"],
      ["a 204 with no body", [body(null, 204)], "none"],
      ["a null body", [body("null")], "none"],
      ["an {} body", [body("{}")], "none"],
      ["an [] body", [body("[]")], "none"],
      ["a number", [body("0")], "none"],
      ["a string", [body(json("ok"))], "none"],
      ["an HTML page", [body("<!doctype html><title>Sign in</title>")], "none"],
      ["truncated JSON", [body(json(good).slice(0, 40))], "none"],
      ["flows null", [body(json({ ...good, flows: null }))], "none"],
      ["flows an object", [body(json({ ...good, flows: {} }))], "none"],
      ["a null flow", [body(json({ ...good, flows: [null] }))], "none"],
      ["a number flow", [body(json({ ...good, flows: [1] }))], "none"],
      ["a flow without its kind", [body(json({ ...good, flows: [{ ...flow, kind: undefined }] }))], "none"],
      ["a flow without its time", [body(json({ ...good, flows: [{ ...flow, at: null }] }))], "none"],
      ["no window", [body(json({ ...good, window_days: undefined }))], "none"],
      ["a cap that is not a number", [body(json({ ...good, cap: "24" }))], "none"],
      ["401", [body(json({ error: "unauthorized" }), 401)], "none"],
      ["403", [body(json({ error: "forbidden" }), 403)], "none"],
      ["404", [body("", 404)], "none"],
      ["400", [body(json({ error: "bad_request" }), 400)], "none"],
      ["409 identity changed", [body(json({ error: "identity_changed" }), 409)], "none"],
      ["a workspace change", [down(new DOMException("Workspace changed", "AbortError"))], "none"],
      ["a zero-byte 200, then a 502: the cleared flows stay cleared", [body(""), body("", 502)], "none"],
      ["a 404, then a network failure", [body("", 404), down(new TypeError("Failed to fetch"))], "none"],
      ["403, then a 503", [body("", 403), body("", 503)], "none"],
      // Must still pass:
      ["nothing more", [], "shown"],
      ["a good reply again", [ok], "shown"],
      ["an empty list", [body(json({ ...good, flows: [] }))], "shown"],
      ["500", [body(json({ error: "internal" }), 500)], "failed"],
      ["502", [body("bad gateway", 502)], "failed"],
      ["503", [body("", 503)], "failed"],
      ["504", [body("", 504)], "failed"],
      ["429", [body("", 429)], "failed"],
      ["408", [body("", 408)], "failed"],
      ["a network failure", [down(new TypeError("Failed to fetch"))], "failed"],
      ["a 502, then a network failure", [body("", 502), down(new TypeError("Failed to fetch"))], "failed"],
      ["a 502, then a good reply", [body("", 502), ok], "shown"],
      ["a zero-byte 200, then a good reply", [body(""), ok], "shown"],
      ["a 404, then a good reply", [body("", 404), ok], "shown"],
    ];
    const doc = new FakeDocument();
    doc.defaultView = Object.assign(new EventTarget(), { document: doc, HTMLIFrameElement: class {} });
    vi.stubGlobal("window", doc.defaultView);
    vi.stubGlobal("document", doc);
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    const { createRoot } = await import("react-dom/client");
    const real = await vi.importActual<typeof import("../lib/api")>("../lib/api");
    vi.mocked(fetchJSON).mockImplementation(real.fetchJSON);
    let replies: (() => Promise<Response>)[] = [];
    vi.stubGlobal("fetch", vi.fn(() => replies.shift()!()));
    let flows: ReturnType<typeof useFlows>;
    const Probe = () => ((flows = useFlows()), null);
    const settle = () => act(async () => { await new Promise((done) => setTimeout(done, 0)); });
    const shows = () => {
      // The scene draws what is on show: a misshapen flow would throw there.
      try { activity({}, [], flows?.flows); } catch { return "throws"; }
      return flows === undefined ? "none" : flows.failed ? (flows.hr_role ? "failed with HR" : "failed") : flows.hr_role ? "shown" : "shown without HR";
    };
    const seen: [string, string, string][] = [];
    for (const [form, after] of rows) {
      const client = new QueryClient();
      replies = [ok, ...after];
      const root = createRoot(doc.body.appendChild(doc.createElement("div")) as never);
      await act(async () => root.render(createElement(QueryClientProvider, { client }, createElement(Probe))));
      await settle();
      const first = shows();
      while (replies.length) {
        await act(async () => { await client.refetchQueries({ queryKey: FLOWS.queryKey }); });
        await settle();
      }
      seen.push([form, first, shows()]);
      await act(async () => root.unmount());
      client.clear();
    }
    vi.unstubAllGlobals();
    vi.mocked(fetchJSON).mockReset();
    expect(seen).toEqual(rows.map(([form, , end]) => [form, "shown", end]));
  });

  it("draws the Data Factory from its lists for an owner, and reads and draws none of it for plain staff", async () => {
    vi.mocked(fetchJSON).mockClear();
    vi.mocked(fetchJSON).mockImplementation(async (url: string) => REPLIES[url] as never);
    const house: FigureId[] = ["factory", "devices", "training", "knowledge", "graph", "tasks"];
    const owner = buildAccess({ role: "owner" });
    const staff = buildAccess({ role: "member", permissions: ["finance:access", "expenses:access", "chat:access"] });
    const openTo = (access: typeof owner) => SOURCES.filter((_, i) => readable(access, new Set(ZONES.filter((id) => !access.canPath(OFFICE_ZONES[id].route))))[i]).map((s) => s.id);
    expect(openTo(owner)).toEqual(expect.arrayContaining(house));
    expect(openTo(staff).filter((id) => house.includes(id))).toEqual([]);

    // The owner's figures, read together as the scene reads them: the three from the AI home share one request.
    const figures: Figures = {};
    await Promise.all(SOURCES.filter((s) => house.includes(s.id)).map(async (s) => (figures[s.id] = { ...(await s.read()), at })));
    expect(vi.mocked(fetchJSON).mock.calls.filter(([url]) => url === "/api/v2/ai/home")).toHaveLength(1);
    const a = activity(figures, ZONES);
    // One lit rack per run on the list, coloured by its state: imported, taken back, waiting.
    const racks = companyParts(a).glow;
    expect(racks.map((g) => g.color)).toEqual(["#34D399", "#E0574F", C.gold]);
    expect(new Set(racks.map((g) => g.at.join())).size).toBe(3);
    // One person per running task; the store, the map, the devices and the training data are on the card alone.
    expect(a.drawn).toMatchObject({ factory: 3, tasks: 2 });
    expect(counted(a).map((w) => [w.group, w.zone])).toEqual([["tasks", "factory"], ["tasks", "factory"]]);
    const words = (id: FigureId) => describeFigure(id, figures[id]!, "โรงงานข้อมูล", true).text;
    expect(words("factory")).toBe("ชุดข้อมูลนำเข้า 3 ชุด: นำเข้าแล้ว 1 ชุด 120 แถว · รอนำเข้า 1 ชุด 15 แถว · ถอนคืนแล้ว 1 ชุด 40 แถว");
    expect(words("knowledge")).toBe("คลังความรู้ 169 เรื่อง · 203 ชิ้น");
    expect(words("graph")).toBe("แผนผังความรู้ 30 จุด · 50 เส้นเชื่อม · ในภาพ 0 จุด 0 เส้น");
    expect(words("devices")).toBe("อุปกรณ์ที่เชื่อมต่อ 3 เครื่อง");

    // Plain staff read none of it, and find nothing lit and nobody there.
    const shut = activity({}, ZONES.filter((id) => staff.canPath(OFFICE_ZONES[id].route)));
    expect(shut.staffed).not.toContain("factory");
    expect(companyParts(shut).glow).toEqual([]);
    expect(companyWalkers(shut).filter((w) => w.zone === "factory")).toEqual([]);
    // An open house with no running task has no one at a task.
    expect(counted(activity({}, ["factory"]))).toEqual([]);
  });

  it("shows no device number and draws no device when the device count is null or absent, never a zero", async () => {
    const devices = SOURCES.find((source) => source.id === "devices")!;
    for (const edge of [{ this_device: "desktop", linked_devices: null }, { this_device: "desktop" }]) {
      vi.mocked(fetchJSON).mockResolvedValueOnce({ ...(REPLIES["/api/v2/ai/home"] as object), edge } as never);
      await expect(devices.read()).rejects.toThrow();
    }
    // An unread figure is left out: the card has no device line (scene.tsx lists only figures read), and nothing is drawn.
    expect(activity({ factory: fig(3) }, ZONES).drawn.devices).toBeUndefined();
  });

  it("moves an item along its path at its own offset, coming in and going out small, and keeps a waiting one still", () => {
    const path: [number, number, number][] = [[0, 1, 4], [0, 1, 0]];
    expect(along(path, 2)).toEqual({ at: [0, 1, 2], scale: 1 });
    expect(along(path, 6).at).toEqual([0, 1, 2]);
    expect(along(path, 0.15).scale).toBeCloseTo(0.5);
    expect(along([[1, 2, 3]], 7)).toEqual({ at: [1, 2, 3], scale: 1 });
  });

  it("keeps counted people at their spot most of the time, with a short walk out and back", () => {
    expect([0, 4, 7.9].map(stride)).toEqual([1, 1, 1]);
    expect(stride(11)).toBe(0);
    expect(stride(9)).toBeCloseTo(0.5);
    expect(stride(13)).toBeCloseTo(0.5);
    expect(stride(14)).toBe(1);
  });
});

describe("the scene's own counts", () => {
  it("keeps only the values in the shapes the scene draws, as a value not allowed is left out", () => {
    expect(sceneCounts({ holiday_today: "yes", meetings_today: 2, meetings_live: -1, chat_unread: 1.5, reminders_today: "3", security_events_24h: 0, exam_rooms: 4, budget_use: [38, 64.5], other: 7 }))
      .toEqual({ meetings_today: 2, security_events_24h: 0 });
    expect(sceneCounts({ holiday_today: false, budget_use: [38, 64, 91] })).toEqual({ holiday_today: false, budget_use: [38, 64, 91] });
    for (const reply of [null, "busy", []]) expect(sceneCounts(reply)).toEqual({});
  });

  it("says each value on its room's card in words, only the values sent, without codes", () => {
    const s = sceneCounts({ holiday_today: true, meetings_today: 3, meetings_live: 1, meeting_people: 4, chat_unread: 0, reminders_today: 2, security_events_24h: 5, ai_conversations_today: 2, budget_use: [38, 64, 91, 10, 20, 30, 40, 50, 60, 70] });
    const words = (zone: DepartmentId, th = true) => sceneFacts(zone, s, th, at).map((l) => l.text);
    expect(words("people")).toEqual(["วันนี้เป็นวันหยุด", "การประชุมวันนี้ 3 รายการ · กำลังประชุม 1 · คนในห้องประชุมที่คุณอยู่ 4 คน", "ข้อความที่คุณยังไม่ได้อ่าน 0 ข้อความ"]);
    expect(words("assistant")).toEqual(["บทสนทนากับ AI ของคุณวันนี้ 2 เรื่อง", "การเตือนของคุณวันนี้ 2 รายการ"]);
    expect(words("settings")).toEqual(["เหตุการณ์ด้านความปลอดภัยใน 24 ชั่วโมง 5 ครั้ง"]);
    expect(words("projects")).toEqual(["งบที่ใช้ไปแล้ว 38% · 64% · 91% · 10% · 20% · 30% · 40% · 50% · +2"]);
    expect(sceneFacts("settings", s, false, at)).toEqual([{ key: "security", text: "5 security events in 24 hours", source: expect.stringMatching(/^From .+ · updated 18:42$/) }]);
    expect(words("clinic")).toEqual([]);
    for (const zone of ZONES) expect(sceneFacts(zone, {}, true, at)).toEqual([]);
    expect(sceneFacts("projects", { budget_use: [] }, true, at)).toEqual([]);
    expect(sceneFacts("people", { holiday_today: false, meetings_today: 0 }, true, at).map((l) => l.text)).toEqual(["การประชุมวันนี้ 0 รายการ"]);
  });
});

describe("the roof sign", () => {
  // Thai marks reach well above and below the line: about 1.3 times the font size in all.
  const thai = (perChar: number) => (size: number) => ({ width: size * perChar, ascent: size * 0.95, descent: size * 0.35 });

  it("uses the largest size at which the whole name fits, marks included", () => {
    for (const perChar of [6, 14, 40]) {
      const measure = thai(perChar);
      const { size, height } = fitSign(measure, 1884, 166);
      const fits = (m: ReturnType<typeof measure>) => m.width <= 1884 && m.ascent + m.descent <= 166;
      expect(fits(measure(size))).toBe(true);
      expect(height).toBeLessThanOrEqual(166);
      expect(fits(measure(size + 1))).toBe(false);
    }
  });

  it("places the fitted line inside the board, both ends, without the canvas's own centring", () => {
    for (const perChar of [6, 14, 40]) {
      const measure = thai(perChar);
      const width = measure(fitSign(measure, 1884, 166).size).width;
      const start = signStart(2048, width);
      expect(start).toBeGreaterThanOrEqual(82);
      expect(Math.abs(2048 - (start + width) - start)).toBeLessThan(1);
    }
    expect(signStart(2048, 3000)).toBe(0);
  });
});

it("flies a PO receipt into the warehouse and draws nothing for a stock transfer, whose stores and way are unknown", () => {
  const received: Flow = { module: "purchasing", kind: "purchase_order", action: "received", at: "2026-12-13T00:00:00Z" };
  const transferred: Flow = { module: "inventory", kind: "product", action: "stock_transferred", at: "2026-12-13T00:00:00Z" };
  const a = activity({}, [], [transferred, received]);
  expect(a.flows).toEqual([{ from: "purchasing", to: "inventory", look: "goods", key: "purchase_order:received@2026-12-13T00:00:00Z" }]);
  expect([flowMovers(a).length, flowTrails(a).length]).toEqual([1, 1]);
  expect(flowMovers(activity({}, [], [transferred]))).toEqual([]);
});
