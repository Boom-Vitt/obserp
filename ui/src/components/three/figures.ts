import { queryOptions, useQueries, useQuery, type QueryObserverResult } from "@tanstack/react-query";
import { useState } from "react";
import { useAccess } from "../AuthGate";
import type { Access } from "../../lib/access";
import type { AIHomeStatus } from "../../lib/aiHome";
import { fetchJSON, HttpError, type ModuleListResponse } from "../../lib/api";
import type { FactoryRunSummary } from "../../lib/dataFactory";
import { fetchAiApprovals } from "../../lib/erpSuiteApi";
import type { DepartmentId, OfficeZoneId } from "../../lib/office-world";
import { countPending } from "../../routes/dashboard";
import { COMPANY_BAYS, COMPANY_CAPACITY } from "./company/build";

/** One person on the HR list: their department and position, never a name or an id. */
export type Staff = { department: string; position: string };
/** One import run on the Data Factory's list: where it stands and the rows it brought in, never its file or its rows; its
 * id only names it to the scene and is never drawn. */
export type Run = { id: string; state: "approved" | "imported" | "reverted"; rows: number };
/** One stock line's bay: whether anything is on hand, and the stock page's flags (#1010): below the reorder minimum or
 * holding an expired lot (a red tag), and a lot expiring within 90 days (a yellow tag). `onHand` is absent when the
 * line's quantity is unknown: no claim either way. */
export type Shelf = { onHand?: boolean; reorder: boolean; expired: boolean; expiry: boolean };
/** A live count from a module the user may open, and when it was read. Counts only, plus the HR rows' department and
 * position, the import runs' state and row count, each stock line's shelf and its store's name: no other names or ids
 * leave the query. */
export type Figure = { count: number; more?: boolean; items?: number; expired?: number; expiring?: number; staff?: Staff[]; runs?: Run[]; shelves?: Shelf[]; stores?: string[]; moves?: Moves; at: number };
/** A zone's records in the flows reply's window, by way: sent on and received (hops), PO receipts in, and stock
 * transfers between stores (neither store nor direction known). `least` when the reply is full: every count may be more. */
export type Moves = { sent: number; received: number; receipts: number; transfers: number; days: number; least: boolean; failed?: boolean };
/** A zone's own figure, or a second list drawn in the same zone (its line shows on that zone's card). */
export type FigureId = DepartmentId | `flows.${DepartmentId}` | "requisitions" | "claims" | "payroll" | "devices" | "training" | "knowledge" | "graph" | "tasks";
export type Figures = Partial<Record<FigureId, Figure>>;
const SECOND: Record<Exclude<FigureId, DepartmentId | `flows.${DepartmentId}`>, DepartmentId> = {
  requisitions: "purchasing",
  claims: "accounting",
  payroll: "people",
  // The Data Factory, layer by layer: devices at the edge, the AI's training data, the knowledge store and its
  // map, and the tasks running.
  devices: "factory",
  training: "factory",
  knowledge: "factory",
  graph: "factory",
  tasks: "factory",
};
/** The zone whose card and room show a figure. */
const zoneOf = (id: FigureId): DepartmentId => (id in SECOND ? SECOND[id as keyof typeof SECOND] : (id as DepartmentId));
/** A zone's figures in card order: its own first, then the second lists drawn in it, then its recent records. */
export const figuresOf = (zone: DepartmentId): FigureId[] => [zone, ...(Object.keys(SECOND) as FigureId[]).filter((id) => zoneOf(id) === zone), `flows.${zone}`];

type Row = Record<string, unknown>;
const status = (row: Row) => String(row.status ?? "").toLowerCase();
/** Counts one page of a module list; `more` when the server holds rows past that page. */
function countList(list: ModuleListResponse, keep?: (row: Row) => boolean) {
  const rows = list.items ?? [];
  return keep ? { count: rows.filter(keep).length, more: list.has_more } : { count: list.total ?? rows.length, more: list.total == null && list.has_more };
}
const list = (path: string, keep?: (row: Row) => boolean) => async () => countList(await fetchJSON<ModuleListResponse>(path), keep);
/** Figures drawn from the same reply share one request while it is in flight. */
const inFlight = new Map<string, Promise<unknown>>();
function shared<T>(path: string): Promise<T> {
  const known = inFlight.get(path);
  if (known) return known as Promise<T>;
  const read = fetchJSON<T>(path).finally(() => inFlight.delete(path));
  inFlight.set(path, read);
  return read;
}
/** An import run's state as the Data Factory page shows it: imported, taken back, or still waiting to go in. */
const runState = (run: FactoryRunSummary): Run["state"] => {
  const status = run.status ?? (run.reverted_at ? "reverted" : "imported");
  return status === "imported" || status === "reverted" ? status : "approved";
};
/** Rows waiting for someone to approve them: the same count as the home's to-do list. */
const pending = (path: string) => async () => {
  const page = await fetchJSON<ModuleListResponse>(path);
  return { count: countPending(page.items), more: page.has_more };
};

