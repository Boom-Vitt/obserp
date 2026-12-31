import { fitFigure } from "../../lib/fitFigure";
import { Component, Suspense, lazy, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type CSSProperties, type ReactNode } from "react";
import { useQueries, useQuery } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { Lock } from "lucide-react";
import { useAccess } from "../AuthGate";
import { fetchJSON, type ModuleListResponse } from "../../lib/api";
import { KB_MANAGE_API } from "../../lib/kbManage";
import { daylight, useClockHour } from "../three/daylight";
import { supportsWebGL2 } from "../three/webgl";
import { fetchDataFactoryBenchmark, fetchDataFactoryGraphStats, fetchDataFactoryRoles } from "./dataFactoryClient";
import { listOCRHistory } from "./streamClient";
import { HEIGHT, OUTPUTS, PILL_H, SOURCES, STACK_HEIGHT, STAGES, formatCount, liveFlows, pictureLayout, reachedStage, stackedLayout, type Column, type OutputId, type SourceId } from "./pipelinePicture";

const Scene = lazy(() => import("./PipelinePictureScene"));

/** Below this width (a phone in portrait) the picture stacks its three groups top to bottom. */
const MIN_WIDTH = 640;
/** The blocks' cap colours from the shared palette (three/shared/palette.ts H.tile, H.teal, H.wood), kept here so the
 * page does not load the 3D code just for three dots. */
const DOT: Record<Column, string> = { source: "#6A727D", stage: "#1E8A86", output: "#C99A66" };

type Tab = "graph" | "pipeline" | "roles" | "assistant";
type Count = { count: number; more?: boolean };
/** One page of a module list, read like the 3D home's figures (three/figures.ts countList, not imported: it pulls
 * the 3D scene's modules into this page). */
const list = (path: string) => async (): Promise<Count> => {
  const reply = await fetchJSON<ModuleListResponse>(path);
  return { count: reply.total ?? reply.items?.length ?? 0, more: reply.total == null && reply.has_more };
};

/** Each store, the page that lists it (also what the user must be allowed to open), and how its count is read. Medical
 * records stay behind the patient-data gate: never read here. */
export const STORES: Record<SourceId, { route?: string; read?: () => Promise<Count> }> = {
  documents: { route: "/drive", read: list("/api/v2/workspace/drive") },
  // shortcut: the article and scan lists are capped (200 and 50), so past that the count reads "200+"; a server total
  // would give the full number.
  knowledge: {
    route: "/kb/manage",
    read: async () => {
      const { articles } = await fetchJSON<{ articles: unknown[] }>(`${KB_MANAGE_API}/articles`);
      return { count: articles.length, more: articles.length >= 200 };
    },
  },
  scans: {
    route: "/ocr",
    read: async () => {
      const { items } = await listOCRHistory();
      return { count: items.length, more: items.length >= 50 };
    },
  },
  imports: {},
  hr: { route: "/hr", read: list("/api/v2/ops/hr") },
  finance: { route: "/finance", read: list("/api/v2/finance/invoices") },
  purchasing: { route: "/purchases", read: list("/api/v2/finance/purchases") },
  stores: { route: "/inventory", read: list("/api/v2/ops/inventory") },
  records: {},
};
const OPENS: Record<OutputId, Tab> = { passages: "graph", map: "graph", pairs: "assistant", datasets: "roles", runs: "roles" };

export const CAPTION = {
  th: "ข้อมูลจากคลังของบริษัทถูกคัดกรอง ปิดชื่อ และจัดระเบียบเป็นความรู้ให้ทีมค้นหาและใช้งานได้",
  en: "The company's own records are screened, stripped of names and organised into knowledge the team can search and use.",
};
const RECORDS_NOTE = { th: "ข้อมูลผู้ป่วยอยู่หลังประตูข้อมูลผู้ป่วย ไม่ถูกนำมาใช้ที่นี่", en: "Patient data stays behind the patient-data gate and is never used here." };
const RECORDS_SHORT = { th: "เวชระเบียนล็อกไว้เสมอ", en: "medical records stay locked" };
const LOCKED_NOTE = { th: "คุณยังไม่มีสิทธิ์เปิดคลังนี้", en: "You don't have access to this store." };

