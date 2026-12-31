export type Point = { x: number; y: number };
/** Where a label sits against its anchor: centred on it, or beside it to the left (-1) or right (1). */
export type Anchor = Point & { align?: -1 | 0 | 1; hidden?: boolean };
export type Size = { w: number; h: number };
export type Rect = Point & Size;
type Area = { left: number; top: number; right: number; bottom: number };

const overlaps = (a: Rect, b: Rect, gap: number) =>
  a.x < b.x + b.w + gap && b.x < a.x + a.w + gap && a.y < b.y + b.h + gap && b.y < a.y + a.h + gap;

export const nearestPoint = (point: Point, rect: Rect): Point => ({
  x: Math.min(Math.max(point.x, rect.x), rect.x + rect.w),
  y: Math.min(Math.max(point.y, rect.y), rect.y + rect.h),
});

/** Find room for a detail card without covering its label or the floating Back control. */
export function layoutCard(label: Rect, area: Area, labels: (Rect | null)[] = []) {
  const gap = 6;
  const { top } = area;
  const width = Math.min(320, area.right - area.left);
  const x = Math.max(area.left, Math.min(label.x, area.right - width));
  let best: { x: number; w: number; h: number; up: boolean; y?: number } = { x, w: width, h: 0, up: false };
  let score = -Infinity;
  // Prefer a clear reading area beside the label over covering neighbouring destinations.
  const consider = (candidate: typeof best) => {
    const { h, w, up } = candidate;
    if (h <= 0 || w <= 0) return;
    const height = Math.min(h, 160);
    const y = candidate.y ?? (up ? label.y - gap - height : label.y + label.h + gap);
    const card = { x: candidate.x, y, w, h: height };
    const covered = labels.filter(r => r && r !== label && overlaps(card, r, 0)).length;
    const value = height * w / (1 + covered);
    if (value > score) {
      score = value;
      best = candidate;
    }
  };
  consider({ x, w: width, h: area.bottom - label.y - label.h - gap, up: false });
  consider({ x, w: width, h: label.y - gap - top, up: true });
  for (const left of [true, false]) {
    const w = Math.min(width, (left ? label.x - area.left : area.right - label.x - label.w) - gap);
    if (w < 192) continue;
    const y = Math.max(top, Math.min(label.y, area.bottom - 96));
    consider({ x: left ? label.x - gap - w : label.x + label.w + gap, y, w, h: area.bottom - y, up: false });
  }
  return best;
}

