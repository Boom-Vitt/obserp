import { RouterProvider } from "@tanstack/react-router";
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { MOBILE_SHELL_MAX_WIDTH } from "./components/AppShell";
import { isNativeMobileShell, watchMobileViewport } from "./lib/platform";
import { watchServedBuild } from "./lib/servedBuild";
import { readStoredPreference, resolveThemePreference } from "./lib/theme";
import { router } from "./router";
import "./styles/mobile-openbot.css";
import "./styles/chat-first-2d.css";
import "./styles/oled-executive.css";

// iOS Safari enables :active feedback when the document listens for touches.
if (typeof document !== "undefined") document.addEventListener("touchstart", () => {}, { passive: true });

// A window left open across an install moves to the new build when nothing typed would be lost.
if (import.meta.env.PROD) watchServedBuild();

if (isNativeMobileShell()) {
  document.documentElement.classList.add("is-native-mobile");
  // Before the first paint, so a light-mode phone never shows a cream frame under the dark default.
  document.documentElement.dataset.theme = resolveThemePreference(readStoredPreference(), false, true);
}

const rootEl = document.getElementById("root");
if (rootEl) {
  watchMobileViewport(MOBILE_SHELL_MAX_WIDTH);
  createRoot(rootEl).render(
    <StrictMode>
      <RouterProvider router={router} />
    </StrictMode>
  );
}
