import { useLayoutEffect, useRef, useState } from "react";
import { CheckCircle2, Lock, Plus, Trash2 } from "lucide-react";
import {
  evaluateJournalEntry,
  formatBaht,
  ErpAuthError,
  ErpWriteOffRefusal,
  ErpNotFoundError,
  ErpPeriodRefusal,
  erpPeriodEnd,
  type ErpPeriodLock,
  type ErpBankStatementLine,
  type ErpCoaAccount,
  type ErpFiscalPeriod,
  type ErpFixedAsset,
  type ErpJournalEntry,
  type ErpJournalLine,
  type ErpOverviewData,
} from "../../lib/erpSuiteApi";
import { ResponsiveDataList, StatusPill, useErpTx } from "./ui";
import { FixedAssetForms } from "./ErpWriteForms";
import { valueLabel } from "../../lib/labels";
import { bahtStringToSatang } from "../../lib/money";
import { useAccess, useAuthSession } from "../AuthGate";
import { bangkokToday } from "../../lib/invoiceStatus";

interface DraftLine {
  account_code: string;
  debit_baht: string;
  credit_baht: string;
}

type JournalInput = { posting_date: string; memo: string; lines: ErpJournalLine[] };

const emptyLine = (): DraftLine => ({ account_code: "", debit_baht: "", credit_baht: "" });
const newDraft = (postingDate: string) => ({ postingDate, memo: "", lines: [emptyLine(), emptyLine()], edited: false });

function journalAmount(raw: string) {
  if (raw === "") return 0; // The unused side can be left blank.
  const amount = raw.trim();
  if (!/^(?:\d+|\d{1,3}(?:,\d{3})+)(?:\.\d{1,2})?$/.test(amount)) return -1;
  return bahtStringToSatang(amount.replace(/,/g, "")) ?? -1;
}

