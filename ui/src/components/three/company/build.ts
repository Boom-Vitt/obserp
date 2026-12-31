import { COMPANY_PITCH, COMPANY_ZONES as Z, type DepartmentId } from "../../../lib/office-world"
import type { Activity, FigureId, Shelf } from "../figures"
import { Vector3 } from "three"
import { CAMPUS_DISTANCE, fitBoxes, type Footprint, type FitArea } from "../fit"
import type { Walker } from "../shared/people"
import { C, box, furniture, glow, round, type Part, type Furniture, type Vec3 } from "../office/furniture"

/** All dimensions are in metres. Footprints include roof plant, canopies and the dock apron. */
const P = {
  white: "#FAF7F2",
  limestone: "#F3EDE2",
  stone: "#EAE1D2",
  slab: "#CBBFAD",
  roof: "#9FA5A2",
  steel: "#7B8C94",
  frame: "#2B3A45",
  bronze: "#3A3632",
  walnut: "#8E5E3B",
  cedar: "#B47D4E",
  glass: "#5C8EA6",
  amber: "#D97706",
  amberGlow: "#FBBF24",
  blue: "#2563EB",
  cyan: "#38BDF8",
  green: "#15803D",
  emerald: "#34D399",
  road: "#454C54",
  sidewalk: "#DFD7C8",
  line: "#F9F4EA",
  grass: "#688C55",
  grassLight: "#779963",
  grassDark: "#64834E",
  soil: "#4F3F32",
  trunk: "#6E4F3A",
  carton: "#C9A47A",
  cartonLight: "#DCC29C",
  teal: "#2F7B82",
  tyre: "#1E2228",
}

const SLAB = 0.15
const HQ_TOP = 6 * COMPANY_PITCH
export const COMPANY_BAYS = [-32.9, -30.3, -27.7, -25.1]
export const COMPANY_BUILDINGS: Partial<Record<DepartmentId, Footprint>> = {
  assistant: { at: [0, 0, -11], size: [22, HQ_TOP + 1.6, 15] },
  factory: { at: [25, 0, -8], size: [21, 8.4, 16] },
  inventory: { at: [-25, 0, -4.75], size: [20, 7.2, 19.5] },
  accounting: { at: [-14, 0, 14], size: [18, 11.2, 13] },
  people: { at: [17, 0, 15], size: [18, 7.6, 13] },
}
export const COMPANY_FOOTPRINTS = Object.values(COMPANY_BUILDINGS)

// Wide views face the entrances. On narrow displays the long street runs up the screen, with Finance on the right.
export const COMPANY_VIEW = new Vector3(0.24, 0.67, 1).normalize()
export const PHONE_TURN = -1.32
const PHONE_VIEW = new Vector3().setFromSphericalCoords(1, 0.73, PHONE_TURN)
export function fitCompany(width: number, height: number, area: FitArea) {
  const direction = height > width ? PHONE_VIEW : COMPANY_VIEW
  return {
    ...fitBoxes(COMPANY_FOOTPRINTS, area.right - area.left, area.bottom - area.top, direction, 0.94),
    direction,
    offsetX: (width - area.left - area.right) / 2,
    offsetY: (height - area.top - area.bottom) / 2,
  }
}

export const COMPANY_SIGN = { x: 1, y: HQ_TOP - 1, z: -6.08, w: 10, h: 1.95 }
export const SIGNS = [
  { ...COMPANY_SIGN, text: "obserp" },
  { x: 25, y: 5.55, z: -2.23, w: 19.8, h: 1.96, text: "Data Factory / โรงงานข้อมูล" },
  { x: -29, y: 5.12, z: -1.74, w: 8, h: 1.55, text: "Operations" },
  { x: -19, y: 8.36, z: 18.36, w: 6.1, h: 1.5, text: "Finance" },
  { x: 21, y: 5.15, z: 19.36, w: 5, h: 1.5, text: "Team" },
]

export const FOUNTAIN_AT: Vec3 = [1, 0, 7]
export const LAMP_POOLS: [number, number][] = []

export const campus = furniture()
export const grounds = furniture()
export const contacts: [number, number, number, number][] = [
  [-25, -8, 19, 12], [25, -9, 20, 13], [1, 7, 7.6, 7.6],
]
export const entryPosts: Footprint[] = []
export const glazing: Part[] = []
export const foliage: Part[] = []
export const paving: Part[] = []

const stone = (x: number, y: number, z: number, w: number, h: number, d: number, color = P.stone) =>
  box(campus, [x, y, z], [w, h, d], color)
const glass = (x: number, y: number, z: number, w: number, h: number, d: number, color = "#568AA3") =>
  glazing.push({ at: [x, y, z], size: [w, h, d], color })

function roof(x: number, z: number, w: number, d: number, y: number, capColor = P.white) {
  stone(x, y - 0.12, z, w + 0.5, 0.24, d + 0.5, capColor)
  stone(x, y + 0.03, z, w, 0.06, d, P.roof)
  for (const side of [-1, 1]) {
    stone(x, y + 0.2, z + (side * d) / 2, w + 0.22, 0.4, 0.18, P.limestone)
    stone(x + (side * w) / 2, y + 0.2, z, 0.18, 0.4, d, P.limestone)
    // Crisp dark architectural coping trim along parapet top
    stone(x, y + 0.42, z + (side * d) / 2, w + 0.28, 0.05, 0.22, P.frame)
    stone(x + (side * w) / 2, y + 0.42, z, 0.22, 0.05, d + 0.04, P.frame)
  }
}

function airUnits(x: number, y: number, z: number, count: number) {
  for (let i = 0; i < count; i++) {
    const cx = x + i * 2.55
    stone(cx, y + 0.55, z, 2.3, 1, 1.45, "#B7C0C4")
    for (const dx of [-0.52, 0.52]) {
      round(campus, [cx + dx, y + 1.06, z], [0.8, 0.06, 0.8], P.frame)
      round(campus, [cx + dx, y + 1.1, z], [0.36, 0.04, 0.36], P.steel)
    }
    for (let j = 0; j < 4; j++) stone(cx, y + 0.25 + j * 0.18, z + 0.74, 1.98, 0.07, 0.05, P.steel)
  }
}

function solar(x: number, y: number, z: number, rows: number, cols = 7) {
  for (let i = 0; i < cols; i++) {
    for (let j = 0; j < rows; j++) {
      const cx = x + i * 1.22
      const cz = z + j * 1.96
      box(campus, [cx, y + 0.22, cz], [1.16, 0.08, 1.86], "#243E57", [0.12, 0, 0])
      stone(cx, y + 0.11, cz, 0.12, 0.2, 1.4, P.steel)
    }
  }
}

/** Architectural walnut-and-glass cantilevered entry canopy with warm recessed lighting & entry planters. */
function entrance(x: number, z: number) {
  // Elevated travertine entrance podium steps
  stone(x, 0.08, z + 1.15, 6.8, 0.14, 2.7, P.limestone)
  stone(x, 0.18, z + 0.95, 6.2, 0.12, 2.1, P.white)
  // Glazed double revolving/entry door frame with warm glowing interior lobby behind
  stone(x, 2.68, z + 0.06, 3.8, 0.18, 0.18, P.frame)
  stone(x, 1.42, z + 0.08, 0.055, 2.46, 0.1, P.frame)
  glass(x, 1.42, z + 0.03, 3.7, 2.4, 0.06)
  glow(campus, [x, 1.42, z - 3.04], [3.65, 2.32, 0.06], "#B9A286", "#FFE1A2")
  stone(x, 0.72, z - 2.79, 2.6, 0.96, 0.37, P.walnut)
  stone(x, 1.24, z - 2.76, 2.71, 0.08, 0.44, P.limestone)
  for (let i = -6; i <= 6; i++) stone(x + i * 0.19, 0.73, z - 2.57, 0.06, 0.93, 0.07, P.cedar)
  for (const s of [-1, 1]) {
    stone(x + s * 1.84, 1.42, z + 0.09, 0.12, 2.45, 0.16, P.frame)
    stone(x + s * 0.16, 1.43, z + 0.2, 0.06, 0.96, 0.08, P.amberGlow)
    for (const y of [1.04, 1.82]) stone(x + s * 0.16, y, z + 0.12, 0.06, 0.05, 0.16, P.bronze)
    stone(x + s * 0.95, 0.32, z + 0.09, 1.8, 0.16, 0.085, P.frame)
    stone(x + s * 0.95, 1.33, z + 0.09, 1.8, 0.06, 0.04, P.limestone)
    entryPosts.push({ at: [x + s * 2.75, 0, z + 1.95], size: [0.12, 2.82, 0.12] })
    stone(x + s * 2.75, 1.56, z + 1.95, 0.12, 2.82, 0.12, P.bronze)
    stone(x + s * 2.75, 2.88, z + 1.05, 0.14, 0.14, 2.35, P.bronze)
    // Entry stone pedestal planters with lush shrubs
    stone(x + s * 3.15, 0.44, z + 1.75, 0.72, 0.62, 0.72, P.white)
    foliage.push({ at: [x + s * 3.15, 0.95, z + 1.75], size: [0.82, 0.72, 0.82], color: "#4D7E36" })
    foliage.push({ at: [x + s * 3.15, 1.25, z + 1.75], size: [0.56, 0.48, 0.56], color: "#76A84C" })
  }
  LAMP_POOLS.push([x, z + 2.1])
  // Cantilevered walnut timber soffit + sky glass skylight canopy
  glass(x, 3.04, z + 1.05, 6.2, 0.1, 2.55)
  stone(x, 2.94, z + 0.95, 5.95, 0.08, 1.85, P.walnut)
  stone(x, 2.96, z + 2.32, 6.25, 0.16, 0.14, P.white)
  // Warm entry canopy light bar & downlight spots
  glow(campus, [x, 2.84, z + 0.32], [4.4, 0.06, 0.1], "#D7C6A5", "#FFE099")
  for (const dx of [-1.8, 0, 1.8]) glow(campus, [x + dx, 2.88, z + 1.45], [0.24, 0.04, 0.24], "#E5D7BE", "#FFE5A8")
}

