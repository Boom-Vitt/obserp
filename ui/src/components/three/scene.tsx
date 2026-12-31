import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
  type ComponentRef,
  type RefObject,
} from "react";
import { Canvas, useFrame, useThree, type ThreeEvent } from "@react-three/fiber";
import { OrbitControls } from "@react-three/drei";
import { ACESFilmicToneMapping, OrthographicCamera, Vector3, type WebGLRenderer } from "three";
import { sceneFrameLoop, type DisplayFailure } from "../../lib/display-mode";
import { isNativeMobileShell } from "../../lib/platform";
import { SceneLifecycle, subscribeMotion, subscribeVisible } from "./lifecycle";
import { useI18n } from "../../lib/i18n";
import { OFFICE_ZONES, type DepartmentId, type OfficeZoneId, type Vec3, type ViewInset } from "../../lib/office-world";
import type { BranchView } from "../OrganizationBranches";
import { CanvasLabel } from "./canvas-label";
import { campusDaylight } from "./daylight";
import { SOURCES, activity, describeFigure, figuresOf, sceneFacts, useFlows, useScene, useZoneFigures, type FigureId } from "./figures";
import {
  CAMPUS_DISTANCE, MAX_POLAR_ANGLE, PAN_MAX, PAN_MIN, PORTRAIT_AZIMUTH, VIEW_DIRECTION,
  fitBoxes, minimumHomeZoom, type FitArea,
} from "./fit";
import { layoutCard, layoutLabels, nearestPoint, outlinePath, type Rect } from "./label-layout";
import { Company } from "./company/Company";
import { COMPANY_BUILDINGS, COMPANY_VIEW, PHONE_TURN, fitCompany } from "./company/build";
import { Branches, BranchPicker, otherBranches } from "./shared/Branches";
/** Zones in label and Tab order: the owner's list, top to bottom. */
export const SCENE_ZONES: DepartmentId[] = [
  "accounting",
  "clinic",
  "inventory",
  "purchasing",
  "people",
  "crm",
  "documents",
  "projects",
  "assistant",
  "factory",
  "settings",
];

// Keep the cap across scene remounts, including the 2D toggle, until the app is reloaded.
let sessionDprLimit = 1.5;
const SLAB = 0.15;
/** Where each label hangs: over its building's roof line, or over the open front of a department that shares a building. */
const anchorOf = (id: DepartmentId): { at: Vec3; align: -1 | 0 | 1; hang: -1 | 0 | 1 } => {
  const plot = COMPANY_BUILDINGS[id];
  if (plot) return { at: [plot.at[0], plot.size[1] - 0.8, plot.at[2]], align: 0, hang: -1 };
  const { at, size } = OFFICE_ZONES[id];
  return { at: [at[0], at[1] + size[1], at[2] + size[2] / 2], align: 0, hang: -1 };
};
const NO_INSET: ViewInset = { top: 0, right: 0, bottom: 0 };

/** With a module open: fly from wherever the camera is to the zone's room, beside the panel. */
function CameraRig({
  zone,
  animate,
  settledRef,
  onSettled,
  inset,
}: {
  zone: OfficeZoneId;
  animate: boolean;
  settledRef: RefObject<boolean>;
  onSettled: (settled: boolean) => void;
  inset: ViewInset;
}) {
  const invalidate = useThree((state) => state.invalidate);
  const { width, height } = useThree((state) => state.size);
  const focus = useRef<Vector3 | null>(null);
  const offset = useRef<{ x: number; y: number } | null>(null);
  const position = useRef(new Vector3());
  const goal = useMemo(() => {
    const view = { w: Math.max(1, width - inset.right), h: Math.max(1, height - inset.top - inset.bottom) };
    const { at, size } = OFFICE_ZONES[zone];
    return zone === "overview"
      ? fitCompany(width, height, { left: 0, top: inset.top, right: width - inset.right, bottom: height - inset.bottom })
      : { ...fitBoxes([{ at, size }], view.w, view.h, COMPANY_VIEW, 0.78), direction: COMPANY_VIEW };
  }, [zone, width, height, inset.right, inset.top, inset.bottom]);

  useLayoutEffect(() => {
    settledRef.current = false;
    onSettled(false);
    invalidate();
  }, [goal, animate, invalidate, settledRef, onSettled]);

  useFrame(({ camera }, delta) => {
    if (settledRef.current || !(camera instanceof OrthographicCamera)) return;
    const blend = !animate ? 1 : 1 - Math.exp(-Math.min(delta, 0.1) * 4.8);
    const toX = inset.right / 2;
    const toY = (inset.bottom - inset.top) / 2;
    const o = (offset.current ??= camera.view?.enabled ? { x: camera.view.offsetX, y: camera.view.offsetY } : { x: toX, y: toY });
    o.x += (toX - o.x) * blend;
    o.y += (toY - o.y) * blend;
    // Start from where the home view was looking, so the flight turns and zooms instead of cutting.
    const from = (focus.current ??= camera.position.clone().addScaledVector(camera.getWorldDirection(new Vector3()), CAMPUS_DISTANCE));
    from.lerp(goal.target, blend);
    position.current.copy(goal.target).addScaledVector(goal.direction, CAMPUS_DISTANCE);
    camera.position.lerp(position.current, blend);
    camera.zoom += (goal.zoom - camera.zoom) * blend;
    const done =
      camera.position.distanceTo(position.current) < 0.035 &&
      from.distanceTo(goal.target) < 0.035 &&
      Math.abs(camera.zoom - goal.zoom) < 0.025 &&
      Math.abs(o.x - toX) < 0.5 &&
      Math.abs(o.y - toY) < 0.5;
    if (done) {
      o.x = toX;
      o.y = toY;
      from.copy(goal.target);
      camera.position.copy(position.current);
      camera.zoom = goal.zoom;
    }
    camera.setViewOffset(width, height, o.x, o.y, width, height);
    camera.lookAt(from);
    camera.updateProjectionMatrix();
    if (done) {
      settledRef.current = true;
      onSettled(true);
    }
  });
  return null;
}

