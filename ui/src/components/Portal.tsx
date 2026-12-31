import type { ReactNode } from "react";
import { createPortal } from "react-dom";

export function ShellPortal({ children }: { children: ReactNode }) {
  const host = typeof document !== "undefined" ? document.getElementById?.("cl-portal-root") : null;
  return host ? createPortal(children, host) : <>{children}</>;
}