/** Sims-style architectural office volume: warm limestone slabs, recessed sunlit interiors, timber accents & glowing evening bays. */
function office(
  x: number,
  z: number,
  w: number,
  d: number,
  base: number,
  floors: number,
  trim = P.white,
  warmPalette = ["#FFCF7A", "#FFE3A6", "#F8C268", "#4A6276"],
) {
  contacts.push([x, z, w, d])
  const front = z + d / 2
  const h = floors * COMPANY_PITCH
  const bays = Math.round(w / 1.45)
  for (let floor = 0; floor < floors; floor++) {
    const y = base + floor * COMPANY_PITCH
    // Dark structural floor slab + warm soffit reveal
    stone(x, y + SLAB / 2, z, w, SLAB, d, "#304652")
    // Keep three metres of usable floor behind the curtain wall for the live office.
    stone(x, y + 1.54, z - 1.49, w - 0.65, 3, d - 3.56, P.frame)
    stone(x, y + 0.15, front - 1.7, w - 0.45, 0.035, 2.9, P.cedar)
    // Projecting architectural limestone slab edge & slender timber/bronze brow
    stone(x, y + 3.02, z, w + 0.34, 0.28, d + 0.34, trim)
    stone(x, y + 2.86, front + 0.04, w + 0.18, 0.07, 0.18, P.walnut)
    stone(x, y + 0.44, front - 0.36, w, 0.52, 0.18, "#314F5F")
    stone(x, y + 2.28, front - 0.12, w, 0.09, 0.12, P.frame)

    for (let i = 0; i < bays; i++) {
      const cx = x + w * ((i + 0.5) / bays - 0.5)
      const dayTint = ["#2B4F62", "#1F3F4E", "#315969", "#214054"][(i + floor * 3) % 4]
      const occupied = (i * 3 + floor * 7) % 5 !== 0
      const nightGlow = occupied ? warmPalette[(i + floor * 2) % 3] : "#243748"
      // Interior backing wall + glowing warm office room plane (subtle by day, rich golden glow at night!)
      stone(cx, y + 1.5, front - 3.18, w / bays, 2.8, 0.08, dayTint)
      if (occupied) {
        if (floor > 0 || base > 0) {
          // Desks and privacy shades sit behind the glass at human scale.
          stone(cx, y + 0.94, front - 2.74, w / bays - 0.14, 0.08, 0.58, P.cedar)
          stone(cx - 0.08, y + 1.18, front - 2.86, 0.51, 0.32, 0.06, P.frame)
          stone(cx - 0.08, y + 1.02, front - 2.86, 0.075, 0.16, 0.08, P.steel)
          if ((i + floor) % 3 === 1) {
            const drop = 0.45 + ((i * 7 + floor) % 4) * 0.31
            stone(cx, y + 2.81 - drop / 2, front - 0.38, w / bays - 0.12, drop, 0.045, "#C1B8A5")
          }
        }
        // Warm ceiling light strip + cozy interior window wash visible through the glass
        glow(campus, [cx, y + 1.52, front - 3.08], [w / bays - 0.24, 2.42, 0.06], dayTint, nightGlow)
        glow(campus, [cx, y + 2.48, front - 0.72], [w / bays - 0.26, 0.14, 0.08], "#C7B596", "#FFE1A0")
        glow(campus, [cx, y + 2.04, front - 0.49], [w / bays - 0.19, 0.12, 0.03], P.slab, nightGlow)
      }
    }
  }
  glass(x, base + h / 2, front - 0.22, w - 0.2, h - 0.28, 0.04)
  // The rear arcade is visible from the pedestrian cross street.
  const rear = z - d / 2
  for (let floor = 0; floor < floors; floor++) {
    const y = base + floor * COMPANY_PITCH
    stone(x, y + 2.75, rear, w, 0.15, 0.42, P.cedar)
    stone(x, y + 0.32, rear, w, 0.44, 0.22, trim)
    glow(campus, [x, y + 1.6, rear + 0.14], [w - 0.4, 1.88, 0.055], "#345970", floor % 2 ? "#F3CB8F" : "#324859")
  }
  glass(x, base + h / 2, rear - 0.055, w - 0.1, h - 0.3, 0.04)
  for (let i = 0; i <= bays; i++) stone(x + w * (i / bays - 0.5), base + h / 2, rear, 0.16, h, 0.34, i % 3 ? P.bronze : trim)
  for (let i = 0; i <= bays; i++) {
    const pier = i % 4 === 0 || i === bays
    stone(
      x + w * (i / bays - 0.5),
      base + h / 2,
      front - 0.02,
      pier ? 0.34 : 0.1,
      h,
      pier ? 0.48 : 0.18,
      pier ? trim : P.frame,
    )
  }
  for (const s of [-1, 1]) {
    const side = x + (s * w) / 2
    glass(side - s * 0.15, base + h / 2, z, 0.04, h - 0.3, d)
    const count = Math.round(d / 1.45)
    // Side warm window bays visible at night when orbiting or on portrait phone
    for (let floor = 0; floor < floors; floor++) {
      const y = base + floor * COMPANY_PITCH
      // Panes sit in the reveal between the structural core and the outer glazing.
      for (let j = 0; j < count; j++) {
        const tint = (floor * 3 + j + s + 1) % 5
        glow(campus, [side - s * 0.24, y + 1.6, z - d / 2 + (j + 0.5) * d / count],
          [0.05, 1.86, d / count - 0.15], tint % 2 ? "#436278" : "#304F60",
          tint < 3 ? warmPalette[tint] : "#26384B")
      }
      stone(side, y + 2.32, z, 0.16, 0.08, d, P.frame)
    }
    for (let j = 0; j <= count; j++) stone(side, base + h / 2, z - d / 2 + j * d / count, 0.24, h, 0.16, j % 3 ? P.frame : trim)
  }
  roof(x, z, w, d, base + h, trim)
}

/** Lush Sims-style organic multi-layered tree with tapered bark trunk & clustered rounded foliage. */
function tree(x: number, z: number, s: number, bloom?: string, hero = false) {
  contacts.push([x, z, s, s])
  round(grounds, [x, 1.3 * s, z], [0.26 * s, 2.55 * s, 0.26 * s], P.trunk)
  if (hero) {
    round(grounds, [x - 0.24 * s, 2.25 * s, z + 0.12 * s], [0.12 * s, 0.9 * s, 0.12 * s], P.trunk, [0.25, 0, 0.42])
    round(grounds, [x + 0.26 * s, 2.32 * s, z - 0.14 * s], [0.11 * s, 0.85 * s, 0.11 * s], P.trunk, [-0.22, 0, -0.4])
  }

  const greens = bloom
    ? [bloom, "#5D8D38", bloom, "#75A446"]
    : ["#223F33", "#315B3E", "#517B43", "#77974E"]

  // 11 organic overlapping rounded canopy clusters per tree (lush Sims silhouette at low triangle cost)
  const clusters = hero ? 14 : 10
  for (let j = 0; j < clusters; j++) {
    const a = j * 2.39996 + x * 0.7 + z * 0.3
    const layer = j / (clusters - 1)
    const r = 1.24 * Math.sin(layer * Math.PI * 0.82 + 0.25) * s
    const b = (0.94 + 0.24 * Math.sin(a * 1.7) - layer * 0.22) * s
    foliage.push({
      at: [x + Math.cos(a) * r, (2.25 + layer * 2.05) * s, z + Math.sin(a) * r],
      size: [b * 2.2, b * 1.74, b * 2.12],
      rotate: [a * 0.3, j * 0.5, z * 0.2],
      color: greens[Math.min(3, Math.floor(layer * 3 + 0.4 * Math.cos(a) + 0.5))],
    })
  }
}