/** One record on its way between departments, as the flows endpoint sends it: module, kind, action and time only. */
export type Flow = { module: string; kind: string; action: string; at: string };
/** The record a flow is, to name what the scene draws for it (never shown). */
const flowKey = (f: Flow) => `${f.kind}:${f.action}@${f.at}`;
/** How a record looks on its way: goods, papers, money or an AI draft. */
export type FlowLook = "goods" | "paper" | "money" | "ai";
/** The newest records the viewer may see (a week at most, 24 at most, newest first), and whether the viewer holds an HR
 * role: the server's one check for both HR desk flows and people by position. */
type FlowsReply = { window_days: number; cap: number; hr_role: boolean; flows: Flow[] };
/** A reply a view may act on, when it landed, and `failed` when the refresh since then went unanswered. */
export type CurrentFlows = FlowsReply & { request: number; at: number; failed?: boolean };
/** Refetched on every mount, and fresh for longer than its refetch interval so a reply stays current until the next
 * one lands, not blinking out each minute. */
export const FLOWS = queryOptions({ queryKey: ["scene-flows"], queryFn: async () => {
  const request = ++asked;
  try {
    return { ...(await fetchJSON<FlowsReply>("/api/v2/ops/flows")), request };
  } catch (error) {
    if (!unanswered(error)) clearedAt = Math.max(clearedAt, request);
    throw error;
  }
}, staleTime: 90_000, refetchInterval: 60_000, refetchOnMount: "always", retry: false });
/** /flows requests started so far in this tab. Each reply carries its request's number: a view mounting while an earlier
 * view's request is still out joins that request instead of starting its own, so when the reply landed says nothing of
 * when the server checked the role. */
let asked = 0;
export const flowsAsked = () => asked;
/** The newest /flows request answered with something other than a reply (a refusal, any other 4xx, a body that is not
 * JSON, a workspace change): no reply to an earlier one shows after it, even once a later refetch goes unanswered (the
 * query keeps only its latest error). */
let clearedAt = 0;
/** A refresh the server could not answer now (the network, a 5xx, a timeout or a rate limit): the one failure that keeps
 * the last flows on show. Anything else that throws is an answer, and the last flows no longer stand. */
const unanswered = (error: unknown) => (error instanceof HttpError ? error.status >= 500 || error.status === 408 || error.status === 429 : error instanceof TypeError);
/** A body shaped as the server sends it; anything else (null, {}, a flow missing its kind) shows none. */
const isReply = (data: FlowsReply) =>
  Number.isInteger(data.window_days) && Number.isInteger(data.cap) && Array.isArray(data.flows) &&
  data.flows.every((f) => typeof f?.kind === "string" && typeof f.action === "string" && typeof f.at === "string");
/** The flows reply a view may act on: one to a request started after `since` (the requests asked when the view mounted),
 * not refused since, and still fresh. A reply cached by an earlier visit, one to a request already out when the view
 * mounted, a refused refetch's last good reply, or one gone stale while the tab was hidden may carry an hr_role the
 * server has since revoked. A refetch that went unanswered keeps the last flows on show, marked failed with their time,
 * but grants nothing from them. */
export function currentFlows(flows: QueryObserverResult<FlowsReply & { request: number }>, since: number): CurrentFlows | undefined {
  const { data, isError, isStale, error, dataUpdatedAt } = flows;
  if (!data || !isReply(data) || !(data.request > since) || (isError ? !unanswered(error) : isStale)) return undefined;
  return { ...data, at: dataUpdatedAt, ...(isError && { hr_role: false, failed: true }) };
}
// shortcut: a reply dropped as older than the mount shows no flows and grants no HR until the next refetch (60 s interval
// or window focus); start a request of the view's own on mount if that wait shows in use.
export function useFlows(enabled = true) {
  const [since] = useState(flowsAsked);
  return currentFlows(
    useQuery({ ...FLOWS, enabled, refetchInterval: enabled ? FLOWS.refetchInterval : false }),
    Math.max(since, clearedAt),
  );
}

/** The scene's own counts (`GET /api/v2/ops/scene`): each value only when the server lets the viewer see it, so an
 * absent one is not allowed, never zero. Counts and percentages only. */