function ManualJournal({ data, asOf, onPostJe, isBusy }: {
  data: ErpOverviewData["accounting"];
  asOf: string;
  onPostJe: (input: JournalInput) => Promise<void>;
  isBusy?: boolean;
}) {
  const { tx, locale } = useErpTx();
  const [draft, setDraft] = useState(() => newDraft(asOf));
  const { postingDate, memo, lines } = draft;
  const [review, setReview] = useState<JournalInput | null>(null);
  const [pending, setPending] = useState(false);
  const [failure, setFailure] = useState<"permission" | "writeOff" | "refused" | "unknown" | null>(null);
  const activeInput = useRef<JournalInput | null>(null);
  const reviewPanel = useRef<HTMLElement>(null);
  const reviewButton = useRef<HTMLButtonElement>(null);
  const feedback = useRef<HTMLDivElement>(null);
  const dateInput = useRef<HTMLInputElement>(null);
  const failureMessage = useRef<HTMLParagraphElement>(null);

  const accounts = new Map(data.coa.filter(a => a.code.trim()).map(a => {
    const name = [tx(a.name_th, a.name_en), a.name_en, a.name_th]
      .map(label => label?.trim()).find(label => label && label !== a.code);
    return [a.code, name ? `${a.code} · ${name}` : a.code];
  }));
  const parsedLines = lines.map(line => ({
    account_code: line.account_code,
    debit_satang: journalAmount(line.debit_baht),
    credit_satang: journalAmount(line.credit_baht),
  }));
  const effectiveMemo = memo.trim() || tx("บันทึกบัญชีรายวัน", "Manual balanced journal entry");
  const closed = data.periods.filter(p => p.status === "CLOSED").map(p => p.period);
  const check = evaluateJournalEntry(parsedLines, postingDate, closed);
  const { total_debit_satang: debit, total_credit_satang: credit } = check;
  const totals = Number.isSafeInteger(debit) && Number.isSafeInteger(credit)
    ? `${tx("เดบิต", "Debit")} ${formatBaht(debit)} · ${tx("เครดิต", "Credit")} ${formatBaht(credit)}`
    : null;

  function problem() {
    const day = new Date(postingDate);
    if (!/^20\d\d-\d\d-\d\d$/.test(postingDate) || Number.isNaN(day.getTime()) || day.toISOString().slice(0, 10) !== postingDate) {
      return tx("กรุณาระบุวันที่ลงบัญชีที่ถูกต้องในปี ค.ศ. 2000–2099", "Enter a valid posting date in 2000–2099.");
    }
    // The overview supplies the latest lock month, including all earlier months.
    if (closed.some(period => check.period <= period)) {
      return tx(`งวด ${check.period} ปิดแล้ว กรุณาเลือกวันที่ในงวดที่เปิดอยู่`, `Period ${check.period} is locked. Choose an open date.`);
    }
    if ([...effectiveMemo].length > 200 || /\p{Cc}/u.test(effectiveMemo)) {
      return tx("คำอธิบายรายการต้องไม่เกิน 200 ตัวอักษรและไม่มีอักขระควบคุม", "Use a memo of up to 200 characters without control characters.");
    }
    if (lines.length < 2 || lines.length > 100) return tx("กรุณาระบุ 2–100 บรรทัด", "Enter 2–100 lines.");
    if (!accounts.size) return tx("ไม่มีบัญชีให้เลือก กรุณาตรวจสอบผังบัญชีแล้วรีเฟรช", "No accounts available. Check the chart of accounts and refresh.");
    if (!draft.edited) return null;
    for (const [i, line] of parsedLines.entries()) {
      if (!accounts.has(line.account_code)) {
        return tx(`บรรทัดที่ ${i + 1} กรุณาเลือกบัญชีจากผังบัญชีปัจจุบัน`, `Line ${i + 1} — select an account from the current chart.`);
      }
      const { debit_satang: dr, credit_satang: cr } = line;
      if (dr < 0 || cr < 0 || (dr > 0) === (cr > 0)) {
        return tx(`บรรทัดที่ ${i + 1} ระบุยอดบวกทางเดบิตหรือเครดิตเพียงด้านเดียว ทศนิยมไม่เกิน 2 ตำแหน่ง`,
          `Line ${i + 1} — enter a positive debit or credit on one side only, with up to two decimal places.`);
      }
    }
    if (!totals) {
      return tx("ยอดรวมเกินขีดจำกัดที่รองรับ", "The total exceeds the safe amount limit.");
    }
    if (check.diff_satang !== 0) {
      const diff = formatBaht(Math.abs(check.diff_satang));
      return tx(`${totals} (ต่าง ${diff})`, `${totals} (difference ${diff})`);
    }
    return null;
  }

  const issue = problem();
  const guidance = pending ? tx("กำลังผ่านรายการ…", "Posting…")
    : !draft.edited && !issue
      ? tx("กรอกอย่างน้อย 2 บรรทัด โดยให้ยอดเดบิตและเครดิตรวมเท่ากัน", "Enter at least two lines with equal debit and credit totals.")
      : null;
  const canReview = draft.edited && !issue && check.valid && !isBusy && !pending;
  const input = review ?? { posting_date: postingDate, memo: effectiveMemo, lines: parsedLines };
  const cancel = () => {
    activeInput.current = null;
    setReview(null);
  };
  const edit = (patch: Partial<typeof draft>) => {
    cancel();
    setDraft({ ...draft, ...patch, edited: true });
    if (failure !== "unknown") setFailure(null);
  };
  const updateLine = (idx: number, patch: Partial<DraftLine>) => {
    edit({ lines: lines.map((line, i) => i === idx ? { ...line, ...patch } : line) });
  };

  useLayoutEffect(() => {
    setReview(null);
  }, [data.coa, data.periods, isBusy, locale]);

  // A stale submit cannot reopen a previous draft. Consume the reviewed input before awaiting the post.
  useLayoutEffect(() => {
    activeInput.current = canReview ? input : null;
    if (review) reviewPanel.current?.focus();
    return () => { activeInput.current = null; };
  }, [input, review, canReview]);

  // Follow the outcome only if focus stayed on the posting message.
  useLayoutEffect(() => {
    if (!review && !pending && document.activeElement === feedback.current) {
      (failure ? failureMessage : dateInput).current?.focus();
    }
  }, [review, pending, failure]);

  const confirm = async () => {
    if (!canReview || !review || activeInput.current !== review) return;
    cancel();
    if (reviewPanel.current?.contains(document.activeElement)) feedback.current?.focus();
    setPending(true);
    setFailure(null);
    try {
      await onPostJe(review);
      setDraft(current => current === draft ? newDraft(asOf) : current);
    } catch (error) {
      // The adapter only exposes a typed auth failure and an HTTP status suffix.
      if (error instanceof ErpAuthError) setFailure("permission");
      else if (error instanceof ErpWriteOffRefusal) setFailure("writeOff");
      else if (error instanceof Error && /\(HTTP (400|403|404|405|409|422|507)\)$/.test(error.message)) setFailure("refused");
      else setFailure("unknown");
    } finally {
      setPending(false);
    }
  };

  return (
    <section className="ex-section" aria-labelledby="je-creator-h">
      <h2 id="je-creator-h" className="ex-h2">
        {tx("สร้างรายการสมุดรายวันทั่วไป", "Balanced Manual Journal Entry")}
      </h2>
      <p className="ex-sub">
        {tx("เลือกบัญชีและกรอกเดบิตหรือเครดิตด้านเดียวต่อบรรทัด แล้วตรวจสอบก่อนผ่านรายการ",
          "Choose an account and enter either a debit or a credit per line. Review before posting.")}
      </p>
      <form className="ex-stack" style={{ gap: 12 }} noValidate onSubmit={e => {
        e.preventDefault();
        if (!canReview || activeInput.current !== input) return;
        if (review) return reviewPanel.current?.focus();
        setReview(input);
      }}>
        <div className="ex-form-grid">
          <label className="ex-field">
            {tx("วันที่ลงบัญชี", "Posting Date")}
            <input ref={dateInput} type="date" min="2000-01-01" max="2099-12-31" required disabled={pending}
              value={postingDate} onChange={e => edit({ postingDate: e.target.value })} data-testid="je-date-input" />
          </label>
          <label className="ex-field">
            {tx("คำอธิบายรายการ", "Memo")}
            <input type="text" value={memo} disabled={pending}
              placeholder={tx("เช่น ค่าใช้จ่ายค้างจ่าย", "e.g. Month-end utility accrual")}
              onChange={e => edit({ memo: e.target.value })} data-testid="je-memo-input" />
          </label>
        </div>
        {lines.map((line, idx) => (
          <div key={idx} className="ex-form-grid" role="group" aria-label={tx(`บรรทัดที่ ${idx + 1}`, `Line ${idx + 1}`)}>
            <label className="ex-field">
              {tx("บัญชี", "Account")} {idx + 1}
              <select value={line.account_code} disabled={pending || !accounts.size} required
                onChange={e => updateLine(idx, { account_code: e.target.value })}>
                <option value="">{tx("เลือกบัญชี", "Select an account")}</option>
                {line.account_code && !accounts.has(line.account_code) && (
                  <option value={line.account_code} disabled>{line.account_code} · {tx("ไม่มีในผังบัญชี", "Unavailable")}</option>
                )}
                {Array.from(accounts, ([code, label]) => <option key={code} value={code}>{label}</option>)}
              </select>
            </label>
            <label className="ex-field">
              {tx("เดบิต (บาท)", "Debit (THB)")}
              <input className="tabular-nums" inputMode="decimal" placeholder="0.00" disabled={pending}
                value={line.debit_baht} onChange={e => updateLine(idx, { debit_baht: e.target.value })} />
            </label>
            <label className="ex-field">
              {tx("เครดิต (บาท)", "Credit (THB)")}
              <input className="tabular-nums" inputMode="decimal" placeholder="0.00" disabled={pending}
                value={line.credit_baht} onChange={e => updateLine(idx, { credit_baht: e.target.value })} />
            </label>
            {lines.length > 2 && (
              <div className="col-span-full flex justify-end" style={{ gridColumn: "1 / -1" }}>
                <button type="button" className="cl-btn min-h-11 min-w-11 justify-center" disabled={pending}
                  aria-label={tx(`ลบบรรทัดที่ ${idx + 1}`, `Remove line ${idx + 1}`)}
                  onClick={() => edit({ lines: lines.filter((_, i) => i !== idx) })}>
                  <Trash2 size={14} aria-hidden />
                </button>
              </div>
            )}
          </div>
        ))}
        <div ref={feedback} id="je-check" tabIndex={-1} role={pending ? "status" : undefined}
          className={guidance ? "ex-sub" : issue ? "ex-banner-crit tabular-nums" : "ex-banner-ok tabular-nums"}
          data-testid="je-balance-check">
          {guidance ?? issue ?? tx(`สมดุล · ${totals}`, `Balanced · ${totals}`)}
        </div>
        {failure && (
          <p ref={failureMessage} tabIndex={-1} className="ex-banner-crit" role="alert" id="je-failure">
            {failure === "permission"
              ? tx("ผ่านรายการไม่ได้ กรุณาตรวจสอบสิทธิ์และการลงชื่อเข้าใช้ก่อนตรวจทานอีกครั้ง", "Check your permission and sign-in before reviewing again.")
              : failure === "writeOff"
                ? tx("รายการนี้ลดลูกหนี้ค่ารักษาโดยไม่มีเงินเข้า ต้องให้คนที่สองอนุมัติ ให้ผู้ช่วย AI ร่างรายการ แล้วให้เจ้าของหรือผู้ดูแลอีกคนอนุมัติ", "This lowers patient receivables without money received, so a second person must approve it. Ask the AI assistant to draft it, then have another owner or admin approve.")
              : failure === "refused"
                ? tx("ระบบปฏิเสธรายการ กรุณาตรวจสอบบัญชี งวด และยอดเงินก่อนตรวจทานอีกครั้ง", "Posting was rejected. Check accounts, period and amounts before reviewing again.")
                : tx("ยังยืนยันผลไม่ได้ ตรวจสอบประวัติสมุดรายวันก่อนส่งอีกครั้งเพื่อป้องกันรายการซ้ำ", "Posting outcome unknown. Check the journal before retrying to avoid a duplicate.")}
          </p>
        )}
        <div className="ex-row">
          <button type="button" className="cl-btn" disabled={pending || lines.length >= 100}
            onClick={() => edit({ lines: [...lines, emptyLine()] })}>
            <Plus size={14} aria-hidden />
            {tx("เพิ่มบรรทัด", "Add Line")}
          </button>
          <button ref={reviewButton} type="submit" className="cl-btn cl-btn-primary" disabled={!canReview}
            aria-describedby="je-check" data-testid="post-je-btn">
            {tx("ตรวจสอบรายการ", "Review entry")}
          </button>
        </div>
      </form>
      {review && (
        <section ref={reviewPanel} tabIndex={-1} aria-labelledby="je-review-h" aria-describedby={failure ? "je-failure" : undefined} data-testid="je-review"
          className="ex-section tabular-nums [overflow-wrap:anywhere]">
          <h3 id="je-review-h" className="ex-h2">{tx("ตรวจสอบก่อนผ่านรายการ", "Review before posting")}</h3>
          <p>{tx("วันที่ลงบัญชี", "Posting date")} {review.posting_date}</p>
          <p className="whitespace-pre-wrap">{tx("คำอธิบายรายการ", "Memo")} · {review.memo}</p>
          <ol>
            {review.lines.map((line, i) => (
              <li key={i}>
                <strong>{i + 1}. {accounts.get(line.account_code)}</strong>
                <div>{tx("เดบิต", "Debit")} {formatBaht(line.debit_satang)} · {tx("เครดิต", "Credit")} {formatBaht(line.credit_satang)}</div>
              </li>
            ))}
          </ol>
          <strong>{tx("ยอดรวม", "Totals")} · {totals}</strong>
          <div className="ex-row">
            <button type="button" className="cl-btn" data-testid="je-cancel"
              onClick={() => { cancel(); reviewButton.current?.focus(); }}>
              {tx("ยกเลิกและกลับไปแก้ไข", "Cancel and edit")}
            </button>
            <button type="button" className="cl-btn cl-btn-primary" data-testid="je-confirm"
              disabled={!canReview} onClick={() => void confirm()}>
              {tx("ยืนยันผ่านรายการ", "Confirm posting")}
            </button>
          </div>
        </section>
      )}
    </section>
  );
}

