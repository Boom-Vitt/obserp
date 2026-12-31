// Pure data mapping for the Data Factory graph view: colours, sizes, merging,
// label placement and the "Show me why" answer path. No DOM, so vitest covers it.
import type { GraphViewEdge, GraphViewNode, GraphViewResult, PipelineRun } from "./dataFactoryClient";

export const GRAPH_TYPES = ["person", "department", "document", "product", "customer", "vendor", "account", "category", "bot", "erp_record", "other"] as const;
export type GraphType = (typeof GRAPH_TYPES)[number];

export const GRAPH_TYPE_LABELS: Record<GraphType, { th: string; en: string }> = {
  person: { th: "บุคคล", en: "Person" },
  department: { th: "หน่วยงาน", en: "Department" },
  document: { th: "เอกสาร", en: "Document" },
  product: { th: "สินค้า", en: "Product" },
  customer: { th: "ลูกค้า", en: "Customer" },
  vendor: { th: "ผู้ขาย", en: "Vendor" },
  account: { th: "บัญชี", en: "Account" },
  category: { th: "หมวดหมู่", en: "Category" },
  bot: { th: "บอท AI", en: "AI Bot" },
  erp_record: { th: "ข้อมูล ERP", en: "ERP Record" },
  other: { th: "อื่น ๆ", en: "Other" },
};

interface GraphPalette {
  field: string;
  ink: string;
  link: string;
  pulse: string;
  types: Record<GraphType, string>;
}

export const GRAPH_PALETTES: Record<"dark" | "light", GraphPalette> = {
  dark: {
    field: "#0b1222",
    ink: "#e8edf7",
    link: "#8fa3c8",
    pulse: "#fde68a",
    types: {
      person: "#f472b6",
      department: "#fbbf24",
      document: "#60a5fa",
      product: "#34d399",
      customer: "#a78bfa",
      vendor: "#fb923c",
      account: "#22d3ee",
      category: "#c084fc",
      bot: "#2dd4bf",
      erp_record: "#facc15",
      other: "#94a3b8",
    },
  },
  light: {
    field: "#f4efe4",
    ink: "#1f2433",
    link: "#5b6478",
    pulse: "#b45309",
    types: {
      person: "#be185d",
      department: "#a16207",
      document: "#1d4ed8",
      product: "#047857",
      customer: "#6d28d9",
      vendor: "#c2410c",
      account: "#0e7490",
      category: "#7e22ce",
      bot: "#0f766e",
      erp_record: "#b45309",
      other: "#475569",
    },
  },
};

export const GRAPH_LABEL_PX = 16;

