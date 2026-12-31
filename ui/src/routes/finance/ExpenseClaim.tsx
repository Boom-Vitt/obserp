import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";
import { AccessLink } from "../../components/AccessLink";
import { useAuthSession } from "../../components/AuthGate";
import { SetApproverLink } from "../../components/SetApproverLink";
import { ExpenseApprover } from "../../components/ExpenseApprover";
import { RepeatReceipt } from "../../components/RepeatReceipt";
import { HttpError } from "../../lib/api";
import { canRemovePicture, decideExpenseClaim, editExpenseClaim, expenseErrorText, expenseStatusLabel, fetchExpenseClaim, fetchExpensePicture, ocrExpenseBody, removeExpensePicture, submitExpenseClaim, type ExpenseClaim, type ExpenseEvent } from "../../lib/expenseClaim";
import { useI18n } from "../../lib/i18n";
import { costCategoryLabel, formatDateValue } from "../../lib/labels";
import { formatSatangTHB } from "../../lib/money";
import { ExpenseEdit, type ReviewRefusal } from "./ExpenseEdit";

type Change =
  | { kind: "approve"; sent: string } | { kind: "return"; note: string; sent: string }
  | { kind: "submit"; reviewed?: string } | { kind: "unpicture" }
  | { kind: "edit"; body: ReturnType<typeof ocrExpenseBody>; onReview: ReviewRefusal };
const NOTE_MAX = 2000;
const refusedScan = (c: Change | undefined, error: unknown) =>
  c?.kind === "edit" && !!c.body.reviewed_receipt.scan_id && error instanceof HttpError && error.status === 422 && error.code === "review_required";

/** The receipt's photo, read with the session's rights. A tap shows it at full size. */
function ReceiptPicture({ claim }: { claim: ExpenseClaim }) {
  const th = useI18n().locale === "th";
  const [url, setUrl] = useState("");
  const [failed, setFailed] = useState(false);
  const [large, setLarge] = useState(false);
  const version = claim.history.find((e) => e.changes?.picture)?.at; // a corrected photo loads again
  useEffect(() => {
    const controller = new AbortController();
    let made = "";
    setFailed(false);
    fetchExpensePicture(claim.id, controller.signal).then((blob) => {
      if (!controller.signal.aborted) setUrl(made = URL.createObjectURL(blob));
    }).catch(() => { if (!controller.signal.aborted) setFailed(true); });
    return () => { controller.abort(); if (made) URL.revokeObjectURL(made); };
  }, [claim.id, version]);
  if (failed) return <p role="alert" className="m-0">{th ? "โหลดรูปใบเสร็จไม่ได้" : "Could not load the receipt photo."}</p>;
  if (!url) return <p role="status" className="m-0">{th ? "กำลังโหลดรูปใบเสร็จ…" : "Loading the receipt photo…"}</p>;
  return (
    <button type="button" className="block w-full cursor-zoom-in overflow-auto rounded-lg border border-[var(--border)] bg-[var(--stage)] p-0" aria-expanded={large}
      aria-label={large ? (th ? "ย่อรูปใบเสร็จ" : "Shrink the receipt photo") : (th ? "ขยายรูปใบเสร็จ" : "Enlarge the receipt photo")} onClick={() => setLarge(!large)}>
      <img src={url} alt={th ? "รูปใบเสร็จ" : "Receipt photo"} className={large ? "max-w-none" : "mx-auto max-h-80 max-w-full object-contain"} />
    </button>
  );
}

const CHANGED: Record<string, [th: string, en: string]> = {
  vendor: ["ผู้ขาย", "Seller"], document_no: ["เลขที่เอกสาร", "Document number"], category: ["คำบรรยาย", "Description"],
  spent_on: ["วันที่", "Date"], total: ["ยอดรวม", "Total"], picture: ["เปลี่ยนรูป", "New photo"],
};
const EVENTS: Record<string, [th: string, en: string]> = {
  sent: ["ส่งให้อนุมัติ", "Sent for approval"], returned: ["ส่งกลับให้แก้ไข", "Returned to fix"], changed: ["แก้ไข", "Changed"],
  withdrawn: ["ดึงกลับ", "Withdrawn"], approved: ["อนุมัติ", "Approved"], paid: ["จ่ายเงินแล้ว", "Paid"],
};

