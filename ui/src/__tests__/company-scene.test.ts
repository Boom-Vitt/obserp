import { describe, expect, it } from "vitest";
import { COMPANY_ZONES, OFFICE_ZONES, officeZoneFor, type DepartmentId } from "../lib/office-world";
import { CAMPUS_DISTANCE, MAX_POLAR_ANGLE, PAN_MAX, PAN_MIN, fitBoxes, minimumHomeZoom, screenAxes } from "../components/three/fit";
import { Vector3 } from "three";
import { SOURCES, activity, describeFigure, type Figure, type Figures } from "../components/three/figures";
import { COMPANY_BAYS, COMPANY_CAPACITY, COMPANY_FOOTPRINTS, COMPANY_VIEW, FOUNTAIN_AT, LAMP_POOLS, SIGNS, boulevard, campus, fitCompany, foliage, companyParts, companyPlaceOf, companyWalkers, grounds, paving } from "../components/three/company/build";
import { campusDaylight, daylight } from "../components/three/daylight";

const SCENE_ZONES = (Object.keys(COMPANY_ZONES) as (DepartmentId | "overview")[]).filter((id): id is DepartmentId => id !== "overview");
const fig = (count: number, extra: Partial<Figure> = {}): Figure => ({ count, more: false, at: 0, ...extra });
const live = (figures: Figures, staffed = SCENE_ZONES) => activity(figures, staffed);

