import type { ErrorComponentProps } from "@tanstack/react-router";
import { useEffect, useState } from "react";
import { storedLocale } from "../lib/i18n";

// A page script the server no longer has: the app was updated while this window stayed open, and the
// new build names its scripts differently (WebKit, Chromium, Firefox and Vite's CSS preload wording).
const PAGE_SCRIPT_GONE =
  /Importing a module script failed|Failed to fetch dynamically imported module|error loading dynamically imported module|Unable to preload CSS/i;
const RELOADED_AT = "obserp:page-script-reload-at";
const isMissingPageScript = (error: unknown) =>
  PAGE_SCRIPT_GONE.test(error instanceof Error ? error.message : String(error));

/**
 * True when a missing page script should reload the window for the new build: once, then not again for a
 * minute, so a reload that does not help shows the error screen instead of looping. A later update in the
 * same window still gets its own reload.
 */
export function reloadForMissingPageScript(error: unknown, now = Date.now()): boolean {
  if (!isMissingPageScript(error)) return false;
  try {
    if (now - Number(sessionStorage.getItem(RELOADED_AT) ?? 0) < 60_000) return false;
    sessionStorage.setItem(RELOADED_AT, String(now));
    return true;
  } catch {
    return false; // no session storage: never risk a reload loop
  }
}

/** Every route's error screen: in the member's language (it can render above the language provider), no
 * technical text, one reload button. */
export function RouteError({ error }: ErrorComponentProps) {
  // A missing page script is decided after commit: React retries an errored render and throws the first one
  // away, so a reload stamp written during render was spent without a reload (seen in WebKit).
  const [showScreen, setShowScreen] = useState(() => !isMissingPageScript(error));
  useEffect(() => {
    if (showScreen) return;
    if (reloadForMissingPageScript(error)) window.location.reload();
    else setShowScreen(true);
  }, [showScreen, error]);
  if (!showScreen) return null;
  const th = storedLocale() === "th";
  return (
    <div role="alert" className="cl-card grid justify-items-start gap-3" style={{ margin: "24px auto", maxWidth: 480 }}>
      <strong>{th ? "หน้านี้เปิดไม่สำเร็จ" : "This page did not open"}</strong>
      <p className="cl-page-sub">{th ? "กดโหลดหน้าใหม่เพื่อลองอีกครั้ง" : "Reload the page to try again."}</p>
      <button type="button" className="cl-btn cl-btn-primary" onClick={() => window.location.reload()}>
        {th ? "โหลดหน้าใหม่" : "Reload page"}
      </button>
    </div>
  );
}