/** Architectural streetlamp with bronze post, frosted lantern head glowing warmly at night, and ground light pool. */
function streetLamp(x: number, z: number, facing: 1 | -1 = 1) {
  round(grounds, [x, 0.16, z], [0.26, 0.32, 0.26], P.bronze)
  round(grounds, [x, 2.15, z], [0.1, 4.1, 0.1], P.bronze)
  box(grounds, [x + facing * 0.32, 4.15, z], [0.72, 0.08, 0.1], P.bronze)
  box(grounds, [x + facing * 0.62, 4.02, z], [0.34, 0.12, 0.34], P.frame)
  glow(grounds, [x + facing * 0.62, 3.88, z], [0.26, 0.2, 0.26], "#ECE7DC", "#FFE199")
  LAMP_POOLS.push([x + facing * 0.62, z])
}

/** Low architectural pathway bollard light for crisp warm plaza edges at night. */
function bollard(x: number, z: number) {
  round(grounds, [x, 0.42, z], [0.15, 0.84, 0.15], P.bronze)
  glow(grounds, [x, 0.78, z], [0.13, 0.12, 0.13], "#E5DFD3", "#FFD882")
}

/** Outdoor Sims café table with sun umbrella & twin bistro chairs. */
function cafeSet(x: number, z: number, umbrellaColor: string) {
  round(grounds, [x, 0.42, z], [0.1, 0.84, 0.1], P.bronze)
  round(grounds, [x, 0.84, z], [1.15, 0.07, 1.15], P.white)
  // Umbrella pole + angled canopy
  round(grounds, [x, 1.55, z], [0.07, 2.4, 0.07], P.walnut)
  round(grounds, [x, 2.68, z], [2.25, 0.28, 2.25], umbrellaColor)
  round(grounds, [x, 2.86, z], [1.1, 0.18, 1.1], umbrellaColor)
  for (const s of [-1, 1]) {
    box(grounds, [x + s * 0.92, 0.46, z], [0.46, 0.08, 0.46], P.cedar)
    box(grounds, [x + s * 1.1, 0.78, z], [0.08, 0.62, 0.44], P.cedar)
    box(grounds, [x + s * 0.92, 0.23, z], [0.38, 0.44, 0.38], P.bronze)
  }
}

// ============================================================================
// 1. HQ & AI KNOWLEDGE TOWER (Stepped modern tower + sky garden terrace)
// ============================================================================
office(0, -12, 21, 12, 0, 2, P.white)
office(-1, -12, 16, 11, 2 * COMPANY_PITCH, 4, P.white)
// Fluted limestone core spine + signature glowing warm amber architectural light fin
for (let i = 0; i < 10; i++) {
  stone(-8.7 + i * 0.34, COMPANY_PITCH * 4, -6.28, 0.18, COMPANY_PITCH * 4, 0.68, i === 9 ? P.amber : P.limestone)
}
glow(campus, [-5.64, COMPANY_PITCH * 4, -5.92], [0.14, COMPANY_PITCH * 3.85, 0.08], P.amber, "#FBBF24")
// Rooftop sign fascia + subtle warm architectural crown wash
stone(1, HQ_TOP - 1, -6.32, 10.3, 2.06, 0.42, P.white)
glow(campus, [1, HQ_TOP - 2.06, -6.12], [10.1, 0.08, 0.1], P.amber, "#FFD782")
// 2nd-floor setback Sky-Garden Terrace on east side of HQ podium
stone(8.7, 2 * COMPANY_PITCH + 0.14, -12, 3.2, 0.16, 10.6, P.cedar)
glass(10.35, 2 * COMPANY_PITCH + 0.68, -12, 0.05, 0.95, 10.6, "#88B6C8")
glass(8.7, 2 * COMPANY_PITCH + 0.68, -6.6, 3.3, 0.95, 0.05, "#88B6C8")
for (const tz of [-15.2, -12, -8.8]) {
  stone(8.8, 2 * COMPANY_PITCH + 0.46, tz, 1.35, 0.52, 1.35, P.white)
  foliage.push({ at: [8.8, 2 * COMPANY_PITCH + 1.15, tz], size: [1.3, 1.1, 1.3], color: "#5C913B" })
  foliage.push({ at: [8.8, 2 * COMPANY_PITCH + 1.65, tz], size: [0.9, 0.85, 0.9], color: "#7DB14E" })
}
// HQ Rooftop garden & eco-mechanical crown
stone(-5.6, HQ_TOP + 0.74, -14.95, 5.2, 1.38, 3.6, P.limestone)
for (let i = 0; i < 8; i++) stone(-7.8 + i * 0.62, HQ_TOP + 0.74, -13.1, 0.12, 1.1, 0.12, P.walnut)
stone(3.8, HQ_TOP + 0.14, -9.2, 6.2, 0.14, 3.8, "#6E9B4B")
for (const gx of [1.6, 3.8, 6.0]) {
  foliage.push({ at: [gx, HQ_TOP + 0.72, -9.2], size: [1.35, 0.95, 1.35], color: "#588C39" })
}
airUnits(-1, HQ_TOP, -15.4, 3)
solar(-3, HQ_TOP, -12.5, 2, 6)
// Slender upturned roof blades on the HQ terrace echo the timber entrance canopies.
for (let i = -12; i <= 12; i++) {
  const x = i * 0.59 - 1
  const lift = 1.9 * Math.pow(i / 12, 4)
  const y = HQ_TOP + 0.68 + lift
  stone(x, HQ_TOP + (0.68 + lift) / 2, -7.12, 0.09, 0.68 + lift, 0.12, P.bronze)
  box(campus, [x, y, -7.58], [0.52, 0.17, 3.48], P.cedar, [0.22, 0, 0])
  glow(campus, [x, y + 0.37, -5.88], [0.53, 0.14, 0.08], "#AF7441", "#FFD795")
}
entrance(0, -6)

// ============================================================================
// 2. FINANCE & ACCOUNTING WING (Refined limestone + walnut brise-soleil louvers)
// ============================================================================
office(-14, 13, 17, 10, 0, 3, P.limestone)
// Vertical walnut & limestone architectural brise-soleil fins
for (let i = 0; i <= 12; i++) {
  stone(-22.5 + (i * 17) / 12, 4.8, 18.14, 0.18, 9.6, 0.44, i % 2 === 0 ? P.white : P.walnut)
}
// Recessed balcony planter strips along upper floors
for (const fy of [COMPANY_PITCH + 0.48, COMPANY_PITCH * 2 + 0.48]) {
  for (const bx of [-18.2, -9.8]) {
    stone(bx, fy, 18.28, 3.2, 0.34, 0.42, P.white)
    foliage.push({ at: [bx, fy + 0.35, 18.28], size: [2.8, 0.48, 0.45], color: "#5E923C" })
  }
}
airUnits(-13, 9.6, 10, 3)
stone(-18, 10.25, 11.5, 5.4, 1.2, 4, P.limestone)
for (let i = 0; i < 13; i++) stone(-20.4 + i * 0.4, 10.93, 11.5, 0.15, 0.2, 4, P.walnut)
entrance(-12, 18)

// ============================================================================
// 3. TEAM & PEOPLE PAVILION (Warm timber courtyard wing + rooftop garden pergola)
// ============================================================================
office(17, 14, 17, 10, 0, 2, "#B37E54")
// Lush rooftop terrace garden lawn + warm timber decking
stone(20.4, 6.56, 14, 9.4, 0.22, 9, "#6E9D4D")
stone(12.2, 6.56, 14, 6.8, 0.22, 8.8, P.cedar)
// Glass rooftop balustrade
glass(17, 7.05, 18.95, 16.6, 0.9, 0.05, "#8AB6C9")
// Architectural cedar rooftop pergola with warm evening string-light strips
for (const px of [9.3, 12.4, 15.5]) {
  for (const pz of [10.4, 17.6]) stone(px, 7.65, pz, 0.22, 2.1, 0.22, P.walnut)
}
for (let i = 0; i < 16; i++) stone(9.3 + i * 0.42, 8.65, 14, 0.16, 0.22, 8.2, P.cedar)
glow(campus, [12.4, 8.5, 14], [5.8, 0.08, 0.12], "#D8C2A2", "#FFE099")
glow(campus, [12.4, 8.5, 11.8], [5.8, 0.08, 0.12], "#D8C2A2", "#FFE099")
// Rooftop lush shrubs & ornamental trees
for (const [rx, rz] of [[18.5, 11.8], [22.6, 11.8], [22.6, 16.2], [18.5, 16.2]]) {
  stone(rx, 6.9, rz, 1.4, 0.52, 1.4, P.white)
  foliage.push({ at: [rx, 7.6, rz], size: [1.5, 1.25, 1.5], color: "#588E38" })
  foliage.push({ at: [rx, 8.2, rz], size: [1.0, 0.9, 1.0], color: "#7CB24F" })
}
entrance(13, 19)

