import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "react"
import type { ThreeEvent } from "@react-three/fiber"
import { DataTexture, InstancedMesh, LinearFilter, Matrix4, RGBAFormat } from "three"
import type { BranchView } from "../../OrganizationBranches"
import { CanvasLabel } from "../canvas-label"
import { FurnitureBatch } from "../office/furniture"
import { BRANCH_PLOTS, BRANCH_SCALE, branchParts } from "./branch-parts"

/** A site from the viewer's branch picker; `open` is the picker's own switch, absent for a site it lists but cannot switch to. */
export type BranchSite = { code: string; name: string; open?: () => void }

/** The branch picker's list, the site in view left out. Nothing without a list. */
export function otherBranches(view?: BranchView): BranchSite[] {
  if (!view?.sites) return []
  return view.sites
    .filter((site) => site.code !== view.selectedId)
    .map((site) => ({ code: site.code, name: site.name, open: site.selectable ? () => view.select(site.code) : undefined }))
}

export function BranchPicker({ sites, th, switching }: { sites: BranchSite[]; th: boolean; switching?: boolean }) {
  if (!sites.length) return null
  const label = th ? "สาขา" : "Branches"
  return (
    <div role="group" aria-label={label} style={{ gridColumn: "1 / -1", display: "grid", gap: 6 }}>
      <strong>{label}</strong>
      {sites.map((site) => (
        <button key={site.code} type="button" className="cl-btn cl-search-close" disabled={switching || !site.open}
          style={{ borderColor: "var(--ring)", whiteSpace: "normal", overflowWrap: "anywhere" }} onClick={() => site.open?.()}
        >{site.name}</button>
      ))}
    </div>
  )
}

/** A branch building's footprint (branchParts) and how far its contact shadow reaches past the walls, in scene units. */
const BASE = [5.4 * BRANCH_SCALE, 4.2 * BRANCH_SCALE]
const REACH = 1.3 * BRANCH_SCALE

/** A soft dark blot under each building, strongest at the walls and gone `REACH` past them. Unlit and see-through, so it
 * darkens the painted hill behind the canvas alike by day and at night; one draw for all of them. */
function ContactShadows({ count }: { count: number }) {
  const [w, d] = [BASE[0] + 2 * REACH, BASE[1] + 2 * REACH]
  const texture = useMemo(() => {
    const side = 64
    const data = new Uint8Array(side * side * 4)
    for (let y = 0; y < side; y++) for (let x = 0; x < side; x++) {
      // How far this texel lies outside the walls, across and in depth.
      const across = Math.max(0, Math.abs(((x + 0.5) / side - 0.5) * w) - BASE[0] / 2)
      const deep = Math.max(0, Math.abs(((y + 0.5) / side - 0.5) * d) - BASE[1] / 2)
      data[(y * side + x) * 4 + 3] = Math.round(Math.max(0, 1 - Math.hypot(across, deep) / REACH) ** 2 * 0.42 * 255)
    }
    const result = new DataTexture(data, side, side, RGBAFormat)
    result.magFilter = result.minFilter = LinearFilter
    result.needsUpdate = true
    return result
  }, [w, d])
  useEffect(() => () => texture.dispose(), [texture])
  const mesh = useRef<InstancedMesh>(null)
  useLayoutEffect(() => {
    const flat = new Matrix4()
    BRANCH_PLOTS.slice(0, count).forEach(([x, , z], i) => mesh.current?.setMatrixAt(i, flat.makeRotationX(-Math.PI / 2).setPosition(x, 0.02, z)))
    if (mesh.current) mesh.current.instanceMatrix.needsUpdate = true
  }, [count])
  return <instancedMesh ref={mesh} args={[undefined, undefined, count]} frustumCulled={false}>
    <planeGeometry args={[w, d]} />
    <meshBasicMaterial map={texture} transparent depthWrite={false} />
  </instancedMesh>
}

/** One small building per other branch, on the open ground at the back left. The home only: a hover shows the branch's
 * name and nothing else, a still click on one the viewer may switch to calls the picker's switch. */
export function Branches({ sites, night, animate, interactive }: { sites: BranchSite[]; night: boolean; animate: boolean; interactive: boolean }) {
  const shown = sites.slice(0, BRANCH_PLOTS.length)
  const parts = useMemo(() => branchParts(shown.length), [shown.length])
  const [hovered, setHovered] = useState<number | null>(null)
  const card = interactive && hovered !== null && shown[hovered] ? { name: shown[hovered].name, at: BRANCH_PLOTS[hovered] } : undefined
  return <>
    {shown.length ? <ContactShadows count={shown.length} /> : null}
    <FurnitureBatch parts={parts} animate={animate} night={night} shadows />
    {interactive ? shown.map((site, i) => {
      const [x, , z] = BRANCH_PLOTS[i]
      return <mesh
        key={site.code}
        position={[x, 2.3 * BRANCH_SCALE, z]}
        scale={BRANCH_SCALE}
        onPointerOver={(event: ThreeEvent<PointerEvent>) => {
          event.stopPropagation()
          setHovered(i)
          if (site.open) (event.nativeEvent.target as HTMLCanvasElement).style.cursor = "pointer"
        }}
        onPointerOut={(event: ThreeEvent<PointerEvent>) => {
          setHovered(null)
          const canvas = event.nativeEvent.target as HTMLCanvasElement
          canvas.style.cursor = ""
        }}
        onClick={site.open ? (event: ThreeEvent<MouseEvent>) => {
          // A drag turns the view; only a still click switches.
          if (event.delta > 6) return
          event.stopPropagation()
          site.open?.()
        } : undefined}
      >
        <boxGeometry args={[5.6, 4.6, 4.4]} />
        <meshBasicMaterial transparent opacity={0} depthWrite={false} colorWrite={false} />
      </mesh>
    }) : null}
    {card ? <CanvasLabel title={card.name} position={[card.at[0], 6.3 * BRANCH_SCALE, card.at[2]]} /> : null}
  </>
}