/** A lost scene (a failed chunk, a render error) leaves the list in its place. */
class SceneBoundary extends Component<{ onFail: () => void; children: ReactNode }, { failed: boolean }> {
  state = { failed: false };
  static getDerivedStateFromError() {
    return { failed: true };
  }
  componentDidCatch() {
    this.props.onFail();
  }
  render() {
    return this.state.failed ? null : this.props.children;
  }
}

type Node = {
  id: string;
  column: Column;
  name: string;
  /** The count text; undefined while it loads, null when there is none to show. */
  figure?: string | null;
  wide?: boolean;
  locked?: boolean;
  title?: string;
  destination?: { label: string; descriptionId: string };
  open?: () => void;
};

function Pill({ node, style }: { node: Node; style?: CSSProperties }) {
  const { column, name, figure, wide, locked, title, open } = node;
  return (
    <button
      type="button"
      className={`cl-zone-btn df-picture-pill${locked ? " is-locked" : ""}`}
      data-column={column}
      data-node={node.id}
      aria-disabled={!open || undefined}
      aria-describedby={node.destination?.descriptionId}
      title={title}
      style={style}
      onClick={open}
    >
      {locked ? <Lock size={12} aria-hidden /> : <span className="cl-zone-dot" aria-hidden style={{ backgroundColor: DOT[column] }} />}
      <span className="df-picture-name">
        {name}
        {node.destination && (
          <span className="block leading-tight" style={{ fontSize: "var(--fs-xs)" }}>{node.destination.label}</span>
        )}
      </span>
      {figure === null ? null : (
        <span className={`cl-zone-fig df-picture-fig${wide ? " is-wide" : ""}`} data-figure={figure === undefined ? "loading" : figure}>
          {figure ?? "…"}
        </span>
      )}
    </button>
  );
}

/**
 * The Data Factory as a picture in the 3D home's look: the company's own data stores (each with the count the
 * signed-in user may read, or locked), the pipeline's stages in order, and what it makes, joined by paths that move only
 * where the latest pipeline run went. Every label opens its real list. A phone in portrait gets it stacked; without
 * WebGL, or when it does not fit, the labels show as a plain list.
 */
/** What the picture reads: each store's count, which stores are locked, the graph's stats, the roles and the benchmark
 * runs. The page's tiles call it too and share the same cache. */
function usePictureData() {
  const access = useAccess();
  const allowed = SOURCES.map(({ id }) => !!STORES[id].route && access.canPath(STORES[id].route!));
  const counts = useQueries({
    queries: SOURCES.map(({ id }, i) => ({ queryKey: ["data-factory-picture", id], queryFn: STORES[id].read ?? (async (): Promise<Count> => ({ count: 0 })), enabled: allowed[i] && !!STORES[id].read, staleTime: 30_000, retry: false })),
  });
  const graph = useQuery({ queryKey: ["ai", "data-factory", "graph", "stats"], queryFn: fetchDataFactoryGraphStats, staleTime: 30_000 });
  const roles = useQuery({ queryKey: ["ai", "data-factory", "roles"], queryFn: fetchDataFactoryRoles, staleTime: 30_000 });
  const bench = useQuery({ queryKey: ["ai", "data-factory", "benchmark", ""], queryFn: () => fetchDataFactoryBenchmark(""), staleTime: 30_000 });
  // Medical records are always locked; imported files come from the pipeline's own folders; any other store the user may
  // not read (or whose list refuses them) is locked and shows no count.
  const locked = SOURCES.map(({ id }, i) => id === "records" || (id !== "imports" && (!allowed[i] || counts[i].isError)));
  return { counts, locked, graph, roles, bench };
}

