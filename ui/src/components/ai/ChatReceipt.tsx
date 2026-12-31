import { onlineManager, useMutation, useQueryClient, type QueryClient } from "@tanstack/react-query";
import { useId, useImperativeHandle, useLayoutEffect, useRef, useState, type ReactNode, type Ref } from "react";
import { AccessLink } from "../AccessLink";
import { ClaimReference, MatchingClaim } from "../ClaimReference";
import { HttpError } from "../../lib/api";
import { checkedExpenseReview, expenseDetails, fetchStatement, onStatementDenied, recheckNotice, refusedForSure, retryExpenseConfirmation, requestFilter, requestMutation, useExpenseLock, type RequestResult } from "../../lib/essExpense";
import { expenseStatusLabel, fetchExpenseApprover, knownExpenseError, unreadParts } from "../../lib/expenseClaim";
import { useI18n } from "../../lib/i18n";
import { formatSatangTHB } from "../../lib/money";
import { receiptAmount, receiptCorrection, receiptDate, receiptFields, type Bill } from "./ChatReceiptFields";
import type { OCRScanResult } from "./streamClient";

export type ChatReceiptHandle = { readonly receiptKey: string; applyCorrection: (text: string) => boolean };

async function reviewBill(cache: QueryClient, date: string, amount: number, signal: AbortSignal, includeEditable: boolean) {
  const [me, approver] = await Promise.all([
    fetchStatement(cache, signal),
    fetchExpenseApprover(signal),
  ]);
  // The statement includes payroll. Retain only the claimant's matching receipt comparisons.
  const review = checkedExpenseReview(me, date, amount, includeEditable);
  if (!review) throw Error("Incomplete review");
  return { assigned: approver.assigned, name: approver.name, ...review };
}
type Review = Awaited<ReturnType<typeof reviewBill>>;

function warnings(scan: OCRScanResult, th: boolean) {
  const names: Record<string, string> = {
    date: th ? "วันที่" : "Date", totalSatang: th ? "ยอดรวม" : "Total", taxId: th ? "เลขผู้เสียภาษี" : "Tax ID",
    subtotalSatang: th ? "ยอดก่อนภาษี" : "Subtotal", vatSatang: "VAT", whtSatang: th ? "หัก ณ ที่จ่าย" : "Withholding tax",
  };
  const notes = Object.entries(scan.field_flags ?? {}).map(([key, reason]) => ({
    key: key === "totalSatang" ? "total" : key, text: `${names[key] || (th ? "เอกสาร" : "Document")} · ${reason}`,
  }));
  const printed = (key: string) => scan.extracted_fields?.find(f => f.key === key)?.value?.trim();
  const date = printed("date"), total = printed("total");
  if (date && (!receiptDate(date) || receiptDate(date) !== scan.fields?.date))
    notes.push({ key: "date", text: (th ? "ตรวจวันที่ที่อ่านได้ " : "Check printed date ") + date });
  if (total && (receiptAmount(total) == null || receiptAmount(total) !== scan.fields?.totalSatang))
    notes.push({ key: "total", text: (th ? "ตรวจยอดที่อ่านได้ " : "Check printed total ") + total });
  if (scan.prompt_injection_detected || scan.safety_issues?.length)
    notes.push({ key: "document", text: th ? "เอกสารอาจมีคำสั่งแฝง ตรวจข้อมูลกับต้นฉบับ" : "Possible instructions in the document. Compare with the original." });
  if (scan.blank_pages?.length || scan.warnings?.length || unreadParts(scan.fields).length)
    notes.push({ key: "document", text: th ? "อาจอ่านข้อมูลไม่ครบ ตรวจทุกหน้า วันที่ และยอดรวม" : "The scan may be incomplete. Check every page, date and total." });
  return notes;
}

const offline = () => navigator.onLine === false || !onlineManager.isOnline();

