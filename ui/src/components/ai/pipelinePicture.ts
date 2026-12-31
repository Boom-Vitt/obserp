import type { PipelineRun } from "./dataFactoryClient";

/** The Data Factory picture: the company's own data stores on the left, the pipeline's stages in the middle, what it
 * makes on the right. Plain Thai words only, no tool or vendor names. */
export const SOURCES = [
  { id: "documents", th: "เอกสารและระเบียบ", en: "Documents & policies" },
  { id: "knowledge", th: "บทความความรู้", en: "Knowledge articles" },
  { id: "scans", th: "เอกสารสแกน", en: "Scanned documents" },
  { id: "imports", th: "ไฟล์นำเข้า", en: "Imported files" },
  { id: "hr", th: "บุคลากร", en: "HR" },
  { id: "finance", th: "การเงิน", en: "Finance" },
  { id: "purchasing", th: "จัดซื้อ", en: "Purchasing" },
  { id: "stores", th: "สินค้าและพัสดุ", en: "Stock & supplies" },
  { id: "records", th: "เวชระเบียน", en: "Medical records" },
] as const;
export const STAGES = [
  { id: "ingest", th: "รับข้อมูล", en: "Take in" },
  { id: "clean", th: "ล้างและปิดชื่อ", en: "Clean & de-identify" },
  { id: "split", th: "แบ่งเนื้อหา", en: "Split into passages" },
  { id: "embed", th: "จับความหมาย", en: "Capture meaning" },
  { id: "index", th: "จัดทำดัชนี", en: "Index" },
  { id: "graph", th: "สร้างแผนผัง", en: "Build the map" },
] as const;
export const OUTPUTS = [
  { id: "passages", th: "ส่วนเนื้อหา", en: "Passages" },
  { id: "map", th: "ผังความรู้", en: "Knowledge map" },
  { id: "pairs", th: "คู่ถามตอบ", en: "Question-answer pairs" },
  { id: "datasets", th: "ชุดข้อมูล", en: "Datasets" },
  { id: "runs", th: "รอบฝึกและทดสอบ", en: "Training & test runs" },
] as const;

export type Column = "source" | "stage" | "output";
export type SourceId = (typeof SOURCES)[number]["id"];
export type OutputId = (typeof OUTPUTS)[number]["id"];
export type Point = [number, number];
export type Box = { x: number; y: number; w: number; h: number };
export type FlowPath = { id: string; points: Point[] };
export type Layout = { pills: Record<string, Box>; anchors: Record<string, Point>; paths: FlowPath[]; height: number };

/** The desktop picture's height in pixels. */
export const HEIGHT = 560;
const PAD = 12;
export const PILL_H = 34;
/** Pixels per metre: what the blocks and their labels are laid out at. */
export const ZOOM = 18;
/** From a pill's edge to its building's middle, and to its column's shared line. */
const SLOT = 28;
const BUS = 48;
/** The least room between a shared line and the stages' buildings or labels. */
const GAP = 8;
/** Room above the first row for its buildings' roofs. */
const TOP = 36;

/** Rows `step` apart from the top; `tail` extra half rows of room below the last one. */
function rows(count: number, height: number, pillH: number, tail = 0) {
  const top = PAD + TOP + pillH / 2;
  const step = (height - 2 * PAD - TOP - pillH) / (count - 1 + tail);
  return { ys: Array.from({ length: count }, (_, k) => top + k * step), step };
}

/**
 * Where every label pill, building and flow line goes on a `width` x `height` picture, in pixels from its top left.
 * `widths` is each column's widest pill. Null when it does not fit (too narrow or too short): the page then shows the
 * stores as a list instead.
 */
export function pictureLayout(width: number, height: number, widths: Record<Column, number>, pillH = PILL_H): Layout | null {
  const src = rows(SOURCES.length, height, pillH);
  // Half a row of room under the last stage: the outputs leave it along a corridor below its label.
  const stg = rows(STAGES.length, height, pillH, 0.5);
  const out = rows(OUTPUTS.length, height, pillH);
  if (Math.min(src.step, stg.step, out.step) < pillH + 4) return null;

  const srcBus = PAD + widths.source + BUS;
  const outX = width - PAD - widths.output;
  const outBus = outX - BUS;
  const block = 2 * SLOT + widths.stage;
  const room = outBus - srcBus - 2 * GAP;
  if (room < block) return null;
  const sx = srcBus + GAP + (room - block) / 2 + SLOT;

  const pills: Layout["pills"] = {};
  const anchors: Layout["anchors"] = {};
  const paths: FlowPath[] = [];
  const pill = (id: string, x: number, y: number, w: number) => (pills[id] = { x, y: y - pillH / 2, w, h: pillH });
  const [ingestY] = stg.ys;

  SOURCES.forEach(({ id }, k) => {
    const y = src.ys[k];
    pill(id, PAD, y, widths.source);
    anchors[id] = [PAD + widths.source + SLOT, y];
    if (id !== "records") paths.push({ id: `src:${id}`, points: [anchors[id], [srcBus, y], [srcBus, ingestY], [sx, ingestY]] });
  });
  STAGES.forEach(({ id }, k) => {
    const y = stg.ys[k];
    pill(id, sx + SLOT, y, widths.stage);
    anchors[id] = [sx, y];
    if (k > 0) paths.push({ id: `stage:${k - 1}`, points: [[sx, stg.ys[k - 1]], [sx, y]] });
  });
  OUTPUTS.forEach(({ id }, k) => {
    const y = out.ys[k];
    pill(id, outX, y, widths.output);
    anchors[id] = [outX - SLOT, y];
    // Passages come out of the splitting stage, the rest out of the last one, each along a corridor between labels.
    const from = id === "passages" ? 2 : STAGES.length - 1;
    const corridor = stg.ys[from] + stg.step / 2;
    paths.push({ id: `out:${id}`, points: [[sx, stg.ys[from]], [sx, corridor], [outBus, corridor], [outBus, y], anchors[id]] });
  });
  return { pills, anchors, paths, height };
}

