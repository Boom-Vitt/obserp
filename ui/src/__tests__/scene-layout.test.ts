import { readFileSync } from "node:fs";
import { Vector3 } from "three";
import { describe, expect, it } from "vitest";
import { COMPANY_VIEW, fitCompany } from "../components/three/company/build";
import { VIEW_DIRECTION, fitBoxes, nextSceneDpr, screenAxes, type Footprint } from "../components/three/fit";
import { FrameHealth } from "../lib/display-mode";
import { layoutCard, layoutLabels, outlinePath, type Anchor, type Rect, type Size } from "../components/three/label-layout";

const area = { left: 8, top: 76, right: 1272, bottom: 622 };
const overlaps = (a: Rect, b: Rect) => a.x < b.x + b.w && b.x < a.x + a.w && a.y < b.y + b.h && b.y < a.y + a.h;

function expectTidy(rects: (Rect | null)[]) {
  const placed = rects.filter((r): r is Rect => r !== null);
  expect(placed).toHaveLength(rects.length);
  placed.forEach((r, i) => {
    expect(r.x).toBeGreaterThanOrEqual(area.left);
    expect(r.y).toBeGreaterThanOrEqual(area.top);
    expect(r.x + r.w).toBeLessThanOrEqual(area.right);
    expect(r.y + r.h).toBeLessThanOrEqual(area.bottom);
    for (const other of placed.slice(i + 1)) expect(overlaps(r, other), `${JSON.stringify(r)} x ${JSON.stringify(other)}`).toBe(false);
  });
}

describe("zone labels", () => {
  it("fits all eleven touch targets between the controls and HUD on a 320px phone", () => {
    const phone = { left: 8, top: 62, right: 312, bottom: 420 };
    const avoid = [{ x: 16, y: 76, w: 146, h: 44 }, { x: 224, y: 62, w: 88, h: 44 }, { x: 144, y: 62, w: 32, h: 358 }];
    const placements = layoutLabels(Array(11).fill({ x: 120, y: 190 }), Array(11).fill({ w: 123, h: 44 }), phone, { avoid });
    placements.forEach((box, i) => {
      if (!box) throw new Error("hidden department");
      expect(box.y + box.h).toBeLessThanOrEqual(phone.bottom);
      for (const other of [...avoid, ...placements.slice(0, i)]) {
        if (other) expect(box.x + box.w <= other.x || other.x + other.w <= box.x ||
          box.y + box.h <= other.y || other.y + other.h <= box.y).toBe(true);
      }
    });
  });

  it("bridges the hover gap on the real span above, below and beside department labels", () => {
    const css = readFileSync(new URL("../styles/cream-ledger.css", import.meta.url), "utf8");
    const bridge = (direction: string) => `.cl-zone-btn.is-hover${direction} .cl-zone-bridge`;
    expect(css).toContain(bridge(""));
    expect(css).toContain(bridge('[data-up="true"]'));
    expect(css).toContain(bridge('[data-side="right"]'));
    expect(css).toContain(bridge('[data-side="left"]') + " {");
  });

  it("puts the card beside a stack of labels so the next room remains clickable", () => {
    const label = { x: 380, y: 250, w: 120, h: 40 };
    const neighbours = [{ ...label, y: 198 }, { ...label, y: 302 }];
    const card = layoutCard(label, { left: 8, top: 90, right: 1100, bottom: 720 }, neighbours);
    expect(card.y).toBe(label.y);
    expect(card.x + card.w < label.x || card.x > label.x + label.w).toBe(true);
  });

  it("keeps long labels and their focus rings clear of the phone corridor and safe edges", () => {
    const phone = { left: 12, top: 140, right: 390, bottom: 690 };
    const corridor = { x: 177, y: 140, w: 48, h: 550 };
    const anchors: Anchor[] = [{ x: 165, y: 305 }, { x: 166, y: 306 }, { x: 380, y: 675 }];
    const sizes = [{ w: 130, h: 44 }, { w: 150, h: 60 }, { w: 390, h: 44 }];
    const [other, focused, tooWide] = layoutLabels(anchors, sizes, phone, {
      avoid: [corridor], priority: 1, maxShift: 72,
    });
    expect(tooWide).toBeNull();
    expect(focused).not.toBeNull();
    if (!focused) return;
    expect(focused.x + focused.w + 5).toBeLessThanOrEqual(corridor.x);
    if (other) expect(Math.abs(other.y - focused.y)).toBeGreaterThanOrEqual(54);
  });

  it("leave a label where it was asked for when nothing is in the way", () => {
    const sizes: Size[] = [{ w: 120, h: 30 }, { w: 140, h: 30 }, { w: 100, h: 30 }];
    const anchors: Anchor[] = [{ x: 400, y: 300 }, { x: 600, y: 400, align: -1 }, { x: 800, y: 400, align: 1 }];
    expect(layoutLabels(anchors, sizes, area)).toEqual([
      { x: 340, y: 285, w: 120, h: 30 },
      { x: 454, y: 385, w: 140, h: 30 },
      { x: 806, y: 385, w: 100, h: 30 },
    ]);
  });

  it("move crowded labels apart and keep them inside the free area", () => {
    // Four floors' labels squeezed onto nearly one spot, and two pressed into the bottom-right corner.
    const anchors: Anchor[] = [
      { x: 300, y: 300, align: -1 },
      { x: 302, y: 306, align: -1 },
      { x: 298, y: 310, align: -1 },
      { x: 300, y: 314, align: -1 },
      { x: 1270, y: 620 },
      { x: 1265, y: 615, align: 1 },
    ];
    const sizes: Size[] = [150, 120, 170, 140, 160, 130].map((w) => ({ w, h: 30 }));
    expectTidy(layoutLabels(anchors, sizes, area));
  });

  it("place the same labels the same way whatever order they come in", () => {
    const anchors: Anchor[] = [{ x: 500, y: 300 }, { x: 510, y: 305 }, { x: 505, y: 298, align: 1 }];
    const sizes: Size[] = [{ w: 120, h: 30 }, { w: 150, h: 30 }, { w: 90, h: 30 }];
    const forward = layoutLabels(anchors, sizes, area);
    const backward = layoutLabels([...anchors].reverse(), [...sizes].reverse(), area).reverse();
    expect(backward).toEqual(forward);
  });
});

