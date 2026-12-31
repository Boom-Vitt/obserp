import { useEffect, useLayoutEffect, useMemo, useRef } from "react"
import { useFrame, useThree } from "@react-three/fiber"
import {
  Group,
  CanvasTexture,
  Color,
  InstancedMesh,
  MeshBasicMaterial,
  Object3D,
  ShaderMaterial,
  SRGBColorSpace,
} from "three"
import { fitSign, signStart } from "../label-layout"
import type { Daylight } from "../daylight"
import type { Activity } from "../figures"
import { FurnitureBatch, type Part } from "../office/furniture"
import { FLOW_SPEED, flowMovers, flowTrails } from "../shared/flows"
import { Trails, Walkers, type OnPick } from "../shared/campus"
import { Movers } from "../shared/Movers"
import { CampusLights, GROUND_VISIBILITY, LampPools, SkyDome } from "../sky"
import {
  FOUNTAIN_AT,
  LAMP_POOLS,
  SIGNS,
  boulevard,
  contacts,
  campus,
  foliage,
  glazing,
  companyParts,
  companyWalkers,
  grounds,
  paving,
} from "./build"

// ---------- Shimmering Reflective Water Fountain & Animated Droplets ----------

const WATER_VERT = /* glsl */ `
  varying vec2 vUv;
  void main() {
    vUv = uv * 2.0 - 1.0;
    gl_Position = projectionMatrix * modelViewMatrix * vec4(position, 1.0);
  }
`

const WATER_FRAG = /* glsl */ `
  uniform float uTime;
  uniform vec3 uDeep;
  uniform vec3 uSky;
  uniform float uNight;
  varying vec2 vUv;
  void main() {
    float r = length(vUv);
    if (r > 1.0) discard;
    float ripple1 = sin(r * 22.0 - uTime * 3.1) * 0.5 + 0.5;
    float ripple2 = sin(vUv.x * 16.0 + vUv.y * 12.0 + uTime * 2.2) * 0.5 + 0.5;
    float ring = smoothstep(0.08, 0.25, r) * (1.0 - smoothstep(0.72, 1.0, r));
    vec3 base = mix(uDeep, uSky, 0.36 + 0.22 * ripple1 * ring);
    float sparkle = pow(ripple1 * ripple2, 3.0) * (uNight > 0.5 ? 0.55 : 0.35);
    vec3 glowCol = uNight > 0.5 ? vec3(0.48, 0.92, 0.95) : vec3(1.0, 0.98, 0.92);
    float innerGlow = exp(-r * 3.2) * (uNight > 0.5 ? 0.42 : 0.14);
    vec3 col = base + glowCol * (sparkle + innerGlow);
    gl_FragColor = vec4(col, 0.94);
    #include <colorspace_fragment>
  }
`

/** Tiered central courtyard fountain: shimmering reflective water surface + instanced animated spray arcs. */
function FountainWater({ day, animate }: { day: Daylight; animate: boolean }) {
  const [fx, , fz] = FOUNTAIN_AT
  const dropsRef = useRef<InstancedMesh>(null)
  const timeRef = useRef(0)
  const pose = useMemo(() => new Object3D(), [])

  const waterMat = useMemo(
    () =>
      new ShaderMaterial({
        vertexShader: WATER_VERT,
        fragmentShader: WATER_FRAG,
        transparent: true,
        depthWrite: false,
        uniforms: {
          uTime: { value: 0 },
          uDeep: { value: new Color("#1D6B7C") },
          uSky: { value: new Color(day.sky[1]) },
          uNight: { value: day.lightsOn ? 1 : 0 },
        },
      }),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [],
  )

  useLayoutEffect(() => {
    waterMat.uniforms.uSky.value.set(day.lightsOn ? "#26556B" : day.sky[1])
    waterMat.uniforms.uDeep.value.set(day.lightsOn ? "#103B4C" : "#227588")
    waterMat.uniforms.uNight.value = day.lightsOn ? 1 : 0
  }, [day, waterMat])

  useEffect(() => () => waterMat.dispose(), [waterMat])

  const DROP_COUNT = 96
  const updateDrops = useMemo(
    () => (t: number) => {
      const batch = dropsRef.current
      if (!batch) return
      for (let i = 0; i < DROP_COUNT; i++) {
        const stream = i % 6
        const phase = ((t * 0.9 + i / DROP_COUNT) % 1 + 1) % 1
        const angle = (stream / 6) * Math.PI * 2
        // Upper tier jets arcing out into lower basin
        const rad = 0.22 + phase * 2.55
        const y = 2.48 + Math.sin(phase * Math.PI) * 1.15 - phase * phase * 1.95
        const s = 0.028 + 0.022 * Math.sin(phase * Math.PI)
        pose.position.set(fx + Math.cos(angle) * rad, Math.max(0.55, y), fz + Math.sin(angle) * rad)
        pose.scale.set(s, s * 2.1, s)
        pose.updateMatrix()
        batch.setMatrixAt(i, pose.matrix)
      }
      batch.instanceMatrix.needsUpdate = true
    },
    [fx, fz, pose],
  )

  useLayoutEffect(() => {
    updateDrops(0.25)
  }, [updateDrops])

  useFrame((_, delta) => {
    if (!animate) return
    timeRef.current += Math.min(delta, 0.1)
    waterMat.uniforms.uTime.value = timeRef.current
    updateDrops(timeRef.current)
  })

  return (
    <group name="fountain-water">
      <mesh position={[fx, 0.572, fz]} rotation={[-Math.PI / 2, 0, 0]} renderOrder={2}>
        <planeGeometry args={[7.7, 7.7]} />
        <primitive object={waterMat} attach="material" />
      </mesh>
      <instancedMesh ref={dropsRef} args={[undefined, undefined, DROP_COUNT]} frustumCulled={false}>
        <icosahedronGeometry args={[1, 0]} />
        <meshBasicMaterial
          color={day.lightsOn ? "#C8F5F8" : "#F0FBFF"}
          transparent
          opacity={day.lightsOn ? 0.85 : 0.78}
          toneMapped={false}
        />
      </instancedMesh>
    </group>
  )
}