/** Row pitch of the phone picture; its labels are 44 px tap targets. */
const STEP = 56;
/** The phone picture's height: every row, half a row between the three groups, and the room above. */
export const STACK_HEIGHT = 2 * PAD + TOP + (SOURCES.length + STAGES.length + OUTPUTS.length + 1) * STEP;

/**
 * The same picture stacked for a phone in portrait: the stores, then the stages, then what it makes, one label a row
 * with its building to its right. The stages' buildings join down their line; the stores feed the first stage and the
 * outputs leave theirs along one shared line on the right. Null when the widest label leaves no room for it.
 */
export function stackedLayout(width: number, widths: Record<Column, number>, pillH = PILL_H): Layout | null {
  const w = Math.max(widths.source, widths.stage, widths.output);
  const ax = PAD + w + SLOT;
  const bus = PAD + w + BUS;
  if (pillH + 4 > STEP || bus > width - PAD) return null;

  const pills: Layout["pills"] = {};
  const anchors: Layout["anchors"] = {};
  const paths: FlowPath[] = [];
  let row = 0;
  const place = (ids: readonly { id: string }[], group: number) =>
    ids.map(({ id }) => {
      const y = PAD + TOP + STEP / 2 + (row++ + group / 2) * STEP;
      pills[id] = { x: PAD, y: y - pillH / 2, w, h: pillH };
      anchors[id] = [ax, y];
      return y;
    });
  const src = place(SOURCES, 0);
  const stg = place(STAGES, 1);
  const out = place(OUTPUTS, 2);
  SOURCES.forEach(({ id }, k) => {
    if (id !== "records") paths.push({ id: `src:${id}`, points: [anchors[id], [bus, src[k]], [bus, stg[0]], [ax, stg[0]]] });
  });
  stg.slice(1).forEach((y, k) => paths.push({ id: `stage:${k}`, points: [[ax, stg[k]], [ax, y]] }));
  OUTPUTS.forEach(({ id }, k) => {
    const from = stg[id === "passages" ? 2 : STAGES.length - 1];
    paths.push({ id: `out:${id}`, points: [[ax, from], [bus, from], [bus, out[k]], anchors[id]] });
  });
  return { pills, anchors, paths, height: STACK_HEIGHT };
}

/** The last stage the pipeline's latest run reached (0 = taking in … 5 = building the map), or -1 with no run. */
export function reachedStage(run: PipelineRun | null | undefined): number {
  if (!run) return -1;
  return { discover: 0, chunk_graph: 2, vector_index: 4, community_link: 5, summarize: 5, done: 5 }[run.stage] ?? -1;
}

/**
 * The flow lines the latest run really travelled: from the stores it read (confirmed folders, scanned documents)
 * through the stages it reached to the passages and the map it wrote. Question-answer pairs, datasets and training
 * runs are made elsewhere, so their lines never move for a pipeline run.
 */
export function liveFlows(reached: number, read: { imports: boolean; scans: boolean }): Set<string> {
  const live = new Set<string>();
  if (reached < 0) return live;
  if (read.imports) live.add("src:imports");
  if (read.scans) live.add("src:scans");
  for (let k = 0; k + 1 <= reached; k++) live.add(`stage:${k}`);
  if (reached >= 2) live.add("out:passages");
  if (reached >= 5) live.add("out:map");
  return live;
}

/** A count as a short label: in full below 10,000, then 12K / 1.2M, with "+" when the server holds more. */
export function formatCount(count: number, more = false): string {
  const text = count < 10_000 ? count.toLocaleString("en-US") : new Intl.NumberFormat("en-US", { notation: "compact", maximumFractionDigits: 1 }).format(count);
  return more ? `${text}+` : text;
}
