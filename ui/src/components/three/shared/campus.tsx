import { useCallback, useEffect, useLayoutEffect, useMemo, useRef } from "react"
import { useFrame, useThree, type ThreeEvent } from "@react-three/fiber"
import { BufferGeometry, Color, DataTexture, Float32BufferAttribute, InstancedMesh, LinearFilter, Object3D, RGBAFormat } from "three"
import type { DepartmentId } from "../../../lib/office-world"
import { C, type Vec3 } from "../office/furniture"
import type { Daylight } from "../daylight"
import type { FigureId } from "../figures"
import { H, VIEW_TURN } from "./palette"
import { stride, type Load, type Walker } from "./people"

/** A click on a person or item: the zone, and the list they were counted from (none for staff at rest). */
export type OnPick = (zone: DepartmentId, figure?: FigureId) => void

const GROUND_WIDTH = 150
const GROUND_DEPTH = 75.4

/** The ground under the Data Factory diagram: a soft oval that fades out at its rim. */
export function Ground({ color }: { color: string }) {
  const fade = useMemo(() => {
    const side = 128
    const data = new Uint8Array(side * side * 4)
    for (let y = 0; y < side; y++) for (let x = 0; x < side; x++) {
      const u = x / (side - 1) - 0.5
      const v = 0.5 - y / (side - 1)
      const edge = Math.hypot(u, v) * 2
      const offset = (y * side + x) * 4
      data[offset] = data[offset + 1] = data[offset + 2] = 255
      data[offset + 3] = Math.round(Math.min(1, Math.max(0, (1 - edge) / 0.14)) * 255)
    }
    const texture = new DataTexture(data, side, side, RGBAFormat)
    texture.magFilter = texture.minFilter = LinearFilter
    texture.needsUpdate = true
    return texture
  }, [])
  useEffect(() => () => fade.dispose(), [fade])
  // A broad plane aligned with the view: its far rim makes a level skyline just above the roof line.
  return <group position={[7.4 * Math.sin(VIEW_TURN), -0.02, -6 + 7.4 * Math.cos(VIEW_TURN)]} rotation={[0, VIEW_TURN, 0]}>
    <mesh rotation={[-Math.PI / 2, 0, 0]} receiveShadow>
      <planeGeometry args={[GROUND_WIDTH, GROUND_DEPTH]} />
      <meshStandardMaterial color={color} map={fade} transparent depthWrite={false} roughness={1} />
    </mesh>
  </group>
}
/** What a counted person carries, from their feet: a porter's box, a clerk's paper, an agent's chat bubble, a
 * reviewer's tablet. */
const LOADS: Record<Load, { at: Vec3; size: Vec3; color: string }> = {
  box: { at: [0, 1, 0.27], size: [0.32, 0.26, 0.28], color: C.oak },
  paper: { at: [0, 1, 0.2], size: [0.22, 0.3, 0.03], color: "#FFFFFF" },
  bubble: { at: [0, 2, 0], size: [0.4, 0.26, 0.08], color: "#FFFFFF" },
  tablet: { at: [0, 1.02, 0.2], size: [0.26, 0.2, 0.03], color: C.screen },
}
const HAIR = ["#261F22", "#47352F", "#312725", "#544540"]
const SHOES = "#242735"
const HIDDEN: Vec3 = [0, 0, 0]

/** The people from the live figures (people.ts): counted people walk their short path, staff at rest stay put, and
 * under reduced motion everyone stays at their spot. A click on someone opens the list they were counted from. */