function luminance(hex: string): number {
  const ch = [1, 3, 5].map((i) => {
    const v = parseInt(hex.slice(i, i + 2), 16) / 255;
    return v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * ch[0] + 0.7152 * ch[1] + 0.0722 * ch[2];
}

/** WCAG contrast ratio of two #rrggbb colours. */
export function contrastRatio(a: string, b: string): number {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x);
  return (hi + 0.05) / (lo + 0.05);
}

export function graphType(node: Pick<GraphViewNode, "type">): GraphType {
  return (GRAPH_TYPES as readonly string[]).includes(node.type) ? (node.type as GraphType) : "other";
}

/** Node radius in world units: more links, bigger neuron. */
export function nodeRadius(degree: number): number {
  return Math.min(22, 4 + Math.sqrt(Math.max(0, degree)) * 1.6);
}

/** The pan and zoom that frame these nodes (world centre and radius) in a w×h canvas, `margin` px clear of every
 * edge. Null while the canvas has no room yet or nothing is shown, so the caller fits on a later frame. */
export function fitView(nodes: { x?: number; y?: number; r: number }[], w: number, h: number, margin = 40): { x: number; y: number; k: number } | null {
  if (!nodes.length || w <= 2 * margin || h <= 2 * margin) return null;
  let minX = Infinity, minY = Infinity, maxX = -Infinity, maxY = -Infinity;
  for (const n of nodes) {
    const x = n.x ?? 0, y = n.y ?? 0;
    minX = Math.min(minX, x - n.r);
    maxX = Math.max(maxX, x + n.r);
    minY = Math.min(minY, y - n.r);
    maxY = Math.max(maxY, y + n.r);
  }
  const k = Math.min(2, Math.max(0.02, Math.min((w - 2 * margin) / (maxX - minX), (h - 2 * margin) / (maxY - minY))));
  return { k, x: w / 2 - ((minX + maxX) / 2) * k, y: h / 2 - ((minY + maxY) / 2) * k };
}

export const edgeKey = (e: Pick<GraphViewEdge, "src" | "dst" | "relation">) => `${e.src}\u0000${e.dst}\u0000${e.relation}`;

export interface GraphData {
  nodes: GraphViewNode[];
  edges: GraphViewEdge[];
}

/** Adds a server slice to what is already shown. Links whose ends are not both known are dropped. */
export function mergeGraph(base: GraphData, more: Pick<GraphViewResult, "nodes" | "edges">): GraphData {
  const nodes = new Map(base.nodes.map((n) => [n.id, n]));
  for (const n of more.nodes ?? []) if (!nodes.has(n.id)) nodes.set(n.id, n);
  const edges = new Map(base.edges.map((e) => [edgeKey(e), e]));
  for (const e of more.edges ?? []) if (nodes.has(e.src) && nodes.has(e.dst)) edges.set(edgeKey(e), e);
  return { nodes: [...nodes.values()], edges: [...edges.values()] };
}

export function typeCounts(nodes: GraphViewNode[]): Record<GraphType, number> {
  const counts = Object.fromEntries(GRAPH_TYPES.map((t) => [t, 0])) as Record<GraphType, number>;
  for (const n of nodes) counts[graphType(n)] += 1;
  return counts;
}

/** What the AI answer used, as the chat meta event sends it. */
export interface GraphAnswerPath {
  hits: { id: string; label: string; snippet?: string; path?: string }[];
  edges: { src_id: string; dst_id: string; relation: string }[];
}

export const GRAPH_WHY_KEY = "obserp:df-graph-why";

export function readAnswerPath(raw: string | null): GraphAnswerPath | null {
  if (!raw) return null;
  try {
    const v = JSON.parse(raw) as Partial<GraphAnswerPath>;
    const hits = Array.isArray(v.hits) ? v.hits.filter((h) => h && typeof h.id === "string") : [];
    if (hits.length === 0) return null;
    const edges = Array.isArray(v.edges) ? v.edges.filter((e) => e && typeof e.src_id === "string" && typeof e.dst_id === "string") : [];
    return { hits, edges };
  } catch {
    return null;
  }
}

/** Nodes and links of the answer that this viewer actually received. */
export function litSets(data: GraphData, why: GraphAnswerPath | null): { nodes: Set<string>; edges: Set<string> } {
  const nodes = new Set<string>();
  const edges = new Set<string>();
  if (!why) return { nodes, edges };
  const known = new Set(data.nodes.map((n) => n.id));
  for (const h of why.hits) if (known.has(h.id)) nodes.add(h.id);
  const used = new Set(why.edges.flatMap((e) => [`${e.src_id}\u0000${e.dst_id}`, `${e.dst_id}\u0000${e.src_id}`]));
  for (const e of data.edges) {
    // A link is on the path when the answer named it, or when it joins two nodes the answer used.
    if (used.has(`${e.src}\u0000${e.dst}`) || (nodes.has(e.src) && nodes.has(e.dst))) {
      if (known.has(e.src) && known.has(e.dst)) edges.add(edgeKey(e));
    }
  }
  return { nodes, edges };
}

const INGEST_PULSE_MS = 5 * 60_000;

/** Links written by the latest pipeline run, while it runs or for five minutes after. Otherwise none. */
export function recentIngestEdges(edges: GraphViewEdge[], run: PipelineRun | null | undefined, nowMs: number): Set<string> {
  const out = new Set<string>();
  if (!run?.started_at) return out;
  const started = Date.parse(run.started_at);
  const ended = Date.parse(run.finished_at || run.updated_at || "");
  const live = run.status === "running" || (Number.isFinite(ended) && nowMs - ended < INGEST_PULSE_MS);
  if (!Number.isFinite(started) || !live) return out;
  for (const e of edges) {
    const at = Date.parse(e.updated_at);
    if (Number.isFinite(at) && at >= started) out.add(edgeKey(e));
    if (out.size >= 200) break; // enough light to read as activity; keeps the frame cheap
  }
  return out;
}

export interface LabelBox {
  id: string;
  text: string;
  x: number;
  y: number;
  w: number;
  h: number;
}

/** How many labels the plain nodes share at a zoom level: a few at the overview, more as the user zooms in. */
export function labelBudget(zoom: number): number {
  return Math.round(Math.min(80, Math.max(6, 14 * zoom)));
}

/**
 * Greedy label placement in screen space. Candidates come strongest first. A label sits under its node, or
 * above it when that is taken, and slides sideways to stay inside the canvas; one that would still touch a
 * placed label or be cut by an edge is hidden. `keep` candidates (the picked or hovered node, the answer path,
 * their neighbours) do not count against `max`.
 */
export function placeLabels(
  candidates: { id: string; text: string; cx: number; cy: number; r: number; w: number; keep?: boolean }[],
  width: number,
  height: number,
  max = 80,
): LabelBox[] {
  const placed: LabelBox[] = [];
  const h = GRAPH_LABEL_PX * 1.5; // Thai stacks tone marks above and vowels below the line
  let free = max;
  for (const c of candidates) {
    if ((!c.keep && free <= 0) || c.w > width - 8) continue;
    const x = Math.min(width - 4 - c.w, Math.max(4, c.cx - c.w / 2));
    for (const y of [c.cy + c.r + 4, c.cy - c.r - 4 - h]) {
      if (y < 4 || y + h > height - 4) continue;
      if (placed.some((p) => x < p.x + p.w + 6 && p.x < x + c.w + 6 && y < p.y + p.h + 2 && p.y < y + h + 2)) continue;
      placed.push({ id: c.id, text: c.text, x, y, w: c.w, h });
      if (!c.keep) free--;
      break;
    }
  }
  return placed;
}