/** Soft contact at the base of walls and trees even when the sun is below the horizon. */
function ContactShadows() {
  const mesh = useRef<InstancedMesh>(null)
  useLayoutEffect(() => {
    const pose = new Object3D()
    pose.rotation.set(-Math.PI / 2, 0, 0)
    contacts.forEach(([x, z, w, d], i) => {
      pose.position.set(x, 0.085, z)
      pose.scale.set(w + 3, d + 3, 1)
      pose.updateMatrix()
      mesh.current!.setMatrixAt(i, pose.matrix)
    })
    mesh.current!.instanceMatrix.needsUpdate = true
    mesh.current!.computeBoundingSphere()
  }, [])
  return <instancedMesh ref={mesh} args={[undefined, undefined, contacts.length]}>
    <planeGeometry />
    <shaderMaterial transparent depthWrite={false}
      vertexShader={`
        varying vec2 vEdge;
        varying vec2 vExtent;
        varying float vVisibility;
        void main() {
          vVisibility = ${GROUND_VISIBILITY};
          vExtent = vec2(length(instanceMatrix[0].xyz), length(instanceMatrix[1].xyz));
          vEdge = position.xy * vExtent;
          gl_Position = projectionMatrix * modelViewMatrix * instanceMatrix * vec4(position, 1.);
        }
      `}
      fragmentShader={`
        varying vec2 vEdge;
        varying vec2 vExtent;
        varying float vVisibility;
        void main() {
          vec2 rim = 1. - smoothstep(vec2(0.), vec2(1.65), abs(vEdge) - vExtent * .5 + 1.65);
          gl_FragColor = vec4(.04, .07, .09, rim.x * rim.y * .36 * vVisibility);
        }
      `} />
  </instancedMesh>
}

/** Ordinary passing traffic stays on the public road. Only the cars parked inside represent sales. */
function Boulevard({ animate, night }: { animate: boolean; night: boolean }) {
  const east = useRef<Group>(null)
  const west = useRef<Group>(null)
  useFrame((_, delta) => {
    if (!animate) return
    east.current!.position.x = (east.current!.position.x + Math.min(delta, 0.1) * 6.8) % 72
    west.current!.position.x = (west.current!.position.x - Math.min(delta, 0.1) * 5.9) % 72
  })
  return <>
    <group ref={east} position={[0, 0, 25.55]} rotation={[0, Math.PI / 2, 0]}>
      <FurnitureBatch parts={boulevard} night={night} />
    </group>
    <group ref={west} position={[0, 0, 28.55]} rotation={[0, -Math.PI / 2, 0]}>
      <FurnitureBatch parts={boulevard} night={night} />
    </group>
  </>
}

