import { useEffect, useRef, useState } from "react";
import { workspaceFetch } from "../../lib/workspaceFetch";
import { notifyUnauthorized } from "../../lib/api";
import { requestNativeMediaPermissions } from "../../lib/platform";
import {
  VOICE_NEEDS_MAC_EN,
  VOICE_NEEDS_MAC_TH,
  pickVoiceMime,
  preferAppleMp4Voice,
  VOICE_CANNOT_ARM_TH,
  VOICE_ERRORS_TH,
  VOICE_MAX_MS,
  VOICE_TOO_SHORT_TH,
  voiceClipTooShort,
  VoiceError,
  voiceErrorText,
  voiceFailureAction,
} from "../../lib/kbAssistant";

export const DICTATION_SEGMENT_MS = VOICE_MAX_MS;

export interface VoiceTranscriptResult {
  transcript: string;
  language: string;
  duration_ms: number;
  /** The speech model that answered, when the server names it. */
  model?: string;
}

export type DictationState = "idle" | "recording" | "transcribing";

export interface SegmentedDictationOptions {
  /** Max duration per segment before seamless rollover (default 55s, under server 60s cap). */
  segmentMs?: number;
  mode?: "dictate" | "transcribe";
  onStream?: (stream: MediaStream) => void;
  /** Override minimum clip duration check (mainly for unit tests). */
  minClipMs?: number;
  onSegment: (result: VoiceTranscriptResult) => void;
  onStateChange?: (state: DictationState) => void;
  onError?: (message: string, action: "stop" | "keep") => void;
}

export interface SegmentedDictationController {
  start: () => Promise<boolean>;
  stop: () => Promise<void>;
  cancel: () => void;
}

/** Appends a newly transcribed segment cleanly into an existing KB draft body. */
export function appendTranscriptSegment(existing: string, segment: string): string {
  const clean = segment.trim();
  if (!clean) return existing;
  const base = existing.replace(/\s+$/, "");
  if (!base) return clean;
  return `${base}\n\n${clean}`;
}

/** Suggests a concise KB title from the first transcript line when the draft title is blank. */
export function suggestTitleFromTranscript(existingTitle: string, transcript: string, maxLen = 80): string {
  if (existingTitle.trim()) return existingTitle;
  const firstLine = transcript.trim().split(/\r?\n/)[0]?.trim() ?? "";
  if (!firstLine) return "";
  return firstLine.length > maxLen ? firstLine.slice(0, maxLen).trimEnd() : firstLine;
}

/** Posts one recorded audio segment to POST /api/v2/ai/voice/transcribe?mode=transcribe. */
export async function transcribeDictationClip(
  clip: Blob,
  signal?: AbortSignal,
  mode: "transcribe" | "dictate" = "transcribe",
): Promise<VoiceTranscriptResult> {
  const res = await workspaceFetch(`/api/v2/ai/voice/transcribe?mode=${mode}`, {
    method: "POST",
    credentials: "same-origin",
    signal,
    headers: { "Content-Type": clip.type.split(";")[0] || "audio/webm" },
    body: clip,
  });
  if (!res.ok) {
    if (res.status === 401) notifyUnauthorized();
    const body = (await res.json().catch(() => ({}))) as { error?: unknown };
    throw new VoiceError(res.status, typeof body.error === "string" ? body.error : `HTTP ${res.status}`);
  }
  const data = (await res.json()) as {
    transcript?: unknown;
    text?: unknown;
    language?: unknown;
    duration_ms?: unknown;
    model?: unknown;
  };
  const transcript =
    typeof data.transcript === "string"
      ? data.transcript
      : typeof data.text === "string"
        ? data.text
        : "";
  return {
    transcript,
    language: typeof data.language === "string" ? data.language : "th",
    duration_ms: typeof data.duration_ms === "number" ? data.duration_ms : 0,
    ...(typeof data.model === "string" && data.model ? { model: data.model } : {}),
  };
}

export function voiceDictationSupported(): boolean {
  return (
    typeof navigator !== "undefined" &&
    Boolean(navigator.mediaDevices?.getUserMedia) &&
    typeof MediaRecorder !== "undefined" &&
    pickVoiceMime((t) => MediaRecorder.isTypeSupported(t)) !== null
  );
}

/**
 * Multi-segment voice dictation controller.
 * Records via MediaRecorder in <=55s segments (under the server 60s cap) and uploads each
 * segment sequentially in spoken order so long voice notes append cleanly into a KB draft.
 */
