import { useLayoutEffect, useRef } from "react"
import { useFrame, useThree } from "@react-three/fiber"
import { Color, InstancedMesh, MeshStandardMaterial, Object3D } from "three"

export type Vec3 = [number, number, number]
/** `night` replaces the colour in dark mode (a lit window, a lantern); glow parts then shine unlit. */
export type Part = { at: Vec3; size: Vec3; color: string; rotate?: Vec3; night?: string }
export type Furniture = { boxes: Part[]; rounds: Part[]; leaves: Part[]; glow: Part[] }
export const C = {
  blue: "#345575", cream: "#F4EFE4", oak: "#C79562", gold: "#E8B84B", sage: "#7F9A87", screen: "#8CBCC2",
}
export const furniture = (): Furniture => ({ boxes: [], rounds: [], leaves: [], glow: [] })
export function box(p: Furniture, at: Vec3, size: Vec3, color: string, rotate?: Vec3) {
  p.boxes.push({ at, size, color, rotate })
}
export function round(p: Furniture, at: Vec3, size: Vec3, color: string, rotate?: Vec3) {
  p.rounds.push({ at, size, color, rotate })
}
export function glow(p: Furniture, at: Vec3, size: Vec3, color = C.screen, night?: string) {
  p.glow.push({ at, size, color, night })
}

function Instances({ parts, shape, luminous, animate, night = false, shadows = false, dayGlow = 0.2 }: { parts: Part[]; shape: "boxes" | "rounds" | "leaves"; luminous?: boolean; animate: boolean; night?: boolean; shadows?: boolean; dayGlow?: number }) {
  const mesh = useRef<InstancedMesh>(null)
  const material = useRef<MeshStandardMaterial>(null)
  const invalidate = useThree((state) => state.invalidate)
  const elapsed = useRef(0)
  const unlit = luminous && night
  useLayoutEffect(() => {
    if (!mesh.current) return
    const object = new Object3D()
    if (shape === "leaves") {
      const geometry = mesh.current.geometry
      geometry.setAttribute("normal", geometry.getAttribute("position"))
    }
    const color = new Color()
    parts.forEach((part, index) => {
      object.position.set(...part.at)
      object.scale.set(...part.size)
      object.rotation.set(...(part.rotate ?? [0, 0, 0]))
      object.updateMatrix()
      mesh.current!.setMatrixAt(index, object.matrix)
      mesh.current!.setColorAt(index, color.set(night ? part.night ?? part.color : part.color))
    })
    mesh.current.instanceMatrix.needsUpdate = true
    if (mesh.current.instanceColor) mesh.current.instanceColor.needsUpdate = true
    mesh.current.computeBoundingSphere()
    invalidate()
  }, [parts, shape, night, unlit, invalidate])
  useFrame((_, delta) => {
    if (!luminous || unlit || !animate || !dayGlow || !material.current) return
    elapsed.current += Math.min(delta, 0.1)
    material.current.emissiveIntensity = dayGlow + Math.sin(elapsed.current * 1.6) * 0.035
  })
  if (!parts.length) return null
  return <instancedMesh key={unlit ? "unlit" : "lit"} ref={mesh} args={[undefined, undefined, parts.length]} castShadow={shadows && !luminous} receiveShadow={shadows}>
    {shape === "boxes" ? <boxGeometry /> : shape === "rounds" ? <cylinderGeometry args={[0.5, 0.43, 1, 8]} /> : <icosahedronGeometry args={[0.5, 0]} />}
    {unlit
      ? <meshBasicMaterial toneMapped={false} />
      : <meshStandardMaterial ref={material} roughness={0.76} metalness={0.04} flatShading={shape === "boxes"} emissive={luminous ? "#FFFFFF" : "#000000"} emissiveIntensity={luminous ? dayGlow : 0} />}
  </instancedMesh>
}

/** `shadows`: the parts cast and receive the sun's shadow (small parts skip it).
 * `windows`: the glow parts are a building's glass, so by day they keep their own colour (dark glass stays dark)
 * instead of a screen's faint glow; at night they light up as before. */
export function FurnitureBatch({ parts, animate = false, night = false, shadows = false, windows = false }: { parts: Furniture; animate?: boolean; night?: boolean; shadows?: boolean; windows?: boolean }) {
  return <>
    <Instances parts={parts.boxes} shape="boxes" animate={animate} night={night} shadows={shadows} />
    <Instances parts={parts.rounds} shape="rounds" animate={animate} night={night} shadows={shadows} />
    <Instances parts={parts.leaves} shape="leaves" animate={animate} night={night} shadows={shadows} />
    <Instances parts={parts.glow} shape="boxes" luminous animate={animate} night={night} dayGlow={windows ? 0 : 0.2} />
  </>
}