// Reflect a gradient sky and a broken skyline across the panes, without a second scene render.
const GLASS_VERT = /* glsl */ `
  varying vec3 vSurface;
  varying vec3 vReflection;
  varying vec3 vTint;
  varying float vFacing;
  void main() {
    vec4 world = modelMatrix * instanceMatrix * vec4(position, 1.);
    vec3 n = normalize(mat3(modelMatrix * instanceMatrix) * normal);
    vec3 ray = -vec3(viewMatrix[0].z, viewMatrix[1].z, viewMatrix[2].z);
    vSurface = world.xyz;
    vReflection = reflect(ray, n);
    vFacing = abs(dot(ray, n));
    vTint = instanceColor;
    gl_Position = projectionMatrix * viewMatrix * world;
  }
`
const GLASS_FRAG = /* glsl */ `
  uniform float night;
  varying vec3 vSurface;
  varying vec3 vReflection;
  varying vec3 vTint;
  varying float vFacing;
  void main() {
    vec3 ray = normalize(vReflection);
    float azimuth = atan(ray.x, ray.z);
    // In an elevated orthographic view vertical panes reflect the ground. Sample
    // the reflected streetscape at the pane's height instead of a constant sky.
    float block = floor(azimuth * 6. + dot(vSurface.xz, vec2(.18)));
    float roof = 4. + 8. * fract(sin(block * 437.3) * 712.5);
    float height = vSurface.y + 11. * ray.y;
    float above = smoothstep(roof - 1., roof + 1., height);
    float rim = pow(1. - clamp(vFacing, 0., 1.), 3.);
    float haze = smoothstep(-9., 15., height);
    vec3 color = mix(vTint * (.48 + haze), vec3(.78, .85, .91), above * .55);
    color *= 1. - .86 * night;
    gl_FragColor = vec4(color, .29 + .26 * rim + .14 * haze - night * .13);
    #include <colorspace_fragment>
  }
`

/** A single instance batch for each exterior surface. */
function Exterior({ parts, surface, night = false, skyTint = "#6B9DB8" }: {
  parts: Part[]
  surface: "glass" | "foliage" | "paving"
  night?: boolean
  skyTint?: string
}) {
  const mesh = useRef<InstancedMesh>(null)
  const glass = surface === "glass"
  useLayoutEffect(() => {
    const batch = mesh.current!
    const pose = new Object3D()
    const color = new Color()
    // Round the low-poly canopies without subdividing every foliage instance.
    if (surface === "foliage") {
      const geometry = batch.geometry
      geometry.setAttribute("normal", geometry.getAttribute("position"))
    }
    const tintMix = new Color(skyTint)
    parts.forEach(({ at, size, rotate, color: tint }, i) => {
      pose.position.set(...at)
      pose.scale.set(...size)
      pose.rotation.set(...(rotate ?? [0, 0, 0]))
      pose.updateMatrix()
      batch.setMatrixAt(i, pose.matrix)
      color.set(tint)
      if (glass) color.lerp(tintMix, night ? 0.45 : 0.28)
      batch.setColorAt(i, color)
    })
    batch.instanceMatrix.needsUpdate = true
    if (batch.instanceColor) batch.instanceColor.needsUpdate = true
    batch.computeBoundingSphere()
  }, [parts, surface, glass, night, skyTint])

  return (
    <instancedMesh args={[undefined, undefined, parts.length]} ref={mesh} castShadow={surface === "foliage"} receiveShadow={!glass}>
      {glass ? <boxGeometry /> : surface === "paving" ? <planeGeometry /> : <icosahedronGeometry args={[0.5, 0]} />}
      {glass ? (
        <shaderMaterial transparent depthWrite={false}
          uniforms={{ night: { value: night ? 1 : 0 } }}
          vertexShader={GLASS_VERT} fragmentShader={GLASS_FRAG} />
      ) : (
        <meshStandardMaterial roughness={0.86} metalness={0.02} />
      )}
    </instancedMesh>
  )
}

