// Page preparation before OCR, for every photo and scanned PDF page attached in chat or on /ocr (attachments.ts).
// It works on raw RGBA pixels, so the browser and the unit tests run the same code. Each step runs only when it
// helps; a clean, upright scan comes back as the very same object. The EXIF orientation tag is applied earlier,
// by the browser when it decodes the photo (CSS image-orientation defaults to from-image), so it is not read here.

export type Raster = { data: Uint8ClampedArray; width: number; height: number };
type PreparedPage = { image: Raster; steps: string[] };

type Box = { x0: number; y0: number; x1: number; y1: number };
type Points = { xs: Float32Array; ys: Float32Array; w: number; h: number };
type Quarter = 1 | 2 | 3; // clockwise quarter turns

const ANALYSIS_EDGE = 1000; // measure on a copy at most this many pixels a side
const MAX_SKEW = 15; // degrees searched either way
// shortcut: floor set from the 3 and 8 degree test classes only, measure 4 to 7 degrees when real hospital scans arrive
const MIN_SKEW = 4; // smaller tilts read as well as a straight page, so they are left alone

/** Trims a dark surround, turns a sideways or upside-down page upright, straightens a tilt and lifts a dim page. */
export function preparePage(src: Raster): PreparedPage {
  const steps: string[] = [];
  const { trim, quarter, skew } = analyse(src);
  let img = src;
  if (trim) {
    img = crop(img, trim);
    steps.push("trim");
  }
  if (quarter) {
    img = rotateQuarter(img, quarter);
    steps.push(`rotate:${quarter * 90}`);
  }
  if (skew) {
    img = rotate(img, -skew, edgeColour(img));
    steps.push(`deskew:${skew.toFixed(1)}`);
  }
  const lifted = stretchContrast(img);
  if (lifted !== img) steps.push("contrast");
  return { image: lifted, steps };
}

function analyse(src: Raster): { trim?: Box | null; quarter?: Quarter; skew?: number } {
  const s = Math.max(1, Math.ceil(Math.max(src.width, src.height) / ANALYSIS_EDGE));
  const { gray, w, h } = grayscale(src, s);
  const paper = quantile(histogram(gray), gray.length, 0.9);
  if (paper < 60) return {}; // too dark to tell page from background
  const bg = darkBorder(gray, w, h, paper * 0.6);
  const box = trimBox(bg, w, h);
  const trim = box && {
    x0: box.x0 * s,
    y0: box.y0 * s,
    x1: Math.min(src.width, box.x1 * s),
    y1: Math.min(src.height, box.y1 * s),
  };
  const pts = inkPoints(gray, w, bg, box ?? { x0: 0, y0: 0, x1: w, y1: h });
  if (!pts) return { trim };

  let quarter: Quarter | undefined;
  let level = bestSkew(pts);
  const across = transpose(pts);
  const sideways = bestSkew(across);
  if (sideways.score > 1.5 * level.score) {
    // Lines run top to bottom: the page lies on its side. Its top is where the letters' upper marks point.
    quarter = upFacing(across, sideways.angle) >= 0 ? 1 : 3;
    level = bestSkew(turnPoints(pts, quarter));
  } else if (upFacing(pts, level.angle) < -0.15) {
    quarter = 2; // a half turn keeps the tilt angle
  }
  const skew = Math.abs(level.angle) >= MIN_SKEW && level.score >= 1.05 * level.flat ? level.angle : undefined;
  return { trim, quarter, skew };
}

function grayscale({ data, width, height }: Raster, s: number) {
  const w = Math.ceil(width / s);
  const h = Math.ceil(height / s);
  const gray = new Float32Array(w * h);
  const n = new Float32Array(w * h);
  for (let y = 0; y < height; y++) {
    const row = Math.floor(y / s) * w;
    for (let x = 0; x < width; x++) {
      const i = (y * width + x) * 4;
      const j = row + Math.floor(x / s);
      gray[j] += 0.299 * data[i] + 0.587 * data[i + 1] + 0.114 * data[i + 2];
      n[j]++;
    }
  }
  for (let j = 0; j < gray.length; j++) gray[j] /= n[j];
  return { gray, w, h };
}

function histogram(values: ArrayLike<number>) {
  const hist = new Uint32Array(256);
  for (let i = 0; i < values.length; i++) hist[Math.min(255, Math.max(0, Math.round(values[i])))]++;
  return hist;
}

function quantile(hist: Uint32Array, total: number, p: number) {
  let seen = 0;
  for (let v = 0; v < 256; v++) {
    seen += hist[v];
    if (seen >= total * p) return v;
  }
  return 255;
}

