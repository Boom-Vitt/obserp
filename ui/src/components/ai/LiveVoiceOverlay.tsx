import { onlineManager } from "@tanstack/react-query";
import { Mic, Square, Volume2, VolumeX, X } from "lucide-react";
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { VOICE_CANNOT_ARM_TH, VOICE_NEEDS_MAC_EN, VOICE_NEEDS_MAC_TH } from "../../lib/kbAssistant";
import type { AiBot } from "../../lib/aiBotsApi";
import { workspaceFetch } from "../../lib/workspaceFetch";
import { BotBadge, BotIcon } from "./BotIcon";
import { getRunFromSnapshot, isRunActive, useChatStreamSnapshot } from "./chatStreamStore";
import {
  appendTranscriptSegment,
  createSegmentedDictation,
  type DictationState,
  type SegmentedDictationController,
} from "./VoiceToKbButton";

type AudioCtor = typeof AudioContext;

/** Plays the spoken reply through the overlay's AudioContext (unlocked by a tap on iOS), else an <audio>, else speechSynthesis. */
function playReply(text: string, done: () => void, context: () => AudioContext | null) {
  const controller = new AbortController();
  let audio: HTMLAudioElement | undefined;
  let source: AudioBufferSourceNode | undefined;
  let url: string | undefined;
  let speaking = false;
  const release = () => {
    if (url) URL.revokeObjectURL(url);
    url = undefined;
  };
  const finish = () => {
    release();
    if (!controller.signal.aborted) done();
  };
  const voice = window.speechSynthesis?.getVoices?.().find(v => v.localService && /^th(-|$)/i.test(v.lang));
  const fallback = () => {
    release();
    if (controller.signal.aborted || speaking) return;
    if (!window.speechSynthesis || typeof SpeechSynthesisUtterance === "undefined") return finish();
    if (!voice) return finish();
    const speech = new SpeechSynthesisUtterance(text);
    speech.voice = voice;
    speech.lang = "th-TH";
    speech.onend = speech.onerror = finish;
    speaking = true;
    window.speechSynthesis.speak(speech);
  };
  void (async () => {
    try {
      const response = await workspaceFetch("/api/v2/ai/voice/speak", {
        method: "POST",
        signal: controller.signal,
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ text, lang: "th", device_voice: voice ? true : undefined }),
      });
      if (response.status === 204 || response.status === 503) return fallback();
      if (!response.ok) return finish();
      const bytes = await response.arrayBuffer();
      if (controller.signal.aborted) return;
      const wav = new Blob([bytes], { type: response.headers.get("Content-Type") || "audio/wav" });
      const ctx = context();
      if (ctx) {
        try {
          const buffer = await ctx.decodeAudioData(bytes);
          if (controller.signal.aborted) return;
          source = ctx.createBufferSource();
          source.buffer = buffer;
          source.connect(ctx.destination);
          source.onended = finish;
          source.start();
          return;
        } catch {
          if (controller.signal.aborted) return;
          source = undefined; // undecodable here: try the media element below
        }
      }
      url = URL.createObjectURL(wav);
      audio = new Audio(url);
      audio.onended = finish;
      audio.onerror = fallback;
      await audio.play();
    } catch {
      finish();
    }
  })();
  return () => {
    controller.abort();
    audio?.pause();
    try {
      source?.stop();
    } catch {
      /* already ended */
    }
    release();
    if (speaking) window.speechSynthesis.cancel();
  };
}

interface Props {
  bot?: AiBot | null;
  tx: (th: string, en: string) => string;
  onClose: () => void;
  onSend: (text: string, spoken: boolean) => string | undefined;
}