/** Signs stay attached to the facade as the camera moves. Measure the ink, including Thai tone marks. */
function FacadeSign({ board, night }: { board: typeof SIGNS[number]; night: boolean }) {
  const { text, x, y, z, w, h } = board
  const invalidate = useThree((s) => s.invalidate)
  const material = useRef<MeshBasicMaterial>(null)
  useEffect(() => {
    const canvas = document.createElement("canvas")
    canvas.width = Math.ceil(w * 96)
    canvas.height = Math.ceil(h * 96)
    const ctx = canvas.getContext("2d")!
    const map = new CanvasTexture(canvas)
    map.colorSpace = SRGBColorSpace
    map.anisotropy = 4
    const face = material.current!
    const brand = text === "obserp"
    const factory = text.startsWith("Data Factory")
    const logo = new Image()
    const draw = () => {
      ctx.fillStyle = factory ? "#0E1D2F" : "#FAF7F2"
      ctx.fillRect(0, 0, canvas.width, canvas.height)
      if (factory) {
        // Subtle architectural cyan/amber light rule along bottom of Data Factory monument sign
        const grad = ctx.createLinearGradient(0, 0, canvas.width, 0)
        grad.addColorStop(0, "#38BDF8")
        grad.addColorStop(0.55, "#34D399")
        grad.addColorStop(1, "#F59E0B")
        ctx.fillStyle = grad
        ctx.fillRect(0, canvas.height - 10, canvas.width, 10)
      }
      ctx.fillStyle = factory ? "#FAF7F2" : "#1C1917"
      const font = (size: number) => `800 ${size}px "IBM Plex Sans Thai", system-ui, sans-serif`
      const left = brand ? canvas.height : 0
      const width = factory ? canvas.width * 0.65 : canvas.width - left
      const fit = fitSign((size) => {
        ctx.font = font(size)
        const m = ctx.measureText(text)
        return { width: m.width, ascent: m.actualBoundingBoxAscent, descent: m.actualBoundingBoxDescent }
      }, width * 0.92, canvas.height * 0.66)
      ctx.font = font(fit.size)
      ctx.fillText(text, left + signStart(width, ctx.measureText(text).width), (canvas.height - fit.height) / 2 + fit.ascent)
      if (brand && logo.naturalWidth) ctx.drawImage(logo, 24, 24, left - 48, left - 48)
      if (factory) {
        ctx.fillStyle = "#BAE6FD"
        ctx.font = font(38)
        ctx.fillText("OCR   ·   Vision   ·   Voice   ·   AI", width, canvas.height * 0.56, canvas.width - width - 24)
      }
      map.needsUpdate = true
      invalidate()
    }
    if (brand) {
      logo.onload = draw
      logo.src = "/brandmark.png"
    }
    face.map = map
    face.needsUpdate = true
    draw()
    document.fonts.addEventListener("loadingdone", draw)
    return () => {
      logo.onload = null
      document.fonts.removeEventListener("loadingdone", draw)
      face.map = null
      map.dispose()
    }
  }, [text, w, h, invalidate])
  return (
    <mesh position={[x, y, z]}>
      <planeGeometry args={[w, h]} />
      <meshBasicMaterial ref={material} color={night ? "#F2E5CF" : "#FFFFFF"} toneMapped={false} />
    </mesh>
  )
}

/** Lightweight structural key for live campus geometry without JSON.stringify/JSON.parse every render. */
function activityKey(a: Activity): string {
  const drawn = Object.entries(a.drawn).map(([k, v]) => `${k}:${v}`).join(",")
  const shelves = a.shelves.map((s) => `${s.onHand ? 1 : 0}${s.reorder ? 1 : 0}${s.expired ? 1 : 0}${s.expiry ? 1 : 0}`).join("")
  const runs = a.runs.map((r) => `${r.id}:${r.state}`).join(",")
  const staff = a.staff.map((s) => s.department).join(",")
  const flows = a.flows.map((f) => f.key).join(",")
  return `${a.cars}|${a.trucks}|${drawn}|${shelves}|${runs}|${a.staffed.join(",")}|${staff}|${flows}`
}

/** Architectural company campus, true 3D procedural sky, fountain plaza, streetlamps & live activity. */
export function Company({ day, animate, activity, onPick }: { day: Daylight; animate: boolean; activity: Activity; onPick?: OnPick }) {
  const night = day.lightsOn
  const key = activityKey(activity)
  const cached = useRef<{ key: string; value: readonly [ReturnType<typeof companyParts>, ReturnType<typeof companyWalkers>, ReturnType<typeof flowMovers>, ReturnType<typeof flowTrails>] } | null>(null)
  if (!cached.current || cached.current.key !== key) {
    cached.current = {
      key,
      value: [companyParts(activity), companyWalkers(activity), flowMovers(activity), flowTrails(activity)] as const,
    }
  }
  const [living, people, flying, routes] = cached.current.value

  // Sync WebGL clear color to atmospheric horizon mist so no legacy CSS backdrop ever shows through.
  const gl = useThree((state) => state.gl)
  useLayoutEffect(() => {
    gl.setClearColor(day.fog, 1)
  }, [gl, day.fog])

  return (
    <>
      <SkyDome day={day} animate={animate} />
      <CampusLights day={day} buildings={living} />
      <Exterior surface="glass" parts={glazing} night={night} skyTint={night ? "#1C3550" : day.sky[1]} />
      <Exterior surface="foliage" parts={foliage} />
      <Exterior surface="paving" parts={paving} />
      <FurnitureBatch parts={campus} animate={animate} night={night} shadows windows />
      <FurnitureBatch parts={grounds} animate={animate} night={night} shadows windows />
      <ContactShadows />
      <Boulevard animate={animate} night={night} />
      <FountainWater day={day} animate={animate} />
      <LampPools night={night} spots={LAMP_POOLS} />
      {SIGNS.map((board) => <FacadeSign key={board.text} board={board} night={night} />)}
      <FurnitureBatch parts={living} animate={animate} night={night} shadows windows />
      <Walkers people={people} animate={animate} onPick={onPick} />
      <Movers items={flying} animate={animate} speed={FLOW_SPEED} glow={night ? 0.42 : 0.08} />
      <Trails paths={routes} night={night} />
    </>
  )
}
