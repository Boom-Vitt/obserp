import { useQuery } from "@tanstack/react-query";
import { forceCenter, forceLink, forceManyBody, forceSimulation, forceX, forceY, type Simulation, type SimulationNodeDatum } from "d3-force";
import { Maximize2, Search, Waypoints, X } from "lucide-react";
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type FormEvent, type KeyboardEvent as ReactKeyboardEvent } from "react";
import { neutralAiText } from "../../lib/aiNames";
import { useI18n } from "../../lib/i18n";
import { fetchLibraryGraph } from "../../lib/libraryApi";
import { useTheme } from "../../lib/theme";
import { dataFactoryErrorText, fetchDataFactoryGraphView, type GraphViewNode } from "./dataFactoryClient";
import {
  GRAPH_LABEL_PX,
  GRAPH_PALETTES,
  GRAPH_TYPES,
  GRAPH_TYPE_LABELS,
  GRAPH_WHY_KEY,
  edgeKey,
  fitView,
  graphType,
  litSets,
  mergeGraph,
  nodeRadius,
  labelBudget,
  placeLabels,
  readAnswerPath,
  recentIngestEdges,
  typeCounts,
  type GraphAnswerPath,
  type GraphData,
  type GraphType,
  type LabelBox,
} from "./dataFactoryGraphModel";

type SimNode = SimulationNodeDatum & { id: string; node: GraphViewNode; r: number; type: GraphType; labelW: number; hub: boolean };
type SimLink = { source: SimNode; target: SimNode; key: string; bend: number };
type View = { x: number; y: number; k: number };

const EMPTY: GraphData = { nodes: [], edges: [] };
// Labels the server takes from AI-tool logs read as a neutral name; ids stay as they are.
const neutralLabels = <G extends GraphData>(g: G): G => ({ ...g, nodes: g.nodes.map((n) => ({ ...n, label: neutralAiText(n.label) })) });
const LABEL_FONT = `${GRAPH_LABEL_PX}px "Sarabun", "Noto Sans Thai", system-ui, sans-serif`;
// The field stays dark in both app themes: the glow that makes it read as neurons needs a dark ground.
const pal = GRAPH_PALETTES.dark;
const FIRE_MS = 900;
const SPRITE_REACH = 3; // the glow ends three body radii out
export const TOUCH_HIT_RADIUS_PX = 22;
export const TOUCH_DRAG_SLOP_PX = 12;

export function graphNodeHitRadius(nodeRadiusPx: number, scale: number, pointerType?: string): number {
  const minRadius = pointerType === "touch" ? TOUCH_HIT_RADIUS_PX : 10;
  return Math.max(minRadius, nodeRadiusPx * scale + 4);
}

export function graphDragSlop(pointerType?: string): number {
  return pointerType === "touch" ? TOUCH_DRAG_SLOP_PX : 4;
}

export function pinchStep(
  a: { x: number; y: number },
  b: { x: number; y: number },
  prevDist: number,
): { dist: number; cx: number; cy: number; factor: number } {
  const dist = Math.hypot(b.x - a.x, b.y - a.y);
  return {
    dist,
    cx: (a.x + b.x) / 2,
    cy: (a.y + b.y) / 2,
    factor: prevDist > 0 && dist > 0 ? dist / prevDist : 1,
  };
}

/** One cell body with its glow, drawn once per type and stamped per node. */
function cellSprite(color: string, compact: boolean): HTMLCanvasElement {
  const c = document.createElement("canvas");
  c.width = c.height = 240;
  const g = c.getContext("2d");
  if (!g) return c;
  const body = 120 / SPRITE_REACH;
  const glow = g.createRadialGradient(120, 120, body * 0.8, 120, 120, 120);
  glow.addColorStop(0, color + (compact ? "20" : "80"));
  glow.addColorStop(0.35, color + (compact ? "0c" : "2e"));
  glow.addColorStop(1, `${color}00`);
  g.fillStyle = glow;
  g.fillRect(0, 0, 240, 240);
  const soma = g.createRadialGradient(120 - body * 0.3, 120 - body * 0.3, 1, 120, 120, body);
  soma.addColorStop(0, "#ffffff");
  soma.addColorStop(0.45, color);
  soma.addColorStop(1, color);
  g.fillStyle = soma;
  g.beginPath();
  g.arc(120, 120, body, 0, Math.PI * 2);
  g.fill();
  return c;
}

function readWhy(): GraphAnswerPath | null {
  try {
    return readAnswerPath(window.sessionStorage.getItem(GRAPH_WHY_KEY));
  } catch {
    return null;
  }
}

export interface DataFactoryGraphViewProps {
  source?: "factory" | "library";
  category?: string;
  egoId?: string;
  onSelectNode?: (node: GraphViewNode) => void;
  onClearNode?: (id: string) => void;
  defaultListOpen?: boolean;
}

