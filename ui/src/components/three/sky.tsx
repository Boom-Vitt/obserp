import { useEffect, useLayoutEffect, useMemo, useRef } from "react";
import { useFrame, useThree } from "@react-three/fiber";
import {
  AdditiveBlending,
  BufferAttribute,
  BufferGeometry,
  CanvasTexture,
  Color,
  DoubleSide,
  Fog,
  type Group,
  InstancedMesh,
  Mesh,
  Object3D,
  OrthographicCamera,
  Plane,
  Points,
  RepeatWrapping,
  ShaderMaterial,
  SRGBColorSpace,
  Vector2,
  Vector3,
} from "three";
import { box, furniture, glow, FurnitureBatch } from "./office/furniture";
import type { Daylight } from "./daylight";
import { CAMPUS_DISTANCE } from "./fit";

// ---------- 1. Procedural Rayleigh/Mie Atmospheric Sky Dome ----------

const SKY_VERT = /* glsl */ `
  varying vec2 vUv;
  void main() {
    vUv = uv;
    gl_Position = projectionMatrix * modelViewMatrix * vec4(position, 1.0);
  }
`;

const SKY_FRAG = /* glsl */ `
  uniform vec3 uZenith;
  uniform vec3 uMid;
  uniform vec3 uHorizon;
  uniform vec3 uGroundMist;
  uniform vec3 uSunGlow;
  uniform vec2 uBodyUv;
  uniform float uAspect;
  uniform float uHorizonY;
  uniform float uTime;
  uniform float uSunUp;
  uniform float uStars;

  varying vec2 vUv;

  float hash21(vec2 p) {
    p = fract(p * vec2(123.34, 456.21));
    p += dot(p, p + 45.32);
    return fract(p.x * p.y);
  }

  float noise(vec2 p) {
    vec2 i = floor(p);
    vec2 f = fract(p);
    f = f * f * (3.0 - 2.0 * f);
    float a = hash21(i);
    float b = hash21(i + vec2(1.0, 0.0));
    float c = hash21(i + vec2(0.0, 1.0));
    float d = hash21(i + vec2(1.0, 1.0));
    return mix(mix(a, b, f.x), mix(c, d, f.x), f.y);
  }

  void main() {
    float h = (vUv.y - uHorizonY) / max(0.001, 1.0 - uHorizonY);

    vec3 col;
    if (h >= 0.0) {
      float tMid = smoothstep(0.0, 0.42, h);
      float tTop = smoothstep(0.32, 1.0, h);
      col = mix(uHorizon, uMid, tMid);
      col = mix(col, uZenith, tTop);
    } else {
      float below = clamp(-h * 2.2, 0.0, 1.0);
      col = mix(uHorizon, uGroundMist, smoothstep(0.0, 1.0, below));
    }

    // Atmospheric Mie solar/lunar scattering aureole around the celestial body.
    vec2 d = vec2((vUv.x - uBodyUv.x) * uAspect, vUv.y - uBodyUv.y);
    float dist = length(d);
    float wideScatter = exp(-dist * (uSunUp > 0.5 ? 2.4 : 3.8));
    float tightScatter = exp(-dist * (uSunUp > 0.5 ? 9.5 : 14.0));
    float skyMask = smoothstep(-0.12, 0.14, h);
    col += uSunGlow * (wideScatter * (uSunUp > 0.5 ? 0.26 : 0.14) + tightScatter * (uSunUp > 0.5 ? 0.34 : 0.18)) * skyMask;

    // Warm horizon atmospheric glow band at sunrise/sunset.
    float horizonBand = exp(-abs(h) * 6.5);
    col = mix(col, mix(uHorizon, uSunGlow, 0.35), horizonBand * 0.22);

    // Lightweight 2-octave high-altitude cirrus wisps in upper sky (1/3 ALU of double 3-octave FBM).
    if (h > 0.04) {
      vec2 cuv = vec2(vUv.x * uAspect * 1.9 + uTime * 0.008, h * 3.4);
      float wisp = noise(cuv) * 0.65 + noise(cuv * 2.15 + vec2(9.2, 5.7)) * 0.35;
      float cirrus = smoothstep(0.48, 0.78, wisp) * smoothstep(0.04, 0.36, h) * smoothstep(0.98, 0.56, h);
      vec3 cirrusCol = mix(uHorizon, vec3(1.0), uSunUp > 0.5 ? 0.65 : 0.15);
      col = mix(col, cirrusCol, cirrus * mix(0.20, 0.05, uStars));
    }

    gl_FragColor = vec4(col, 1.0);
  }
`;

// ---------- 2. Realistic 3D Moon (pre-baked lunar maria CanvasTexture + 3D terminator) & 3D Sun ----------

const MOON_VERT = /* glsl */ `
  varying vec2 vUv;
  varying vec3 vNormalView;
  void main() {
    vUv = uv;
    vNormalView = normalize(normalMatrix * normal);
    gl_Position = projectionMatrix * modelViewMatrix * vec4(position, 1.0);
  }
`;