// ============================================================================
// 4. STANDALONE DATA FACTORY GLASS PAVILION (Iconic architectural glass & AI racks)
// ============================================================================
const RACKS = Array.from({ length: 8 }, (_, k): Vec3 => [23.7 + k * 1.41, SLAB, -3.52])
// Sleek dark-slate raised plinth + crisp architectural portal frame
stone(25, 0.14, -9, 20.4, 0.28, 13.4, "#5E6D76")
stone(25, 3.4, -10.3, 19.5, 6.4, 9.8, "#162938")
// Warm walnut acoustic slatted ceiling visible inside the glass pavilion
for (let i = 0; i < 12; i++) stone(16 + i * 1.62, 4.42, -5.8, 0.22, 0.14, 6.2, P.walnut)
// Monument fascia crown behind Data Factory sign
stone(25, 5.57, -9, 20.1, 2.18, 13.5, "#142330")
// Full-height transparent reflective glass curtain walls on front & both sides
glass(25, 2.39, -2.66, 19.9, 4.24, 0.05, "#4E89A8")
for (const side of [15, 35]) {
  glass(side, 2.4, -9, 0.04, 4.2, 13, "#4E89A8")
  for (let j = 0; j < 10; j++) stone(side, 2.4, -15.35 + j * 1.4, 0.2, 4.3, 0.18, P.frame)
}
for (let j = 0; j <= 14; j++) {
  const major = j % 7 === 0
  stone(15 + (j * 20) / 14, 2.4, -2.53, major ? 0.26 : 0.11, 4.32, major ? 0.3 : 0.17, major ? P.frame : P.steel)
}
// Glowing overhead AI data pipeline light conduits inside the glass hall
glow(campus, [25, 4.18, -3.5], [18.4, 0.1, 0.12], P.cyan, "#38BDF8")
glow(campus, [25, 4.18, -4.4], [18.4, 0.08, 0.1], P.emerald, "#34D399")
// 8 high-detail glowing AI server racks
for (const [x, , z] of RACKS) {
  stone(x, 2.29, z, 1.2, 4.05, 0.98, "#112230")
  stone(x, 4.35, z, 1.24, 0.08, 1.02, P.steel)
  for (let i = 0; i < 13; i++) {
    stone(x, 0.53 + i * 0.29, z + 0.5, 1.08, 0.22, 0.045, "#263E4E")
    glow(campus, [x - 0.36, 0.53 + i * 0.29, z + 0.54], [0.16, 0.07, 0.04], i % 3 ? "#38BDF8" : "#34D399", i % 3 ? "#67E8F9" : "#6EE7B7")
    if (i % 4 === 0) glow(campus, [x + 0.32, 0.53 + i * 0.29, z + 0.54], [0.22, 0.06, 0.04], P.amber, "#FBBF24")
  }
}
// Three ingestion stations: OCR page, Vision camera lens, Voice audio waveform
for (const [i, color] of [P.blue, P.green, P.amber].entries()) {
  const x = 16.4 + i * 2.68
  stone(x, 1.1, -3.85, 2.2, 1.7, 1.2, P.steel)
  stone(x, 2.83, -3.85, 2.3, 1.65, 0.42, P.frame)
  glow(campus, [x, 2.83, -3.62], [2.04, 1.32, 0.04], color, color)
  if (i === 0) {
    for (let j = 0; j < 4; j++) stone(x, 2.55 + j * 0.17, -3.56, 0.86, 0.07, 0.05, P.white)
  } else if (i === 1) {
    round(campus, [x, 2.8, -3.52], [0.84, 0.14, 0.84], P.white, [Math.PI / 2, 0, 0])
    round(campus, [x, 2.8, -3.43], [0.54, 0.16, 0.54], P.frame, [Math.PI / 2, 0, 0])
  } else {
    for (let j = -3; j <= 3; j++) stone(x + j * 0.18, 2.8, -3.56, 0.09, 0.95 - Math.abs(j) * 0.21, 0.05, P.white)
  }
}
// Crisp signature warm amber + cyan architectural fascia bands
stone(25, 4.5, -2.28, 20.1, 0.15, 0.22, P.amber)
glow(campus, [25, 4.48, -2.14], [19.9, 0.07, 0.06], P.amber, "#FBBF24")
roof(25, -9, 20, 13, 7, P.limestone)
// Angled architectural skylight roof ridge over the Data Factory hall
for (let i = 0; i < 3; i++) {
  const sx = 18.2 + i * 2.5
  box(campus, [sx, 7.52, -8.6], [2.1, 0.65, 7.8], P.frame)
  box(campus, [sx, 7.88, -8.6], [2.18, 0.1, 7.9], "#6EA6C0", [0, 0, 0.14])
  glow(campus, [sx, 7.55, -4.65], [1.65, 0.36, 0.06], "#4B758A", "#7DD3FC")
}
solar(25.7, 7, -13.65, 6)
airUnits(16.8, 7, -14, 3)
entrance(19.3, -2.5)

// ============================================================================
// 5. OPERATIONS & LOGISTICS WING (Sawtooth clerestory warehouse + glass storefront)
// ============================================================================
stone(-25, 0.1, -8, 19, 0.2, 12, P.slab)
stone(-25, 3, -13.85, 19, 6, 0.3, P.limestone)
for (const x of [-23.5, -15.6]) stone(x, 3, -8, 0.22, 6, 12, P.limestone)
glass(-34.42, 2.9, -8, 0.04, 5.6, 12)
for (let i = 0; i <= 6; i++) stone(-34.48, 3, -14 + 2 * i, 0.18, 6, 0.18, P.frame)
for (let i = 0; i <= 4; i++) stone(-34.2 + i * 2.6, 2, -2.4, 0.38, 4, 0.44, P.frame)
// Modern glass storefront (Shop / หน้าร้าน) with warm wood canopy & glowing interior retail wall
glass(-19.5, 2.1, -2.2, 7.8, 4, 0.06)
glow(campus, [-19.5, 2.4, -7.2], [7.2, 2.2, 0.08], "#3D5868", "#FFE4A8")
for (let i = 0; i < 6; i++) stone(-23.3 + i * 1.52, 2, -2.1, 0.13, 4, 0.14, P.frame)
stone(-25, 5, -2.28, 19, 1.75, 0.96, P.limestone)
// Continuous cantilevered dark-steel + walnut soffit canopy across dock & shop
stone(-25, 3.94, -1.12, 19.3, 0.24, 2.45, P.frame)
stone(-19.5, 3.8, -1.12, 8.2, 0.08, 2.15, P.walnut)
glow(campus, [-19.5, 3.74, -0.5], [6.6, 0.06, 0.12], "#DFCBB0", "#FFE199")
// Realistic delivery bays with roll-up doors, amber safety bollards & dock lights
for (const x of COMPANY_BAYS) {
  stone(x, 3.34, -2.19, 2.17, 0.94, 0.15, "#A8ABA8")
  for (let j = 0; j < 4; j++) stone(x, 2.94 + j * 0.22, -2.1, 2.1, 0.05, 0.04, P.steel)
  for (const s of [-1, 1]) stone(x + s * 1.12, 0.66, -1.94, 0.13, 1.32, 0.18, P.amber)
  glow(campus, [x, 3.76, -1.75], [0.42, 0.08, 0.14], "#DCD5C8", "#FFE29A")
}
// Retail shop oak display shelves & wares
for (let i = 0; i < 5; i++) {
  stone(-22.3 + 1.37 * i, 1.03, -6, 1.25, 1.76, 0.54, C.oak)
  for (let k = 0; k < 3; k++) {
    stone(-22.3 + 1.37 * i, 0.65 + k * 0.5, -5.68, 1.16, 0.39, 0.18, [C.cream, C.sage, C.blue][k])
  }
  stone(-15.46, 4.92, -12.68 + 2.34 * i, 0.16, 1.22, 2.12, P.glass)
}
roof(-25, -8, 19, 12, 6, P.limestone)
// Architectural sawtooth clerestory skylights with glowing north-light strips at night
for (let i = 0; i < 4; i++) {
  const x = -31.4 + i * 4.25
  stone(x, 6.32, -8, 3.1, 0.54, 10.4, P.steel)
  box(campus, [x, 6.69, -8], [2.88, 0.12, 10.1], "#7AA4B4", [0, 0, 0.12])
  glow(campus, [x + 1.48, 6.42, -8], [0.06, 0.34, 9.6], "#5A8496", "#FFD88E")
  for (let j = 0; j < 7; j++) box(campus, [x, 6.77, -12.5 + j * 1.5], [2.9, 0.05, 0.06], P.steel, [0, 0, 0.12])
}
const BAYS = Array.from({ length: 12 }, (_, k): Vec3 => [-33.3 + (k % 6) * 1.72, SLAB, k < 6 ? -4.6 : -10.6])
for (const [x, y, z] of BAYS) {
  for (const dx of [-0.74, 0.74]) stone(x + dx, y + 1.7, z, 0.08, 3.4, 0.9, P.frame)
  for (const level of [0.2, 1.3, 2.4]) stone(x, y + level, z, 1.5, 0.07, 0.9, P.amber)
}

// ============================================================================
// LUSH SIMS-STYLE LANDSCAPING, TRAVERTINE PLAZA, FOUNTAIN & STREETLAMPS
// ============================================================================
// Only the top of a paving slab is visible. Draw two triangles instead of twelve, at the same height.
const flat: Vec3 = [-Math.PI / 2, 0, 0]
const pave = (x: number, z: number, w: number, d: number, color: string, y = 0.04) =>
  paving.push({ at: [x, y + 0.02, z], size: [w, d, 1], color, rotate: flat })

