import { X } from "lucide-react";
import { useEffect, useState, type FormEvent } from "react";
import { fetchSurveyEligibility, REASON_TAGS, submitPulseSurvey } from "../../lib/feedbackSpeedApi";
import { useI18n } from "../../lib/i18n";

export const PULSE_SESSION_KEY = "obserp.pulse.checked";

const SPEED_LABELS: [string, string][] = [
  ["ช้าลง", "Slower"],
  ["พอ ๆ กัน", "About the same"],
  ["เร็วขึ้นนิดหน่อย", "A bit faster"],
  ["เร็วขึ้น", "Faster"],
  ["เร็วขึ้นมาก", "Much faster"],
];

function sessionFlag(set = false): boolean {
  try {
    if (set) window.sessionStorage.setItem(PULSE_SESSION_KEY, "1");
    return window.sessionStorage.getItem(PULSE_SESSION_KEY) === "1";
  } catch {
    return false;
  }
}

/** The 14-day pulse: asked at most once per session, only when the server says this user is due. */
export function PulseSurveyModal() {
  const { locale } = useI18n();
  const th = locale === "th";
  const tx = (a: string, b: string) => (th ? a : b);
  const [open, setOpen] = useState(false);
  const [csat, setCsat] = useState(0);
  const [speed, setSpeed] = useState(0);
  const [category, setCategory] = useState("");
  const [comment, setComment] = useState("");
  const [anonymous, setAnonymous] = useState(true);
  const [sending, setSending] = useState(false);

  useEffect(() => {
    if (sessionFlag()) return;
    let live = true;
    // The flag is set on the answer, so a StrictMode remount still gets one.
    fetchSurveyEligibility()
      .then((r) => {
        if (!live) return;
        sessionFlag(true);
        if (r?.eligible === true) setOpen(true);
      })
      .catch(() => undefined);
    return () => {
      live = false;
    };
  }, []);

  if (!open) return null;

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (!csat || !speed || !category || sending) return;
    setSending(true);
    const text = comment.trim();
    await submitPulseSurvey({ anonymous, csat_score: csat, speed_vs_traditional: speed, top_category: category, ...(text ? { comment: text.slice(0, 1000) } : {}) }).catch(() => undefined);
    setOpen(false);
  };

  return (
    <form className="cl-modal cl-pulse" style={{ zIndex: 950, maxHeight: "calc(100dvh - 32px - env(safe-area-inset-top) - env(safe-area-inset-bottom))" }} role="dialog" aria-labelledby="pulse-title" data-testid="pulse-survey" onSubmit={submit}>
      <div className="cl-row flex-wrap justify-between cl-pulse-head">
        <h2 id="pulse-title" className="cl-pulse-title">{tx("2 นาที ช่วยเราปรับ AI ให้ดีขึ้น", "2 minutes to help improve the AI")}</h2>
        <button type="button" className="min-h-11 cl-btn cl-pulse-skip" data-testid="pulse-skip" onClick={() => setOpen(false)}>
          <X size={14} aria-hidden />
          {tx("ข้าม", "Skip")}
        </button>
      </div>

      <fieldset className="cl-pulse-group">
        <legend>{tx("ความพึงพอใจโดยรวม", "Overall satisfaction")}</legend>
        <div className="cl-pulse-scale">
          {[1, 2, 3, 4, 5].map((n) => (
            <button key={n} type="button" className="min-h-11 cl-pulse-opt tabular-nums" data-testid={`pulse-csat-${n}`} aria-pressed={csat === n} onClick={() => setCsat(n)}>
              {n}
            </button>
          ))}
        </div>
      </fieldset>

      <fieldset className="cl-pulse-group">
        <legend>{tx("เทียบกับวิธีเดิม", "Compared with the old way")}</legend>
        <div className="cl-pulse-scale">
          {SPEED_LABELS.map(([a, b], i) => (
            <button key={a} type="button" className="min-h-11 cl-pulse-opt" data-testid={`pulse-speed-${i + 1}`} aria-pressed={speed === i + 1} onClick={() => setSpeed(i + 1)}>
              {tx(a, b)}
            </button>
          ))}
        </div>
      </fieldset>

      <fieldset className="cl-pulse-group">
        <legend>{tx("เรื่องที่อยากให้ปรับมากที่สุด", "What should improve most")}</legend>
        <div className="cl-csat-chips">
          {REASON_TAGS.map((r) => (
            <button key={r.tag} type="button" className="cl-csat-chip" data-testid={`pulse-cat-${r.tag}`} aria-pressed={category === r.tag} onClick={() => setCategory(r.tag)}>
              {th ? r.th : r.en}
            </button>
          ))}
        </div>
      </fieldset>

      <input
        className="cl-input"
        data-testid="pulse-comment"
        maxLength={1000}
        value={comment}
        placeholder={tx("ความเห็นเพิ่มเติม (ไม่บังคับ)", "Comment (optional)")}
        aria-label={tx("ความเห็นเพิ่มเติม", "Comment")}
        onChange={(e) => setComment(e.target.value)}
      />

      <div className="cl-row flex-wrap justify-between cl-pulse-foot">
        <label className="cl-pulse-anon" data-testid="pulse-anon">
          <input type="checkbox" checked={anonymous} onChange={(e) => setAnonymous(e.target.checked)} />
          {tx("ส่งแบบไม่ระบุตัวตน", "Send anonymously")}
        </label>
        <button type="submit" className="min-h-11 cl-btn cl-btn-primary" data-testid="pulse-submit" disabled={!csat || !speed || !category || sending}>
          {tx("ส่ง", "Send")}
        </button>
      </div>
    </form>
  );
}