/** What happened to the claim, newest first: who, when, why it went back and what was corrected. */
function History({ events }: { events: ExpenseEvent[] }) {
  const { locale } = useI18n();
  const at = locale === "th" ? 0 : 1;
  const show = (key: string, v: unknown) => v == null || v === "" ? "—" : key === "total" ? formatSatangTHB(Number(v)) : key === "spent_on" ? formatDateValue(String(v), locale) : String(v);
  return (
    <details className="border-t border-[var(--border)]" open={events.some((e) => e.kind === "returned")}>
      <summary className="flex min-h-11 cursor-pointer items-center font-semibold">{at ? "History" : "ประวัติ"} ({events.length})</summary>
      <ol className="m-0 list-none space-y-3 p-0">
        {events.map((e, i) => (
          <li key={i} className="[overflow-wrap:anywhere]">
            <strong>{EVENTS[e.kind]?.[at] ?? e.kind}</strong> · {[e.by, formatDateValue(e.at, locale)].filter(Boolean).join(" · ")}
            {e.note && <p className="m-0">{e.note}</p>}
            {Object.entries(e.changes ?? {}).map(([key, v]) => (
              <p key={key} className="m-0">{key === "picture" && v === false ? (at ? "Photo deleted" : "ลบรูป") : CHANGED[key]?.[at] ?? key}{Array.isArray(v) && <>: <s className="text-[var(--muted-ink)]">{show(key, v[0])}</s> → {show(key, v[1])}</>}</p>
            ))}
          </li>
        ))}
      </ol>
    </details>
  );
}

function waitingForUpdate(claim?: ExpenseClaim) {
  return claim?.status === "submitted" && !claim.can_decide
    || claim?.status === "rejected" && !claim.can_edit && !claim.can_submit;
}

