import { useEffect, useState } from "react";
import { fetchJSON } from "../../lib/api";
import { queuePlaceLine } from "./streamClient";

/** GET /api/v2/ai/queue: the signed-in user's earliest place in the AI line (0 = none), a held seat, and a full line. */
export type AiQueueState = { place: number; seated: boolean; full: boolean };

/** Reads the queue at once and about every second while `pending` (KB, voice and OCR stay plain JSON, so this is their only queue signal). */
export function useAiQueue(pending: boolean): AiQueueState | null {
  const [state, setState] = useState<AiQueueState | null>(null);
  useEffect(() => {
    if (!pending) return;
    let live = true;
    const read = () =>
      fetchJSON<AiQueueState>("/api/v2/ai/queue")
        .then((s) => live && setState(s))
        .catch(() => undefined); // the wait line falls back to its own words
    void read();
    const timer = setInterval(read, 1_000);
    return () => {
      live = false;
      clearInterval(timer);
      setState(null);
    };
  }, [pending]);
  return state;
}

/** The queue place, or the busy line when the line is full and this user holds no seat; null when there is nothing to say. */
export function aiQueueLine(s: AiQueueState | null, th: boolean): string | null {
  if (!s) return null;
  if (s.place > 0) return queuePlaceLine(s.place, th);
  if (s.full && !s.seated) return th ? "AI กำลังทำงานอื่นอยู่" : "AI is busy.";
  return null;
}