export function Walkers({ people, animate, onPick }: { people: Walker[]; animate: boolean; onPick?: OnPick }) {
  const rounds = useRef<InstancedMesh>(null)
  const boxes = useRef<InstancedMesh>(null)
  // Keep the click owner with every limb, including optional items.
  const parts = useMemo(() => {
    const rounds: { owner: number; color: string }[] = []
    const boxes: typeof rounds = []
    people.forEach((w, owner) => {
      const hair = HAIR[owner % HAIR.length]
      for (const color of [w.shirt, w.skin, hair, w.shirt, w.skin, w.shirt, w.skin]) rounds.push({ owner, color })
      for (const color of [w.legs, w.legs, SHOES, hair, w.legs, w.legs, SHOES, hair, "#F2EEE4"]) boxes.push({ owner, color })
      if (w.load) boxes.push({ owner, color: LOADS[w.load].color })
    })
    return { rounds, boxes }
  }, [people])
  const invalidate = useThree((state) => state.invalidate)
  const clock = useRef(0)
  const pose = useCallback((seconds: number) => {
    const object = new Object3D()
    let centerX = 0, centerZ = 0, yaw = 0, sin = 0, cos = 1
    const put = (mesh: InstancedMesh | null, index: number, x: number, y: number, z: number, w: number, h: number, d: number, tilt = 0) => {
      const dx = x - centerX, dz = z - centerZ
      object.position.set(centerX + cos * dx + sin * dz, y, centerZ - sin * dx + cos * dz)
      object.scale.set(w, h, d)
      object.rotation.set(tilt, yaw, 0, "YXZ")
      object.updateMatrix()
      mesh?.setMatrixAt(index, object.matrix)
    }
    let r = 0
    let b = 0
    for (const [index, w] of people.entries()) {
      const t = seconds + w.phase
      const u = animate && w.from !== w.to ? stride(t) : 1
      const x = w.from[0] + (w.to[0] - w.from[0]) * u
      const y = w.from[1] + (w.to[1] - w.from[1]) * u
      const z = w.from[2] + (w.to[2] - w.from[2]) * u
      centerX = x
      centerZ = z
      const dx = w.to[0] - w.from[0], dz = w.to[2] - w.from[2]
      const distance = Math.hypot(dx, dz)
      const phase = t % 14
      const moving = animate && distance > 0
      const turn = Math.min(1, Math.max(0, (phase - 7.4) / 0.6), Math.max(0, (11.9 - phase) / 0.6))
      const breath = animate ? Math.sin(seconds * 1.85 + index * 2.4) : 0
      yaw = moving ? Math.atan2(dx, dz) + Math.PI * turn : Math.sin(index * 2.4) * 0.35
      yaw += breath * 0.045
      cos = Math.cos(yaw)
      sin = Math.sin(yaw)
      const swing = moving ? Math.sin(u * Math.ceil(distance / 0.52) * Math.PI) * Math.min(1, distance) : 0
      const hip = y + 0.74 + Math.abs(swing) * 0.026
      put(rounds.current, r++, x, hip + 0.29, z, 0.43, 0.61 + breath * 0.012, 0.29)
      put(rounds.current, r++, x, hip + 0.73, z, 0.269, 0.34, 0.26)
      put(rounds.current, r++, x, hip + 0.88, z - 0.018, 0.278, 0.108, 0.278, -0.09)
      const loaded = w.load !== "box" || !moving || phase >= 11.5 || phase < 1
      const carry = loaded && w.load && w.load !== "bubble"
      for (const sign of [-1, 1]) {
        const strideZ = swing * 0.2 * sign
        const sleeveZ = carry ? 0.12 : -strideZ * 0.5
        const armX = x + 0.23 * sign
        put(rounds.current, r++, armX, hip + 0.35, z + sleeveZ, 0.119, 0.41, 0.14, -sleeveZ * 4.3)
        put(rounds.current, r++, armX, hip + (carry ? 0.22 : 0.082), z + sleeveZ * 2, 0.094, 0.235, 0.102, carry ? -1.12 : -sleeveZ * 4.3)
        const legX = x + sign * 0.091
        const knee = strideZ * 0.58 + 0.045
        const lift = Math.max(0, strideZ * 0.33)
        const kneeY = hip - 0.34 + lift
        put(boxes.current, b++, legX, (hip + kneeY) / 2 + 0.03, z + knee / 2, 0.148, 0.43, 0.17, -knee * 2.65)
        put(boxes.current, b++, legX, (kneeY + y + 0.1 + lift) / 2, z + (strideZ + knee) / 2, 0.126, kneeY - y - lift - 0.04, 0.14, (knee - strideZ) * 3)
        put(boxes.current, b++, legX, y + 0.066 + lift, z + strideZ + 0.042, 0.15, 0.13, 0.254)
        put(boxes.current, b++, x + sign * 0.054, hip + 0.74, z + 0.117, 0.027, 0.026, 0.016)
      }
      put(boxes.current, b++, x - 0.085, hip + 0.42, z + 0.137, 0.1, 0.066, 0.016)
      if (w.load) {
        const { at, size } = LOADS[w.load]
        put(boxes.current, b++, x + at[0], y + at[1], z + at[2], ...(loaded ? size : HIDDEN))
      }
    }
    for (const mesh of [rounds.current, boxes.current]) if (mesh) mesh.instanceMatrix.needsUpdate = true
  }, [people, animate])
  useLayoutEffect(() => {
    const tint = new Color()
    parts.rounds.forEach(({ color }, i) => rounds.current?.setColorAt(i, tint.set(color)))
    parts.boxes.forEach(({ color }, i) => boxes.current?.setColorAt(i, tint.set(color)))
    for (const mesh of [rounds.current, boxes.current]) if (mesh?.instanceColor) mesh.instanceColor.needsUpdate = true
    pose(clock.current)
    invalidate()
  }, [parts, pose, invalidate])
  useFrame((_, delta) => {
    if (!animate) return
    clock.current += Math.min(delta, 0.1)
    pose(clock.current)
  })
  if (!people.length) return null
  const click = (owner: typeof parts.rounds) => onPick
    ? (event: ThreeEvent<MouseEvent>) => {
        const w = people[owner[event.instanceId ?? -1]?.owner]
        if (!w || event.delta > 6) return
        event.stopPropagation()
        onPick(w.zone, w.group === "staff" ? undefined : w.group)
      }
    : undefined
  // The zone under a person yields its click to them (scene.tsx).
  const tag = (owner: typeof parts.rounds) => ({ zone: (instance?: number) => people[owner[instance ?? -1]?.owner]?.zone })
  return <>
    <instancedMesh ref={rounds} args={[undefined, undefined, parts.rounds.length]} frustumCulled={false} onClick={click(parts.rounds)} userData={tag(parts.rounds)}>
      <cylinderGeometry args={[0.5, 0.43, 1, 8]} />
      <meshStandardMaterial roughness={0.8} metalness={0.02} flatShading />
    </instancedMesh>
    <instancedMesh ref={boxes} args={[undefined, undefined, parts.boxes.length]} frustumCulled={false} onClick={click(parts.boxes)} userData={tag(parts.boxes)}>
      <boxGeometry />
      <meshStandardMaterial roughness={0.8} metalness={0.02} flatShading />
    </instancedMesh>
  </>
}

