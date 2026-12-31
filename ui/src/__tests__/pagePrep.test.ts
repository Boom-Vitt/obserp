import { describe, expect, it } from "vitest";
import { preparePage, rotate, rotateQuarter, type Raster } from "../components/ai/pagePrep";

// A generated page: lines of word-like glyph blocks, with upper marks and ascenders above the middle band more often
// than descenders below it, as in Thai and Latin print.
function page(w = 600, h = 800, seed = 7): Raster {
  const data = new Uint8ClampedArray(w * h * 4).fill(255);
  let state = seed;
  const rand = () => ((state = (state * 1103515245 + 12345) % 2 ** 31) / 2 ** 31);
  const ink = (x0: number, y0: number, x1: number, y1: number) => {
    for (let y = y0; y < y1; y++) for (let x = x0; x < x1; x++) data.fill(20, (y * w + x) * 4, (y * w + x) * 4 + 3);
  };
  for (let base = 90; base < h - 80; base += 30) {
    const end = w - 60 - rand() * 160;
    for (let x = 60; x < end; ) {
      const gw = 5 + Math.floor(rand() * 5);
      ink(x, base - 9, x + 2, base);
      ink(x + gw - 2, base - 9, x + gw, base);
      ink(x, base - 9, x + gw, base - 7);
      if (rand() < 0.35) ink(x, base - 16, x + 2, base - 9);
      if (rand() < 0.25) ink(x + 1, base - 14, x + 4, base - 11);
      if (rand() < 0.1) ink(x + gw - 2, base, x + gw, base + 5);
      x += gw + 2 + (rand() < 0.2 ? 8 : 0);
    }
  }
  return { data, width: w, height: h };
}

// Mean absolute difference per channel value.
function diff(a: Raster, b: Raster) {
  expect([a.width, a.height]).toEqual([b.width, b.height]);
  let d = 0;
  for (let i = 0; i < a.data.length; i++) d += Math.abs(a.data[i] - b.data[i]);
  return d / a.data.length;
}

function spread({ data }: Raster) {
  const v = [...data.filter((_, i) => i % 4 === 1)].sort((x, y) => x - y);
  return [v[Math.floor(v.length * 0.005)], v[Math.floor(v.length * 0.995)]];
}

const WHITE: [number, number, number] = [255, 255, 255];

describe("preparePage", () => {
  const clean = page();

  it("leaves a clean upright page untouched", () => {
    const { image, steps } = preparePage(clean);
    expect(steps).toEqual([]);
    expect(image).toBe(clean);
  });

  it.each([
    [1, "rotate:270"],
    [2, "rotate:180"],
    [3, "rotate:90"],
  ] as const)("turns a page turned %i quarter(s) back upright", (q, step) => {
    const { image, steps } = preparePage(rotateQuarter(clean, q));
    expect(steps).toEqual([step]);
    expect(diff(image, clean)).toBe(0);
  });

  it.each([3, -3])("leaves a page tilted %i° alone", (deg) => {
    expect(preparePage(rotate(clean, deg, WHITE)).steps).toEqual([]);
  });

  it.each([5, -5, 8, -8])("straightens a page tilted %i°", (deg) => {
    const tilted = rotate(clean, deg, WHITE);
    const { image, steps } = preparePage(tilted);
    expect(steps).toHaveLength(1);
    const [, angle] = steps[0].split(":");
    expect(Math.abs(Number(angle) - deg)).toBeLessThanOrEqual(0.3);
    expect(diff(image, clean)).toBeLessThan(diff(tilted, clean) / 2);
    expect(preparePage(image).steps).toEqual([]);
  });

  it("trims a dark table around a photographed page", () => {
    const w = 760;
    const h = 980;
    const data = new Uint8ClampedArray(w * h * 4);
    for (let i = 0; i < data.length; i += 4) data.set([52, 40, 31, 255], i);
    for (let y = 0; y < clean.height; y++) {
      data.set(clean.data.subarray(y * clean.width * 4, (y + 1) * clean.width * 4), ((y + 90) * w + 80) * 4);
    }
    const { image, steps } = preparePage({ data, width: w, height: h });
    expect(steps).toEqual(["trim"]);
    expect(diff(image, clean)).toBe(0);
  });

  it("lifts a dim, yellowed page", () => {
    const data = clean.data.map((v, i) => (i % 4 === 3 ? v : (i % 4 === 2 ? 60 : 90) + v * 0.35));
    const { image, steps } = preparePage({ ...clean, data });
    expect(steps).toEqual(["contrast"]);
    const [lo, hi] = spread(image);
    expect(lo).toBeLessThan(20);
    expect(hi).toBeGreaterThan(240);
  });

  it("handles a tilted, dim page lying on its side in one pass", () => {
    const worn = rotateQuarter(rotate(clean, 8, WHITE), 1);
    const dim = { ...worn, data: worn.data.map((v, i) => (i % 4 === 3 ? v : 70 + v * 0.4)) };
    const { image, steps } = preparePage(dim);
    expect(steps.map((s) => s.split(":")[0])).toEqual(["rotate", "deskew", "contrast"]);
    expect(steps[0]).toBe("rotate:270");
    expect([image.width, image.height]).toEqual([clean.width, clean.height]);
  });

  it("leaves a blank page alone", () => {
    const blank = { data: new Uint8ClampedArray(400 * 500 * 4).fill(250), width: 400, height: 500 };
    expect(preparePage(blank).steps).toEqual([]);
  });
});
