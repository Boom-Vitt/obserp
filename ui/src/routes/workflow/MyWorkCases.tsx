import { useMutation, useQuery } from "@tanstack/react-query";
import { useEffect, useId, useRef, useState } from "react";
import { useI18n } from "../../lib/i18n";
import { siteLabel } from "../../lib/labels";
import { cancelCase, CANCEL_REASONS, clock, fetchOpenCases, REVERSE_REASONS, reverseWork, serverRefused, workflowErrorText, type CancelReason, type FinishedStep, type OpenCase } from "../../lib/workflow";
import { Find, finding, itemName, LIMITS, MANY, MayBeCut, useWorkDenied } from "./MyWorkParts";

export function staffingWarning(steps: OpenCase["needs_staff"], th: boolean) {
  const names = steps.map(s => th ? s.name_th : s.name_en).join(", ");
  return th ? `ยังไม่มีคนในทีมสาขานี้ที่รับงานได้ในขั้น ${names} แจ้งหัวหน้าเวรให้ประสานหาผู้รับงาน`
    : `No one on the team at this branch can take these steps yet. Ask your supervisor to arrange cover for ${names}.`;
}

/** Includes recent discharges whose release can still be reversed. */
export function MyWorkCases({ scope, first, asOf, onResult, onDenied }: { scope: string; first: string | null; asOf?: string; onResult: (text: string, ok: boolean) => void; onDenied: () => void }) {
  const th = useI18n().locale === "th";
  const tx = (thai: string, english: string) => (th ? thai : english);
  const cards = useRef<HTMLUListElement>(null);
  const [wanted, setWanted] = useState("");
  const list = useQuery({
    queryKey: ["workflow", "cases", scope],
    queryFn: ({ signal }) => fetchOpenCases(signal),
    networkMode: "always", retry: false, staleTime: 0, gcTime: 0, refetchInterval: 30_000, refetchOnReconnect: "always",
  });
  const denied = useWorkDenied(list);
  useEffect(() => { if (denied) onDenied(); }, [denied, onDenied]);
  const failed = list.isError && (
    <div className="cl-card cl-row" role="alert">
      <span>{list.data && !denied && tx("รายการนี้อาจไม่ใช่ล่าสุด ", "This list may be out of date. ")}{workflowErrorText(list.error, th)}</span>
      <button type="button" className="cl-btn" onClick={() => void list.refetch()}>{tx("ลองใหม่", "Try again")}</button>
    </div>
  );
  if (!list.data || denied) return failed || <p role="status" className="cl-page-sub">{tx("กำลังโหลด…", "Loading…")}</p>;
  const { cases } = list.data;
  const shown = finding(cases, wanted, (c) => [c.reference, c.id.slice(0, 8)]);
  return (
    <>
      {failed}
      <MayBeCut count={cases.length} limit={LIMITS.cases} newest />
      {(cases.length > MANY || wanted || cases.some(c => !c.reference)) && <>
        <Find label={tx("หาเลขที่", "Find a number")} value={wanted} onChange={setWanted} list={cards} />
        {cases.some(c => !c.reference) && <p className="cl-page-sub m-0">{tx("ถ้าไม่เห็นเลขที่ ให้ค้นด้วยรหัสเคส 8 ตัวจากผู้เปิดเคสหรือพยาบาลที่จบเคส", "For hidden numbers, search by the 8-character code from the person who started the case or the nurse who marked release.")}</p>}
      </>}
      {!shown.length && <p role="status" className="cl-card m-0">{cases.length
        ? tx("ไม่พบเลขนี้ในรายการ", "No case in this list has this number.")
        : tx("ไม่มีเคสที่คุณเริ่มไว้ ยกเลิกได้ หรือย้อนขั้นตอนได้", "There are no cases you started or can cancel or reverse a step in.")}</p>}
      <ul ref={cards} className="m-0 list-none space-y-3 p-0" aria-label={tx("เคสที่เปิดอยู่", "Open cases")}>
        {shown.map((c) => <CaseCard key={c.id} item={c} asked={c.id === first} now={asOf ?? new Date().toISOString()} onResult={onResult}
          stillOpen={async () => !!(await list.refetch()).data?.cases.some((o) => o.id === c.id && !o.closed_at)} />)}
      </ul>
    </>
  );
}