export default function LiveVoiceOverlay({ bot, tx, onClose, onSend }: Props) {
  const dialog = useRef<HTMLDialogElement>(null);
  const bars = useRef<HTMLDivElement>(null);
  const recorder = useRef<SegmentedDictationController | null>(null);
  const [state, setState] = useState<DictationState | "opening">("idle");
  const [stream, setStream] = useState<MediaStream>();
  const [speaker, setSpeaker] = useState(true);
  const [error, setError] = useState("");
  const [key, setKey] = useState<string>();
  const [listening, setListening] = useState(true);
  const run = getRunFromSnapshot(useChatStreamSnapshot(), key);
  const pending = isRunActive(run);
  const reply = run?.messages.at(-1);
  const answer = reply?.role === "assistant" ? reply.content : "";
  const [playback, setPlayback] = useState("");
  const spoken = useRef("");
  const allowReplyAudio = useRef(false);
  const recording = state === "recording";
  // One context for the meter and the reply. iOS plays Web Audio only after resume() runs inside a tap.
  const audioRef = useRef<AudioContext | null>(null);
  const audioContext = () => {
    if (audioRef.current) return audioRef.current;
    const Ctor = window.AudioContext ?? (window as unknown as { webkitAudioContext?: AudioCtor }).webkitAudioContext;
    if (!Ctor) return null;
    try {
      audioRef.current = new Ctor();
    } catch {
      return null;
    }
    return audioRef.current;
  };
  const unlockAudio = () => {
    void audioContext()?.resume().catch(() => undefined);
  };

  useLayoutEffect(() => {
    const el = dialog.current;
    if (el && !el.open) el.showModal?.();
    start();
    return () => {
      const control = recorder.current;
      recorder.current = null;
      control?.cancel();
      if (el?.open) el.close?.();
      void audioRef.current?.close().catch(() => undefined);
      audioRef.current = null;
    };
  }, []);

  function cancelInput() {
    allowReplyAudio.current = false;
    const control = recorder.current;
    recorder.current = null;
    control?.cancel();
    setStream(undefined);
    setListening(false);
    setState("idle");
    setPlayback("");
  }

  const offlineNote = tx("ออฟไลน์ ยังไม่ได้ส่ง กรุณาเชื่อมต่อแล้วลองอีกครั้ง", "Offline. Nothing sent. Reconnect and try again.");
  useEffect(() => onlineManager.subscribe(online => {
    if (!online) {
      cancelInput();
      setError(offlineNote);
    }
  }), [offlineNote]);

  useEffect(() => {
    const leave = () => {
      // A page in the back/forward cache may stay mounted while the reply arrives.
      if (recorder.current) setError(tx("หยุดรับเสียงแล้ว ยังไม่ได้ส่ง", "Voice input stopped. Nothing sent."));
      cancelInput();
    };
    const visibility = () => { if (document.hidden) leave(); };
    window.addEventListener("pagehide", leave);
    document.addEventListener("visibilitychange", visibility);
    return () => {
      window.removeEventListener("pagehide", leave);
      document.removeEventListener("visibilitychange", visibility);
    };
  }, [tx]);

  function start(resume = true) {
    if (recorder.current || document.hidden) return;
    if (navigator.onLine === false || !onlineManager.isOnline()) {
      setListening(false);
      return setError(offlineNote);
    }
    if (resume || audioRef.current?.state === "suspended") unlockAudio();
    setListening(true);
    setError("");
    setPlayback("");
    setState("opening");
    let transcript = "";
    const control = createSegmentedDictation({
      mode: "dictate",
      onStream: setStream,
      onStateChange: next => {
        if (recorder.current !== control) return;
        setState(next);
        if (next !== "idle") return;
        recorder.current = null;
        setStream(undefined);
        if (!transcript.trim()) {
          setListening(false);
          return setError(tx("ไม่ได้ยินเสียงพูด ลองอีกครั้ง", "No speech detected. Try again."));
        }
        allowReplyAudio.current = true;
        setKey(onSend(transcript.trim(), true));
      },
      onSegment: result => { transcript = appendTranscriptSegment(transcript, result.transcript); },
      onError: message => {
        if (recorder.current !== control) return;
        cancelInput();
        const hint = message === VOICE_NEEDS_MAC_TH ? VOICE_NEEDS_MAC_EN
          : message === VOICE_CANNOT_ARM_TH ? "Check your microphone and access in Settings, then retry."
          : "Voice input failed. Try again or type your question.";
        setError(tx(message, hint));
      },
    });
    recorder.current = control;
    void control.start().catch(() => {
      if (recorder.current !== control) return;
      cancelInput();
      setError(tx("เปิดไมโครโฟนไม่ได้", "Could not open the microphone."));
    });
  }

  useEffect(() => {
    if (!recording || playback) {
      for (const bar of Array.from(bars.current?.children ?? [])) (bar as HTMLElement).style.removeProperty("height");
      return;
    }
    const context = stream ? audioContext() : null;
    if (!stream || !context) return;
    let frame = 0;
    let input: MediaStreamAudioSourceNode | undefined;
    try {
      const analyser = context.createAnalyser();
      analyser.fftSize = 128;
      input = context.createMediaStreamSource(stream);
      input.connect(analyser);
      const samples = new Uint8Array(analyser.frequencyBinCount);
      let lastVoice = 0;
      const measure = (now: number) => {
        analyser.getByteFrequencyData(samples);
        if (Math.max(...samples) > 80) {
          lastVoice = now;
        }
        if (lastVoice && now - lastVoice >= 520) {
          void recorder.current?.stop();
          return;
        }
        Array.from(bars.current?.children ?? []).forEach((el, i) => {
          (el as HTMLElement).style.height = 6 + samples[i] / 6 + "px";
        });
        frame = requestAnimationFrame(measure);
      };
      frame = requestAnimationFrame(measure);
    } catch {
      /* CSS pulses and tap-to-stop remain available without Web Audio. */
    }
    return () => {
      cancelAnimationFrame(frame);
      input?.disconnect();
    };
  }, [stream, recording, playback]);

  useEffect(() => {
    if (!run || pending || spoken.current === run.pendingUserMsgId) return;
    spoken.current = run.pendingUserMsgId;
    if (run.stagedInChat || (reply?.source === "erp" && (reply.review || reply.forget))) return onClose();
    if (run.status !== "done" || !answer) {
      setListening(false);
      setError(tx("ตอบไม่ได้ กรุณาลองใหม่", "No reply. Please try again."));
    } else if (allowReplyAudio.current) {
      if (speaker) setPlayback(Array.from(answer).slice(0, 1200).join(""));
      else if (listening) start(false);
    }
  }, [run, pending, reply, answer, speaker, listening, tx, onClose]);

  function finishReply() {
    setPlayback("");
    if (listening && allowReplyAudio.current && !document.hidden) start(false);
  }

  useEffect(() => {
    if (!playback || !speaker) return;
    return playReply(playback, finishReply, audioContext);
  }, [playback, speaker]);

  const activity = state === "opening" ? tx("กำลังเปิดไมโครโฟน…", "Opening microphone…")
    : state === "transcribing" ? tx("กำลังถอดเสียง…", "Transcribing…")
    : playback ? tx("กำลังอ่านคำตอบ • พักไมค์ชั่วคราว", "Reading reply • microphone paused")
    : recording ? tx("กำลังฟัง", "Listening")
    : pending && !answer ? tx("กำลังตอบ…", "Replying…") : "";

  return (
    <dialog ref={dialog} className="ob-sheet ob-live" aria-labelledby="live-title" onClose={e => { if (!e.currentTarget.open) onClose(); }}
      onClick={e => { if (e.target === e.currentTarget) onClose(); }} data-testid="live-voice">
      <header>
        <button
          className="cl-btn"
          type="button"
          data-testid="live-speaker"
          aria-pressed={speaker}
          aria-label={tx("ลำโพง", "Speaker")}
          onClick={() => {
            setSpeaker(!speaker);
            if (playback) finishReply();
          }}
        >
          {speaker ? <Volume2 size={18} /> : <VolumeX size={18} />}
        </button>
        <strong id="live-title">{bot?.name || "obserp AI"}</strong>
        <button type="button" className="cl-btn" onClick={onClose} aria-label={tx("ปิด", "Close")}>
          <X size={18} />
        </button>
      </header>
      {bot ? <BotBadge bot={bot} size={84} /> : <BotIcon avatarKey="orbi-eye" size={84} />}
      <div className="ob-wave" data-active={recording || !!playback} aria-hidden ref={bars}>
        {Array.from({ length: 23 }, (_, i) => (
          <i key={i} style={{ animationDelay: -(i * 0.17) + "s" }} />
        ))}
      </div>
      <p>{tx("พูดได้เลย เมื่อเว้นจังหวะ AI จะตอบแล้วฟังต่อ", "Speak naturally. Pause for a reply, then keep talking.")}</p>
      <div role="status" className="ob-live-reply">
        {error || <>{activity && <strong>{activity}</strong>}{activity && answer && <br />}{answer}</>}
      </div>
      {playback && <button type="button" className="cl-btn" data-testid="live-stop-tts" onClick={finishReply}>
        <Square size={15} aria-hidden />{tx("หยุดเสียงพูด", "Stop speaking")}
      </button>}
      <footer>
        <button
          type="button"
          className="cl-btn"
          data-testid="live-record"
          aria-pressed={recording}
          disabled={state === "transcribing" || state === "opening" || pending || !!playback}
          onClick={() => {
            if (recording) {
              unlockAudio();
              void recorder.current?.stop();
            } else {
              start();
            }
          }}
        >
          {recording ? (
            <>
              <Square size={16} />
              {tx("หยุดและส่ง", "Stop and send")}
            </>
          ) : (
            <>
              <Mic size={16} />
              {listening ? tx("ไมค์พักอยู่", "Mic paused") : tx("ฟังต่อ", "Resume")}
            </>
          )}
        </button>
        {(listening || state !== "idle") && (
          <button
            type="button"
            className="cl-btn"
            data-testid="live-end"
            onClick={cancelInput}
          >
            {listening ? tx("หยุดคุยต่อเนื่อง", "End hands-free") : tx("ยกเลิก", "Cancel")}
          </button>
        )}
      </footer>
    </dialog>
  );
}
