import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useId, useState } from "react";
import { fetchJSON, HttpError } from "../lib/api";
import { useI18n } from "../lib/i18n";
import { formatDateValue, valueLabel } from "../lib/labels";

/** A leave or overtime request that waits for the viewer, as private.hr_waiting_for lists it. */
export interface WaitingRequest {
  id: string; kind: "leave" | "ot"; name: string; date: string; end_date?: string;
  days?: number; minutes?: number; leave_type?: string; reason?: string;
}
type Decision = { kind: string; id: string; status: "approved" | "rejected" | "cancelled"; note?: string };

function useDecision() {
  const cache = useQueryClient();
  const refresh = () => cache.invalidateQueries({ queryKey: ["ess", "me"] });
  return useMutation({
    mutationFn: (decision: Decision) => fetchJSON("/api/v2/erp/ess/decisions", { method: "POST", body: JSON.stringify(decision) }),
    onSuccess: refresh,
    onError: refresh, // decided or cancelled meanwhile, or unconfirmed: show what the server holds
  });
}
const failure = (error: Error, th: boolean) => error instanceof HttpError && error.status === 409
  ? (th ? "คำขอนี้เปลี่ยนไปแล้ว ดูรายการล่าสุด" : "This request has changed. Check the latest list.")
  : (th ? "ยังไม่ได้รับการยืนยัน ดูรายการล่าสุดแล้วลองอีกครั้ง" : "Not confirmed. Check the latest list and try again.");

/** Leave and overtime the viewer decides. Nothing shows when nothing waits. */
export function LeaveDecisions({ items }: { items: WaitingRequest[] }) {
  const { locale } = useI18n();
  const th = locale === "th";
  const ids = useId();
  const decide = useDecision();
  const [refusing, setRefusing] = useState("");
  const [note, setNote] = useState("");
  const [done, setDone] = useState("");
  if (!items.length && !done && !decide.isError) return null;
  const send = (item: WaitingRequest, status: "approved" | "rejected") => {
    if (decide.isPending || (status === "rejected" && !note.trim())) return;
    setDone("");
    decide.mutate({ kind: item.kind, id: item.id, status, ...(status === "rejected" && { note: note.trim() }) }, {
      onSuccess: () => {
        setRefusing(""); setNote("");
        setDone(status === "approved" ? (th ? `อนุมัติคำขอของ ${item.name} แล้ว` : `Approved ${item.name}'s request.`)
          : (th ? `ไม่อนุมัติคำขอของ ${item.name} และส่งเหตุผลแล้ว` : `Refused ${item.name}'s request and sent the reason.`));
      },
    });
  };
  return <section className="cl-card" id="decisions">
    <h2>{th ? "รอคุณอนุมัติ" : "Waiting for your decision"}{items.length > 0 && <>{" "}<span className="cl-badge tabular-nums">{items.length}</span></>}</h2>
    {done && <p role="status">{done}</p>}
    {decide.isError && <p role="alert">{failure(decide.error, th)}</p>}
    <ul className="m-0 list-none p-0">
      {items.map((item) => {
        const refuse = refusing === item.id;
        const end = item.end_date && item.end_date !== item.date ? ` – ${formatDateValue(item.end_date, locale)}` : "";
        const amount = item.kind === "ot" ? `${item.minutes} ${th ? "นาที" : "minutes"}` : item.days === 0.5 ? (th ? "ครึ่งวัน" : "half a day") : `${item.days} ${th ? "วัน" : item.days === 1 ? "day" : "days"}`;
        return <li key={item.id} className="grid gap-2 border-t border-[var(--border)] py-3">
          <div id={`${ids}-${item.id}`}>
            <strong>{item.name}</strong><br />
            {item.kind === "ot" ? (th ? "ล่วงเวลา" : "Overtime") : valueLabel(item.leave_type ?? "ลาพักร้อน", locale)} · {formatDateValue(item.date, locale)}{end} · {amount}
            {item.reason && <><br />{item.reason}</>}
          </div>
          {refuse ? <>
            <label htmlFor={`${ids}-note`}>{th ? "เหตุผลที่ไม่อนุมัติ (ผู้ขอจะเห็น)" : "Why not (the person will see this)"}</label>
            <textarea id={`${ids}-note`} className="cl-input min-h-[88px] w-full min-w-0! text-base" maxLength={1000} value={note} autoFocus
              placeholder={th ? "เช่น วันนั้นคนไม่พอ ขอเลื่อนเป็นสัปดาห์ถัดไป" : "Such as: too few staff that day, please ask for the next week"} onChange={(e) => setNote(e.target.value)} />
            <div className="flex flex-wrap gap-2">
              <button type="button" className="cl-btn cl-btn-primary min-h-11 grow justify-center" disabled={!note.trim() || decide.isPending} aria-describedby={`${ids}-${item.id}`} onClick={() => send(item, "rejected")}>{th ? "ส่งผลว่าไม่อนุมัติ" : "Send refusal"}</button>
              <button type="button" className="cl-btn min-h-11 grow justify-center" onClick={() => setRefusing("")}>{th ? "กลับ" : "Back"}</button>
            </div>
          </> : <div className="flex flex-wrap gap-2">
            <button type="button" className="cl-btn cl-btn-primary min-h-11 grow justify-center" disabled={decide.isPending} aria-describedby={`${ids}-${item.id}`} onClick={() => send(item, "approved")}>{th ? "อนุมัติ" : "Approve"}</button>
            <button type="button" className="cl-btn min-h-11 grow justify-center" disabled={decide.isPending} aria-describedby={`${ids}-${item.id}`} onClick={() => { decide.reset(); setNote(""); setRefusing(item.id); }}>{th ? "ไม่อนุมัติ" : "Refuse"}</button>
          </div>}
        </li>;
      })}
    </ul>
  </section>;
}

/** The person's own way back while a request still waits. */
export function CancelRequest({ kind, id, label }: { kind: string; id: string; label: string }) {
  const th = useI18n().locale === "th";
  const cancel = useDecision();
  const [asked, setAsked] = useState(false);
  if (!asked) return <button type="button" className="cl-btn min-h-11" aria-label={th ? `ยกเลิกคำขอ ${label}` : `Cancel request ${label}`} onClick={() => setAsked(true)}>{th ? "ยกเลิกคำขอ" : "Cancel request"}</button>;
  return <span className="flex flex-wrap items-center gap-2">
    <button type="button" className="cl-btn cl-btn-primary min-h-11" autoFocus disabled={cancel.isPending} aria-label={th ? `ยืนยันยกเลิก ${label}` : `Yes, cancel ${label}`} onClick={() => cancel.mutate({ kind, id, status: "cancelled" })}>{th ? "ยืนยันยกเลิก" : "Yes, cancel it"}</button>
    <button type="button" className="cl-btn min-h-11" onClick={() => { cancel.reset(); setAsked(false); }}>{th ? "ไม่ยกเลิก" : "Keep it"}</button>
    {cancel.isError && <span role="alert">{failure(cancel.error, th)}</span>}
  </span>;
}
