import { box, furniture, glow, type Furniture, type Vec3 } from "../office/furniture"
import { H, VIEW_TURN } from "./palette"

/** A spot on the ground from the plot's centre (0, 0, -6): u runs along the screen, v towards the viewer. */
const along = (u: number, v: number): [number, number] => [u * Math.cos(VIEW_TURN) + v * Math.sin(VIEW_TURN), -6 - u * Math.sin(VIEW_TURN) + v * Math.cos(VIEW_TURN)]

/** The organisation's other branches (Branches.tsx), on the green hill at the back left of the launch view: four stand two
 * by two, the rows far enough apart that the front roofs leave the back bases in view, and the left pair inside an
 * 800-wide window. A fifth (back right) and a sixth (front left) only come with more branches.
 * shortcut: six plots; an organisation with more branches shows the first six in its picker's order, add plots then. */
// shortcut: a fifth building stands on the painted mountains and a sixth clips in a narrow window; move them when a real group shows more than four.
export const BRANCH_PLOTS: Vec3[] = [[-38, -50.25], [-31, -50.25], [-38, -41.5], [-31, -41.5], [-21.5, -58], [-39.5, -30]].map(([u, v]) => {
  const [x, z] = along(u, v)
  return [x, 0, z]
})
/** The branch buildings' size against the one they were drawn at, so four fit on the hill. */
export const BRANCH_SCALE = 0.8
/** One small two-floor building per branch in use, with a plain teal panel on the roof. Its windows stay dark at night,
 * since nothing here says whether that branch is at work. */
export function branchParts(count: number): Furniture {
  const p = furniture()
  for (const [x, , z] of BRANCH_PLOTS.slice(0, count)) {
    // A part's centre from the plot, and its size, at BRANCH_SCALE.
    const at = (dx: number, y: number, dz: number): Vec3 => [x + dx * BRANCH_SCALE, y * BRANCH_SCALE, z + dz * BRANCH_SCALE]
    const size = (w: number, h: number, d: number): Vec3 => [w * BRANCH_SCALE, h * BRANCH_SCALE, d * BRANCH_SCALE]
    box(p, at(0, 1.4, 0), size(5.4, 2.8, 4.2), H.white)
    box(p, at(0, 2.91, 0), size(5.6, 0.22, 4.4), H.teal)
    for (const y of [0.8, 2.1]) {
      glow(p, at(0, y, 2.12), size(4.4, 0.55, 0.04), H.glass, H.unlit)
      glow(p, at(2.72, y, 0), size(0.04, 0.55, 3.2), H.glass, H.unlit)
    }
    box(p, at(0, 3.82, 1.5), size(1.8, 1.6, 0.16), H.teal)
  }
  return p
}
