import { useCallback, useLayoutEffect, useRef, useState } from "react"
import { useFrame, useThree } from "@react-three/fiber"
import { Color, InstancedMesh, Object3D } from "three"
import type { Vec3 } from "../office/furniture"

/** An item on its way along a path, `offset` along it at the start; a path of one point is a spot it waits at. `once`
 * plays the way a single time (a negative offset is a wait before it shows), then rests at its end or goes out there;
 * `key` names the record it stands for (never drawn), so it plays when that record first comes. */
export type Mover = { path: Vec3[]; offset: number; color: string; size: Vec3; once?: "rest" | "out"; key?: string }
/** Metres a second along a path, and how far an item takes to grow in at its start and shrink out at its end. */
const SPEED = 0.5
const EASE = 0.3

/** Where an item `s` metres along its path is, looping, and its scale (it comes in and goes out small at the ends); `once`
 * hides it before its start, grows it in, and at its end leaves it full size (rest) or gone (out). */
export function along(path: Vec3[], s: number, once?: Mover["once"]): { at: Vec3; scale: number } {
  const legs = path.slice(1).map((to, k) => Math.hypot(to[0] - path[k][0], to[1] - path[k][1], to[2] - path[k][2]))
  const length = legs.reduce((sum, leg) => sum + leg, 0)
  if (!length) return { at: path[0], scale: 1 }
  if (once && s < 0) return { at: path[0], scale: 0 }
  let left = once ? Math.min(s, length) : ((s % length) + length) % length
  const scale = Math.min(1, left / EASE, once === "rest" ? 1 : (length - left) / EASE)
  for (let k = 0; k < legs.length; k++) {
    if (left <= legs[k] || k === legs.length - 1) {
      const u = Math.min(1, left / legs[k])
      return { at: path[k].map((v, i) => v + (path[k + 1][i] - v) * u) as Vec3, scale }
    }
    left -= legs[k]
  }
  return { at: path[0], scale }
}

/** Metres along its path an item is: a looping one by the scene's clock, a once one by the time since its record came
 * (`since`), so one arriving after the mount still plays from its start; under reduced motion a once item is at its end. */
export const travelled = (item: Mover, animate: boolean, clock: number, since: number, speed: number) =>
  item.once && !animate ? Infinity : item.offset + (animate ? (item.once ? clock - since : clock) * speed : 0)

/** The scene's clock, and when each record its items stand for first came (by `key`): a new record plays from its start
 * however alike it is drawn to the one it replaced, and one already shown keeps its place whatever else changes. A
 * record gone and back comes anew; items without a key share one time, from when the first of them came. */
export function moverClock() {
  let clock = 0
  let seen: Mover[] = []
  let came = new Map<string | undefined, number>()
  return {
    tick(delta: number) {
      clock += Math.min(delta, 0.1)
    },
    places(items: Mover[], animate: boolean, speed: number) {
      if (items !== seen) (seen = items), (came = new Map(items.map(({ key }) => [key, came.get(key) ?? clock])))
      return items.map((item) => along(item.path, travelled(item, animate, clock, came.get(item.key)!, speed), item.once))
    },
  }
}

/** Items moving along their paths at a walking pace (or `speed` metres a second), looping or once; under reduced motion
 * each stays where it starts, and a once item where it ends. `glow` lights them a little on their own (at night). */
export function Movers({ items, animate, speed = SPEED, glow = 0 }: { items: Mover[]; animate: boolean; speed?: number; glow?: number }) {
  const mesh = useRef<InstancedMesh>(null)
  const invalidate = useThree((state) => state.invalidate)
  const [clock] = useState(moverClock)
  const place = useCallback(() => {
    const object = new Object3D()
    clock.places(items, animate, speed).forEach(({ at, scale }, i) => {
      const [x, y, z] = items[i].size
      object.position.set(...at)
      object.scale.set(x * scale, y * scale, z * scale)
      object.updateMatrix()
      mesh.current?.setMatrixAt(i, object.matrix)
    })
    if (mesh.current) mesh.current.instanceMatrix.needsUpdate = true
  }, [clock, items, animate, speed])
  useLayoutEffect(() => {
    const color = new Color()
    items.forEach((item, i) => mesh.current?.setColorAt(i, color.set(item.color)))
    if (mesh.current?.instanceColor) mesh.current.instanceColor.needsUpdate = true
    place()
    invalidate()
  }, [items, place, invalidate])
  useFrame((_, delta) => {
    if (!animate || !items.length) return
    clock.tick(delta)
    place()
  })
  if (!items.length) return null
  return <instancedMesh key={items.length} ref={mesh} args={[undefined, undefined, items.length]} frustumCulled={false}>
    <boxGeometry />
    <meshStandardMaterial roughness={0.7} metalness={0.05} flatShading emissive="#FFFFFF" emissiveIntensity={glow} />
  </instancedMesh>
}
