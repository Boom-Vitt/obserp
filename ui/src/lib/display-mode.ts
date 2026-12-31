export type DisplayMode = "2d" | "3d";
export type DisplayFailure = "webgl-unavailable" | "context-lost" | "low-power";
export type DisplayStatus = "idle" | "checking" | "ready" | DisplayFailure;

export type DisplaySnapshot = {
  preferred: DisplayMode;
  effective: DisplayMode;
  status: DisplayStatus;
  storageUnavailable: boolean;
};

function parseDisplayMode(value: unknown): DisplayMode | null {
  return value === "2d" || value === "3d" ? value : null;
}

export function displayStorageKey(userId: string): string {
  return `bbn:display-mode:v1:${encodeURIComponent(userId || "local")}`;
}

export function sceneFrameLoop(active: boolean, reducedMotion: boolean, paused = false) {
  return !active ? "never" : reducedMotion || paused ? "demand" : "always";
}

type PreferenceStorage = Pick<Storage, "getItem" | "setItem">;

export class DisplayModeStore {
  private snapshot: DisplaySnapshot;
  private listeners = new Set<() => void>();
  private storage: PreferenceStorage | null = null;
  readonly key: string;
  readonly initial: DisplaySnapshot;

  constructor(userId: string, saved?: unknown) {
    this.key = displayStorageKey(userId);
    // The desktop opens on the 3D office; the phone shell and a browser without WebGL stay 2D (AppShell).
    const preferred = parseDisplayMode(saved) ?? "3d";
    this.snapshot = this.initial = {
      preferred,
      effective: "2d",
      status: preferred === "3d" ? "checking" : "idle",
      storageUnavailable: false,
    };
  }

  subscribe = (listener: () => void) => {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  };

  getSnapshot = () => this.snapshot;
  getServerSnapshot = () => this.initial;

  private update(patch: Partial<DisplaySnapshot>) {
    this.snapshot = { ...this.snapshot, ...patch };
    for (const listener of this.listeners) {
      listener();
    }
  }

  connect(storage: PreferenceStorage | null) {
    this.storage = storage;
    try {
      if (!storage) return;
      const saved = parseDisplayMode(storage.getItem(this.key));
      if (saved && saved !== this.snapshot.preferred) {
        this.applyPreference(saved);
      }
    } catch {
      this.update({ storageUnavailable: true });
    }
  }

  private applyPreference(preferred: DisplayMode) {
    this.update({
      preferred,
      effective: preferred === "3d" ? "3d" : "2d",
      status: preferred === "3d" ? "checking" : "idle",
    });
  }

  select(preferred: DisplayMode) {
    this.applyPreference(preferred);
    try {
      if (this.storage) {
        this.storage.setItem(this.key, preferred);
        this.update({ storageUnavailable: false });
      }
    } catch {
      this.update({ storageUnavailable: true });
    }
  }

  ready() {
    if (this.snapshot.preferred === "3d" && this.snapshot.status === "checking") {
      this.update({ effective: "3d", status: "ready" });
    }
  }

  fail(reason: DisplayFailure) {
    if (this.snapshot.preferred === "3d") {
      this.update({ effective: "2d", status: reason });
    }
  }
}

export class FrameHealth {
  private warmup = 0;
  private seconds = 0;
  private frames = 0;
  private slowSeconds = 0;
  private slowWindows = 0;

  reset() {
    this.warmup = 0;
    this.seconds = 0;
    this.frames = 0;
    this.slowSeconds = 0;
    this.slowWindows = 0;
  }

  sample(delta: number, active: boolean, reducedMotion: boolean): boolean {
    if (!active || reducedMotion || !Number.isFinite(delta) || delta <= 0) {
      this.reset();
      return false;
    }
    if (this.warmup < 3) {
      this.warmup += delta;
      return false;
    }
    this.seconds += delta;
    this.frames++;
    if (this.seconds < 1) return false;
    const slow = this.frames / this.seconds < 24;
    this.slowSeconds = slow ? this.slowSeconds + this.seconds : 0;
    this.slowWindows = slow ? this.slowWindows + 1 : 0;
    this.seconds = 0;
    this.frames = 0;
    return this.slowSeconds >= 5 && this.slowWindows >= 3;
  }
}