/** One claim: the manager approves or returns it, the claimant sends it. The server decides who may do which. */
export default function ExpenseClaimPage({ claimId }: { claimId: string }) {
  const { locale } = useI18n();
  const th = locale === "th";
  const tx = (thai: string, english: string) => (th ? thai : english);
  const { ready, session } = useAuthSession();
  const queryClient = useQueryClient();
  const [returning, setReturning] = useState(false);
  const [editing, setEditing] = useState(false);
  const [removing, setRemoving] = useState(false);
  const [confirmed, setConfirmed] = useState<ExpenseClaim["seen_before"]["review"]>();
  const [note, setNote] = useState("");
  const [noteMissing, setNoteMissing] = useState(false);
  const sending = useRef(false);
  const result = useRef<HTMLParagraphElement>(null);
  const queryKey = ["expense-claim", session?.org_id, session?.user_id, session?.session_id, session?.operating_site, claimId];
  const query = useQuery({
    queryKey, queryFn: ({ signal }) => fetchExpenseClaim(claimId, signal),
    enabled: ready, networkMode: "always", retry: false, staleTime: 0, gcTime: 0, refetchOnWindowFocus: "always",
    refetchInterval: q => waitingForUpdate(q.state.data) && !q.state.error ? 15000 : false,
  });
  const change = useMutation({
    networkMode: "always",
    mutationFn: (c: Change): Promise<ExpenseClaim> => c.kind === "submit"
      ? submitExpenseClaim(claimId, c.reviewed)
      : c.kind === "edit" ? editExpenseClaim(claimId, c.body)
      : c.kind === "unpicture" ? removeExpensePicture(claimId)
      : decideExpenseClaim(claimId, c.kind, c.kind === "return" ? c.note : "", c.sent),
    onMutate: () => { setConfirmed(undefined); return queryClient.cancelQueries({ queryKey }); },
    onSuccess: (claim) => {
      queryClient.setQueryData(queryKey, claim);
      setReturning(false);
      setEditing(false);
      void queryClient.invalidateQueries({ queryKey: ["module", "/api/v2/finance/expenses"] });
      void queryClient.invalidateQueries({ queryKey: ["workflow", "my-work"] });
    },
    onError: async (error, c) => {
      if (!(error instanceof HttpError)) return;
      if (c.kind === "edit" && refusedScan(c, error)) return c.onReview(error.fields);
      if (error.code === "expense_reversal_required") {
        setEditing(false);
        void query.refetch(); // Lock immediately, even on a slow or failed status read.
      } else await query.refetch();
    },
    onSettled: () => { sending.current = false; setRemoving(false); },
  });
  useEffect(() => { if (change.isSuccess || change.isError) result.current?.focus(); }, [change.isSuccess, change.isError]);

  const send = (c: Change) => {
    if (sending.current) return;
    sending.current = true;
    change.mutate(c);
  };
  const sendBack = (sent: string) => {
    const text = note.trim();
    if (!text || text.length > NOTE_MAX) return setNoteMissing(true);
    send({ kind: "return", note: text, sent });
  };
  const back = <AccessLink to="/my-work" className="cl-btn justify-self-start">{tx("กลับไปงานของฉัน", "Back to My work")}</AccessLink>;

  const gone = query.error instanceof HttpError && [401, 403, 404].includes(query.error.status);
  const claim = gone ? undefined : query.data;
  if (!claim) {
    return (
      <section className="cl-card mx-auto grid w-full max-w-2xl gap-3">
        {back}
        {gone ? <p role="status">{expenseErrorText({ code: "expense_not_found" }, th)}</p>
          : query.isError ? (
            <div role="alert" className="cl-row">
              <span>{tx("โหลดใบเบิกไม่ได้", "Could not load this claim.")}</span>
              <button type="button" className="cl-btn" onClick={() => void query.refetch()}>{tx("ลองใหม่", "Try again")}</button>
            </div>
          ) : <p role="status">{tx("กำลังโหลดใบเบิก…", "Loading the claim…")}</p>}
      </section>
    );
  }

  const reversal = claim.seen_before.reversal_required || (change.error instanceof HttpError && change.error.code === "expense_reversal_required");
  const refresh = async () => {
    if ((await query.refetch()).isSuccess) change.reset();
  };
  const done = change.isSuccess && change.data.status === claim.status && {
    approve: tx("อนุมัติแล้ว", "Approved."),
    return: tx("ส่งกลับให้ผู้เบิกแล้ว", "Returned to the claimant."),
    submit: tx("ส่งให้หัวหน้าแล้ว", "Sent to your manager."),
    edit: tx("บันทึกการแก้ไขแล้ว ยังไม่ได้ส่ง", "Changes saved. Not sent yet."),
    unpicture: tx("ลบรูปแล้ว", "Photo deleted."),
  }[change.variables.kind];
  const saving = change.isPending;
  const main = "cl-btn cl-btn-primary min-h-[52px]! w-full! justify-center!";
  const open = !reversal && (claim.can_submit || claim.status === "submitted");
  const returned = claim.history.find((e) => e.kind === "returned");
  // Back and untouched: fixing it comes before sending it again.
  const fixFirst = claim.status === "rejected" && claim.can_edit && claim.history[0]?.kind === "returned";
  const line = claim.lines.length === 1 ? claim.lines[0] : null;
  const review = claim.seen_before.review;
  const facts: [string, string | null | undefined][] = line ? [
    [tx("ผู้ขาย", "Seller"), claim.vendor],
    [tx("วันที่ในใบเสร็จ", "Receipt date"), formatDateValue(line.spent_on, locale)],
    [tx("คำบรรยาย", "Description"), claim.category],
    [tx("หมวดบัญชี", "Accounting category"), line.category && costCategoryLabel(line.category, locale)],
    [tx("เลขที่เอกสาร", "Document number"), claim.document_no],
    [tx("รายละเอียด", "Details"), line.description === claim.document_no || line.description === claim.category ? null : line.description],
  ] : [];

  return (
    <section className="mx-auto w-full max-w-2xl min-w-0 grid gap-3" aria-labelledby="claim-title" aria-busy={saving}>
      {back}
      <div className="cl-card grid gap-3">
        <div>
          <h1 id="claim-title" className="cl-page-title [overflow-wrap:anywhere]" data-testid="page-title">{tx("ใบเบิก", "Expense claim")} {claim.claim_no}</h1>
          <p className="cl-page-sub">{claim.claimant} · {expenseStatusLabel(claim.status, locale)}
            {claim.submitted_at && ` · ${tx("ส่งเมื่อ", "Sent")} ${formatDateValue(claim.submitted_at, locale)}`}</p>
          {claim.status === "submitted" && claim.submitted_at && !claim.can_decide && <p className="m-0" data-testid="claim-holder">{claim.approver
            ? tx(`อยู่กับ ${claim.approver} ตั้งแต่ ${formatDateValue(claim.submitted_at, locale)}`, `With ${claim.approver} since ${formatDateValue(claim.submitted_at, locale)}`)
            : tx("ยังไม่มีผู้อนุมัติ แจ้งฝ่ายบุคคล", "Nobody is set to decide it. Tell HR.")}</p>}
        </div>
        {reversal && <p ref={result} tabIndex={-1} role="alert" className="cl-auth-alert m-0">
          {expenseErrorText({ code: "expense_reversal_required" }, th)}
        </p>}
        {(reversal || waitingForUpdate(claim)) && <>
          {query.isRefetchError && <p role="alert">{tx("ยังตรวจสถานะล่าสุดไม่ได้", "Could not check the latest status.")}</p>}
          <button type="button" className="cl-btn min-h-11 justify-self-start" disabled={query.isFetching || saving} onClick={() => void refresh()}>{tx("อัปเดตสถานะ", "Refresh status")}</button>
        </>}
        <p className="m-0 text-2xl font-bold tabular-nums">{formatSatangTHB(claim.total_satang)}</p>
        {open && <RepeatReceipt seen={claim.seen_before} deciding={claim.can_decide} />}
        {claim.status === "rejected" && claim.note && <p className="m-0 [overflow-wrap:anywhere]"><strong>{tx("ต้องแก้", "To fix")}:</strong> {claim.note}</p>}
        {claim.status === "submitted" && returned && <p className="m-0 [overflow-wrap:anywhere]" data-testid="earlier-note"><strong>{tx("เคยส่งกลับเพราะ", "Returned before because")}:</strong> {returned.note}</p>}
        {line ? <dl className="m-0 grid gap-2">
          {facts.filter(([, value]) => value).map(([label, value]) => (
            <div key={label} className="flex flex-wrap justify-between gap-x-3 border-t border-[var(--border)] pt-2">
              <dt className="text-[var(--muted-ink)]">{label}</dt><dd className="m-0 min-w-0 text-right [overflow-wrap:anywhere]">{value}</dd>
            </div>
          ))}
        </dl> : <ul className="m-0 list-none space-y-2 p-0" aria-label={tx("รายการค่าใช้จ่าย", "Expense lines")}>
          {claim.lines.map((line, i) => (
            <li key={i} className="flex flex-wrap justify-between gap-x-3 border-t border-[var(--border)] pt-2">
              <span className="min-w-0 [overflow-wrap:anywhere]">{[line.description, line.category && costCategoryLabel(line.category, locale),
                formatDateValue(line.spent_on, locale)].filter(Boolean).join(" · ")}</span>
              <span className="tabular-nums">{formatSatangTHB(line.amount_satang)}</span>
            </li>
          ))}
        </ul>}
        {claim.has_picture ? <ReceiptPicture claim={claim} /> : open && <p className="m-0 text-[var(--muted-ink)]">{tx("ไม่มีรูปใบเสร็จ", "No receipt photo")}</p>}
        {!reversal && !editing && canRemovePicture(claim) && (removing ? (
          <div role="group" aria-label={tx("ลบรูปใบเสร็จ", "Delete the photo")} className="grid gap-2">
            <p className="m-0">{tx("ลบรูปนี้ถาวร เอากลับมาไม่ได้ ข้อมูลอื่นในใบเบิกยังอยู่", "This deletes the photo for good. The rest of the claim stays.")}</p>
            <button type="button" className="cl-btn min-h-11 w-full! justify-center! text-[var(--danger)]!" aria-disabled={saving} autoFocus onClick={() => send({ kind: "unpicture" })}>
              {saving ? tx("กำลังลบ…", "Deleting…") : tx("ลบถาวร", "Delete for good")}
            </button>
            <button type="button" className="cl-btn min-h-11 w-full! justify-center!" onClick={() => setRemoving(false)}>{tx("เก็บรูปไว้", "Keep the photo")}</button>
          </div>
        ) : <button type="button" className="cl-btn min-h-11 justify-self-start" onClick={() => { if (!sending.current) { change.reset(); setRemoving(true); } }}>{tx("ลบรูปใบเสร็จ", "Delete the photo")}</button>)}

        {!reversal && (done || (change.isError && !refusedScan(change.variables, change.error))) && (
          <p ref={result} tabIndex={-1} role={done ? "status" : "alert"} className="cl-auth-alert m-0 text-[length:var(--fs-body)]!">
            {done || expenseErrorText(change.error, th)}
          </p>
        )}
        {!reversal && <SetApproverLink error={change.error} />}

        {!reversal && (editing && claim.can_edit ? (
          <ExpenseEdit claim={claim} saving={saving} onSave={(body, onReview) => send({ kind: "edit", body, onReview })} onCancel={() => setEditing(false)} />
        ) : claim.can_submit && (
          <>
            <ExpenseApprover />
            {claim.can_edit && (
              <button type="button" className={fixFirst ? main : "cl-btn min-h-11 w-full! justify-center!"} onClick={() => { if (!sending.current) { change.reset(); setEditing(true); } }}>
                {tx("แก้ไขใบเสร็จ", "Correct the receipt")}
              </button>
            )}
            {review && <div className="cl-auth-alert grid gap-2">
              <div id="claim-matches" className="[overflow-wrap:anywhere]">
                {tx("คุณเคยส่งใบเบิกวันที่", "Your other claims for")} {formatDateValue(review.date, locale)} · {formatSatangTHB(review.amount_satang)}
                <ul className="m-0 pl-5">
                  {review.numbers.map((number, i) => {
                    const match = review.matches?.[i];
                    return <li key={number}>
                      {number}{match?.vendor && ` · ${match.vendor}`}{match?.document_no && ` · ${tx("เลขที่เอกสาร", "Document number")} ${match.document_no}`}
                    </li>;
                  })}
                </ul>
              </div>
              <label className="flex min-h-11 items-center gap-3" htmlFor="separate-expense">
                <input id="separate-expense" type="checkbox" aria-describedby="claim-matches" className="size-5 shrink-0"
                  disabled={saving} checked={confirmed === review} onChange={e => setConfirmed(e.target.checked ? review : undefined)} />
                {tx("ตรวจแล้วว่าเป็นใบเสร็จคนละใบ", "I checked that this is a different receipt.")}
              </label>
            </div>}
            <button type="button" className={fixFirst ? "cl-btn min-h-11 w-full! justify-center!" : main}
              disabled={saving || (review !== undefined && confirmed !== review)} onClick={() => send({ kind: "submit", reviewed: review && confirmed?.reviewed })}>
              {saving ? tx("กำลังส่ง…", "Sending…") : claim.status === "rejected" ? tx("ส่งอีกครั้ง", "Send again") : tx("ส่งให้อนุมัติ", "Send for approval")}
            </button>
          </>
        ))}
        {!reversal && claim.can_decide && (returning ? (
          <div className="grid gap-2">
            <label htmlFor="claim-note" className="cl-auth-label">{tx("ต้องแก้อะไร", "What needs fixing?")}</label>
            <textarea id="claim-note" rows={3} maxLength={NOTE_MAX} className="cl-input w-full min-w-0!" value={note} readOnly={saving} autoFocus
              aria-invalid={noteMissing || undefined} aria-describedby={noteMissing ? "claim-note-error" : undefined}
              onChange={(e) => { setNote(e.target.value); setNoteMissing(false); }} />
            {noteMissing && <p id="claim-note-error" role="alert" className="m-0 text-[var(--danger)]">{expenseErrorText({ code: "invalid_note" }, th)}</p>}
            <button type="button" className={main} aria-disabled={saving} onClick={() => sendBack(claim.submitted_at ?? "")}>
              {saving ? tx("กำลังบันทึก…", "Saving…") : tx("ส่งกลับให้ผู้เบิก", "Return to claimant")}
            </button>
            <button type="button" className="cl-btn w-full! justify-center!" onClick={() => { setReturning(false); setNoteMissing(false); }}>{tx("ย้อนกลับ", "Back")}</button>
          </div>
        ) : (
          <div className="grid gap-2">
            <button type="button" className={main} aria-disabled={saving} onClick={() => send({ kind: "approve", sent: claim.submitted_at ?? "" })}>
              {saving ? tx("กำลังบันทึก…", "Saving…") : tx("อนุมัติ", "Approve")}
            </button>
            <button type="button" className="cl-btn w-full! justify-center!" onClick={() => { if (!sending.current) setReturning(true); }}>{tx("ส่งกลับ", "Return")}</button>
          </div>
        ))}
        {claim.history.length > 0 && <History events={claim.history} />}
      </div>
    </section>
  );
}