const shown = (query: { data?: unknown; isError: boolean }, text: () => string) => (query.isError ? "—" : query.data === undefined ? undefined : text());

/** The first tiles of the Data Factory: the numbers the picture shows, from the same replies. */
export function DataFactoryStoreTiles({ th, pairs }: { th: boolean; pairs: number }) {
  const { locked, graph } = usePictureData();
  const stats = graph.data?.stats;
  const name = (id: OutputId) => OUTPUTS.find((output) => output.id === id)![th ? "th" : "en"];
  const tiles: [string, string | undefined, string][] = [
    [th ? "คลังที่อ่านได้" : "Stores you can read", `${locked.filter((isLocked) => !isLocked).length} / ${SOURCES.length}`, RECORDS_SHORT[th ? "th" : "en"]],
    [name("passages"), shown(graph, () => formatCount(stats?.nodes_by_kind?.chunk ?? 0)), th ? "พร้อมให้ค้นหา" : "ready to search"],
    [name("map"), shown(graph, () => `${formatCount(stats?.total_nodes ?? 0)} · ${formatCount(stats?.total_edges ?? 0)}`), th ? "จุดความรู้ · เส้นเชื่อม" : "points · links"],
    [name("pairs"), formatCount(pairs), th ? "สำหรับฝึกและทดสอบ AI" : "to train and test AI"],
  ];
  return (
    <div className="df-kpi-grid" data-testid="df-store-tiles">
      {tiles.map(([label, value, note]) => (
        <div key={label} className="df-kpi">
          <span className="df-kpi-label">{label}</span>
          <strong ref={fitFigure} className="df-kpi-val tabular-nums">{value ?? "…"}</strong>
          <span className="cl-page-sub text-xs">{note}</span>
        </div>
      ))}
    </div>
  );
}

