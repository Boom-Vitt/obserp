import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useSyncExternalStore,
  type ReactNode,
} from "react";
import {
  DisplayModeStore,
  displayStorageKey,
  type DisplayFailure,
  type DisplayMode,
  type DisplaySnapshot,
} from "../lib/display-mode";
import { useAuthSession } from "./AuthGate";

type DisplayModeContextValue = {
  mode: DisplayMode;
  preferred: DisplayMode;
  status: DisplaySnapshot["status"];
  storageUnavailable: boolean;
  setMode: (mode: DisplayMode) => void;
  toggleMode: () => void;
  markReady: () => void;
  markFailed: (reason: DisplayFailure) => void;
};

const DisplayModeContext = createContext<DisplayModeContextValue | null>(null);

export function DisplayModeProvider({ children }: { children: ReactNode }) {
  const { session } = useAuthSession();
  const storeRef = useRef<DisplayModeStore | null>(null);
  const storeKey = session?.email || "local";
  if (!storeRef.current || storeRef.current.key !== displayStorageKey(storeKey)) {
    // The 2D/3D choice lasts until the app closes (sessionStorage): every launch opens the 3D office, and a "2d"
    // an older build saved in localStorage is never read. Read it now so 2D never shows the office first.
    let saved: string | null = null;
    try {
      saved = window.sessionStorage.getItem(displayStorageKey(storeKey));
    } catch {
      // storage blocked: the default applies
    }
    storeRef.current = new DisplayModeStore(storeKey, saved);
  }
  const store = storeRef.current;

  useEffect(() => {
    if (typeof window === "undefined") return;
    try {
      store.connect(window.sessionStorage);
    } catch {
      store.connect(null);
    }
  }, [store]);

  const snap = useSyncExternalStore(store.subscribe, store.getSnapshot, store.getServerSnapshot);

  const setMode = useCallback((mode: DisplayMode) => store.select(mode), [store]);
  const toggleMode = useCallback(
    () => store.select(snap.preferred === "3d" ? "2d" : "3d"),
    [snap.preferred, store],
  );
  const markReady = useCallback(() => store.ready(), [store]);
  const markFailed = useCallback((reason: DisplayFailure) => store.fail(reason), [store]);

  const value = useMemo<DisplayModeContextValue>(
    () => ({
      mode: snap.preferred === "3d" && snap.effective === "3d" ? "3d" : "2d",
      preferred: snap.preferred,
      status: snap.status,
      storageUnavailable: snap.storageUnavailable,
      setMode,
      toggleMode,
      markReady,
      markFailed,
    }),
    [snap, setMode, toggleMode, markReady, markFailed],
  );

  return <DisplayModeContext.Provider value={value}>{children}</DisplayModeContext.Provider>;
}

export function useDisplayMode() {
  const ctx = useContext(DisplayModeContext);
  if (!ctx) {
    throw new Error("useDisplayMode must be used inside DisplayModeProvider");
  }
  return ctx;
}