export type SceneCounts = {
  holiday_today?: boolean;
  meetings_today?: number;
  meetings_live?: number;
  meeting_people?: number;
  chat_unread?: number;
  reminders_today?: number;
  security_events_24h?: number;
  ai_conversations_today?: number;
  /** Percent spent per department, in department-code order; no codes. */
  budget_use?: number[];
};
const SCENE_COUNTS = ["meetings_today", "meetings_live", "meeting_people", "chat_unread", "reminders_today", "security_events_24h", "ai_conversations_today"] as const;
/** The values the server sent, in the shapes the scene draws: anything else is left out, as a value not allowed is. */
export function sceneCounts(raw: unknown): SceneCounts {
  const reply = (raw && typeof raw === "object" ? raw : {}) as Record<string, unknown>;
  const counts: SceneCounts = {};
  for (const key of SCENE_COUNTS) {
    const value = reply[key];
    if (typeof value === "number" && Number.isInteger(value) && value >= 0) counts[key] = value;
  }
  if (typeof reply.holiday_today === "boolean") counts.holiday_today = reply.holiday_today;
  if (Array.isArray(reply.budget_use) && reply.budget_use.every(Number.isInteger)) counts.budget_use = reply.budget_use as number[];
  return counts;
}
export const useScene = (enabled = true) =>
  useQuery({
    queryKey: ["scene-counts"],
    queryFn: () => fetchJSON<unknown>("/api/v2/ops/scene"),
    select: sceneCounts,
    enabled,
    staleTime: 30_000,
    refetchInterval: enabled ? 60_000 : false,
    retry: false,
  });
/** Where each kind of record goes, from the department that sends it to the one that takes it ("overview" is any
 * department: the record does not say which), and how it looks. A kind not listed here is not drawn. */
export const HOPS: Record<string, [OfficeZoneId, OfficeZoneId, FlowLook]> = {
  "purchase_requisition:submitted": ["overview", "purchasing", "paper"],
  "purchase_order:bill_created": ["purchasing", "accounting", "paper"],
  "purchase_order:ocr_confirmed": ["documents", "purchasing", "paper"],
  "stocktake:stocktake_posted": ["inventory", "accounting", "paper"],
  "quote:quote_converted": ["crm", "accounting", "paper"],
  "invoice:invoice_issued": ["accounting", "crm", "paper"],
  "invoice:pos_checked_out": ["crm", "accounting", "money"],
  "payment_claim:payment_claim_submitted": ["crm", "accounting", "paper"],
  "payment:payment_verified": ["crm", "accounting", "money"],
  "expense_claim:created": ["overview", "accounting", "paper"],
  "expense_claim:ocr_confirmed": ["documents", "accounting", "paper"],
  "agent_approval:agent_ocr_draft_confirmed": ["assistant", "accounting", "ai"],
  "hr_leave_request:submitted": ["overview", "people", "paper"],
  "hr_leave_request:approved": ["people", "overview", "paper"],
  "hr_leave_request:rejected": ["people", "overview", "paper"],
  "hr_overtime_request:submitted": ["overview", "people", "paper"],
  "hr_overtime_request:approved": ["people", "overview", "paper"],
  "hr_overtime_request:rejected": ["people", "overview", "paper"],
  "payroll_run:posted": ["people", "accounting", "money"],
  "clinic_appointment:created": ["crm", "clinic", "paper"],
};
/** A stock transfer moves goods between two stores, but its flow says neither which nor which way: the cards count it and
 * nothing is drawn for it. */
export const TRANSFER = "product:stock_transferred";
/** A receipt recorded: goods fly from purchasing into the warehouse. Kept apart from HOPS because the cards count a
 * receipt as "in", not as a record sent on and received. */
export const RECEIPT = "purchase_order:received";
const RECEIPT_HOP: (typeof HOPS)[string] = ["purchasing", "inventory", "goods"];

/** Each zone's recent records from a flows reply, a figure each (`flows.<zone>`): hops by direction, receipts at
 * receiving, transfers at the warehouse and at receiving. An "overview" end is any department and counts for none; a kind not drawn
 * gives no figure; a zone no record reaches has none (absent, not 0). */
export function flowFigures(reply: CurrentFlows | undefined): Figures {
  const figures: Figures = {};
  if (!reply) return figures;
  const least = reply.cap > 0 && reply.flows.length >= reply.cap;
  const add = (zone: OfficeZoneId, way: "sent" | "received" | "receipts" | "transfers") => {
    if (zone === "overview") return;
    const figure = (figures[`flows.${zone}`] ??= { count: 0, at: reply.at, moves: { sent: 0, received: 0, receipts: 0, transfers: 0, days: reply.window_days, least, failed: reply.failed } });
    figure.count++;
    figure.moves![way]++;
  };
  for (const f of reply.flows) {
    const way = `${f.kind}:${f.action}`;
    const hop = HOPS[way];
    if (hop) (add(hop[0], "sent"), add(hop[1], "received"));
    else if (way === RECEIPT) add("purchasing", "receipts");
    else if (way === TRANSFER) (add("inventory", "transfers"), add("purchasing", "transfers"));
  }
  return figures;
}