// The viewer can orbit and pan in any direction. Extend the grass and avenues right through the frame.
const extent = CAMPUS_DISTANCE
pave(0, 0, extent * 2, extent * 2, P.grass, -0.09)
pave(0, 1, 108, 76, P.grass, -0.065)
// Subtle landscaped mowed lawn bands in outer parklands for natural Sims grass texture
for (let i = -48; i <= 48; i += 6) {
  pave(i, -34, 3, 8, P.grassLight, -0.05)
  pave(i, 35, 3, 12, P.grassLight, -0.05)
}
for (let j = -32; j <= 32; j += 6) {
  pave(-50, j, 8, 3, P.grassDark, -0.05)
  pave(50, j, 8, 3, P.grassDark, -0.05)
}

// Warm travertine Cream Ledger campus courtyard plaza + crisp elevated perimeter stone curb
pave(0, 0, 81.2, 49.2, P.white, -0.015)
pave(0, 0, 80, 48, "#E7DFD1", 0.005)
// Subtle coursed limestone paving grid
for (let x = -38; x <= 38; x += 4) pave(x, 0, 0.04, 48, P.slab, 0.032)
for (let z = -22; z <= 22; z += 4) pave(0, z, 80, 0.04, P.slab, 0.034)
// Grand central travertine promenade walkway connecting HQ -> Fountain -> South Avenue
pave(1, 7, 13.5, 34, "#EFE8DC", 0.045)
pave(1, 7, 11.4, 34, "#E8E1D4", 0.052)
for (let j = -2; j <= 17; j++) pave(1, j * 1.4, 11.4, 0.019, "#BFB8AE", 0.055)
for (const s of [-1, 1]) {
  pave(1 + 2.2 * s, 10, 0.022, 28, "#BFB8AE", 0.055)
  pave(1 + 3.3 * s, 10, 0.23, 28, P.slab, 0.058)
  pave(1 + 3.5 * s, 10, 0.05, 28, P.walnut, 0.059)
}
// East-west courtyard promenade connecting Operations -> Fountain -> Data Factory
pave(0, 7, 68, 5.2, "#EFE8DC", 0.043)

const avenues = [-205, -151, -115, -79, -43, 0, 43, 79, 115, 151, 205]
const streets = [-133, -97, -61, 61, 97, 133, 169, 223]

// Realistic charcoal asphalt perimeter streets with sidewalks, lane markings & zebra crosswalks
for (const s of [-1, 1]) {
  // Sidewalk verges
  pave(0, s * 31.4, extent * 2, 2.4, P.sidewalk, 0.025)
  pave(s * 47.2, 0, 2.2, 47.6, P.sidewalk, 0.025)
  // Asphalt avenue
  pave(0, s * 27, extent * 2, 6.4, P.road, 0.02)
  pave(s * 43, 0, 6.4, 47.6, P.road, 0.018)
  for (let x = -99; x <= 99; x += 4.5) {
    if (avenues.every(cross => !cross || Math.abs(x - cross) > 4)) pave(x, s * 27, 1.9, 0.12, P.line, 0.055)
    if (Math.abs(x) < 22) pave(s * 43, x, 0.12, 1.9, P.line, 0.055)
  }
  for (const edge of [-1, 1]) {
    pave(s * 43 + edge * 2.94, 0, 0.09, 47.6, P.line, 0.055)
    pave(0, s * 27 + edge * 2.94, 79.6, 0.09, P.line, 0.055)
  }
  for (let j = 0; j < 8; j++) pave(s * 5 + j * 0.56, s * 27, 0.3, 5.8, P.line, 0.062)
  // Lush boulevard lawns beyond roads
  pave(0, s * 37.5, extent * 2, 10.5, P.grassLight, -0.02)
  pave(s * 80, 0, 64, 64, P.grass, -0.025)
}

// Delivery apron & customer parking bays
pave(-29, 1.68, 11.4, 6.98, P.road, 0.06)
for (const x of COMPANY_BAYS) pave(x - 1.3, 1.68, 0.09, 6.9, P.line, 0.09)
// Six bays either side of a through aisle from the west road. The dock has its own gate.
const SPACES = Array.from({ length: 12 }, (_, i): Vec3 => [-37.65 + (i % 6) * 2.54, 0, i < 6 ? 8.05 : 19.45])
pave(-31.35, 13.75, 15.5, 16.4, P.road, 0.06)
for (const [x, , z] of SPACES) {
  pave(x - 1.25, z, 0.08, 4.7, P.line, 0.095)
  pave(x, z - 2.18, 1.32, 0.24, P.slab, 0.12)
}
for (const [z, length] of [[1.98, 6], [13.75, 1.6]]) {
  pave(-40 + length / 2, z, length, 5.8, P.road, 0.072)
  pave(-39.2, z + 1.43, 0.24, 2.66, P.line, 0.102)
  for (const side of [-1, 1]) {
    pave(-40.2, z + side * 2.98, 0.72, 0.18, P.slab, 0.136)
    bollard(-39.3, z + side * 3.02)
  }
}
for (const s of [-1, 1]) {
  for (let z = -19; z <= 21; z += 10) streetLamp(s * 47.5, z, s < 0 ? 1 : -1)
  pave(0, s * 30.32, 79.6, 0.21, P.slab, 0.1)
  pave(s * 46.32, 0, 0.21, 47.6, P.slab, 0.1)
  for (let i = -9; i <= 9; i++) {
    const x = i * 4.42
    pave(x, s * 31.45, 0.04, 2.1, P.slab, 0.051)
    if (i % 3 === 0) streetLamp(x, s * 30.74)
  }
  for (let i = 0; i < 7; i++) {
    pave(s * 43, -22 + i * 0.56, 5.8, 0.29, P.line, 0.066)
    pave(s * 43, 18 + i * 0.56, 5.8, 0.29, P.line, 0.066)
  }
}

// Lush trimmed flower planters with boxwood hedges & colorful blossoms
const BLOSSOMS = ["#F2B441", "#E77C6C", "#B091D8", "#FFF4D9", "#EB9654"]
function planter(x: number, z: number, w: number, d: number, withTrees = true) {
  contacts.push([x, z, w, d])
  box(grounds, [x, 0.2, z], [w, 0.32, d], P.white)
  box(grounds, [x, 0.36, z], [w + 0.1, 0.06, d + 0.1], P.limestone)
  box(grounds, [x, 0.34, z], [w - 0.38, 0.09, d - 0.38], P.soil)
  box(grounds, [x, 0.39, z], [w - 0.5, 0.05, d - 0.5], "#64834E")
  const long = Math.max(w, d)
  if (withTrees) {
    const n = Math.max(1, Math.floor(long / 5.2))
    for (let i = 0; i < n; i++) {
      const f = (i + 0.5) / n - 0.5
      const tx = x + (w > d ? w * f * 0.8 : 0)
      const tz = z + (d > w ? d * f * 0.8 : 0)
      const isBloom = Math.abs(Math.round(tx + tz)) % 7 === 0
      tree(tx, tz, 0.78 + 0.22 * Math.cos(x + z + i), isBloom ? "#E8B84B" : undefined, true)
    }
  }
  // Trimmed hedges + colorful floral clusters
  for (let j = 1; j < long - 0.5; j += 1.35) {
    const fx = x - w / 2 + (w > d ? j : w * 0.5)
    const fz = z - d / 2 + (d > w ? j : d * 0.5)
    foliage.push({
      at: [fx, 0.64, fz],
      size: [0.95, 0.62, 0.95],
      color: Math.floor(j) % 2 ? "#4C7D35" : "#629440",
    })
    if (Math.floor(j * 2) % 3 === 0) {
      foliage.push({
        at: [fx + (w > d ? 0 : 0.28), 0.9, fz + (d > w ? 0 : 0.28)],
        size: [0.42, 0.28, 0.42],
        color: BLOSSOMS[Math.floor(Math.abs(fx + fz + j)) % BLOSSOMS.length],
      })
    }
  }
}

// Perimeter lush woodland belt (framing the campus against the 3D rolling hills & sky)
for (const s of [-1, 1]) {
  for (let j = -12; j <= 12; j++) {
    if (s > 0 && (Math.abs(j) === 10 || j === 2)) continue // Streets and the crossing into the park.
    const bloom = j % 9 === 0 ? "#E8B84B" : j % 11 === 0 ? "#DF7A88" : undefined
    tree(j * 4.3, s * (35.5 + Math.sin(j * 1.4) * 1.6), 1.18 + 0.34 * Math.sin(j * 5), bloom)
  }
  for (let j = -6; j <= 6; j++) {
    tree(s * 51.5, j * 5.0 + Math.cos(j) * 0.8, 1.28 + 0.28 * Math.sin(j))
    tree(s * 56.5, j * 5.4 + 1.2, 1.2 + 0.35 * Math.sin(j * 3))
  }
  planter(s * 37.6, s < 0 ? -10.5 : -6, 3.2, s < 0 ? 17 : 26)
  planter(s * 22, -20.6, 31, 3)
  planter(s * 12.7, -9, 2.7, 12)
  planter(s * 7.2, -2.8, 5.2, 2.2, false)
  planter(s * 18, 22.6, 15, 2.1)
  planter(s * 6.0, 15.9, 2.5, 9)

  // Warm walnut & dark-bronze architectural park benches along the fountain promenade
  for (const z of [3.6, 7.0, 10.6]) {
    const x = 1 + s * 5.6
    box(grounds, [x, 0.52, z], [0.68, 0.11, 2.25], P.cedar)
    box(grounds, [x + s * 0.28, 0.84, z], [0.1, 0.52, 2.25], P.walnut)
    for (const dz of [-0.82, 0.82]) box(grounds, [x, 0.26, z + dz], [0.54, 0.48, 0.12], P.bronze)
  }
}

