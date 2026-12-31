import type { DepartmentId } from "../../../lib/office-world"
import type { FigureId } from "../figures"
import type { Vec3 } from "../office/furniture"

/** What a counted person carries, so the record reads at a glance. */
export type Load = "box" | "paper" | "bubble" | "tablet"
/** Counted people walk between `from` and `to` (their work spot); HR staff without a carrying job stay at `to`, as
 * everyone does under reduced motion. */
export type Walker = { group: FigureId | "staff"; zone: DepartmentId; from: Vec3; to: Vec3; shirt: string; legs: string; skin: string; load?: Load; phase: number }

/** Where a counted person is on their way, 0 at `from` and 1 at work: mostly at work, then a short walk out and back. */
export function stride(seconds: number) {
  const t = ((seconds % 14) + 14) % 14
  const ease = (u: number) => u * u * (3 - 2 * u)
  return t < 8 ? 1 : t < 10 ? 1 - ease((t - 8) / 2) : t < 12 ? 0 : ease((t - 12) / 2)
}
