import { OFFICE_ZONES, type OfficeZoneId } from "../../../lib/office-world"
import type { Activity, FlowLook } from "../figures"
import { VIEW_DIRECTION } from "../fit"
import { C, type Vec3 } from "../office/furniture"
import type { Mover } from "./Movers"

/** Metres a second a record flies: a hop across the grounds takes several seconds. */
export const FLOW_SPEED = 3

/** How a record looks on its way, big enough to read on its own at the launch view: a box of goods, a sheet of paper
 * or an AI draft's screen turned to the viewer, a stack of money. */
const LOOK: Record<FlowLook, { size: Vec3; color: string }> = {
  goods: { size: [1.1, 0.85, 1.1], color: C.oak },
  paper: { size: [1.05, 0.8, 0.1], color: "#FFFFFF" },
  money: { size: [1, 0.36, 1], color: C.gold },
  ai: { size: [1.05, 0.8, 0.12], color: C.screen },
}

/** Where a record from "any department" leaves: the front of the documents floor, at this height above the ground. */
const HUB = "documents"
const HUB_HEIGHT = 4

/** Where a record leaves or reaches a department: the middle of its room's front, at hand height. A record from any
 * department leaves the front of HUB, lower down. */
function end(zone: OfficeZoneId): Vec3 {
  const { at, size } = OFFICE_ZONES[zone === "overview" ? HUB : zone]
  return zone === "overview" ? [at[0], HUB_HEIGHT, at[2] + size[2] / 2] : [at[0], at[1] + 1.2, at[2] + size[2] / 2]
}

/** The view's direction on the ground: arcs bow this way, in front of the walls between two departments. */
const TOWARD = (() => {
  const length = Math.hypot(VIEW_DIRECTION.x, VIEW_DIRECTION.z)
  return [VIEW_DIRECTION.x / length, 0, VIEW_DIRECTION.z / length] as const
})()

/** An arc of 13 points from one department to the other: lifted and bowed towards the viewer, more for longer hops. */
export function arc(from: OfficeZoneId, to: OfficeZoneId): Vec3[] {
  const a = end(from)
  const b = end(to)
  const span = Math.hypot(b[0] - a[0], b[1] - a[1], b[2] - a[2])
  const lift = 1.5 + span * 0.1
  const bow = 1.5 + span * 0.08
  return Array.from({ length: 13 }, (_, k): Vec3 => {
    const t = k / 12
    const hump = 4 * t * (1 - t)
    return [0, 1, 2].map((i) => a[i] + (b[i] - a[i]) * t + (i === 1 ? lift : TOWARD[i] * bow) * hump) as Vec3
  })
}

/** One flying record per flow, each on its hop's arc, one after another so records on the same hop never overlap: each
 * flies once into its room and goes out there, leaving the still trail (flowTrails); under reduced motion none flies. */
export const flowMovers = (a: Activity): Mover[] =>
  a.flows.map(({ from, to, look, key }, k) => ({ path: arc(from, to), offset: -k * 5.3, once: "out", key, ...LOOK[look] }))

/** Each hop the records take, once, drawn as a faint line so the route reads between records. */
export const flowTrails = (a: Activity): Vec3[][] =>
  [...new Map(a.flows.map((f) => [`${f.from}>${f.to}`, f])).values()].map((f) => arc(f.from, f.to))