const MOON_FRAG = /* glsl */ `
  uniform sampler2D uMoonMap;
  uniform vec3 uMoonTint;
  uniform vec3 uSkyTint;
  varying vec2 vUv;
  varying vec3 vNormalView;

  void main() {
    vec3 surface = texture2D(uMoonMap, vUv).rgb;
    vec3 albedo = surface * uMoonTint;

    // Sculpted waxing crescent-gibbous 3D solar illumination in view space.
    vec3 nView = normalize(vNormalView);
    vec3 sunDir = normalize(vec3(0.76, 0.24, 0.52));
    float lit = smoothstep(-0.08, 0.28, dot(nView, sunDir));
    // Subtle blue-silver earthshine on the dark lunar limb so it reads as a real 3D globe.
    vec3 earthshine = uSkyTint * 0.28 + vec3(0.05, 0.07, 0.12);
    float rim = pow(1.0 - max(0.0, nView.z), 2.5);
    vec3 col = mix(earthshine * (0.78 + 0.22 * surface.r), albedo * (0.95 + 0.22 * lit), lit);
    col += uMoonTint * rim * lit * 0.18;

    gl_FragColor = vec4(col, 1.0);
  }
`;

/** Bake static lunar maria and craters once onto a 128x64 CanvasTexture instead of 64 3D-noise calls per pixel. */
function buildMoonTexture(): CanvasTexture {
  const canvas = document.createElement("canvas");
  canvas.width = 128;
  canvas.height = 64;
  const ctx = canvas.getContext("2d");
  if (ctx) {
    ctx.fillStyle = "#E8E4DA";
    ctx.fillRect(0, 0, 128, 64);
    const rand = mulberry32(9107);
    // Dark lunar maria basalt basins
    for (let i = 0; i < 16; i++) {
      const x = rand() * 128;
      const y = 10 + rand() * 44;
      const r = 7 + rand() * 14;
      const g = ctx.createRadialGradient(x, y, 0, x, y, r);
      g.addColorStop(0, "rgba(132, 138, 150, 0.58)");
      g.addColorStop(0.65, "rgba(150, 155, 166, 0.25)");
      g.addColorStop(1, "rgba(150, 155, 166, 0)");
      ctx.fillStyle = g;
      ctx.beginPath();
      ctx.arc(x, y, r, 0, Math.PI * 2);
      ctx.fill();
    }
    // Fine highland craters & rim highlights
    for (let i = 0; i < 42; i++) {
      const x = rand() * 128;
      const y = 4 + rand() * 56;
      const r = 1.4 + rand() * 3.8;
      ctx.fillStyle = "rgba(115, 120, 130, 0.28)";
      ctx.beginPath();
      ctx.arc(x, y, r, 0, Math.PI * 2);
      ctx.fill();
      ctx.strokeStyle = "rgba(255, 253, 245, 0.35)";
      ctx.lineWidth = 0.7;
      ctx.stroke();
    }
  }
  const tex = new CanvasTexture(canvas);
  tex.wrapS = RepeatWrapping;
  tex.colorSpace = SRGBColorSpace;
  return tex;
}

const SUN_VERT = /* glsl */ `
  varying vec3 vNormalView;
  void main() {
    vNormalView = normalize(normalMatrix * normal);
    gl_Position = projectionMatrix * modelViewMatrix * vec4(position, 1.0);
  }
`;

const SUN_FRAG = /* glsl */ `
  uniform vec3 uCore;
  uniform vec3 uRim;
  varying vec3 vNormalView;
  void main() {
    float facing = clamp(normalize(vNormalView).z, 0.0, 1.0);
    vec3 col = mix(uRim, uCore, pow(facing, 0.55));
    gl_FragColor = vec4(col * 1.18, 1.0);
  }
`;

const HALO_VERT = /* glsl */ `
  varying vec2 vUv;
  void main() {
    vUv = uv * 2.0 - 1.0;
    gl_Position = projectionMatrix * modelViewMatrix * vec4(position, 1.0);
  }
`;

const HALO_FRAG = /* glsl */ `
  uniform vec3 uColor;
  uniform float uStrength;
  uniform float uRays;
  varying vec2 vUv;
  void main() {
    float r = length(vUv);
    if (r > 1.0) discard;
    float glow = exp(-r * 3.4) * 0.72 + exp(-r * 9.0) * 0.45;
    float angle = atan(vUv.y, vUv.x);
    float rays = 1.0 + uRays * (0.14 * sin(angle * 6.0) + 0.09 * cos(angle * 10.0 + 0.7)) * smoothstep(0.95, 0.12, r);
    float edge = smoothstep(1.0, 0.35, r);
    float alpha = glow * rays * edge * uStrength;
    gl_FragColor = vec4(uColor * alpha, alpha);
  }
`;

// ---------- 3. Twinkling 3D Starfield ----------

const STAR_VERT = /* glsl */ `
  attribute float aSize;
  attribute float aPhase;
  attribute vec3 aTint;
  uniform float uTime;
  uniform float uOpacity;
  uniform float uDpr;
  varying vec3 vTint;
  varying float vAlpha;
  void main() {
    vTint = aTint;
    float twinkle = 0.62 + 0.38 * sin(uTime * (1.3 + mod(aPhase, 2.2)) + aPhase * 6.2831);
    vAlpha = uOpacity * twinkle;
    gl_Position = projectionMatrix * modelViewMatrix * vec4(position, 1.0);
    gl_PointSize = aSize * uDpr * (0.85 + 0.25 * twinkle);
  }
`;

const STAR_FRAG = /* glsl */ `
  varying vec3 vTint;
  varying float vAlpha;
  void main() {
    vec2 p = gl_PointCoord * 2.0 - 1.0;
    float r = length(p);
    if (r > 1.0) discard;
    float core = exp(-r * r * 5.2);
    gl_FragColor = vec4(vTint, core * vAlpha);
  }
`;

// ---------- 4. Volumetric-Feel Instanced 3D Clouds ----------