export function createSegmentedDictation(opts: SegmentedDictationOptions): SegmentedDictationController {
  const segmentMs = opts.segmentMs ?? DICTATION_SEGMENT_MS;
  let stream: MediaStream | null = null;
  let recorder: MediaRecorder | null = null;
  let rolloverTimer: ReturnType<typeof setTimeout> | null = null;
  let abortCtrl: AbortController | null = null;
  let active = false;
  let cancelled = false;
  let mime = "";
  let segmentCount = 0;
  let stoppedAt: number | undefined;
  let pendingClips = 0;
  let uploadQueue: Promise<void> = Promise.resolve();

  const setState = (s: DictationState) => opts.onStateChange?.(s);

  const clearTimer = () => {
    if (rolloverTimer !== null) {
      clearTimeout(rolloverTimer);
      rolloverTimer = null;
    }
  };

  const releaseStream = () => {
    stream?.getTracks().forEach((t) => t.stop());
    stream = null;
  };

  const recorderFailed = () => {
    if (cancelled) return;
    cancelled = true;
    active = false;
    clearTimer();
    abortCtrl?.abort();
    releaseStream();
    opts.onError?.(VOICE_CANNOT_ARM_TH, "stop");
  };

  const uploadClip = async (clip: Blob, elapsedMs: number, isFinal: boolean) => {
    const tooShort =
      opts.minClipMs !== undefined
        ? elapsedMs < opts.minClipMs || clip.size < 1024
        : voiceClipTooShort(elapsedMs, clip.size);

    if (tooShort) {
      // A live question is sent as a whole. Never dispatch a partial command.
      if (opts.mode === "dictate" || (isFinal && segmentCount === 0)) {
        opts.onError?.(VOICE_TOO_SHORT_TH, "keep");
      }
      return;
    }

    const result = await transcribeDictationClip(clip, abortCtrl?.signal, opts.mode);
    if (cancelled) return;
    segmentCount += 1;
    if (result.transcript.trim()) opts.onSegment(result);
    else if (opts.mode === "dictate") opts.onError?.(VOICE_ERRORS_TH.no_speech, "keep");
  };

  const startSegment = () => {
    if (!stream || !active || cancelled) return;
    const chunks: Blob[] = [];
    const startedAt = Date.now();
    const rec = new MediaRecorder(stream, { mimeType: mime });
    recorder = rec;
    let rolledOver = false;

    rec.ondataavailable = (e) => {
      if (e.data && e.data.size > 0) chunks.push(e.data);
    };

    const stopped = new Promise<number>(resolve => {
      rec.onstop = () => {
        if (!rolledOver && active) recorderFailed();
        resolve(rolledOver ? segmentMs : (stoppedAt ?? Date.now()) - startedAt);
      };
    });
    rec.onerror = recorderFailed;
    rec.start();
    // Queue in recording order, since stop events from two recorders may arrive out of order.
    pendingClips += 1;
    uploadQueue = uploadQueue
      .then(async () => {
        const elapsedMs = await stopped;
        if (!cancelled) await uploadClip(new Blob(chunks, { type: rec.mimeType || mime }), elapsedMs, !rolledOver);
      })
      .catch((err: unknown) => {
        if (!cancelled) opts.onError?.(voiceErrorText(err), voiceFailureAction(err));
      })
      .finally(() => {
        pendingClips -= 1;
        if (!active && !cancelled && !pendingClips) setState("idle");
      });
    clearTimer();
    rolloverTimer = setTimeout(() => {
      if (!active || cancelled || rec.state !== "recording") return;
      rolledOver = true;
      try {
        rec.stop();
        startSegment();
      } catch {
        recorderFailed();
      }
    }, segmentMs);
  };

  return {
    async start(): Promise<boolean> {
      if (active) return true;
      const picked =
        typeof MediaRecorder !== "undefined"
          ? pickVoiceMime((t) => MediaRecorder.isTypeSupported(t), preferAppleMp4Voice())
          : null;
      if (!picked || !navigator.mediaDevices?.getUserMedia) {
        opts.onError?.(VOICE_CANNOT_ARM_TH, "keep");
        return false;
      }
      cancelled = false;
      const nativePerm = await requestNativeMediaPermissions(["microphone"], { openSettingsIfDenied: true });
      if (cancelled) return false;
      if (nativePerm && nativePerm.microphone !== "authorized") {
        opts.onError?.(VOICE_CANNOT_ARM_TH, "keep");
        return false;
      }
      try {
        stream = await navigator.mediaDevices.getUserMedia({
          audio: opts.onStream ? { echoCancellation: true, noiseSuppression: true } : true,
        });
      } catch {
        if (!cancelled) opts.onError?.(VOICE_CANNOT_ARM_TH, "keep");
        return false;
      }
      if (cancelled) {
        releaseStream();
        return false;
      }
      opts.onStream?.(stream);
      mime = picked;
      active = true;
      segmentCount = 0;
      stoppedAt = undefined;
      abortCtrl = new AbortController();
      setState("recording");
      startSegment();
      return true;
    },

    async stop(): Promise<void> {
      if (!active) {
        await uploadQueue;
        return;
      }
      active = false;
      stoppedAt = Date.now();
      clearTimer();
      const rec = recorder;
      recorder = null;
      if (rec && rec.state === "recording") {
        setState("transcribing");
        try {
          rec.stop();
        } catch {
          recorderFailed();
          return;
        }
      }
      releaseStream();
      await uploadQueue;
    },

    cancel(): void {
      cancelled = true;
      active = false;
      clearTimer();
      abortCtrl?.abort();
      abortCtrl = null;
      const rec = recorder;
      recorder = null;
      if (rec && rec.state === "recording") {
        try {
          rec.stop();
        } catch {
          // ignore teardown errors
        }
      }
      releaseStream();
      setState("idle");
    },
  };
}