/** Every store's stock lines (one per product and warehouse), a bay each in the warehouse, with the stock page's flags and
 * the stores' names when the server sends them: without flags there is no such count, not 0. */
async function stock() {
  const list = await fetchJSON<ModuleListResponse>("/api/v2/ops/inventory");
  const rows = list.items ?? [];
  const shelves = rows.map((row): Shelf => ({
    onHand: row.qty_on_hand == null || row.qty_on_hand === "" || Number.isNaN(Number(row.qty_on_hand)) ? undefined : Number(row.qty_on_hand) > 0,
    reorder: row.under_reorder === true,
    expired: row.expired === true,
    expiry: row.near_expiry === true,
  }));
  const flagged = rows.some((row) => "under_reorder" in row);
  const counted = (flag: keyof Shelf) => (flagged ? shelves.filter((s) => s[flag]).length : undefined);
  const stores = [...new Set(rows.flatMap((row) => (typeof row.warehouse_name === "string" && row.warehouse_name.trim() ? [row.warehouse_name.trim()] : [])))];
  return { count: rows.length, more: list.has_more, items: counted("reorder"), expired: counted("expired"), expiring: counted("expiry"), shelves, ...(stores.length ? { stores } : {}) };
}

/**
 * Where each figure comes from, read only when the user may open that page; each counts rows of the list its click
 * opens. Missing on purpose (no list API): leave requests and AI questions or tool calls running now. AI answers are not
 * recorded where the flows read, so none leave the AI centre.
 */
type Inbox = { threads: { status: string }[] };
type Source = { id: FigureId; route: string; read: () => Promise<Omit<Figure, "at"> & { at?: number }> };
export const SOURCES: Source[] = [
  {
    // The same finance snapshot as the home's receivable figure, so the two always agree (no paging).
    id: "accounting",
    route: "/finance",
    read: async () => {
      const count = (await fetchJSON<{ snapshot?: { unpaid_invoice_count?: string } }>("/api/v2/finance/overview")).snapshot?.unpaid_invoice_count;
      if (count == null) throw new Error("no unpaid invoice count");
      return { count: Number(count) };
    },
  },
  { id: "claims", route: "/expenses", read: pending("/api/v2/finance/expenses") },
  // The shop counts the sales on the POS list.
  { id: "clinic", route: "/pos", read: list("/api/v2/commercial/pos") },
  { id: "inventory", route: "/inventory", read: stock },
  { id: "purchasing", route: "/purchases", read: list("/api/v2/finance/purchases", (row) => ["sent", "confirmed"].includes(status(row))) },
  { id: "requisitions", route: "/requisitions", read: pending("/api/v2/ops/requisitions") },
  {
    // Everyone on the HR list's page, placed by department; a contract already ended is not
    // drawn. Rows without a department (the list has none on Postgres yet) draw nobody: no staff is invented.
    id: "people",
    route: "/hr",
    read: async () => {
      const page = await fetchJSON<ModuleListResponse>("/api/v2/ops/hr");
      const today = new Date().toLocaleDateString("en-CA", { timeZone: "Asia/Bangkok" });
      const working = (page.items ?? []).filter((row) => row.contract_ended !== true && !(typeof row.contract_end === "string" && row.contract_end < today));
      const staff = working.flatMap((row) => (row.department ? [{ department: String(row.department), position: String(row.title ?? "") }] : []));
      return { ...countList(page), staff };
    },
  },
  { id: "payroll", route: "/payroll", read: list("/api/v2/ops/payroll", (row) => ["draft", "approved"].includes(status(row))) },
  {
    id: "crm",
    route: "/clients",
    read: async () => ({ count: (await fetchJSON<Inbox>("/api/v2/commercial/inbox/overview")).threads.filter((t) => t.status === "open").length }),
  },
  {
    // The home's "scanned documents to check".
    id: "documents",
    route: "/ocr",
    read: async () => {
      const count = (await shared<AIHomeStatus>("/api/v2/ai/home")).ocr_pending;
      if (count == null) throw new Error("no scan count");
      return { count };
    },
  },
  { id: "projects", route: "/planner", read: async () => ({ count: (await fetchJSON<{ plans: unknown[] }>("/api/v2/ops/plans")).plans.length }) },
  {
    id: "assistant",
    route: "/ai",
    read: async () => {
      const approvals = await fetchAiApprovals();
      // The client falls back to sample rows when the API is down; a sample is not a live figure.
      if (approvals.source !== "live") throw new Error("AI approvals are not live");
      return { count: approvals.data.items.filter((item) => item.status === "PENDING_APPROVAL").length };
    },
  },
  {
    // The page's import history (the newest 100): each run's state and the cleaned rows it brought in.
    id: "factory",
    route: "/data-factory",
    read: async () => {
      const { runs } = await fetchJSON<{ runs: FactoryRunSummary[] }>("/api/v2/data-factory/runs");
      return { count: runs.length, more: runs.length >= 100, runs: runs.map((run) => ({ id: run.id, state: runState(run), rows: run.counts.cleaned })) };
    },
  },
  {
    // Devices linked to the workspace over its own network: the edge, inside the company.
    id: "devices",
    route: "/data-factory",
    read: async () => {
      const count = (await shared<AIHomeStatus>("/api/v2/ai/home")).edge.linked_devices;
      if (count == null) throw new Error("no device count");
      return { count };
    },
  },
  {
    // What the company's AI learns from: the Data Factory's sources and their messages.
    id: "training",
    route: "/data-factory",
    read: async () => {
      const overview = await fetchJSON<{ sources_count: number; messages: number; updated_at: string }>("/api/v2/ai/data-factory/overview");
      return { count: overview.sources_count, items: overview.messages, at: Date.parse(overview.updated_at) || undefined };
    },
  },
  {
    // The knowledge store's documents and the pieces they are cut into, as the AI home counts them.
    id: "knowledge",
    route: "/data-factory",
    read: async () => {
      const store = (await shared<AIHomeStatus>("/api/v2/ai/home")).data_factory;
      if (!store) throw new Error("no knowledge store figures");
      return { count: store.documents, items: store.chunks };
    },
  },
  {
    // The knowledge map's points and links, as its own view counts them (Data Factory admins only).
    id: "graph",
    route: "/data-factory",
    read: async () => {
      const { stats } = await fetchJSON<{ stats: { total_nodes: number; total_edges: number } }>("/api/v2/ai/data-factory/graph/stats");
      return { count: stats.total_nodes, items: stats.total_edges };
    },
  },
  {
    id: "tasks",
    route: "/data-factory",
    read: async () => ({ count: (await fetchJSON<{ tasks: { status: string }[] }>("/api/v2/ai/data-factory/tasks")).tasks.filter((task) => task.status === "running").length }),
  },
  {
    // The settings page's health check: jobs failed or stuck past its limit, and items waiting past its day limit
    // (it only counts what the user's role may see). A server without the check sends neither: no figure.
    id: "settings",
    route: "/settings",
    read: async () => {
      const health = await fetchJSON<{ jobs?: { count: number } | null; sections?: Record<string, { count: number }> | null }>("/api/v2/ops/settings");
      if (!health.jobs && !health.sections) throw new Error("no health check");
      return { count: (health.jobs?.count ?? 0) + Object.values(health.sections ?? {}).reduce((sum, section) => sum + section.count, 0) };
    },
  },
];