type HomeView = { position: Vector3; target: Vector3; zoom: number };
/** The home view the user turned or zoomed to, kept while the app stays open; a launch starts without it. */
let sessionView: HomeView | null = null;

/** Native shells fire this when a running window is shown again (Dock click, second launch). */
export const APP_SHOWN_EVENT = "obserp:app-shown";
// Also while a module panel is open: going home afterwards starts on the whole campus.
window.addEventListener(APP_SHOWN_EVENT, () => {
  sessionView = null;
});

/** The home: starts on the whole campus, then drag to turn, right-drag to pan, scroll or pinch to zoom. */
const CAMERA_ACTIONS = [
  { en: "Fit view", th: "ดูทั้งหมด", key: "f", kind: "fit" },
  { en: "Zoom in", th: "ขยาย", key: "+", kind: "zoom", factor: 1.25 },
  { en: "Zoom out", th: "ย่อ", key: "-", kind: "zoom", factor: 0.8 },
  { en: "Rotate left", th: "หมุนซ้าย", key: "ArrowLeft", kind: "orbit", angle: -0.16, axis: "azimuth" },
  { en: "Rotate right", th: "หมุนขวา", key: "ArrowRight", kind: "orbit", angle: 0.16, axis: "azimuth" },
  { en: "Tilt up", th: "เงยขึ้น", key: "ArrowUp", kind: "orbit", angle: 0.12, axis: "polar" },
  { en: "Tilt down", th: "ก้มลง", key: "ArrowDown", kind: "orbit", angle: -0.12, axis: "polar" },
  { en: "Pan left", th: "เลื่อนไปซ้าย", key: "Shift+ArrowLeft", kind: "pan", x: -1, y: 0 }, // gitleaks:allow
  { en: "Pan right", th: "เลื่อนไปขวา", key: "Shift+ArrowRight", kind: "pan", x: 1, y: 0 },
  { en: "Pan up", th: "เลื่อนขึ้น", key: "Shift+ArrowUp", kind: "pan", x: 0, y: 1 }, // gitleaks:allow
  { en: "Pan down", th: "เลื่อนลง", key: "Shift+ArrowDown", kind: "pan", x: 0, y: -1 }, // gitleaks:allow
] as const;
type CameraAction = (typeof CAMERA_ACTIONS)[number];

function InteractiveCamera({ inset, area, actionRef, still }: {
  inset: ViewInset;
  area: FitArea | null;
  actionRef: RefObject<((action: CameraAction) => void) | null>;
  still: boolean;
}) {
  const camera = useThree((state) => state.camera);
  const invalidate = useThree((state) => state.invalidate);
  const { width, height } = useThree((state) => state.size);
  const controls = useRef<ComponentRef<typeof OrbitControls>>(null);
  const touched = useRef(false);
  const { top, right, bottom } = inset;
  const whole = useMemo(() => fitCompany(
    width, height, area ?? { left: 0, top, right: width - right, bottom: height - bottom },
  ), [width, height, area, top, right, bottom]);

  const frame = useCallback(() => {
    if (!(camera instanceof OrthographicCamera)) return;
    camera.setViewOffset(width, height, whole.offsetX, whole.offsetY, width, height);
    const orbit = controls.current;
    if (orbit) {
      orbit.minZoom = minimumHomeZoom(width, height, whole);
      orbit.maxZoom = Math.max(orbit.minZoom, whole.zoom * 7);
    }
  }, [camera, width, height, whole]);

  const fit = useCallback(() => {
    if (!(camera instanceof OrthographicCamera)) return;
    frame();
    const { target, zoom, direction } = whole;
    camera.position.copy(target).addScaledVector(direction, CAMPUS_DISTANCE);
    camera.zoom = Math.max(zoom, controls.current?.minZoom ?? 0);
    camera.lookAt(target);
    camera.updateProjectionMatrix();
    controls.current?.target.copy(target);
    controls.current?.update();
    touched.current = false;
    invalidate();
  }, [camera, frame, whole, invalidate]);

  useLayoutEffect(() => {
    const saved = sessionView;
    sessionView = null;
    // The view the user left, restored on the way home, stays theirs when the free area settles or the window resizes.
    const orbit = controls.current;
    if ((saved || touched.current) && camera instanceof OrthographicCamera && orbit) {
      frame();
      if (saved) {
        camera.position.copy(saved.position);
        camera.zoom = saved.zoom;
        orbit.target.copy(saved.target);
      }
      camera.zoom = Math.max(orbit.minZoom, Math.min(orbit.maxZoom, camera.zoom));
      camera.updateProjectionMatrix();
      orbit.update();
      touched.current = true;
      invalidate();
      return;
    }
    fit();
  }, [fit, frame, camera, invalidate]);

  useEffect(() => {
    window.addEventListener(APP_SHOWN_EVENT, fit);
    return () => window.removeEventListener(APP_SHOWN_EVENT, fit);
  }, [fit]);

  // A layout cleanup: a passive one runs after React has let go of the controls, and saved nothing.
  useLayoutEffect(
    () => () => {
      const orbit = controls.current;
      sessionView = touched.current && orbit && camera instanceof OrthographicCamera
        ? { position: camera.position.clone(), target: orbit.target.clone(), zoom: camera.zoom }
        : null;
    },
    [camera],
  );

  const keepInGrounds = useCallback(() => {
    const orbit = controls.current;
    if (!orbit) return;
    const inside = orbit.target.clone().clamp(PAN_MIN, PAN_MAX);
    if (!inside.equals(orbit.target)) {
      const back = inside.sub(orbit.target);
      orbit.target.add(back);
      camera.position.add(back);
    }
  }, [camera]);

  useLayoutEffect(() => {
    actionRef.current = (action) => {
      const orbit = controls.current;
      if (!orbit || !(camera instanceof OrthographicCamera)) return;
      if (action.kind === "fit") {
        fit();
        return;
      }
      touched.current = true;
      if (action.kind === "zoom") {
        camera.zoom = Math.max(orbit.minZoom, Math.min(orbit.maxZoom, camera.zoom * action.factor));
        camera.updateProjectionMatrix();
      } else if (action.kind === "orbit") {
        if (action.axis === "azimuth") orbit.setAzimuthalAngle(orbit.getAzimuthalAngle() + action.angle);
        else orbit.setPolarAngle(orbit.getPolarAngle() + action.angle);
      } else {
        const step = 48 / camera.zoom;
        const shift = new Vector3().setFromMatrixColumn(camera.matrixWorld, 0).multiplyScalar(action.x * step)
          .addScaledVector(new Vector3().setFromMatrixColumn(camera.matrixWorld, 1), action.y * step);
        orbit.target.add(shift);
        camera.position.add(shift);
        keepInGrounds();
      }
      orbit.update();
      invalidate();
    };
    return () => { actionRef.current = null; };
  }, [actionRef, camera, fit, invalidate, keepInGrounds]);

  return (
    <OrbitControls
      ref={controls}
      makeDefault
      enableDamping={!still}
      dampingFactor={0.085}
      enablePan
      screenSpacePanning
      minPolarAngle={0.62}
      maxPolarAngle={MAX_POLAR_ANGLE}
      minAzimuthAngle={PHONE_TURN}
      // Upright, the launch view looks along the long side, past the wide-screen limit.
      maxAzimuthAngle={height > width ? PORTRAIT_AZIMUTH : 0.98}
      onStart={() => {
        touched.current = true;
      }}
      onChange={keepInGrounds}
    />
  );
}

