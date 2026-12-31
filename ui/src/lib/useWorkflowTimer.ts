import { useCallback, useEffect, useMemo, useRef } from "react";
import { recordWorkflowEvent, type WorkflowEvent } from "./feedbackSpeedApi";

type Base = Pick<WorkflowEvent, "workflow_key" | "mode" | "bot_id" | "bot_version">;
const fresh = () => ({ start: 0, answeredAt: 0, turns: 0, rework: 0, clicks: 0 });

/**
 * Passive task timer: one task runs from the first question until thumbs-up, a new chat or leaving the page.
 * It sends counts and timings only, never prompt text or personal data.
 */
export function useWorkflowTimer(base: Base) {
  const state = useRef(fresh());
  const baseRef = useRef(base);
  baseRef.current = base;

  const flush = useCallback((keepalive = false) => {
    const t = state.current;
    state.current = fresh();
    if (!t.start) return;
    const answered = t.answeredAt > 0;
    const { workflow_key, mode, bot_id, bot_version } = baseRef.current;
    void recordWorkflowEvent(
      {
        workflow_key, mode,
        ...(bot_id ? { bot_id } : {}),
        ...(Number.isFinite(bot_version) ? { bot_version } : {}),
        duration_ms: Math.max(1, (answered ? t.answeredAt : Date.now()) - t.start),
        turns_count: t.turns,
        rework_count: t.rework,
        click_count: t.clicks,
        first_pass_success: answered && t.rework === 0,
        abandoned: !answered,
      },
      keepalive,
    ).catch(() => undefined);
  }, []);

  useEffect(() => () => flush(true), [flush]);

  return useMemo(() => ({
    /** A question went out (a retry too). */
    begin() {
      if (!state.current.start) state.current.start = Date.now();
      state.current.turns += 1;
    },
    /** A reply finished. */
    answered() {
      if (state.current.start) state.current.answeredAt = Date.now();
    },
    /** Retry, edit or thumbs-down: the first answer was not good enough. */
    rework() {
      if (state.current.start) state.current.rework += 1;
    },
    click() {
      if (state.current.start) state.current.clicks += 1;
    },
    flush,
  }), [flush]);
}