export function ChatReceipt({ scan, preview, correctionRef, children }: {
  scan: OCRScanResult;
  preview?: string;
  correctionRef?: Ref<ChatReceiptHandle>;
  children: (onReceiptEdit: (changes: Record<string, string> | null) => void, values: Record<string, string>) => ReactNode;
}) {
  const { locale, t } = useI18n();
  const th = locale === "th";
  const receiptKey = useId();
  const cache = useQueryClient();
  const submit = useMutation({ ...requestMutation, networkMode: "always" });
  const original = receiptFields(scan);
  const [bill, setBill] = useState(original);
  const [compare, setCompare] = useState(false);
  const [detailsOpen, setDetailsOpen] = useState(!!bill.category);
  const [zoom, setZoom] = useState(false);
  const picture = preview && /^data:image\/(?:jpeg|png|webp);base64,/.test(preview) ? preview : undefined;
  const [invalidTable, setInvalidTable] = useState(false);
  const [review, setReview] = useState<Review>();
  const [confirmed, setConfirmed] = useState<string[]>([]);
  const [sent, setSent] = useState<RequestResult>();
  const [message, setMessage] = useState("");
  const [busy, setBusy] = useState(false);
  const operation = useRef<{ controller: AbortController; posting: boolean } | null>(null);
  const date = receiptDate(bill.date);
  const amount = receiptAmount(bill.total);
  const scannedAmount = receiptAmount(original.total);
  const lock = useExpenseLock(date, amount);
  const result = sent ?? (lock.unknown ? "unknown" : lock.pending && !busy ? "pending" : undefined);
  const heading = useRef<HTMLHeadingElement>(null);
  const firstIssue = useRef<HTMLInputElement>(null);
  useLayoutEffect(() => () => operation.current?.controller.abort(), []);
  useLayoutEffect(() => onStatementDenied(cache, () => {
    const active = operation.current;
    setReview(undefined);
    setConfirmed([]);
    // A write already sent must finish and resolve its lock. A stale read must never initiate a write.
    if (active?.posting || (!review && !active)) return;
    active?.controller.abort();
    operation.current = null;
    setBusy(false);
    setMessage(t("readRestricted"));
  }), [cache, review, t]);
  useLayoutEffect(() => { (firstIssue.current ?? heading.current)?.focus(); }, [review, result]);

  const notes = warnings(scan, th);
  const fields = [
    ["vendor", th ? "ผู้ขาย" : "Seller", 200],
    ["document_no", th ? "เลขที่ใบเสร็จ" : "Receipt number", 64],
    ["date", th ? "วันที่ (ค.ศ.)" : "Date", 10],
    ["total", th ? "ยอดรวม (บาท)" : "Total (THB)", 40],
    ["category", th ? "รายละเอียดค่าใช้จ่าย" : "Expense description", 120],
  ] as const;
  const errors: Partial<Bill> = {};
  for (const [key, , limit] of fields) {
    if (bill[key].length > limit || /[\r\n]/.test(bill[key])) errors[key] = th ? `บรรทัดเดียว ไม่เกิน ${limit} ตัว` : `One line, up to ${limit} characters.`;
  }
  if (!date) errors.date = th ? "ระบุวันที่ เช่น 2026-12-01" : "Use YYYY-MM-DD, e.g. 2026-12-01.";
  if (!amount) errors.total = th ? "ระบุยอดเกิน 0 เช่น 1,250.50" : "Enter a positive amount, e.g. 1,250.50.";
  const valid = !invalidTable && !Object.keys(errors).length;
  const ready = review?.assigned && confirmed.includes("confirm") && ((!review.matches.length && !lock.review) || confirmed.includes("separate"))
    && notes.every((_, i) => confirmed.includes("flag-" + i));
  const hint = th ? "แตะช่องเพื่อแก้ หรือบอกว่า “แก้ยอดเป็น 135 บาท”" : "Edit a field or say “Change total to 135”.";
  const noPhoto = th ? "ส่งเฉพาะข้อมูลที่ตรวจแล้ว ไม่แนบรูปหรือผูกกับเอกสาร OCR" : "Only the reviewed fields are sent. No photo or OCR document is attached.";
  function edit(next: Partial<Bill>) {
    if (operation.current || result) return;
    setCompare(false);
    setBill(prev => ({ ...prev, ...next }));
    if (next.category) setDetailsOpen(true);
    setReview(undefined);
    setConfirmed([]);
    setMessage("");
  }

  useImperativeHandle(correctionRef, () => ({ receiptKey, applyCorrection(input) {
    const text = input.trim();
    const change = receiptCorrection(text);
    if (!change && !/^(?:แก้|เปลี่ยน|ยืนยัน|ส่ง|(?:ขอ|ยื่น)?เบิก|ตกลง|ใช่|อนุมัติ|(?:edit|change|set|fix|submit|send|confirm|approve|yes|ok)\b)/i.test(text)) return false;
    if (operation.current || result) {
      setMessage(th ? "ไม่ได้แก้ไข ขณะนี้ใบเบิกถูกล็อกไว้" : "No changes made. This claim is locked.");
      return true;
    }
    if (change) {
      edit(change);
      setMessage(change.total && !receiptAmount(change.total)
        ? th ? "กรอกยอดเป็นตัวเลข เช่น 135.00" : "Enter the amount in digits, e.g. 135.00."
        : th ? "แก้ข้อมูลในร่างแล้ว ตรวจอีกครั้งก่อนส่ง" : "Draft updated. Review it before sending.");
    } else {
      if (/^(แก้|เปลี่ยน|edit|change|set|fix)/i.test(text)) edit({});
      setMessage(th ? "ยังไม่ได้ส่ง แก้ทีละช่อง แล้วใช้ปุ่มส่งหลังตรวจข้อมูล" : "Nothing sent. Correct one field at a time and use the button after review.");
    }
    return true;
  } }));

  async function checkAndSend(send: boolean) {
    if ((!valid && !lock.unknown) || !amount || operation.current || sent || lock.pending || (send && (!ready || lock.unknown))) return;
    const active = { controller: new AbortController(), posting: false };
    operation.current = active;
    const { signal } = active.controller;
    setBusy(true);
    setMessage("");
    try {
      if (offline()) throw Error("Offline");
      const latest = await reviewBill(cache, date, amount, signal, lock.unknown || lock.review);
      if (signal.aborted) return;
      if (lock.unknown) {
        if (!lock.finishCheck()) return;
        void cache.invalidateQueries({ queryKey: ["ess", "me"] });
        if (!valid) return;
        setMessage(recheckNotice(latest.matches.length > 0, th));
      }
      if (!send || JSON.stringify(latest) !== JSON.stringify(review)) {
        setReview(latest);
        setConfirmed([]);
        if (send) setMessage(th ? "ข้อมูลเปลี่ยนแล้ว ตรวจผู้อนุมัติและใบเบิกอีกครั้ง" : "Details changed. Check the approver and claims again.");
        return;
      }
      const request = { kind: "expense", date, amount_satang: amount };
      const key = JSON.stringify({ ...request, ...expenseDetails(bill, "") });
      if (offline()) throw Error("Offline");
      const finish = !cache.isMutating(requestFilter(key)) && lock.reserve();
      if (!finish) {
        setConfirmed([]);
        setMessage(th ? "กำลังส่งใบเบิกนี้อยู่ ตรวจคำขอของฉันก่อน" : "This claim is being sent. Check My requests first.");
        return;
      }
      const body = JSON.stringify({ ...request, ...expenseDetails(bill, latest.token ?? "") });
      active.posting = true;
      const saved = await submit.mutateAsync({ key, kind: "expense", body, finish });
      if (!signal.aborted) setSent(saved);
    } catch (error) {
      if (signal.aborted) return;
      setConfirmed([]);
      setReview(undefined);
      if (active.posting && !refusedForSure(error)) return;
      active.posting = false;
      if (lock.unknown) {
        setMessage(th ? "ตรวจคำขอไม่ได้ ลองตรวจอีกครั้งเมื่อเชื่อมต่อแล้ว" : "Could not check requests. Reconnect and check again.");
        return;
      }
      if (error instanceof HttpError && error.code === "expense_review_required") {
        setMessage(th ? "ใบเบิกเดิมเปลี่ยนแล้ว ตรวจอีกครั้ง" : "The list of claims changed. Review again.");
        const fresh = await reviewBill(cache, date, amount, signal, lock.review).catch(() => undefined);
        if (!signal.aborted) setReview(fresh);
      } else if (error instanceof HttpError && error.status === 403) {
        setMessage(th ? "บัญชีนี้ไม่มีสิทธิ์ทำรายการ" : "This account does not have permission.");
      } else if (error instanceof HttpError && error.code === "approver_not_assigned") {
        setMessage(th ? "ยังไม่มีผู้อนุมัติ แจ้งฝ่ายบุคคลก่อนส่ง" : "No approver assigned. Contact HR before sending.");
      } else {
        setMessage(knownExpenseError(error, th) ?? (offline()
          ? th ? "ออฟไลน์ ยังไม่ได้ส่ง เชื่อมต่อแล้วตรวจอีกครั้ง" : "Offline. Nothing sent. Reconnect and review again."
          : th ? "ยังไม่ได้ส่ง ตรวจข้อมูลและลองอีกครั้ง" : "Nothing sent. Check the details and try again."));
      }
    } finally {
      if (operation.current === active) {
        operation.current = null;
        if (!signal.aborted) setBusy(false);
      }
    }
  }

  const check = (key: string, label: string) => <label key={key} className="flex min-h-11 items-center gap-2">
    <input type="checkbox" data-testid={"chat-receipt-" + key} className="size-5 shrink-0" disabled={busy}
      checked={confirmed.includes(key)} onChange={e => setConfirmed(e.target.checked ? [...confirmed, key] : confirmed.filter(k => k !== key))} />
    {label}
  </label>;

  const first = fields.find(([key]) => errors[key]) ?? fields.find(([key]) => notes.some(n => n.key === key));
  function input([key, label, limit]: typeof fields[number]) {
    const problem = errors[key] || notes.find(n => n.key === key)?.text;
    const id = receiptKey + "-" + key;
    return <div key={key} className="cl-bill-field">
      <label htmlFor={id + "-input"} className={key === "category" ? "sr-only" : ""}>{label}</label>
      <input id={id + "-input"} className="cl-input" data-testid={"chat-receipt-" + key}
        ref={first?.[0] === key ? firstIssue : undefined}
        required={key === "total" || key === "date"} inputMode={key === "total" ? "decimal" : undefined}
        aria-label={label} aria-invalid={!!errors[key]} aria-describedby={problem ? id : undefined}
        placeholder={key === "date" ? "YYYY-MM-DD" : key === "total" ? "0.00" : th ? "กรอกถ้ามี" : "Optional"}
        value={bill[key]} maxLength={limit} disabled={busy} onChange={e => edit({ [key]: e.target.value })} />
      {problem && <small id={id} className="font-semibold text-[var(--warn)]">{problem}</small>}
      {bill[key] !== original[key] && <button type="button" disabled={busy} data-testid={"restore-" + key}
        className="cl-bill-restore" onClick={() => edit({ [key]: original[key] })}>
        {th ? "คืนค่าเดิม" : "Restore"} · {original[key] || (th ? "ช่องว่าง" : "Empty")}
      </button>}
    </div>;
  }

  return <section className="cl-bill" data-testid="chat-receipt">
    <div className="cl-bill-body" data-compare={compare && !result}>
      <div className="cl-bill-fields">
      <h3 tabIndex={-1} ref={heading} className="m-0 text-base font-semibold">
        {result ? th ? "ผลการส่งใบเบิก" : "Claim result" : review ? th ? "2/2 · ตรวจยอดและผู้รับ" : "2/2 · Review and send" : th ? "1/2 · ตรวจข้อมูลใบเสร็จ" : "1/2 · Check receipt details"}
      </h3>
      {message && <p className="m-0 font-semibold" role="status">{message}</p>}
      {!result && scannedAmount != null && amount != null && scannedAmount !== amount &&
        <p data-testid="chat-receipt-total-change" role="status" className="m-0 font-semibold text-[var(--warn)]">
          {th ? "ยอดสแกน → ยอดแก้ไข" : "Scanned → corrected total"}<br />
          {formatSatangTHB(scannedAmount)} → {formatSatangTHB(amount)}
        </p>}
      {result ? <>
        <strong>{formatSatangTHB(amount!)} · {date}</strong>
        {result === "pending" ? <p role="status">{th ? "กำลังส่งใบเบิกที่วันและยอดตรงกัน รอตรวจผลก่อน" : "A claim with this date and amount is being sent. Wait for the result."}</p>
          : result === "unknown" ? <>
            <p role="alert">{th ? "ยังยืนยันผลไม่ได้ อย่าส่งซ้ำ ตรวจคำขอของฉันก่อน" : "Submission unconfirmed. Do not resend. Check My requests."}</p>
            <button type="button" data-testid="chat-receipt-recheck" className="cl-btn min-h-11" disabled={busy}
              onClick={() => void checkAndSend(false)}>{th ? "ตรวจคำขออีกครั้ง" : "Recheck requests"}</button>
          </>
          : <p role="status" data-testid="chat-receipt-sent">{th ? "ส่งใบเบิกแล้ว" : "Claim sent"} · <ClaimReference {...result} /> · {expenseStatusLabel(result.status, locale)}</p>}
        <AccessLink className="cl-btn min-h-11" to="/self-service">{th ? "คำขอของฉัน" : "My requests"}</AccessLink>
      </> : <>
        {!review ? <>
          <span className="text-[var(--muted-ink)]">{hint}</span>
          <div className="cl-bill-grid">
            {fields.slice(0, 4).map(input)}
          </div>
          <details open={detailsOpen} onToggle={e => setDetailsOpen(e.currentTarget.open)}>
            <summary className="min-h-11 cursor-pointer py-2">{th ? "รายละเอียดค่าใช้จ่าย (ถ้ามี)" : "Expense description (optional)"}</summary>
            {input(fields[4])}
          </details>
          <small>{th ? "กรอกเฉพาะข้อมูลใบเสร็จ ห้ามใส่ข้อมูลผู้ป่วย" : "Receipt details only. Do not enter patient information."}</small>
          {invalidTable && <p role="alert">{th ? "ตรวจ JSON และกรอกข้อมูลใบเสร็จเป็นข้อความ" : "Check the JSON and use text for receipt fields."}</p>}
        </> : <>
          <strong className="text-base">{formatSatangTHB(amount!)} · {date}</strong>
          {fields.map(([key, label]) => key !== "date" && key !== "total" && bill[key].trim() &&
            <span key={key}>{label} · {bill[key].trim()}</span>)}
          <span>{noPhoto}</span>
          <strong data-testid="chat-receipt-approver">{review.assigned
            ? th ? `ผู้อนุมัติปัจจุบัน · ${review.name || "หัวหน้าของคุณ"}` : `Current approver · ${review.name || "Your manager"}`
            : th ? "ยังไม่มีผู้อนุมัติ แจ้งฝ่ายบุคคลก่อนส่ง" : "No approver assigned. Contact HR before sending."}</strong>
          {review.assigned && <small>{th ? "ระบบส่งให้หัวหน้าตามที่ฝ่ายบุคคลกำหนด ณ เวลาส่ง" : "Routing follows your HR assignment at submission."}</small>}
          {review.matches.length > 0 ? <div className="grid gap-1">
            <strong>{th ? "พบใบเบิกที่วันและยอดตรงกัน ตรวจผู้ขายและเลขที่ใบเสร็จ" : "Same date and amount. Compare sellers and receipt numbers."}</strong>
            {review.matches.map(m => <MatchingClaim key={m.id} claim={m} />)}
            {check("separate", th ? "ตรวจแล้วว่าเป็นคนละใบเสร็จ" : "I checked that this is a different receipt")}
          </div> : lock.review && <div className="grid gap-1">
            <strong>{th ? "ยังไม่พบใบเดิม ระบบอาจกำลังบันทึกอยู่ ตรวจคำขอของฉันก่อนส่งอีกครั้ง" : "The earlier claim may still be saving. Check My requests before sending again."}</strong>
            {check("separate", retryExpenseConfirmation(th))}
          </div>}
          {notes.map((note, i) => check("flag-" + i, (th ? "ตรวจแล้ว · " : "Checked · ") + note.text))}
          {check("confirm", th ? "ตรวจรายการและยอดกับต้นฉบับแล้ว ไม่มีข้อมูลผู้ป่วย" : "I checked the details and total against the original. No patient data.")}
        </>}
      </>}
      {!result && <details hidden={!!review || busy}>
        <summary className="min-h-11 cursor-pointer py-2">{th ? "ตาราง OCR และเครื่องมือเอกสาร" : "OCR table and document tools"}</summary>
        {children(changes => {
          setInvalidTable(!changes);
          if (!changes) return;
          const { invoice_no, ...other } = changes;
          edit(invoice_no === undefined ? other : { ...other, document_no: invoice_no });
        }, { vendor: bill.vendor, invoice_no: bill.document_no, date: bill.date, total: bill.total })}
      </details>}
      </div>
      {!result && <aside hidden={!compare} id={receiptKey + "-source"} className="cl-bill-source">
        {picture && <div className="ob-preview-body" tabIndex={zoom ? 0 : undefined}>
          <button type="button" data-testid="chat-receipt-zoom" aria-pressed={zoom}
            aria-label={th ? "ขยายภาพ" : "Zoom image"} onClick={() => setZoom(!zoom)}>
            <img loading="lazy" src={picture} alt={th ? "ภาพใบเสร็จที่สแกน" : "Scanned receipt"} />
          </button>
        </div>}
        <p className="whitespace-pre-wrap">{scan.raw_text}</p>
      </aside>}
    </div>
    {!result && <footer className="cl-bill-controls">
      <button type="button" className="cl-btn" data-testid="chat-receipt-compare" aria-expanded={compare}
        aria-controls={receiptKey + "-source"} onClick={() => setCompare(!compare)}>
        {compare ? th ? "กลับไปใบเบิก" : "Back to claim" : th ? "ดูต้นฉบับ" : "Original"}</button>
      {!compare && <>
        {review && <button type="button" className="cl-btn" data-testid="chat-receipt-back"
          disabled={busy} onClick={() => edit({})}>{th ? "แก้ไข" : "Edit"}</button>}
        <button type="button" className="cl-btn cl-btn-primary" data-testid={review ? "chat-receipt-send" : "chat-receipt-review"}
          disabled={busy || !valid || (!!review && !ready)} onClick={() => void checkAndSend(!!review)}>
          {busy ? th ? "กำลังตรวจสอบ…" : "Checking…" : review ? th ? "ยืนยันส่งใบเบิก" : "Confirm and send" : th ? "ตรวจใบเบิก" : "Review claim"}</button>
      </>}
    </footer>}
    </section>;
}