describe("the hovered room's outline", () => {
  it("keeps only the corners on the outside, in order", () => {
    const square = [{ x: 0, y: 0 }, { x: 10, y: 0 }, { x: 10, y: 10 }, { x: 0, y: 10 }, { x: 5, y: 5 }, { x: 5, y: 0 }]
    expect(outlinePath(square)).toBe("M0,0L10,0L10,10L0,10Z")
    expect(outlinePath([])).toBe("")
  })
})

describe("a crowded or far view", () => {
  it("skips distant labels without blocking later labels, and gives focus first choice", () => {
    const anchors = [{ x: 160, y: -99 }, { x: 160, y: 118 }, { x: 170, y: 122 }];
    const sizes = Array.from({ length: 3 }, () => ({ w: 120, h: 34 }));
    const strip = { left: 8, top: 100, right: 300, bottom: 139 };
    const rects = layoutLabels(anchors, sizes, strip, { maxShift: 8 });
    expect(rects.map(Boolean)).toEqual([false, true, false]);
    expect(layoutLabels(anchors, sizes, strip, { maxShift: 8, priority: 2 }).map(Boolean)).toEqual([false, false, true]);
  });
});

/** The campus's real extent: headquarters, Data Factory, warehouse, finance and the team building. */
const CAMPUS: Record<string, Footprint> = {
  headquarters: { at: [0, 0, -11], size: [22, 20.8, 15] },
  factory: { at: [25, 0, -8], size: [21, 8.4, 16] },
  warehouse: { at: [-25, 0, -4.75], size: [20, 7.2, 19.5] },
  finance: { at: [-14, 0, 14], size: [18, 11.2, 13] },
  team: { at: [17, 0, 15], size: [18, 7.6, 13] },
};

