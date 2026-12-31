import { workspaceFetch } from "../../lib/workspaceFetch";
import { fetchJSON } from "../../lib/api";

export interface RemoteHostStatus {
  supported: boolean;
  simulated: boolean;
  platform: string;
  arch: string;
  hostname: string;
  display_width: number;
  display_height: number;
  screen_recording_granted: boolean;
  accessibility_granted: boolean;
  quick_actions: string[];
}

export type RemoteActionType =
  | "move"
  | "click"
  | "double_click"
  | "right_click"
  | "scroll"
  | "type"
  | "key"
  | "quick_action";

interface RemoteActionPayload {
  action: RemoteActionType;
  x?: number;
  y?: number;
  text?: string;
  key?: string;
  target?: string;
  delta_x?: number;
  delta_y?: number;
}

export interface RemoteActionResult {
  ok: boolean;
  action: string;
  px: number;
  py: number;
  latency_ms: number;
  message?: string;
}

interface RemoteFrameResult {
  blobUrl: string;
  width: number;
  height: number;
  captureMs: number;
}

/**
 * Maps client pointer coordinates inside an element bounding box into clamped normalized [0, 1] space.
 */
export function mapPointerToNormalized(
  clientX: number,
  clientY: number,
  rect: { left: number; top: number; width: number; height: number },
): { x: number; y: number } {
  if (!Number.isFinite(rect.width) || !Number.isFinite(rect.height) || rect.width <= 0 || rect.height <= 0) {
    return { x: 0.5, y: 0.5 };
  }
  const x = Math.min(1, Math.max(0, (clientX - rect.left) / rect.width));
  const y = Math.min(1, Math.max(0, (clientY - rect.top) / rect.height));
  return { x, y };
}

export async function fetchRemoteStatus(): Promise<RemoteHostStatus> {
  return fetchJSON<RemoteHostStatus>("/api/v2/remote/status");
}

export async function fetchRemoteFrame(
  maxWidth = 1080,
  quality = 68,
  signal?: AbortSignal,
): Promise<RemoteFrameResult> {
  const res = await workspaceFetch(`/api/v2/remote/frame?w=${maxWidth}&q=${quality}&t=${Date.now()}`, {
    credentials: "same-origin",
    cache: "no-store",
    signal,
  });
  if (!res.ok) {
    if (res.status === 404) {
      throw new Error("HTTP 404: Remote screen API not enabled on host obserpd yet — update and restart obserpd");
    }
    const errPayload = (await res.json().catch(() => null)) as { error?: string; message?: string } | null;
    const msg = errPayload?.message || errPayload?.error || `HTTP ${res.status}`;
    throw new Error(`HTTP ${res.status}: ${msg}`);
  }
  const blob = await res.blob();
  const width = Number(res.headers.get("X-Remote-Width") || 0) || 1280;
  const height = Number(res.headers.get("X-Remote-Height") || 0) || 800;
  const captureMs = Number(res.headers.get("X-Remote-Capture-Ms") || 0) || 0;
  return {
    blobUrl: URL.createObjectURL(blob),
    width,
    height,
    captureMs,
  };
}

export async function sendRemoteAction(payload: RemoteActionPayload): Promise<RemoteActionResult> {
  return fetchJSON<RemoteActionResult>("/api/v2/remote/action", {
    method: "POST",
    body: JSON.stringify(payload),
  });
}