const CLOUD_VERT = /* glsl */ `
  varying vec3 vWorldNormal;
  varying vec3 vViewNormal;
  varying float vLocalY;
  void main() {
    vLocalY = position.y;
    vec4 worldPos = modelMatrix * instanceMatrix * vec4(position, 1.0);
    mat3 normalMat = mat3(modelMatrix * instanceMatrix);
    vWorldNormal = normalize(normalMat * normal);
    vViewNormal = normalize(normalMatrix * mat3(instanceMatrix) * normal);
    gl_Position = projectionMatrix * viewMatrix * worldPos;
  }
`;

const CLOUD_FRAG = /* glsl */ `
  uniform vec3 uTop;
  uniform vec3 uBottom;
  uniform vec3 uSunDir;
  uniform vec3 uSunColor;
  uniform float uOpacity;
  varying vec3 vWorldNormal;
  varying vec3 vViewNormal;
  varying float vLocalY;

  void main() {
    vec3 n = normalize(vWorldNormal);
    float upMix = smoothstep(-0.65, 0.72, n.y * 0.75 + vLocalY * 0.45);
    vec3 col = mix(uBottom, uTop, upMix);
    float sunWrap = clamp((dot(n, normalize(uSunDir)) + 0.45) / 1.45, 0.0, 1.0);
    col = mix(col, uTop * 0.6 + uSunColor * 0.45, sunWrap * 0.34);
    float fresnel = pow(1.0 - abs(normalize(vViewNormal).z), 1.8);
    col += uSunColor * fresnel * sunWrap * 0.16;
    float alpha = uOpacity * mix(0.96, 0.62, fresnel);
    gl_FragColor = vec4(col, alpha);
  }
`;

// Deterministic PRNG so clouds, stars, and hills stay crisp and stable across renders.
function mulberry32(seed: number) {
  let t = seed >>> 0;
  return () => {
    t += 0x6d2b79f5;
    let r = Math.imul(t ^ (t >>> 15), 1 | t);
    r ^= r + Math.imul(r ^ (r >>> 7), 61 | r);
    return ((r ^ (r >>> 14)) >>> 0) / 4294967296;
  };
}

type CloudPuff = {
  cluster: number;
  ox: number;
  oy: number;
  oz: number;
  sx: number;
  sy: number;
  sz: number;
};

type CloudCluster = {
  x: number;
  y: number;
  z: number;
  speed: number;
  scale: number;
};

function buildClouds() {
  const rand = mulberry32(4219);
  // Placed along the open sky horizon band behind the rolling hills, framing the sun/moon cleanly.
  const clusters: CloudCluster[] = [
    { x: -50, y: 4.8, z: -34, speed: 0.44, scale: 1.05 },
    { x: -24, y: 5.4, z: -38, speed: 0.38, scale: 1.22 },
    { x: 34, y: 6.4, z: -46, speed: 0.36, scale: 1.25 },
    { x: 56, y: 7.4, z: -52, speed: 0.42, scale: 1.22 },
    // Second higher distant wispy layer
    { x: -38, y: 7.2, z: -40, speed: 0.3, scale: 1.08 },
    { x: -10, y: 8.2, z: -46, speed: 0.28, scale: 1.12 },
    { x: 46, y: 8.8, z: -54, speed: 0.34, scale: 1.2 },
    { x: -64, y: 6.2, z: -32, speed: 0.4, scale: 1.08 },
  ];
  const puffs: CloudPuff[] = [];
  clusters.forEach((c, ci) => {
    const count = 8;
    for (let i = 0; i < count; i++) {
      const f = (i / (count - 1)) * 2 - 1;
      const arch = Math.cos(f * Math.PI * 0.5);
      const r = (1.35 + arch * 1.45 + (rand() - 0.5) * 0.45) * c.scale;
      puffs.push({
        cluster: ci,
        ox: f * 4.2 * c.scale + (rand() - 0.5) * 0.7 * c.scale,
        oy: arch * 1.05 * c.scale + (rand() - 0.5) * 0.35 * c.scale,
        oz: (rand() - 0.5) * 1.4 * c.scale,
        sx: r * (1.62 + rand() * 0.24),
        sy: r * (0.35 + rand() * 0.14),
        sz: r * (0.58 + rand() * 0.18),
      });
    }
  });
  return { clusters, puffs };
}

const ridgeDistance = 72;
const ridgeFoot = 57;
const hazeStart = 30;

// Transparent light pools and contact shadows do not use Three's fog shader. Fade them with the ground.
export const GROUND_VISIBILITY =
  `smoothstep(-${ridgeFoot}.0, -${hazeStart}.0, dot(normalize(vec2(viewMatrix[0].z, viewMatrix[2].z)), instanceMatrix[3].xz))`;