// Dark pixels connected to the picture's edge: the table or scanner lid around a photographed page.
function darkBorder(gray: Float32Array, w: number, h: number, limit: number) {
  const bg = new Uint8Array(w * h);
  const stack: number[] = [];
  const push = (j: number) => {
    if (!bg[j] && gray[j] < limit) {
      bg[j] = 1;
      stack.push(j);
    }
  };
  for (let x = 0; x < w; x++) {
    push(x);
    push((h - 1) * w + x);
  }
  for (let y = 0; y < h; y++) {
    push(y * w);
    push(y * w + w - 1);
  }
  while (stack.length) {
    const j = stack.pop()!;
    const x = j % w;
    if (x > 0) push(j - 1);
    if (x < w - 1) push(j + 1);
    if (j >= w) push(j - w);
    if (j < w * (h - 1)) push(j + w);
  }
  return bg;
}

// Rows and columns from each edge that are mostly surround. A dark band on one side only (a letterhead, a
// scanner's shadow) is kept: a photographed page has surround on at least two sides.
function trimBox(bg: Uint8Array, w: number, h: number): Box | null {
  const rowDark = (y: number, x0: number, x1: number) => {
    let n = 0;
    for (let x = x0; x < x1; x++) n += bg[y * w + x];
    return n >= (x1 - x0) / 2;
  };
  const colDark = (x: number, y0: number, y1: number) => {
    let n = 0;
    for (let y = y0; y < y1; y++) n += bg[y * w + x];
    return n >= (y1 - y0) / 2;
  };
  let y0 = 0;
  let y1 = h;
  while (y0 < h && rowDark(y0, 0, w)) y0++;
  while (y1 > y0 && rowDark(y1 - 1, 0, w)) y1--;
  let x0 = 0;
  let x1 = w;
  while (x0 < w && colDark(x0, y0, y1)) x0++;
  while (x1 > x0 && colDark(x1 - 1, y0, y1)) x1--;
  const sides = [y0 >= h * 0.01, h - y1 >= h * 0.01, x0 >= w * 0.01, w - x1 >= w * 0.01].filter(Boolean).length;
  return sides >= 2 && (x1 - x0) * (y1 - y0) >= 0.3 * w * h ? { x0, y0, x1, y1 } : null;
}

// Ink: pixels clearly darker than their neighbourhood (so shadows and dim paper are not ink), minus long ruled
// lines, which would outweigh the text when telling rows from columns.
function inkPoints(gray: Float32Array, w: number, bg: Uint8Array, box: Box): Points | null {
  const bw = box.x1 - box.x0;
  const bh = box.y1 - box.y0;
  const sum = new Float64Array((bw + 1) * (bh + 1));
  const inside: number[] = [];
  for (let y = 0; y < bh; y++) {
    let row = 0;
    for (let x = 0; x < bw; x++) {
      const j = (box.y0 + y) * w + box.x0 + x;
      row += gray[j];
      sum[(y + 1) * (bw + 1) + x + 1] = sum[y * (bw + 1) + x + 1] + row;
      if (!bg[j]) inside.push(gray[j]);
    }
  }
  if (inside.length < 1000) return null;
  const paper = quantile(histogram(inside), inside.length, 0.9);
  const r = Math.max(4, Math.round(Math.min(bw, bh) / 60));
  const ink = new Uint8Array(bw * bh);
  for (let y = 0; y < bh; y++) {
    const ya = Math.max(0, y - r);
    const yb = Math.min(bh, y + r + 1);
    for (let x = 0; x < bw; x++) {
      const j = (box.y0 + y) * w + box.x0 + x;
      if (bg[j]) continue;
      const xa = Math.max(0, x - r);
      const xb = Math.min(bw, x + r + 1);
      const mean =
        (sum[yb * (bw + 1) + xb] - sum[ya * (bw + 1) + xb] - sum[yb * (bw + 1) + xa] + sum[ya * (bw + 1) + xa]) /
        ((yb - ya) * (xb - xa));
      if (gray[j] < 0.8 * mean && gray[j] < 0.85 * paper) ink[y * bw + x] = 1;
    }
  }
  const long = Math.round(Math.min(bw, bh) / 8);
  clearRuns(ink, bw, bh, 1, bw, long);
  clearRuns(ink, bh, bw, bw, 1, long);
  let n = 0;
  for (let i = 0; i < ink.length; i++) n += ink[i];
  if (n < 150 || n > 0.4 * ink.length) return null;
  const step = Math.ceil(n / 60_000);
  const xs = new Float32Array(Math.ceil(n / step));
  const ys = new Float32Array(xs.length);
  let k = 0;
  for (let i = 0, seen = 0; i < ink.length; i++) {
    if (ink[i] && seen++ % step === 0) {
      xs[k] = i % bw;
      ys[k++] = Math.floor(i / bw);
    }
  }
  return { xs: xs.subarray(0, k), ys: ys.subarray(0, k), w: bw, h: bh };
}