/** Use the nearest free position or leave the label out. Only placed labels take up space. */
export function layoutLabels(
  anchors: Anchor[],
  sizes: Size[],
  area: Area,
  { avoid = [], priority = -1, maxShift = Infinity }: { avoid?: Rect[]; priority?: number; maxShift?: number } = {},
): (Rect | null)[] {
  const gap = 12; // Two 5 px focus rings, with room for rounding.
  const placed = [...avoid];
  const result: (Rect | null)[] = Array.from({ length: anchors.length }, () => null);
  const order = anchors.map((_, i) => i).sort((a, b) =>
    Number(b === priority) - Number(a === priority) || anchors[a].y - anchors[b].y || anchors[a].x - anchors[b].x,
  );
  for (const i of order) {
    if (anchors[i].hidden) continue;
    const { w, h } = sizes[i];
    if (w > area.right - area.left || h > area.bottom - area.top) continue;
    const { x, y, align = 0 } = anchors[i];
    const left = (n: number) => Math.round(Math.min(Math.max(n, area.left), area.right - w));
    const top = (n: number) => Math.round(Math.min(Math.max(n, area.top), area.bottom - h));
    // A label beside a room starts close to its wall. The larger gap is between labels.
    const wanted = {
      x: left(align < 0 ? x - w - 6 : align > 0 ? x + 6 : x - w / 2),
      y: top(y - h / 2), w, h,
    };
    const fits = (rect: Rect) => {
      const point = nearestPoint(anchors[i], rect);
      return (i === priority || Math.hypot(x - point.x, y - point.y) <= maxShift)
        && !placed.some((other) => overlaps(rect, other, gap));
    };
    if (fits(wanted)) {
      result[i] = wanted;
      placed.push(wanted);
      continue;
    }

    // A nearest free rectangle can move against an existing edge on either axis.
    const xs = new Set([wanted.x, ...placed.flatMap((r) => [left(r.x - w - gap), left(r.x + r.w + gap)])]);
    const ys = new Set([wanted.y, ...placed.flatMap((r) => [top(r.y - h - gap), top(r.y + r.h + gap)])]);
    let best: Rect | null = null;
    let cost = Infinity;
    for (const x of xs) {
      for (const y of ys) {
        const move = (x - wanted.x) ** 2 + (0.8 * (y - wanted.y)) ** 2;
        if (move < cost && fits({ x, y, w, h })) {
          best = { x, y, w, h };
          cost = move;
        }
      }
    }
    result[i] = best;
    if (best) placed.push(best);
  }
  // If greedy placement leaves holes on a short phone, pack both edges in anchor order.
  if (result.includes(null) && !anchors.some(a => a.hidden) && maxShift === Infinity) {
    const byX = anchors.map((_, i) => i).sort((a, b) => anchors[a].x - anchors[b].x);
    const packed = result.slice();
    for (const right of [false, true]) {
      const split = Math.floor(byX.length / 2);
      const column = (right ? byX.slice(split) : byX.slice(0, split)).sort((a, b) => anchors[a].y - anchors[b].y);
      let y = area.top;
      for (const i of column) {
        const { w, h } = sizes[i];
        if (w > (area.right - area.left - 4) / 2) return result;
        const rect = { x: right ? area.right - w : area.left, y, w, h };
        for (const obstacle of avoid) {
          if (overlaps(rect, obstacle, 4)) rect.y = obstacle.y + obstacle.h + 4;
        }
        if (rect.y + h > area.bottom || avoid.some(r => overlaps(rect, r, 4))) return result;
        packed[i] = rect;
        y = rect.y + h + 4;
      }
    }
    return packed;
  }
  return result;
}

/**
 * The largest font size at which a sign's text fits its box, measured from the drawn glyphs, so Thai marks
 * above and below the line are never cut off. `measure` sets the size and returns the text's extent.
 */
export function fitSign(measure: (size: number) => { width: number; ascent: number; descent: number }, maxWidth: number, maxHeight: number) {
  let size = Math.floor(maxHeight);
  let m = measure(size);
  size = Math.max(8, Math.floor(size * Math.min(1, maxWidth / m.width, maxHeight / (m.ascent + m.descent))));
  // Glyph extents do not scale exactly with the size; step down until both limits hold.
  for (m = measure(size); size > 8 && (m.width > maxWidth || m.ascent + m.descent > maxHeight); m = measure(--size));
  return { size, ascent: m.ascent, height: m.ascent + m.descent };
}

/** Where a left-aligned line starts so it sits centred in its box. A line wider than the box starts at its edge. */
export function signStart(boxWidth: number, textWidth: number) {
  return Math.max(0, (boxWidth - textWidth) / 2);
}

/** The convex outline of points on the screen (a room's eight corners give its silhouette), in order, as an SVG path. */
export function outlinePath(points: Point[]): string {
  const sorted = [...points].sort((a, b) => a.x - b.x || a.y - b.y);
  const cross = (o: Point, a: Point, b: Point) => (a.x - o.x) * (b.y - o.y) - (a.y - o.y) * (b.x - o.x);
  const half = (list: Point[]) => {
    const out: Point[] = [];
    for (const p of list) {
      while (out.length >= 2 && cross(out[out.length - 2], out[out.length - 1], p) <= 0) out.pop();
      out.push(p);
    }
    return out.slice(0, -1);
  };
  const hull = [...half(sorted), ...half([...sorted].reverse())];
  return hull.length ? `M${hull.map((p) => `${Math.round(p.x)},${Math.round(p.y)}`).join("L")}Z` : "";
}