/** Which figures a viewer may read, in SOURCES order: the zone is open to them and so is the list the figure counts.
 * People by position come from the HR directory only when the server says the viewer holds an HR role. The payroll
 * folders follow the payroll desk, not the HR room: whoever may open /payroll reads them, even with the HR room locked. */
export const readable = (access: Pick<Access, "canPath">, locked?: ReadonlySet<DepartmentId>, hrRole = false, sources = SOURCES) =>
  sources.map(
    (s) => (s.id === "payroll" || !locked?.has(zoneOf(s.id))) && access.canPath(s.route) && (s.id !== "people" || hrRole),
  );

/** The figures' queries, in `sources` order: a figure the viewer may not read (`allowed`, from readable) is disabled, so it
 * sends no request. */
export const figureQueries = (allowed: boolean[], sources = SOURCES, enabled = true) =>
  sources.map((s, i) => ({
    queryKey: ["scene-figure", s.id],
    queryFn: s.read,
    enabled: enabled && allowed[i],
    staleTime: 30_000,
    refetchInterval: enabled ? 60_000 : (false as const),
    retry: false,
  }))

/** Live figures for the zones the user may open, refreshed every minute while the 3D scene is active and interactive. */
export function useZoneFigures(locked?: ReadonlySet<DepartmentId>, enabled = true): Figures {
  const flows = useFlows(enabled);
  const allowed = readable(useAccess(), locked, flows?.hr_role === true);
  const results = useQueries({ queries: figureQueries(allowed, SOURCES, enabled) });
  const figures: Figures = {};
  SOURCES.forEach((s, i) => {
    const { data, isError, dataUpdatedAt } = results[i];
    if (allowed[i] && data && !isError) figures[s.id] = { ...data, at: data.at ?? dataUpdatedAt };
  });
  return Object.assign(figures, flowFigures(flows));
}