function CaseCard({ item, asked, now, stillOpen, onResult }: {
  item: OpenCase; asked: boolean; now: string; stillOpen: () => Promise<boolean>; onResult: (text: string, ok: boolean) => void;
}) {
  const { locale } = useI18n();
  const th = locale === "th";
  const tx = (thai: string, english: string) => (th ? thai : english);
  const ids = useId();
  const canCancel = !item.closed_at && !item.refusal && !!item.reference;
  const code = item.id.slice(0, 8).toUpperCase();
  const [entered, setEntered] = useState("");
  const matched = !!item.reference || (entered.length === 8 && entered === code);
  const [asking, setAsking] = useState<"cancel" | "choose" | FinishedStep | null>(asked && canCancel ? "cancel" : null);
  const step = typeof asking === "object" ? asking : null;
  const reasons = step && Object.hasOwn(REVERSE_REASONS, step.step_key) ? REVERSE_REASONS[step.step_key] : undefined;
  const label = (s: FinishedStep) => th ? s.step_th : s.step_en;
  const who = (s: FinishedStep) => `${s.name ?? tx("ไม่มีชื่อในระบบ", "no name on record")}, ${clock(s.at, now, th)}`;
  const question = useRef<HTMLParagraphElement>(null);
  const button = useRef<HTMLButtonElement>(null);
  const reverseButton = useRef<HTMLButtonElement>(null);
  const problem = useRef<HTMLParagraphElement>(null);
  const previous = useRef(asking);
  const sending = useRef(false);
  const cancel = useMutation({
    networkMode: "always",
    mutationFn: (reason: CancelReason) => cancelCase(item, reason),
    onSuccess: () => onResult(tx(`ยกเลิกเคส ${item.reference} แล้ว เริ่มเลขนี้ใหม่ได้`, `Case ${item.reference} is cancelled. The number can be started again.`), true),
    // Show the case as it is now with the refusal, so the next press is made knowing it.
    onError: async () => {
      if (!await stillOpen()) onResult(tx(`เคส ${item.reference} ไม่ได้เปิดอยู่แล้ว`, `Case ${item.reference} is no longer open.`), false);
    },
    onSettled: () => { sending.current = false; },
  });
  const reverse = useMutation({
    networkMode: "always",
    // A lost reply can remove the completed step on refresh. Replay exactly the confirmed attempt once.
    retry: (count, error) => count === 0 && !serverRefused(error),
    retryDelay: 0,
    mutationFn: ({ step, reason, caseCode }: { step: FinishedStep; reason?: string; caseCode?: string }) => reverseWork(step, reason, caseCode),
    onSuccess: (work) => {
      const name = itemName(work, th);
      const holder = work.assignee_name ?? tx("ผู้รับงานเดิม", "The previous holder");
      onResult(tx(`ย้อนขั้นตอน ${name} แล้ว `, `${name}: reversed. `) + (work.status === "taken"
        ? tx(`${holder} รับงานนี้อีกครั้ง ถ้าไม่อยู่ ให้ส่งต่อใน “งานของทีม”`, `${holder} has it again. If they are not here, hand it over under My team.`)
        : tx("งานกลับไปที่ทีมแล้ว", "It is back with the team.")), true);
    },
    onError: (error) => onResult(serverRefused(error) ? workflowErrorText(error, th) : tx(
      "ยังยืนยันผลการย้อนไม่ได้ ให้ตรวจงานกับทีมและ HIS ก่อนดำเนินการต่อ",
      "The reversal is unconfirmed. Check with the team and the HIS before continuing."), false),
    onSettled: () => { sending.current = false; setAsking(null); setEntered(""); },
  });
  const send = (reason?: string) => {
    if (!step || sending.current || !matched) return;
    sending.current = true;
    reverse.mutate({ step, reason, caseCode: item.reference ? undefined : entered });
  };
  useEffect(() => {
    if (asking) {
      question.current?.focus();
      if (typeof asking === "object") question.current?.parentElement?.scrollIntoView?.({ block: "center" });
    } else if (previous.current) (previous.current === "cancel" ? button : reverseButton).current?.focus();
    previous.current = asking;
  }, [asking]);
  useEffect(() => { if (cancel.isError) problem.current?.focus(); }, [cancel.isError, cancel.submittedAt]);

  const wide = "cl-btn w-full! justify-center!";
  const warnings = [
    tx("งานที่ยังไม่เสร็จจะหายจากทุกทีม", "Its open work disappears for every team."),
    item.progress !== "none" && tx("ถ้าเริ่มเลขนี้อีกครั้ง ต้องทำขั้นตอนที่เสร็จแล้วใหม่", "Finished steps must be done again if this number is started again."),
    item.progress === "claim" && tx("ส่งเคลมไปแล้ว ตรวจว่าต้องแจ้งบริษัทประกันหรือไม่", "The claim has already been sent. Check whether the insurer must be told."),
    item.progress === "money" && tx("แคชเชียร์รับเงินแล้วหรือกำลังรับเงิน จัดการเรื่องเงินให้เรียบร้อยก่อน", "Money has been taken, or is being taken. Settle the money first."),
  ].filter(Boolean);

  return (
    <li tabIndex={-1} className="cl-card min-w-0 grid gap-3" aria-labelledby={`${ids}-ref`} aria-busy={cancel.isPending || reverse.isPending} data-testid={`case-${item.id}`}>
      <div className="space-y-1 [overflow-wrap:anywhere]">
        <h2 id={`${ids}-ref`} className="m-0 text-lg font-bold">{item.reference
          ? <>{tx("เลขที่", "No.")} <span className="tabular-nums">{item.reference}</span></> : tx("ไม่แสดงเลขที่", "Number not shown")}</h2>
        {item.closed_at ? <p className="m-0">{tx("จบเคสแล้ว เวลา ", "Finished, ")}{clock(item.closed_at, now, th)}</p>
          : item.reference && <p className="m-0">{tx(`เริ่มโดย ${item.opened_by_name ?? "ไม่มีชื่อในระบบ"} เวลา ${clock(item.opened_at, now, th)}`,
            `Started by ${item.opened_by_name ?? "no name on record"}, ${clock(item.opened_at, now, th)}`)}</p>}
        <p className="cl-page-sub">{[th ? item.workflow_th : item.workflow_en, siteLabel(item, locale)].filter(Boolean).join(" · ")}</p>
        {item.reference && <p className="cl-page-sub m-0">{tx("รหัสเคส", "Case code")} <code>{code}</code></p>}
        {item.closed_at && item.reference && !item.reversible.length && <p className="m-0">{tx(
          "หากกดจบเคสผิด ให้แจ้งรหัสนี้กับผู้ที่ทำหน้าที่แทนหัวหน้าวอร์ด",
          "Give this code to the person covering your ward head if the case was closed by mistake.")}</p>}
        {item.held > 0 && <p className="m-0">{tx(`มีคนกำลังทำอยู่ ${item.held} คน`, item.held === 1 ? "1 person is working on it now" : `${item.held} people are working on it now`)}</p>}
        {!item.closed_at && item.reference && item.needs_staff.length > 0 &&
          <p role="alert" className="m-0 font-semibold text-[var(--danger)]">{staffingWarning(item.needs_staff, th)}</p>}
      </div>
      {cancel.isError && <p ref={problem} tabIndex={-1} role="alert" className="cl-auth-alert m-0 text-[length:var(--fs-body)]!">{workflowErrorText(cancel.error, th)}</p>}
      {!item.closed_at && item.refusal && item.refusal !== "work_not_found" && <p className="m-0">{workflowErrorText({ code: item.refusal }, th)}</p>}
      {asking === "cancel" && canCancel ? (
        <div role="group" aria-labelledby={`${ids}-ask`} className="grid gap-2">
          <p ref={question} id={`${ids}-ask`} tabIndex={-1} aria-describedby={`${ids}-warn`} className="m-0 font-semibold [overflow-wrap:anywhere]">
            {tx(`ยกเลิกเคส ${item.reference} เพราะอะไร`, `Why cancel ${item.reference}?`)}
          </p>
          <ul id={`${ids}-warn`} className="m-0 list-none space-y-1 p-0">{warnings.map((w) => <li key={String(w)}>{w}</li>)}</ul>
          {(Object.keys(CANCEL_REASONS) as CancelReason[]).map((key) => (
            <button key={key} type="button" aria-disabled={cancel.isPending} className={wide} onClick={() => {
              if (sending.current) return; // a double press sends one request
              sending.current = true;
              cancel.mutate(key);
            }}>{CANCEL_REASONS[key][locale]}</button>
          ))}
        </div>
      ) : asking === "choose" ? (
        <div role="group" aria-labelledby={`${ids}-ask`} className="grid gap-2">
          <p ref={question} id={`${ids}-ask`} tabIndex={-1} className="m-0 font-semibold">{tx("ขั้นตอนไหนที่กดเสร็จผิด", "Which step was marked Done by mistake?")}</p>
          {item.reversible.map((s) => <button key={s.id} type="button" className={wide} onClick={() => setAsking(s)}>{label(s)} · {who(s)}</button>)}
        </div>
      ) : step ? (
        <div role="group" aria-labelledby={`${ids}-ask`} className="grid gap-2">
          <p ref={question} id={`${ids}-ask`} tabIndex={-1} aria-describedby={`${ids}-warn`} className="m-0 font-semibold [overflow-wrap:anywhere]">
            {tx(`ย้อน “${label(step)}” (${who(step)})${reasons ? " เกิดอะไรขึ้นจริง" : " ใช่ไหม"}`,
              `Reverse “${label(step)}”, finished by ${who(step)}${reasons ? ". What really happened?" : "?"}`)}
          </p>
          <p id={`${ids}-warn`} className="m-0">{tx("ระบบจะดึงงานขั้นถัดไปกลับและแจ้งคนที่รับงานไว้", "The work that followed is taken back, and whoever has it is told.")}</p>
          {!item.reference && <label className="grid gap-1">
            {tx("ยืนยันรหัสเคส 8 ตัวจากผู้เปิดเคสหรือพยาบาลที่จบเคส", "Confirm the 8-character code from the person who started the case or the nurse who marked release")}
            <input className="cl-input w-full min-w-0!" value={entered} onChange={e => setEntered(e.target.value.trim().toUpperCase())}
              maxLength={8} spellCheck={false} autoComplete="off" autoCapitalize="characters" disabled={reverse.isPending} />
            {entered.length === 8 && !matched && <span role="alert">{tx("รหัสไม่ตรงกับเคสนี้ ตรวจสอบกับทีมวอร์ดอีกครั้ง", "Code mismatch. Check with the ward.")}</span>}
          </label>}
          {reasons ? Object.entries(reasons).map(([key, text]) => (
            <button key={key} type="button" aria-disabled={reverse.isPending || !matched} className={wide} onClick={() => send(key)}>{text[locale]}</button>
          )) : <button type="button" aria-disabled={reverse.isPending || !matched} className={wide} onClick={() => send()}>{tx("ยืนยันย้อนขั้นตอน", "Yes, reverse it")}</button>}
        </div>
      ) : <>
        {item.reversible.length > 0 && <button ref={reverseButton} type="button" aria-describedby={`${ids}-ref`} className={wide}
          onClick={() => setAsking(item.reversible.length === 1 ? item.reversible[0] : "choose")}>{tx("ย้อนขั้นตอนที่กดเสร็จ", "Reverse a finished step")}</button>}
        {canCancel && <button ref={button} type="button" aria-describedby={`${ids}-ref`} className={wide} onClick={() => setAsking("cancel")}>{tx("ยกเลิกเคส", "Cancel case")}</button>}
      </>}
      {asking && <button type="button" disabled={cancel.isPending || reverse.isPending} className={`${wide} border-dashed!`} onClick={() => {
        cancel.reset();
        setEntered("");
        setAsking(asking === "cancel" || !step || item.reversible.length === 1 ? null : "choose");
      }}>{tx("ย้อนกลับ", "Back")}</button>}
    </li>
  );
}