describe("whole-campus fit", () => {
  it.each([
    { width: 402, height: 874, free: { left: 8, top: 138, right: 394, bottom: 701 } },
    { width: 874, height: 402, free: { left: 70, top: 69, right: 804, bottom: 276 } },
    { width: 1024, height: 768, free: { left: 8, top: 76, right: 1016, bottom: 598 } },
  ])("keeps every building, the fountain and the facade signs inside the free area at $width×$height", ({ width, height, free }) => {
    const { direction, target, zoom, offsetX, offsetY } = fitCompany(width, height, free);
    const { right, up } = screenAxes(direction);
    const expected: Record<string, Footprint> = {
      ...CAMPUS,
      fountain: { at: [1, 0, 7], size: [7.6, 1, 7.6] },
      "headquarters sign": { at: [1, 17.225, -6.08], size: [10, 1.95, 0.3] },
      "factory sign": { at: [25, 4.57, -2.23], size: [19.8, 1.96, 0.3] },
    };
    for (const [name, { at, size }] of Object.entries(expected)) {
      for (const sx of [-0.5, 0.5]) for (const sy of [0, 1]) for (const sz of [-0.5, 0.5]) {
        const corner = new Vector3(at[0] + sx * size[0], at[1] + sy * size[1], at[2] + sz * size[2]).sub(target);
        const x = width / 2 - offsetX + corner.dot(right) * zoom;
        const y = height / 2 - offsetY - corner.dot(up) * zoom;
        expect(x, name).toBeGreaterThan(free.left);
        expect(x, name).toBeLessThan(free.right);
        expect(y, name).toBeGreaterThan(free.top);
        expect(y, name).toBeLessThan(free.bottom);
      }
    }
  });

  const blocks: Footprint[] = [
    { at: [0, 0, -9], size: [30, 11.2, 8] },
    { at: [-19.5, 0, -9], size: [9, 8.4, 8] },
    { at: [19.5, 0, -9], size: [9, 8.4, 8] },
    { at: [0, 0, 7], size: [11.6, 2.8, 5.6] },
  ];

  it.each([
    [1280, 562],
    [1280, 594],
    [800, 290],
  ])("puts every corner inside a %ix%i view with a margin", (w, h) => {
    const { target, zoom } = fitBoxes(blocks, w, h);
    const { right, up } = screenAxes(VIEW_DIRECTION);
    let widest = 0;
    let tallest = 0;
    for (const { at, size } of blocks) {
      for (const sx of [-0.5, 0.5]) for (const sy of [0, 1]) for (const sz of [-0.5, 0.5]) {
        const corner = new Vector3(at[0] + sx * size[0], at[1] + sy * size[1], at[2] + sz * size[2]).sub(target);
        widest = Math.max(widest, Math.abs(corner.dot(right)) * zoom);
        tallest = Math.max(tallest, Math.abs(corner.dot(up)) * zoom);
      }
    }
    expect(widest).toBeLessThanOrEqual((w / 2) * 0.9 + 1e-6);
    expect(tallest).toBeLessThanOrEqual((h / 2) * 0.9 + 1e-6);
    // The fit is tight on one axis, so the blocks are as large as the view allows.
    expect(Math.max(widest / (w / 2), tallest / (h / 2))).toBeCloseTo(0.9, 5);
  });

  it("fills an upright phone's free area with the long side running up the screen", () => {
    const campus = Object.values(CAMPUS);
    // The free area between an iPhone's top bar and its home overlay.
    const [w, h] = [402, 567];
    const cover = (direction: Vector3) => {
      const { target, zoom } = fitBoxes(campus, w, h, direction, 0.96);
      const { right, up } = screenAxes(direction);
      const xs: number[] = [];
      const ys: number[] = [];
      for (const { at, size } of campus) {
        for (const sx of [-0.5, 0.5]) for (const sy of [0, 1]) for (const sz of [-0.5, 0.5]) {
          const corner = new Vector3(at[0] + sx * size[0], at[1] + sy * size[1], at[2] + sz * size[2]).sub(target);
          xs.push(corner.dot(right) * zoom);
          ys.push(corner.dot(up) * zoom);
        }
      }
      return ((Math.max(...xs) - Math.min(...xs)) * (Math.max(...ys) - Math.min(...ys))) / (w * h);
    };
    const free = { left: 0, right: w, top: 0, bottom: h };
    const upright = fitCompany(w, h, free).direction;
    expect(fitCompany(h, w, { ...free, right: h, bottom: w }).direction).toBe(COMPANY_VIEW);
    // The wide-screen view leaves a thin band; the upright one fills well over 40%.
    expect(cover(COMPANY_VIEW)).toBeLessThan(0.4);
    expect(cover(upright)).toBeGreaterThan(0.6);
  });
});

describe("render quality", () => {
  it("reduces pixel ratio during the first two slow windows before FrameHealth fails and never raises it", () => {
    const guard = new FrameHealth();
    let dpr = 1.5;
    for (let frame = 0; frame < 180; frame++) expect(guard.sample(1 / 60, true, false)).toBe(false);
    for (const expected of [1.25, 1]) {
      for (let frame = 0; frame < 20; frame++) expect(guard.sample(1 / 20, true, false)).toBe(false);
      dpr = nextSceneDpr(dpr, 20);
      expect(dpr).toBe(expected);
      expect(nextSceneDpr(dpr, 60)).toBe(expected);
    }
    expect(nextSceneDpr(1, 20)).toBe(1);
    expect(nextSceneDpr(1.5, 24)).toBe(1.5);
    expect(nextSceneDpr(1.2, 23)).toBe(1);
  });
});