/** What the figures move in the scene; nothing here is random or decorative. */
export type Activity = {
  /** Customers' cars in the car park: one per two shop sales. */
  cars: number;
  /** Delivery trucks at the receiving dock: one per purchase order still to receive, one per bay. */
  trucks: number;
  /** The Data Factory's import runs on its line, newest first, as many as the line holds. */
  runs: Run[];
  /** People at work or work items to draw: one per row of each list, as many as the room has spots for (the card
   * names the rest). */
  drawn: Partial<Record<FigureId, number>>;
  /** Zones the user may open: without an HR list the campus keeps two staff at rest in each (company/build.ts). */
  staffed: DepartmentId[];
  /** Everyone on the HR list with a department, placed by it. */
  staff: Staff[];
  /** The warehouse's bays, one per stock line it has room for, the lines needing action first. */
  shelves: Shelf[];
  /** Records on their way between departments, newest first: where each leaves, where it goes, how it looks, and the
   * record it is (its kind, action and time: `key`, never drawn). */
  flows: { from: OfficeZoneId; to: OfficeZoneId; look: FlowLook; key: string }[];
};
export const PARKING = 12;
/** Stock lines needing action first: nothing on hand, then a red tag, then a yellow one. */
const need = (s: Shelf) => (s.onHand === false ? 0 : s.reorder || s.expired ? 1 : s.expiry ? 2 : 3);

export function activity(figures: Figures, staffed: DepartmentId[] = [], flows: Flow[] = []): Activity {
  const n = (id: FigureId) => figures[id]?.count ?? 0;
  const drawn: Activity["drawn"] = {};
  // Drawn one per row (HR's label keeps its staff count).
  for (const [id, room] of Object.entries(COMPANY_CAPACITY) as [FigureId, number][]) if (figures[id]) drawn[id] = Math.min(room, n(id));
  return {
    cars: Math.min(PARKING, Math.ceil(n("clinic") / 2)),
    trucks: Math.min(COMPANY_BAYS.length, n("purchasing")),
    runs: (figures.factory?.runs ?? []).slice(0, COMPANY_CAPACITY.factory),
    drawn,
    staffed,
    staff: figures.people?.staff ?? [],
    shelves: [...(figures.inventory?.shelves ?? [])].sort((x, y) => need(x) - need(y)).slice(0, drawn.inventory ?? 0),
    flows: flows.flatMap((f) => {
      const way = `${f.kind}:${f.action}`;
      const hop = way === RECEIPT ? RECEIPT_HOP : HOPS[way];
      return hop ? [{ from: hop[0], to: hop[1], look: hop[2], key: flowKey(f) }] : [];
    }),
  };
}

const WORDS: Partial<Record<FigureId, { th: string; en: string; from?: [string, string]; store?: [string, string] }>> = {
  accounting: { th: "ใบแจ้งหนี้รอรับเงิน {n} ใบ", en: "{n} invoices awaiting payment", from: ["ลูกหนี้ค้างรับ", "Receivables"] },
  claims: { th: "ใบเบิกค่าใช้จ่ายรออนุมัติ {n} ใบ", en: "{n} expense claims to approve", from: ["ใบเบิกค่าใช้จ่าย", "Expense claims"] },
  clinic: { th: "รายการขายหน้าร้าน {n} รายการ", en: "{n} shop sales", from: ["ขายหน้าร้าน", "Shop sales"] },
  // {store}: the store's own name from the list rows, or these words when the server sends none.
  inventory: {
    th: "{store} {n} รายการ · ต่ำกว่าจุดสั่งซื้อ {m} · หมดอายุแล้ว {x} · ใกล้หมดอายุ {k}",
    en: "{store}: {n} stock lines · {m} below reorder · {x} expired · {k} near expiry",
    store: ["สินค้าคงคลัง", "Stock"],
  },
  purchasing: { th: "ใบสั่งซื้อรอรับของ {n} ใบ", en: "{n} orders to receive" },
  requisitions: { th: "ใบเบิกพัสดุรออนุมัติ {n} ใบ", en: "{n} requisitions to approve", from: ["ใบเบิกพัสดุ", "Requisitions"] },
  people: { th: "บุคลากร {n} คน", en: "{n} staff" },
  payroll: { th: "รอบเงินเดือนที่ยังไม่ลงบัญชี {n} รอบ", en: "{n} payroll runs not yet posted", from: ["เงินเดือน", "Payroll"] },
  crm: { th: "แชทลูกค้าที่ยังเปิดอยู่ {n} เรื่อง", en: "{n} open customer chats", from: ["แชทลูกค้า", "Customer chats"] },
  documents: { th: "เอกสารสแกนรอตรวจ {n} ฉบับ", en: "{n} scanned documents to check", from: ["เอกสารสแกน", "Scanned documents"] },
  projects: { th: "แผนงานที่มีอยู่ {n} แผน", en: "{n} plans on file" },
  assistant: { th: "ร่างจาก AI รออนุมัติ {n} รายการ", en: "{n} AI drafts to approve", from: ["ผู้ช่วย AI", "AI assistant"] },
  factory: { th: "ชุดข้อมูลนำเข้า {n} ชุด", en: "{n} data imports" },
  devices: { th: "อุปกรณ์ที่เชื่อมต่อ {n} เครื่อง", en: "{n} linked devices" },
  training: { th: "ข้อมูลฝึก AI {n} แหล่ง · {m} ข้อความ", en: "AI training data: {n} sources · {m} messages" },
  knowledge: { th: "คลังความรู้ {n} เรื่อง · {m} ชิ้น", en: "Knowledge store: {n} documents · {m} pieces" },
  graph: { th: "แผนผังความรู้ {n} จุด · {m} เส้นเชื่อม", en: "Knowledge map: {n} points · {m} links" },
  tasks: { th: "งานโรงงานข้อมูลที่กำลังทำ {n} งาน", en: "{n} Data Factory tasks running" },
  settings: { th: "งานค้างหรือรอนานที่ต้องตรวจ {n} รายการ", en: "{n} stuck jobs or long waits to check", from: ["ตรวจสุขภาพระบบ", "Health check"] },
};