export function DataFactoryGraphView({
  source = "factory",
  category = "",
  egoId = "",
  onSelectNode,
  onClearNode,
  defaultListOpen = false,
}: DataFactoryGraphViewProps = {}) {
  const { locale } = useI18n();
  const th = locale === "th";
  const { resolvedTheme } = useTheme();
  const palette = GRAPH_PALETTES[resolvedTheme === "light" ? "light" : "dark"]; // legend dots sit on the app surface

  const [why, setWhy] = useState<GraphAnswerPath | null>(readWhy);
  const [extra, setExtra] = useState<GraphData>(EMPTY);
  const [hidden, setHidden] = useState<Set<GraphType>>(() => new Set());
  const [selectedId, setSelectedId] = useState("");
  const sideRef = useRef<HTMLElement>(null);
  const titleRef = useRef<HTMLElement>(null);
  const neighbourButtons = useRef(new Map<string, HTMLButtonElement>());
  const returnPoint = useRef<{ nodeId: string; itemId: string; top: number } | null>(null);
  const [query, setQuery] = useState("");
  const [notice, setNotice] = useState<string | { miss: string }>("");
  const [listOpen, setListOpen] = useState(defaultListOpen);

  useEffect(() => {
    setExtra(EMPTY);
  }, [source, category, egoId]);

  const overview = useQuery({
    queryKey: source === "library" ? ["library", "graph", category, egoId] : ["ai", "data-factory", "graph-view"],
    queryFn: () =>
      (source === "library"
        ? fetchLibraryGraph({ category: category || undefined, egoId: egoId || undefined, hops: 1, limit: 180 })
        : fetchDataFactoryGraphView()
      ).then(neutralLabels),
    retry: false,
  });
  const data = useMemo(() => mergeGraph(overview.data ?? EMPTY, extra), [overview.data, extra]);
  const lit = useMemo(() => litSets(data, why), [data, why]);
  const counts = useMemo(() => typeCounts(data.nodes), [data.nodes]);
  const visibleNodes = useMemo(() => data.nodes.filter((n) => !hidden.has(graphType(n))), [data.nodes, hidden]);
  const shownLinks = useMemo(() => {
    const ids = new Set(visibleNodes.map(n => n.id));
    return data.edges.filter(e => ids.has(e.src) && ids.has(e.dst)).length;
  }, [data.edges, visibleNodes]);
  const byId = useMemo(() => new Map(data.nodes.map((n) => [n.id, n])), [data.nodes]);
  const selected = byId.get(selectedId);
  const selectedType = selected && graphType(selected);

  useLayoutEffect(() => {
    returnPoint.current = null;
  }, [source, category, egoId, data, why, locale]);

  // A shorter neighbour can clamp scrollTop. Restore only after the original rows are back.
  useLayoutEffect(() => {
    const side = sideRef.current;
    if (!side || !selectedId) return;
    const point = returnPoint.current;
    if (point?.nodeId === selectedId) {
      returnPoint.current = null;
      const row = neighbourButtons.current.get(point.itemId);
      side.scrollTop = row ? point.top : 0;
      row?.focus({ preventScroll: true });
    } else if (point && titleRef.current) {
      const title = titleRef.current;
      side.scrollTop = why ? side.scrollTop + title.getBoundingClientRect().top - side.getBoundingClientRect().top : 0;
      title.focus({ preventScroll: true });
    } else if (!why) side.scrollTop = 0;
  }, [selectedId, why]);

  // A miss only describes the labels that were included in that search.
  useEffect(() => {
    setNotice(current => typeof current === "string" ? current : "");
  }, [visibleNodes]);

  const expand = useCallback(async (ids: string[]) => {
    const uniqueIds = [...new Set(ids.map((id) => id.trim()).filter(Boolean))].slice(0, 50);
    if (uniqueIds.length === 0) return;
    try {
      if (source === "library") {
        // Fetch every requested answer-path / expanded node so whyIds[1..] are preserved in library mode.
        const settled = await Promise.allSettled(
          uniqueIds.map((id) => fetchLibraryGraph({ egoId: id, hops: 1, limit: 180 }).then(neutralLabels)),
        );
        const slices: GraphData[] = [];
        let firstErr: unknown;
        for (const r of settled) {
          if (r.status === "fulfilled") slices.push(r.value);
          else if (firstErr === undefined) firstErr = r.reason;
        }
        if (slices.length === 0) {
          if (firstErr !== undefined) throw firstErr;
          return;
        }
        setExtra((prev) => slices.reduce((acc, slice) => mergeGraph(acc, slice), prev));
        return;
      }
      const more = neutralLabels(await fetchDataFactoryGraphView(uniqueIds));
      setExtra((prev) => mergeGraph(prev, more));
    } catch (err) {
      setNotice(dataFactoryErrorText(err, th));
    }
  }, [source, th]);

  // The answer's nodes may sit outside the top-by-links overview: fetch them (the server still applies the role filter).
  const whyIds = why?.hits.map((h) => h.id).join("\n") ?? "";
  useEffect(() => {
    if (whyIds) void expand(whyIds.split("\n"));
  }, [whyIds, expand]);

  // ---- canvas state lives in refs: React renders the chrome, the loop draws the field ----
  const wrapRef = useRef<HTMLDivElement>(null);
  const canvasRef = useRef<HTMLCanvasElement>(null);
  const simRef = useRef<Simulation<SimNode, SimLink> | null>(null);
  const nodesRef = useRef(new Map<string, SimNode>());
  const linksRef = useRef<SimLink[]>([]);
  const viewRef = useRef<View>({ x: 0, y: 0, k: 1 });
  const flyRef = useRef<View | null>(null);
  const autoFitRef = useRef(true);
  const rafRef = useRef(0);
  const drawRef = useRef<() => void>(() => {});
  const live = useRef({ hidden, lit, selectedId, hoverId: "", fire: null as { id: string; at: number } | null, pulses: new Set<string>(), reduced: false });
  const lastRun = overview.data?.last_run;
  live.current.hidden = hidden;
  live.current.lit = lit;
  live.current.selectedId = selectedId;

  const kick = useCallback(() => {
    if (!rafRef.current) rafRef.current = requestAnimationFrame(() => drawRef.current());
  }, []);

  // Sync server data into the simulation, keeping positions of nodes already on the field.
  useEffect(() => {
    const canvas = canvasRef.current;
    const ctx = canvas?.getContext("2d");
    if (!ctx) return;
    const known = nodesRef.current;
    // Hubs: the top twentieth by links, when they have a few.
    const hubAt = Math.max(3, [...data.nodes].map((n) => n.degree).sort((a, b) => b - a)[Math.floor(data.nodes.length / 20)] ?? 0);
    const next = new Map<string, SimNode>();
    const fresh: SimNode[] = [];
    for (const n of data.nodes) {
      const old = known.get(n.id);
      const sn: SimNode = old ?? { id: n.id, node: n, r: nodeRadius(n.degree), type: graphType(n), labelW: 0, hub: false };
      sn.node = n;
      sn.hub = n.degree >= hubAt;
      if (!old) fresh.push(sn);
      next.set(n.id, sn);
    }
    const links: SimLink[] = [];
    for (const e of data.edges) {
      const source = next.get(e.src);
      const target = next.get(e.dst);
      if (source && target && source !== target) links.push({ source, target, key: edgeKey(e), bend: links.length % 2 ? 0.14 : -0.14 });
    }
    // A new node starts beside a neighbour that is already placed, else on a seeded spiral.
    const spread = 30 * Math.sqrt(data.nodes.length || 1);
    fresh.forEach((sn, i) => {
      const near = links.find((l) => (l.source === sn && l.target.x != null) || (l.target === sn && l.source.x != null));
      const anchor = near ? (near.source === sn ? near.target : near.source) : null;
      const a = i * 2.399963;
      const d = anchor ? 40 : spread * Math.sqrt((i + 1) / fresh.length);
      sn.x = (anchor?.x ?? 0) + Math.cos(a) * d;
      sn.y = (anchor?.y ?? 0) + Math.sin(a) * d;
    });
    const firstLoad = known.size === 0;
    nodesRef.current = next;
    linksRef.current = links;
    const big = next.size > 2000;
    const linked = new Set(links.flatMap((l) => [l.source, l.target]));
    // Pull to the middle: weak for linked nodes, firm for those with no link on screen, which the rest would
    // otherwise push far out and shrink the linked mass into a small ball once the view frames them all.
    const pull = (n: SimNode) => (linked.has(n) ? 0.06 : 0.5);
    simRef.current?.stop();
    simRef.current = forceSimulation<SimNode, SimLink>([...next.values()])
      .force("charge", forceManyBody<SimNode>().strength(big ? -40 : -160).theta(big ? 1.4 : 0.9).distanceMax(big ? 500 : 900))
      .force("link", forceLink<SimNode, SimLink>(links).distance(big ? 40 : 70).strength(big ? 0.15 : 0.3))
      .force("center", forceCenter(0, 0))
      .force("x", forceX<SimNode>(0).strength(pull))
      .force("y", forceY<SimNode>(0).strength(pull))
      .alphaDecay(big ? 0.035 : 0.0228)
      .alpha(firstLoad ? 1 : 0.35)
      .stop();
    if (firstLoad) autoFitRef.current = true;
    kick();
  }, [data, kick]);

  // Pulses come only from real events: links the latest pipeline run wrote, and the answer path.
  useEffect(() => {
    const mq = window.matchMedia?.("(prefers-reduced-motion: reduce)");
    live.current.reduced = Boolean(mq?.matches);
    const refresh = () => {
      const p = recentIngestEdges(data.edges, lastRun, Date.now());
      for (const k of lit.edges) p.add(k);
      live.current.pulses = p;
      kick();
    };
    refresh();
    const timer = window.setInterval(refresh, 30_000); // lets ingest pulses end on time
    return () => window.clearInterval(timer);
  }, [data.edges, lastRun, lit, kick]);

  useEffect(() => {
    const canvas = canvasRef.current;
    const wrap = wrapRef.current;
    const ctx = canvas?.getContext("2d");
    if (!canvas || !wrap || !ctx) return;
    let cssW = 0;
    let cssH = 0;
    let compact = false;
    let sprites: Record<GraphType, HTMLCanvasElement>;
    const resize = () => {
      const dpr = Math.min(window.devicePixelRatio || 1, 2);
      cssW = wrap.clientWidth;
      cssH = wrap.clientHeight;
      const constrained = source === "library" && cssW < 800;
      if (!sprites || constrained !== compact) {
        compact = constrained;
        sprites = Object.fromEntries(GRAPH_TYPES.map(t => [t, cellSprite(pal.types[t], compact)])) as typeof sprites;
      }
      canvas.width = Math.round(cssW * dpr);
      canvas.height = Math.round(cssH * dpr);
      cancelAnimationFrame(rafRef.current); // one loop only
      drawRef.current(); // sizing clears the canvas: redraw in the same frame, no blank flash
    };
    const ro = new ResizeObserver(resize);
    ro.observe(wrap);
    resize();

    // A web font that loads after the first frame changes every label's width: measure again.
    const remeasure = () => {
      for (const n of nodesRef.current.values()) n.labelW = 0;
      kick();
    };
    document.fonts?.addEventListener?.("loadingdone", remeasure);

    drawRef.current = () => {
      rafRef.current = 0;
      const drawStart = performance.now();
      const sim = simRef.current;
      const { hidden: hid, lit: litNow, selectedId: sel, pulses, reduced } = live.current;
      const nodes = [...nodesRef.current.values()];
      const settling = Boolean(sim && sim.alpha() > sim.alphaMin());
      if (settling) sim?.tick();

      const view = viewRef.current;
      const target = autoFitRef.current ? fitView(nodes.filter((n) => !hid.has(n.type)), cssW, cssH) : null;
      if (target && settling) {
        // While the layout moves, the frame follows it exactly, so the first frame is already fitted.
        Object.assign(view, target);
        flyRef.current = null;
      } else if (target) {
        flyRef.current = target;
        autoFitRef.current = false;
      }
      const fly = flyRef.current;
      if (fly) {
        const t = reduced ? 1 : 0.18;
        view.x += (fly.x - view.x) * t;
        view.y += (fly.y - view.y) * t;
        view.k += (fly.k - view.k) * t;
        if (Math.abs(fly.x - view.x) + Math.abs(fly.y - view.y) < 0.5 && Math.abs(fly.k - view.k) < 0.002) {
          Object.assign(view, fly);
          flyRef.current = null;
        }
      }

      const dpr = canvas.width / Math.max(1, cssW);
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
      ctx.globalAlpha = 1;
      ctx.fillStyle = pal.field;
      ctx.fillRect(0, 0, cssW, cssH);
      const depth = ctx.createRadialGradient(cssW / 2, cssH / 2, 0, cssW / 2, cssH / 2, Math.max(cssW, cssH) * 0.7);
      depth.addColorStop(0, "#16223f");
      depth.addColorStop(1, pal.field);
      ctx.fillStyle = depth;
      ctx.fillRect(0, 0, cssW, cssH);
      const sx = (n: SimNode) => (n.x ?? 0) * view.k + view.x;
      const sy = (n: SimNode) => (n.y ?? 0) * view.k + view.y;
      const sr = (n: SimNode) => Math.max(1.5, n.r * Math.min(1.6, Math.max(0.35, view.k)));
      const focus = litNow.nodes.size > 0;
      const now = performance.now();

      // A link is a bent fibre from source to target; q holds its ends and control point on screen.
      const links = linksRef.current;
      const q = { ax: 0, ay: 0, bx: 0, by: 0, cx: 0, cy: 0 };
      const geom = (l: SimLink) => {
        if (hid.has(l.source.type) || hid.has(l.target.type)) return false;
        const ax = sx(l.source), ay = sy(l.source), bx = sx(l.target), by = sy(l.target);
        if (Math.max(ax, bx) < 0 || Math.min(ax, bx) > cssW || Math.max(ay, by) < 0 || Math.min(ay, by) > cssH) return false;
        q.ax = ax; q.ay = ay; q.bx = bx; q.by = by;
        q.cx = (ax + bx) / 2 - (by - ay) * l.bend;
        q.cy = (ay + by) / 2 + (bx - ax) * l.bend;
        return true;
      };
      const dot = (t: number) => {
        const u = 1 - t;
        const x = u * u * q.ax + 2 * u * t * q.cx + t * t * q.bx;
        const y = u * u * q.ay + 2 * u * t * q.cy + t * t * q.by;
        ctx.globalAlpha = 0.25;
        ctx.beginPath();
        ctx.arc(x, y, 7, 0, Math.PI * 2);
        ctx.fill();
        ctx.globalAlpha = 1;
        ctx.beginPath();
        ctx.arc(x, y, 3, 0, Math.PI * 2);
        ctx.fill();
      };

      // Dendrites: each fibre leaves the bigger cell body wide, tapers to the other and ends in a synapse knob.
      // A big graph keeps the bend and drops the taper, which is what holds its frame rate.
      const fancy = links.length <= 3000;
      ctx.fillStyle = pal.link;
      ctx.strokeStyle = pal.link;
      ctx.lineWidth = fancy ? 0.7 : 1;
      ctx.globalAlpha = focus ? 0.12 : fancy ? 0.4 : 0.2;
      ctx.beginPath();
      for (const l of links) {
        if (litNow.edges.has(l.key) || !geom(l)) continue;
        if (!fancy) {
          ctx.moveTo(q.ax, q.ay);
          ctx.quadraticCurveTo(q.cx, q.cy, q.bx, q.by);
          continue;
        }
        const fromSource = l.source.r >= l.target.r;
        const head = fromSource ? l.source : l.target;
        const hx = fromSource ? q.ax : q.bx, hy = fromSource ? q.ay : q.by;
        const tx = fromSource ? q.bx : q.ax, ty = fromSource ? q.by : q.ay;
        const len = Math.hypot(tx - hx, ty - hy);
        if (len < 2) continue;
        const w = Math.min(3.5, Math.max(1, sr(head) * 0.4)) / len;
        const nx = -(ty - hy) * w, ny = (tx - hx) * w;
        ctx.moveTo(hx + nx, hy + ny);
        ctx.quadraticCurveTo(q.cx, q.cy, tx, ty);
        ctx.quadraticCurveTo(q.cx, q.cy, hx - nx, hy - ny);
        ctx.closePath();
        const knob = sr(fromSource ? l.target : l.source) + 3;
        if (len > knob * 3) {
          const d = Math.hypot(q.cx - tx, q.cy - ty) || 1;
          const px = tx + ((q.cx - tx) / d) * knob, py = ty + ((q.cy - ty) / d) * knob;
          ctx.moveTo(px + 1.8, py);
          ctx.arc(px, py, 1.8, 0, Math.PI * 2);
        }
      }
      if (fancy) ctx.fill();
      ctx.stroke();
      if (litNow.edges.size > 0) {
        ctx.globalAlpha = 0.95;
        ctx.lineWidth = 2.5;
        ctx.strokeStyle = pal.pulse;
        ctx.beginPath();
        for (const l of links) {
          if (!litNow.edges.has(l.key) || !geom(l)) continue;
          ctx.moveTo(q.ax, q.ay);
          ctx.quadraticCurveTo(q.cx, q.cy, q.bx, q.by);
        }
        ctx.stroke();
      }

      // Light travels only for a real event: a link the latest run wrote, the answer path, or the node the user just picked.
      let travelling = 0;
      const pulsing = pulses.size > 0 && !reduced;
      const fire = live.current.fire;
      const fireT = fire && !reduced ? (now - fire.at) / FIRE_MS : 1;
      if (fireT >= 1) live.current.fire = null;
      ctx.fillStyle = pal.pulse;
      if (pulsing || fireT < 1) {
        let i = 0;
        for (const l of links) {
          const fired = fireT < 1 && (l.source.id === fire?.id || l.target.id === fire?.id);
          const carries = pulsing && pulses.has(l.key);
          if ((!fired && !carries) || !geom(l)) continue;
          if (carries) dot((now / 1600 + (i++ % 7) / 7) % 1);
          if (fired) dot(l.source.id === fire?.id ? fireT : 1 - fireT); // outwards from the picked node, once
          travelling++;
        }
      }
      canvas.dataset.pulses = String(travelling); // read by the spec

      // Neurons: a glowing cell body per node, drawn from one sprite per type. The most-linked get a wider glow.
      const onScreen: SimNode[] = [];
      for (const pass of focus ? [0, 1] : [1]) {
        ctx.globalAlpha = pass === 0 ? 0.22 : 1;
        for (const n of nodes) {
          if (hid.has(n.type)) continue;
          const dim = focus && !litNow.nodes.has(n.id) && n.id !== sel;
          if (dim !== (pass === 0)) continue;
          const x = sx(n), y = sy(n), s = sr(n) * SPRITE_REACH;
          if (x < -s || y < -s || x > cssW + s || y > cssH + s) continue;
          const img = sprites[n.type];
          if (!dim) {
            if (x >= 0 && y >= 0 && x <= cssW && y <= cssH) onScreen.push(n);
            if (n.hub && !compact) {
              ctx.globalAlpha = 0.45;
              ctx.drawImage(img, x - s * 1.8, y - s * 1.8, s * 3.6, s * 3.6);
              ctx.globalAlpha = 1;
            }
          }
          ctx.drawImage(img, x - s, y - s, s * 2, s * 2);
        }
      }
      ctx.globalAlpha = 1;
      const hov = live.current.hoverId;
      for (const n of onScreen) {
        const isLit = litNow.nodes.has(n.id);
        if (!isLit && n.id !== sel && n.id !== hov) continue;
        ctx.lineWidth = n.id === hov && n.id !== sel ? 1.5 : 2.5;
        ctx.strokeStyle = isLit && n.id !== sel ? pal.pulse : pal.ink;
        ctx.beginPath();
        ctx.arc(sx(n), sy(n), sr(n) + 4, 0, Math.PI * 2);
        ctx.stroke();
      }

      // In a narrow Library field, neighbours still rank first among ordinary labels,
      // but a hub's entire neighbourhood can't bypass the budget.
      const near = new Set<string>();
      if (sel || hov) {
        for (const l of links) {
          if (l.source.id === sel || l.source.id === hov) near.add(l.target.id);
          if (l.target.id === sel || l.target.id === hov) near.add(l.source.id);
        }
      }
      const rank = (n: SimNode) => (n.id === sel ? 4e6 : n.id === hov ? 3e6 : litNow.nodes.has(n.id) ? 2e6 : near.has(n.id) ? 1e6 : 0) + n.node.degree;
      onScreen.sort((a, b) => rank(b) - rank(a));
      ctx.font = LABEL_FONT;
      const budget = labelBudget(view.k);
      const boxes = placeLabels(
        onScreen.slice(0, 400).map((n) => {
          // Measured here, in the font the label is drawn with; a web font that arrives later clears the cache.
          n.labelW ||= Math.ceil(ctx.measureText(n.node.label).width) + 2;
          return { id: n.id, text: n.node.label, cx: sx(n), cy: sy(n), r: sr(n), w: n.labelW, keep: rank(n) >= (compact ? 2e6 : 1e6) };
        }),
        cssW,
        cssH,
        compact ? Math.min(Math.ceil(budget / 2), Math.max(3, Math.floor(cssW / 90))) : budget,
      );
      ctx.textAlign = "left"; // placed from the measured width: WKWebView centres Thai text wrongly
      ctx.textBaseline = "middle";
      ctx.lineJoin = "round";
      ctx.lineWidth = 4;
      ctx.strokeStyle = pal.field;
      ctx.fillStyle = pal.ink;
      for (const b of boxes) {
        ctx.strokeText(b.text, b.x + 1, b.y + b.h / 2);
        ctx.fillText(b.text, b.x + 1, b.y + b.h / 2);
      }
      const hooks = canvas as HTMLCanvasElement & { dfLabels?: LabelBox[]; dfPoint?: (id: string) => number[] | null };
      hooks.dfLabels = boxes; // read by the layout spec
      hooks.dfPoint = (id) => {
        const n = nodesRef.current.get(id);
        return n ? [sx(n), sy(n)] : null;
      };
      canvas.dataset.labelFont = ctx.font;
      canvas.dataset.drawMs = (performance.now() - drawStart).toFixed(1); // frame cost, read by the spec

      if (settling || flyRef.current || pulsing || fireT < 1) kick();
    };
    kick();
    return () => {
      ro.disconnect();
      document.fonts?.removeEventListener?.("loadingdone", remeasure);
      cancelAnimationFrame(rafRef.current);
      rafRef.current = 0;
    };
  }, [kick, source]);

  useEffect(kick, [hidden, lit, selectedId, kick]);
  useEffect(() => {
    autoFitRef.current = true; // a filter changed what is shown: frame what is left
    kick();
  }, [hidden, kick]);
  useEffect(() => () => void simRef.current?.stop(), []);

  const flyTo = useCallback(
    (id: string) => {
      const n = nodesRef.current.get(id);
      const wrap = wrapRef.current;
      if (!n || !wrap) return;
      autoFitRef.current = false;
      const k = Math.max(viewRef.current.k, 1.4);
      flyRef.current = { k, x: wrap.clientWidth / 2 - (n.x ?? 0) * k, y: wrap.clientHeight / 2 - (n.y ?? 0) * k };
      kick();
    },
    [kick],
  );

  const select = useCallback(
    (id: string, link?: "neighbour" | "list") => {
      if (!link) returnPoint.current = null;
      else if (id !== selectedId && id !== returnPoint.current?.nodeId) {
        returnPoint.current = link === "neighbour" && sideRef.current
          ? { nodeId: selectedId, itemId: id, top: sideRef.current.scrollTop }
          : null;
      }
      setSelectedId(id);
      live.current.fire = id ? { id, at: performance.now() } : null; // one pulse along its links, for the user's pick
      setNotice("");
      if (id) {
        flyTo(id);
        const picked = byId.get(id);
        if (picked && onSelectNode) onSelectNode(picked);
      }
    },
    [byId, flyTo, onSelectNode, selectedId],
  );

  function clearSelection() {
    if (!selectedId) return;
    returnPoint.current = null;
    setSelectedId("");
    live.current.fire = null;
    onClearNode?.(selectedId);
    canvasRef.current?.focus({ preventScroll: true });
  }

  function onSelectionKeyDown(e: ReactKeyboardEvent) {
    if (e.key === "Escape" && selectedId) {
      e.preventDefault();
      clearSelection();
    }
  }

  const zoomBy = useCallback(
    (factor: number, cx?: number, cy?: number) => {
      const wrap = wrapRef.current;
      if (!wrap) return;
      autoFitRef.current = false;
      flyRef.current = null;
      const v = viewRef.current;
      const x = cx ?? wrap.clientWidth / 2;
      const y = cy ?? wrap.clientHeight / 2;
      const k = Math.min(6, Math.max(0.02, v.k * factor));
      v.x = x - ((x - v.x) / v.k) * k;
      v.y = y - ((y - v.y) / v.k) * k;
      v.k = k;
      kick();
    },
    [kick],
  );

  const fit = useCallback(() => {
    autoFitRef.current = true;
    kick();
  }, [kick]);

  // Pointer: drag pans (with 12px touch slop), 2-finger pinch zooms, tap picks the nearest node (min 22px touch radius).
  const drag = useRef<{ x: number; y: number; moved: boolean; pointerId: number; pointerType: string } | null>(null);
  const pointers = useRef(new Map<number, { x: number; y: number }>());
  const pinchDist = useRef<number | null>(null);
  const onPointerDown = (e: React.PointerEvent<HTMLCanvasElement>) => {
    pointers.current.set(e.pointerId, { x: e.clientX, y: e.clientY });
    e.currentTarget.setPointerCapture?.(e.pointerId);
    if (pointers.current.size === 1) {
      drag.current = { x: e.clientX, y: e.clientY, moved: false, pointerId: e.pointerId, pointerType: e.pointerType };
      pinchDist.current = null;
    } else if (pointers.current.size >= 2) {
      if (drag.current) drag.current.moved = true;
      const [p1, p2] = pointers.current.values();
      pinchDist.current = Math.hypot(p2.x - p1.x, p2.y - p1.y);
    }
  };
  const nodeAt = (e: React.PointerEvent<HTMLCanvasElement>) => {
    const rect = e.currentTarget.getBoundingClientRect();
    const v = viewRef.current;
    const px = e.clientX - rect.left, py = e.clientY - rect.top;
    let best = "";
    let bestD = Infinity;
    for (const n of nodesRef.current.values()) {
      if (hidden.has(n.type)) continue;
      const dist = Math.hypot((n.x ?? 0) * v.k + v.x - px, (n.y ?? 0) * v.k + v.y - py);
      if (dist < graphNodeHitRadius(n.r, v.k, e.pointerType) && dist < bestD) {
        best = n.id;
        bestD = dist;
      }
    }
    return best;
  };
  const hover = (id: string, el: HTMLCanvasElement) => {
    if (live.current.hoverId === id) return;
    live.current.hoverId = id;
    el.style.cursor = id ? "pointer" : "";
    kick();
  };
  const onPointerMove = (e: React.PointerEvent<HTMLCanvasElement>) => {
    if (pointers.current.has(e.pointerId)) {
      pointers.current.set(e.pointerId, { x: e.clientX, y: e.clientY });
    }
    if (pointers.current.size >= 2) {
      const [p1, p2] = pointers.current.values();
      const step = pinchStep(p1, p2, pinchDist.current ?? 0);
      if (pinchDist.current && pinchDist.current > 0 && step.dist > 0) {
        const rect = e.currentTarget.getBoundingClientRect();
        zoomBy(step.factor, step.cx - rect.left, step.cy - rect.top);
      }
      pinchDist.current = step.dist;
      if (drag.current) drag.current.moved = true;
      return;
    }
    const d = drag.current;
    if (!d) return hover(nodeAt(e), e.currentTarget);
    if (d.pointerId !== e.pointerId) return;
    const dx = e.clientX - d.x, dy = e.clientY - d.y;
    if (!d.moved && Math.hypot(dx, dy) < graphDragSlop(d.pointerType)) return;
    d.moved = true;
    d.x = e.clientX;
    d.y = e.clientY;
    autoFitRef.current = false;
    flyRef.current = null;
    viewRef.current.x += dx;
    viewRef.current.y += dy;
    kick();
  };
  const endPointer = (e: React.PointerEvent<HTMLCanvasElement>, cancelled: boolean) => {
    pointers.current.delete(e.pointerId);
    if (pointers.current.size < 2) pinchDist.current = null;
    if (pointers.current.size === 1) {
      const [[remId, remPos]] = pointers.current.entries();
      drag.current = { x: remPos.x, y: remPos.y, moved: true, pointerId: remId, pointerType: e.pointerType };
      return;
    }
    const d = drag.current;
    drag.current = null;
    if (cancelled || !d || d.moved) return;
    const best = nodeAt(e);
    if (best) select(best);
  };
  const onPointerUp = (e: React.PointerEvent<HTMLCanvasElement>) => endPointer(e, false);
  const onPointerCancel = (e: React.PointerEvent<HTMLCanvasElement>) => endPointer(e, true);

  // Wheel must be a non-passive listener to stop the page scrolling under the zoom.
  useEffect(() => {
    const canvas = canvasRef.current;
    if (!canvas) return;
    const onWheel = (e: WheelEvent) => {
      e.preventDefault();
      const rect = canvas.getBoundingClientRect();
      zoomBy(e.deltaY < 0 ? 1.15 : 1 / 1.15, e.clientX - rect.left, e.clientY - rect.top);
    };
    canvas.addEventListener("wheel", onWheel, { passive: false });
    return () => canvas.removeEventListener("wheel", onWheel);
  }, [zoomBy]);

  const onKeyDown = (e: ReactKeyboardEvent<HTMLCanvasElement>) => {
    const pan: Record<string, [number, number]> = { ArrowLeft: [60, 0], ArrowRight: [-60, 0], ArrowUp: [0, 60], ArrowDown: [0, -60] };
    if (pan[e.key]) {
      autoFitRef.current = false;
      flyRef.current = null;
      viewRef.current.x += pan[e.key][0];
      viewRef.current.y += pan[e.key][1];
      kick();
    } else if (e.key === "+" || e.key === "=") zoomBy(1.2);
    else if (e.key === "-") zoomBy(1 / 1.2);
    else if (e.key === "0") fit();
    else if (e.key === "Escape") clearSelection();
    else return;
    e.preventDefault();
  };

  const term = query.trim().toLowerCase();
  const matches = term ? visibleNodes.filter(n => n.label.toLowerCase().includes(term)) : visibleNodes;
  const onSearch = (e: FormEvent) => {
    e.preventDefault();
    if (!term) return;
    const hit = [...matches].sort((a, b) => b.degree - a.degree)[0];
    if (hit) select(hit.id);
    else setNotice({ miss: query.trim() });
  };

  const neighbours = useMemo(() => {
    if (!selectedId) return [];
    const seen = new Map<string, { node: GraphViewNode; relation: string }>();
    for (const e of data.edges) {
      const other = e.src === selectedId ? e.dst : e.dst === selectedId ? e.src : "";
      const node = other ? byId.get(other) : undefined;
      if (node && !seen.has(other)) seen.set(other, { node, relation: e.relation });
    }
    return [...seen.values()].sort((a, b) => b.node.degree - a.node.degree);
  }, [selectedId, data.edges, byId]);
  const docs = neighbours.filter((n) => graphType(n.node) === "document");
  const others = neighbours.filter((n) => graphType(n.node) !== "document");

  const clearWhy = () => {
    try {
      window.sessionStorage.removeItem(GRAPH_WHY_KEY);
    } catch {
      /* storage may be blocked; the path still clears for this view */
    }
    setWhy(null);
  };

  const typeName = (t: GraphType) => GRAPH_TYPE_LABELS[t][th ? "th" : "en"];
  const nodeButton = (n: GraphViewNode, relation?: string) => (
    <li key={n.id}>
      <button
        type="button"
        className="df-graph-link"
        style={{ overflowWrap: "anywhere", fontWeight: selectedId === n.id ? 700 : undefined }}
        aria-current={selectedId === n.id || undefined}
        ref={relation === undefined ? undefined : button => {
          if (button) neighbourButtons.current.set(n.id, button);
          else neighbourButtons.current.delete(n.id);
        }}
        onClick={() => select(n.id, relation === undefined ? "list" : "neighbour")}
        data-lit={lit.nodes.has(n.id) || undefined}
      >
        <span className="df-graph-dot" style={{ background: palette.types[graphType(n)] }} aria-hidden />
        {n.label}
        <span className="cl-page-sub"> · {relation ? `${relation} · ` : ""}{typeName(graphType(n))}</span>
      </button>
    </li>
  );

  const shownCount = visibleNodes.length;
  const searchLabel = th ? "ค้นหาชื่อโหนดที่แสดงอยู่ในกราฟ" : "Search visible node labels in this graph";
  const message = typeof notice === "string" ? notice : th
    ? `ไม่พบ "${notice.miss}" ในชื่อโหนดที่แสดงอยู่ในกราฟขณะนี้`
    : `No visible node labels in this graph match "${notice.miss}"`;
  const empty = overview.isSuccess && !overview.isFetching && data.nodes.length === 0;
  const filtered = data.nodes.length > 0 && shownCount === 0;
  const shownOf = (shown: number, total: number) => `${shown.toLocaleString()} ${th ? "จาก" : "of"} ${total.toLocaleString()}`;
  const nodes = shownOf(shownCount, data.nodes.length);
  const links = shownOf(shownLinks, data.edges.length);
  let status = th
    ? `กราฟที่โหลดแล้ว · แสดง ${nodes} โหนด · ${links} เส้นเชื่อม`
    : `Loaded graph · Nodes shown ${nodes} · Links shown ${links}`;
  if (overview.isError) status = th ? "โหลดกราฟไม่สำเร็จ" : "Could not load the graph";
  else if (overview.isPending || (overview.isFetching && !data.nodes.length)) status = th ? "กำลังโหลดกราฟ" : "Loading the graph";
  else if (empty) {
    status = source === "library"
      ? th ? "ไม่มีโหนดในกราฟคลังความรู้นี้ ลองเลือกหมวดอื่นหรือโหลดกราฟอีกครั้ง" : "No nodes in this library graph. Try another shelf or reload the graph."
      : th ? "ไม่มีโหนดในกราฟ Ops นี้ ลองดูแท็บภาพรวมหรือโหลดกราฟอีกครั้ง" : "No nodes in this Ops graph. Check the Overview tab or reload the graph.";
  } else if (filtered) status = th ? `ตัวกรองซ่อนทุกโหนดอยู่ · ${status}` : `The current filters hide all nodes. ${status}`;
  else if (message) status = message;

  return (
    <div className="cl-card space-y-3" data-testid="df-graph" data-nodes={data.nodes.length} data-edges={data.edges.length} data-lit-nodes={lit.nodes.size} data-lit-edges={lit.edges.size}>
      <div className="cl-row" style={{ flexWrap: "wrap", gap: 8 }}>
        {shownCount > 0 && (
          <>
            <form className="cl-row" onSubmit={onSearch} role="search" style={{ gap: 6 }}>
              <input
                type="search"
                className="cl-input"
                value={query}
                onChange={(e) => {
                  setQuery(e.target.value);
                  if (e.target.value.trim()) setListOpen(true);
                  if (typeof notice !== "string") setNotice("");
                }}
                placeholder={searchLabel}
                aria-label={searchLabel}
                data-testid="df-graph-search"
              />
              <button type="submit" className="cl-btn" disabled={!term} data-testid="df-graph-search-go">
                <Search size={14} aria-hidden /> {th ? "ไปที่" : "Fly to"}
              </button>
            </form>
            <button type="button" className="cl-btn" onClick={fit}>
              <Maximize2 size={14} aria-hidden /> {th ? "ดูทั้งกราฟ" : "Fit all"}
            </button>
          </>
        )}
        <span className="cl-page-sub" role="status" data-testid="df-graph-status">{status}</span>
        {empty && (
          <button type="button" className="cl-btn" data-testid="df-graph-reload" onClick={() => void overview.refetch()}>
            {th ? "โหลดกราฟอีกครั้ง" : "Reload graph"}
          </button>
        )}
        {filtered && (
          <button type="button" className="cl-btn" data-testid="df-graph-reset" onClick={() => setHidden(new Set())}>
            {th ? "แสดงทุกประเภท" : "Show all types"}
          </button>
        )}
        {overview.isError ? (
          <button type="button" className="cl-btn" data-testid="df-graph-retry" onClick={() => void overview.refetch()}>
            {th ? "ลองโหลดกราฟอีกครั้ง" : "Retry graph"}
          </button>
        ) : null}
      </div>

      {shownCount > 0 && (
        <details
          open={listOpen}
          onToggle={(e) => setListOpen(e.currentTarget.open)}
          onKeyDown={onSelectionKeyDown}
          data-testid="df-graph-plain"
        >
          <summary>
            {term
              ? th ? "ชื่อโหนดที่ตรงกับคำค้น" : "Matching node labels"
              : th ? "เลือกโหนดจากรายการที่แสดง" : "Choose from visible nodes"} ({matches.length.toLocaleString()})
          </summary>
          {listOpen && <ul className="df-graph-list df-graph-plain" style={{ maxHeight: 180 }}>{matches.map(n => nodeButton(n))}</ul>}
        </details>
      )}

      {data.nodes.length > 0 && <div
        className="cl-row"
        role="group"
        aria-label={th ? "กรองตามประเภท" : "Filter by type"}
        style={{ flexWrap: "wrap", gap: 6 }}
        data-testid="df-graph-legend"
      >
        {GRAPH_TYPES.map((t) => (
          <button
            key={t}
            type="button"
            className="cl-btn"
            aria-pressed={!hidden.has(t)}
            disabled={counts[t] === 0}
            style={{ opacity: source === "factory" && hidden.has(t) ? 0.5 : 1 }}
            data-testid={`df-graph-type-${t}`}
            onClick={() =>
              setHidden((prev) => {
                const next = new Set(prev);
                if (!next.delete(t)) next.add(t);
                return next;
              })
            }
          >
            <span className="df-graph-dot" style={{ background: palette.types[t] }} aria-hidden />
            {typeName(t)} {counts[t].toLocaleString()}
            {source === "library" && counts[t] > 0 && (
              <span aria-hidden>· {hidden.has(t) ? (th ? "ซ่อนอยู่" : "Hidden") : (th ? "แสดงอยู่" : "Shown")}</span>
            )}
          </button>
        ))}
      </div>}

      <div className="df-graph-body">
        {/* Keep the observed canvas mounted across reloads and filter changes. */}
        <div ref={wrapRef} hidden={shownCount === 0} className="df-graph-field" style={{ background: pal.field }}>
          <canvas
            ref={canvasRef}
            tabIndex={0}
            role="img"
            aria-label={
              th
                ? `กราฟความรู้ ${shownCount} โหนด ใช้ลูกศรเลื่อน ปุ่ม + และ - ซูม ปุ่ม 0 ดูทั้งกราฟ รายการโหนดอยู่ด้านบน`
                : `Knowledge graph with ${shownCount} nodes. Arrow keys pan, + and - zoom, 0 fits all. The node list is above.`
            }
            data-testid="df-graph-canvas"
            onPointerDown={onPointerDown}
            onPointerMove={onPointerMove}
            onPointerUp={onPointerUp}
            onPointerCancel={onPointerCancel}
            onPointerLeave={(e) => hover("", e.currentTarget)}
            onKeyDown={onKeyDown}
          />
        </div>

        {selected || why ? (
          <aside ref={sideRef} className="df-graph-side space-y-3" aria-label={th ? "รายละเอียดกราฟ" : "Graph details"} onKeyDown={onSelectionKeyDown}>
            {why ? (
              <section data-testid="df-graph-why" className="space-y-2">
                <div className="cl-row" style={{ justifyContent: "space-between" }}>
                  <strong>
                    <Waypoints size={14} aria-hidden /> {th ? "เส้นทางของคำตอบ AI" : "Path of the AI answer"}
                  </strong>
                  <button type="button" className="cl-btn" onClick={clearWhy} data-testid="df-graph-why-clear">
                    <X size={14} aria-hidden /> {th ? "ล้าง" : "Clear"}
                  </button>
                </div>
                <p className="cl-page-sub">
                  {th
                    ? `สว่างอยู่ ${lit.nodes.size} จาก ${why.hits.length} โหนดที่คำตอบใช้ และ ${lit.edges.size} เส้นเชื่อม`
                    : `${lit.nodes.size} of the ${why.hits.length} nodes the answer used are lit, with ${lit.edges.size} links`}
                </p>
                <strong>{th ? "ข้อความต้นทาง" : "Source passages"}</strong>
                <ol className="df-graph-list" data-testid="df-graph-passages">
                  {why.hits.map((h) => (
                    <li key={h.id}>
                      <button type="button" className="df-graph-link" disabled={!byId.has(h.id)} onClick={() => select(h.id)}>
                        {neutralAiText(h.label || h.id)}
                      </button>
                      {h.snippet ? <p className="cl-page-sub">{h.snippet}</p> : null}
                    </li>
                  ))}
                </ol>
              </section>
            ) : null}
            {selected ? (
              <section data-testid="df-graph-panel" className="space-y-2">
                <div className="cl-row" style={{ justifyContent: "space-between" }}>
                  <strong ref={titleRef} tabIndex={-1} style={{ overflowWrap: "anywhere" }}>
                    {th ? "โหนดที่เลือกในกราฟ" : "Graph focus"} · {selected.label}
                  </strong>
                  <button type="button" className="cl-btn" onClick={clearSelection} aria-label={th ? "ปิด" : "Close"}>
                    <X size={14} aria-hidden />
                  </button>
                </div>
                {selectedType && hidden.has(selectedType) && (
                  <>
                    <p role="status">{th ? "ตัวกรองประเภทซ่อนโหนดที่เลือกอยู่" : "Type filters hide the selected node."}</p>
                    <button type="button" className="cl-btn" onClick={() => {
                      setHidden(new Set([...hidden].filter(t => t !== selectedType)));
                      titleRef.current?.focus({ preventScroll: true });
                    }}>
                      {th ? `แสดงโหนดประเภท${typeName(selectedType)}` : `Show ${typeName(selectedType)} nodes`}
                    </button>
                  </>
                )}
                <dl className="df-graph-record">
                  <dt>{th ? "ประเภท" : "Type"}</dt>
                  <dd>{typeName(graphType(selected))}</dd>
                  <dt>{th ? "เส้นเชื่อม" : "Links"}</dt>
                  <dd>{selected.degree.toLocaleString()}</dd>
                  {selected.summary ? (
                    <>
                      <dt>{th ? "สรุป" : "Summary"}</dt>
                      <dd>{selected.summary}</dd>
                    </>
                  ) : null}
                  {selected.path ? (
                    <>
                      <dt>{th ? "ที่อยู่ไฟล์" : "Path"}</dt>
                      <dd style={{ overflowWrap: "anywhere" }}>{selected.path}</dd>
                    </>
                  ) : null}
                  {selected.updated_at ? (
                    <>
                      <dt>{th ? "อัปเดต" : "Updated"}</dt>
                      <dd>{new Date(selected.updated_at).toLocaleString(th ? "th-TH" : "en-GB")}</dd>
                    </>
                  ) : null}
                </dl>
                <button type="button" className="cl-btn cl-btn-primary" onClick={() => void expand([selected.id])} data-testid="df-graph-expand">
                  {th ? "ขยายอีกหนึ่งชั้น" : "Expand one hop"}
                </button>
                <strong>{th ? `เอกสาร (${docs.length})` : `Documents (${docs.length})`}</strong>
                <ul className="df-graph-list" data-testid="df-graph-docs">{docs.map((n) => nodeButton(n.node, n.relation))}</ul>
                <strong>{th ? `เพื่อนบ้าน (${others.length})` : `Neighbours (${others.length})`}</strong>
                <ul className="df-graph-list" data-testid="df-graph-neighbours">{others.map((n) => nodeButton(n.node, n.relation))}</ul>
              </section>
            ) : null}
          </aside>
        ) : null}
      </div>
    </div>
  );
}