/** A rolling ridge hides the transition from the distant streets to the sky. */
function RollingHorizon({ day }: { day: Daylight }) {
  const { geometry, meta } = useMemo(() => {
    const cols = 40;
    const rows = 8;
    const minX = -115;
    const maxX = 125;
    const positions: number[] = [];
    const colors: number[] = [];
    const indices: number[] = [];
    const vertMeta: { backT: number; hillH: number; x: number; z: number }[] = [];

    for (let r = 0; r <= rows; r++) {
      const v = r / rows;
      for (let c = 0; c <= cols; c++) {
        // Keep the ridge resolution behind the campus and stretch just the outer two strips.
        const u = (c - 1) / (cols - 2);
        const x = u < 0 ? -CAMPUS_DISTANCE : u > 1 ? CAMPUS_DISTANCE : minX + (maxX - minX) * u;
        // Organic curved horizon line aligned with the isometric camera view so the sky opens panoramically across the full width.
        const backCurve =
          -ridgeDistance +
          Math.sin(x * 0.055 + 0.4) * 3.8 +
          Math.cos(x * 0.12 - 0.8) * 1.9;
        // Ease Z sampling so there is richer mesh resolution along the scenic rolling hill ridge near the back.
        const zBlend = Math.pow(v, 0.85);
        const startZ = -ridgeFoot + Math.sin(x * 0.1) * 2.5;
        const z = startZ + (backCurve - startZ) * zBlend;

        // Gentle multi-layered Sims rolling hills along the back skyline (never blocking the sun/moon above).
        const hillWave =
          (Math.sin(x * 0.075 + 0.9) * 0.5 + 0.5) * 0.55 +
          (Math.sin(x * 0.17 - 1.4) * 0.5 + 0.5) * 0.3 +
          (Math.cos(x * 0.31 + 0.3) * 0.5 + 0.5) * 0.15;
        // Smooth dome profile rising up to a gentle scenic crest and tucking softly at the very back edge
        const crestProfile = Math.sin(v * Math.PI * 0.86);
        const hillH = crestProfile * (4 + hillWave * 7);
        const y = -0.11 + hillH;

        positions.push(x, y, z);
        colors.push(0.45, 0.62, 0.35);
        vertMeta.push({ backT: v, hillH, x, z });
      }
    }

    const stride = cols + 1;
    for (let r = 0; r < rows; r++) {
      for (let c = 0; c < cols; c++) {
        const a = r * stride + c;
        const b = a + 1;
        const d = (r + 1) * stride + c;
        const e = d + 1;
        indices.push(a, b, d, b, e, d);
      }
    }

    const g = new BufferGeometry();
    g.setAttribute("position", new BufferAttribute(new Float32Array(positions), 3));
    g.setAttribute("color", new BufferAttribute(new Float32Array(colors), 3));
    g.setIndex(indices);
    g.computeVertexNormals();
    return { geometry: g, meta: vertMeta };
  }, []);

  useLayoutEffect(() => {
    const colAttr = geometry.getAttribute("color") as BufferAttribute;
    const meadow = new Color(day.ground);
    const nearHill = new Color(day.hills[1]);
    const farHill = new Color(day.hills[0]);
    const horizon = new Color(day.fog);
    const tmp = new Color();

    for (let i = 0; i < meta.length; i++) {
      const { backT, hillH, x, z } = meta[i];
      const patch = 0.94 + 0.08 * Math.sin(x * 0.11 + z * 0.09);
      tmp.copy(meadow).lerp(nearHill, Math.min(1, backT * 1.15 + hillH * 0.08));
      tmp.lerp(farHill, Math.max(0, Math.min(1, (backT - 0.45) * 1.65)));
      tmp.lerp(horizon, Math.pow(backT, 2.6) * 0.48);
      colAttr.setXYZ(i, tmp.r * patch, tmp.g * patch, tmp.b * patch);
    }
    colAttr.needsUpdate = true;
  }, [geometry, meta, day.ground, day.hills, day.fog]);

  useEffect(() => () => geometry.dispose(), [geometry]);

  return (
    <mesh geometry={geometry} receiveShadow={false} castShadow={false} renderOrder={-5}>
      <meshStandardMaterial vertexColors roughness={0.96} metalness={0} />
    </mesh>
  );
}

const POOL_VERT = /* glsl */ `
  varying vec2 vUv;
  varying float vVisibility;
  void main() {
    vUv = uv * 2.0 - 1.0;
    vVisibility = ${GROUND_VISIBILITY};
    gl_Position = projectionMatrix * modelViewMatrix * instanceMatrix * vec4(position, 1.0);
  }
`

const POOL_FRAG = /* glsl */ `
  uniform vec3 uColor;
  varying vec2 vUv;
  varying float vVisibility;
  void main() {
    float r = length(vUv);
    if (r > 1.0) discard;
    float a = exp(-r * r * 3.1) * (1.0 - smoothstep(0.15, 1.0, r)) * 0.45;
    gl_FragColor = vec4(uColor, a * vVisibility);
  }
`

/** Soft warm golden streetlamp pools cast onto the limestone plaza at dusk & night (1 draw call). */
export function LampPools({ night, spots }: { night: boolean; spots: [number, number][] }) {
  const meshRef = useRef<InstancedMesh>(null)
  const poolMat = useMemo(
    () =>
      new ShaderMaterial({
        vertexShader: POOL_VERT,
        fragmentShader: POOL_FRAG,
        transparent: true,
        blending: AdditiveBlending,
        depthWrite: false,
        toneMapped: false,
        uniforms: {
          uColor: { value: new Color("#FFCF78") },
        },
      }),
    [],
  )
  useEffect(() => () => poolMat.dispose(), [poolMat])

  useLayoutEffect(() => {
    const batch = meshRef.current
    if (!batch) return
    const pose = new Object3D()
    spots.forEach(([x, z], i) => {
      pose.position.set(x, 0.164, z)
      pose.rotation.set(-Math.PI / 2, 0, 0)
      pose.scale.set(9, 9, 1)
      pose.updateMatrix()
      batch.setMatrixAt(i, pose.matrix)
    })
    batch.instanceMatrix.needsUpdate = true
    batch.computeBoundingSphere()
  }, [night, spots])

  if (!night || !spots.length) return null
  return (
    <instancedMesh ref={meshRef} args={[undefined, undefined, spots.length]} renderOrder={3}>
      <planeGeometry args={[1, 1]} />
      <primitive object={poolMat} attach="material" />
    </instancedMesh>
  )
}

