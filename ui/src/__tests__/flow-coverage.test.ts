import { readdirSync, readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import { HOPS, RECEIPT, SOURCES, TRANSFER, activity, flowFigures, type Flow } from "../components/three/figures";
import { COMPANY_ZONES, type DepartmentId } from "../lib/office-world";

// The allowlist of the newest migration that defines recent_flows (installs keep a migration by name, so a change to
// the function comes as a new file; a later file that only names it in a comment does not count).
const migrations = new URL("../../../db/migrations/", import.meta.url);
const read = (name: string) => readFileSync(new URL(name, migrations), "utf8");
const newest = readdirSync(migrations).filter((name) => name.endsWith(".sql") && /create\s+(or\s+replace\s+)?function\s+public\.recent_flows\b/i.test(read(name))).sort().at(-1) ?? "";
const allowed = [...read(newest).matchAll(/\('([a-z_]+)','([a-z_]+)','([a-z_]+)',(?:true|false)\)/g)].map(([, kind, action, module]): Flow => ({ module, kind, action, at: "2026-12-08T09:00:00Z" }));
const pair = (f: Flow) => `${f.kind}:${f.action}`;
const reply = (flows: Flow[], cap = 24) => ({ window_days: 7, cap, hr_role: false, flows, request: 1, at: Date.UTC(2026, 11, 8, 9) });

/** Rooms with no source of goods, stock, runs or module flows (Decision 3, held): no motion and no facts. */
const UNSUPPORTED: DepartmentId[] = ["projects", "settings"];
/** Every other room and what feeds its motion or its card. */
const SOURCE: Partial<Record<DepartmentId, string>> = {
  accounting: "recent_flows",
  clinic: "recent_flows",
  crm: "recent_flows",
  documents: "recent_flows",
  people: "recent_flows",
  assistant: "recent_flows",
  inventory: "recent_flows (PO receipts, stock transfers) + inventory stock",
  purchasing: "recent_flows (PO receipts, stock transfers)",
  factory: "data-factory runs (import history)",
};

describe("flow coverage", () => {
  it("reads the 22 allowlisted pairs from the newest recent_flows migration", () => {
    expect(newest).toMatch(/_recent_flows/);
    expect(allowed).toHaveLength(22);
  });

  it("draws each allowed pair exactly one way (a hop in the air, a transfer or a receipt) and nothing outside the list", () => {
    const ways = [...Object.keys(HOPS), TRANSFER, RECEIPT];
    for (const f of allowed) expect([pair(f), ways.filter((way) => way === pair(f)).length]).toEqual([pair(f), 1]);
    expect(ways.sort()).toEqual(allowed.map(pair).sort());
  });

  it("flies goods into the warehouse for a receipt alone, which purchasing's card counts, and nothing for a transfer", () => {
    expect(Object.values(HOPS).filter(([, to, look]) => look === "goods" && to === "inventory")).toEqual([]);
    const only = (way: string) => allowed.filter((f) => pair(f) === way);
    expect(activity({}, [], only(RECEIPT)).flows.map(({ from, to, look }) => [from, to, look])).toEqual([["purchasing", "inventory", "goods"]]);
    expect(Object.keys(flowFigures(reply(only(RECEIPT))))).toEqual(["flows.purchasing"]);
    expect(activity({}, [], only(TRANSFER)).flows).toEqual([]);
    expect(Object.keys(flowFigures(reply(only(TRANSFER)))).sort()).toEqual(["flows.inventory", "flows.purchasing"]);
  });

  it("names a source for every room, or holds it unsupported with no motion and no facts", () => {
    expect(Object.keys(COMPANY_ZONES).filter((id) => id !== "overview").sort()).toEqual([...Object.keys(SOURCE), ...UNSUPPORTED].sort());
    const figures = flowFigures(reply(allowed));
    const a = activity({}, [], allowed);
    const moved = new Set<string>(a.flows.flatMap((f) => [f.from, f.to]));
    for (const room of UNSUPPORTED) expect([room, moved.has(room), figures[`flows.${room}`]]).toEqual([room, false, undefined]);
    for (const [room, source] of Object.entries(SOURCE) as [DepartmentId, string][]) {
      if (source.startsWith("recent_flows")) expect([room, moved.has(room), (figures[`flows.${room}`]?.count ?? 0) > 0]).toEqual([room, true, true]);
      else expect(SOURCES.some((s) => s.id === room)).toBe(true);
    }
  });

  it("draws nothing and says nothing for a kind outside the allowlist", () => {
    const unknown: Flow = { module: "finance", kind: "journal", action: "journal_draft_posted", at: "2026-12-08T09:00:00Z" };
    const a = activity({}, [], [unknown]);
    expect(a.flows).toEqual([]);
    expect(flowFigures(reply([unknown]))).toEqual({});
    expect(flowFigures(undefined)).toEqual({});
  });

  it("never counts anyone or anything in a room from flows: a record on its way is not occupancy", () => {
    const { flows, ...still } = activity(flowFigures(reply(allowed)), [], allowed);
    expect(flows).not.toEqual([]);
    expect(still).toEqual({ cars: 0, trucks: 0, runs: [], drawn: {}, staffed: [], staff: [], shelves: [] });
  });
});
