import { useMutation, useQuery } from "@tanstack/react-query";
import { AlertTriangle, ArrowUp, Eye, Monitor, MousePointerClick, Pause, Play, RefreshCw } from "lucide-react";
import { useCallback, useEffect, useRef, useState, type FormEvent, type PointerEvent } from "react";
import { useAuthSession } from "../AuthGate";
import { MenuItem, MoreMenu } from "../Menu";
import { useToast } from "../ToastProvider";
import { useI18n } from "../../lib/i18n";
import {
  fetchRemoteFrame,
  fetchRemoteStatus,
  mapPointerToNormalized,
  sendRemoteAction,
  type RemoteActionResult,
  type RemoteActionType,
} from "./remoteClient";

type PointerActionMode = "click" | "double_click" | "right_click" | "scroll";

const POINTER_MODES: Array<[PointerActionMode, string, string]> = [
  ["click", "คลิก", "Click"],
  ["double_click", "ดับเบิลคลิก", "Double click"],
  ["right_click", "คลิกขวา", "Right click"],
  ["scroll", "เลื่อน", "Scroll"],
];

/** What the last action did, in words: the readout never shows an action code. */
const ACTION_WORD: Record<string, [string, string]> = {
  click: ["คลิก", "Click"],
  double_click: ["ดับเบิลคลิก", "Double click"],
  right_click: ["คลิกขวา", "Right click"],
  scroll: ["เลื่อน", "Scroll"],
  key: ["กดปุ่ม", "Key"],
  type: ["พิมพ์", "Type"],
  quick_action: ["ปลุกจอ", "Wake"],
};

const KEYS: Array<{ key: string; th: string; en: string }> = [
  { key: "enter", th: "กด Enter", en: "Enter" },
  { key: "escape", th: "กด Esc", en: "Esc" },
  { key: "tab", th: "กด Tab", en: "Tab" },
  { key: "backspace", th: "ลบ (⌫)", en: "Backspace (⌫)" },
  { key: "cmd+r", th: "โหลดใหม่ (⌘R)", en: "Reload (⌘R)" },
  { key: "cmd+space", th: "เปิดค้นหา (⌘Space)", en: "Spotlight (⌘Space)" },
  { key: "up", th: "ลูกศรขึ้น (↑)", en: "Arrow up (↑)" },
  { key: "down", th: "ลูกศรลง (↓)", en: "Arrow down (↓)" },
];

interface TapRipple {
  id: number;
  x: number;
  y: number;
}