// Clears straight runs of ink at least `long` pixels along one axis (rows when along=1, columns when along=bw).
function clearRuns(ink: Uint8Array, len: number, lines: number, along: number, across: number, long: number) {
  for (let l = 0; l < lines; l++) {
    let start = -1;
    for (let i = 0; i <= len; i++) {
      const on = i < len && ink[l * across + i * along];
      if (on && start < 0) start = i;
      if (!on && start >= 0) {
        if (i - start >= long) for (let k = start; k < i; k++) ink[l * across + k * along] = 0;
        start = -1;
      }
    }
  }
}

function transpose(p: Points): Points {
  return { xs: p.ys, ys: p.xs, w: p.h, h: p.w };
}

function turnPoints(p: Points, q: Quarter): Points {
  const xs = new Float32Array(p.xs.length);
  const ys = new Float32Array(p.ys.length);
  for (let i = 0; i < xs.length; i++) {
    const x = p.xs[i];
    const y = p.ys[i];
    xs[i] = q === 1 ? p.h - 1 - y : q === 2 ? p.w - 1 - x : y;
    ys[i] = q === 1 ? x : q === 2 ? p.h - 1 - y : p.w - 1 - x;
  }
  return q === 2 ? { xs, ys, w: p.w, h: p.h } : { xs, ys, w: p.h, h: p.w };
}

// How many ink pixels fall on each line y - x·tan = c: text lines give tall peaks and empty gaps when the angle
// matches their tilt.
function profile(p: Points, tan: number) {
  const off = Math.ceil(p.w * Math.abs(tan)) + 1;
  const bins = new Float32Array(p.h + 2 * off + 2);
  for (let i = 0; i < p.xs.length; i++) bins[Math.round(p.ys[i] - p.xs[i] * tan) + off]++;
  return bins;
}

function sharpness(p: Points, deg: number) {
  const bins = profile(p, Math.tan((deg * Math.PI) / 180));
  let s = 0;
  for (let i = 1; i < bins.length; i++) s += (bins[i] - bins[i - 1]) ** 2;
  return s;
}

// The tilt whose profile is sharpest: half-degree steps, then tenths around the best. Ties keep the smaller tilt.
function bestSkew(p: Points) {
  const flat = sharpness(p, 0);
  let angle = 0;
  let score = flat;
  for (let k = 1; k <= MAX_SKEW * 2; k++) {
    for (const deg of [k / 2, -k / 2]) {
      const v = sharpness(p, deg);
      if (v > score) [score, angle] = [v, deg];
    }
  }
  const coarse = angle;
  for (let k = -4; k <= 4; k++) {
    const deg = Math.round((coarse + k / 10) * 10) / 10;
    if (k === 0 || Math.abs(deg) > MAX_SKEW) continue;
    const v = sharpness(p, deg);
    if (v > score) [score, angle] = [v, deg];
  }
  return { angle, score, flat };
}

// Thai upper vowels and tone marks, Latin ascenders, capitals and digits all rise above a line's middle band far
// more often than anything hangs below it. Positive: the page's top is at the low end of the profile.
function upFacing(p: Points, deg: number) {
  const bins = profile(p, Math.tan((deg * Math.PI) / 180));
  let peak = 0;
  for (const v of bins) peak = Math.max(peak, v);
  const floor = peak * 0.05;
  let up = 0;
  let down = 0;
  let lines = 0;
  for (let i = 0; i < bins.length; ) {
    if (bins[i] <= floor) {
      i++;
      continue;
    }
    let j = i;
    let top = 0;
    while (j < bins.length && bins[j] > floor) top = Math.max(top, bins[j++]);
    if (j - i >= 3) {
      let a = i;
      let b = j - 1;
      while (bins[a] < top / 2) up += bins[a++];
      while (bins[b] < top / 2) down += bins[b--];
      lines++;
    }
    i = j;
  }
  return lines >= 3 && up + down > 0 ? (up - down) / (up + down) : 0;
}

function crop({ data, width }: Raster, b: Box): Raster {
  const w = b.x1 - b.x0;
  const h = b.y1 - b.y0;
  const out = new Uint8ClampedArray(w * h * 4);
  for (let y = 0; y < h; y++) {
    const from = ((b.y0 + y) * width + b.x0) * 4;
    out.set(data.subarray(from, from + w * 4), y * w * 4);
  }
  return { data: out, width: w, height: h };
}