const RUN_STATE: Record<Run["state"], [string, string]> = { imported: ["นำเข้าแล้ว", "imported"], approved: ["รอนำเข้า", "waiting"], reverted: ["ถอนคืนแล้ว", "taken back"] };

/** The figure in words and where it came from, for the label's hover card. */
export function describeFigure(id: FigureId, figure: Figure, zoneName: string, th: boolean) {
  const words = WORDS[id] || { th: "{n}", en: "{n}" };
  const count = `${figure.count.toLocaleString()}${figure.more ? "+" : ""}`;
  const time = new Date(figure.at).toLocaleTimeString(th ? "th-TH" : "en-GB", { hour: "2-digit", minute: "2-digit" });
  // A group draws as many as its room has spots for; the rest are named, so the picture never says fewer than the list.
  const room = COMPANY_CAPACITY[id];
  const over =
    // The campus draws nothing for the knowledge map, and its line says so.
    id === "graph" && (figure.count > 0 || (figure.items ?? 0) > 0)
      ? th ? " · ในภาพ 0 จุด 0 เส้น" : " · 0 points 0 links drawn"
      : room != null && figure.count > room ? (th ? ` · ในภาพ ${room} +${figure.count - room}` : ` · ${room} drawn +${figure.count - room}`) : "";
  // The import runs by state, with the rows each group brought in.
  const states = (["imported", "approved", "reverted"] as const).flatMap((state) => {
    const these = (figure.runs ?? []).filter((run) => run.state === state);
    const rows = these.reduce((sum, run) => sum + run.rows, 0).toLocaleString();
    return these.length ? [th ? `${RUN_STATE[state][0]} ${these.length} ชุด ${rows} แถว` : `${these.length} ${RUN_STATE[state][1]}, ${rows} rows`] : [];
  });
  if (figure.moves) return flowWords(figure.moves, time, th);
  // Counts the server did not send are left out with their words, never shown as 0.
  // Out of stock among the lines listed; a page short of the count says at least.
  const out = figure.shelves?.filter((s) => s.onHand === false).length ?? 0;
  const empty = out && `${figure.more || figure.shelves!.length < figure.count ? (th ? "อย่างน้อย " : "at least ") : ""}${out}`;
  const said = figure.items == null ? (th ? words.th : words.en).replace(/ · [^·]*\{m\}.*$/, "") : th ? words.th : words.en;
  return {
    text:
      said
        .replace("{store}", figure.stores?.join(th ? "และ" : " and ") ?? words.store?.[th ? 0 : 1] ?? "")
        .replace("{n}", count)
        .replace("{m}", (figure.items ?? 0).toLocaleString())
        .replace("{x}", (figure.expired ?? 0).toLocaleString())
        .replace("{k}", (figure.expiring ?? 0).toLocaleString()) +
      (empty ? (th ? ` · หมดสต็อก ${empty}` : ` · ${empty} out of stock`) : "") +
      (states.length ? `: ${states.join(" · ")}` : "") +
      over +
      // A bay's fill says on hand or not, never how much.
      (figure.shelves ? (th ? " · ชั้นวางบอกสถานะ ไม่ใช่จำนวน" : " · shelves show status, not quantity") : ""),
    source: `${th ? "จาก" : "From"} ${words.from?.[th ? 0 : 1] ?? zoneName} · ${th ? "อัปเดต" : "updated"} ${time}`,
  };
}

/** A zone's recent records on its card: the window, receipts apart from transfers (whose way the record does not say),
 * records sent on and received, "at least" once the reply is full, and a failed refresh with the last good time. */