export default function RemoteServerDeck() {
  const { locale, t } = useI18n();
  const th = locale === "th";
  const { ready } = useAuthSession();
  const { pushToast } = useToast();

  const [live, setLive] = useState(true);
  const [refresh, setRefresh] = useState({ count: 0, text: "", busy: false });
  const [armed, setTakeover] = useState(false);
  const [actionMode, setActionMode] = useState<PointerActionMode>("click");
  const [zoom, setZoom] = useState<1 | 1.75 | 2.5>(1);
  const [typeText, setTypeText] = useState("");
  const [frameUrl, setFrameUrl] = useState<string | null>(null);
  const [frameDims, setFrameDims] = useState<{ w: number; h: number; ms: number }>({
    w: 1280,
    h: 800,
    ms: 0,
  });
  const [frameErr, setFrameErr] = useState<string | null>(null);
  const [lastResult, setLastResult] = useState<RemoteActionResult | null>(null);
  const [ripple, setRipple] = useState<TapRipple | null>(null);
  const [observeNudge, setObserveNudge] = useState(false);

  const imgRef = useRef<HTMLImageElement>(null);
  const prevUrlRef = useRef<string | null>(null);
  const pointerDownRef = useRef<{ x: number; y: number } | null>(null);
  const inflightRef = useRef<Promise<boolean> | null>(null);
  const nudgeTimerRef = useRef<number | null>(null);

  const statusQuery = useQuery({
    queryKey: ["remote", "status"],
    queryFn: fetchRemoteStatus,
    enabled: ready,
    staleTime: 15_000,
    retry: false,
  });

  // Stream frames only when the host supports capture and has screen recording permission (avoids 501/403 polling).
  const st = statusQuery.isError ? undefined : statusQuery.data;
  const supported = ready && st?.supported === true && st.simulated !== true;
  const canStream = supported && st.screen_recording_granted === true;
  const canControl = supported && st.accessibility_granted === true;
  const canWake = supported && st.quick_actions?.includes("wake_display");
  const takeover = canControl && armed;
  useEffect(() => {
    if (!canControl) setTakeover(false);
  }, [canControl]);

  const loadFrame = useCallback(() => {
    if (!canStream) return;
    if (inflightRef.current) return inflightRef.current;
    const request = fetchRemoteFrame(zoom > 1 ? 1440 : 1080, 68).then(next => {
      if (prevUrlRef.current) URL.revokeObjectURL(prevUrlRef.current);
      prevUrlRef.current = next.blobUrl;
      setFrameUrl(next.blobUrl);
      setFrameDims({ w: next.width, h: next.height, ms: next.captureMs });
      setFrameErr(null);
      return true;
    }).catch(() => {
      setFrameErr(th ? "โหลดภาพหน้าจอไม่ได้" : "Unable to load remote frame");
      return false;
    }).finally(() => { inflightRef.current = null; });
    inflightRef.current = request;
    return request;
  }, [canStream, th, zoom]);

  useEffect(() => {
    return () => {
      if (prevUrlRef.current) {
        URL.revokeObjectURL(prevUrlRef.current);
        prevUrlRef.current = null;
      }
      if (nudgeTimerRef.current) {
        window.clearTimeout(nudgeTimerRef.current);
      }
    };
  }, []);

  useEffect(() => {
    if (!canStream || !live) return;
    void loadFrame();
    const ms = takeover ? 950 : 1400;
    const id = window.setInterval(() => {
      void loadFrame();
    }, ms);
    return () => window.clearInterval(id);
  }, [live, loadFrame, canStream, takeover]);

  const actionMutation = useMutation({
    mutationFn: sendRemoteAction,
    onSuccess: setLastResult,
    onError: (err) => {
      const msg = err instanceof Error ? err.message : th ? "ส่งคำสั่งไม่สำเร็จ" : "Remote action failed";
      pushToast(msg, "error");
    },
  });

  useEffect(() => {
    if (!live || !lastResult || !canStream) return;
    const id = window.setTimeout(() => void loadFrame(), 60);
    return () => window.clearTimeout(id);
  }, [lastResult, live, canStream, loadFrame]);

  const handleScreenPointerDown = (e: PointerEvent<HTMLImageElement>) => {
    pointerDownRef.current = { x: e.clientX, y: e.clientY };
  };

  const handleScreenPointerUp = (e: PointerEvent<HTMLImageElement>) => {
    const start = pointerDownRef.current;
    pointerDownRef.current = null;
    if (start && Math.hypot(e.clientX - start.x, e.clientY - start.y) > 8) {
      return;
    }
    if (!takeover) {
      setObserveNudge(true);
      if (nudgeTimerRef.current) window.clearTimeout(nudgeTimerRef.current);
      nudgeTimerRef.current = window.setTimeout(() => setObserveNudge(false), 1100);
      return;
    }
    const imgEl = imgRef.current;
    if (!imgEl) return;
    const { x, y } = mapPointerToNormalized(e.clientX, e.clientY, imgEl.getBoundingClientRect());
    setRipple({ id: Date.now(), x, y });
    actionMutation.mutate({
      action: actionMode as RemoteActionType,
      x,
      y,
      delta_y: actionMode === "scroll" ? -200 : undefined,
    });
  };

  const triggerKey = (key: string) => {
    actionMutation.mutate({ action: "key", key });
  };

  const handleTypeSubmit = (e: FormEvent) => {
    e.preventDefault();
    const trimmed = typeText.trim();
    if (!trimmed) return;
    setTypeText("");
    actionMutation.mutate({ action: "type", text: trimmed });
  };

  const refreshPreview = async () => {
    setRefresh(prev => ({ ...prev, busy: true }));
    const ok = canStream ? await loadFrame() : (await statusQuery.refetch()).isSuccess;
    const text = !ok ? (th ? "รีเฟรชไม่สำเร็จ" : "Refresh failed")
      : canStream ? (th ? "รีเฟรชภาพแล้ว" : "Frame refreshed") : (th ? "ตรวจสถานะแล้ว" : "Status checked");
    setRefresh(prev => ({ count: prev.count + 1, text, busy: false }));
  };
  const hostName = (supported && st.hostname) || (th ? "เซิร์ฟเวอร์" : "Server");
  const permMissing = supported && (!st.screen_recording_granted || !st.accessibility_granted);
  const permNoteTh = !st?.screen_recording_granted && !st?.accessibility_granted
    ? "ต้องเปิดสิทธิ์บันทึกหน้าจอและการช่วยการเข้าถึงในตั้งค่าระบบของ Mac ก่อนควบคุมหน้าจอ"
    : !st?.screen_recording_granted
      ? "ต้องเปิดสิทธิ์บันทึกหน้าจอในตั้งค่าระบบของ Mac ก่อนแสดงภาพหน้าจอ"
      : "ต้องเปิดสิทธิ์การช่วยการเข้าถึงในตั้งค่าระบบของ Mac ก่อนส่งคลิกและแป้นพิมพ์";

  return (
    <div className="cl-remote-shell" data-testid="remote-control-deck">
      {/* Header Status + Explicit Takeover Safety Bar */}
      <div className="cl-remote-head">
        <div className="cl-remote-host-pill max-w-full">
          <span
            className="cl-badge-dot"
            style={{ background: canStream && !frameErr ? "var(--ok)" : "var(--warn)", flexShrink: 0 }}
          />
          <span className="truncate font-semibold text-sm">{hostName}</span>
          {canStream && frameUrl && <span className="tabular-nums text-xs text-[var(--muted-ink)]">
            {frameDims.w}×{frameDims.h} · {frameDims.ms}ms
          </span>}
        </div>

        <div className="cl-row" style={{ gap: 6, flexWrap: "wrap" }}>
          <button
            type="button"
            className="cl-exec-icon-btn"
            style={{ width: 44, height: 44, border: "1px solid var(--exec-line, var(--border))", background: "var(--exec-pill-bg, var(--card))" }}
            aria-label={live ? (th ? "หยุดสตรีมชั่วคราว" : "Pause live stream") : (th ? "เริ่มสตรีมต่อ" : "Resume live stream")}
            data-testid="remote-poll-toggle"
            onClick={() => setLive((v) => !v)}
          >
            {live ? <Pause size={16} aria-hidden /> : <Play size={16} aria-hidden />}
          </button>
          <button
            type="button"
            className="cl-exec-icon-btn"
            style={{ width: 44, height: 44, border: "1px solid var(--exec-line, var(--border))", background: "var(--exec-pill-bg, var(--card))" }}
            aria-label={t("refresh")}
            data-testid="remote-refresh-btn"
            disabled={!ready || refresh.busy || statusQuery.isFetching}
            onClick={refreshPreview}
          >
            <RefreshCw size={16} aria-hidden />
          </button>
          <button
            type="button"
            className={`cl-remote-takeover-btn${takeover ? " is-active" : ""}`}
            disabled={!canControl}
            data-testid="remote-takeover-toggle"
            aria-pressed={takeover}
            onClick={() => setTakeover((v) => !v)}
          >
            {takeover ? <MousePointerClick size={15} aria-hidden /> : <Eye size={15} aria-hidden />}
            <span>
              {takeover
                ? th
                  ? "ควบคุมอยู่"
                  : "Takeover On"
                : th
                  ? "ดูอย่างเดียว"
                  : "Observe"}
            </span>
          </button>
        </div>
      </div>

      <div role="status" className="text-xs" data-testid="remote-refresh-status">
        {!live ? (th ? "พักภาพอัตโนมัติ" : "Paused") : canStream ? (th ? "รีเฟรชอัตโนมัติ" : "Auto refresh") : null}
        {refresh.busy ? (th ? " กำลังตรวจ…" : " Checking…") : refresh.text && ` ${refresh.text} · ${refresh.count}`}
      </div>

      {/* Permission / Host Guidance */}
      {permMissing ? (
        <div className="cl-auth-alert flex items-center gap-2 text-xs" role="status" data-testid="remote-permission-note">
          <AlertTriangle size={15} aria-hidden style={{ flexShrink: 0 }} />
          <span>
            {th
              ? permNoteTh
              : `Grant ${!st.screen_recording_granted ? "Screen Recording " : ""}${!st.accessibility_granted ? "Accessibility " : ""}in macOS System Settings on host Mac.`}
          </span>
        </div>
      ) : null}

      {st && !supported ? (
        <div className="cl-auth-alert text-xs" role="status" data-testid="remote-unsupported">
          {th
            ? "เครื่องนี้ยังเปิดให้ควบคุมหน้าจอจากระยะไกลไม่ได้ ใช้ได้กับแอป obserp บน Mac ที่เปิดสิทธิ์บันทึกหน้าจอแล้ว"
            : "This host cannot share its screen. Remote control works with the obserp app on a Mac with screen recording allowed."}
        </div>
      ) : frameErr ? (
        <div className="cl-auth-alert text-xs" role="alert">
          {frameErr}
        </div>
      ) : null}

      {/* Interactive Remote Screen Viewport */}
      <div className={`cl-remote-viewport${takeover ? " is-takeover" : ""}`} data-testid="remote-viewport">
        <div className="cl-remote-zoom-bar" role="group" aria-label={th ? "ซูมและสถานะหน้าจอ" : "Screen zoom and mode"}>
          {/* The takeover button above switches modes; this only says which one is on. */}
          <span
            role="status"
            className={`cl-remote-mode-badge${takeover ? " is-takeover" : ""}${observeNudge ? " is-nudge" : ""}`}
            data-testid="remote-mode-badge"
          >
            {takeover ? <MousePointerClick size={13} aria-hidden /> : <Eye size={13} aria-hidden />}
            <span>
              {takeover
                ? th
                  ? "แตะจอเพื่อคลิกได้"
                  : "Tap screen to act"
                : observeNudge
                  ? th
                    ? "กดปุ่มควบคุมด้านบนก่อน"
                    : "Turn on Takeover first"
                  : th
                    ? "โหมดดูอย่างเดียว"
                    : "View only"}
            </span>
          </span>
          <select
            className="cl-input cl-remote-select min-w-0 max-w-full text-base"
            data-testid="remote-zoom"
            aria-label={th ? "ซูม" : "Zoom"}
            value={zoom}
            onChange={(e) => setZoom(Number(e.target.value) as 1 | 1.75 | 2.5)}
          >
            {([1, 1.75, 2.5] as const).map((z) => (
              <option key={z} value={z}>
                {th ? `ซูม ${z}×` : `Zoom ${z}×`}
              </option>
            ))}
          </select>
        </div>

        <div className="cl-remote-scroll-area">
          <div className="cl-remote-img-wrap" style={{ width: `${zoom * 100}%` }}>
            {canStream && frameUrl ? (
              <img
                ref={imgRef}
                src={frameUrl}
                alt={`${hostName} remote display`}
                className="cl-remote-img"
                data-testid="remote-screen-img"
                draggable={false}
                onPointerDown={handleScreenPointerDown}
                onPointerUp={handleScreenPointerUp}
              />
            ) : (
              <div className="cl-remote-placeholder" style={{ minHeight: 240 }}>
                <Monitor size={24} aria-hidden />
                <span className="text-xs">
                  {st && !supported
                    ? th
                      ? "เครื่องนี้ไม่รองรับการแชร์หน้าจอ"
                      : "Screen sharing is not supported on this host"
                    : st && !st.screen_recording_granted
                      ? th
                        ? "รอเปิดสิทธิ์บันทึกหน้าจอบนเครื่อง Mac"
                        : "Waiting for Screen Recording permission on host Mac"
                      : statusQuery.isError ? t("loadFailed") : !live ? (th ? "พักภาพอัตโนมัติ" : "Paused") : frameErr || (th ? "กำลังเชื่อมต่อหน้าจอเซิร์ฟเวอร์..." : "Connecting to server display...")}
                </span>
              </div>
            )}
            {ripple ? (
              <span
                key={ripple.id}
                className="cl-remote-ripple"
                data-testid="remote-tap-ripple"
                style={{ left: `${ripple.x * 100}%`, top: `${ripple.y * 100}%` }}
              />
            ) : null}
          </div>
        </div>
      </div>

      {/* Pointer mode, then every key and one-off action in a single ⋯ menu. */}
      {(canControl || canWake) && <div className="cl-remote-status-row">
        <div className="cl-remote-mode-strip min-w-0 max-w-full flex-wrap">
          {canControl && <select
            className="cl-input cl-remote-select min-w-0 max-w-full text-base"
            data-testid="remote-mode"
            aria-label={th ? "รูปแบบการคลิก" : "Pointer mode"}
            value={actionMode}
            onChange={(e) => setActionMode(e.target.value as PointerActionMode)}
          >
            {POINTER_MODES.map(([mode, thLabel, enLabel]) => (
              <option key={mode} value={mode}>
                {th ? thLabel : enLabel}
              </option>
            ))}
          </select>}
          <MoreMenu portal testId="remote-keys" label={th ? "ปุ่มลัดเซิร์ฟเวอร์" : "Server quick keys"}>
            {canControl && KEYS.map((k) => (
              <MenuItem key={k.key} testId={`remote-key-${k.key}`} onSelect={() => triggerKey(k.key)}>
                {th ? k.th : k.en}
              </MenuItem>
            ))}
            {canControl && <MenuItem testId="remote-scroll-up" onSelect={() => actionMutation.mutate({ action: "scroll", x: 0.5, y: 0.5, delta_y: 260 })}>
              {th ? "เลื่อนขึ้น" : "Scroll up"}
            </MenuItem>}
            {canControl && <MenuItem testId="remote-scroll-down" onSelect={() => actionMutation.mutate({ action: "scroll", x: 0.5, y: 0.5, delta_y: -260 })}>
              {th ? "เลื่อนลง" : "Scroll down"}
            </MenuItem>}
            {canWake && <MenuItem testId="remote-quick-wake" onSelect={() => actionMutation.mutate({ action: "quick_action", target: "wake_display" })}>
              {th ? "ปลุกจอ" : "Wake display"}
            </MenuItem>}
          </MoreMenu>
        </div>
        {lastResult ? (
          <span className="cl-remote-coords tabular-nums" data-testid="remote-last-result">
            {ACTION_WORD[lastResult.action]?.[th ? 0 : 1] ?? (th ? "คำสั่ง" : "Action")} ({lastResult.px}, {lastResult.py}) · {lastResult.latency_ms}ms
          </span>
        ) : null}
      </div>}

      {/* Docked 16px Unicode Text Input Composer */}
      {canControl && <form onSubmit={handleTypeSubmit} className="cl-exec-composer cl-remote-composer">
        <input
          name="remote_type_text"
          className="cl-exec-composer-input"
          data-testid="remote-type-input"
          placeholder={th ? "พิมพ์ส่งเข้าเซิร์ฟเวอร์" : "Type text directly to server screen..."}
          value={typeText}
          onChange={(e) => setTypeText(e.target.value)}
        />
        <button
          type="submit"
          className="cl-exec-composer-send"
          data-testid="remote-type-send"
          aria-label={th ? "ส่งข้อความเข้าเซิร์ฟเวอร์" : "Send text to server"}
          disabled={!typeText.trim() || actionMutation.isPending}
        >
          <ArrowUp size={16} aria-hidden />
        </button>
      </form>}
    </div>
  );
}