/** Measure DOM in its own CSS pixels, including when browser zoom scales the canvas on screen. */
function useZoneMeasurements(layer: RefObject<HTMLDivElement | null>, onFitArea: (area: FitArea) => void) {
  const invalidate = useThree((state) => state.invalidate);
  const measured = useRef<{
    width: number;
    height: number;
    area: FitArea;
    avoid: Rect[];
    labels: { button: HTMLElement; line?: SVGLineElement; w: number; h: number }[];
    veil: SVGPathElement | null;
  } | null>(null);

  useLayoutEffect(() => {
    const root = layer.current;
    const shell = root?.closest(".cl-shell");
    if (!root || !shell) return;
    const buttons = Array.from(root.querySelectorAll<HTMLElement>("[data-zone]"));
    const lines = root.querySelectorAll<SVGLineElement>("line[data-for]");
    const veil = root.querySelector<SVGPathElement>("path.cl-zone-dim");
    const header = shell.querySelector(".cl-world-topbar");
    const hud = shell.querySelector(".cl-world-home-wrap");
    const back = shell.querySelector(".cl-world-back.is-floating");
    const cameraMenu = root.querySelector("summary");
    const viewport = window.visualViewport;
    const measure = () => {
      const { offsetWidth: width, offsetHeight: height } = root;
      if (!width || !height) return;
      const box = root.getBoundingClientRect();
      const scaleX = box.width / width;
      const scaleY = box.height / height;
      if (!scaleX || !scaleY) return;
      const localX = (x: number) => (x - box.left) / scaleX;
      const localY = (y: number) => (y - box.top) / scaleY;
      const style = getComputedStyle(root);
      const free = {
        left: Math.ceil(parseFloat(style.paddingLeft)) + 8,
        right: Math.floor(width - parseFloat(style.paddingRight)) - 8,
        top: Math.ceil(Math.max(parseFloat(style.paddingTop), localY(header?.getBoundingClientRect().bottom ?? box.top))) + 8,
        bottom: Math.floor(Math.min(height - parseFloat(style.paddingBottom), localY(hud?.getBoundingClientRect().top ?? box.bottom))) - 8,
      };
      // The software keyboard can shrink the visual viewport. Keep the scene framed in the layout viewport.
      onFitArea(free);
      const area = {
        left: Math.max(free.left, Math.ceil(localX(viewport?.offsetLeft ?? 0)) + 8),
        right: Math.min(free.right, Math.floor(localX(viewport ? viewport.offsetLeft + viewport.width : innerWidth)) - 8),
        top: Math.max(free.top, Math.ceil(localY(viewport?.offsetTop ?? 0)) + 8),
        bottom: Math.min(free.bottom, Math.floor(localY(viewport ? viewport.offsetTop + viewport.height : innerHeight)) - 8),
      };
      root.style.setProperty("--camera-menu-top", `${area.top}px`);
      root.style.setProperty("--camera-menu-right", `${width - area.right}px`);
      root.style.setProperty("--camera-menu-width", `${Math.max(0, area.right - area.left)}px`);
      root.style.setProperty("--camera-menu-height", `${Math.max(0, area.bottom - area.top)}px`);
      const avoid: Rect[] = [];
      if (cameraMenu) {
        const box = cameraMenu.getBoundingClientRect();
        avoid.push({ x: localX(box.left), y: localY(box.top), w: box.width / scaleX, h: box.height / scaleY });
      }
      if (back) {
        const button = back.getBoundingClientRect();
        const x = Math.floor(localX(button.left));
        const y = Math.floor(localY(button.top));
        const backRect = { x, y, w: Math.ceil(localX(button.right)) - x, h: Math.ceil(localY(button.bottom)) - y };
        avoid.push(backRect);
      }
      const compact = width <= 480 || shell.classList.contains("is-native");
      const usableWidth = area.right - area.left;
      // Leave a clear path over the campus in both phone orientations.
      if (compact) avoid.push({ x: Math.floor(width / 2) - 16, y: area.top, w: 32, h: area.bottom - area.top });
      const labelWidth = compact ? Math.min(width / 2 - area.left, area.right - width / 2) - 29 : usableWidth;
      root.style.setProperty("--zone-label-width", `${Math.max(0, Math.floor(labelWidth))}px`);
      measured.current = {
        width, height, area, avoid, veil,
        labels: buttons.map((button, i) => ({ button, line: lines[i], w: button.offsetWidth, h: button.offsetHeight })),
      };
      invalidate();
    };
    const observer = new ResizeObserver(measure);
    for (const element of [root, header, hud, back, cameraMenu, ...buttons]) if (element) observer.observe(element);
    document.fonts.addEventListener("loadingdone", measure);
    viewport?.addEventListener("resize", measure);
    viewport?.addEventListener("scroll", measure);
    measure();
    return () => {
      observer.disconnect();
      document.fonts.removeEventListener("loadingdone", measure);
      viewport?.removeEventListener("resize", measure);
      viewport?.removeEventListener("scroll", measure);
      measured.current = null;
    };
  }, [layer, invalidate, onFitArea]);

  return measured;
}

