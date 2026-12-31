import { useEffect, useRef } from "react";
import { useFrame, useThree } from "@react-three/fiber";
import { FrameHealth, type DisplayFailure } from "../../lib/display-mode";
import { nextSceneDpr } from "./fit";

/** Shared by every scene canvas: pause when hidden, still under reduced motion, fail over on a lost context or slow frames. */
export const subscribeVisible = (notify: () => void) => {
  document.addEventListener("visibilitychange", notify);
  return () => document.removeEventListener("visibilitychange", notify);
};
export const subscribeMotion = (notify: () => void) => {
  const query = window.matchMedia("(prefers-reduced-motion: reduce)");
  query.addEventListener("change", notify);
  return () => query.removeEventListener("change", notify);
};

export function SceneLifecycle({
  active,
  still,
  onFail,
  onReady,
  onDprStep,
}: {
  active: boolean;
  still: boolean;
  onFail: (reason: DisplayFailure) => void;
  onReady?: () => void;
  onDprStep?: (dpr: number) => void;
}) {
  const invalidate = useThree((state) => state.invalidate);
  const gl = useThree((state) => state.gl);
  const health = useRef(new FrameHealth());
  const resumeFrame = useRef(true);
  const resolution = useRef({ warmup: 0, seconds: 0, frames: 0 });
  const notifiedReady = useRef(false);

  useEffect(() => {
    health.current.reset();
    resolution.current = { warmup: 0, seconds: 0, frames: 0 };
    resumeFrame.current = true;
    if (active) invalidate();
  }, [active, still, invalidate]);

  useEffect(() => {
    if (!notifiedReady.current) {
      notifiedReady.current = true;
      onReady?.();
    }
    const lost = (event: Event) => {
      event.preventDefault();
      onFail("context-lost");
    };
    gl.domElement.addEventListener("webglcontextlost", lost);
    return () => gl.domElement.removeEventListener("webglcontextlost", lost);
  }, [gl, onFail, onReady]);

  useFrame(({ viewport }, delta) => {
    if (resumeFrame.current) {
      resumeFrame.current = false;
      return;
    }
    if (onDprStep && active && !still && viewport.dpr > 1) {
      const sample = resolution.current;
      if (!Number.isFinite(delta) || delta <= 0) {
        resolution.current = { warmup: 0, seconds: 0, frames: 0 };
      } else if (sample.warmup < 3) {
        sample.warmup += delta;
      } else {
        sample.seconds += delta;
        sample.frames++;
        if (sample.seconds >= 1) {
          const dpr = nextSceneDpr(viewport.dpr, sample.frames / sample.seconds);
          sample.seconds = 0;
          sample.frames = 0;
          if (dpr < viewport.dpr) onDprStep(dpr);
        }
      }
    }
    if (health.current.sample(delta, active, still)) {
      onFail("low-power");
    }
  });
  return null;
}
