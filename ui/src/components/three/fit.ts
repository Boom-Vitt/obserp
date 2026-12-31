import { Vector3 } from "three";
import type { Vec3 } from "../../lib/office-world";

/** From the camera's aim point towards the camera: a three-quarter view from the front right. */
export const VIEW_DIRECTION = new Vector3(13.5, 17.5, 33.3).normalize();
/** How far round to the right the view may turn on a canvas held upright. */
export const PORTRAIT_AZIMUTH = 1.4;
/** How far the camera sits from its aim point; orthographic, so this only keeps the scene between near and far. */
export const VIEW_DISTANCE = 90;
// Keep the foreground in front of the near plane even when looking across the district at minimum zoom.
// Moving an orthographic camera along its view axis leaves the framing unchanged.
export const CAMPUS_DISTANCE = 1024;
export const MAX_POLAR_ANGLE = 1.32;
export const PAN_MIN = new Vector3(-40, -6, -32);
export const PAN_MAX = new Vector3(44, 22, 24);

/** Project the furthest viewport corner onto the ground, including the area under the HUD. */
export function minimumHomeZoom(width: number, height: number, view: { zoom: number; offsetX: number; offsetY: number }) {
  const normal = view.zoom * 0.7;
  const across = width / 2 + Math.abs(view.offsetX);
  const along = (height / 2 + Math.abs(view.offsetY)) / Math.cos(MAX_POLAR_ANGLE);
  // Reserve the reach of a pan plus the horizontal projection of the highest orbit target.
  const margin = Math.hypot(PAN_MAX.x, PAN_MIN.z) + PAN_MAX.y * Math.tan(MAX_POLAR_ANGLE);
  return Math.max(normal, Math.hypot(across, along) / (CAMPUS_DISTANCE - margin));
}

/** A box standing on its floor: `at` is the centre of its base. */
export type Footprint = { at: Vec3; size: Vec3 };
export type FitArea = { left: number; top: number; right: number; bottom: number };

export function nextSceneDpr(current: number, fps: number) {
  if (fps >= 24 || current <= 1) return current;
  return current > 1.25 ? 1.25 : 1;
}

const WORLD_UP = new Vector3(0, 1, 0);

/** The screen axes of an orthographic camera looking along -direction with the world up kept up. */
export function screenAxes(direction: Vector3) {
  const forward = direction.clone().negate();
  const right = new Vector3().crossVectors(forward, WORLD_UP).normalize();
  const up = new Vector3().crossVectors(right, forward).normalize();
  return { right, up };
}

/**
 * Where to aim an orthographic camera and how far to zoom so the boxes fill at most `fill` of a
 * w x h pixel view. The aim point sits at the boxes' mid height, so turning the view pivots around
 * the building instead of a point in the air.
 */
export function fitBoxes(boxes: Footprint[], w: number, h: number, direction = VIEW_DIRECTION, fill = 0.9) {
  const { right, up } = screenAxes(direction);
  let x0 = Infinity;
  let x1 = -Infinity;
  let y0 = Infinity;
  let y1 = -Infinity;
  let low = Infinity;
  let high = -Infinity;
  const corner = new Vector3();
  for (const { at, size } of boxes) {
    low = Math.min(low, at[1]);
    high = Math.max(high, at[1] + size[1]);
    for (const sx of [-0.5, 0.5]) {
      for (const sy of [0, 1]) {
        for (const sz of [-0.5, 0.5]) {
          corner.set(at[0] + sx * size[0], at[1] + sy * size[1], at[2] + sz * size[2]);
          const x = corner.dot(right);
          const y = corner.dot(up);
          x0 = Math.min(x0, x);
          x1 = Math.max(x1, x);
          y0 = Math.min(y0, y);
          y1 = Math.max(y1, y);
        }
      }
    }
  }
  const zoom = Math.min((Math.max(1, w) * fill) / (x1 - x0), (Math.max(1, h) * fill) / (y1 - y0));
  const target = right.multiplyScalar((x0 + x1) / 2).add(up.multiplyScalar((y0 + y1) / 2));
  // Sliding along the view direction keeps the boxes centred on screen.
  target.addScaledVector(direction, ((low + high) / 2 - target.y) / direction.y);
  return { target, zoom };
}