planter(-14, 5, 11.5, 2.4)
planter(23, 5, 19.5, 2.4)
planter(31.5, 15, 4.8, 12)

// Outdoor sunlit Sims café terrace seating beside Team Pavilion & HQ forecourt
cafeSet(8.6, 1.6, "#FAF7F2")
cafeSet(11.8, 1.6, "#D97706")
cafeSet(15.2, 1.6, "#FAF7F2")
cafeSet(27.5, 19.6, "#FAF7F2")
cafeSet(30.8, 19.6, "#3B7C82")

// ============================================================================
// CENTRAL TIERED REFLECTING WATER FOUNTAIN PLAZA (at [1, 0, 7])
// ============================================================================
const [fx, , fz] = FOUNTAIN_AT
// Stepped travertine circular terrace platform
round(grounds, [fx, 0.12, fz], [10.4, 0.16, 10.4], P.limestone)
// Outer sculpted limestone coping wall + recessed aqua basin floor
round(grounds, [fx, 0.34, fz], [8.6, 0.44, 8.6], P.white)
round(grounds, [fx, 0.38, fz], [7.8, 0.22, 7.8], "#2D7D8A")
// Tiered central limestone fountain column & upper overflowing bowl
round(grounds, [fx, 0.72, fz], [2.4, 0.62, 2.4], P.limestone)
round(grounds, [fx, 1.32, fz], [1.1, 0.85, 1.1], P.white)
round(grounds, [fx, 1.72, fz], [2.6, 0.24, 2.6], P.white)
round(grounds, [fx, 1.84, fz], [2.2, 0.08, 2.2], "#4FAAC0")
round(grounds, [fx, 2.15, fz], [0.46, 0.65, 0.46], P.limestone)
// Two staggered whorls of beaten bronze catch the six jets above the reflecting basin.
for (let i = 0; i < 12; i++) {
  const a = (i + 0.5) * Math.PI / 6
  const r = i % 2 ? 1.28 : 1.77
  round(grounds, [fx + Math.sin(a) * r, i % 2 ? 1.7 : 1.15, fz + Math.cos(a) * r],
    [1.07, 0.14, 2.65], i % 2 ? "#CA8738" : "#DEAF62", [-0.6 * Math.cos(a), a, 0.6 * Math.sin(a)])
}
// Warm submerged fountain uplights glowing softly at dusk/night
for (let i = 0; i < 6; i++) {
  const a = (i / 6) * Math.PI * 2
  glow(grounds, [fx + Math.cos(a) * 2.1, 0.56, fz + Math.sin(a) * 2.1], [0.22, 0.08, 0.22], "#4FAAC0", "#7CE8F0")
}
glow(grounds, [fx, 2.48, fz], [0.34, 0.14, 0.34], "#8ED3DF", "#FFE39F")

// ============================================================================
// EVENING STREETLAMPS & PATHWAY BOLLARDS (warm golden Sims night atmosphere)
// ============================================================================
const LAMP_SPOTS: [number, number, 1 | -1][] = [
  [-5.2, 1.5, 1],
  [7.2, 1.5, -1],
  [-5.2, 12.8, 1],
  [7.2, 12.8, -1],
  [-18.5, 22.8, 1],
  [-5.5, 22.8, 1],
  [7.5, 22.8, -1],
  [21.5, 22.8, -1],
  [-16.0, 2.2, 1],
  [16.5, 2.2, -1],
  [29.5, 2.2, -1],
  [-36.5, 22.8, 1],
  [35.5, 22.8, -1],
  [35.5, -18.5, -1],
]
for (const [lx, lz, dir] of LAMP_SPOTS) streetLamp(lx, lz, dir)

const BOLLARD_SPOTS: [number, number][] = [
  [-3.2, -2.5], [3.2, -2.5],
  [-3.8, 3.8], [5.8, 3.8],
  [-3.8, 10.2], [5.8, 10.2],
  [-15.2, 20.6], [-8.8, 20.6],
  [9.8, 21.4], [16.2, 21.4],
  [16.2, 0.4], [22.4, 0.4],
]
for (const [bx, bz] of BOLLARD_SPOTS) bollard(bx, bz)

// Leave the branch plots north of the original avenue clear, and join the paths at intersections.
for (const x of avenues) {
  const start = x === 0 ? 61 : Math.abs(x) === 43 ? 27 : -extent
  const z = (start + extent) / 2
  pave(x, z, 9.4, extent - start, P.sidewalk, 0.008)
  pave(x, z, 6, extent - start, P.road, 0.035)
  if (start > 0) {
    pave(x, -(61 + extent) / 2, 9.4, extent - 61, P.sidewalk, 0.008)
    pave(x, -(61 + extent) / 2, 6, extent - 61, P.road, 0.035)
  }
  for (let k = -90; k < 155; k += 6) {
    if (k < start && k > -61) continue
    if (Math.abs(Math.abs(k) - 27) > 4 && streets.every(cross => Math.abs(k - cross) > 4)) pave(x, k, 0.12, 2.6, P.line, 0.065)
  }
}
for (const z of streets) {
  pave(0, z, extent * 2, 9.4, P.sidewalk, 0.01)
  pave(0, z, extent * 2, 6, P.road, 0.03)
  for (let x = -153; x <= 153; x += 6) {
    if (avenues.every(cross => Math.abs(x - cross) > 4)) pave(x, z, 2.6, 0.12, P.line, 0.065)
  }
}

// The zebra crossing leads to a waterside walk with timber footbridges.
for (const z of [39.5, 52.5]) pave(0, z, 78, 2.6, P.sidewalk)
pave(7, 35.6, 3, 8, P.sidewalk, 0.05)
pave(0, 46, 72, 8.6, P.stone)
pave(0, 46, 71, 7.6, "#29858B", 0.055)
for (let i = -16; i <= 16; i++) {
  pave(i * 2, 46 + 2.9 * Math.sin(i * 4.7), 1.1 + Math.cos(i), 0.12, "#71B9B9", 0.07)
  if (i % 4 === 0) {
    tree(i * 2, 55, 0.78 + 0.12 * Math.sin(i), i % 12 ? undefined : "#DF7A88")
    streetLamp(i * 2 + 1.9, 40.9)
  }
}
for (const x of [-25, 7, 29]) {
  pave(x, 46, 2.8, 10.6, P.cedar, 0.12)
  for (const side of [-1, 1]) {
    const post = x + side * 1.34
    box(grounds, [post, 1.1, 46], [0.12, 0.13, 10.5], P.walnut)
    for (const z of [41, 46, 51]) {
      box(grounds, [post, 0.6, z], [0.16, 1.1, 0.16], P.walnut)
      glow(grounds, [post, 1.21, z], [0.2, 0.16, 0.2], P.white, "#FFE199")
    }
  }
}

// Low-rise neighbours share the existing instance batches. Their windows and lamps follow campus time.
function neighbour(x: number, z: number, variant: number) {
  const wall = [P.stone, "#B8AD98", "#95A7A7", "#C99375"][variant % 4]
  const width = 8 + variant % 5
  const floors = 1 + variant % 3
  const height = floors * 3
  contacts.push([x, z, width, 8])
  box(grounds, [x, height / 2, z], [width, height, 8], wall)
  box(grounds, [x, height, z], [width + 0.6, 0.38, 8.6], P.limestone)
  box(grounds, [x - 1, height + 0.52, z - 1], [width * 0.48, 0.72, 3.2], P.roof)
  box(grounds, [x, 2.64, z + 4.53], [width, 0.24, 1.4], variant % 2 ? P.teal : P.walnut, [0.14, 0, 0])
  box(grounds, [x, 1.15, z + 4.08], [1.4, 2.3, 0.18], P.frame)
  pave(x, z + 5, width + 0.4, 2, P.stone, 0.08)
  if (variant % 3) box(grounds, [x + 1, height + 0.48, z + 1.92], [width * 0.61, 0.14, 2], "#344E65", [0.18, 0, 0])
  for (let i = 0; i < floors; i++) {
    for (const side of [-1, 1]) {
      const light = (variant + i + side) % 3 === 0 ? "#F1BE7A" : "#284057"
      glow(grounds, [x + side * width * 0.226, 1.52 + 3 * i, z + 4], [width * 0.4, 1.54, 0.1], P.glass, light)
      glow(grounds, [x + side * width / 2, 1.52 + 3 * i, z], [0.1, 1.54, 5.86], P.glass, light)
    }
  }
}