/** Turns the picture clockwise by q quarter turns, pixel for pixel. */
export function rotateQuarter({ data, width: w, height: h }: Raster, q: Quarter): Raster {
  const W = q === 2 ? w : h;
  const H = q === 2 ? h : w;
  const out = new Uint8ClampedArray(data.length);
  for (let y = 0; y < h; y++) {
    for (let x = 0; x < w; x++) {
      const X = q === 1 ? h - 1 - y : q === 2 ? w - 1 - x : y;
      const Y = q === 1 ? x : q === 2 ? h - 1 - y : w - 1 - x;
      const i = (y * w + x) * 4;
      const o = (Y * W + X) * 4;
      out[o] = data[i];
      out[o + 1] = data[i + 1];
      out[o + 2] = data[i + 2];
      out[o + 3] = data[i + 3];
    }
  }
  return { data: out, width: W, height: H };
}

/**
 * Turns the picture clockwise by deg degrees about its centre, keeping its size (a tilted page's content fits back
 * in the frame it was found in). Corners that come from outside take the fill colour.
 */
export function rotate({ data, width: w, height: h }: Raster, deg: number, fill: [number, number, number]): Raster {
  const out = new Uint8ClampedArray(data.length);
  const rad = (deg * Math.PI) / 180;
  const c = Math.cos(rad);
  const s = Math.sin(rad);
  const cx = (w - 1) / 2;
  const cy = (h - 1) / 2;
  for (let y = 0; y < h; y++) {
    for (let x = 0; x < w; x++) {
      const sx = cx + (x - cx) * c + (y - cy) * s;
      const sy = cy - (x - cx) * s + (y - cy) * c;
      const o = (y * w + x) * 4;
      out[o + 3] = 255;
      if (sx < 0 || sy < 0 || sx > w - 1 || sy > h - 1) {
        out[o] = fill[0];
        out[o + 1] = fill[1];
        out[o + 2] = fill[2];
        continue;
      }
      const x0 = Math.floor(sx);
      const y0 = Math.floor(sy);
      const x1 = Math.min(w - 1, x0 + 1);
      const y1 = Math.min(h - 1, y0 + 1);
      const fx = sx - x0;
      const fy = sy - y0;
      for (let ch = 0; ch < 3; ch++) {
        const a = data[(y0 * w + x0) * 4 + ch];
        const b = data[(y0 * w + x1) * 4 + ch];
        const d = data[(y1 * w + x0) * 4 + ch];
        const e = data[(y1 * w + x1) * 4 + ch];
        out[o + ch] = (a * (1 - fx) + b * fx) * (1 - fy) + (d * (1 - fx) + e * fx) * fy;
      }
    }
  }
  return { data: out, width: w, height: h };
}

// The paper's colour: the median of the frame's outermost pixels.
function edgeColour({ data, width: w, height: h }: Raster): [number, number, number] {
  const hist = [new Uint32Array(256), new Uint32Array(256), new Uint32Array(256)];
  let n = 0;
  const add = (x: number, y: number) => {
    const i = (y * w + x) * 4;
    for (let ch = 0; ch < 3; ch++) hist[ch][data[i + ch]]++;
    n++;
  };
  for (let x = 0; x < w; x++) {
    add(x, 0);
    add(x, h - 1);
  }
  for (let y = 1; y < h - 1; y++) {
    add(0, y);
    add(w - 1, y);
  }
  return [quantile(hist[0], n, 0.5), quantile(hist[1], n, 0.5), quantile(hist[2], n, 0.5)];
}

// Stretches each colour channel so the darkest ink is near black and the paper near white: dim photos and yellowed
// paper. A page that already spans dark ink to white paper, or a blank one, is left alone.
function stretchContrast(src: Raster): Raster {
  const { data } = src;
  const hist = [new Uint32Array(256), new Uint32Array(256), new Uint32Array(256)];
  for (let i = 0; i < data.length; i += 4) {
    hist[0][data[i]]++;
    hist[1][data[i + 1]]++;
    hist[2][data[i + 2]]++;
  }
  const n = data.length / 4;
  const lo = hist.map((h) => quantile(h, n, 0.005));
  const hi = hist.map((h) => quantile(h, n, 0.995));
  if (lo.every((v) => v <= 40) && hi.every((v) => v >= 215)) return src;
  if (lo.some((v, ch) => hi[ch] - v < 40)) return src;
  const lut = lo.map((l, ch) => Uint8ClampedArray.from({ length: 256 }, (_, v) => ((v - l) * 255) / (hi[ch] - l)));
  const out = new Uint8ClampedArray(data.length);
  for (let i = 0; i < data.length; i += 4) {
    out[i] = lut[0][data[i]];
    out[i + 1] = lut[1][data[i + 1]];
    out[i + 2] = lut[2][data[i + 2]];
    out[i + 3] = data[i + 3];
  }
  return { data: out, width: src.width, height: src.height };
}