type ClosePeriod = (period: string, status: "CLOSED", signal: AbortSignal) => Promise<ErpPeriodLock | void>;
type PeriodReview = { period: string; trigger: HTMLElement };
type PeriodOutcome = { period: string; kind: "pending" | "unknown" | "permission" | ErpPeriodRefusal["reason"] }
  | { period: string; kind: "confirmed"; lock: ErpPeriodLock };

function PeriodLocks({ data, asOf, revision, busy, refreshFailed, close }: {
  data: ErpOverviewData["accounting"];
  asOf: string;
  revision?: number;
  busy?: boolean;
  refreshFailed?: boolean;
  close?: ClosePeriod;
}) {
  const { tx } = useErpTx();
  const access=useAccess();
  const {ready}=useAuthSession();
  const [review, setReview] = useState<PeriodReview | null>(null);
  const [outcome, setOutcome] = useState<PeriodOutcome | null>(null);
  const active = useRef<PeriodReview | null>(null);
  const submission = useRef<AbortController | null>(null);
  const shownIssue = useRef<PeriodOutcome | null>(null);
  const restoreFocus = useRef<HTMLElement | null>(null);
  const panel = useRef<HTMLElement>(null);
  const feedback = useRef<HTMLDivElement>(null);
  const today = bangkokToday();
  const latest = data.periods.reduce((last, p) => p.status === "CLOSED" && p.period > last ? p.period : last, "");
  const open = data.periods.filter(p => p.status === "OPEN");
  const receipt = outcome?.kind === "confirmed" ? outcome.lock : null;
  const stale = refreshFailed || (receipt !== null && !data.periods.some(p => p.status === "CLOSED" &&
    p.closed_at && p.closed_at === erpPeriodEnd(p.period) && p.closed_at < today && p.closed_at >= receipt.closed_at));
  const pending = outcome?.kind === "pending";
  const blocked = busy || stale || pending;
  const impact = tx("การปิดงวดจะล็อกงวดนี้และทุกงวดก่อนหน้า เปิดงวดอีกครั้งที่นี่ไม่ได้",
    "Closing locks this and all earlier periods. You cannot reopen them here.");
  const refresh = tx("ข้อมูลอาจยังไม่เป็นปัจจุบัน กรุณารีเฟรชและตรวจสอบงวดก่อนดำเนินการต่อ",
    "The overview may be out of date. Refresh and check the lock before continuing.");
  const messages = {
    pending: tx("กำลังปิดงวด…", "Closing period…"),
    unfinished: tx("งวดยังไม่สิ้นสุด กรุณารอให้พ้นวันสิ้นเดือนตามเวลาประเทศไทย", "The period has not ended. Wait until the day after month end in Bangkok."),
    offline: tx("ออฟไลน์ ยังไม่ได้ส่งคำขอ กรุณาเชื่อมต่อและตรวจทานอีกครั้ง", "Offline. Nothing sent. Reconnect and review again."),
    permission: tx("กรุณาตรวจสอบสิทธิ์อนุมัติและการเข้าสู่ระบบ", "Check your approval permission and sign-in."),
    rejected: tx("ระบบปฏิเสธการปิดงวด กรุณารีเฟรชและตรวจสอบงวด", "Close rejected. Refresh and check the period."),
    unknown: tx("ยังยืนยันผลไม่ได้ กรุณารีเฟรชและตรวจสอบว่าล็อกแล้วหรือไม่ก่อนส่งอีกครั้ง",
      "Outcome unknown. Refresh and check the lock before trying again."),
    stale: refresh,
    confirmed: receipt?.already_closed ? tx("งวดนี้ถูกล็อกอยู่แล้ว", "Already locked") : tx("ปิดงวดแล้ว", "Period closed"),
  };
  function reason(period: string) {
    const end = erpPeriodEnd(period);
    if (!end) return tx("งวดไม่ถูกต้อง", "Invalid period");
    if (period <= latest) return tx("ล็อกแล้ว", "Already locked");
    if (period > today.slice(0, 7)) return tx("ยังไม่ถึงงวดนี้", "Future period");
    if (end >= today) return tx("งวดยังไม่สิ้นสุด", "Period has not ended");
  }

  function cancel() {
    active.current = null;
    setReview(null);
  }
  useLayoutEffect(() => {
    cancel();
    return () => { active.current = null; };
  }, [data, asOf, revision, busy, refreshFailed]);
  useLayoutEffect(() => {
    // Clear only an issue already shown before this refresh. A reply can arrive in the same render.
    const previous = shownIssue.current;
    if (previous) setOutcome(current => current === previous ? null : current);
    // The route checks this signal only before dispatch. A sent request still owns its feedback.
    return () => submission.current?.abort();
  }, [data, asOf, revision]);
  useLayoutEffect(() => {
    if (!busy) shownIssue.current = pending || receipt ? null : outcome;
  }, [busy, outcome, pending, receipt]);
  useLayoutEffect(() => {
    if (review) panel.current?.focus();
    else restoreFocus.current?.focus();
    restoreFocus.current = null;
  }, [review]);

  async function confirm() {
    if (!close || !review || active.current !== review || blocked) return;
    const { period } = review;
    cancel();
    feedback.current?.focus();
    if (today !== bangkokToday() || reason(period) || !open.some(p => p.period === period)) {
      setOutcome({ period, kind: "stale" });
      return;
    }
    const request = { period, kind: "pending" } as const;
    const finish = (result: PeriodOutcome) => setOutcome(current => current === request ? result : current);
    setOutcome(request);
    submission.current = new AbortController();
    try {
      const lock = await close(period, "CLOSED", submission.current.signal);
      finish(lock ? { period, kind: "confirmed", lock } : { period, kind: "unknown" });
    } catch (error) {
      const kind = error instanceof ErpAuthError ? "permission"
        : error instanceof ErpPeriodRefusal ? error.reason
        : error instanceof ErpNotFoundError ? "rejected" : "unknown";
      finish({ period, kind });
    }
  }

  function action(p: ErpFiscalPeriod) {
    if (!close) return null;
    if (p.status !== "OPEN") return (
      <span className="ex-sub" data-testid={`period-reopen-unavailable-${p.period}`}>{tx("เปิดงวดที่นี่ไม่ได้", "Cannot reopen here")}</span>
    );
    const issue = reason(p.period);
    return (
      <div className="ex-row justify-end">
        <button type="button" className="cl-btn" disabled={!!(blocked || issue || review)}
          data-testid={`period-toggle-${p.period}`} aria-describedby="period-rule"
          aria-label={tx(`ปิดงวด ${p.period}`, `Close period ${p.period}`)}
          onClick={e => {
            if (blocked || issue || active.current) return;
            active.current = { period: p.period, trigger: e.currentTarget };
            setReview(active.current);
            setOutcome(null);
          }}>
          <Lock size={13} aria-hidden />{tx("ปิดงวด", "Close Period")}
        </button>
        {issue && <span>{issue}</span>}
      </div>
    );
  }

  const badge = (p: ErpFiscalPeriod) => <StatusPill tone={p.status === "CLOSED" ? "warn" : "ok"}>{p.status}</StatusPill>;
  return (
    <section className="ex-section" aria-labelledby="periods-h">
      {ready && access.canPath("/close") && access.can("finance") && <p className="cl-page-sub">
        {tx("การล็อกสมุดปฏิบัติการแยกจากบัญชีองค์กร","Operational locks are separate from the company ledger.")}{" "}
        <a className="cl-btn" href="/close?book=gl">{tx("ปิดงบบัญชีองค์กร","Company close")}</a>
      </p>}
      <h2 id="periods-h" className="ex-h2">{tx("ปิดงวดบัญชี", "Accounting Period Locks")}</h2>
      {close && <p id="period-rule">
        {tx("ปิดงวดได้เมื่อพ้นวันสิ้นเดือนตามเวลาประเทศไทยเท่านั้น ระบบจะตรวจสอบอีกครั้ง",
          "Close only from the day after month end in Bangkok. The server checks again.")} {impact}
        {!open.length && " " + tx("ไม่พบงวดที่เปิดอยู่ กรุณารีเฟรชเพื่อตรวจสอบ", "No open period supplied. Refresh to check.")}
        {open.length === 1 && open[0].period === today.slice(0, 7) && " " + tx(
          "ในรายการนี้มีเพียงเดือนปัจจุบันที่เปิดอยู่ จึงยังไม่มีงวดที่สิ้นสุดแล้วให้ปิด",
          "Only the current month is shown as open here. No open month in this list has ended yet.")}
      </p>}
      <ResponsiveDataList<ErpFiscalPeriod>
        testId="erp-periods-list" rows={data.periods} rowKey={p => p.period}
        mobileTitle={p => <span className="tabular-nums">{p.period}</span>} mobileBadge={badge}
        columns={[
          { key: "period", label: tx("งวด", "Period"), render: p => <strong className="tabular-nums">{p.period}</strong> },
          { key: "status", label: tx("สถานะ", "Status"), render: badge },
          { key: "action", label: tx("จัดการ", "Action"), align: "right", render: action },
        ]}
      />
      {review && <section ref={panel} tabIndex={-1} data-testid="period-review" aria-labelledby="period-review-h" className="ex-section">
        <h3 id="period-review-h" className="ex-h2">{tx("ตรวจทานการปิดงวด", "Review period close")} {review.period}</h3>
        <p>{impact}</p>
        <div className="ex-row">
          <button type="button" className="cl-btn" data-testid="period-cancel" onClick={() => {
            restoreFocus.current = review.trigger;
            cancel();
          }}>{tx("ยกเลิก", "Cancel")}</button>
          <button type="button" className="cl-btn" data-testid="period-confirm" disabled={!!blocked}
            onClick={() => void confirm()}>{tx("ยืนยันปิดงวด", "Confirm close")}</button>
        </div>
      </section>}
      {close && <div ref={feedback} role="status" aria-atomic="true" tabIndex={-1} data-testid="period-feedback">
        {outcome && `${outcome.period} · ${messages[outcome.kind]}`}
        {receipt && ` · ${tx("ผลยืนยันระบุว่าล็อกถึง", "Receipt confirms a lock through")} ${receipt.closed_at}`}
        {stale && !pending && !busy && outcome?.kind !== "stale" && " " + refresh}
      </div>}
    </section>
  );
}

