import type { ChatHistoryEntry } from "../components/ai/chatHistory";

type BotIntent = { botId: string; entry?: ChatHistoryEntry; isNew?: boolean };
let pendingBotIntent: BotIntent | null = null;

export function setPendingBotIntent(intent: BotIntent | null) {
  pendingBotIntent = intent;
}

export function consumePendingBotIntent(botId: string | null) {
  if (pendingBotIntent?.botId !== botId) return null;
  const intent = pendingBotIntent;
  pendingBotIntent = null;
  return intent;
}

export type NativeMediaPermissionStatus = "authorized" | "denied" | "restricted" | "not_determined" | "unknown";

export interface NativeMediaPermissionsResult {
  ok: boolean;
  microphone?: NativeMediaPermissionStatus;
  camera?: NativeMediaPermissionStatus;
  error?: string;
}

type NativeReplyHandler = (id: string, payload: unknown) => void;
type MultiplexedReplyHandler = NativeReplyHandler & {
  __obserpPending?: Map<string, (payload: unknown) => void>;
};

interface ObserpBridgeWindow {
  webkit?: {
    messageHandlers?: {
      obserpNative?: {
        postMessage?: (message: unknown) => void;
      };
    };
  };
  obserpNativeAndroid?: unknown;
  __obserpNativeReply?: MultiplexedReplyHandler;
}

let nativeReqSeq = 0;

function ensureNativeReplyDispatcher(win: ObserpBridgeWindow): Map<string, (payload: unknown) => void> {
  const existing = win.__obserpNativeReply;
  if (existing?.__obserpPending) {
    return existing.__obserpPending;
  }
  const pending = new Map<string, (payload: unknown) => void>();
  const prev = typeof existing === "function" ? existing : null;
  const dispatch: MultiplexedReplyHandler = (id, payload) => {
    const resolve = pending.get(id);
    if (resolve) {
      pending.delete(id);
      resolve(payload);
      return;
    }
    prev?.(id, payload);
  };
  dispatch.__obserpPending = pending;
  win.__obserpNativeReply = dispatch;
  return pending;
}

export function detectNativeMobileShell(win?: unknown): boolean {
  if (!win || typeof win !== "object") {
    return false;
  }
  const bridge = win as ObserpBridgeWindow;
  return Boolean(bridge.webkit?.messageHandlers?.obserpNative || bridge.obserpNativeAndroid);
}

export function isNativeMobileShell(): boolean {
  if (typeof window === "undefined") {
    return false;
  }
  return detectNativeMobileShell(window);
}

/** The viewport belongs to the whole SPA, including sign-in and routes with no chat mounted. */
export function watchMobileViewport(maxWidth: number) {
  const root = document.documentElement;
  const vv = window.visualViewport;
  let browserSized = false;
  const sync = (event?: Event) => {
    if (root.dataset.iosKbGuide === "1") {
      // UIKit resizes the web view and owns both keyboard flags.
      if (!event || browserSized) root.style.removeProperty("--vvh");
      browserSized = false;
      if (event?.type === "focusin" || event?.type === "scroll" || window.scrollY > 0) window.scrollTo(0, 0);
      return;
    }
    if (window.innerWidth > maxWidth && !isNativeMobileShell()) {
      if (browserSized) {
        root.style.removeProperty("--vvh");
        root.style.removeProperty("--kb-open");
        root.removeAttribute("data-kb-open");
        browserSized = false;
      }
      return;
    }
    browserSized = true;
    if (vv && vv.offsetTop > 0) window.scrollTo(0, 0);
    const height = vv?.height ?? window.innerHeight;
    const open = window.innerHeight - height > 110;
    root.style.setProperty("--vvh", `${Math.round(height)}px`);
    root.style.setProperty("--kb-open", open ? "1" : "0");
    if (open) root.setAttribute("data-kb-open", "1");
    else root.removeAttribute("data-kb-open");
  };
  sync();
  vv?.addEventListener("resize", sync);
  vv?.addEventListener("scroll", sync);
  window.addEventListener("resize", sync);
  window.addEventListener("orientationchange", sync);
  window.addEventListener("pageshow", sync);
  document.addEventListener("visibilitychange", sync);
  window.addEventListener("focusin", sync);
  window.addEventListener("focusout", sync);
}

export function requestNativeMediaPermissions(
  types: ("microphone" | "camera")[],
  opts?: { openSettingsIfDenied?: boolean },
): Promise<NativeMediaPermissionsResult | null> {
  if (typeof window === "undefined") {
    return Promise.resolve(null);
  }
  const bridge = window as unknown as ObserpBridgeWindow;
  const handler = bridge.webkit?.messageHandlers?.obserpNative;
  const postMessage = handler?.postMessage;
  if (!handler || typeof postMessage !== "function") {
    return Promise.resolve(null);
  }
  const pending = ensureNativeReplyDispatcher(bridge);
  const id = `media-${++nativeReqSeq}-${Date.now()}`;
  return new Promise((resolve) => {
    const timer = setTimeout(() => {
      pending.delete(id);
      resolve(null);
    }, 60_000);
    pending.set(id, (payload) => {
      clearTimeout(timer);
      resolve(payload && typeof payload === "object" ? (payload as NativeMediaPermissionsResult) : null);
    });
    try {
      postMessage.call(handler, {
        id,
        action: "requestMediaPermissions",
        types,
        openSettingsIfDenied: Boolean(opts?.openSettingsIfDenied),
      });
    } catch {
      clearTimeout(timer);
      pending.delete(id);
      resolve(null);
    }
  });
}
