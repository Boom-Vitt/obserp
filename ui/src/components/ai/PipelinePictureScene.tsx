import { useLayoutEffect, useMemo, useSyncExternalStore } from "react";
import { Canvas, useThree } from "@react-three/fiber";
import { Vector3 } from "three";
import { sceneFrameLoop, type DisplayFailure } from "../../lib/display-mode";
import type { Daylight } from "../three/daylight";
import { VIEW_DIRECTION, VIEW_DISTANCE, screenAxes } from "../three/fit";
import { SceneLifecycle, subscribeMotion, subscribeVisible } from "../three/lifecycle";
import { C, FurnitureBatch, box, furniture, glow, type Furniture, type Vec3 } from "../three/office/furniture";
import { Ground, Lights, Trails } from "../three/shared/campus";
import { H } from "../three/shared/palette";
import { FLOW_SPEED } from "../three/shared/flows";
import { Movers, type Mover } from "../three/shared/Movers";
import { HEIGHT, OUTPUTS, SOURCES, STAGES, ZOOM, type Layout } from "./pipelinePicture";

const AXES = screenAxes(VIEW_DIRECTION);

/** The point `lift` metres above the ground that the scene's camera (aimed at the origin, zoomed to ZOOM) shows at
 * pixel (x, y) of a width x height canvas. Moving along the view direction keeps a point on the same pixel. */
export function toGround(x: number, y: number, width: number, height: number, lift = 0): Vec3 {
  const p = new Vector3()
    .addScaledVector(AXES.right, (x - width / 2) / ZOOM)
    .addScaledVector(AXES.up, (height / 2 - y) / ZOOM);
  p.addScaledVector(VIEW_DIRECTION, (lift - p.y) / VIEW_DIRECTION.y);
  return [p.x, p.y, p.z];
}

type Kind = "source" | "locked" | "stage" | "output";
/** Footprint and height in metres, walls, roof cap, and the front window's day and night colours. */
const HOUSE: Record<Kind, { size: Vec3; walls: string; cap: string; front: [string, string] }> = {
  source: { size: [1.5, 1.5, 1.7], walls: H.white, cap: H.tile, front: [H.glass, H.lit] },
  locked: { size: [1.5, 1.5, 1.7], walls: H.shade, cap: H.frame, front: [H.vermilion, H.vermilion] },
  stage: { size: [1.8, 1.5, 2.0], walls: H.white, cap: H.teal, front: [H.tealGlass, H.litWarm] },
  output: { size: [1.6, 1.5, 1.8], walls: H.white, cap: H.wood, front: [H.tealGlass, H.lit] },
};

/** A small block: a slab, white walls, a cap, and a lit front window (a red
 * gate on a locked store). Centred on `at`, which sits on the pixel of its label's anchor. */
function house(p: Furniture, at: Vec3, kind: Kind) {
  const { size: [w, d, h], walls, cap, front } = HOUSE[kind];
  const [x, y, z] = at;
  const floor = y - h / 2;
  box(p, [x, floor + 0.08, z], [w + 0.3, 0.16, d + 0.3], H.slab);
  box(p, [x, floor + 0.16 + (h - 0.36) / 2, z], [w, h - 0.36, d], walls);
  box(p, [x, floor + h - 0.1, z], [w + 0.12, 0.2, d + 0.12], cap);
  glow(p, [x, floor + h * 0.55, z + d / 2 + 0.03], [w * 0.62, h * 0.4, 0.06], front[0], front[1]);
}

/** Aims the orthographic camera at the origin once, so `toGround` puts every block on its label's pixel. */
function Aim() {
  const camera = useThree((state) => state.camera);
  const invalidate = useThree((state) => state.invalidate);
  useLayoutEffect(() => {
    camera.lookAt(0, 0, 0);
    camera.updateProjectionMatrix();
    invalidate();
  }, [camera, invalidate]);
  return null;
}

/** The pipeline as a row of blocks on open ground, under the light for the hour: stores on
 * the left, stages down the middle, what it makes on the right, joined by teal paths. Only the paths the
 * latest run travelled carry moving records. Lazy loaded; the labels are HTML pills over it. */