describe("the company campus", () => {
  it("opens the business campus by default and preserves all navigation targets", () => {
    expect(OFFICE_ZONES).toBe(COMPANY_ZONES);
    const routes = {
      overview: "/", accounting: "/finance", clinic: "/pos", inventory: "/inventory", purchasing: "/purchases",
      people: "/hr", crm: "/clients", documents: "/ocr", projects: "/planner", assistant: "/ai",
      factory: "/data-factory", settings: "/settings",
    };
    expect(Object.fromEntries(Object.entries(COMPANY_ZONES).map(([id, zone]) => [id, zone.route]))).toEqual(routes);
    for (const [id, route] of Object.entries(routes)) expect(officeZoneFor(route)).toBe(id);
    expect(officeZoneFor("/erp-suite")).toBe("inventory");
  });

  it("places the Data Factory on its own plot at grade, clear of HQ", () => {
    const { factory, assistant } = COMPANY_ZONES;
    expect(factory.at[1]).toBe(0);
    expect([0, 2].some((i) => Math.abs(factory.at[i] - assistant.at[i]) > (factory.size[i] + assistant.size[i]) / 2)).toBe(true);
  });

  it("leaves a positive gap between all five buildings, including their entrance aprons", () => {
    expect(COMPANY_FOOTPRINTS).toHaveLength(5);
    for (const [i, a] of COMPANY_FOOTPRINTS.entries()) {
      expect(a.at[1]).toBe(0);
      for (const b of COMPANY_FOOTPRINTS.slice(i + 1)) {
        expect([0, 2].some((k) => Math.abs(a.at[k] - b.at[k]) > (a.size[k] + b.size[k]) / 2)).toBe(true);
      }
    }
  });

  it("keeps ground across the full bottom edge during fit, pan, tilt and zoom-out", () => {
    for (const [width, height] of [[1275, 680], [1440, 900], [1280, 480], [1280, 420], [2560, 1080], [820, 1180]]) {
      const area = { left: 8, right: width - 8, top: 69, bottom: height - 283 };
      const fit = fitCompany(width, height, area);
      const zoom = minimumHomeZoom(width, height, fit);
      if (height >= 480) expect(zoom).toBeCloseTo(fit.zoom * 0.7);
      const tilted = [-1.32, 0, 0.98].map(angle => new Vector3().setFromSphericalCoords(1, MAX_POLAR_ANGLE, angle));
      for (const direction of [fit.direction, ...tilted]) {
        const { right, up } = screenAxes(direction);
        for (const target of [fit.target, PAN_MIN, PAN_MAX]) for (const edge of [-0.5, 0, 0.5]) {
          const ray = target.clone().addScaledVector(right, edge * width / zoom)
            .addScaledVector(up, ((area.top + area.bottom) / 2 - height) / zoom);
          const distance = ray.y / direction.y;
          const { x, z } = ray.addScaledVector(direction, -distance);
          const view = `${width}×${height}, ground (${x.toFixed(1)}, ${z.toFixed(1)})`;
          expect(CAMPUS_DISTANCE + distance, view).toBeGreaterThan(0.1);
          expect(paving.some(({ at, size }) => at[1] < 0 &&
            Math.abs(x - at[0]) <= size[0] / 2 && Math.abs(z - at[2]) <= size[1] / 2), view).toBe(true);
        }
      }
    }
  });

  it("carries the two gate streets through the park into lit blocks on both sides of the dashboard", () => {
    for (const side of [-1, 1]) {
      const road = paving.find(p => p.at[0] === side * 43 && p.at[2] > 0 && p.size[0] === 6);
      expect(road).toBeDefined();
      expect(road!.at[2] - road!.size[1] / 2).toBe(27);
      expect(road!.at[2] + road!.size[1] / 2).toBeGreaterThan(169);
      expect(grounds.glow.some(p => p.at[0] * side > 43 && p.at[2] > 61 && p.night)).toBe(true);
      expect(foliage.some(p => p.at[0] * side > 43 && p.at[2] > 61)).toBe(true);
    }
  });

  it("keeps every facade sign in the unobstructed launch frame in both orientations", () => {
    expect(SIGNS.map((s) => s.text)).toContain("Data Factory / โรงงานข้อมูล");
    for (const [width, height, top, bottom] of [[1440, 900, 68, 690], [390, 844, 72, 630], [874, 402, 72, 280]]) {
      const { direction, target, zoom } = fitCompany(width, height, { left: 8, right: width - 8, top, bottom });
      const { right, up } = screenAxes(direction);
      for (const sign of SIGNS) for (const dx of [-0.5, 0.5]) for (const dy of [-0.5, 0.5]) {
        const corner = new Vector3(sign.x + sign.w * dx, sign.y + sign.h * dy, sign.z).sub(target);
        expect(Math.abs(corner.dot(right)) * zoom, sign.text).toBeLessThan(width / 2 - 8);
        expect(Math.abs(corner.dot(up)) * zoom, sign.text).toBeLessThan((bottom - top) / 2);
      }
    }
  });

  it("uses bilingual business copy and fits every room in the available camera frame", () => {
    const { right, up } = screenAxes(COMPANY_VIEW);
    for (const { label, labelTh, detail, detailTh, at, size } of Object.values(COMPANY_ZONES)) {
      expect(label).toMatch(/[a-z]/i);
      expect(labelTh).toMatch(/[ก-๙]/);
      expect([label, labelTh, detail, detailTh].join(" ")).not.toMatch(/hospital|clinic|patient|pharmacy|ward|โรงพยาบาล|คลินิก|ผู้ป่วย|เภสัช/i);
      expect(at.every(Number.isFinite) && size.every((n) => Number.isFinite(n) && n > 0)).toBe(true);
      for (const [w, h] of [[390, 540], [800, 700]]) {
        const { zoom, target } = fitBoxes([{ at, size }], w, h, COMPANY_VIEW, 0.78);
        expect(zoom).toBeGreaterThan(0);
        for (const x of [-0.5, 0.5]) for (const y of [0, 1]) for (const z of [-0.5, 0.5]) {
          const corner = new Vector3(at[0] + x * size[0], at[1] + y * size[1], at[2] + z * size[2]).sub(target);
          expect(Math.abs(corner.dot(right)) * zoom, label).toBeLessThan(w / 2);
          expect(Math.abs(corner.dot(up)) * zoom, label).toBeLessThan(h / 2);
        }
      }
    }
  });

  it("places every department inside a building in the launch view", () => {
    for (const id of SCENE_ZONES) {
      const { at, size } = COMPANY_ZONES[id];
      const inside = COMPANY_FOOTPRINTS.some((box) => [0, 2].every((k) => Math.abs(at[k] - box.at[k]) <= (box.size[k] - size[k]) / 2 + 0.01) && at[1] + size[1] <= box.at[1] + box.size[1]);
      expect(inside, id).toBe(true);
    }
  });

  it("gives no two zones the same ground, so each label has its own object under it", () => {
    const zones = SCENE_ZONES.map((id) => COMPANY_ZONES[id]);
    for (const [i, a] of zones.entries()) for (const b of zones.slice(i + 1)) {
      const apart = [0, 1, 2].some((k) => Math.abs(a.at[k] + (k === 1 ? a.size[1] / 2 : 0) - b.at[k] - (k === 1 ? b.size[1] / 2 : 0)) >= (a.size[k] + b.size[k]) / 2 - 0.01);
      expect(apart, `${a.label} / ${b.label}`).toBe(true);
    }
  });

  it("reads the shop from POS sales and the warehouse from every store's stock", () => {
    expect(SOURCES.find((s) => s.id === "clinic")?.route).toBe("/pos");
    expect(SOURCES.filter((s) => s.route === "/inventory").map((s) => s.id)).toEqual(["inventory"]);
    expect(describeFigure("clinic", fig(3), "Shop", false).text).toBe("3 shop sales");
  });

  it("draws a truck per order to receive, a customer per sale and a carton stack per stock line, as many as there is room for", () => {
    const shelf = { onHand: true, reorder: false, expiry: false, expired: false };
    const a = live({ purchasing: fig(9), clinic: fig(40), inventory: fig(30, { shelves: Array(30).fill(shelf) }) });
    expect(a.trucks).toBe(COMPANY_BAYS.length);
    expect(a.shelves).toHaveLength(COMPANY_CAPACITY.inventory!);
    const people = companyWalkers(a);
    expect(people.filter((w) => w.group === "clinic")).toHaveLength(COMPANY_CAPACITY.clinic!);
    expect(people.filter((w) => w.group === "purchasing")).toHaveLength(COMPANY_BAYS.length);
    // An empty campus draws nothing that counts.
    const idle = companyParts(live({}, []));
    expect(idle.boxes.length + idle.glow.length).toBe(0);
    expect(companyParts(a).boxes.length).toBeGreaterThan(0);
    expect(companyWalkers(live({}, []))).toEqual([]);
  });

  it("stands each person on the HR list in their own department's zone", () => {
    expect(["Sales", "ฝ่ายขาย", "Warehouse", "คลังสินค้า", "Finance", "หน้าร้าน", "จัดซื้อ", "Executive office", "Legal"].map(companyPlaceOf)).toEqual(
      ["crm", "crm", "inventory", "inventory", "accounting", "clinic", "purchasing", "settings", "documents"],
    );
    const staff = [...Array(3).fill({ department: "Sales", position: "" }), ...Array(2).fill({ department: "Warehouse", position: "" })];
    const people = companyWalkers({ ...live({}), staff });
    expect(people.filter((w) => w.zone === "crm")).toHaveLength(3);
    expect(people.filter((w) => w.zone === "inventory")).toHaveLength(2);
    // Everyone stands inside their own zone's footprint.
    for (const w of people) {
      const { at, size } = COMPANY_ZONES[w.zone];
      expect(Math.abs(w.to[0] - at[0]), w.zone).toBeLessThanOrEqual(size[0] / 2);
      expect(Math.abs(w.to[2] - at[2]), w.zone).toBeLessThanOrEqual(size[2] / 2);
    }
    // Without the list: two at rest in each zone the viewer may open.
    expect(companyWalkers(live({}, ["crm"])).map((w) => w.zone)).toEqual(["crm", "crm"]);
  });

  it("keeps passing traffic separate from counted cars and pairs headlamps with tail lights", () => {
    const lamps = boulevard.glow;
    const front = lamps.filter(light => light.night === "#FFE8A8");
    const rear = lamps.filter(light => light.night === "#FF5C5C");
    expect(front.length).toBeGreaterThan(0);
    expect(front.length).toBe(rear.length);
    front.forEach(({ at: [x, y, z] }, i) => {
      expect(rear[i].at.slice(0, 2)).toEqual([x, y]);
      expect(z - rear[i].at[2]).toBeCloseTo(3.9);
    });
    expect(companyParts(live({})).glow).toHaveLength(0);
  });

  it("keeps the HQ side lights outside the opaque core but inside the glass", () => {
    const side = campus.glow.filter(({ at: [x, y], size: [w] }) => x > 9 && x < 10.5 && y < 6 && w === 0.05);
    expect(side.length).toBeGreaterThan(0);
    for (const { at: [x], size: [w] } of side) {
      expect(x - w / 2).toBeGreaterThan(10.5 - 0.325);
      expect(x + w / 2).toBeLessThan(10.5 - 0.17);
    }
  });

  it("provides atmospheric 3D sky, lush landscaping, central fountain plaza and evening streetlamp lighting", () => {
    const noon = campusDaylight(12);
    const sunset = campusDaylight(17.5);
    const night = campusDaylight(21.5);
    expect(noon.fog).toMatch(/^#[0-9A-F]{6}$/);
    expect(sunset.fog).not.toBe(noon.fog);
    expect(night.fog).not.toBe(noon.fog);
    expect(night.lightsOn).toBe(true);
    expect(night.stars).toBe(1);
    expect(daylight(12).arc).toBeGreaterThan(0.3);
    expect(daylight(12).elevation).toBeGreaterThan(0.8);
    expect(FOUNTAIN_AT).toEqual([1, 0, 7]);
    expect(LAMP_POOLS.length).toBeGreaterThanOrEqual(12);
    expect(foliage.length).toBeGreaterThan(200);
    expect(grounds.glow.length).toBeGreaterThanOrEqual(LAMP_POOLS.length);
    expect(campus.glow.length).toBeGreaterThan(40);
  });
});