// A small grove on each corner. Use a single crown for the more distant trees.
function grove(x: number, z: number, seed: number, trees = 5) {
  for (let k = 0; k < trees; k++) {
    const a = k * 2.4 + seed
    const cx = x + Math.cos(a) * 3.6
    const cz = z + Math.sin(a) * 2.8
    const h = 3.6 + 0.94 * Math.sin(a * 3)
    box(grounds, [cx, 1.25, cz], [0.35, 2.5, 0.35], P.trunk)
    foliage.push({ at: [cx, h, cz], size: [4.5, h + 1.7, 4.4], rotate: [0, a, 0.2], color: ["#345B3D", "#60914F", "#7E9F55"][k % 3] })
    contacts.push([cx, cz, 1.4, 1.4])
  }
}
for (const side of [-1, 1]) {
  for (const [col, centre] of [21.5, 61, 97, 133].entries()) {
    const x = side * centre
    for (const [row, z] of [44, 79, 115, 151, -79, -115].entries()) {
      if (!col && !row) continue // The park spans the central pair of blocks.
      const variant = row * 7 + col * 5 + (side > 0 ? 4 : 1)
      const dir = variant % 2 ? 1 : -1
      pave(x, z, col ? 26.6 : 33.6, 24, variant % 3 ? P.grassLight : P.grassDark, -0.01)
      pave(x, z + 7, col ? 27 : 34, 2, P.sidewalk)
      neighbour(x + dir * 6.5, z + 1, variant)
      grove(x - dir * 7, z - 2, variant, row > 2 || col === 3 ? 3 : 5)
      if (row < 3 && col < 3) {
        streetLamp(x - dir * 11, z + 8.5, dir)
        tree(x + dir * 5, z - 8.5, 1.1, variant % 4 ? undefined : "#E8B84B")
      }
    }
    if (col < 2) continue
    for (const z of [-14, 11]) {
      neighbour(x - side * 6, z, col + z + 20)
      grove(x + side * 6, z, col + z)
      streetLamp(x, z + 8)
    }
  }
  for (const z of [-15, -1, 14]) grove(side * 72, z, z, 3)
  for (const x of [72, 96, 125]) grove(side * x, -43, x)
}

// Beyond the built-up blocks, orchards and long market gardens carry the scene into wide and tilted views.
const fields = ["#83A658", "#668848", "#9DA955", "#527D54"]
// Larger parcels beyond the last houses. Stay in the same paving batch at shallow camera angles.
const parcel = 108
const limit = Math.ceil(extent / parcel)
for (let col = -limit; col < limit; col++) {
  const lane = col * parcel
  if (Math.abs(col) >= 3) pave(lane, 0, 5, extent * 2, P.road, 0.035)
  if (col <= -2 || col >= 3) pave(0, lane, extent * 2, 5, P.road, 0.03)
  for (let row = -limit; row < limit; row++) {
    const x = (col + 0.5) * parcel
    const z = (row + 0.5) * parcel
    if (Math.abs(x) < 324 && z > -216 && z < 324) continue
    const shade = Math.abs(col * 7 + row * 3 + col * row) % fields.length
    pave(x, z, 105, 105, fields[shade], -0.07)
    pave(x, z + 25, 105, 49, shade % 2 ? P.grassLight : P.grassDark, -0.05)
  }
}
for (const side of [-1, 1]) {
  for (const x of [21.5, 61, 97, 133, 178, 232, 286]) {
    for (const z of [-160, -115, -79, -44, 0, 44, 79, 115, 151, 196, 250, 304]) {
      if (x < 151 && z > -133 && z < 169) continue
      const w = x > 151 ? 44 : x < 43 ? 33 : 26
      const d = z < -133 || z > 169 || !z ? 44 : 24
      const seed = Math.floor(x) + z + side + 200
      pave(x * side, z, w, d, fields[seed % 4], -0.008)
      pave((x + w * 0.25) * side, z, w * 0.44, d - 1, fields[(seed + 1) % 4], -0.002)
      const farm = (x - w * 0.23) * side
      box(grounds, [farm, 1.8, z - 3], [10, 3.6, 7], P.stone)
      box(grounds, [farm, 3.7, z - 3], [11, 0.48, 7.8], seed % 3 ? P.steel : P.cedar)
      glow(grounds, [farm, 1.8, z + 0.5], [7, 1.6, 0.12], P.glass, "#DEA257")
      for (const dx of [-3, 3]) {
        foliage.push({ at: [farm + dx, 1.8, z + 6 + Math.sin(seed + dx)], size: [7.2, 5.8, 6], color: dx < 0 ? "#416C40" : "#527D46" })
      }
    }
  }
}

// ============================================================================
// LIVE ACTIVITY PARTS (Trucks, Stock, Cars, Live Data Factory Runs)
// ============================================================================
const CAR_COLORS = ["#B9473A", "#8B97A5", "#34465A", "#D9A441", "#4A7C6F", "#C8734A"]

/** A detailed delivery truck backed up to its bay: box body, teal cab, windshield & warm night headlights. */
function truck(p: Furniture, x: number) {
  box(p, [x, 1.78, 0.6], [2.04, 2.52, 4.44], P.white)
  box(p, [x, 2.98, 0.6], [2.06, 0.14, 4.46], P.amber)
  box(p, [x, 1.25, 3.5], [2, 1.7, 1.44], P.teal)
  box(p, [x, 2.15, 3.5], [2.03, 0.15, 1.42], P.steel)
  box(p, [x, 1.64, 3.65], [2.025, 0.64, 0.92], P.frame)
  box(p, [x, 1.08, 4.22], [1.02, 0.3, 0.085], P.frame)
  box(p, [x, 0.75, 4.32], [0.45, 0.14, 0.025], P.white)
  for (const y of [1, 1.08, 1.16]) box(p, [x, y, 4.272], [0.84, 0.025, 0.018], P.steel)
  for (const s of [-1, 1]) {
    box(p, [x + s * 1.01, 1.7, 4.12], [0.24, 0.05, 0.05], P.frame)
    box(p, [x + s * 1.13, 1.62, 4.12], [0.105, 0.26, 0.12], P.frame)
    box(p, [x + s * 1.02, 1.15, 0.6], [0.04, 0.24, 4.4], P.amber)
    for (const z of [-0.9, 2.9]) round(p, [x + s * 1.06, 0.5, z], [0.4, 0.05, 0.4], P.steel, [0, 0, Math.PI / 2])
  }
  box(p, [x, 1.64, 4.24], [1.72, 0.62, 0.05], P.glass)
  for (const s of [-1, 1]) box(p, [x + s * 0.41, 1.43, 4.28], [0.6, 0.026, 0.026], P.frame, [0, 0, -0.14])
  box(p, [x, 0.72, 4.24], [1.86, 0.24, 0.12], P.frame)
  for (const s of [-1, 1]) {
    glow(p, [x + s * 0.72, 0.98, 4.25], [0.28, 0.18, 0.06], P.white, "#FFE8A8")
  }
  for (const z of [-0.9, 2.9]) {
    for (const dx of [-0.9, 0.9]) round(p, [x + dx, 0.5, z], [0.8, 0.3, 0.8], P.tyre, [0, 0, Math.PI / 2])
  }
}

/** One rack bay's stock: cartons when the line has stock on hand, and the stock page's flag as a tag on its front. */
function stock(p: Furniture, [x, y, z]: Vec3, shelf: Shelf) {
  if (shelf.onHand) {
    for (const [k, level] of [0.2, 1.3, 2.4].entries()) {
      box(p, [x, y + level + 0.4, z], [1.2 - k * 0.2, 0.7, 0.7], k % 2 ? P.cartonLight : P.carton)
    }
  }
  const tag = shelf.reorder || shelf.expired ? "#E0574F" : shelf.expiry ? C.gold : null
  if (tag) glow(p, [x, y + 3.1, z + 0.5], [0.5, 0.36, 0.05], tag, tag)
}

function sedan(p: Furniture, x: number, z: number, paint: string) {
  box(p, [x, 0.69, z], [1.78, 0.6, 3.88], paint)
  box(p, [x, 1.2, z - 0.18], [1.56, 0.46, 2.22], P.frame)
  box(p, [x, 1.1, z + 1.06], [1.55, 0.055, 0.85], P.glass, [0.75, 0, 0])
  box(p, [x, 1.11, z - 1.3], [1.5, 0.055, 0.8], P.glass, [-0.77, 0, 0])
  box(p, [x, 0.58, z + 1.95], [0.93, 0.21, 0.04], P.frame)
  box(p, [x, 0.59, z + 1.98], [0.4, 0.11, 0.02], P.white)
  box(p, [x, 0.94, z + 1.51], [1.75, 0.14, 0.94], paint, [0.085, 0, 0])
  box(p, [x, 0.16, z], [1.56, 0.16, 3.35], P.tyre)
  box(p, [x, 1.48, z - 0.22], [1.5, 0.12, 1.78], paint)
  for (const s of [-1, 1]) {
    box(p, [x + s * 0.79, 1.2, z - 0.18], [0.045, 0.46, 0.1], paint)
    box(p, [x + s * 0.94, 1.06, z + 0.78], [0.25, 0.115, 0.16], paint)
    box(p, [x + s * 0.9, 0.5, z], [0.04, 0.09, 2], P.frame)
    for (const dz of [-1.23, 1.23]) round(p, [x + s * 0.945, 0.42, z + dz], [0.34, 0.045, 0.34], P.steel, [0, 0, Math.PI / 2])
    glow(p, [x + s * 0.6, 0.78, z + 1.95], [0.42, 0.16, 0.06], P.white, "#FFE8A8")
    glow(p, [x + s * 0.6, 0.78, z - 1.95], [0.38, 0.14, 0.06], "#8A2B2B", "#FF5C5C")
    for (const dz of [-1.23, 1.23]) round(p, [x + s * 0.82, 0.42, z + dz], [0.63, 0.22, 0.63], P.tyre, [0, 0, Math.PI / 2])
  }
}