/** Project cached label sizes into the unobstructed part of the view. */
function ZoneLabels({ layer, hovered, focused, selected, held, onFitArea }: {
  layer: RefObject<HTMLDivElement | null>;
  hovered: DepartmentId | null;
  focused: DepartmentId | null;
  selected?: DepartmentId | null;
  held: RefObject<ScenePress | null>;
  onFitArea: (area: FitArea) => void;
}) {
  const camera = useThree((state) => state.camera);
  const controls = useThree((state) => state.controls) as ComponentRef<typeof OrbitControls> | null;
  const invalidate = useThree((state) => state.invalidate);
  const measured = useZoneMeasurements(layer, onFitArea);
  const last = useRef<{ layout: NonNullable<typeof measured.current>; view: string } | null>(null);
  const lastFocus = useRef<DepartmentId | null>(null);
  const point = useMemo(() => new Vector3(), []);
  useLayoutEffect(() => invalidate(), [focused, hovered, selected, invalidate]);
  useFrame(() => {
    // Keep the pressed label and its card at their last positions, even if measurements change.
    if (held.current?.onLabel && (held.current.down || held.current.releaseFrame != null)) return;
    const layout = measured.current;
    if (!layout) return;
    const view = [camera.matrixWorld.elements, camera.projectionMatrix.elements, hovered, focused, selected].join();
    if (last.current?.layout === layout && last.current.view === view) return;
    last.current = { layout, view };
    const { width, height, area, avoid, labels, veil } = layout;
    const project = (x: number, y: number, z: number) => {
      point.set(x, y, z).project(camera);
      return { x: ((point.x + 1) / 2) * width, y: ((1 - point.y) / 2) * height };
    };

    if (focused && focused !== lastFocus.current && controls) {
      const at = OFFICE_ZONES[focused].at;
      const a = project(...at);
      if (a.x < area.left || a.x > area.right || a.y < area.top || a.y > area.bottom) {
        const depth = point.z;
        const from = point.set(...at);
        const to = new Vector3((area.left + area.right) / width - 1, 1 - (area.top + area.bottom) / height, depth).unproject(camera);
        const shift = from.sub(to);
        camera.position.add(shift);
        controls.target.add(shift);
        controls.update();
        camera.updateMatrixWorld();
      }
    }
    lastFocus.current = focused;
    const ids = labels.map(({ button }) => button.dataset.zone as DepartmentId);
    const anchors = ids.map((id) => {
      const { at, align, hang } = anchorOf(id);
      return { ...project(...at), align, hang };
    });
    const rects = layoutLabels(
      anchors.map((a, i) => ({ x: a.x, y: a.y + a.hang * (labels[i].h / 2 + 4), align: a.align })),
      labels,
      area,
      { avoid, priority: ids.findIndex((id) => id === (focused ?? selected)) },
    );

    if (veil) {
      const box = hovered && OFFICE_ZONES[hovered];
      const corners = box
        ? [0, 1, 2, 3, 4, 5, 6, 7].map((k) => {
            const [x, y, z] = box.at.map((v, axis) => v + (axis === 1 ? (k & 2 ? box.size[1] : 0) : (((k >> (axis ? 2 : 0)) & 1) - 0.5) * box.size[axis]));
            return project(x, y, z);
          })
        : [];
      veil.setAttribute("d", box ? `M0,0H${width}V${height}H0Z${outlinePath(corners)}` : "");
    }
    const cardArea = { ...area, top: Math.max(area.top, ...avoid.filter(r => r.h < area.bottom - area.top).map(r => r.y + r.h + 6)) };
    labels.forEach(({ button, line }, i) => {
      const rect = rects[i];
      button.classList.toggle("is-crowded", !rect);
      // Keep even displaced labels in Tab order. Focus promotes their slot on the next render.
      button.style.visibility = "visible";
      if (line) line.style.visibility = "hidden";
      if (!rect) return;

      button.style.transform = `translate(${rect.x}px, ${rect.y}px)`;
      const card = layoutCard(rect, cardArea, rects);
      button.dataset.up = String(card.up);
      button.dataset.side = card.y === undefined ? "" : card.x < rect.x ? "left" : "right";
      button.style.setProperty("--zone-card-height", `${card.h}px`);
      button.style.setProperty("--zone-card-width", `${card.w}px`);
      button.style.setProperty("--zone-card-left", `${card.x - rect.x}px`);
      if (card.y === undefined) button.style.removeProperty("--zone-card-top");
      else button.style.setProperty("--zone-card-top", `${card.y - rect.y - 1}px`);

      const a = anchors[i];
      const near = nearestPoint(a, rect);
      if (line && Math.hypot(a.x - near.x, a.y - near.y) > 12) {
        line.setAttribute("x1", String(Math.round(a.x)));
        line.setAttribute("y1", String(Math.round(a.y)));
        line.setAttribute("x2", String(Math.round(near.x)));
        line.setAttribute("y2", String(Math.round(near.y)));
        line.style.visibility = "visible";
      }
    });
  });
  return null;
}

