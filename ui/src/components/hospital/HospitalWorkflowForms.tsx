import { useMutation, useQueryClient } from "@tanstack/react-query";
import { createContext, Fragment, useContext, useEffect, useId, useLayoutEffect, useRef, useState, type ChangeEventHandler, type ReactNode } from "react";
import { flushSync } from "react-dom";
import { fetchJSON, HttpError } from "../../lib/api";
import type { DfRequest, ScopedHospitalOverview, HospitalWorkflowRecord, VatRequest } from "../../lib/hospitalApi";
import type { AccessAction } from "../../lib/access";
import { useAccess } from "../AuthGate";
import { apportionVat, calculateDf, parseBaht, VatInputOverflowError } from "./engine";
import { errorAdvice } from "./source";
import { fmtBaht, fmtDate, useTx, type Bilingual } from "./ui";

// The server's own limits (obserp/internal/hospital), checked here only to explain a mistake before sending.
const REF = /^[A-Za-z0-9][A-Za-z0-9_.:/#-]{0,63}$/;
const MONTH = /^20\d\d-(0[1-9]|1[0-2])$/;
const bangkokToday = () => new Date().toLocaleDateString("sv-SE", { timeZone: "Asia/Bangkok" });
const realDate = (v: string) => {
  const d = new Date(`${v}T00:00:00Z`);
  return /^\d{4}-\d\d-\d\d$/.test(v) && !Number.isNaN(d.getTime()) && d.toISOString().slice(0, 10) === v;
};

/** Reads the form once and collects one Thai/English error per bad field, in field order. */
class Check {
  errors: Record<string, Bilingual> = {};
  private data: FormData;
  constructor(private form: HTMLFormElement) {
    this.data = new FormData(form);
  }
  text(name: string, missing?: Bilingual) {
    // noValidate skips the browser's own check, and a half-typed date, month or number reads as "": refuse it here.
    const field = this.form.elements.namedItem(name) as HTMLInputElement | null;
    if (field?.validity?.badInput) this.fail(name, "ค่าที่กรอกไม่ครบ กรอกให้ครบหรือลบออก", "This entry is incomplete. Finish it or clear it.");
    const value = String(this.data.get(name) ?? "").trim();
    if (!value && missing) this.errors[name] ??= missing;
    return value;
  }
  fail(name: string, th: string, en: string) {
    this.errors[name] ??= { th, en };
  }
  ref(name: string, missing?: Bilingual) {
    const v = this.text(name, missing);
    if (!REF.test(v)) this.fail(name, "ใช้อักษรอังกฤษหรือตัวเลข ไม่เกิน 64 ตัว", "Use English letters or digits, up to 64 characters.");
    return v;
  }
  baht(name: string, missing?: Bilingual, invalid?: Bilingual): number | null {
    const raw = this.text(name, missing);
    // parseBaht removes commas, so reject misplaced separators before they change the amount.
    if (raw.includes(",") && !/^[1-9]\d{0,2}(,\d{3})+(\.\d{1,2})?$/.test(raw)) {
      this.fail(name, "กรอกจำนวนเงินบาท เช่น 1000 หรือ 1,000.50", "Enter a baht amount such as 1000 or 1,000.50.");
      return null;
    }
    const v = parseBaht(raw);
    if (v === null) this.errors[name] ??= invalid ?? {
      th: "กรอกจำนวนเงินเป็นบาท ทศนิยมไม่เกิน 2 ตำแหน่ง", en: "Enter a baht amount with at most two decimal places.",
    };
    return v;
  }
  whole(name: string, min: number, max: number, th: string, en: string) {
    const v = this.text(name);
    const n = Number(v);
    if (!/^\d{1,16}$/.test(v) || n < min || n > max) this.fail(name, th, en);
    return n;
  }
  month(name: string) {
    const v = this.text(name);
    if (!MONTH.test(v)) this.fail(name, "เลือกงวดเป็นเดือนและปี", "Choose a month and year.");
    return v;
  }
  date(name: "start" | "received" | "end", missing?: Bilingual) {
    const v = this.text(name, missing);
    if (!v && name === "end") return v;
    if (!realDate(v)) this.fail(name, "เลือกวัน เดือน และปีให้ถูกต้อง", "Choose a valid calendar date.");
    // The server takes start and received dates in 2000-2099 only.
    if (name !== "end" && !v.startsWith("20")) this.fail(name, "เลือกวันที่ในปี ค.ศ. 2000 ถึง 2099", "Choose a valid date from 2000 to 2099.");
    return v;
  }
  pick(name: string) {
    const v = this.text(name);
    if (!v) this.fail(name, "เลือกรายการ", "Choose an item.");
    return v;
  }
}

type Review = { payload: object; ref: string; lines: Array<[string, string]> };
const lostFocus = () => document.activeElement === document.body || !document.contains(document.activeElement);
const FieldErrors = createContext<Record<string, Bilingual>>({});

function Input({ text, name, type = "text", initial, optional, inputMode, options, choice, hint }: {
  text: string; name: string; type?: string; initial?: string; optional?: boolean; hint?: string;
  inputMode?: "decimal" | "numeric"; options?: Array<[value: string, label: string]>;
  choice?: { value: string; onChange: ChangeEventHandler<HTMLSelectElement> };
}) {
  const { pick } = useTx();
  const errors = useContext(FieldErrors);
  const error = choice?.value ? undefined : errors[name];
  const noteId = useId();
  const shared = { name, required: !optional, "aria-invalid": error ? true : undefined, "aria-describedby": error || hint ? noteId : undefined };
  return (
    <label className="hx-field">{text}
      {options ? (
        <select {...shared} {...choice}>{options.map(([value, label]) => <option value={value} key={value}>{label}</option>)}</select>
      ) : (
        <input className="cl-input" type={type} inputMode={inputMode} autoComplete="off" defaultValue={initial} {...shared} />
      )}
      {error || hint ? <span id={noteId} className={error ? "hx-error" : "hx-note"}>{error ? pick(error) : hint}</span> : null}
    </label>
  );
}
const Baht = (props: { text: string; name: string; initial?: string }) => <Input {...props} inputMode="decimal" />;

function HospitalWriteForm({ label, path, id, kind, records, refIsPayload, build, children, need, available = true, choiceKey, onChoiceExpired, onSaved }: {
  /** module:action the role must hold; the form is hidden otherwise. */
  need: [string, AccessAction];
  available?: boolean;
  choiceKey?: string;
  onChoiceExpired?: (restoreFocus: boolean) => void;
  onSaved?: () => void;
  label: string;
  path: string;
  id: string;
  /** The saved-record kind, to look the write up again after an unclear outcome. */
  kind: HospitalWorkflowRecord["kind"];
  records?: HospitalWorkflowRecord[];
  /** The reference spells out the whole payload, so a new saved record with it proves an unclear send landed.
   *  Leave unset where a saved record cannot show all that was sent (drug, doctor, amounts, terms). */
  refIsPayload?: boolean;
  build: (check: Check) => Review;
  children: ReactNode;
}) {
  const { tx, pick } = useTx();
  const cache = useQueryClient();
  const [errors, setErrors] = useState<Record<string, Bilingual>>({});
  const allowed = useAccess().can(...need);
  const [storedReview, setReview] = useState<(Review & { choiceKey?: string }) | null>(null);
  const review = storedReview?.choiceKey === choiceKey ? storedReview : null;
  const activeReview = useRef<Review | null>(null);
  // What was sent, and how many saved records already had its reference before the send.
  const [sent, setSent] = useState({ ref: "", before: 0 });
  const sending = useRef(false);
  const formRef = useRef<HTMLFormElement>(null);
  const submitRef = useRef<HTMLButtonElement>(null);
  const reviewRef = useRef<HTMLElement>(null);
  const hadReviewFocus = useRef(false);
  const headingId = useId();
  const refresh = () => cache.invalidateQueries({ queryKey: ["hospital", "overview"] });
  const mutation = useMutation({
    mutationFn: (body: object) => fetchJSON<HospitalWorkflowRecord>("/api/v2/hospital/" + path, {
      method: "POST", body: JSON.stringify(body), signal: AbortSignal.timeout(30_000),
    }),
    // Send now or fail now: a write paused offline must never resume later on its own (T3 follow-up).
    networkMode: "always",
    retry: 0,
    onSuccess: () => {
      formRef.current?.reset();
      onSaved?.();
      void refresh();
    },
    onError: () => void refresh(),
    onSettled: () => {
      sending.current = false;
      setReview(null);
    },
  });
  useEffect(() => {
    if (review) reviewRef.current?.focus();
  }, [review]);
  // Drop a stale review without remounting the mutation or losing an uncertain receipt.
  useLayoutEffect(() => {
    if (!storedReview || review) return;
    setReview(null);
    if (allowed && available && mutation.isIdle && !sending.current) onChoiceExpired?.(hadReviewFocus.current && lostFocus());
  }, [storedReview, review, allowed, available, mutation.isIdle, onChoiceExpired]);
  const tracksChoice = choiceKey !== undefined;
  useEffect(() => {
    if ((mutation.isError || mutation.isSuccess) && (!tracksChoice || lostFocus())) submitRef.current?.focus();
  }, [mutation.isError, mutation.isSuccess, tracksChoice]);
  if (!allowed) return null;

  if (!available && mutation.isIdle) return null;

  const error = mutation.error;
  // No answer, a timeout or a server fault: the write may have landed, so check saved records before resending.
  const unclear = mutation.isError && !(error instanceof HttpError && error.status < 500);
  const saved = (ref: string) => records?.filter((record) => record.kind === kind && record.ref === ref).length ?? 0;
  // Proof needs a record that matches the whole payload and was not there before the send. Another operator
  // can take the same reference, so where the record cannot show the payload, staff check by hand.
  const found = unclear && !!refIsPayload && saved(sent.ref) > sent.before;
  const confirm = () => {
    if (!review || sending.current || (tracksChoice && activeReview.current !== review)) return;
    sending.current = true;
    setSent({ ref: review.ref, before: saved(review.ref) });
    mutation.mutate(review.payload);
  };
  const cancel = () => {
    flushSync(() => setReview(null));
    submitRef.current?.focus();
  };
  return (
    <details className="hx-block">
      <summary className="hx-tap hx-write-summary flex items-center cursor-pointer font-semibold">{label}</summary>
      {available ? <form data-testid={id} ref={formRef} noValidate onSubmit={(event) => {
        event.preventDefault();
        if (tracksChoice && (review || sending.current || mutation.isPending)) return;
        const check = new Check(event.currentTarget);
        const next = build(check);
        const bad = Object.keys(check.errors);
        if (!tracksChoice || !unclear || !bad.length) mutation.reset();
        setErrors(check.errors);
        if (bad.length) {
          (event.currentTarget.elements.namedItem(bad[0]) as HTMLElement | null)?.focus();
          return;
        }
        setReview(tracksChoice ? { ...next, choiceKey } : next);
      }}>
        <FieldErrors.Provider value={errors}>
          <fieldset className="hx-form" disabled={!!review || mutation.isPending}>
            {children}
            <div style={{ gridColumn: "1 / -1" }}>
              <button ref={submitRef} type="submit" className="cl-btn cl-btn-primary hx-tap">{tx("ตรวจทานก่อนบันทึก", "Review before saving")}</button>
            </div>
          </fieldset>
        </FieldErrors.Provider>
      </form> : null}
      {available && review ? (
        <section className={["longstay", "amortise", "void_amortisation"].includes(kind) ? "hx-review hx-longstay-review" : "hx-review"}
          data-testid={id + "-review"} tabIndex={-1} aria-labelledby={headingId}
          ref={!tracksChoice ? reviewRef : (node) => {
            // Capture focus while the section and its buttons are still attached.
            if (!node) hadReviewFocus.current = !!reviewRef.current?.contains(document.activeElement);
            reviewRef.current = node;
          }}>
          <h4 id={headingId}>{tx("ตรวจทานก่อนบันทึก", "Check before saving")}</h4>
          <dl className={kind === "mixed_vat" ? "hx-vat-review" : undefined}>
            <dt>{tx("รายการ", "Record")}</dt><dd>{label}</dd>
            {review.lines.map(([name, value]) => <Fragment key={name}><dt>{name}</dt><dd>{value}</dd></Fragment>)}
          </dl>
          <p className="hx-note">{tx("ยังไม่ได้บันทึก กดยืนยันเพื่อบันทึกหนึ่งครั้ง", "Not saved yet. Confirm to save once.")}</p>
          <div className="hx-row">
            <button type="button" className="cl-btn cl-btn-primary hx-tap" data-testid={id + "-confirm"} disabled={mutation.isPending}
              ref={!tracksChoice ? undefined : (button) => { activeReview.current = button ? review : null; }} onClick={confirm}>
              {mutation.isPending ? tx("กำลังบันทึก…", "Saving…") : tx("ยืนยันบันทึก", "Confirm and save")}
            </button>
            <button type="button" className="cl-btn hx-tap" data-testid={id + "-cancel"} disabled={mutation.isPending} onClick={cancel}>
              {tx("กลับไปแก้ไข", "Back to edit")}
            </button>
          </div>
        </section>
      ) : null}
      {mutation.isSuccess ? (
        <p role="status">{tx("บันทึกแล้ว", "Saved")} {mutation.data.journal?.entry_ref ?? mutation.data.ref}</p>
      ) : null}
      {found ? <p role="status">{tx("พบรายการนี้ในรายการที่บันทึกแล้ว ไม่ต้องส่งซ้ำ", "Found in saved records. No need to send again.")}</p> : null}
      {unclear && !found ? (
        <p role="alert" className="hx-note">{pick(errorAdvice(error))} {tx("ตรวจรายการที่บันทึกก่อนส่งซ้ำ", "Check saved records before sending again.")}</p>
      ) : null}
      {mutation.isError && !unclear ? <p role="alert" className="hx-note">{pick(errorAdvice(error))}</p> : null}
    </details>
  );
}

function LongstaySavedSummary({ record }: { record: HospitalWorkflowRecord }) {
  const { tx } = useTx();
  const ref = record.journal?.entry_ref ?? record.ref;
  const amount = fmtBaht(record.total_satang);
  const status = record.kind === "longstay" && record.status === "prepaid" ? tx("รับเงินล่วงหน้าแล้ว", "Prepayment received")
    : record.kind === "amortise" && record.status === "amortised" ? tx("รับรู้รายได้แล้ว", "Revenue recognised")
    : record.kind === "void_amortisation" && record.status === "voided" ? tx("กลับรายการแล้ว", "Reversed")
    : tx("ไม่ทราบสถานะ", "Unknown status");
  return (
    <details className="hx-review hx-longstay-review">
      <summary className="hx-tap cursor-pointer">{tx("ดูสรุปรายการที่บันทึก", "View saved record summary")} · {ref} · {status} · {amount}</summary>
      <dl>
        <dt>{tx("เลขอ้างอิงรายการ", "Record reference")}</dt><dd>{ref}</dd>
        <dt>{tx("สถานะรายการ", "Record status")}</dt><dd>{status}</dd>
        <dt>{tx("จำนวนเงินที่บันทึก", "Recorded amount")}</dt><dd>{amount}</dd>
      </dl>
    </details>
  );
}

function vatRuleLabel(rule: string, common: number | undefined, tx: ReturnType<typeof useTx>["tx"]) {
  switch (rule) {
    case "EXEMPT_GE_90": return tx("รายได้ยกเว้นภาษีตั้งแต่ 90%", "Exempt revenue at least 90%");
    case "VATABLE_GE_90": return tx("รายได้ที่เสียภาษีตั้งแต่ 90%", "Taxable revenue at least 90%");
    case "APPORTIONED":
      if (common === 0) return tx("ไม่มีภาษีซื้อส่วนกลางให้เฉลี่ย", "No common input VAT to apportion");
      if (common == null) return tx("วิธีคำนวณตามสัดส่วนรายได้ที่เสียภาษี", "Taxable revenue share method");
      return tx("เฉลี่ยตามสัดส่วนรายได้ที่เสียภาษี", "Apportioned by taxable revenue share");
    default: return rule;
  }
}

function SavedVatPeriod({ record }: { record: HospitalWorkflowRecord }) {
  const { tx } = useTx();
  // Saved records omit the common split. tax_satang includes direct claimable input.
  return <>
    {record.journal?.entry_ref ?? record.ref}
    {record.status && <> · {tx("กฎที่บันทึก", "Saved rule")} {vatRuleLabel(record.status, record.total_satang, tx)}</>}
    {record.total_satang != null && <> · {tx("ภาษีซื้อส่วนกลาง", "Common input VAT")} {fmtBaht(record.total_satang)}</>}
    {record.tax_satang != null && <> · {tx("ภาษีซื้อที่หักได้รวมส่วนตรง", "Total claimable VAT including direct input")} {fmtBaht(record.tax_satang)}</>}
  </>;
}

function SavedRecords({ records, kinds }: { records?: HospitalWorkflowRecord[]; kinds: HospitalWorkflowRecord["kind"][] }) {
  const { tx } = useTx();
  const selected = records?.filter((record) => kinds.includes(record.kind)) ?? [];
  if (!selected.length) return null;
  return (
    <section className="hx-block" data-testid={`saved-hospital-${kinds[0]}`}>
      <h3>{tx("รายการที่บันทึก", "Saved records")}</h3>
      <ul>
        {selected.map((record) => (
          <li key={record.kind + ":" + record.ref}>
            {record.kind === "mixed_vat" ? <SavedVatPeriod record={record} /> :
              record.kind === "longstay" || record.kind === "amortise" || record.kind === "void_amortisation" ? <LongstaySavedSummary record={record} /> : <>
              {record.journal?.entry_ref ?? record.ref} · {record.kind === "doctor_fee" && record.status === "statement_saved"
                ? tx("บันทึกใบสรุปแล้ว", "Statement saved") : record.status}
              {record.kind === "dispense" ? record.picks?.map((pick) => ` · ${pick.lot_no} × ${pick.qty_base}`) : ` · ${fmtBaht(record.total_satang)}`}
            </>}
          </li>
        ))}
      </ul>
    </section>
  );
}

function DoctorFeeShare() {
  const { tx, pick } = useTx();
  const error = useContext(FieldErrors).share;
  const id = useId();
  // A native output resets with the uncontrolled input when a save succeeds.
  const percent = useRef<HTMLOutputElement>(null);
  const initial = 7000;
  return (
    <div className="hx-field">
      <span>
        <label htmlFor={id}>{tx("ส่วนแบ่งแพทย์ 40(6) (10,000 = 100%) ระบุเมื่อมีรายได้ 40(6)", "40(6) Physician share (10,000 = 100%) · Required only with practice fees")}</label>
        {" · "}<output ref={percent} id={id + "-percent"} htmlFor={id}>{`${initial / 100}%`}</output>
      </span>
      <input id={id} name="share" className="cl-input" inputMode="numeric" autoComplete="off" defaultValue={initial}
        aria-invalid={error ? true : undefined} aria-describedby={error ? `${id}-error ${id}-percent` : id + "-percent"}
        onChange={(event) => {
          const raw = event.currentTarget.value.trim();
          const bps = Number(raw);
          if (percent.current) percent.current.value = /^\d{1,16}$/.test(raw) && bps <= 10_000 ? `${bps / 100}%` : "—";
        }} />
      {error ? <span id={id + "-error"} className="hx-error">{pick(error)}</span> : null}
    </div>
  );
}

export function DoctorFeeStatementForm({ overview }: { overview: ScopedHospitalOverview }) {
  const { tx, th } = useTx();
  return (
    <>
      <HospitalWriteForm label={tx("บันทึกใบสรุปค่าแพทย์", "Save doctor fee statement")} path="df/statements" id="save-doctor-fee" need={["doctor_fees", "create"]}
        kind="doctor_fee" records={overview.workflow_records}
        build={(c) => {
          const ref = c.ref("ref", { th: "กรอกรหัสใบสรุป", en: "Enter the statement reference." });
          const doctor = c.ref("doctor", { th: "กรอกรหัสแพทย์", en: "Enter the physician staff reference." });
          const period = c.text("period");
          if (!MONTH.test(period)) c.fail("period", "เลือกงวดเดือนและปี ค.ศ. 2000 ถึง 2099", "Choose a month from 2000 to 2099.");
          const max = fmtBaht(Number.MAX_SAFE_INTEGER);
          const amount = (name: string) => c.baht(name, undefined, {
            th: `กรอกจำนวนเงินเป็นบาทตั้งแต่ 0 ถึง ${max} ทศนิยมไม่เกิน 2 ตำแหน่ง`,
            en: `Enter a baht amount from 0 to ${max} with at most two decimal places.`,
          });
          const salary = amount("salary");
          const hire = amount("hire");
          const practice = amount("practice");
          if (salary === 0 && hire === 0 && practice === 0) c.fail("salary", "กรอกจำนวนเงินอย่างน้อยหนึ่งช่อง", "Enter at least one amount.");
          const contracts: DfRequest["doctors"][number]["contracts"] = [];
          const lines: Review["lines"] = [[tx("รหัสใบสรุป", "Statement"), ref], [tx("รหัสแพทย์", "Physician"), doctor], [tx("งวด", "Period"), fmtDate(period, th)]];
          if (salary !== null && salary > 0) {
            contracts.push({ income_type: "40(1)", fixed_satang: salary });
            lines.push([tx("40(1) เงินเดือน", "40(1) Salary"), fmtBaht(salary)]);
          }
          if (hire !== null && hire > 0) {
            contracts.push({ income_type: "40(2)", fixed_satang: hire });
            lines.push([tx("40(2) ค่าจ้างทำงาน", "40(2) Hire of work"), fmtBaht(hire)]);
          }
          if (practice !== null && practice > 0) {
            const share = c.whole("share", 0, 10_000, "ใส่จำนวนเต็ม 0 ถึง 10,000 (10,000 = 100%)", "Enter a whole number from 0 to 10,000 (10,000 = 100%).");
            contracts.push({
              income_type: "40(6)", tiers: [{ up_to_satang: 0, doctor_bps: share }],
              lines: [{ encounter_ref: ref, payer_type: "SELF_PAY", fee_satang: practice, collected: true }],
            });
            lines.push(
              [tx("40(6) รายได้ที่เรียกเก็บ", "40(6) Practice fees"), fmtBaht(practice)],
              [tx("ส่วนแบ่งแพทย์", "Physician share"), `${share} / 10000 (${share / 100}%)`],
            );
          }
          const input = { period, doctors: [{ doctor_ref: doctor, contracts }] };
          if (!Object.keys(c.errors).length) {
            try {
              const estimate = calculateDf(input).doctors[0];
              lines.push(
                [tx("ยอดจ่ายก่อนหักภาษีโดยประมาณ", "Estimated gross payable"), fmtBaht(estimate.payable_gross_satang)],
                [tx("ภาษีหัก ณ ที่จ่ายโดยประมาณ", "Estimated withholding tax"), fmtBaht(estimate.wht_satang)],
                [tx("ยอดจ่ายสุทธิโดยประมาณ", "Estimated net payable"), fmtBaht(estimate.net_payable_satang)],
              );
            } catch {
              // The engine wraps all failures alike. Check the combined and default annualised amounts.
              const fixed = (salary ?? 0) + (hire ?? 0);
              const overflow = !Number.isSafeInteger(fixed + (practice ?? 0)) || !Number.isSafeInteger(fixed * 12);
              for (const [name, value] of Object.entries({ salary, hire, practice })) {
                if (!value) continue;
                if (overflow) c.fail(name, "ยอดรวมหรือรายได้ต่อปีสูงเกินกว่าจะคำนวณได้ กรุณาลดยอดแล้วตรวจทานอีกครั้ง", "Reduce the amounts and review again. The total or annualised pay is too large to calculate safely.");
                else c.fail(name, "คำนวณยอดประมาณการไม่ได้ กรุณาตรวจสอบข้อมูลในใบสรุปแล้วลองอีกครั้ง", "Could not estimate the payment. Check the statement and try again.");
              }
            }
          }
          return { ref, lines, payload: { ref, input } };
        }}>
        <p className="hx-note" style={{ gridColumn: "1 / -1" }}>{tx(
          "ยอดประมาณการใช้ข้อมูลในใบสรุปนี้และค่าเริ่มต้นของระบบ การปรับตารางเปรียบเทียบไม่มีผลต่อใบสรุป",
          "Estimates use this statement and the default settings. Changes in the comparison do not affect the statement.",
        )}</p>
        <Input text={tx("รหัสใบสรุป", "Statement reference")} name="ref" />
        <Input text={tx("รหัสแพทย์", "Physician staff reference")} name="doctor" />
        <Input text={tx("งวด", "Period")} name="period" type="month" initial={overview.as_of.slice(0, 7)} />
        <Baht text={tx("40(1) เงินเดือน (บาท)", "40(1) Salary (THB)")} name="salary" initial="0" />
        <Baht text={tx("40(2) ค่าจ้างทำงาน (บาท)", "40(2) Hire of work (THB)")} name="hire" initial="0" />
        <Baht text={tx("40(6) รายได้ที่เรียกเก็บ (บาท)", "40(6) Collected practice fees (THB)")} name="practice" initial="0" />
        <DoctorFeeShare />
      </HospitalWriteForm>
      <SavedRecords records={overview.workflow_records} kinds={["doctor_fee"]} />
    </>
  );
}

export function VATPeriodForm({ overview }: { overview: ScopedHospitalOverview }) {
  const { tx, th } = useTx();
  return (
    <>
      <HospitalWriteForm label={tx("บันทึกเฉลี่ยภาษีซื้อตามงวด", "Save VAT apportionment period")} path="vat/periods" id="save-vat-period" need={["mixed_vat", "create"]}
        kind="mixed_vat" records={overview.workflow_records}
        build={(c) => {
          const branch = c.text("branch");
          if (!/^\d{5}$/.test(branch)) c.fail("branch", "ใส่รหัสสาขาเป็นตัวเลข 5 หลัก", "Enter the 5-digit branch code.");
          const period = c.month("period");
          const [exempt, vatable, vat, vatableInput, exemptInput] =
            ["exempt", "vatable", "vat", "vatable_input", "exempt_input"].map((name) => c.baht(name) ?? 0);
          const input: VatRequest = {
            revenue: [{ class: "MEDICAL", amount_satang: exempt }, { class: "COSMETIC", amount_satang: vatable }],
            common_input_vat_satang: vat,
            direct_vatable_input_vat_satang: vatableInput,
            direct_exempt_input_vat_satang: exemptInput,
          };
          const lines: Review["lines"] = [
            [tx("สาขา", "Branch"), branch], [tx("งวดภาษี", "Tax period"), fmtDate(period, th)],
            [tx("รายได้ยกเว้นภาษี", "Exempt revenue"), fmtBaht(exempt)], [tx("รายได้ที่เสียภาษี", "Vatable revenue"), fmtBaht(vatable)],
            [tx("ภาษีซื้อส่วนกลาง", "Common input VAT"), fmtBaht(vat)],
            [tx("ภาษีซื้อกิจการเสียภาษี", "Direct vatable input VAT"), fmtBaht(vatableInput)],
            [tx("ภาษีซื้อกิจการยกเว้น", "Direct exempt input VAT"), fmtBaht(exemptInput)],
          ];
          if (!Object.keys(c.errors).length) {
            const overflow = (name: string) => c.fail(name, "ยอดรวมสูงเกินไป กรุณาลดยอดแล้วตรวจทานอีกครั้ง", "Reduce the amounts and review again. The total is too large.");
            try {
              const estimate = apportionVat(input);
              lines.push(
                [tx("กฎที่คาดว่าจะใช้", "Estimated rule"), estimate.total_revenue_satang === 0
                  ? tx("ไม่มีรายได้และภาษีซื้อส่วนกลางให้เฉลี่ย", "No revenue or common VAT to apportion") : vatRuleLabel(estimate.rule, vat, tx)],
                [tx("ภาษีซื้อส่วนกลางที่หักได้โดยประมาณ", "Estimated claimable common VAT"), fmtBaht(estimate.common_claimable_satang)],
                [tx("ภาษีซื้อส่วนกลางที่หักไม่ได้โดยประมาณ", "Estimated disallowed common VAT"), fmtBaht(estimate.common_disallowed_satang)],
                [tx("ภาษีซื้อที่หักได้รวมส่วนตรงโดยประมาณ", "Estimated total claimable VAT including direct input"), fmtBaht(estimate.claimable_input_vat_satang)],
              );
            } catch (error) {
              if (error instanceof VatInputOverflowError) {
                if (error.vatable) overflow("vatable_input");
                if (error.exempt) overflow("exempt_input");
              } else if (!exempt && !vatable && vat) c.fail("vat", "กรอกรายได้ก่อนเฉลี่ยภาษีซื้อส่วนกลาง หรือใส่ภาษีซื้อส่วนกลางเป็น 0", "Enter revenue to apportion common VAT or set common VAT to zero.");
              else if (!Number.isSafeInteger(exempt + vatable)) overflow("exempt");
              else c.fail("vat", "คำนวณยอดประมาณการไม่ได้ กรุณาตรวจสอบข้อมูลแล้วลองอีกครั้ง", "Could not estimate VAT. Check the amounts and try again.");
            }
          }
          return { ref: `${branch}:${period}`, lines, payload: { branch, period, input } };
        }}>
        <p className="hx-note" style={{ gridColumn: "1 / -1" }}>{tx(
          "ยอดประมาณการใช้ข้อมูลในแบบฟอร์มนี้เท่านั้น การปรับผลจำลองไม่มีผลต่องวดที่จะบันทึก",
          "Estimates use only this form. What-if settings do not affect the period you save.",
        )}</p>
        <Input text={tx("รหัสสาขา 5 หลัก", "5-digit branch code")} name="branch" inputMode="numeric" />
        <Input text={tx("งวดภาษี", "Tax period")} name="period" type="month" initial={overview.as_of.slice(0, 7)} />
        <Baht text={tx("รายได้ยกเว้นภาษี (บาท)", "Exempt revenue (THB)")} name="exempt" />
        <Baht text={tx("รายได้ที่เสียภาษี (บาท)", "Vatable revenue (THB)")} name="vatable" />
        <Baht text={tx("ภาษีซื้อส่วนกลาง (บาท)", "Common input VAT (THB)")} name="vat" />
        <Baht text={tx("ภาษีซื้อกิจการเสียภาษี (บาท)", "Direct vatable input VAT (THB)")} name="vatable_input" initial="0" />
        <Baht text={tx("ภาษีซื้อกิจการยกเว้น (บาท)", "Direct exempt input VAT (THB)")} name="exempt_input" initial="0" />
      </HospitalWriteForm>
      <SavedRecords records={overview.workflow_records} kinds={["mixed_vat"]} />
    </>
  );
}

export function PharmacyDispenseForm({ overview }: { overview: ScopedHospitalOverview }) {
  const { tx } = useTx();
  const [query, setQuery] = useState("");
  const [choice, setChoice] = useState<{ code: string; key: string } | null>(null);
  const [expired, setExpired] = useState(false);
  const searchRef = useRef<HTMLInputElement>(null);
  const need: [string, AccessAction] = ["pharmacy_stock", "edit"];
  const allowed = useAccess().can(...need);
  // Both write stores issue hospital book lots. An inventory SKU can even equal a book code.
  const { pharmacy } = overview;
  const book = pharmacy?.real_stock === false;
  const levels = allowed && book ? pharmacy.stock_levels : [];
  type Item = typeof levels[number];
  // The write carries only a code. A duplicate cannot safely identify either row.
  const byCode = new Map<string, Item | null>();
  for (const row of levels) {
    const code = row.drug_code;
    if (typeof code === "string" && /^[0-9]{24}$/.test(code)) byCode.set(code, byCode.has(code) ? null : row);
  }
  const stock = [...byCode.values()].filter((row): row is Item => !!row && row.qty_base > 0);
  const filter = query.trim().toLowerCase();
  const matches = stock.filter((row) => row.drug_code.toLowerCase().includes(filter) || row.name?.toLowerCase().includes(filter));
  const identity = (row: Item) => JSON.stringify([row.drug_code, row.name, row.base_unit, row.pack_unit, row.base_per_pack]);
  const label = (row: Item) => row.name ? `${row.drug_code} · ${row.name}` : row.drug_code;
  const item = choice && matches.find((row) => row.drug_code === choice.code && identity(row) === choice.key);
  // Clearing the snapshot prevents a removed code from reviving an old draft when it returns.
  if (choice && !item) setChoice(null);
  if (expired && (!allowed || !book || item)) setExpired(false);
  if (!allowed && query) setQuery("");
  return (
    <>
      {allowed && !book ? <p role="status" className="hx-notice">
        {pharmacy?.real_stock === true
          ? tx("รายการนี้มาจากคลังสินค้าขององค์กร จึงใช้จ่ายเวชภัณฑ์จากบัญชีสต็อกของโรงพยาบาลไม่ได้", "This list comes from the organisation’s inventory. Dispensing here requires the hospital stock book.")
          : tx("ไม่สามารถยืนยันแหล่งที่มาของสต็อกได้ จึงจ่ายเวชภัณฑ์จากรายการนี้ไม่ได้", "We can’t verify the stock source. Dispensing is unavailable for this list.")}
      </p> : null}
      <HospitalWriteForm label={tx("บันทึกจ่ายเวชภัณฑ์", "Record a stock dispense")} path="pharmacy/dispenses" id="save-pharmacy-dispense" need={need}
        kind="dispense" records={overview.workflow_records} available={book}
        choiceKey={choice?.key ?? ""}
        onChoiceExpired={(restoreFocus) => {
          setExpired(true);
          if (restoreFocus) searchRef.current?.focus();
        }}
        onSaved={() => { setChoice(null); setQuery(""); }}
        build={(c) => {
          const ref = c.ref("ref");
          const drug = c.pick("drug");
          if (!item || item.drug_code !== drug) {
            setChoice(null);
            c.fail("drug", "เลือกสินค้าอีกครั้ง", "Choose the item again.");
          }
          const qty = c.whole("qty", 1, Number.MAX_SAFE_INTEGER, "ใส่จำนวนเต็มมากกว่า 0", "Enter a whole number above 0.");
          return {
            ref,
            lines: [[tx("รหัสใบจ่าย", "Dispense"), ref], [tx("สินค้า", "Item"), item ? label(item) : ""], [tx("จำนวน", "Quantity"), `${qty.toLocaleString()} ${item?.base_unit ?? ""}`.trim()]],
            payload: { ref, drug_code: drug, qty_base: qty },
          };
        }}>
        <Input text={tx("รหัสใบจ่าย (ไม่มีข้อมูลผู้ป่วย)", "Dispense reference (no patient data)")} name="ref" />
        <label className="hx-field">{tx("ค้นหาด้วยชื่อหรือรหัสสินค้า", "Search by item name or code")}
          <input ref={searchRef} type="search" className="cl-input" autoComplete="off" value={query}
            onChange={(event) => { setExpired(false); setQuery(event.currentTarget.value); }} />
        </label>
        <Input text={tx("สินค้า TMT", "TMT item")} name="drug"
          options={[["", tx("เลือกสินค้า", "Choose an item")], ...matches.map((row): [string, string] => [row.drug_code, label(row)])]}
          choice={{ value: item?.drug_code ?? "", onChange: (event) => {
            const row = matches.find((row) => row.drug_code === event.currentTarget.value);
            setChoice(row ? { code: row.drug_code, key: identity(row) } : null);
          } }} />
        <Input text={tx("จำนวนหน่วยย่อย", "Quantity in base units")} name="qty" inputMode="numeric" />
        <p className="hx-dispense-selection" role="status">
          {expired && tx("ข้อมูลสินค้าเปลี่ยน ปิดหน้าตรวจทานแล้ว ", "Item details changed. Review closed. ")}
          {item ? `${label(item)} · ${tx("หน่วยย่อย", "Base unit")}: ${item.base_unit}`
            : !stock.length ? tx("ไม่มีสินค้าที่เลือกจ่ายได้ในรายการที่โหลด", "No items in the loaded list are eligible for dispensing.")
            : !matches.length ? tx("ไม่พบสินค้าที่ตรงกัน ลองค้นหาด้วยชื่อหรือรหัสอื่น", "No matching items. Try another name or code.")
            : tx(`เลือกสินค้าจาก ${matches.length} รายการ`, `Choose an item from ${matches.length} ${matches.length === 1 ? "result" : "results"}.`)}
        </p>
      </HospitalWriteForm>
      <SavedRecords records={overview.workflow_records} kinds={["dispense"]} />
    </>
  );
}

export function LongstayWorkflowForms({ overview }: { overview: ScopedHospitalOverview }) {
  const { tx, th } = useTx();
  const saved = overview.workflow_records ?? [];
  const contracts = saved.filter((record) => record.kind === "longstay");
  const voided = new Set(saved.filter((record) => record.kind === "void_amortisation").map((record) => record.ref));
  const amortised = saved.filter((record) => record.kind === "amortise" && !voided.has(record.ref));
  return (
    <>
      <HospitalWriteForm label={tx("บันทึกสัญญาและเงินรับล่วงหน้า", "Save contract and prepayment")} path="longstay/contracts" id="save-longstay-contract" need={["longstay", "create"]}
        kind="longstay" records={saved}
        build={(c) => {
          const ref = c.ref("ref", { th: "กรอกรหัสสัญญา", en: "Enter the contract reference." });
          const unit = c.ref("unit", { th: "กรอกรหัสห้อง", en: "Enter the unit reference." });
          const pkg = c.ref("package", { th: "กรอกรหัสแพ็กเกจ", en: "Enter the package code." });
          const start = c.date("start", { th: "เลือกวันเริ่มสัญญา", en: "Choose the start date." });
          const end = c.date("end");
          if (end && !c.errors.start && end < start) c.fail("end", "วันสิ้นสุดต้องไม่ก่อนวันเริ่ม", "The end date cannot be before the start.");
          const received = c.date("received", { th: "เลือกวันที่รับเงิน", en: "Choose the received date." });
          if (received > bangkokToday()) c.fail("received", "วันที่รับเงินต้องไม่เกินวันนี้", "The received date cannot be in the future.");
          const prepaid = c.baht("prepaid", { th: "กรอกเงินรับล่วงหน้า", en: "Enter the prepaid amount." });
          if (prepaid === 0) c.fail("prepaid", "เงินรับล่วงหน้าต้องมากกว่า 0", "The prepaid amount must be above 0.");
          const vatable = c.baht("vatable", { th: "กรอกค่าบริการเสีย VAT รายเดือน", en: "Enter the monthly vatable amount." });
          const exempt = c.baht("exempt", { th: "กรอกค่าบริการยกเว้น VAT รายเดือน", en: "Enter the monthly exempt amount." });
          if (vatable === 0 && exempt === 0) c.fail("vatable", "กรอกค่าบริการรายเดือนอย่างน้อยหนึ่งช่อง", "Enter at least one monthly amount.");
          const lines: Review["lines"] = [[tx("รหัสสัญญา", "Contract"), ref], [tx("รหัสห้อง", "Unit"), unit], [tx("รหัสแพ็กเกจ", "Package"), pkg], [tx("วันเริ่ม", "Start"), fmtDate(start, th)]];
          if (end) lines.push([tx("วันสิ้นสุด", "End"), fmtDate(end, th)]);
          lines.push(
            [tx("วันที่รับเงิน", "Received"), fmtDate(received, th)], [tx("เงินรับล่วงหน้า", "Prepaid"), fmtBaht(prepaid)],
            [tx("รายเดือนเสีย VAT", "Monthly vatable"), fmtBaht(vatable)], [tx("รายเดือนยกเว้น VAT", "Monthly exempt"), fmtBaht(exempt)],
          );
          return {
            ref, lines,
            payload: {
              received, prepaid_satang: prepaid,
              contract: { contract_ref: ref, unit_ref: unit, package_code: pkg, start, end, monthly_vatable_satang: vatable, monthly_exempt_satang: exempt },
            },
          };
        }}>
        <Input text={tx("รหัสสัญญา", "Contract reference")} name="ref" />
        <Input text={tx("รหัสห้อง", "Unit reference")} name="unit" />
        <Input text={tx("รหัสแพ็กเกจ", "Package code")} name="package" />
        <Input text={tx("วันเริ่ม", "Start date")} name="start" type="date" hint={tx("ต้องระบุวันเริ่มสัญญา ไม่มีวันที่เลือกไว้ล่วงหน้า", "Required. No start date is preselected.")} />
        <Input text={tx("วันสิ้นสุด (ไม่บังคับ)", "End date (optional)")} name="end" type="date" optional />
        <Input text={tx("วันที่รับเงิน", "Received date")} name="received" type="date" initial={overview.as_of} hint={tx("ต้องระบุ ตรวจสอบวันที่รับเงิน", "Required. Check when the payment was received.")} />
        <Baht text={tx("เงินรับล่วงหน้า (บาท)", "Prepaid amount (THB)")} name="prepaid" />
        <Baht text={tx("ค่าบริการเสีย VAT รายเดือน (บาท)", "Monthly vatable amount (THB)")} name="vatable" />
        <Baht text={tx("ค่าบริการยกเว้น VAT รายเดือน (บาท)", "Monthly exempt amount (THB)")} name="exempt" initial="0" />
      </HospitalWriteForm>
      {contracts.length ? (
        <HospitalWriteForm label={tx("รับรู้รายได้ตามงวด", "Amortise prepaid revenue")} path="longstay/amortise" id="amortise-longstay" need={["longstay", "edit"]}
          kind="amortise" records={saved} refIsPayload
          build={(c) => {
            const contract = c.pick("contract");
            const period = c.month("period");
            if (period >= bangkokToday().slice(0, 7)) c.fail("period", "เลือกงวดที่สิ้นสุดแล้ว", "Choose a month that has ended.");
            return {
              ref: `${contract}:${period}`,
              lines: [[tx("สัญญา", "Contract"), contract], [tx("งวด", "Period"), fmtDate(period, th)]],
              payload: { contract_ref: contract, period },
            };
          }}>
          <Input text={tx("สัญญา", "Contract")} name="contract" options={contracts.map((record) => [record.ref, record.ref])} />
          <Input text={tx("งวดที่สิ้นสุดแล้ว", "Completed period")} name="period" type="month" />
        </HospitalWriteForm>
      ) : null}
      <HospitalWriteForm available={amortised.length > 0} label={tx("กลับรายการรับรู้รายได้", "Reverse amortisation")} path="longstay/void-amortisation" id="void-longstay-amortisation" need={["longstay", "approve"]}
        kind="void_amortisation" records={saved} refIsPayload
        build={(c) => {
          const ref = c.pick("posting");
          const contract = ref.slice(0, -8);
          const period = ref.slice(-7);
          return {
            ref,
            lines: [[tx("สัญญา", "Contract"), contract], [tx("งวด", "Period"), fmtDate(period, th)]],
            payload: { contract_ref: contract, period },
          };
        }}>
        <Input text={tx("รายการที่ผ่านบัญชี", "Posted period")} name="posting" options={amortised.map((record) => [record.ref, record.ref])} />
      </HospitalWriteForm>
      <SavedRecords records={saved} kinds={["longstay", "amortise", "void_amortisation"]} />
    </>
  );
}