// Repeat the same two-car spacing off screen so the lane can loop without discontinuity.
export const boulevard = furniture()
for (let z = -144; z <= 72; z += 72) {
  sedan(boulevard, 0, z + 18, "#DADDDC")
  sedan(boulevard, 0, z - 13, "#496477")
}

/** Everything a figure draws that is not a person: a truck per order to receive, the warehouse's stock lines, a car
 * per two shop sales, and a lit rack per import run. */
export function companyParts(a: Activity): Furniture {
  const p = furniture()
  COMPANY_BAYS.slice(0, a.trucks).forEach((x) => truck(p, x))
  a.shelves.forEach((shelf, k) => stock(p, BAYS[k], shelf))
  SPACES.slice(0, a.cars).forEach(([x, , z], k) => {
    const paint = CAR_COLORS[k % CAR_COLORS.length]
    sedan(p, x, z, paint)
  })
  a.runs.forEach((run, k) => {
    const [x, y, z] = RACKS[k]
    glow(
      p,
      [x, y + 1.5, z + 0.58],
      [0.64, 0.54, 0.03],
      run.state === "reverted" ? "#E0574F" : run.state === "approved" ? C.gold : "#34D399",
      run.state === "reverted" ? "#F87171" : run.state === "approved" ? "#FCD34D" : "#6EE7B7",
    )
  })
  return p
}

// ---------- People ----------
/** A row of spots across a zone's open front (`inset` back from its edge), left first. */
const across = (zone: DepartmentId, n: number, gap: number, inset: number): Vec3[] => {
  const { at, size } = Z[zone]
  return Array.from({ length: n }, (_, k): Vec3 => [at[0] - ((n - 1) * gap) / 2 + k * gap, at[1] + SLAB, at[2] + size[2] / 2 - inset])
}
/** Where each department's own staff stand, in HR list order. */
const STAFF: Record<DepartmentId, Vec3[]> = {
  accounting: across("accounting", 7, 1.15, 0.8),
  crm: across("crm", 7, 1.15, 0.8),
  people: across("people", 7, 1.15, 0.8),
  documents: across("documents", 7, 1.15, 0.8),
  projects: across("projects", 7, 1.15, 0.8),
  assistant: across("assistant", 7, 1.15, 0.8),
  settings: across("settings", 7, 1.15, 0.8),
  factory: across("factory", 4, 1.6, 0.51).map(([x, y, z]): Vec3 => [x - 5.8, y + 0.13, z]),
  inventory: Array.from({ length: 6 }, (_, k): Vec3 => [-33.4 + k * 1.65, SLAB, -3.35]),
  purchasing: COMPANY_BAYS.map((x): Vec3 => [x + 1.1, SLAB, -1.28]),
  clinic: across("clinic", 3, 1.4, 1.8),
}
/** Counted people, one per row of a live list: where they stand and what they carry. */
const GROUPS: { id: FigureId; zone: DepartmentId; to: Vec3[]; load?: Walker["load"] }[] = [
  { id: "purchasing", zone: "purchasing", to: COMPANY_BAYS.map((x): Vec3 => [x - 1.16, SLAB, -0.6]), load: "box" },
  { id: "requisitions", zone: "purchasing", to: Array.from({ length: 4 }, (_, k): Vec3 => [-32.6 + k * 2.6, SLAB, 4.7]), load: "paper" },
  { id: "claims", zone: "accounting", to: across("accounting", 4, 1.6, 1.72), load: "paper" },
  { id: "crm", zone: "crm", to: across("crm", 5, 1.5, 1.72), load: "bubble" },
  { id: "assistant", zone: "assistant", to: across("assistant", 4, 1.6, 1.72), load: "tablet" },
  { id: "tasks", zone: "factory", to: across("factory", 3, 1.6, 2.04).map(([x, , z]): Vec3 => [x, 0.28, z]) },
  // A customer in the shop per sale on the list.
  { id: "clinic", zone: "clinic", to: [...across("clinic", 3, 2.1, 0.85), ...across("clinic", 3, 2.1, 3)] },
]
/** What the campus has room to draw of each figure; the zone's card names any rows beyond it. */
export const COMPANY_CAPACITY: Partial<Record<FigureId, number>> = { inventory: BAYS.length, factory: RACKS.length }
for (const group of GROUPS) COMPANY_CAPACITY[group.id] = group.to.length

/** Plain words in a department's name, Thai or English, in order: the shop before sales, receiving before the stores. */
const PLACES: [RegExp, DepartmentId][] = [
  [/shop|retail|showroom|cashier|\bpos\b|หน้าร้าน|โชว์รูม|แคชเชียร์/i, "clinic"],
  [/purchas|procure|receiv|จัดซื้อ|รับสินค้า/i, "purchasing"],
  [/warehouse|stock|store|logist|deliver|transport|driver|คลัง|พัสดุ|ขนส่ง|จัดส่ง/i, "inventory"],
  [/financ|account|การเงิน|บัญชี/i, "accounting"],
  [/sale|market|customer|ขาย|การตลาด|ลูกค้า/i, "crm"],
  [/\bhr\b|human|personnel|ทรัพยากรบุคคล|บุคคล/i, "people"],
  [/plan|project|แผน|โครงการ/i, "projects"],
  [/\bit\b|data|information|technolog|เทคโนโลยี|สารสนเทศ|ไอที|ข้อมูล/i, "assistant"],
  [/manag|execut|director|admin|บริหาร|ผู้จัดการ|ธุรการ/i, "settings"],
]
/** The zone a department on the HR list works in; one the words do not place works on the documents floor. */
export const companyPlaceOf = (department: string): DepartmentId => PLACES.find(([words]) => words.test(department))?.[1] ?? "documents"

/** When HR staff are unavailable, one of the two existing staff greets visitors on the porch. */
const PORCH: Partial<Record<DepartmentId, Vec3>> = {
  assistant: [-2, 0.24, -4.55], accounting: [-10.1, 0.24, 19.5], people: [11.2, 0.24, 20.45],
  clinic: [-21.8, 0.08, -0.68], factory: [21.1, 0.24, -1.1],
}

const SHIRTS = ["#5E7FA3", "#C98F5A", "#7C9A6E", "#B5656B", "#8C7BAE", "#D2B48C"]
const TROUSERS = ["#3B4252", "#4F5B6B", "#2F3A48", "#6B5D50"]
const SKIN = ["#E2BE9A", "#C99B72", "#EBCDB0"]

/** The people on the campus: everyone on the HR list with a department, in their department's zone, then one person per row of each counted list. */
export function companyWalkers(a: Activity): Walker[] {
  const people: Walker[] = []
  const used: Partial<Record<DepartmentId, number>> = {}
  const stand = (zone: DepartmentId, k: number, porch?: Vec3) => {
    const n = used[zone] ?? 0
    const to = porch ?? STAFF[zone][n]
    if (!to) return
    used[zone] = n + 1
    people.push({ group: "staff", zone, from: to, to, shirt: SHIRTS[k % SHIRTS.length], legs: TROUSERS[k % TROUSERS.length], skin: SKIN[k % SKIN.length], phase: 0 })
  }
  a.staff.forEach(({ department }, k) => stand(companyPlaceOf(department), k))
  if (!a.staff.length) a.staffed.forEach((zone, z) => {
    stand(zone, z * 2)
    stand(zone, z * 2 + 1, PORCH[zone])
  })
  GROUPS.forEach(({ id, zone, to, load }, g) => {
    to.slice(0, a.drawn[id] ?? 0).forEach((spot, k) => {
      // A porter carries from the truck in their bay; without one in, they wait at the door.
      const from: Vec3 = id === "purchasing" ? (k < a.trucks ? [spot[0], spot[1], -1.4] : spot) : [spot[0], spot[1], spot[2] - 0.6]
      people.push({ group: id, zone, from, to: spot, shirt: SHIRTS[(k + g) % SHIRTS.length], legs: TROUSERS[(k + g * 3) % TROUSERS.length], skin: SKIN[(k * 2 + g) % SKIN.length], load, phase: k * 2.3 + g * 0.9 })
    })
  })
  return people
}