/** Crisp architectural campus lighting: hemisphere bounce, 2048px sunlit shadows, cool sky fill & warm night glow. */
export function CampusLights({ day, buildings }: { day: Daylight; buildings: object }) {
  // Only static objects cast into the cached map. Moving traffic and people use contact shading.
  const shadow = useThree(state => state.gl.shadowMap);
  useLayoutEffect(() => {
    shadow.autoUpdate = false;
    shadow.needsUpdate = true;
    return () => { shadow.autoUpdate = true; };
  }, [shadow, day, buildings]);
  return (
    <>
      <hemisphereLight args={day.ambient} />
      <directionalLight
        position={day.key.at.map((value) => value * 2) as [number, number, number]}
        intensity={day.key.intensity}
        color={day.key.color}
        castShadow={day.sunUp}
        shadow-mapSize={[2048, 2048]}
        shadow-radius={2.5}
        shadow-bias={-0.0005}
        shadow-normalBias={0.035}
        shadow-camera-left={-64}
        shadow-camera-right={64}
        shadow-camera-top={48}
        shadow-camera-bottom={-48}
        shadow-camera-near={1}
        shadow-camera-far={165}
      />
      {/* Sky-tinted opposite bounce fill so shaded limestone & timber facades retain crisp depth */}
      <directionalLight position={[-22, 16, -14]} intensity={day.fill.intensity} color={day.fill.color} />
      {/* Subtle warm architectural plaza fill at dusk/night echoing glowing windows & streetlamps */}
      {day.lightsOn ? <directionalLight position={[6, 12, 22]} intensity={0.51} color="#FFCE82" /> : null}
    </>
  )
}

// Low-rise blocks outside the campus. Leave the western branch plots and road sightlines clear.
const district = furniture();
const blocks = mulberry32(572);
for (const [x, z] of [
  [-23, -44], [-12, -46], [0, -45], [13, -46], [32, -43], [43, -45], [55, -43],
  [65, -16], [65, -5], [65, 6], [66, 17], [-65, -4], [-66, 7], [-65, 18],
]) {
  const floors = Math.abs(x) < 60 ? (x % 2 ? 1 : 2) : 2 + Math.floor(blocks() * 2);
  const height = floors * 2.9;
  const width = 7 + 2 * blocks();
  const wall = ["#8C9C9B", "#B3A693", "#8C979D", "#C1B7A9"][Math.floor(blocks() * 4)];
  box(district, [x, height / 2 - 1, z], [width, height + 2, 7], wall);
  box(district, [x, height, z], [width + 0.4, 0.25, 7.4], "#D1CFBE");
  box(district, [x - 1.4, height + 0.48, z - 1], [3.8, 0.94, 3], wall);
  box(district, [x, 2.47, z + 3.9], [width, 0.18, 1.25], blocks() < 0.5 ? "#7F4E3C" : "#354B55", [0.15, 0, 0]);
  box(district, [x, 0.12, z + 4.5], [width + 0.25, 0.28, 2.2], "#AEAB9D");
  for (const sign of [-1, 1]) {
    box(district, [x + sign * (width / 2 - 0.25), 1.22, z + 4.3], [0.16, 2.44, 0.16], wall);
    box(district, [x + sign * width * 0.23, height / 2, z + 3.59], [0.14, height, 0.12], wall);
  }
  for (let k = 0; k < floors; k++) {
    const y = k * 2.9 + 1.55;
    const pane = () => blocks() < 0.35 ? "#CB995D" : "#24364C";
    for (const side of [-1, 1]) {
      glow(district, [x + side * width * 0.23, y, z + 3.51], [width * 0.37, 1.4, 0.08], "#566C79", pane());
      glow(district, [x + side * width / 2, y, z], [0.08, 1.4, 5.5], "#546472", pane());
    }
    box(district, [x, y - 0.77, z + 3.58], [width, 0.17, 0.52], "#D7D1BD");
  }
}

