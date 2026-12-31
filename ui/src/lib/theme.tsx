import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useState,
  type ReactNode,
} from "react";
import { isNativeMobileShell } from "./platform";

type ThemePreference = "system" | "light" | "dark";
type ResolvedTheme = "light" | "dark";

export const THEME_STORAGE_KEY = "obserp:theme";

declare global {
  interface Window {
    __obserpThemeMode?: string;
    webkit?: {
      messageHandlers?: {
        obserpNative?: {
          postMessage: (msg: unknown) => void;
        };
      };
    };
    obserpNativeAndroid?: {
      setThemeMode?: (mode: string) => void;
      getThemeMode?: () => string;
    };
  }
}

export function parseThemePreference(raw: string | null | undefined): ThemePreference {
  const clean = (raw ?? "").trim().toLowerCase();
  if (clean === "light" || clean === "dark" || clean === "system") {
    return clean;
  }
  return "system";
}

/** An explicit light/dark choice always wins; otherwise the iOS/Android shells use the dark Lantern Ledger look and browsers follow the system. */
export function resolveThemePreference(pref: ThemePreference, systemDark: boolean, nativeShell = false): ResolvedTheme {
  if (pref === "light" || pref === "dark") {
    return pref;
  }
  return nativeShell || systemDark ? "dark" : "light";
}

export function readNativeThemeHint(): ThemePreference | null {
  if (typeof window === "undefined") return null;
  const candidates: Array<string | null | undefined> = [window.__obserpThemeMode];
  try {
    candidates.push(window.obserpNativeAndroid?.getThemeMode?.());
  } catch {
    // Non-Android hosts ignore bridge calls.
  }
  for (const raw of candidates) {
    const clean = (raw ?? "").trim().toLowerCase();
    if (clean === "light" || clean === "dark" || clean === "system") {
      return clean;
    }
  }
  return null;
}

export function readStoredPreference(): ThemePreference {
  if (typeof window === "undefined") return "system";
  const nativeHint = readNativeThemeHint();
  if (nativeHint === "light" || nativeHint === "dark") {
    return nativeHint;
  }
  try {
    const raw = window.localStorage.getItem(THEME_STORAGE_KEY);
    if (raw !== null && raw.trim() !== "") {
      return parseThemePreference(raw);
    }
  } catch {
    // Ignore private-mode storage failures.
  }
  return nativeHint ?? "system";
}

function readSystemDark(): boolean {
  if (typeof window === "undefined" || typeof window.matchMedia !== "function") {
    return false;
  }
  return window.matchMedia("(prefers-color-scheme: dark)").matches;
}

interface ThemeContextValue {
  preference: ThemePreference;
  resolvedTheme: ResolvedTheme;
  setPreference: (pref: ThemePreference) => void;
  toggleTheme: () => void;
}

const ThemeContext = createContext<ThemeContextValue | null>(null);

export function ThemeProvider({ children }: { children: ReactNode }) {
  const [preference, setPreferenceState] = useState<ThemePreference>(readStoredPreference);
  const [systemDark, setSystemDark] = useState<boolean>(readSystemDark);
  const [nativeShell] = useState<boolean>(isNativeMobileShell);

  useEffect(() => {
    if (typeof window === "undefined") return;
    const mq = typeof window.matchMedia === "function"
      ? window.matchMedia("(prefers-color-scheme: dark)")
      : null;

    const onMediaChange = (e: MediaQueryListEvent) => setSystemDark(e.matches);
    const onNativeTheme = (e: Event) => {
      const detail = (e as CustomEvent<{ dark?: boolean }>).detail;
      if (typeof detail?.dark === "boolean") {
        setSystemDark(detail.dark);
      }
    };

    mq?.addEventListener?.("change", onMediaChange);
    window.addEventListener("obserp:system-theme", onNativeTheme);
    return () => {
      mq?.removeEventListener?.("change", onMediaChange);
      window.removeEventListener("obserp:system-theme", onNativeTheme);
    };
  }, []);

  const resolvedTheme = resolveThemePreference(preference, systemDark, nativeShell);

  useEffect(() => {
    if (typeof document === "undefined") return;
    document.documentElement.dataset.theme = resolvedTheme;
    document.documentElement.style.colorScheme = resolvedTheme;

    const color = resolvedTheme === "dark" ? "#000000" : "#f6f6f7";
    let meta = document.querySelector('meta[name="theme-color"]:not([media])') as HTMLMetaElement | null;
    if (!meta) {
      meta = document.createElement("meta");
      meta.name = "theme-color";
      document.head.appendChild(meta);
    }
    meta.content = color;

    try {
      window.localStorage.setItem(THEME_STORAGE_KEY, preference);
    } catch {
      // Ignore private-mode storage failures.
    }

    try {
      window.webkit?.messageHandlers?.obserpNative?.postMessage({
        action: "setTheme",
        preference,
        resolved: resolvedTheme,
      });
    } catch {
      // Non-iOS hosts ignore native bridge calls.
    }

    try {
      window.obserpNativeAndroid?.setThemeMode?.(preference);
    } catch {
      // Non-Android hosts ignore native bridge calls.
    }
  }, [preference, resolvedTheme]);

  const setPreference = useCallback((next: ThemePreference) => {
    setPreferenceState(parseThemePreference(next));
  }, []);

  const toggleTheme = useCallback(() => {
    setPreferenceState((prev) => {
      const active = resolveThemePreference(prev, systemDark, nativeShell);
      return active === "dark" ? "light" : "dark";
    });
  }, [systemDark, nativeShell]);

  const value = useMemo<ThemeContextValue>(
    () => ({ preference, resolvedTheme, setPreference, toggleTheme }),
    [preference, resolvedTheme, setPreference, toggleTheme],
  );

  return <ThemeContext.Provider value={value}>{children}</ThemeContext.Provider>;
}

export function useTheme() {
  const ctx = useContext(ThemeContext);
  if (!ctx) {
    throw new Error("useTheme must be used inside ThemeProvider");
  }
  return ctx;
}
