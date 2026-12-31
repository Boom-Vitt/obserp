import { Check, ThumbsDown, ThumbsUp } from "lucide-react";
import { memo, useState, type FormEvent } from "react";
import { REASON_TAGS, sendAnswerFeedback, type ReasonTag } from "../../lib/feedbackSpeedApi";
import { useI18n } from "../../lib/i18n";

interface Props {
  messageId: string;
  botId?: string | null;
  isMobile?: boolean;
  /** helpful=false counts as rework for the workflow timer; helpful=true closes the task. */
  onRated?: (helpful: boolean) => void;
}

const currentRoute = () => (typeof window !== "undefined" && window.location?.pathname) || "/ai";

/** One-tap answer rating under a finished assistant reply. Plain surface: chat bubbles never get blur. */
export const MicroCsatBar = memo(function MicroCsatBar({ messageId, botId, isMobile = false, onRated }: Props) {
  const { locale } = useI18n();
  const th = locale === "th";
  const tx = (a: string, b: string) => (th ? a : b);
  const [rating, setRating] = useState<boolean | null>(null);
  const [details, setDetails] = useState(false);
  const [reason, setReason] = useState<ReasonTag | null>(null);
  const [note, setNote] = useState("");

  const base = { message_id: messageId, ...(botId ? { bot_id: botId } : {}), route: currentRoute(), device: isMobile ? "mobile" as const : "desktop" as const };
  // Feedback must never interrupt the chat: a failed or missing endpoint is ignored.
  const post = (extra: { helpful: boolean; reason_tag?: ReasonTag; correction_note?: string }) =>
    void sendAnswerFeedback({ ...base, ...extra }).catch(() => undefined);

  const rate = (helpful: boolean) => {
    if (rating !== null) return;
    setRating(helpful);
    setDetails(!helpful);
    post({ helpful });
    onRated?.(helpful);
  };

  const submitDetails = (e: FormEvent) => {
    e.preventDefault();
    const correction = note.trim();
    if (reason || correction) post({ helpful: false, ...(reason ? { reason_tag: reason } : {}), ...(correction ? { correction_note: correction.slice(0, 500) } : {}) });
    setDetails(false);
  };

  return (
    <div className="cl-csat" data-testid="micro-csat" data-rating={rating === null ? undefined : String(rating)}>
      {rating === null ? (
        <>
          <span className="cl-csat-ask">{tx("คำตอบนี้ช่วยได้ไหม", "Was this helpful?")}</span>
          <button type="button" className="cl-csat-btn" data-testid="csat-up" aria-label={tx("มีประโยชน์", "Helpful")} onClick={() => rate(true)}>
            <ThumbsUp size={15} aria-hidden />
          </button>
          <button type="button" className="cl-csat-btn" data-testid="csat-down" aria-label={tx("ยังไม่ดี", "Not helpful")} onClick={() => rate(false)}>
            <ThumbsDown size={15} aria-hidden />
          </button>
        </>
      ) : details ? (
        <form className="cl-csat-details" data-testid="csat-reasons" onSubmit={submitDetails}>
          <div className="cl-csat-chips" role="group" aria-label={tx("เหตุผล", "Reason")}>
            {REASON_TAGS.map((r) => (
              <button
                key={r.tag}
                type="button"
                className="cl-csat-chip"
                data-testid={`csat-reason-${r.tag}`}
                aria-pressed={reason === r.tag}
                onClick={() => setReason(reason === r.tag ? null : r.tag)}
              >
                {th ? r.th : r.en}
              </button>
            ))}
          </div>
          <div className="cl-csat-correct flex min-w-0 flex-col items-end gap-2">
            <textarea
              className="cl-input w-full min-w-0! resize-y text-base"
              data-testid="csat-correction"
              rows={4}
              maxLength={500}
              value={note}
              placeholder={tx("คำตอบที่ถูกควรเป็น...", "The correct answer should be...")}
              aria-label={tx("คำตอบที่ถูกต้อง (ไม่บังคับ)", "Correct answer (optional)")}
              onChange={(e) => setNote(e.target.value)}
            />
            <button type="submit" className="cl-btn cl-csat-btn" data-testid="csat-submit">
              {tx("ส่ง", "Send")}
            </button>
          </div>
        </form>
      ) : (
        <span className="cl-csat-thanks" data-testid="csat-thanks" role="status" data-tone={rating ? "positive" : "info"}>
          <Check size={14} aria-hidden />
          {rating ? tx("ขอบคุณ", "Thanks") : tx("ขอบคุณ เราจะนำไปปรับปรุง", "Thanks, we will improve this")}
        </span>
      )}
    </div>
  );
});