/** True 3D procedural Sky Dome, glowing 3D Sun / cratered 3D Moon, drifting instanced clouds, twinkling stars & rolling hills. */
export function SkyDome({ day, animate }: { day: Daylight; animate: boolean }) {
  const horizon = useRef<Group>(null);
  const gl = useThree(state => state.gl);
  const skyline = useMemo(() => new Plane(new Vector3(0, 0, 1), ridgeDistance), []);
  useLayoutEffect(() => {
    // Bound the street geometry at the skyline without masking the sky shaders or their transparent glow.
    const original = gl.clippingPlanes;
    gl.clippingPlanes = [...original, skyline];
    return () => { gl.clippingPlanes = original; };
  }, [gl, skyline]);
  const backdropRef = useRef<Mesh>(null);
  const bodyGroupRef = useRef<Mesh>(null);
  const haloRef = useRef<Mesh>(null);
  const starsRef = useRef<Points>(null);
  const cloudsRef = useRef<InstancedMesh>(null);

  const skyMat = useMemo(
    () =>
      new ShaderMaterial({
        vertexShader: SKY_VERT,
        fragmentShader: SKY_FRAG,
        depthTest: true,
        depthWrite: true,
        fog: false,
        toneMapped: false,
        uniforms: {
          uZenith: { value: new Color(day.sky[0]) },
          uMid: { value: new Color(day.sky[1]) },
          uHorizon: { value: new Color(day.sky[2]) },
          uGroundMist: { value: new Color(day.fog) },
          uSunGlow: { value: new Color(day.sunGlow) },
          uBodyUv: { value: new Vector2(0.72, 0.82) },
          uAspect: { value: 1.6 },
          uHorizonY: { value: 0.46 },
          uTime: { value: 0 },
          uSunUp: { value: day.sunUp ? 1 : 0 },
          uStars: { value: day.stars },
        },
      }),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [],
  );

  // Memoize Fog once so re-renders never recreate THREE.Fog or trigger scene fog shader churn.
  const fog = useMemo(() => new Fog(day.fog, CAMPUS_DISTANCE + 22, CAMPUS_DISTANCE + 100), []);
  const moonMap = useMemo(() => buildMoonTexture(), []);

  const moonMat = useMemo(
    () =>
      new ShaderMaterial({
        vertexShader: MOON_VERT,
        fragmentShader: MOON_FRAG,
        depthTest: true,
        depthWrite: false,
        fog: false,
        toneMapped: false,
        uniforms: {
          uMoonMap: { value: moonMap },
          uMoonTint: { value: new Color(day.sunColor) },
          uSkyTint: { value: new Color(day.sky[1]) },
        },
      }),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [moonMap],
  );

  const sunMat = useMemo(
    () =>
      new ShaderMaterial({
        vertexShader: SUN_VERT,
        fragmentShader: SUN_FRAG,
        depthTest: true,
        depthWrite: false,
        fog: false,
        toneMapped: false,
        uniforms: {
          uCore: { value: new Color(day.sunColor) },
          uRim: { value: new Color(day.sunGlow) },
        },
      }),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [],
  );

  const haloMat = useMemo(
    () =>
      new ShaderMaterial({
        vertexShader: HALO_VERT,
        fragmentShader: HALO_FRAG,
        transparent: true,
        blending: AdditiveBlending,
        depthTest: true,
        depthWrite: false,
        fog: false,
        toneMapped: false,
        side: DoubleSide,
        uniforms: {
          uColor: { value: new Color(day.sunGlow) },
          uStrength: { value: day.sunUp ? 0.82 : 0.42 },
          uRays: { value: day.sunUp ? 1.0 : 0.0 },
        },
      }),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [],
  );

  const starGeom = useMemo(() => {
    const rand = mulberry32(8813);
    const count = 260;
    const pos = new Float32Array(count * 3);
    const sizes = new Float32Array(count);
    const phases = new Float32Array(count);
    const tints = new Float32Array(count * 3);
    const palette = [
      new Color("#FFFFFF"),
      new Color("#DCEBFF"),
      new Color("#FFF2D6"),
      new Color("#C4DFFF"),
      new Color("#FFE7BE"),
    ];
    for (let i = 0; i < count; i++) {
      // Normalized sky-canvas coordinates (-0.65..0.65 in X, 0.22..0.52 in Y) so stars sparkle cleanly across the visible upper night sky.
      pos[i * 3] = (rand() - 0.5) * 1.3;
      pos[i * 3 + 1] = 0.22 + rand() * 0.30;
      pos[i * 3 + 2] = 0;
      const bright = rand() > 0.82;
      sizes[i] = bright ? 4.2 + rand() * 2.6 : 1.9 + rand() * 1.8;
      phases[i] = rand();
      const c = palette[Math.floor(rand() * palette.length)];
      tints[i * 3] = c.r;
      tints[i * 3 + 1] = c.g;
      tints[i * 3 + 2] = c.b;
    }
    const g = new BufferGeometry();
    g.setAttribute("position", new BufferAttribute(pos, 3));
    g.setAttribute("aSize", new BufferAttribute(sizes, 1));
    g.setAttribute("aPhase", new BufferAttribute(phases, 1));
    g.setAttribute("aTint", new BufferAttribute(tints, 3));
    return g;
  }, []);

  const starMat = useMemo(
    () =>
      new ShaderMaterial({
        vertexShader: STAR_VERT,
        fragmentShader: STAR_FRAG,
        transparent: true,
        blending: AdditiveBlending,
        depthTest: true,
        depthWrite: false,
        fog: false,
        toneMapped: false,
        uniforms: {
          uTime: { value: 0 },
          uOpacity: { value: day.stars },
          uDpr: { value: Math.min(gl.getPixelRatio(), 2) },
        },
      }),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [gl],
  );

  const cloudData = useMemo(() => buildClouds(), []);
  const cloudMat = useMemo(
    () =>
      new ShaderMaterial({
        vertexShader: CLOUD_VERT,
        fragmentShader: CLOUD_FRAG,
        transparent: true,
        depthWrite: false,
        fog: false,
        uniforms: {
          uTop: { value: new Color(day.cloudTop) },
          uBottom: { value: new Color(day.cloudBottom) },
          uSunDir: { value: new Vector3(...day.key.at).normalize() },
          uSunColor: { value: new Color(day.sunGlow) },
          uOpacity: { value: day.sunUp ? 0.5 : 0.18 },
        },
      }),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [],
  );

  // Sync material uniforms and memoized Fog color whenever daylight changes (once per minute).
  useLayoutEffect(() => {
    fog.color.set(day.fog);
    skyMat.uniforms.uZenith.value.set(day.sky[0]);
    skyMat.uniforms.uMid.value.set(day.sky[1]);
    skyMat.uniforms.uHorizon.value.set(day.sky[2]);
    skyMat.uniforms.uGroundMist.value.set(day.fog);
    skyMat.uniforms.uSunGlow.value.set(day.sunGlow);
    skyMat.uniforms.uSunUp.value = day.sunUp ? 1 : 0;
    skyMat.uniforms.uStars.value = day.stars;

    moonMat.uniforms.uMoonTint.value.set(day.sunColor);
    moonMat.uniforms.uSkyTint.value.set(day.sky[1]);

    sunMat.uniforms.uCore.value.set(day.sunColor);
    sunMat.uniforms.uRim.value.set(day.sunGlow);

    haloMat.uniforms.uColor.value.set(day.sunGlow);
    haloMat.uniforms.uStrength.value = day.sunUp ? 0.85 : 0.44;
    haloMat.uniforms.uRays.value = day.sunUp ? 1.0 : 0.0;

    starMat.uniforms.uOpacity.value = day.stars;

    cloudMat.uniforms.uTop.value.set(day.cloudTop);
    cloudMat.uniforms.uBottom.value.set(day.cloudBottom);
    cloudMat.uniforms.uSunDir.value.set(...day.key.at).normalize();
    cloudMat.uniforms.uSunColor.value.set(day.sunGlow);
    cloudMat.uniforms.uOpacity.value = day.sunUp ? 0.5 : 0.18;
  }, [day, fog, skyMat, moonMat, sunMat, haloMat, starMat, cloudMat]);

  useEffect(
    () => () => {
      skyMat.dispose();
      moonMat.dispose();
      moonMap.dispose();
      sunMat.dispose();
      haloMat.dispose();
      starMat.dispose();
      starGeom.dispose();
      cloudMat.dispose();
    },
    [skyMat, moonMat, moonMap, sunMat, haloMat, starMat, starGeom, cloudMat],
  );

  const cloudPose = useMemo(() => new Object3D(), []);
  const cloudDrift = useRef(0);
  const timeRef = useRef(0);
  const forward = useMemo(() => new Vector3(), []);
  const right = useMemo(() => new Vector3(), []);
  const up = useMemo(() => new Vector3(), []);
  const center = useMemo(() => new Vector3(), []);
  const bodyPos = useMemo(() => new Vector3(), []);
  const lastCam = useRef<number[] | null>(null);

  // Initialize cloud transforms synchronously so the very first frame (including reduced-motion) shows all 3D clouds.
  const updateClouds = useMemo(
    () => (drift: number) => {
      const batch = cloudsRef.current;
      if (!batch) return;
      const { clusters, puffs } = cloudData;
      for (let i = 0; i < puffs.length; i++) {
        const p = puffs[i];
        const c = clusters[p.cluster];
        const wrappedX = ((((c.x + drift * c.speed + 82) % 164) + 164) % 164) - 82;
        const z = c.z * 0.5 - 43;
        cloudPose.position.set(wrappedX + p.ox, c.y + p.oy + 10, z + p.oz);
        cloudPose.scale.set(p.sx, p.sy, p.sz);
        cloudPose.rotation.set(0, p.cluster * 0.5, 0);
        cloudPose.updateMatrix();
        batch.setMatrixAt(i, cloudPose.matrix);
      }
      batch.instanceMatrix.needsUpdate = true;
    },
    [cloudData, cloudPose],
  );

  useLayoutEffect(() => {
    updateClouds(cloudDrift.current);
  }, [updateClouds]);

  useFrame(({ camera, gl: renderer }, delta) => {
    if (animate) {
      const dt = Math.min(delta, 0.1);
      timeRef.current += dt;
      cloudDrift.current += dt;
      updateClouds(cloudDrift.current);
      skyMat.uniforms.uTime.value = timeRef.current;
      starMat.uniforms.uTime.value = timeRef.current;
    }

    if (!(camera instanceof OrthographicCamera)) return;

    const dpr = Math.min(renderer.getPixelRatio(), 2);
    if (starMat.uniforms.uDpr.value !== dpr) starMat.uniforms.uDpr.value = dpr;

    const w = (camera.right - camera.left) / camera.zoom;
    const h = (camera.top - camera.bottom) / camera.zoom;
    const shiftX = camera.view?.enabled ? camera.view.offsetX / camera.zoom : 0;
    const shiftY = camera.view?.enabled ? -camera.view.offsetY / camera.zoom : 0;

    // Skip sky dome, celestial body & star transform updates when camera and sun/moon state have not changed.
    const nextCam = [
      camera.position.x, camera.position.y, camera.position.z,
      camera.quaternion.x, camera.quaternion.y, camera.quaternion.z, camera.quaternion.w,
      w, h, shiftX, shiftY, day.arc, day.elevation, day.sunUp ? 1 : 0, day.stars > 0.01 ? 1 : 0,
    ];
    const prev = lastCam.current;
    if (prev && prev.every((v, i) => v === nextCam[i])) return;
    lastCam.current = nextCam;

    camera.getWorldDirection(forward);
    right.setFromMatrixColumn(camera.matrixWorld, 0).normalize();
    up.setFromMatrixColumn(camera.matrixWorld, 1).normalize();

    const aspect = w / Math.max(0.001, h);

    // Camera polar & azimuth drive true 3D sky parallax when orbiting or tilting.
    const camPolar = Math.acos(Math.max(-1, Math.min(1, -forward.y)));
    const camAzimuth = Math.atan2(-forward.x, -forward.z);
    // Meet the ground behind the ridge at every tilt. The orthographic sky masks only the far side of the map.
    if (horizon.current) horizon.current.rotation.y = camAzimuth;
    skyline.normal.set(-forward.x, 0, -forward.z).normalize();
    const origin = -camera.position.dot(forward);
    const depth = Math.sin(camPolar);
    const farDist = origin + ridgeDistance * depth;
    fog.near = origin + hazeStart * depth;
    fog.far = origin + (ridgeFoot + 6) * depth;

    // Place the sky dome backdrop plane cleanly at the back of the frustum.
    center
      .copy(camera.position)
      .addScaledVector(forward, farDist)
      .addScaledVector(right, shiftX)
      .addScaledVector(up, shiftY);

    const pad = 1.24;
    if (backdropRef.current) {
      backdropRef.current.position.copy(center);
      backdropRef.current.quaternion.copy(camera.quaternion);
      backdropRef.current.scale.set(w * pad, h * pad, 1);
    }

    // Position the 3D Sun / 3D Moon clearly in the unobstructed upper sky band (below topbar, cleanly above rolling hills).
    const rawU = 0.82 - day.arc * 0.58 + (day.sunUp ? Math.sin(day.arc * Math.PI) * 0.14 : 0.06);
    const azShift = (camAzimuth - 0.235) * 0.16;
    const bodyU = Math.max(0.12, Math.min(0.88, rawU - azShift));
    const bodyV = Math.max(0.80, Math.min(0.89, 0.835 + day.elevation * 0.04 + (0.98 - camPolar) * 0.12));

    // Convert viewport UV (0..1) into the padded sky backdrop UV space for seamless shader Mie scatter alignment.
    skyMat.uniforms.uBodyUv.value.set((bodyU - 0.5) / pad + 0.5, (bodyV - 0.5) / pad + 0.5);
    skyMat.uniforms.uAspect.value = aspect;
    // Project the foot of the hills into the padded sky texture so the haze meets the streets as we pan.
    skyMat.uniforms.uHorizonY.value = Math.min(0.83, 0.5 + (ridgeFoot * Math.cos(camPolar) - camera.position.dot(up) - shiftY) / (pad * h));

    const bx = (bodyU - 0.5) * w;
    const by = (bodyV - 0.5) * h;
    bodyPos
      .copy(camera.position)
      .addScaledVector(forward, farDist - 8)
      .addScaledVector(right, shiftX + bx)
      .addScaledVector(up, shiftY + by);

    const bodyRadius = h * (day.sunUp ? 0.025 : 0.032);
    if (bodyGroupRef.current) {
      bodyGroupRef.current.position.copy(bodyPos);
      bodyGroupRef.current.quaternion.copy(camera.quaternion);
      bodyGroupRef.current.scale.setScalar(bodyRadius);
    }
    if (haloRef.current) {
      haloRef.current.position
        .copy(camera.position)
        .addScaledVector(forward, farDist - 6)
        .addScaledVector(right, shiftX + bx)
        .addScaledVector(up, shiftY + by);
      haloRef.current.quaternion.copy(camera.quaternion);
      const haloSize = bodyRadius * (day.sunUp ? 11.5 : 7.8);
      haloRef.current.scale.set(haloSize, haloSize, 1);
    }

    if (starsRef.current) {
      starsRef.current.position
        .copy(camera.position)
        .addScaledVector(forward, farDist - 1)
        .addScaledVector(right, shiftX - azShift * w * 0.65)
        .addScaledVector(up, shiftY + (0.98 - camPolar) * h * 0.12);
      starsRef.current.quaternion.copy(camera.quaternion);
      starsRef.current.scale.set(w * 1.15, h, 1);
    }
  });

  return (
    <>
      <primitive object={fog} attach="fog" />

      {/* Full-viewport 3D atmospheric sky gradient + Mie scattering + cirrus wisps */}
      <mesh ref={backdropRef} renderOrder={-1000} frustumCulled={false}>
        <planeGeometry args={[1, 1]} />
        <primitive object={skyMat} attach="material" />
      </mesh>

      {/* Twinkling 3D starfield visible at dusk and night */}
      {day.stars > 0.01 ? (
        <points ref={starsRef} geometry={starGeom} renderOrder={-996} frustumCulled={false}>
          <primitive object={starMat} attach="material" />
        </points>
      ) : null}

      {/* Soft volumetric Mie corona / lunar atmospheric halo */}
      <mesh ref={haloRef} renderOrder={-994} frustumCulled={false}>
        <planeGeometry args={[1, 1]} />
        <primitive object={haloMat} attach="material" />
      </mesh>

      {/* Real 3D Sun sphere or procedurally shaded cratered 3D Moon sphere */}
      <mesh ref={bodyGroupRef} renderOrder={-992} frustumCulled={false}>
        <sphereGeometry args={[1, 32, 32]} />
        <primitive object={day.sunUp ? sunMat : moonMat} attach="material" />
      </mesh>

      {/* Keep the distant hills and clouds on the horizon when the viewer turns around the fixed city. */}
      <group ref={horizon}>
        <instancedMesh
          ref={cloudsRef}
          args={[undefined, undefined, cloudData.puffs.length]}
          frustumCulled={false}
          renderOrder={-20}
        >
          <icosahedronGeometry args={[1, 1]} />
          <primitive object={cloudMat} attach="material" />
        </instancedMesh>
        <RollingHorizon day={day} />
      </group>
      <FurnitureBatch parts={district} night={day.lightsOn} windows shadows />
    </>
  );
}