export function AccountingAssetsTab({
  data,
  asOf,
  onPostJe,
  onTogglePeriod,
  periodBusy,
  periodRefreshFailed,
  periodRevision,
  onReconcileBank,
  isBusy,
}: {
  data: ErpOverviewData["accounting"];
  asOf: string;
  // Optional handlers: the matching button is hidden when the role lacks that action.
  onPostJe?: (input: JournalInput) => Promise<void>;
  onTogglePeriod?: ClosePeriod;
  periodBusy?: boolean;
  periodRefreshFailed?: boolean;
  periodRevision?: number;
  onReconcileBank?: (lineId: string, entryRef: string) => Promise<void>;
  isBusy?: boolean;
}) {
  const { th, tx, locale } = useErpTx();
  const { session } = useAuthSession();
  const [bankEntries, setBankEntries] = useState<Record<string, string>>({});
  const [bankError, setBankError] = useState("");
  const alreadyMatched = new Set(data.bank_lines.map((line) => line.matched_entry_ref));
  const bankOptions = (line: ErpBankStatementLine) => data.journal_entries.filter((entry) =>
    entry.status === "POSTED" && !alreadyMatched.has(entry.entry_ref) &&
    (!data.bank_account_code || entry.lines.reduce((net, posting) => posting.account_code === data.bank_account_code
      ? net + posting.debit_satang - posting.credit_satang : net, 0) === line.amount_satang),
  );

  return (
    <div className="ex-stack" data-testid="erp-tab-accounting">
      <div className="ex-grid-2">
        {onPostJe && <ManualJournal
          key={JSON.stringify([session?.org_id, session?.user_id, session?.session_id, session?.operating_site, asOf])}
          data={data} asOf={asOf} onPostJe={onPostJe} isBusy={isBusy}
        />}

        {/* Period Locks & Bank Reconciliation */}
        <div className="ex-stack">
          <PeriodLocks
            key={JSON.stringify([session?.org_id, session?.user_id ?? session?.email, session?.session_id, session?.operating_site,
              session?.role, session?.roles, session?.permissions, session?.allowed_sites, session?.allowed_departments,
              session?.effective_tabs, !!onTogglePeriod, bangkokToday().slice(0, 7)])}
            data={data} asOf={asOf} revision={periodRevision} close={onTogglePeriod}
            busy={isBusy || periodBusy} refreshFailed={periodRefreshFailed}
          />

          <section className="ex-section" aria-labelledby="bank-recon-h">
            <div className="ex-section-head">
              <h2 id="bank-recon-h" className="ex-h2">
                {tx("กระทบยอดธนาคาร", "Bank Statement Reconciliation")}
              </h2>
            </div>
            {bankError ? <p className="ex-banner-crit" role="alert">{bankError}</p> : null}
            <ResponsiveDataList<ErpBankStatementLine>
              testId="erp-bank-list"
              rows={data.bank_lines}
              rowKey={(b) => b.id}
              mobileTitle={(b) => b.description}
              mobileBadge={(b) => (
                <StatusPill tone={b.status === "RECONCILED" ? "ok" : "warn"}>
                  {b.status}
                </StatusPill>
              )}
              columns={[
                { key: "tx_date", label: tx("วันที่", "Date"), render: (b) => <span className="tabular-nums">{b.tx_date}</span> },
                { key: "desc", label: tx("รายการ", "Description"), render: (b) => `${b.bank_account} · ${b.description}` },
                { key: "amount", label: tx("จำนวนเงิน", "Amount"), align: "right", render: (b) => <span className="tabular-nums">{formatBaht(b.amount_satang)}</span> },
                {
                  key: "action",
                  label: tx("จับคู่บัญชี", "Match"),
                  align: "right",
                  render: (b) => {
                    if (b.status === "RECONCILED") {
                      return <StatusPill tone="ok"><CheckCircle2 size={12} aria-hidden /> {b.matched_entry_ref}</StatusPill>;
                    }
                    if (!onReconcileBank) return null;
                    const options = bankOptions(b);
                    const entry = options.find((item) => item.entry_ref === bankEntries[b.id])?.entry_ref ?? options[0]?.entry_ref ?? "";
                    return (
                      <div className="ex-row">
                        <select className="cl-input max-w-full min-w-0" aria-label={tx("รายการบัญชี", "Journal entry") + " " + b.id} value={entry}
                          onChange={(event) => setBankEntries({ ...bankEntries, [b.id]: event.target.value })}>
                          {options.length === 0 ? <option value="">{tx("ไม่พบรายการตรงกัน", "No matching entry")}</option> : null}
                          {options.map((item) => <option key={item.entry_ref} value={item.entry_ref}>{item.entry_ref} {item.memo}</option>)}
                        </select>
                        <button type="button" className="cl-btn cl-btn-primary" disabled={isBusy || !entry}
                          data-testid={`bank-match-${b.id}`}
                          onClick={async () => {
                            setBankError("");
                            try {
                              await onReconcileBank(b.id, entry);
                            } catch (err) {
                              setBankError(err instanceof Error ? err.message : String(err));
                            }
                          }}>
                          {tx("จับคู่ยอด", "Match GL")}
                        </button>
                      </div>
                    );
                  },
                },
              ]}
            />
          </section>
        </div>
      </div>

      {/* Chart of Accounts & Fixed Assets */}
      <div className="ex-grid-2">
        <section className="ex-section" aria-labelledby="coa-h">
          <div className="ex-section-head">
            <h2 id="coa-h" className="ex-h2">
              {tx("ผังบัญชี", "Chart of Accounts")}
            </h2>
            <span className="cl-badge tabular-nums">{data.coa.length}</span>
          </div>
          <ResponsiveDataList<ErpCoaAccount>
            testId="erp-coa-list"
            rows={data.coa}
            rowKey={(a) => a.code}
            mobileTitle={(a) => `${a.code} · ${th ? a.name_th : a.name_en}`}
            mobileBadge={(a) => <span className="cl-badge">{valueLabel(a.account_type, locale)}</span>}
            columns={[
              { key: "code", label: tx("รหัส", "Code"), render: (a) => <strong className="tabular-nums">{a.code}</strong> },
              { key: "name", label: tx("ชื่อบัญชี", "Account"), render: (a) => (th ? a.name_th : a.name_en) },
              { key: "type", label: tx("หมวด", "Type"), render: (a) => <span className="cl-badge">{valueLabel(a.account_type, locale)}</span> },
              { key: "bal", label: tx("ยอดคงเหลือ", "Balance"), align: "right", render: (a) => <span className="tabular-nums">{formatBaht(a.balance_satang)}</span> },
            ]}
          />
        </section>

        <section className="ex-section" aria-labelledby="assets-h">
          <div className="ex-section-head">
            <h2 id="assets-h" className="ex-h2">
              {tx("ทะเบียนสินทรัพย์ถาวรและค่าเสื่อมราคา", "Fixed Assets & Straight-Line Depreciation")}
            </h2>
            <span className="cl-badge tabular-nums">{data.fixed_assets.length}</span>
          </div>
          <FixedAssetForms data={data} asOf={asOf} isBusy={isBusy} />
          <ResponsiveDataList<ErpFixedAsset>
            testId="erp-assets-list"
            rows={data.fixed_assets}
            rowKey={(f) => f.asset_code}
            mobileTitle={(f) => `${f.asset_code} · ${th ? f.name_th : f.name_en}`}
            mobileBadge={(f) => <span className="cl-badge">{f.department}</span>}
            columns={[
              { key: "code", label: tx("รหัส", "Asset"), render: (f) => `${f.asset_code} · ${th ? f.name_th : f.name_en}` },
              { key: "cost", label: tx("ราคาทุน", "Cost"), align: "right", render: (f) => <span className="tabular-nums">{formatBaht(f.cost_satang)}</span> },
              { key: "depr", label: tx("ค่าเสื่อม/เดือน", "Monthly Depr."), align: "right", render: (f) => <span className="tabular-nums">{formatBaht(f.monthly_depreciation_satang)}</span> },
              { key: "posted-depr", label: tx("ค่าเสื่อมที่ผ่านบัญชี", "Posted Depr."), align: "right", render: (f) => <span className="tabular-nums">{formatBaht(f.posted_depreciation_satang ?? 0)}</span> },
              { key: "nbv", label: tx("มูลค่าสุทธิ", "NBV"), align: "right", render: (f) => <strong className="tabular-nums">{formatBaht(f.nbv_satang)}</strong> },
            ]}
          />
        </section>
      </div>

      {/* Posted Journal Entries */}
      <section className="ex-section" aria-labelledby="je-list-h">
        <div className="ex-section-head">
          <h2 id="je-list-h" className="ex-h2">
            {tx("ประวัติสมุดรายวันที่ผ่านรายการแล้ว", "Posted Journal Entries")}
          </h2>
          <span className="cl-badge tabular-nums">{data.journal_entries.length}</span>
        </div>
        <ResponsiveDataList<ErpJournalEntry>
          testId="erp-je-list"
          rows={data.journal_entries}
          rowKey={(j) => j.entry_ref}
          mobileTitle={(j) => `${j.entry_ref} · ${j.memo}`}
          mobileBadge={(j) => <StatusPill tone="ok">{j.status}</StatusPill>}
          columns={[
            { key: "ref", label: tx("เลขที่", "Ref"), render: (j) => <strong className="tabular-nums">{j.entry_ref}</strong> },
            { key: "date", label: tx("วันที่", "Date"), render: (j) => <span className="tabular-nums">{j.posting_date}</span> },
            { key: "memo", label: tx("รายการ", "Memo"), render: (j) => j.memo },
            { key: "debit", label: tx("เดบิต", "Debit"), align: "right", render: (j) => <span className="tabular-nums">{formatBaht(j.total_debit_satang)}</span> },
            { key: "credit", label: tx("เครดิต", "Credit"), align: "right", render: (j) => <span className="tabular-nums">{formatBaht(j.total_credit_satang)}</span> },
          ]}
        />
      </section>
    </div>
  );
}
