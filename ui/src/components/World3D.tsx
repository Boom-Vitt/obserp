import { Component, Suspense, lazy, useCallback, useMemo, useState, type CSSProperties, type ReactNode } from "react";
import { useNavigate } from "@tanstack/react-router";
import { useAccess, useAuthSession } from "./AuthGate";
import { useDisplayMode } from "./DisplayModeProvider";
import { OFFICE_ZONES, type DepartmentId, type OfficeZoneId, type ViewInset } from "../lib/office-world";
import { daylight, useClockHour } from "./three/daylight";

const OfficeScene = lazy(() => import("./three/scene"));

class SceneBoundary extends Component<{ onFail: () => void; children: ReactNode }, { failed: boolean }> {
  state = { failed: false };
  static getDerivedStateFromError() {
    return { failed: true };
  }
  componentDidCatch() {
    this.props.onFail();
  }
  render() {
    return this.state.failed ? null : this.props.children;
  }
}

export const DEPARTMENTS = (Object.keys(OFFICE_ZONES) as OfficeZoneId[]).filter((id): id is DepartmentId => id !== "overview");

/**
 * The 3D campus as the app's base screen, filling the window behind the top bar. At home the camera
 * turns, pans and zooms and a department click opens its module; with a module open the camera frames
 * that department beside the panel. A department the user may not open is locked. ศูนย์ AI opens /ai, the one
 * AI chat as a page, like every other department.
 */
export default function World3D({ home, zone, inset, name }: { home: boolean; zone: OfficeZoneId; inset: ViewInset; name: string }) {
  const { markReady, markFailed } = useDisplayMode();
  const navigate = useNavigate();
  const access = useAccess();
  const { branches } = useAuthSession();
  const locked = useMemo(() => new Set(DEPARTMENTS.filter((id) => !access.canPath(OFFICE_ZONES[id].route))), [access]);
  const hour = useClockHour();
  const [canvasReady, setCanvasReady] = useState(false);

  const handleReady = useCallback(() => {
    setCanvasReady(true);
    markReady();
  }, [markReady]);

  // Neutralize the legacy flat CSS moon/stars/hill backdrop; the Three.js procedural 3D Sky Dome renders all sky, sun, moon, clouds & hills.
  const sky = useMemo(() => {
    const d = daylight(hour);
    return {
      "--sky-top": d.sky[0],
      "--sky-mid": d.sky[1],
      "--sky-low": d.sky[2],
      "--hill-far": "transparent",
      "--hill-near": "transparent",
      "--land": d.fog,
      "--disc": "transparent",
      "--disc-glow": "transparent",
      "--star": "transparent",
      background: canvasReady
        ? d.fog
        : `linear-gradient(180deg, ${d.sky[0]} 0%, ${d.sky[1]} 48%, ${d.sky[2]} 100%)`,
    } as CSSProperties;
  }, [hour, canvasReady]);

  // A drawn person or item opens the list it was counted from (`href`); the rest of a department opens its page.
  const open = (id: DepartmentId, href = OFFICE_ZONES[id].route) => {
    if (access.canPath(href)) void navigate({ to: href as never });
  };

  return (
    <div className="cl-world" data-testid="office-world" data-sky-3d={canvasReady ? "true" : "pending"} style={sky}>
      <SceneBoundary onFail={() => markFailed("webgl-unavailable")}>
        <Suspense fallback={null}>
          <OfficeScene
            zone={home ? "overview" : zone}
            interactive={home}
            onSelect={open}
            onFail={markFailed}
            onReady={handleReady}
            inset={inset}
            locked={locked}
            name={name}
            hour={hour}
            branches={branches}
          />
        </Suspense>
      </SceneBoundary>
    </div>
  );
}