type PressPointer = Pick<PointerEvent, "pointerId" | "pointerType" | "clientX" | "clientY">;
type ScenePress = { pointer: PressPointer; onLabel: boolean; timer?: number; releaseFrame?: number; down: boolean; blocked: boolean };

function Zones({
  zone,
  panelWidth,
  interactive,
  hovered,
  setHovered,
  touch,
  selected,
  pick,
  locked,
}: {
  zone: OfficeZoneId;
  panelWidth: number;
  interactive: boolean;
  hovered: DepartmentId | null;
  setHovered: (id: DepartmentId | null) => void;
  touch: {
    press: (id: DepartmentId) => (event: PressPointer) => void;
    tapped: (detail?: number) => boolean;
  };
  selected?: DepartmentId | null;
  pick: (id: DepartmentId) => (() => void) | undefined;
  locked?: ReadonlySet<DepartmentId>;
}) {
  const th = useI18n().locale === "th";
  return (
    <>
      {SCENE_ZONES.map((id) => {
        const { at, size, label, labelTh } = OFFICE_ZONES[id];
        const open = pick(id);
        const lit = !locked?.has(id) && (hovered === id || selected === id || zone === id);
        return (
          <group key={id}>
            {lit ? (
              <mesh position={[at[0], at[1] + SLAB + 0.03, at[2]]} rotation={[-Math.PI / 2, 0, 0]} renderOrder={10}>
                <planeGeometry args={[size[0] - 0.3, size[2] - 0.3]} />
                <meshBasicMaterial color="#F08A3C" transparent opacity={selected === id || zone === id ? 0.42 : 0.28} depthWrite={false} />
              </mesh>
            ) : null}
            {interactive ? (
              <mesh
                position={[at[0], at[1] + size[1] / 2, at[2]]}
                onClick={
                  open
                    ? (event: ThreeEvent<MouseEvent>) => {
                        // A drag turns the view; only a still click opens the department. A person or item drawn in
                        // it opens its own list instead: its handler comes next along the ray (shared/campus.tsx).
                        if (event.delta > 6) return;
                        if (event.intersections.some((hit) => hit.eventObject.userData.zone?.(hit.instanceId) === id)) return;
                        event.stopPropagation();
                        if (touch.tapped(event.nativeEvent.detail)) open();
                      }
                    : undefined
                }
                onPointerDown={open ? (event: ThreeEvent<PointerEvent>) => touch.press(id)(event.nativeEvent) : undefined}
                onPointerOver={
                  open
                    ? (event: ThreeEvent<PointerEvent>) => {
                        event.stopPropagation();
                        if (event.pointerType === "touch" || event.buttons) return;
                        setHovered(id);
                        (event.nativeEvent.target as HTMLCanvasElement).style.cursor = "pointer";
                      }
                    : undefined
                }
                onPointerOut={
                  open
                    ? (event: ThreeEvent<PointerEvent>) => {
                        if (event.pointerType === "touch") return;
                        setHovered(null);
                        (event.nativeEvent.target as HTMLCanvasElement).style.cursor = "";
                      }
                    : undefined
                }
              >
                <boxGeometry args={[size[0], size[1], size[2]]} />
                <meshBasicMaterial transparent opacity={0} depthWrite={false} colorWrite={false} />
              </mesh>
            ) : zone === id ? (
              // Centred over its own room's front edge.
              <CanvasLabel insetRight={panelWidth} title={th ? labelTh : label} position={[at[0], at[1] + size[1], at[2] + size[2] / 2]} />
            ) : null}
          </group>
        );
      })}
    </>
  );
}

function Recorder({ zone, settledRef }: { zone: OfficeZoneId; settledRef: RefObject<boolean> }) {
  const camera = useThree((state) => state.camera);
  const last = useRef({ calls: "", triangles: "", camera: "", zone: "", settled: "", ready: "" });
  const recordFrame = useCallback(
    (gl: WebGLRenderer) => {
      const data = gl.domElement.dataset;
      const prev = last.current;
      const calls = String(gl.info.render.calls);
      const triangles = String(gl.info.render.triangles);
      const cam = `${camera.position.toArray().map((n) => n.toFixed(4)).join(",")},${
        camera instanceof OrthographicCamera ? camera.zoom.toFixed(4) : "0"
      }`;
      const settled = String(settledRef.current);
      if (prev.calls !== calls) data.officeCalls = prev.calls = calls;
      if (prev.triangles !== triangles) data.officeTriangles = prev.triangles = triangles;
      if (prev.camera !== cam) data.officeCamera = prev.camera = cam;
      if (prev.zone !== zone) data.officeZone = prev.zone = zone;
      if (prev.settled !== settled) data.officeSettled = prev.settled = settled;
      if (prev.ready !== "true") data.officeReady = prev.ready = "true";
    },
    [camera, zone, settledRef],
  );
  return (
    <mesh renderOrder={1000000} frustumCulled={false} onAfterRender={recordFrame}>
      <planeGeometry args={[0, 0]} />
      <meshBasicMaterial transparent opacity={0} colorWrite={false} depthWrite={false} />
    </mesh>
  );
}