export default function DataFactoryPipelinePicture({ th, pairs, onOpenTab }: { th: boolean; pairs: number; onOpenTab: (tab: Tab) => void }) {
  const navigate = useNavigate();
  const say = (text: { th: string; en: string }) => (th ? text.th : text.en);
  const { counts, locked: lockedStores, graph, roles, bench } = usePictureData();

  const stats = graph.data?.stats;
  const kinds = stats?.nodes_by_kind ?? {};

  const nodes: Node[] = [
    ...SOURCES.map(({ id, th: nameTh, en }): Node => {
      const name = th ? nameTh : en;
      if (id === "records") return { id, column: "source", name, locked: true, figure: null, title: say(RECORDS_NOTE) };
      if (id === "imports") {
        const roots = graph.data?.confirmed_roots?.length ?? 0;
        return {
          id,
          column: "source",
          name,
          destination: { label: th ? "เปิดขั้นตอนงาน" : "Open workflow", descriptionId: "df-imports-destination" },
          figure: shown(graph, () => formatCount((kinds.file ?? 0) + (kinds.dataset ?? 0))),
          title: graph.data ? (th ? `จาก ${roots.toLocaleString()} โฟลเดอร์ที่ยืนยันแล้ว` : `From ${roots.toLocaleString()} confirmed folders`) : undefined,
          open: () => onOpenTab("pipeline"),
        };
      }
      const index = SOURCES.findIndex((source) => source.id === id);
      const query = counts[index];
      if (lockedStores[index]) return { id, column: "source", name, locked: true, figure: null, title: say(LOCKED_NOTE) };
      const route = STORES[id].route!;
      return { id, column: "source", name, figure: query.data && formatCount(query.data.count, query.data.more), open: () => void navigate({ to: route as never }) };
    }),
    ...STAGES.map(({ id, th: nameTh, en }): Node => ({ id, column: "stage", name: th ? nameTh : en, figure: null, open: () => onOpenTab("pipeline") })),
    ...OUTPUTS.map(({ id, th: nameTh, en }): Node => {
      const figure =
        id === "passages" ? shown(graph, () => formatCount(kinds.chunk ?? 0))
        : id === "map" ? shown(graph, () => `${formatCount(stats?.total_nodes ?? 0)} · ${formatCount(stats?.total_edges ?? 0)}`)
        : id === "pairs" ? formatCount(pairs)
        : id === "datasets" ? shown(roles, () => formatCount(roles.data!.roles.filter((role) => role.train_examples > 0).length))
        : shown(bench, () => formatCount(bench.data!.runs.length, bench.data!.runs.length >= 10));
      const title = id === "map" ? (th ? "จุดความรู้ · เส้นเชื่อม" : "points · links") : undefined;
      const destination = OPENS[id] === "graph"
        ? { label: th ? "เปิดกราฟ" : "Open graph", descriptionId: "df-graph-destination" }
        : undefined;
      return { id, column: "output", name: th ? nameTh : en, figure, wide: id === "map", title, destination, open: () => onOpenTab(OPENS[id]) };
    }),
  ];

  const live = useMemo(
    () => liveFlows(reachedStage(stats?.last_run), { imports: (graph.data?.confirmed_roots?.length ?? 0) > 0 || (kinds.file ?? 0) > 0, scans: (kinds.ocr ?? 0) > 0 }),
    // eslint-disable-next-line react-hooks/exhaustive-deps -- the run and its node kinds decide it, not the reply object.
    [stats?.last_run?.id, stats?.last_run?.stage, graph.data?.confirmed_roots?.length, kinds.file, kinds.ocr],
  );
  const locked = useMemo(() => new Set(nodes.filter((node) => node.locked).map((node) => node.id)), [nodes.map((node) => (node.locked ? node.id : "")).join()]); // eslint-disable-line react-hooks/exhaustive-deps

  // The picture's width, the widest label in each column, and whether the scene can draw.
  const box = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(0);
  useLayoutEffect(() => {
    const el = box.current;
    if (!el) return;
    setWidth(el.clientWidth);
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(() => setWidth(el.clientWidth));
    observer.observe(el);
    return () => observer.disconnect();
  }, []);
  const [webgl] = useState(supportsWebGL2);
  const [failed, setFailed] = useState(false);
  const onFail = useCallback(() => setFailed(true), []);
  const [fontsReady, setFontsReady] = useState(false);
  useEffect(() => {
    let alive = true;
    void document.fonts?.ready.then(() => alive && setFontsReady(true));
    return () => {
      alive = false;
    };
  }, []);

  const canDraw = width > 0 && webgl && !failed;
  const stacked = width < MIN_WIDTH;
  const key = `${th}:${fontsReady}:${stacked}`;
  const layer = useRef<HTMLDivElement>(null);
  const [measured, setMeasured] = useState<{ key: string; widths: Record<Column, number>; pillH: number } | null>(null);
  useLayoutEffect(() => {
    if (!canDraw || measured?.key === key || !layer.current) return;
    const widths: Record<Column, number> = { source: 0, stage: 0, output: 0 };
    let pillH = PILL_H;
    layer.current.querySelectorAll<HTMLElement>("[data-column]").forEach((el) => {
      const column = el.dataset.column as Column;
      widths[column] = Math.max(widths[column], Math.ceil(el.getBoundingClientRect().width));
      pillH = Math.max(pillH, Math.ceil(el.getBoundingClientRect().height));
    });
    setMeasured({ key, widths, pillH });
  });
  const layout = useMemo(
    () =>
      canDraw && measured?.key === key
        ? stacked
          ? stackedLayout(width, measured.widths, measured.pillH)
          : pictureLayout(width, HEIGHT, measured.widths, measured.pillH)
        : null,
    [canDraw, measured, key, width, stacked],
  );
  const asList = !canDraw || (measured?.key === key && !layout);

  const hour = useClockHour();
  const day = useMemo(() => daylight(hour), [hour]);
  const sky = useMemo(
    () =>
      ({
        "--sky-top": day.sky[0],
        "--sky-mid": day.sky[1],
        "--sky-low": day.sky[2],
        "--hill-far": day.hills[0],
        "--hill-near": day.hills[1],
        "--land": day.land,
        "--disc-x": `${day.disc.x}%`,
        "--disc-y": `${day.disc.y}%`,
        "--disc": day.disc.moon ? "#F4EFD8" : "#FFF6DA",
        "--disc-glow": day.disc.moon ? "rgba(244, 239, 216, 0.18)" : "rgba(255, 236, 190, 0.35)",
        "--star": `rgba(255, 255, 255, ${day.stars.toFixed(2)})`,
      }) as CSSProperties,
    [day],
  );

  const groups: [Column, string][] = [
    ["source", th ? "คลังข้อมูลของบริษัท" : "Company data stores"],
    ["stage", th ? "ขั้นตอน" : "Steps"],
    ["output", th ? "สิ่งที่ได้" : "What it makes"],
  ];

  // One list per group in both modes: over the picture the buttons sit on their buildings and the headings are for
  // screen readers only; without the picture it is the visible list.
  const lists = groups.map(([column, heading]) => (
    <div key={column} className="df-picture-group">
      <h3 className={asList ? "df-picture-heading" : "sr-only"}>{heading}</h3>
      <ul>
        {nodes
          .filter((node) => node.column === column)
          .map((node) => {
            const at = asList ? undefined : layout?.pills[node.id];
            return (
              <li key={node.id}>
                <Pill node={node} style={at && { visibility: "visible", left: at.x, top: at.y, minWidth: at.w }} />
              </li>
            );
          })}
      </ul>
    </div>
  ));

  return (
    <section className="df-picture-wrap" aria-label={th ? "เส้นทางข้อมูลของโรงงานข้อมูล" : "Data Factory pipeline"} data-testid="df-picture" data-live={live.size}>
      <p className="df-picture-note" id="df-imports-destination">
        {th
          ? "“ไฟล์นำเข้า” เปิดแท็บ “ขั้นตอนงานและกราฟความรู้” ตัวเลขรวมไฟล์และชุดข้อมูลในกราฟของ Ops"
          : "“Imported files” opens “Workflow & knowledge graph”. The count includes files and datasets in the Ops graph."}
      </p>
      <p className="df-picture-note" id="df-graph-destination">
        {th
          ? "“ส่วนเนื้อหา” และ “ผังความรู้” เปิดแท็บ “กราฟความรู้” เดียวกันใน Ops"
          : "“Passages” and “Knowledge map” open the same “Knowledge graph” tab in Ops."}
      </p>
      <div
        ref={box}
        className={asList ? "df-picture-measure" : "df-picture"}
        style={asList ? undefined : stacked ? { ...sky, height: STACK_HEIGHT } : sky}
        data-mode={asList ? "list" : stacked ? "stack" : "picture"}
      >
        {asList ? null : (
          <>
            {layout ? (
              <SceneBoundary onFail={onFail}>
                <Suspense fallback={null}>
                  <Scene layout={layout} width={width} height={layout.height} locked={locked} live={live} day={day} onFail={onFail} />
                </Suspense>
              </SceneBoundary>
            ) : null}
            <div className="cl-zone-layer" ref={layer}>
              {lists}
            </div>
          </>
        )}
      </div>
      {asList ? <div className="df-picture-list">{lists}</div> : null}
      <p className="df-picture-caption">{say(CAPTION)}</p>
      <p className="df-picture-note">
        <Lock size={12} aria-hidden style={{ display: "inline", verticalAlign: "-2px", marginRight: 4 }} />
        {say(RECORDS_NOTE)}
      </p>
    </section>
  );
}