export default function PipelinePictureScene({
  layout,
  width,
  height,
  locked,
  live,
  day,
  onFail,
}: {
  layout: Layout;
  width: number;
  height: number;
  locked: ReadonlySet<string>;
  live: ReadonlySet<string>;
  day: Daylight;
  onFail: (reason: DisplayFailure) => void;
}) {
  const active = useSyncExternalStore(subscribeVisible, () => document.visibilityState === "visible", () => false);
  const reduced = useSyncExternalStore(subscribeMotion, () => window.matchMedia("(prefers-reduced-motion: reduce)").matches, () => false);
  const night = day.lightsOn;
  const lockedKey = [...locked].sort().join();
  const liveKey = [...live].sort().join();

  const { parts, trails, movers } = useMemo(() => {
    const lockedIds = new Set(lockedKey.split(","));
    const liveIds = new Set(liveKey.split(","));
    const parts = furniture();
    const ground = (point: [number, number], lift = 0) => toGround(point[0], point[1], width, height, lift);
    const place = (ids: readonly { id: string }[], kind: (id: string) => Kind) =>
      ids.forEach(({ id }) => {
        const k = kind(id);
        house(parts, ground(layout.anchors[id], HOUSE[k].size[2] / 2), k);
      });
    place(SOURCES, (id) => (lockedIds.has(id) ? "locked" : "source"));
    place(STAGES, () => "stage");
    place(OUTPUTS, () => "output");

    // A locked store's path is not drawn: nothing leaves it.
    const drawn = layout.paths.filter(({ id }) => !(id.startsWith("src:") && lockedIds.has(id.slice(4))));
    const trails = drawn.map(({ points }) => points.map((point) => ground(point, 0.05)));
    const movers: Mover[] = [];
    drawn.forEach(({ id }, k) => {
      if (!liveIds.has(id)) return;
      const path = trails[k].map(([x, , z]): Vec3 => [x, 0.45, z]);
      const length = path.slice(1).reduce((sum, to, i) => sum + Math.hypot(to[0] - path[i][0], to[2] - path[i][2]), 0);
      const count = Math.max(1, Math.round(length / 8));
      const paper = id.startsWith("src:");
      for (let i = 0; i < count; i++)
        movers.push({ path, offset: (i * length) / count, color: paper ? "#FFFFFF" : C.screen, size: paper ? [0.6, 0.45, 0.06] : [0.6, 0.45, 0.07] });
    });
    return { parts, trails, movers };
  }, [layout, width, height, lockedKey, liveKey]);

  // Nothing moving means nothing to redraw: the canvas then renders on demand like the reduced-motion scene.
  const still = reduced || movers.length === 0;
  // The ground and the sun's shadow box are sized for the desktop picture; the taller phone picture stretches the
  // ground to fill it and goes without shadows, which would fall only on its middle rows.
  const stretch = Math.max(1, height / HEIGHT);
  const shadows = stretch === 1;
  return (
    <Canvas
      orthographic
      camera={{ position: VIEW_DIRECTION.clone().multiplyScalar(VIEW_DISTANCE).toArray(), near: 0.1, far: 300, zoom: ZOOM }}
      frameloop={sceneFrameLoop(active, still)}
      dpr={[1, 1.5]}
      shadows={shadows}
      gl={{ alpha: true, antialias: true, powerPreference: "low-power" }}
      onCreated={({ gl }) => gl.setClearColor("#0B1222", 0)}
      onError={() => onFail("webgl-unavailable")}
    >
      <SceneLifecycle active={active} still={still} onFail={onFail} />
      <Aim />
      <Lights day={day} />
      <group scale={stretch}>
        <Ground color={day.ground} />
      </group>
      <FurnitureBatch parts={parts} night={night} shadows={shadows} windows />
      {/* The ground is see-through too and would otherwise sort over the paths it lies under. */}
      <group renderOrder={1}>
        <Trails paths={trails} night={night} />
      </group>
      <Movers items={movers} animate={!still} speed={FLOW_SPEED} glow={night ? 0.35 : 0} />
    </Canvas>
  );
}