export interface VoiceToKbButtonProps {
  onTranscript: (text: string, meta: { language: string; durationMs: number; segmentCount: number }) => void;
  disabled?: boolean;
  minClipMs?: number;
}

export function VoiceToKbButton({ onTranscript, disabled = false, minClipMs }: VoiceToKbButtonProps) {
  const [state, setState] = useState<DictationState | "waiting" | "cancelled" | "finished">("idle");
  const [segments, setSegments] = useState(0);
  const [elapsedSec, setElapsedSec] = useState(0);
  const [error, setError] = useState<string | null>(null);

  const onTranscriptRef = useRef(onTranscript);
  onTranscriptRef.current = onTranscript;
  const segmentsRef = useRef(0);
  const ctrlRef = useRef<SegmentedDictationController | null>(null);
  const buttonRef = useRef<HTMLButtonElement>(null);

  useEffect(() => {
    return () => {
      const ctrl = ctrlRef.current;
      ctrlRef.current = null;
      ctrl?.cancel();
    };
  }, []);

  useEffect(() => {
    if (state === "cancelled") buttonRef.current?.focus();
    if (state !== "recording") {
      setElapsedSec(0);
      return;
    }
    const id = setInterval(() => setElapsedSec((s) => s + 1), 1000);
    return () => clearInterval(id);
  }, [state]);

  // Start once per deliberate request, after the editor's mount effects have settled.
  useEffect(() => {
    if (state !== "waiting" || ctrlRef.current) return;
    setError(null);
    segmentsRef.current = 0;
    setSegments(0);

    const ctrl = createSegmentedDictation({
      segmentMs: DICTATION_SEGMENT_MS,
      minClipMs,
      onSegment: (res) => {
        if (ctrlRef.current !== ctrl) return;
        segmentsRef.current += 1;
        setSegments(segmentsRef.current);
        onTranscriptRef.current(res.transcript, {
          language: res.language,
          durationMs: res.duration_ms,
          segmentCount: segmentsRef.current,
        });
      },
      onStateChange: (next) => {
        if (ctrlRef.current !== ctrl) return;
        if (next === "idle") ctrlRef.current = null;
        setState(next === "idle" ? "finished" : next);
      },
      onError: (msg, action) => {
        if (ctrlRef.current !== ctrl) return;
        setError(msg);
        if (action === "stop") ctrl.cancel();
      },
    });
    ctrlRef.current = ctrl;
    void ctrl.start().catch(() => {
      if (ctrlRef.current === ctrl) setError(VOICE_CANNOT_ARM_TH);
      return false;
    }).then(started => {
      if (started || ctrlRef.current !== ctrl) return;
      ctrl.cancel();
      setState("idle");
    });
  }, [state, minClipMs]);

  if (!voiceDictationSupported()) {
    return null;
  }

  const th = document.documentElement.lang !== "en";
  const recording = state === "recording";
  const pending = state === "waiting" || state === "transcribing";
  const cancel = () => {
    ctrlRef.current?.cancel();
    setState("cancelled");
    setError(null);
  };
  const seconds = DICTATION_SEGMENT_MS / 1000;
  const timing = th ? `ระบบแบ่งเสียงเป็นช่วงละไม่เกิน ${seconds} วินาที แล้วส่งไปถอดเสียงอัตโนมัติ`
    : `Audio is sent automatically for transcription in segments of up to ${seconds} seconds.`;
  const status = () => {
    if (state === "waiting") return th ? "กำลังรอสิทธิ์ใช้ไมโครโฟน" : "Waiting for microphone access";
    if (recording) return th ? "กำลังอัดเสียง" : "Recording";
    if (state === "transcribing") return th ? "กำลังถอดเสียง" : "Transcribing";
    if (state === "cancelled") return th ? "ยกเลิกแล้ว ข้อความที่เพิ่มไว้ยังแก้ไขได้" : "Canceled. Text already added stays editable.";
    if (state === "finished" && !segments && !error) return th ? "ไม่มีข้อความเพิ่ม ลองอัดใหม่ได้" : "No text added. Try recording again.";
    return "";
  };
  const errorText = () => {
    if (th) return error;
    if (error === VOICE_CANNOT_ARM_TH) return "Could not open the microphone. Check access or type instead.";
    if (error === VOICE_TOO_SHORT_TH) return "Recording too short. Speak before stopping.";
    if (error === VOICE_ERRORS_TH.no_speech) return "No speech detected. Try speaking closer to the microphone.";
    if (error === VOICE_ERRORS_TH.patient_data_blocked) return "Audio was blocked because it may contain a patient ID.";
    if (error === VOICE_NEEDS_MAC_TH) return VOICE_NEEDS_MAC_EN;
    return "Transcription failed. Try again or type instead.";
  };

  return (
    <div className="kb-voice-bar" data-testid="voice-to-kb-panel" style={{ display: "grid", gap: 6 }}>
      <div className="kb-actions">
        <button
          ref={buttonRef}
          type="button"
          className={recording ? "cl-btn cl-btn-primary" : "cl-btn"}
          disabled={disabled || pending}
          aria-pressed={recording}
          data-testid="voice-to-kb-btn"
          onClick={() => recording ? void ctrlRef.current?.stop() : setState("waiting")}
        >
          {recording ? (th ? "หยุดและถอดเสียง" : "Stop and transcribe")
            : (th ? "อัดเสียงเป็นข้อความ (Voice to KB)" : "Start recording")}
        </button>
        {(recording || pending) && (
          <button type="button" className="cl-btn" data-testid="voice-to-kb-cancel" onClick={cancel}>
            {state === "transcribing" ? (th ? "ยกเลิกการถอดเสียง" : "Cancel transcription")
              : (th ? "ยกเลิกการอัดเสียง" : "Cancel recording")}
          </button>
        )}
        {recording && <strong role="timer" style={{ alignSelf: "center" }}>{elapsedSec} {th ? "วินาที" : "seconds"}</strong>}
      </div>
      <strong role="status" data-testid="voice-to-kb-status">
        {status()}
        {segments > 0 && state !== "cancelled" && <>
          {(recording || pending) && " · "}
          {th ? `เพิ่มข้อความแล้ว ${segments} ช่วง` : `${segments} ${segments === 1 ? "segment" : "segments"} added`}
        </>}
      </strong>
      {!pending && <span>{timing}</span>}
      {recording || pending ? (
        <span>{th ? "เมื่อยกเลิก ระบบจะไม่เพิ่มผลที่ยังรออยู่ ข้อความที่เพิ่มไว้ยังแก้ไขได้"
          : "Cancel to skip pending results. Text already added stays editable."}</span>
      ) : (
        <span className="kb-note">{th ? "รองรับภาษาไทย/อังกฤษ ข้อความจะถูกต่อท้ายลงในเนื้อหาบทความให้ตรวจสอบก่อนบันทึก"
          : "Thai and English text is appended to the article for review before saving."}</span>
      )}
      {error ? (
        <div className="cl-auth-alert" role="alert" data-testid="voice-to-kb-error">
          {errorText()}
        </div>
      ) : null}
    </div>
  );
}