/** The routes the flying records take between departments, as faint teal lines (one draw), brighter at night. */
export function Trails({ paths, night }: { paths: Vec3[][]; night: boolean }) {
  const geometry = useMemo(() => {
    const result = new BufferGeometry()
    result.setAttribute("position", new Float32BufferAttribute(paths.flatMap((path) => path.slice(1).flatMap((to, k) => [...path[k], ...to])), 3))
    return result
  }, [paths])
  useEffect(() => () => geometry.dispose(), [geometry])
  if (!paths.length) return null
  return <lineSegments geometry={geometry}>
    <lineBasicMaterial color={H.teal} transparent opacity={night ? 0.75 : 0.55} depthWrite={false} />
  </lineSegments>
}

/** The sky light and the sun (or moon) for the time of day. */
export function Lights({ day, shadows = true }: { day: Daylight; shadows?: boolean }) {
  return <>
    <hemisphereLight args={day.ambient} />
    {/* The sun (or moon) walks across the sky; only the sun casts shadows. The box covers the grounds. */}
    <directionalLight
      position={day.key.at}
      intensity={day.key.intensity}
      color={day.key.color}
      castShadow={day.sunUp && shadows}
      shadow-mapSize={[1024, 1024]}
      shadow-bias={-0.0006}
      shadow-normalBias={0.03}
      shadow-camera-left={-46}
      shadow-camera-right={46}
      shadow-camera-top={34}
      shadow-camera-bottom={-34}
      shadow-camera-near={1}
      shadow-camera-far={140}
    />
    <directionalLight position={[20, 12, -6]} intensity={day.ambient[2] * 0.4} color={day.ambient[0]} />
  </>
}