export default function OfficeScene({
  zone,
  onFail,
  onReady,
  onNavigate,
  destinations,
  inset = NO_INSET,
  interactive = false,
  selected,
  onSelect,
  locked,
  hour = 12,
  branches,
}: {
  zone: OfficeZoneId;
  onFail: (reason: DisplayFailure) => void;
  onReady?: () => void;
  onNavigate?: (href: string) => void;
  destinations?: Partial<Record<DepartmentId, string>>;
  /** Window edges covered by the top bar, the home overlay or a module panel, in CSS pixels. */
  inset?: ViewInset;
  /** The home: turn, pan and zoom, hover highlights a department, a click picks it via onSelect. */
  interactive?: boolean;
  selected?: DepartmentId | null;
  /** `href`: a drawn person or item's own list, when it is not the department's page. */
  onSelect?: (id: DepartmentId, href?: string) => void;
  /** Zones the user may not open: no hover or click, a lock on the label. */
  locked?: ReadonlySet<DepartmentId>;
  /** The organisation's name. World3D passes it; the campus signs name the departments only. */
  name?: string;
  /** Local hour (0–24) the light follows; the UI theme does not change it. */
  hour?: number;
  /** The branch picker's list: a small building for each other branch. */
  branches?: BranchView;
}) {
  const th = useI18n().locale === "th";
  const active = useSyncExternalStore(subscribeVisible, () => document.visibilityState === "visible", () => false);
  const still = useSyncExternalStore(
    subscribeMotion,
    () => window.matchMedia("(prefers-reduced-motion: reduce)").matches,
    () => false,
  );
  // Stop the 21-endpoint 60s polling storm while the user works inside a 2D module panel.
  const livePolling = active && interactive;
  const figures = useZoneFigures(locked, livePolling);
  const flows = useFlows(livePolling)?.flows;
  const scene = useScene(livePolling);
  const sceneData = scene.isError ? undefined : scene.data;
  const day = useMemo(() => campusDaylight(hour), [hour]);
  const night = day.lightsOn;
  const [hovered, setHovered] = useState<DepartmentId | null>(null);
  const [focused, setFocused] = useState<DepartmentId | null>(null);
  const [heldRoom, setHeldRoom] = useState<DepartmentId | null>(null);
  const [fitArea, setFitArea] = useState<FitArea | null>(null);
  const [mobileShell] = useState(isNativeMobileShell);
  const [dprLimit, setDprLimit] = useState(() => (mobileShell ? 1 : sessionDprLimit));
  const [cameraSettled, setCameraSettled] = useState(false);
  const lowerDpr = useCallback((dpr: number) => {
    sessionDprLimit = Math.min(sessionDprLimit, dpr);
    setDprLimit(sessionDprLimit);
  }, []);
  const updateFitArea = useCallback((next: FitArea) => {
    setFitArea((current) => current?.top === next.top && current.bottom === next.bottom &&
      current.left === next.left && current.right === next.right ? current : next);
  }, []);
  useEffect(() => {
    // The mobile WebView resumes through visibilitychange, while the desktop shell sends APP_SHOWN_EVENT.
    if (!document.documentElement.classList.contains("is-native-mobile")) return;
    const refit = () => {
      if (document.visibilityState === "visible") window.dispatchEvent(new Event(APP_SHOWN_EVENT));
    };
    document.addEventListener("visibilitychange", refit);
    return () => document.removeEventListener("visibilitychange", refit);
  }, []);
  const cameraMenu = useRef<HTMLDetailsElement>(null);
  const cameraAction = useRef<((action: CameraAction) => void) | null>(null);
  const sites = useMemo(() => otherBranches(branches), [branches]);
  const held = useRef<ScenePress | null>(null);
  const invalidateScene = useRef<(() => void) | null>(null);
  const dismiss = () => {
    setHovered(null);
    setHeldRoom(null);
  };
  const beginPress = (event: PressPointer, onLabel = false) => {
    const previous = held.current;
    if (previous?.down) {
      if (previous.pointer.pointerId !== event.pointerId) {
        window.clearTimeout(previous.timer);
        previous.blocked = true;
      }
      return;
    }
    window.clearTimeout(previous?.timer);
    if (previous?.releaseFrame != null) cancelAnimationFrame(previous.releaseFrame);
    held.current = {
      pointer: { pointerId: event.pointerId, pointerType: event.pointerType, clientX: event.clientX, clientY: event.clientY },
      onLabel,
      down: true,
      blocked: false,
    };
  };
  const press = (id: DepartmentId, promote = false) => (event: PressPointer) => {
    const gesture = held.current;
    if (event.pointerType !== "touch" || !gesture || gesture.blocked || gesture.timer != null) return;
    gesture.timer = window.setTimeout(() => {
      gesture.blocked = true;
      if (promote) setHeldRoom(id);
      setHovered(id);
    }, 500);
  };
  const moved = (event: PressPointer) => {
    const gesture = held.current;
    if (!gesture?.down || event.pointerId !== gesture.pointer.pointerId) return;
    const { clientX, clientY } = gesture.pointer;
    if (Math.hypot(event.clientX - clientX, event.clientY - clientY) > 10) {
      window.clearTimeout(gesture.timer);
      gesture.timer = undefined;
      gesture.blocked = true;
      if (event.pointerType === "touch") dismiss();
    }
  };
  const tapped = (detail?: number) => detail === 0 || !held.current?.blocked;

  useEffect(() => {
    if (!interactive) return;
    // A release outside the label (or outside the window) must also unlock scene placement.
    const endPress = (event: PointerEvent | FocusEvent) => {
      const gesture = held.current;
      if (!gesture?.down || (event instanceof PointerEvent && event.pointerId !== gesture.pointer.pointerId)) return;
      window.clearTimeout(gesture.timer);
      gesture.timer = undefined;
      gesture.down = false;
      if (event.type === "pointerup" && gesture.onLabel) {
        // A touch can acquire DOM focus while the browser delivers its compatibility click.
        gesture.releaseFrame = requestAnimationFrame(() => {
          gesture.releaseFrame = undefined;
          invalidateScene.current?.();
        });
      } else if (event.type !== "pointerup") {
        gesture.blocked = true;
        if (gesture.onLabel) invalidateScene.current?.();
      }
    };
    const onKey = (event: KeyboardEvent) => {
      if (event.key === "Escape") {
        setHovered(null);
        setHeldRoom(null);
        const menu = cameraMenu.current;
        if (menu?.open) {
          if (menu.contains(document.activeElement)) menu.querySelector("summary")?.focus();
          menu.open = false;
        }
        return;
      }
      const target = event.target;
      if (event.defaultPrevented || event.isComposing || event.altKey || event.ctrlKey || event.metaKey ||
          (target instanceof HTMLElement && (target.isContentEditable || target.closest("input, textarea, select, [role=dialog]")))) return;
      const key = event.key.startsWith("Arrow") && event.shiftKey ? `Shift+${event.key}` : event.key.toLowerCase() === "f" ? "f" : event.key;
      const action = CAMERA_ACTIONS.find((entry) => entry.key === key);
      if (!action || !cameraAction.current) return;
      event.preventDefault();
      cameraAction.current(action);
    };
    window.addEventListener("pointerup", endPress, true);
    window.addEventListener("pointercancel", endPress, true);
    window.addEventListener("blur", endPress);
    window.addEventListener("keydown", onKey);
    return () => {
      window.removeEventListener("pointerup", endPress, true);
      window.removeEventListener("pointercancel", endPress, true);
      window.removeEventListener("blur", endPress);
      window.removeEventListener("keydown", onKey);
      window.clearTimeout(held.current?.timer);
      if (held.current?.releaseFrame != null) cancelAnimationFrame(held.current.releaseFrame);
      held.current = null;
    };
  }, [interactive]);
  // Opening a module unmounts the labels before they hear the pointer leave: no stale card on the way home.
  useEffect(() => {
    if (!interactive) {
      setHovered(null);
      setHeldRoom(null);
      setFocused(null);
    } else {
      settled.current = false;
      setCameraSettled(false);
    }
  }, [interactive]);
  const settled = useRef(false);
  const layer = useRef<HTMLDivElement>(null);
  const pausedBehindPanel = !interactive && cameraSettled;
  const animate = active && !still && interactive;
  const rigAnimate = active && !still;
  const pick = (id: DepartmentId, figure?: FigureId) => {
    const own = figure && SOURCES.find((source) => source.id === figure)?.route;
    // A drawn item opens the list it was counted from, which its viewer may read even in a room locked to them (payroll).
    if (locked?.has(id) && !own) return undefined;
    if (onSelect) return () => onSelect(id, own);
    const href = own ?? destinations?.[id] ?? OFFICE_ZONES[id].route;
    return onNavigate && href ? () => onNavigate(href) : undefined;
  };

  const openZones = useMemo(() => SCENE_ZONES.filter((id) => !locked?.has(id)), [locked]);
  const live = useMemo(() => activity(figures, openZones, flows), [figures, openZones, flows]);
  const onPick = interactive ? (id: DepartmentId, figure?: FigureId) => {
    if (tapped()) pick(id, figure)?.();
  } : undefined;

  const rooms = interactive ? SCENE_ZONES.map((id) => {
    const definition = OFFICE_ZONES[id];
    const isLocked = Boolean(locked?.has(id));
    const open = pick(id);
    const zoneName = th ? definition.labelTh : definition.label;
    // Each figure drawn in the zone, what it counts and where it came from, then the department description even while loading.
    const facts = isLocked
      ? []
      : [
          ...figuresOf(id).flatMap((key) => {
            const figure = figures[key];
            return figure ? [{ key, ...describeFigure(key, figure, zoneName, th) }] : [];
          }),
          ...(sceneData ? sceneFacts(id, sceneData, th, scene.dataUpdatedAt) : []),
          { key: "room", text: zoneName, source: th ? definition.detailTh : definition.detail },
        ];
    const figure = figures[id];
    const count = !isLocked && figure ? `${figure.count.toLocaleString()}${figure.more ? "+" : ""}` : null;
    return { id, isLocked, open, zoneName, facts, count };
  }) : [];

  return (
    <>
      <Canvas
        orthographic
        camera={{ position: VIEW_DIRECTION.clone().multiplyScalar(CAMPUS_DISTANCE).toArray(), near: 0.1, far: CAMPUS_DISTANCE + 510, zoom: 18 }}
        frameloop={sceneFrameLoop(active, still, pausedBehindPanel)}
        dpr={[1, dprLimit]}
        shadows="percentage"
        gl={{
          alpha: false,
          antialias: !mobileShell,
          powerPreference: "low-power",
          toneMapping: ACESFilmicToneMapping,
          toneMappingExposure: 1.06,
        }}
        onCreated={({ gl, invalidate }) => {
          gl.toneMapping = ACESFilmicToneMapping;
          gl.toneMappingExposure = 1.06;
          gl.setClearColor(day.fog, 1);
          invalidateScene.current = invalidate;
        }}
        onError={() => onFail("webgl-unavailable")}
        onPointerDownCapture={interactive ? (event) => beginPress(event) : undefined}
        onPointerMove={moved}
        onClick={(event) => {
          if (tapped(event.detail)) {
            dismiss();
            if (cameraMenu.current?.open) cameraMenu.current.open = false;
          }
        }}
      >
        <SceneLifecycle active={active} still={still || pausedBehindPanel} onFail={onFail} onReady={onReady} onDprStep={lowerDpr} />
        {interactive ? <InteractiveCamera inset={inset} area={fitArea} actionRef={cameraAction} still={still} /> : <CameraRig zone={zone} animate={rigAnimate} settledRef={settled} onSettled={setCameraSettled} inset={inset} />}
        <Company day={day} animate={animate} activity={live} onPick={onPick} />
        <Branches sites={sites} night={night} animate={animate} interactive={interactive} />
        <Zones
          zone={zone}
          panelWidth={inset.right}
          interactive={interactive}
          hovered={hovered}
          setHovered={setHovered}
          touch={{ press: (id) => press(id, true), tapped }}
          selected={selected}
          pick={pick}
          locked={locked}
        />
        {interactive ? <ZoneLabels layer={layer} hovered={hovered} focused={focused} selected={heldRoom ?? selected} held={held} onFitArea={updateFitArea} /> : null}
        <Recorder zone={zone} settledRef={settled} />
      </Canvas>
      {interactive ? (
        // Real buttons over the departments: hover, click, Tab and Enter all open one; a locked one says why.
        <div className="cl-zone-layer" ref={layer}>
          <details
            ref={cameraMenu}
            data-testid="office-camera-controls"
            style={{ position: "absolute", top: "var(--camera-menu-top)", right: "var(--camera-menu-right)", zIndex: 3, pointerEvents: "auto" }}
          >
            <summary className="cl-btn cl-search-close" style={{ borderColor: "var(--ring)" }}>
              <span className="cl-zone-view">{th ? "มุมมอง" : "View"}</span>
              <span className="cl-zone-more">{th ? "แผนก" : "Rooms"}</span>
              <span aria-hidden>▾</span>
            </summary>
            <div style={{
              position: "absolute", top: "100%", right: 0, width: "min(18rem, var(--camera-menu-width))",
              maxHeight: "calc(var(--camera-menu-height) - 44px)", overflowY: "auto", padding: 8,
              display: "grid", gridTemplateColumns: "1fr 1fr", gap: 6, background: "var(--card)",
              border: "1px solid var(--border)", borderRadius: 8,
            }}>
              {CAMERA_ACTIONS.map((action) => (
                <button key={action.key} type="button" className="cl-btn cl-search-close"
                  style={{ borderColor: "var(--ring)", gridColumn: action.kind === "fit" ? "1 / -1" : undefined }}
                  title={action.key} onClick={() => cameraAction.current?.(action)}
                >{th ? action.th : action.en}</button>
              ))}
              <div className="cl-zone-directory">
                {rooms.map(({ id, open, zoneName, facts }) => open && (
                  <button key={id} type="button" className="cl-btn" data-room={id} onClick={open}>
                    <b>{zoneName}</b>
                    {facts.map((fact) => (
                      <span key={fact.key}>{fact.key === "room" ? "" : fact.text + " · "}{fact.source}</span>
                    ))}
                  </button>
                ))}
              </div>
              <BranchPicker sites={sites} th={th} switching={branches?.switching} />
            </div>
          </details>
          <svg className="cl-zone-leaders" aria-hidden>
            <path className="cl-zone-dim" fillRule="evenodd" />
            {SCENE_ZONES.map((id) => (
              <line key={id} data-for={id} />
            ))}
          </svg>
          {rooms.map(({ id, isLocked, open, zoneName, facts, count }) => {
            return (
              <button
                key={id}
                type="button"
                data-zone={id}
                className={`cl-zone-btn${isLocked ? " is-locked" : ""}${hovered === id ? " is-hover" : ""}`}
                style={{
                  background: "#FAF7F2", color: "#1C1917", borderColor: hovered === id ? "#D97706" : "#DED4C3",
                  boxShadow: "0 2px 8px #39200C33", fontSize: 14, lineHeight: 1.55,
                }}
                data-testid={`zone-${id}`}
                aria-disabled={isLocked || undefined}
                title={isLocked ? (th ? "ไม่มีสิทธิ์เข้าแผนกนี้" : "You do not have access to this department") : undefined}
                aria-label={count ? `${zoneName} ${count}` : zoneName}
                aria-describedby={facts.length ? `zone-detail-${id}` : undefined}
                onClick={(event) => {
                  if ((event.target as HTMLElement).closest(".cl-zone-card,.cl-zone-bridge")) {
                    dismiss();
                    return;
                  }
                  if (!tapped(event.detail)) return;
                  dismiss();
                  open?.();
                }}
                onPointerEnter={(event) => !isLocked && !event.buttons && event.pointerType !== "touch" && setHovered(id)}
                onPointerLeave={(event) => event.pointerType !== "touch" && setHovered(null)}
                onPointerDown={(event) => {
                  // Card touches belong to native scrolling, even when pointer events bubble to the label.
                  if ((event.target as HTMLElement).closest(".cl-zone-card,.cl-zone-bridge")) return;
                  beginPress(event, true);
                  // WKWebView may swallow the click if removing a card moves content during the tap.
                  if (!isLocked) press(id)(event);
                }}
                onPointerMove={moved}
                onContextMenu={(event) => event.preventDefault()}
                onFocus={() => {
                  // Pointer focus must not promote a department before its click is delivered.
                  if (held.current?.down || held.current?.releaseFrame != null) return;
                  setFocused(id);
                  if (!isLocked) setHovered(id);
                }}
                onBlur={() => {
                  setFocused(null);
                  if (!held.current?.down) setHovered(null);
                }}
                onKeyDown={(event) => {
                  if (hovered !== id || !["ArrowDown", "ArrowUp", "PageDown", "PageUp"].includes(event.key)) return;
                  const card = event.currentTarget.querySelector(".cl-zone-card");
                  if (!card || card.scrollHeight <= card.clientHeight) return;
                  event.preventDefault();
                  const step = event.key.startsWith("Page") ? card.clientHeight : 24;
                  card.scrollTop += event.key.endsWith("Down") ? step : -step;
                }}
              >
                {isLocked ? <span aria-hidden>🔒</span> : <span className="cl-zone-dot" aria-hidden style={{ backgroundColor: "#D97706" }} />}
                <span className="cl-zone-name">{zoneName}</span>
                {count ? <span className="cl-zone-fig" style={{ color: "#1C1917", background: "#EDE6DA" }}>{count}</span> : null}
                {facts.length ? <span aria-hidden className="cl-zone-bridge" /> : null}
                {facts.length ? (
                  <span id={`zone-detail-${id}`} className="cl-zone-card">
                    {facts.map((fact) => (
                      <span key={fact.key}>
                        <b>{fact.text}</b>
                        <small>{fact.source}</small>
                      </span>
                    ))}
                  </span>
                ) : null}
              </button>
            );
          })}
        </div>
      ) : null}
    </>
  );
}