function flowWords(m: Moves, time: string, th: boolean) {
  const n = (v: number) => `${m.least ? (th ? "อย่างน้อย " : "at least ") : ""}${v}`;
  const parts = [
    m.receipts && (th ? `รับของเข้าตามใบสั่งซื้อ ${n(m.receipts)} ครั้ง` : `${n(m.receipts)} PO receipts in`),
    m.transfers && (th ? `โอนสต็อกระหว่างคลัง ${n(m.transfers)} ครั้ง ไม่ทราบทิศทาง` : `${n(m.transfers)} stock transfers between stores, direction unknown`),
    m.sent && (th ? `ส่งต่อ ${n(m.sent)} รายการ` : `${n(m.sent)} records sent on`),
    m.received && (th ? `รับเข้า ${n(m.received)} รายการ` : `${n(m.received)} records received`),
  ].filter(Boolean);
  return {
    text: `${th ? `${m.days} วันล่าสุด` : `Last ${m.days} days`}: ${parts.join(" · ")}`,
    source: `${th ? "จาก ความเคลื่อนไหวล่าสุด · อัปเดต" : "From recent activity · updated"} ${time}${m.failed ? (th ? " · รีเฟรชไม่สำเร็จ" : " · refresh failed") : ""}`,
  };
}

/** The departments' budgets the card names one by one; it counts the rest. */
export const GAUGES = 8;

/** The scene's own counts on a zone's hover card, in words: a line only for the values the server sent, and no code or
 * name. HR holds the holiday calendar, the meetings and the chat; the AI centre the caller's AI conversations and
 * reminders. */
export function sceneFacts(zone: DepartmentId, s: SceneCounts, th: boolean, at: number) {
  const time = new Date(at).toLocaleTimeString(th ? "th-TH" : "en-GB", { hour: "2-digit", minute: "2-digit" });
  const lines: { key: string; text: string; source: string }[] = [];
  const say = (key: string, thai: string, english: string, from: [string, string]) =>
    lines.push({ key, text: th ? thai : english, source: `${th ? "จาก" : "From"} ${th ? from[0] : from[1]} · ${th ? "อัปเดต" : "updated"} ${time}` });
  const n = (v: number) => v.toLocaleString();
  if (zone === "people") {
    if (s.holiday_today) say("holiday", "วันนี้เป็นวันหยุด", "Today is a holiday", ["ปฏิทินวันหยุด", "Holiday calendar"]);
    if (s.meetings_today != null) {
      const live = s.meetings_live ? (th ? ` · กำลังประชุม ${n(s.meetings_live)}` : ` · ${n(s.meetings_live)} live`) : "";
      const seated = s.meeting_people != null ? (th ? ` · คนในห้องประชุมที่คุณอยู่ ${n(s.meeting_people)} คน` : ` · ${n(s.meeting_people)} people in your meetings`) : "";
      say("meetings", `การประชุมวันนี้ ${n(s.meetings_today)} รายการ${live}${seated}`, `${n(s.meetings_today)} meetings today${live}${seated}`, ["ปฏิทินและการประชุม", "Meetings"]);
    }
    if (s.chat_unread != null) say("chat", `ข้อความที่คุณยังไม่ได้อ่าน ${n(s.chat_unread)} ข้อความ`, `${n(s.chat_unread)} unread messages for you`, ["แชทองค์กร", "Team chat"]);
  }
  if (zone === "assistant") {
    if (s.ai_conversations_today != null) say("ai", `บทสนทนากับ AI ของคุณวันนี้ ${n(s.ai_conversations_today)} เรื่อง`, `${n(s.ai_conversations_today)} of your AI conversations today`, ["ศูนย์ AI", "AI centre"]);
    if (s.reminders_today != null) say("reminders", `การเตือนของคุณวันนี้ ${n(s.reminders_today)} รายการ`, `${n(s.reminders_today)} of your reminders today`, ["แชทองค์กร", "Team chat"]);
  }
  if (zone === "settings" && s.security_events_24h != null) {
    say("security", `เหตุการณ์ด้านความปลอดภัยใน 24 ชั่วโมง ${n(s.security_events_24h)} ครั้ง`, `${n(s.security_events_24h)} security events in 24 hours`, ["บันทึกความปลอดภัย", "Security log"]);
  }
  // An empty list says nothing: no department whose budget the viewer may read.
  if (zone === "projects" && s.budget_use?.length) {
    const shown = s.budget_use.slice(0, GAUGES).map((used) => `${n(used)}%`).join(" · ");
    const rest = s.budget_use.length > GAUGES ? ` · +${s.budget_use.length - GAUGES}` : "";
    say("budget", `งบที่ใช้ไปแล้ว ${shown}${rest}`, `Budget used: ${shown}${rest}`, ["งบประมาณแผนก", "Department budgets"]);
  }
  return lines;
}
